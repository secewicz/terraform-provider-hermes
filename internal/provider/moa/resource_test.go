package moa

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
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

var slotType = tftypes.Object{AttributeTypes: slotAttributes()}

var aggregatorType = tftypes.Object{AttributeTypes: aggregatorAttributes()}

var presetType = tftypes.Object{AttributeTypes: presetAttributes()}

func slotAttributes() map[string]tftypes.Type {
	attributes := aggregatorAttributes()
	attributes["enabled"] = tftypes.Bool
	return attributes
}

func aggregatorAttributes() map[string]tftypes.Type {
	attributes := map[string]tftypes.Type{}
	for _, name := range []string{"provider", "model", "reasoning_effort"} {
		attributes[name] = tftypes.String
	}
	return attributes
}

func presetAttributes() map[string]tftypes.Type {
	attributes := map[string]tftypes.Type{}
	for _, name := range []string{"reference_temperature", "aggregator_temperature", "reference_timeout"} {
		attributes[name] = tftypes.Number
	}
	attributes["degraded_reference_policy"] = tftypes.String
	attributes["fanout"] = tftypes.String
	attributes["enabled"] = tftypes.Bool
	attributes["reference_models"] = tftypes.List{ElementType: slotType}
	attributes["aggregator"] = aggregatorType
	return attributes
}

func TestSchemaContract(t *testing.T) {
	var metadata resource.MetadataResponse
	NewResource().Metadata(context.Background(), resource.MetadataRequest{}, &metadata)
	if metadata.TypeName != "hermes_model_moa" {
		t.Fatalf("type name = %q", metadata.TypeName)
	}
	var response resource.SchemaResponse
	NewResource().Schema(context.Background(), resource.SchemaRequest{}, &response)
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "profile", "default_preset", "active_preset", "presets"} {
		if _, ok := response.Schema.Attributes[name]; !ok {
			t.Fatalf("moa schema is missing %q", name)
		}
	}
	for _, flat := range []string{"reference_models", "aggregator", "fanout", "privacy_filter"} {
		if _, ok := response.Schema.Attributes[flat]; ok {
			t.Fatalf("moa schema must not carry the flat field %q", flat)
		}
	}
}

func TestMoaLifecycle(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &Resource{client: client}

	review := presetValue(nil)
	councilOverrides := map[string]tftypes.Value{}
	councilOverrides["reference_temperature"] = numberValue(0.7)
	councilOverrides["reference_timeout"] = numberValue(120)
	councilOverrides["fanout"] = text("every_n:3")
	councilOverrides["degraded_reference_policy"] = text("silent")
	council := presetValue(councilOverrides)
	created := map[string]tftypes.Value{}
	created["default_preset"] = text("review")
	created["active_preset"] = text("council")
	created["presets"] = presets(map[string]tftypes.Value{"review": review, "council": council})
	state, diagnostics := createResource(t, instance, plan(created))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	stored := fake.snapshot()
	if stored.DefaultPreset != "review" || stored.ActivePreset != "council" || len(stored.Presets) != 2 {
		t.Fatalf("stored config = %#v", stored)
	}
	if got := stored.Presets["council"]; got.Fanout != "every_n:3" || got.DegradedReferencePolicy != "silent" || got.ReferenceTemperature == nil || *got.ReferenceTemperature != 0.7 || got.ReferenceTimeout == nil {
		t.Fatalf("stored council preset = %#v", got)
	}
	if got := stored.Presets["review"]; got.Fanout != "user_turn" || got.ReferenceTemperature != nil || len(got.ReferenceModels) != 2 || got.Aggregator.Model != "big-model" {
		t.Fatalf("stored review preset = %#v", got)
	}
	if attribute(t, state, "id") != "assistant" {
		t.Fatalf("id = %q", attribute(t, state, "id"))
	}

	// A refresh must show no diff: Hermes returns exactly the normalized form that was planned.
	refreshed, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || !refreshed.Raw.Equal(state.Raw) {
		t.Fatalf("Read changed state: removed = %v, diagnostics = %v\nbefore %s\nafter  %s", removed, diagnostics, state.Raw, refreshed.Raw)
	}

	// Dropping a preset deletes it in Hermes: the map is authoritative.
	changed := map[string]tftypes.Value{}
	changed["id"] = text("assistant")
	changed["default_preset"] = text("review")
	changed["presets"] = presets(map[string]tftypes.Value{"review": review})
	state, diagnostics = updateResource(t, instance, state, plan(changed))
	if diagnostics.HasError() {
		t.Fatalf("Update diagnostics: %v", diagnostics)
	}
	stored = fake.snapshot()
	if len(stored.Presets) != 1 || stored.ActivePreset != "" {
		t.Fatalf("updated config = %#v", stored)
	}

	diagnostics = deleteResource(instance, state)
	if diagnostics.HasError() || diagnostics.WarningsCount() != 1 {
		t.Fatalf("Delete diagnostics: %v", diagnostics)
	}
	if len(fake.snapshot().Presets) != 1 {
		t.Fatal("destroy must leave Hermes untouched")
	}
}

