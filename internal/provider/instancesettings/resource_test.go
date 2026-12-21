package instancesettings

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

func TestSchemaContracts(t *testing.T) {
	cases := map[string]struct {
		factory    func() resource.Resource
		attributes []string
	}{
		"hermes_update_channel":         {NewUpdateChannelResource, []string{"id", "channel"}},
		"hermes_plugin_auto_update":     {NewPluginAutoUpdateResource, []string{"id", "enabled"}},
		"hermes_shared_metrics_consent": {NewSharedMetricsConsentResource, []string{"id", "profile", "enabled", "send"}},
	}
	for typeName, tc := range cases {
		var metadata resource.MetadataResponse
		tc.factory().Metadata(context.Background(), resource.MetadataRequest{}, &metadata)
		if metadata.TypeName != typeName {
			t.Fatalf("type name = %q, want %q", metadata.TypeName, typeName)
		}
		var response resource.SchemaResponse
		tc.factory().Schema(context.Background(), resource.SchemaRequest{}, &response)
		if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
			t.Fatalf("%s schema diagnostics: %v", typeName, diagnostics)
		}
		if len(response.Schema.Attributes) != len(tc.attributes) {
			t.Fatalf("%s has %d attributes, want %d", typeName, len(response.Schema.Attributes), len(tc.attributes))
		}
		for _, name := range tc.attributes {
			attribute, ok := response.Schema.Attributes[name]
			if !ok || attribute.GetDescription() == "" {
				t.Fatalf("%s: attribute %q missing or without description", typeName, name)
			}
		}
	}
}

func TestUpdateChannelLifecycle(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &UpdateChannelResource{client: client}
	values := func(channel string) map[string]tftypes.Value {
		return map[string]tftypes.Value{"id": tftypes.NewValue(tftypes.String, tftypes.UnknownValue), "channel": text(channel)}
	}

	state, diagnostics := create(t, instance, updateChannelSchema(), values("canary"))
	if diagnostics.HasError() || fake.channelValue() != "canary" || attribute(t, state, "id") != "update_channel" {
		t.Fatalf("Create: channel = %q, diagnostics = %v", fake.channelValue(), diagnostics)
	}
	state, diagnostics = update(t, instance, updateChannelSchema(), state, values("main"))
	if diagnostics.HasError() || fake.channelValue() != "main" {
		t.Fatalf("Update: channel = %q, diagnostics = %v", fake.channelValue(), diagnostics)
	}
	fake.setChannel("stable")
	state, removed, diagnostics := read(instance, state)
	if diagnostics.HasError() || removed || attribute(t, state, "channel") != "stable" {
		t.Fatalf("Read: channel = %q, removed = %v, diagnostics = %v", attribute(t, state, "channel"), removed, diagnostics)
	}
	if fake.updatesStarted() != 0 {
		t.Fatal("setting the channel started an update")
	}

	response := resource.DeleteResponse{State: state}
	instance.Delete(context.Background(), resource.DeleteRequest{State: state}, &response)
	if response.Diagnostics.HasError() || fake.channelValue() != "stable" {
		t.Fatalf("Delete must leave the channel alone: channel = %q, diagnostics = %v", fake.channelValue(), response.Diagnostics)
	}
}

func TestUpdateChannelRefusals(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &UpdateChannelResource{client: client}
	plan := map[string]tftypes.Value{"id": tftypes.NewValue(tftypes.String, tftypes.UnknownValue), "channel": text("beta")}
	if _, diagnostics := create(t, instance, updateChannelSchema(), plan); !diagnostics.HasError() || fake.channelPosts() != 0 {
		t.Fatalf("unknown channel: diagnostics = %v, posts = %d", diagnostics, fake.channelPosts())
	}
	fake.setSelectable(false)
	plan["channel"] = text("main")
	if _, diagnostics := create(t, instance, updateChannelSchema(), plan); !diagnostics.HasError() || fake.channelPosts() != 0 {
		t.Fatalf("install that cannot change channel: diagnostics = %v, posts = %d", diagnostics, fake.channelPosts())
	}
}

