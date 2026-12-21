package envvar

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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
	valueVariable = "HERMES_TEST_ENV_VAR_VALUE"
	secretValue   = "sk-test-0123456789-abcdef"
)

func TestSchemaContract(t *testing.T) {
	var metadata resource.MetadataResponse
	NewResource().Metadata(context.Background(), resource.MetadataRequest{}, &metadata)
	if metadata.TypeName != "hermes_env_var" {
		t.Fatalf("type name = %q", metadata.TypeName)
	}
	var response resource.SchemaResponse
	NewResource().Schema(context.Background(), resource.SchemaRequest{}, &response)
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "profile", "key", "value_env", "value_version"} {
		attribute, ok := response.Schema.Attributes[name]
		if !ok {
			t.Fatalf("env var schema is missing %q", name)
		}
		if attribute.GetDescription() == "" && name != "id" {
			t.Fatalf("attribute %q has no description", name)
		}
	}
	for _, name := range []string{"value", "secret", "redacted_value"} {
		if _, ok := response.Schema.Attributes[name]; ok {
			t.Fatalf("env var schema must not carry %q", name)
		}
	}
}

func TestEnvVarLifecycle(t *testing.T) {
	t.Setenv(valueVariable, secretValue)
	fake, client := newFakeHermes(t)
	instance := &Resource{client: client}

	state, diagnostics := createResource(t, instance, plan(nil))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if fake.value("OPENROUTER_API_KEY") != secretValue || attribute(t, state, "id") != "assistant:OPENROUTER_API_KEY" {
		t.Fatalf("created: stored = %q, id = %q", fake.value("OPENROUTER_API_KEY"), attribute(t, state, "id"))
	}
	if strings.Contains(state.Raw.String(), secretValue) || strings.Contains(state.Raw.String(), "sk-t") {
		t.Fatal("state contains the value or a fragment of it")
	}

	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed {
		t.Fatalf("Read: removed = %v, diagnostics = %v", removed, diagnostics)
	}
	if strings.Contains(state.Raw.String(), "sk-t") || strings.Contains(state.Raw.String(), "redacted") {
		t.Fatal("state after Read contains the masked preview Hermes returns")
	}

	t.Setenv(valueVariable, "rotated-secret-value")
	state, diagnostics = updateResource(t, instance, state, plan(map[string]tftypes.Value{"id": text("assistant:OPENROUTER_API_KEY"), "value_version": text("2")}))
	if diagnostics.HasError() || fake.value("OPENROUTER_API_KEY") != "rotated-secret-value" {
		t.Fatalf("Update: stored = %q, diagnostics = %v", fake.value("OPENROUTER_API_KEY"), diagnostics)
	}
	if strings.Contains(state.Raw.String(), "rotated-secret-value") {
		t.Fatal("state contains the rotated value")
	}

	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete diagnostics: %v", diagnostics)
	}
	if fake.has("OPENROUTER_API_KEY") {
		t.Fatal("destroy left the variable in place")
	}
	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete of an already missing variable: %v", diagnostics)
	}
	if _, removed, diagnostics = readResource(instance, state); diagnostics.HasError() || !removed {
		t.Fatalf("Read of a missing variable: removed = %v, diagnostics = %v", removed, diagnostics)
	}
	if fake.reveals() != 0 {
		t.Fatal("the provider called the reveal route")
	}
}

func TestEnvVarReadTreatsAnUnsetCatalogVariableAsMissing(t *testing.T) {
	_, client := newFakeHermes(t)
	instance := &Resource{client: client}
	state := stateFor(t, map[string]tftypes.Value{
		"id":            text("assistant:OPENAI_API_KEY"),
		"profile":       text("assistant"),
		"key":           text("OPENAI_API_KEY"),
		"value_env":     text(valueVariable),
		"value_version": tftypes.NewValue(tftypes.String, nil),
	})
	if _, removed, diagnostics := readResource(instance, state); diagnostics.HasError() || !removed {
		t.Fatalf("Read of an unset catalog variable: removed = %v, diagnostics = %v", removed, diagnostics)
	}
}

