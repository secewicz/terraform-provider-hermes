package delegation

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

const keyVariable = "HERMES_TEST_DELEGATION_KEY"

var toolsetsType = tftypes.List{ElementType: tftypes.String}

var routeType = objectOf(tftypes.String, []string{"name", "description", "provider", "model", "base_url", "api_mode", "api_key_env", "reasoning_effort", "service_tier", "label", "instructions", "request_overrides_json", "fallback_providers_json"}, "toolsets", toolsetsType)

var modelMapType = objectOf(tftypes.String, []string{"default"}, "options", tftypes.List{ElementType: routeType})

var profileEntryType = objectOf(tftypes.String, []string{"name", "description"}, "", nil)

var profileRoutesTf = objectOf(tftypes.String, []string{"default"}, "profiles", tftypes.List{ElementType: profileEntryType})

// objectOf builds an object type from attributes that share one type plus,
// optionally, one more attribute of another type.
func objectOf(shared tftypes.Type, names []string, extraName string, extra tftypes.Type) tftypes.Object {
	attributes := map[string]tftypes.Type{}
	for _, name := range names {
		attributes[name] = shared
	}
	if extraName != "" {
		attributes[extraName] = extra
	}
	return tftypes.Object{AttributeTypes: attributes}
}

func TestSchemaContract(t *testing.T) {
	var metadata resource.MetadataResponse
	NewResource().Metadata(context.Background(), resource.MetadataRequest{}, &metadata)
	if metadata.TypeName != "hermes_delegation_routing" {
		t.Fatalf("type name = %q", metadata.TypeName)
	}
	var response resource.SchemaResponse
	NewResource().Schema(context.Background(), resource.SchemaRequest{}, &response)
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "profile", "backend", "blocked_reason", "model_map", "profile_routes"} {
		if _, ok := response.Schema.Attributes[name]; !ok {
			t.Fatalf("delegation routing schema is missing %q", name)
		}
	}
	if _, ok := response.Schema.Attributes["api_key"]; ok {
		t.Fatal("schema must not carry an API key")
	}
}

func TestDelegationRoutingLifecycle(t *testing.T) {
	t.Setenv(keyVariable, "sk-route-secret")
	fake, client := newFakeHermes(t)
	instance := &Resource{client: client}

	firstOverrides := map[string]tftypes.Value{}
	firstOverrides["api_key_env"] = text(keyVariable)
	firstOverrides["reasoning_effort"] = text("low")
	firstOverrides["toolsets"] = list("web", "files")
	firstOverrides["request_overrides_json"] = text("{ \"temperature\": 0.2,\n  \"extra_body\": {\"top_k\": 40} }")
	firstOverrides["fallback_providers_json"] = text(`[ {"provider": "openrouter", "model": "backup"} ]`)
	first := routeValue("fast", "Quick answers", "openrouter", "small-model", firstOverrides)
	second := routeValue("deep", "Hard problems", "openrouter", "large-model", nil)
	created := map[string]tftypes.Value{}
	created["backend"] = text("model_map")
	created["model_map"] = modelMapValue("fast", first, second)
	created["profile_routes"] = profileRoutesValue("assistant", profileEntry("assistant", "General helper"))
	state, diagnostics := createResource(t, instance, plan(created))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	stored := fake.snapshot()
	if stored.Backend != "model_map" || len(stored.Options) != 2 || stored.Options[0]["api_key"] != "sk-route-secret" || stored.Default != "fast" {
		t.Fatalf("stored routing = %#v", stored)
	}
	if len(stored.Profiles) != 1 || stored.ProfileDefault != "assistant" {
		t.Fatalf("stored profile routes = %#v", stored)
	}
	overrides, isObject := stored.Options[0]["request_overrides"].(map[string]any)
	if !isObject || overrides["temperature"] != 0.2 {
		t.Fatalf("request_overrides sent as %#v, want the decoded JSON object", stored.Options[0]["request_overrides"])
	}
	fallbacks, isArray := stored.Options[0]["fallback_providers"].([]any)
	if !isArray || len(fallbacks) != 1 {
		t.Fatalf("fallback_providers sent as %#v, want the decoded JSON array", stored.Options[0]["fallback_providers"])
	}
	if _, present := stored.Options[1]["request_overrides"]; present {
		t.Fatal("an omitted request_overrides_json must not be sent")
	}
	if attribute(t, state, "id") != "assistant" || attribute(t, state, "backend") != "model_map" || attribute(t, state, "blocked_reason") != "" {
		t.Fatalf("created state: id = %q, backend = %q", attribute(t, state, "id"), attribute(t, state, "backend"))
	}
	if strings.Contains(state.Raw.String(), "sk-route-secret") {
		t.Fatal("state contains the route API key")
	}
	if !strings.Contains(state.Raw.String(), keyVariable) {
		t.Fatal("state lost the api_key_env name")
	}

	// A refresh must not report a diff: the redacted preview Hermes returns is ignored.
	refreshed, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || !refreshed.Raw.Equal(state.Raw) {
		t.Fatalf("Read changed state: removed = %v, diagnostics = %v\nbefore %s\nafter  %s", removed, diagnostics, state.Raw, refreshed.Raw)
	}

	// Dropping a route and the key variable replaces the block as a whole.
	changed := map[string]tftypes.Value{}
	changed["id"] = text("assistant")
	changed["backend"] = text("model_map")
	changed["model_map"] = modelMapValue("", second)
	state, diagnostics = updateResource(t, instance, state, plan(changed))
	if diagnostics.HasError() {
		t.Fatalf("Update diagnostics: %v", diagnostics)
	}
	stored = fake.snapshot()
	if len(stored.Options) != 1 || stored.Options[0]["name"] != "deep" || stored.Default != "" {
		t.Fatalf("updated routing = %#v", stored)
	}
	if len(stored.Profiles) != 1 {
		t.Fatal("an omitted profile_routes block must stay unmanaged")
	}

	state, removed, diagnostics = readResource(instance, state)
	if diagnostics.HasError() || removed {
		t.Fatalf("Read: removed = %v, diagnostics = %v", removed, diagnostics)
	}
	diagnostics = deleteResource(instance, state)
	if diagnostics.HasError() || diagnostics.WarningsCount() != 1 {
		t.Fatalf("Delete diagnostics: %v", diagnostics)
	}
	if fake.snapshot().Backend != "model_map" || len(fake.snapshot().Options) != 1 {
		t.Fatal("destroy must leave Hermes untouched")
	}
}