func TestMoaRefusesInvalidPlans(t *testing.T) {
	withPreset := func(value tftypes.Value) map[string]tftypes.Value {
		return map[string]tftypes.Value{"default_preset": text("p"), "presets": presets(map[string]tftypes.Value{"p": value})}
	}
	slotOverride := func(key string, value tftypes.Value) tftypes.Value {
		return presetValue(map[string]tftypes.Value{"aggregator": aggregatorValue(key, value)})
	}
	cases := map[string]map[string]tftypes.Value{}
	cases["invalid profile"] = map[string]tftypes.Value{"profile": text("Assistant")}
	cases["no presets"] = map[string]tftypes.Value{"presets": presets(nil)}
	cases["default not listed"] = map[string]tftypes.Value{"default_preset": text("missing")}
	cases["active not listed"] = map[string]tftypes.Value{"active_preset": text("missing")}
	cases["no reference models"] = withPreset(presetValue(map[string]tftypes.Value{"reference_models": tftypes.NewValue(tftypes.List{ElementType: slotType}, []tftypes.Value{})}))
	cases["recursive moa"] = withPreset(slotOverride("provider", text("MoA")))
	cases["blank model"] = withPreset(slotOverride("model", text(" ")))
	cases["unknown effort"] = withPreset(slotOverride("reasoning_effort", text("extreme")))
	cases["bad fanout"] = withPreset(presetValue(map[string]tftypes.Value{"fanout": text("every_n:1")}))
	cases["padded fanout"] = withPreset(presetValue(map[string]tftypes.Value{"fanout": text("every_n:03")}))
	cases["bad policy"] = withPreset(presetValue(map[string]tftypes.Value{"degraded_reference_policy": text("quiet")}))
	cases["zero timeout"] = withPreset(presetValue(map[string]tftypes.Value{"reference_timeout": numberValue(0)}))
	for name, overrides := range cases {
		fake, client := newFakeHermes(t)
		base := plan(map[string]tftypes.Value{"default_preset": text("p"), "presets": presets(map[string]tftypes.Value{"p": presetValue(nil)})})
		for key, value := range overrides {
			base[key] = value
		}
		if _, diagnostics := createResource(t, &Resource{client: client}, base); !diagnostics.HasError() || fake.writes() != 0 {
			t.Fatalf("%s: diagnostics = %v, writes = %d; want an error and no write", name, diagnostics, fake.writes())
		}
	}
}

func TestMoaImport(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &Resource{client: client}

	response := resource.ImportStateResponse{State: stateFor(t, nil)}
	instance.ImportState(context.Background(), resource.ImportStateRequest{ID: "assistant"}, &response)
	if response.Diagnostics.HasError() || attribute(t, response.State, "profile") != "assistant" {
		t.Fatalf("import state: diagnostics = %v", response.Diagnostics)
	}
	for _, invalid := range []string{"", "Assistant", "a/b"} {
		response = resource.ImportStateResponse{State: stateFor(t, nil)}
		instance.ImportState(context.Background(), resource.ImportStateRequest{ID: invalid}, &response)
		if !response.Diagnostics.HasError() {
			t.Fatalf("import of %q succeeded, want an error", invalid)
		}
	}

	// After an import the first read fills every attribute from Hermes.
	fake.seed(hermes.MoaConfig{DefaultPreset: "default", Presets: map[string]hermes.MoaPreset{"default": storedPreset()}})
	imported := map[string]tftypes.Value{}
	imported["id"] = text("assistant")
	imported["profile"] = text("assistant")
	imported["default_preset"] = tftypes.NewValue(tftypes.String, nil)
	imported["active_preset"] = tftypes.NewValue(tftypes.String, nil)
	imported["presets"] = tftypes.NewValue(tftypes.Map{ElementType: presetType}, nil)
	state, removed, diagnostics := readResource(instance, stateFor(t, imported))
	if diagnostics.HasError() || removed || attribute(t, state, "default_preset") != "default" {
		t.Fatalf("Read after import: removed = %v, diagnostics = %v", removed, diagnostics)
	}
}

