package credential

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	fwpath "github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

const (
	keyVariable = "HERMES_TEST_CREDENTIAL_KEY"
	secretKey   = "sk-or-test-0123456789-abcdef"
)

func TestSchemaContract(t *testing.T) {
	var metadata resource.MetadataResponse
	NewResource().Metadata(context.Background(), resource.MetadataRequest{}, &metadata)
	if metadata.TypeName != "hermes_credential" {
		t.Fatalf("type name = %q", metadata.TypeName)
	}
	var response resource.SchemaResponse
	NewResource().Schema(context.Background(), resource.SchemaRequest{}, &response)
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "profile", "provider_id", "label", "api_key_env", "value_version", "entry_id"} {
		attribute, ok := response.Schema.Attributes[name]
		if !ok {
			t.Fatalf("credential schema is missing %q", name)
		}
		if attribute.GetDescription() == "" && name != "id" {
			t.Fatalf("attribute %q has no description", name)
		}
	}
	for _, name := range []string{"api_key", "token", "secret"} {
		if _, ok := response.Schema.Attributes[name]; ok {
			t.Fatalf("credential schema must not carry %q", name)
		}
	}
}

func TestCredentialLifecycle(t *testing.T) {
	t.Setenv(keyVariable, secretKey)
	fake, client := newFakeHermes(t)
	fake.seed("openrouter", storedEntry{ID: "aaaaaa", Label: "OPENROUTER_API_KEY", Source: "env:OPENROUTER_API_KEY", Token: "env-token"})
	instance := &Resource{client: client}

	state, diagnostics := createResource(t, instance, plan(nil))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	created := fake.find("openrouter", "terraform")
	if created == nil || created.Token != secretKey || created.Source != "manual" {
		t.Fatalf("stored entry = %#v", created)
	}
	if attribute(t, state, "id") != "assistant/openrouter/terraform" || attribute(t, state, "entry_id") != created.ID {
		t.Fatalf("created state: id = %q, entry_id = %q, want %q", attribute(t, state, "id"), attribute(t, state, "entry_id"), created.ID)
	}
	if strings.Contains(state.Raw.String(), secretKey) || strings.Contains(state.Raw.String(), "sk-o...cdef") {
		t.Fatal("state contains the key or its masked preview")
	}

	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed {
		t.Fatalf("Read: removed = %v, diagnostics = %v", removed, diagnostics)
	}

	// Only the variable name changes: no request may be made and the key is
	// not sent again.
	posts := fake.counts().posts
	state, diagnostics = updateResource(t, instance, state, plan(map[string]tftypes.Value{"id": text("assistant/openrouter/terraform"), "entry_id": text(created.ID), "api_key_env": text("OTHER_VARIABLE_NAME")}))
	if diagnostics.HasError() || fake.counts().posts != posts || attribute(t, state, "api_key_env") != "OTHER_VARIABLE_NAME" {
		t.Fatalf("Update: diagnostics = %v, posts = %d -> %d", diagnostics, posts, fake.counts().posts)
	}

	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete diagnostics: %v", diagnostics)
	}
	if fake.find("openrouter", "terraform") != nil || fake.find("openrouter", "OPENROUTER_API_KEY") == nil {
		t.Fatal("destroy removed the wrong entry or left ours in place")
	}
	if _, removed, diagnostics = readResource(instance, state); diagnostics.HasError() || !removed {
		t.Fatalf("Read of a missing entry: removed = %v, diagnostics = %v", removed, diagnostics)
	}
	deletes := fake.counts().deletes
	if diagnostics = deleteResource(instance, state); diagnostics.HasError() || fake.counts().deletes != deletes {
		t.Fatalf("Delete of an already missing entry: diagnostics = %v, deletes = %d -> %d", diagnostics, deletes, fake.counts().deletes)
	}
}

func TestCredentialDeleteFollowsTheEntryWhenThePoolIsReordered(t *testing.T) {
	t.Setenv(keyVariable, secretKey)
	fake, client := newFakeHermes(t)
	instance := &Resource{client: client}
	state, diagnostics := createResource(t, instance, plan(nil))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	// Outside Terraform two entries are added in front of ours, so its
	// position is not the one it had when it was created.
	fake.insertFront("openrouter", storedEntry{ID: "bbbbbb", Label: "personal", Source: "manual", Token: "personal-token"})
	fake.insertFront("openrouter", storedEntry{ID: "cccccc", Label: "work", Source: "manual", Token: "work-token"})

	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete diagnostics: %v", diagnostics)
	}
	if fake.find("openrouter", "terraform") != nil || fake.find("openrouter", "personal") == nil || fake.find("openrouter", "work") == nil {
		t.Fatalf("pool after destroy = %#v; only the managed entry may be gone", fake.pool("openrouter"))
	}
}

