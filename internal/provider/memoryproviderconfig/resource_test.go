package memoryproviderconfig

import (
	"context"
	"encoding/json"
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
	secretVariable = "HERMES_TEST_MEMORY_SECRET"
	secretValue    = "hch-secret-0123456789-abcdef"
)

var mapType = tftypes.Map{ElementType: tftypes.String}

func TestSchemaContract(t *testing.T) {
	var metadata resource.MetadataResponse
	NewResource().Metadata(context.Background(), resource.MetadataRequest{}, &metadata)
	if metadata.TypeName != "hermes_memory_provider_config" {
		t.Fatalf("type name = %q", metadata.TypeName)
	}
	var response resource.SchemaResponse
	NewResource().Schema(context.Background(), resource.SchemaRequest{}, &response)
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "profile", "provider_name", "values", "secret_env", "value_version"} {
		attribute, ok := response.Schema.Attributes[name]
		if !ok {
			t.Fatalf("schema is missing %q", name)
		}
		if attribute.GetDescription() == "" && name != "id" {
			t.Fatalf("attribute %q has no description", name)
		}
	}
	for _, name := range []string{"secret", "secrets", "api_key", "token"} {
		if _, ok := response.Schema.Attributes[name]; ok {
			t.Fatalf("schema must not carry %q", name)
		}
	}
}

func TestMemoryProviderConfigLifecycle(t *testing.T) {
	t.Setenv(secretVariable, secretValue)
	fake, client := newFakeHermes(t)
	instance := &Resource{client: client}

	state, diagnostics := createResource(t, instance, plan(nil))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if fake.secret() != secretValue || fake.stored("base_url") != "https://memory.example.test" || attribute(t, state, "id") != "assistant:honcho" {
		t.Fatalf("created: secret set = %v, base_url = %q, id = %q", fake.secret() != "", fake.stored("base_url"), attribute(t, state, "id"))
	}
	if strings.Contains(state.Raw.String(), secretValue) || strings.Contains(state.Raw.String(), "hch-") {
		t.Fatal("state contains the secret or a fragment of it")
	}

	// Read shows no diff: the reported values match what the plan wrote, and the
	// secret is reported as set.
	before := state.Raw.String()
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed {
		t.Fatalf("Read: removed = %v, diagnostics = %v", removed, diagnostics)
	}
	if state.Raw.String() != before {
		t.Fatalf("Read changed the state:\nbefore %s\nafter  %s", before, state.Raw.String())
	}
	if strings.Contains(state.Raw.String(), secretValue) {
		t.Fatal("state after Read contains the secret")
	}

	// Changing a plain value does not send the secret again.
	fake.resetPuts()
	changed := plan(map[string]tftypes.Value{
		"id":     text("assistant:honcho"),
		"values": stringMap(map[string]string{"base_url": "https://other.example.test", "enabled": "false", "peers": "3"}),
	})
	state, diagnostics = updateResource(t, instance, state, changed)
	if diagnostics.HasError() || fake.stored("base_url") != "https://other.example.test" {
		t.Fatalf("Update: base_url = %q, diagnostics = %v", fake.stored("base_url"), diagnostics)
	}
	if fake.lastPutHas("api_key") {
		t.Fatal("a plain value change sent the secret again")
	}

	// A new value_version sends the rotated secret.
	t.Setenv(secretVariable, "rotated-secret-value-9999")
	fake.resetPuts()
	rotated := plan(map[string]tftypes.Value{
		"id":            text("assistant:honcho"),
		"values":        stringMap(map[string]string{"base_url": "https://other.example.test", "enabled": "false", "peers": "3"}),
		"value_version": text("2"),
	})
	state, diagnostics = updateResource(t, instance, state, rotated)
	if diagnostics.HasError() || fake.secret() != "rotated-secret-value-9999" || !fake.lastPutHas("api_key") {
		t.Fatalf("Update with a new value_version: secret = %q, diagnostics = %v", fake.secret(), diagnostics)
	}
	if strings.Contains(state.Raw.String(), "rotated-secret-value-9999") {
		t.Fatal("state contains the rotated secret")
	}

	// Drift in a plain value shows up in the state.
	fake.set("base_url", "https://drifted.example.test")
	state, _, diagnostics = readResource(instance, state)
	if diagnostics.HasError() || !strings.Contains(state.Raw.String(), "https://drifted.example.test") {
		t.Fatalf("Read did not report the drifted value: %v", diagnostics)
	}

	// A secret that Hermes no longer holds makes the next plan send it again.
	fake.clearSecret()
	state, _, diagnostics = readResource(instance, state)
	if diagnostics.HasError() || attribute(t, state, "value_version") != secretNotSetMarker {
		t.Fatalf("Read of a missing secret: value_version = %q, diagnostics = %v", attribute(t, state, "value_version"), diagnostics)
	}

	// Destroy forgets with a warning and calls nothing.
	fake.resetPuts()
	response := resource.DeleteResponse{State: state}
	instance.Delete(context.Background(), resource.DeleteRequest{State: state}, &response)
	if response.Diagnostics.HasError() || response.Diagnostics.WarningsCount() != 1 || fake.requests() != 0 {
		t.Fatalf("Delete: diagnostics = %v, requests = %d", response.Diagnostics, fake.requests())
	}
}