func TestPluginAutoUpdateLifecycle(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &PluginAutoUpdateResource{client: client}
	values := func(enabled bool) map[string]tftypes.Value {
		return map[string]tftypes.Value{"id": tftypes.NewValue(tftypes.String, tftypes.UnknownValue), "enabled": tftypes.NewValue(tftypes.Bool, enabled)}
	}

	state, diagnostics := create(t, instance, pluginAutoUpdateSchema(), values(false))
	if diagnostics.HasError() || fake.autoApplyValue() || attribute(t, state, "id") != "plugin_auto_update" {
		t.Fatalf("Create: auto_apply = %v, diagnostics = %v", fake.autoApplyValue(), diagnostics)
	}
	state, diagnostics = update(t, instance, pluginAutoUpdateSchema(), state, values(true))
	if diagnostics.HasError() || !fake.autoApplyValue() {
		t.Fatalf("Update: auto_apply = %v, diagnostics = %v", fake.autoApplyValue(), diagnostics)
	}
	fake.setAutoApply(false)
	state, removed, diagnostics := read(instance, state)
	if diagnostics.HasError() || removed || boolAttribute(t, state, "enabled") {
		t.Fatalf("Read: removed = %v, diagnostics = %v", removed, diagnostics)
	}
	fake.setAutoApply(true)
	response := resource.DeleteResponse{State: state}
	instance.Delete(context.Background(), resource.DeleteRequest{State: state}, &response)
	if response.Diagnostics.HasError() || !fake.autoApplyValue() {
		t.Fatal("Delete must leave the switch alone")
	}
}

func TestSharedMetricsConsentLifecycle(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &SharedMetricsConsentResource{client: client}
	values := func(profile string, enabled, send bool) map[string]tftypes.Value {
		return map[string]tftypes.Value{
			"id":      tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
			"profile": text(profile),
			"enabled": tftypes.NewValue(tftypes.Bool, enabled),
			"send":    tftypes.NewValue(tftypes.Bool, send),
		}
	}

	state, diagnostics := create(t, instance, consentSchema(), values("assistant", true, false))
	if consent := fake.consentOf("assistant"); diagnostics.HasError() || consent == nil || !consent.Enabled || consent.Send || attribute(t, state, "id") != "assistant" {
		t.Fatalf("Create: consent = %#v, diagnostics = %v", consent, diagnostics)
	}
	if fake.consentOf("default") != nil {
		t.Fatal("the answer leaked into another profile")
	}
	state, diagnostics = update(t, instance, consentSchema(), state, values("assistant", true, true))
	if consent := fake.consentOf("assistant"); diagnostics.HasError() || consent == nil || !consent.Send {
		t.Fatalf("Update: consent = %#v, diagnostics = %v", consent, diagnostics)
	}
	state, removed, diagnostics := read(instance, state)
	if diagnostics.HasError() || removed || !boolAttribute(t, state, "send") {
		t.Fatalf("Read: removed = %v, diagnostics = %v", removed, diagnostics)
	}

	fake.forget("assistant")
	if _, removed, diagnostics = read(instance, state); diagnostics.HasError() || !removed {
		t.Fatalf("Read of an undecided profile: removed = %v, diagnostics = %v", removed, diagnostics)
	}

	fake.setConsent("assistant", true, true)
	response := resource.DeleteResponse{State: state}
	instance.Delete(context.Background(), resource.DeleteRequest{State: state}, &response)
	if consent := fake.consentOf("assistant"); response.Diagnostics.HasError() || consent == nil || !consent.Send {
		t.Fatal("Delete must leave the recorded answer alone")
	}
}

func TestSharedMetricsConsentRefusals(t *testing.T) {
	values := func(profile string, enabled, send bool) map[string]tftypes.Value {
		return map[string]tftypes.Value{
			"id":      tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
			"profile": text(profile),
			"enabled": tftypes.NewValue(tftypes.Bool, enabled),
			"send":    tftypes.NewValue(tftypes.Bool, send),
		}
	}
	fake, client := newFakeHermes(t)
	instance := &SharedMetricsConsentResource{client: client}
	if _, diagnostics := create(t, instance, consentSchema(), values("Assistant", true, false)); !diagnostics.HasError() {
		t.Fatal("uppercase profile succeeded, want an error")
	}
	if _, diagnostics := create(t, instance, consentSchema(), values("assistant", false, true)); !diagnostics.HasError() {
		t.Fatal("send without enabled succeeded, want an error")
	}
	fake.setManaged(true)
	if _, diagnostics := create(t, instance, consentSchema(), values("assistant", true, true)); !diagnostics.HasError() {
		t.Fatal("managed install succeeded, want an error")
	}
	if fake.consentPuts() != 0 {
		t.Fatalf("refused plans sent %d writes", fake.consentPuts())
	}
}