func text(value string) tftypes.Value { return tftypes.NewValue(tftypes.String, value) }

func numberValue(value float64) tftypes.Value { return tftypes.NewValue(tftypes.Number, value) }

func slotValue(provider, modelName string) tftypes.Value {
	values := map[string]tftypes.Value{}
	values["provider"] = text(provider)
	values["model"] = text(modelName)
	values["reasoning_effort"] = tftypes.NewValue(tftypes.String, nil)
	values["enabled"] = tftypes.NewValue(tftypes.Bool, true)
	return tftypes.NewValue(slotType, values)
}

func aggregatorValue(key string, value tftypes.Value) tftypes.Value {
	values := map[string]tftypes.Value{}
	values["provider"] = text("anthropic")
	values["model"] = text("big-model")
	values["reasoning_effort"] = tftypes.NewValue(tftypes.String, nil)
	values[key] = value
	return tftypes.NewValue(aggregatorType, values)
}

// preset is a planned preset with defaults applied and optional values null.
func presetValue(overrides map[string]tftypes.Value) tftypes.Value {
	null := tftypes.NewValue(tftypes.Number, nil)
	slots := []tftypes.Value{slotValue("openrouter", "model-a"), slotValue("openai", "model-b")}
	values := map[string]tftypes.Value{}
	values["enabled"] = tftypes.NewValue(tftypes.Bool, true)
	values["reference_models"] = tftypes.NewValue(tftypes.List{ElementType: slotType}, slots)
	values["aggregator"] = aggregatorValue("provider", text("anthropic"))
	values["reference_temperature"] = null
	values["aggregator_temperature"] = null
	values["reference_timeout"] = null
	values["degraded_reference_policy"] = text("loud")
	values["fanout"] = text("user_turn")
	for key, value := range overrides {
		values[key] = value
	}
	return tftypes.NewValue(presetType, values)
}

func presets(values map[string]tftypes.Value) tftypes.Value {
	return tftypes.NewValue(tftypes.Map{ElementType: presetType}, values)
}

// plan is a create plan as Terraform would send it.
func plan(overrides map[string]tftypes.Value) map[string]tftypes.Value {
	values := map[string]tftypes.Value{}
	values["id"] = tftypes.NewValue(tftypes.String, tftypes.UnknownValue)
	values["profile"] = text("assistant")
	values["default_preset"] = text("review")
	values["active_preset"] = text("")
	values["presets"] = presets(map[string]tftypes.Value{"review": presetValue(nil)})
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

func storedPreset() hermes.MoaPreset {
	enabled := true
	return hermes.MoaPreset{
		Enabled:                 true,
		ReferenceModels:         []hermes.MoaSlot{{Provider: "openrouter", Model: "model-a", Enabled: &enabled}},
		Aggregator:              hermes.MoaSlot{Provider: "anthropic", Model: "big-model"},
		DegradedReferencePolicy: "loud",
		Fanout:                  "user_turn",
	}
}

// fakeHermes is an in-memory stand-in for the MoA routes. Like Hermes it
// treats the submitted preset map as authoritative and clears an active
// preset that no longer exists.
type fakeHermes struct {
	mu     sync.Mutex
	config hermes.MoaConfig
	puts   int
}

func newFakeHermes(t *testing.T) (*fakeHermes, *hermes.Client) {
	t.Helper()
	fake := &fakeHermes{}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	client, err := hermes.NewClient(server.URL, "terraform", "not-a-real-password")
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return fake, client
}

func (f *fakeHermes) snapshot() hermes.MoaConfig {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.config
}

func (f *fakeHermes) seed(config hermes.MoaConfig) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.config = config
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
	case r.URL.Path == "/api/model/moa" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, f.config)
	case r.URL.Path == "/api/model/moa" && r.Method == http.MethodPut:
		f.puts++
		var body hermes.MoaConfig
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || len(body.Presets) == 0 {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": "invalid body"})
			return
		}
		if _, ok := body.Presets[body.ActivePreset]; !ok {
			body.ActivePreset = ""
		}
		f.config = body
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Not found"})
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