func TestCredentialDeleteLeavesAnEntryThatWasRelabelledOrReplaced(t *testing.T) {
	t.Setenv(keyVariable, secretKey)
	fake, client := newFakeHermes(t)
	instance := &Resource{client: client}
	state, diagnostics := createResource(t, instance, plan(nil))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	id := attribute(t, state, "entry_id")

	// The entry was relabelled outside Terraform: Read picks the new label
	// up, and a delete that still carries the old one must not touch it.
	fake.relabel(id, "renamed")
	deletes := fake.counts().deletes
	if diagnostics = deleteResource(instance, state); diagnostics.HasError() || fake.counts().deletes != deletes || fake.find("openrouter", "renamed") == nil {
		t.Fatalf("Delete with a stale label: diagnostics = %v, deletes = %d -> %d", diagnostics, deletes, fake.counts().deletes)
	}
	refreshed, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || attribute(t, refreshed, "label") != "renamed" {
		t.Fatalf("Read after relabel: removed = %v, label = %q, diagnostics = %v", removed, attribute(t, refreshed, "label"), diagnostics)
	}

	// A different entry that reuses the old label is not ours either.
	fake.removeByID(id)
	fake.insertFront("openrouter", storedEntry{ID: "dddddd", Label: "terraform", Source: "manual", Token: "other-token"})
	if diagnostics = deleteResource(instance, state); diagnostics.HasError() || fake.find("openrouter", "terraform") == nil {
		t.Fatalf("Delete must not remove an unrelated entry with the same label: diagnostics = %v", diagnostics)
	}
}

func TestCredentialRefusesUnsafeOrIncompletePlans(t *testing.T) {
	t.Setenv(keyVariable, secretKey)
	cases := []struct {
		name      string
		overrides map[string]tftypes.Value
		seeded    bool
	}{
		{"label already in the pool", nil, true},
		{"empty label", map[string]tftypes.Value{"label": text("")}, false},
		{"label with surrounding space", map[string]tftypes.Value{"label": text(" terraform")}, false},
		{"label with a slash", map[string]tftypes.Value{"label": text("a/b")}, false},
		{"uppercase provider", map[string]tftypes.Value{"provider_id": text("OpenRouter")}, false},
		{"provider with a path element", map[string]tftypes.Value{"provider_id": text("a/b")}, false},
		{"invalid profile", map[string]tftypes.Value{"profile": text("../assistant")}, false},
		{"unset key variable", map[string]tftypes.Value{"api_key_env": text("HERMES_TEST_CREDENTIAL_KEY_UNSET")}, false},
		{"invalid key variable", map[string]tftypes.Value{"api_key_env": text("A B")}, false},
	}
	for _, test := range cases {
		fake, client := newFakeHermes(t)
		if test.seeded {
			fake.seed("openrouter", storedEntry{ID: "aaaaaa", Label: "terraform", Source: "manual", Token: "existing"})
		}
		if _, diagnostics := createResource(t, &Resource{client: client}, plan(test.overrides)); !diagnostics.HasError() || fake.counts().posts != 0 {
			t.Fatalf("%s: diagnostics = %v, posts = %d; want an error and no request", test.name, diagnostics, fake.counts().posts)
		}
	}
}