func TestDelegationRoutingRefusesInvalidPlans(t *testing.T) {
	t.Setenv(keyVariable, "sk-route-secret")
	good := func(overrides map[string]tftypes.Value) tftypes.Value {
		return routeValue("fast", "Quick", "openrouter", "m", overrides)
	}
	withModelMap := func(defaultRoute string, values ...tftypes.Value) map[string]tftypes.Value {
		return map[string]tftypes.Value{"model_map": modelMapValue(defaultRoute, values...)}
	}
	noProvider := map[string]tftypes.Value{"provider": tftypes.NewValue(tftypes.String, nil)}
	cases := map[string]map[string]tftypes.Value{}
	cases["invalid profile"] = map[string]tftypes.Value{"profile": text("../x")}
	cases["invalid backend"] = map[string]tftypes.Value{"backend": text("Model Map")}
	cases["duplicate route"] = withModelMap("", good(nil), good(nil))
	cases["no provider"] = withModelMap("", good(noProvider))
	cases["blank description"] = withModelMap("", good(map[string]tftypes.Value{"description": text(" ")}))
	cases["padded instructions"] = withModelMap("", good(map[string]tftypes.Value{"instructions": text("be brief\n")}))
	cases["unknown effort"] = withModelMap("", good(map[string]tftypes.Value{"reasoning_effort": text("extreme")}))
	cases["unknown tier"] = withModelMap("", good(map[string]tftypes.Value{"service_tier": text("turbo")}))
	cases["unset key variable"] = withModelMap("", good(map[string]tftypes.Value{"api_key_env": text("HERMES_TEST_DELEGATION_UNSET")}))
	cases["overrides not an object"] = withModelMap("", good(map[string]tftypes.Value{"request_overrides_json": text(`["a"]`)}))
	cases["overrides invalid json"] = withModelMap("", good(map[string]tftypes.Value{"request_overrides_json": text(`{"a":`)}))
	cases["fallbacks not an array"] = withModelMap("", good(map[string]tftypes.Value{"fallback_providers_json": text(`{"provider":"x"}`)}))
	cases["fallbacks blank"] = withModelMap("", good(map[string]tftypes.Value{"fallback_providers_json": text("  ")}))
	cases["default not listed"] = withModelMap("missing", good(nil))
	cases["duplicate profile"] = map[string]tftypes.Value{"profile_routes": profileRoutesValue("", profileEntry("assistant", ""), profileEntry("assistant", ""))}
	for name, overrides := range cases {
		fake, client := newFakeHermes(t)
		if _, diagnostics := createResource(t, &Resource{client: client}, plan(overrides)); !diagnostics.HasError() || fake.writes() != 0 {
			t.Fatalf("%s: diagnostics = %v, writes = %d; want an error and no write", name, diagnostics, fake.writes())
		}
	}
}