func TestImports(t *testing.T) {
	_, client := newFakeHermes(t)
	cases := map[string]struct {
		instance resource.ResourceWithImportState
		schema   func() *resource.SchemaResponse
		valid    string
		invalid  []string
	}{
		"update channel": {&UpdateChannelResource{client: client}, updateChannelSchema, "update_channel", []string{"", "channel", "stable"}},
		"auto update":    {&PluginAutoUpdateResource{client: client}, pluginAutoUpdateSchema, "plugin_auto_update", []string{"", "enabled"}},
		"consent":        {&SharedMetricsConsentResource{client: client}, consentSchema, "assistant", []string{"", "Assistant", "a/b", "a:b"}},
	}
	for name, tc := range cases {
		response := resource.ImportStateResponse{State: emptyState(tc.schema())}
		tc.instance.ImportState(context.Background(), resource.ImportStateRequest{ID: tc.valid}, &response)
		if response.Diagnostics.HasError() || attribute(t, response.State, "id") != tc.valid {
			t.Fatalf("%s: import of %q: id = %q, diagnostics = %v", name, tc.valid, attribute(t, response.State, "id"), response.Diagnostics)
		}
		for _, invalid := range tc.invalid {
			response = resource.ImportStateResponse{State: emptyState(tc.schema())}
			tc.instance.ImportState(context.Background(), resource.ImportStateRequest{ID: invalid}, &response)
			if !response.Diagnostics.HasError() {
				t.Fatalf("%s: import of %q succeeded, want an error", name, invalid)
			}
		}
	}
}

func text(value string) tftypes.Value { return tftypes.NewValue(tftypes.String, value) }

func schemaOf(factory func() resource.Resource) *resource.SchemaResponse {
	var response resource.SchemaResponse
	factory().Schema(context.Background(), resource.SchemaRequest{}, &response)
	return &response
}

func updateChannelSchema() *resource.SchemaResponse { return schemaOf(NewUpdateChannelResource) }

func pluginAutoUpdateSchema() *resource.SchemaResponse { return schemaOf(NewPluginAutoUpdateResource) }

func consentSchema() *resource.SchemaResponse { return schemaOf(NewSharedMetricsConsentResource) }

func emptyState(response *resource.SchemaResponse) tfsdk.State {
	return tfsdk.State{Raw: tftypes.NewValue(response.Schema.Type().TerraformType(context.Background()), nil), Schema: response.Schema}
}

func stateWith(response *resource.SchemaResponse, values map[string]tftypes.Value) tfsdk.State {
	return tfsdk.State{Raw: tftypes.NewValue(response.Schema.Type().TerraformType(context.Background()), values), Schema: response.Schema}
}

func attribute(t *testing.T, state tfsdk.State, name string) string {
	t.Helper()
	var value types.String
	if diagnostics := state.GetAttribute(context.Background(), fwpath.Root(name), &value); diagnostics.HasError() {
		t.Fatalf("read attribute %q: %v", name, diagnostics)
	}
	return value.ValueString()
}

func boolAttribute(t *testing.T, state tfsdk.State, name string) bool {
	t.Helper()
	var value types.Bool
	if diagnostics := state.GetAttribute(context.Background(), fwpath.Root(name), &value); diagnostics.HasError() {
		t.Fatalf("read attribute %q: %v", name, diagnostics)
	}
	return value.ValueBool()
}

type creator interface {
	Create(context.Context, resource.CreateRequest, *resource.CreateResponse)
	Update(context.Context, resource.UpdateRequest, *resource.UpdateResponse)
	Read(context.Context, resource.ReadRequest, *resource.ReadResponse)
}

func create(t *testing.T, instance creator, schema *resource.SchemaResponse, values map[string]tftypes.Value) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	planned := stateWith(schema, values)
	response := resource.CreateResponse{State: planned}
	instance.Create(context.Background(), resource.CreateRequest{Plan: tfsdk.Plan(planned)}, &response)
	return response.State, response.Diagnostics
}

func update(t *testing.T, instance creator, schema *resource.SchemaResponse, prior tfsdk.State, values map[string]tftypes.Value) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	planned := stateWith(schema, values)
	response := resource.UpdateResponse{State: prior}
	instance.Update(context.Background(), resource.UpdateRequest{Plan: tfsdk.Plan(planned), State: prior}, &response)
	return response.State, response.Diagnostics
}