func TestMemoryProviderConfigReadRemovesAnUnknownProvider(t *testing.T) {
	_, client := newFakeHermes(t)
	instance := &Resource{client: client}
	state := stateFor(t, plan(map[string]tftypes.Value{
		"id":            text("assistant:unknown"),
		"provider_name": text("unknown"),
	}))
	if _, removed, diagnostics := readResource(instance, state); diagnostics.HasError() || !removed {
		t.Fatalf("Read of an unknown provider: removed = %v, diagnostics = %v", removed, diagnostics)
	}
}

func TestMemoryProviderConfigRefusesUnsafeOrIncompletePlans(t *testing.T) {
	t.Setenv(secretVariable, secretValue)
	t.Setenv("HERMES_TEST_MEMORY_MASKED", "«redacted:hch-...cdef»")
	cases := []struct {
		name      string
		overrides map[string]tftypes.Value
	}{
		{"invalid profile", map[string]tftypes.Value{"profile": text("../assistant")}},
		{"invalid provider name", map[string]tftypes.Value{"provider_name": text("../honcho")}},
		{"unknown provider", map[string]tftypes.Value{"provider_name": text("unknown")}},
		{"unknown value key", map[string]tftypes.Value{"values": stringMap(map[string]string{"nope": "x"})}},
		{"secret field in values", map[string]tftypes.Value{"values": stringMap(map[string]string{"api_key": "x"})}},
		{"plain field in secret_env", map[string]tftypes.Value{"secret_env": stringMap(map[string]string{"base_url": secretVariable})}},
		{"unknown secret key", map[string]tftypes.Value{"secret_env": stringMap(map[string]string{"nope": secretVariable})}},
		{"key in both maps", map[string]tftypes.Value{"values": stringMap(map[string]string{"api_key": "x"})}},
		{"unset secret variable", map[string]tftypes.Value{"secret_env": stringMap(map[string]string{"api_key": "HERMES_TEST_MEMORY_UNSET"})}},
		{"invalid secret variable name", map[string]tftypes.Value{"secret_env": stringMap(map[string]string{"api_key": "A-B"})}},
		{"masked placeholder as secret", map[string]tftypes.Value{"secret_env": stringMap(map[string]string{"api_key": "HERMES_TEST_MEMORY_MASKED"})}},
		{"nothing to set", map[string]tftypes.Value{"values": tftypes.NewValue(mapType, nil), "secret_env": tftypes.NewValue(mapType, nil)}},
	}
	for _, test := range cases {
		fake, client := newFakeHermes(t)
		if _, diagnostics := createResource(t, &Resource{client: client}, plan(test.overrides)); !diagnostics.HasError() || fake.puts() != 0 {
			t.Fatalf("%s: diagnostics = %v, puts = %d; want an error and no write", test.name, diagnostics, fake.puts())
		}
	}
}

func TestMemoryProviderConfigImport(t *testing.T) {
	_, client := newFakeHermes(t)
	instance := &Resource{client: client}

	response := resource.ImportStateResponse{State: stateFor(t, nil)}
	instance.ImportState(context.Background(), resource.ImportStateRequest{ID: "assistant:honcho"}, &response)
	if response.Diagnostics.HasError() || attribute(t, response.State, "profile") != "assistant" || attribute(t, response.State, "provider_name") != "honcho" {
		t.Fatalf("import state = %q/%q, diagnostics = %v", attribute(t, response.State, "profile"), attribute(t, response.State, "provider_name"), response.Diagnostics)
	}
	for _, invalid := range []string{"", "honcho", "assistant:", ":honcho", "Assistant:honcho", "assistant:../x"} {
		response = resource.ImportStateResponse{State: stateFor(t, nil)}
		instance.ImportState(context.Background(), resource.ImportStateRequest{ID: invalid}, &response)
		if !response.Diagnostics.HasError() {
			t.Fatalf("import of %q succeeded, want an error", invalid)
		}
	}
}