func TestDelegationBackendRefusedByHermes(t *testing.T) {
	fake, client := newFakeHermes(t)
	_, diagnostics := createResource(t, &Resource{client: client}, plan(map[string]tftypes.Value{"backend": text("ghost")}))
	if !diagnostics.HasError() || fake.snapshot().Backend != "default" {
		t.Fatalf("unrunnable backend: diagnostics = %v, backend = %q", diagnostics, fake.snapshot().Backend)
	}
}

func TestDelegationRoutingImport(t *testing.T) {
	_, client := newFakeHermes(t)
	instance := &Resource{client: client}

	response := resource.ImportStateResponse{State: stateFor(t, nil)}
	instance.ImportState(context.Background(), resource.ImportStateRequest{ID: "assistant"}, &response)
	if response.Diagnostics.HasError() || attribute(t, response.State, "profile") != "assistant" || attribute(t, response.State, "id") != "assistant" {
		t.Fatalf("import state: diagnostics = %v", response.Diagnostics)
	}
	for _, invalid := range []string{"", "Assistant", "a/b", "assistant:x"} {
		response = resource.ImportStateResponse{State: stateFor(t, nil)}
		instance.ImportState(context.Background(), resource.ImportStateRequest{ID: invalid}, &response)
		if !response.Diagnostics.HasError() {
			t.Fatalf("import of %q succeeded, want an error", invalid)
		}
	}
}

func text(value string) tftypes.Value { return tftypes.NewValue(tftypes.String, value) }

func list(values ...string) tftypes.Value {
	elements := make([]tftypes.Value, 0, len(values))
	for _, value := range values {
		elements = append(elements, text(value))
	}
	return tftypes.NewValue(toolsetsType, elements)
}

func routeValue(name, description, provider, model string, overrides map[string]tftypes.Value) tftypes.Value {
	null := tftypes.NewValue(tftypes.String, nil)
	values := map[string]tftypes.Value{}
	for _, key := range []string{"base_url", "api_mode", "api_key_env", "reasoning_effort", "service_tier", "label", "instructions", "request_overrides_json", "fallback_providers_json"} {
		values[key] = null
	}
	values["name"] = text(name)
	values["description"] = text(description)
	values["provider"] = text(provider)
	values["model"] = text(model)
	values["toolsets"] = tftypes.NewValue(toolsetsType, nil)
	for key, value := range overrides {
		values[key] = value
	}
	return tftypes.NewValue(routeType, values)
}

func modelMapValue(defaultRoute string, routes ...tftypes.Value) tftypes.Value {
	chosen := tftypes.NewValue(tftypes.String, nil)
	if defaultRoute != "" {
		chosen = text(defaultRoute)
	}
	options := tftypes.NewValue(tftypes.List{ElementType: routeType}, routes)
	return tftypes.NewValue(modelMapType, map[string]tftypes.Value{"default": chosen, "options": options})
}

func profileRoutesValue(defaultProfile string, entries ...tftypes.Value) tftypes.Value {
	chosen := tftypes.NewValue(tftypes.String, nil)
	if defaultProfile != "" {
		chosen = text(defaultProfile)
	}
	profiles := tftypes.NewValue(tftypes.List{ElementType: profileEntryType}, entries)
	return tftypes.NewValue(profileRoutesTf, map[string]tftypes.Value{"default": chosen, "profiles": profiles})
}

func profileEntry(name, description string) tftypes.Value {
	entry := tftypes.NewValue(tftypes.String, nil)
	if description != "" {
		entry = text(description)
	}
	return tftypes.NewValue(profileEntryType, map[string]tftypes.Value{"name": text(name), "description": entry})
}