func TestCredentialImportByLabel(t *testing.T) {
	fake, client := newFakeHermes(t)
	fake.seed("openrouter", storedEntry{ID: "aaaaaa", Label: "terraform", Source: "manual", Token: "token-one-two-three"})
	fake.seed("openrouter", storedEntry{ID: "bbbbbb", Label: "env", Source: "env:OPENROUTER_API_KEY", Token: "token-env"})
	instance := &Resource{client: client}

	response := resource.ImportStateResponse{State: stateFor(t, nil)}
	instance.ImportState(context.Background(), resource.ImportStateRequest{ID: "assistant/openrouter/terraform"}, &response)
	if response.Diagnostics.HasError() || attribute(t, response.State, "provider_id") != "openrouter" || attribute(t, response.State, "label") != "terraform" {
		t.Fatalf("import state: diagnostics = %v", response.Diagnostics)
	}
	imported, removed, diagnostics := readResource(instance, response.State)
	if diagnostics.HasError() || removed || attribute(t, imported, "entry_id") != "aaaaaa" || attribute(t, imported, "id") != "assistant/openrouter/terraform" {
		t.Fatalf("Read after import: removed = %v, entry_id = %q, diagnostics = %v", removed, attribute(t, imported, "entry_id"), diagnostics)
	}

	// An entry Hermes seeds from the environment is not managed.
	envState := stateFor(t, map[string]tftypes.Value{
		"id": text("assistant/openrouter/env"), "profile": text("assistant"), "provider_id": text("openrouter"), "label": text("env"),
		"api_key_env": tftypes.NewValue(tftypes.String, nil), "value_version": tftypes.NewValue(tftypes.String, nil), "entry_id": tftypes.NewValue(tftypes.String, nil),
	})
	if _, _, diagnostics = readResource(instance, envState); !diagnostics.HasError() {
		t.Fatal("Read of an environment-seeded entry succeeded, want an error")
	}

	// A label that matches two entries cannot be told apart.
	fake.seed("openrouter", storedEntry{ID: "cccccc", Label: "terraform", Source: "manual", Token: "token-dup"})
	if _, _, diagnostics = readResource(instance, response.State); !diagnostics.HasError() {
		t.Fatal("Read of an ambiguous label succeeded, want an error")
	}

	for _, invalid := range []string{"", "assistant", "assistant/openrouter", "assistant/openrouter/", "assistant//terraform", "Assistant/openrouter/terraform", "assistant/OpenRouter/terraform", "assistant/openrouter/ x"} {
		response = resource.ImportStateResponse{State: stateFor(t, nil)}
		instance.ImportState(context.Background(), resource.ImportStateRequest{ID: invalid}, &response)
		if !response.Diagnostics.HasError() {
			t.Fatalf("import of %q succeeded, want an error", invalid)
		}
	}
}

func text(value string) tftypes.Value { return tftypes.NewValue(tftypes.String, value) }

// plan is a create plan as Terraform would send it: computed values unknown,
// optional values null unless overridden.
func plan(overrides map[string]tftypes.Value) map[string]tftypes.Value {
	values := map[string]tftypes.Value{
		"id":            tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"profile":       text("assistant"),
		"provider_id":   text("openrouter"),
		"label":         text("terraform"),
		"api_key_env":   text(keyVariable),
		"value_version": tftypes.NewValue(tftypes.String, nil),
		"entry_id":      tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
	}
	for name, value := range overrides {
		values[name] = value
	}
	return values
}

func stateFor(t *testing.T, values map[string]tftypes.Value) tfsdk.State {
	t.Helper()
	var response resource.SchemaResponse
	NewResource().Schema(context.Background(), resource.SchemaRequest{}, &response)
	objectType := response.Schema.Type().TerraformType(context.Background())
	if values == nil {
		return tfsdk.State{Raw: tftypes.NewValue(objectType, nil), Schema: response.Schema}
	}
	return tfsdk.State{Raw: tftypes.NewValue(objectType, values), Schema: response.Schema}
}

func attribute(t *testing.T, state tfsdk.State, name string) string {
	t.Helper()
	var value types.String
	if diagnostics := state.GetAttribute(context.Background(), fwpath.Root(name), &value); diagnostics.HasError() {
		t.Fatalf("read attribute %q: %v", name, diagnostics)
	}
	return value.ValueString()
}

func createResource(t *testing.T, instance *Resource, values map[string]tftypes.Value) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	planned := stateFor(t, values)
	response := resource.CreateResponse{State: planned}
	instance.Create(context.Background(), resource.CreateRequest{Plan: tfsdk.Plan(planned)}, &response)
	return response.State, response.Diagnostics
}

func updateResource(t *testing.T, instance *Resource, prior tfsdk.State, values map[string]tftypes.Value) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	planned := stateFor(t, values)
	response := resource.UpdateResponse{State: prior}
	instance.Update(context.Background(), resource.UpdateRequest{Plan: tfsdk.Plan(planned), State: prior}, &response)
	return response.State, response.Diagnostics
}

func readResource(instance *Resource, state tfsdk.State) (tfsdk.State, bool, diag.Diagnostics) {
	response := resource.ReadResponse{State: state}
	instance.Read(context.Background(), resource.ReadRequest{State: state}, &response)
	if response.State.Raw.IsNull() {
		return state, true, response.Diagnostics
	}
	return response.State, false, response.Diagnostics
}