func TestEnvVarRefusesUnsafeOrIncompletePlans(t *testing.T) {
	t.Setenv(valueVariable, secretValue)
	t.Setenv("HERMES_TEST_ENV_VAR_MASKED", "«redacted:sk-t...cdef»")
	cases := []struct {
		name      string
		overrides map[string]tftypes.Value
	}{
		{"invalid key", map[string]tftypes.Value{"key": text("1BAD")}},
		{"key with equals sign", map[string]tftypes.Value{"key": text("A=B")}},
		{"empty key", map[string]tftypes.Value{"key": text("")}},
		{"invalid profile", map[string]tftypes.Value{"profile": text("../assistant")}},
		{"unset value variable", map[string]tftypes.Value{"value_env": text("HERMES_TEST_ENV_VAR_UNSET")}},
		{"blank value variable", map[string]tftypes.Value{"value_env": text(" ")}},
		{"value variable with a dash", map[string]tftypes.Value{"value_env": text("A-B")}},
		{"masked placeholder as value", map[string]tftypes.Value{"value_env": text("HERMES_TEST_ENV_VAR_MASKED")}},
	}
	for _, test := range cases {
		fake, client := newFakeHermes(t)
		if _, diagnostics := createResource(t, &Resource{client: client}, plan(test.overrides)); !diagnostics.HasError() || fake.writes() != 0 {
			t.Fatalf("%s: diagnostics = %v, writes = %d; want an error and no request", test.name, diagnostics, fake.writes())
		}
	}
}

func TestEnvVarImport(t *testing.T) {
	_, client := newFakeHermes(t)
	instance := &Resource{client: client}

	response := resource.ImportStateResponse{State: stateFor(t, nil)}
	instance.ImportState(context.Background(), resource.ImportStateRequest{ID: "assistant:OPENROUTER_API_KEY"}, &response)
	if response.Diagnostics.HasError() || attribute(t, response.State, "profile") != "assistant" || attribute(t, response.State, "key") != "OPENROUTER_API_KEY" {
		t.Fatalf("import state = %q/%q, diagnostics = %v", attribute(t, response.State, "profile"), attribute(t, response.State, "key"), response.Diagnostics)
	}
	for _, invalid := range []string{"", "OPENROUTER_API_KEY", "assistant:", ":KEY", "Assistant:KEY", "assistant:1KEY", "assistant:A B"} {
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
		"key":           text("OPENROUTER_API_KEY"),
		"value_env":     text(valueVariable),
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

func deleteResource(instance *Resource, state tfsdk.State) diag.Diagnostics {
	response := resource.DeleteResponse{State: state}
	instance.Delete(context.Background(), resource.DeleteRequest{State: state}, &response)
	return response.Diagnostics
}

// fakeHermes is an in-memory stand-in for the dashboard env routes. Like
// Hermes it lists catalog variables that are not set, returns a masked
// preview with the head and tail of a value, and answers 404 when a delete
// finds nothing.
type fakeHermes struct {
	mu      sync.Mutex
	values  map[string]string
	writeN  int
	revealN int
}

func newFakeHermes(t *testing.T) (*fakeHermes, *hermes.Client) {
	t.Helper()
	fake := &fakeHermes{values: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	client, err := hermes.NewClient(server.URL, "terraform", "not-a-real-password")
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return fake, client
}

func (f *fakeHermes) value(key string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.values[key]
}

func (f *fakeHermes) has(key string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.values[key]
	return ok
}

func (f *fakeHermes) writes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writeN
}

func (f *fakeHermes) reveals() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.revealN
}

func (f *fakeHermes) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	var body struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}
	switch {
	case r.URL.Path == "/auth/password-login":
		w.WriteHeader(http.StatusOK)
	case r.URL.Path == "/api/env/reveal":
		f.revealN++
		writeJSON(w, http.StatusInternalServerError, map[string]any{"detail": "reveal must not be called"})
	case r.URL.Path == "/api/env" && r.Method == http.MethodGet:
		rows := map[string]any{"OPENAI_API_KEY": map[string]any{"is_set": false, "redacted_value": nil, "category": "provider"}}
		for key, value := range f.values {
			rows[key] = map[string]any{"is_set": value != "", "redacted_value": "«redacted:" + value[:4] + "..." + value[len(value)-4:] + "»", "category": "custom"}
		}
		writeJSON(w, http.StatusOK, rows)
	case r.URL.Path == "/api/env" && r.Method == http.MethodPut:
		f.writeN++
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Key == "" || strings.HasPrefix(body.Value, "«redacted") || len(body.Value) < 12 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "invalid"})
			return
		}
		f.values[body.Key] = body.Value
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "key": body.Key, "config_updates": []string{}})
	case r.URL.Path == "/api/env" && r.Method == http.MethodDelete:
		f.writeN++
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "invalid"})
			return
		}
		if _, ok := f.values[body.Key]; !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"detail": body.Key + " not found in .env"})
			return
		}
		delete(f.values, body.Key)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "found": true})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Not found"})
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