// plan is a create plan as Terraform would send it: computed values unknown,
// optional values null unless overridden.
func plan(overrides map[string]tftypes.Value) map[string]tftypes.Value {
	values := map[string]tftypes.Value{}
	values["id"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	values["profile"] = text("assistant")
	values["backend"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	values["blocked_reason"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	values["model_map"] = tftypes.NewValue(modelMapType, nil)
	values["profile_routes"] = tftypes.NewValue(profileRoutesTf, nil)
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

type snapshot struct {
	Backend        string
	Options        []map[string]any
	Default        string
	Profiles       []map[string]any
	ProfileDefault string
}

// fakeHermes is an in-memory stand-in for the delegation routes. Like Hermes
// it replaces each block wholesale, refuses unknown profiles and backends,
// and returns a redacted preview in place of an API key.
type fakeHermes struct {
	mu    sync.Mutex
	state snapshot
	puts  int
}

func newFakeHermes(t *testing.T) (*fakeHermes, *hermes.Client) {
	t.Helper()
	fake := &fakeHermes{state: snapshot{Backend: "default"}}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	client, err := hermes.NewClient(server.URL, "terraform", "not-a-real-password")
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return fake, client
}

func (f *fakeHermes) snapshot() snapshot {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.state
}

func (f *fakeHermes) writes() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.puts
}

func (f *fakeHermes) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	switch {
	case r.URL.Path == "/auth/password-login":
		w.WriteHeader(http.StatusOK)
	case r.URL.Path == "/api/delegation/routing" && r.Method == http.MethodGet:
		options := []map[string]any{}
		for _, option := range f.state.Options {
			row := map[string]any{}
			for key, value := range option {
				row[key] = value
			}
			if row["api_key"] != nil {
				row["api_key"] = "«redacted:sk-…ret»"
			}
			options = append(options, row)
		}
		profiles := f.state.Profiles
		if profiles == nil {
			profiles = []map[string]any{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"configured":     f.state.Backend,
			"blocked_reason": nil,
			"backends":       []any{},
			"model_map":      map[string]any{"options": options, "default": nullIfEmpty(f.state.Default)},
			"profile_routes": map[string]any{"profiles": profiles, "default": nullIfEmpty(f.state.ProfileDefault)},
			"profiles":       []string{"default", "assistant"},
		})
	case r.URL.Path == "/api/delegation/backend" && r.Method == http.MethodPut:
		f.puts++
		var body struct {
			Backend string `json:"backend"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": "invalid body"})
			return
		}
		if body.Backend != "default" && body.Backend != "model_map" && body.Backend != "profile_routes" {
			writeJSON(w, http.StatusConflict, map[string]any{"detail": "cannot run"})
			return
		}
		f.state.Backend = body.Backend
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case r.URL.Path == "/api/delegation/backends/model_map" && r.Method == http.MethodPut:
		f.puts++
		var body struct {
			Options []map[string]any `json:"options"`
			Default string           `json:"default"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Options == nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": "invalid body"})
			return
		}
		f.state.Options, f.state.Default = body.Options, body.Default
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case r.URL.Path == "/api/delegation/backends/profile_routes" && r.Method == http.MethodPut:
		f.puts++
		var body struct {
			Profiles []map[string]any `json:"profiles"`
			Default  string           `json:"default"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Profiles == nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": "invalid body"})
			return
		}
		for _, entry := range body.Profiles {
			if entry["name"] != "default" && entry["name"] != "assistant" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "Profile does not exist."})
				return
			}
		}
		f.state.Profiles, f.state.ProfileDefault = body.Profiles, body.Default
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Not found"})
	}
}

func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func TestJSONStateIgnoresFormatting(t *testing.T) {
	prior := types.StringValue("{ \"b\": 1,\n \"a\": [1, 2] }")
	if got := jsonState(prior, json.RawMessage(`{"a":[1,2],"b":1}`)); !got.Equal(prior) {
		t.Fatalf("equal JSON changed state to %s", got)
	}
	if got := jsonState(prior, json.RawMessage(`{"a":[2,1],"b":1}`)); got.ValueString() != `{"a":[2,1],"b":1}` {
		t.Fatalf("different JSON = %s, want the remote value", got)
	}
	if got := jsonState(types.StringNull(), nil); !got.IsNull() {
		t.Fatalf("absent value = %s, want null", got)
	}
	if got := jsonState(types.StringNull(), json.RawMessage(`[]`)); !got.IsNull() {
		t.Fatalf("empty array with nothing configured = %s, want null", got)
	}
	if got := jsonState(prior, nil); !got.IsNull() {
		t.Fatalf("value Hermes dropped = %s, want null so drift shows", got)
	}
	empty := types.StringValue("{}")
	if got := jsonState(empty, nil); !got.Equal(empty) {
		t.Fatalf("configured empty object = %s, want it kept", got)
	}
}

func TestJSONTextValidation(t *testing.T) {
	if raw, err := jsonText("x", types.StringNull(), '{'); raw != nil || err != nil {
		t.Fatalf("null = %s, %v; want nothing", raw, err)
	}
	if _, err := jsonText("x", types.StringValue(`{"a":1}`), '{'); err != nil {
		t.Fatalf("object refused: %v", err)
	}
	if _, err := jsonText("x", types.StringValue(`[]`), '['); err != nil {
		t.Fatalf("array refused: %v", err)
	}
	for _, bad := range []string{"", "{", "null", "1", `[]`} {
		if _, err := jsonText("x", types.StringValue(bad), '{'); err == nil {
			t.Fatalf("%q accepted as an object", bad)
		}
	}
}