func deleteResource(instance *Resource, state tfsdk.State) diag.Diagnostics {
	response := resource.DeleteResponse{State: state}
	instance.Delete(context.Background(), resource.DeleteRequest{State: state}, &response)
	return response.Diagnostics
}

type storedEntry struct {
	ID     string
	Label  string
	Source string
	Token  string
}

type requestCounts struct {
	posts   int
	deletes int
}

// fakeHermes is an in-memory stand-in for the credential pool routes. Like
// Hermes it lists one-based positions, never returns a token, labels an
// unlabelled add "key #n", and deletes by position.
type fakeHermes struct {
	mu     sync.Mutex
	pools  map[string][]storedEntry
	nextID int
	count  requestCounts
}

func newFakeHermes(t *testing.T) (*fakeHermes, *hermes.Client) {
	t.Helper()
	fake := &fakeHermes{pools: map[string][]storedEntry{}}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	client, err := hermes.NewClient(server.URL, "terraform", "not-a-real-password")
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return fake, client
}

func (f *fakeHermes) seed(provider string, entry storedEntry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pools[provider] = append(f.pools[provider], entry)
}

func (f *fakeHermes) insertFront(provider string, entry storedEntry) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pools[provider] = append([]storedEntry{entry}, f.pools[provider]...)
}

func (f *fakeHermes) relabel(id, label string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for provider := range f.pools {
		for i := range f.pools[provider] {
			if f.pools[provider][i].ID == id {
				f.pools[provider][i].Label = label
			}
		}
	}
}

func (f *fakeHermes) removeByID(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for provider, entries := range f.pools {
		kept := []storedEntry{}
		for _, entry := range entries {
			if entry.ID != id {
				kept = append(kept, entry)
			}
		}
		f.pools[provider] = kept
	}
}

func (f *fakeHermes) pool(provider string) []storedEntry {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]storedEntry(nil), f.pools[provider]...)
}

func (f *fakeHermes) find(provider, label string) *storedEntry {
	for _, entry := range f.pool(provider) {
		if entry.Label == label {
			copied := entry
			return &copied
		}
	}
	return nil
}

func (f *fakeHermes) counts() requestCounts {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.count
}

func (f *fakeHermes) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	switch {
	case r.URL.Path == "/auth/password-login":
		w.WriteHeader(http.StatusOK)
	case r.URL.Path == "/api/credentials/pool" && r.Method == http.MethodGet:
		providers := []map[string]any{}
		for provider, entries := range f.pools {
			if len(entries) == 0 {
				continue
			}
			rows := []map[string]any{}
			for i, entry := range entries {
				rows = append(rows, map[string]any{"index": i + 1, "id": entry.ID, "label": entry.Label, "auth_type": "api_key", "source": entry.Source, "token_preview": entry.Token[:2] + "..." + entry.Token[len(entry.Token)-2:]})
			}
			providers = append(providers, map[string]any{"provider": provider, "entries": rows})
		}
		writeJSON(w, http.StatusOK, map[string]any{"providers": providers})
	case r.URL.Path == "/api/credentials/pool" && r.Method == http.MethodPost:
		f.count.posts++
		var body struct {
			Provider string `json:"provider"`
			APIKey   string `json:"api_key"`
			Label    string `json:"label"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Provider == "" || body.APIKey == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "provider and api_key are required"})
			return
		}
		f.nextID++
		label := body.Label
		if label == "" {
			label = fmt.Sprintf("key #%d", len(f.pools[body.Provider])+1)
		}
		f.pools[body.Provider] = append(f.pools[body.Provider], storedEntry{ID: fmt.Sprintf("new%03d", f.nextID), Label: label, Source: "manual", Token: body.APIKey})
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "provider": body.Provider, "count": len(f.pools[body.Provider])})
	case strings.HasPrefix(r.URL.Path, "/api/credentials/pool/") && r.Method == http.MethodDelete:
		f.count.deletes++
		parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/credentials/pool/"), "/")
		index := 0
		if len(parts) == 2 {
			index, _ = strconv.Atoi(parts[1])
		}
		entries := f.pools[parts[0]]
		if index < 1 || index > len(entries) {
			writeJSON(w, http.StatusNotFound, map[string]any{"detail": "No pool entry at that index"})
			return
		}
		f.pools[parts[0]] = append(append([]storedEntry{}, entries[:index-1]...), entries[index:]...)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "provider": parts[0], "count": len(f.pools[parts[0]]), "cleaned": []string{}, "hints": []string{}})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Not found"})
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