func text(value string) tftypes.Value { return tftypes.NewValue(tftypes.String, value) }

func stringMap(values map[string]string) tftypes.Value {
	elements := map[string]tftypes.Value{}
	for key, value := range values {
		elements[key] = text(value)
	}
	return tftypes.NewValue(mapType, elements)
}

// plan is a create plan as Terraform would send it: computed values unknown,
// optional values null unless overridden.
func plan(overrides map[string]tftypes.Value) map[string]tftypes.Value {
	values := map[string]tftypes.Value{
		"id":            tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"profile":       text("assistant"),
		"provider_name": text("honcho"),
		"values":        stringMap(map[string]string{"base_url": "https://memory.example.test", "enabled": "true", "peers": "3"}),
		"secret_env":    stringMap(map[string]string{"api_key": secretVariable}),
		"value_version": tftypes.NewValue(tftypes.String, nil),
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

// fakeHermes is an in-memory stand-in for the memory provider config routes of
// one provider, "honcho". Like Hermes it reports a secret field with an empty
// value and only whether it is set, reports a boolean as a JSON boolean and a
// number as a string, and answers an unknown provider with an empty field list.
type fakeHermes struct {
	mu       sync.Mutex
	values   map[string]any
	key      string
	putN     int
	requestN int
	lastPut  map[string]string
}

func newFakeHermes(t *testing.T) (*fakeHermes, *hermes.Client) {
	t.Helper()
	fake := &fakeHermes{values: map[string]any{}}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	client, err := hermes.NewClient(server.URL, "terraform", "not-a-real-password")
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return fake, client
}

func (f *fakeHermes) secret() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.key
}

func (f *fakeHermes) clearSecret() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.key = ""
}

func (f *fakeHermes) stored(key string) any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.values[key]
}

func (f *fakeHermes) set(key string, value any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.values[key] = value
}

func (f *fakeHermes) puts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.putN
}

func (f *fakeHermes) requests() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.requestN
}

func (f *fakeHermes) resetPuts() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.putN, f.requestN, f.lastPut = 0, 0, nil
}

func (f *fakeHermes) lastPutHas(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.lastPut[key]
	return ok
}

func (f *fakeHermes) fields() []map[string]any {
	peers := ""
	if value, ok := f.values["peers"].(float64); ok {
		peers = strconv.FormatFloat(value, 'f', -1, 64)
	}
	enabled := f.values["enabled"]
	if enabled == nil {
		enabled = false
	}
	baseURL, _ := f.values["base_url"].(string)
	return []map[string]any{
		{"key": "api_key", "kind": "secret", "value": "", "is_set": f.key != ""},
		{"key": "base_url", "kind": "text", "value": baseURL, "is_set": baseURL != ""},
		{"key": "enabled", "kind": "boolean", "value": enabled, "is_set": true},
		{"key": "peers", "kind": "integer", "value": peers, "is_set": peers != ""},
	}
}

func (f *fakeHermes) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	switch {
	case r.URL.Path == "/auth/password-login":
		w.WriteHeader(http.StatusOK)
		return
	case r.URL.Path == "/api/memory/providers/honcho/config" && r.Method == http.MethodGet:
		f.requestN++
		writeJSON(w, http.StatusOK, map[string]any{"name": "honcho", "label": "Honcho", "fields": f.fields()})
	case r.URL.Path == "/api/memory/providers/honcho/config" && r.Method == http.MethodPut:
		f.requestN++
		var body struct {
			Values map[string]string `json:"values"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "invalid"})
			return
		}
		f.putN++
		f.lastPut = body.Values
		for key, value := range body.Values {
			switch key {
			case "api_key":
				f.key = value
			case "enabled":
				f.values[key] = value == "true"
			case "peers":
				number, err := strconv.ParseFloat(value, 64)
				if err != nil {
					writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "Invalid numeric value for 'peers'"})
					return
				}
				f.values[key] = number
			default:
				f.values[key] = value
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "active": "honcho"})
	case strings.HasPrefix(r.URL.Path, "/api/memory/providers/") && strings.HasSuffix(r.URL.Path, "/config") && r.Method == http.MethodGet:
		f.requestN++
		writeJSON(w, http.StatusOK, map[string]any{"name": "unknown", "label": "unknown", "fields": []any{}})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Not found"})
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