func read(instance creator, state tfsdk.State) (tfsdk.State, bool, diag.Diagnostics) {
	response := resource.ReadResponse{State: state}
	instance.Read(context.Background(), resource.ReadRequest{State: state}, &response)
	if response.State.Raw.IsNull() {
		return state, true, response.Diagnostics
	}
	return response.State, false, response.Diagnostics
}

type consentRecord struct {
	Enabled bool `json:"enabled"`
	Send    bool `json:"send"`
}

// fakeHermes is an in-memory stand-in for the update channel, plugin
// auto-update and shared-metrics consent routes. It counts any call to a
// route that would start an update.
type fakeHermes struct {
	mu           sync.Mutex
	channel      string
	selectable   bool
	channelPost  int
	updateStart  int
	autoApply    bool
	managed      bool
	consents     map[string]*consentRecord
	consentWrite int
}

func newFakeHermes(t *testing.T) (*fakeHermes, *hermes.Client) {
	t.Helper()
	fake := &fakeHermes{channel: "stable", selectable: true, autoApply: true, consents: map[string]*consentRecord{}}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	client, err := hermes.NewClient(server.URL, "terraform", "not-a-real-password")
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return fake, client
}

func (f *fakeHermes) channelValue() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.channel
}

func (f *fakeHermes) setChannel(value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.channel = value
}

func (f *fakeHermes) setSelectable(value bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.selectable = value
}

func (f *fakeHermes) channelPosts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.channelPost
}

func (f *fakeHermes) updatesStarted() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.updateStart
}

func (f *fakeHermes) autoApplyValue() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.autoApply
}

func (f *fakeHermes) setAutoApply(value bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.autoApply = value
}

func (f *fakeHermes) setManaged(value bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.managed = value
}

func (f *fakeHermes) consentPuts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.consentWrite
}

func (f *fakeHermes) forget(profile string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.consents, profile)
}

func (f *fakeHermes) setConsent(profile string, enabled, send bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.consents[profile] = &consentRecord{Enabled: enabled, Send: send}
}

func (f *fakeHermes) consentOf(profile string) *consentRecord {
	f.mu.Lock()
	defer f.mu.Unlock()
	if record, ok := f.consents[profile]; ok {
		copied := *record
		return &copied
	}
	return nil
}

func (f *fakeHermes) check() map[string]any {
	return map[string]any{"install_method": "git", "channel": f.channel, "channel_selectable": f.selectable, "behind": 0}
}

func (f *fakeHermes) consentBody(profile string) map[string]any {
	record := f.consents[profile]
	body := map[string]any{"enabled": false, "send": false, "decided": false, "managed": f.managed}
	if record != nil {
		body["enabled"], body["send"], body["decided"] = record.Enabled, record.Send, true
	}
	return body
}

func (f *fakeHermes) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	profile := r.URL.Query().Get("profile")
	switch {
	case r.URL.Path == "/auth/password-login":
		w.WriteHeader(http.StatusOK)
	case r.URL.Path == "/api/hermes/update" || r.URL.Path == "/api/hermes/update/cancel":
		f.updateStart++
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case r.URL.Path == "/api/hermes/update/check" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, f.check())
	case r.URL.Path == "/api/hermes/update/channel" && r.Method == http.MethodPost:
		f.channelPost++
		var body struct {
			Channel string `json:"channel"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !f.selectable || (body.Channel != "stable" && body.Channel != "canary" && body.Channel != "main") {
			writeJSON(w, http.StatusConflict, map[string]any{"detail": "refused"})
			return
		}
		f.channel = body.Channel
		writeJSON(w, http.StatusOK, f.check())
	case r.URL.Path == "/api/dashboard/plugins/auto-update" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"auto_apply": f.autoApply, "check_hours": 24})
	case r.URL.Path == "/api/dashboard/plugins/auto-update" && r.Method == http.MethodPut:
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Enabled == nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": "invalid body"})
			return
		}
		f.autoApply = *body.Enabled
		writeJSON(w, http.StatusOK, map[string]any{"auto_apply": f.autoApply, "check_hours": 24})
	case r.URL.Path == "/api/shared-metrics/consent" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, f.consentBody(profile))
	case r.URL.Path == "/api/shared-metrics/consent" && r.Method == http.MethodPut:
		f.consentWrite++
		var body consentRecord
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || f.managed {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "refused"})
			return
		}
		f.consents[profile] = &consentRecord{Enabled: body.Enabled, Send: body.Enabled && body.Send}
		writeJSON(w, http.StatusOK, f.consentBody(profile))
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Not found"})
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
