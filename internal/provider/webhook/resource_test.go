package webhook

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

const secretVariable = "HERMES_TEST_WEBHOOK_SECRET"

func TestSchemaContract(t *testing.T) {
	var metadata resource.MetadataResponse
	NewResource().Metadata(context.Background(), resource.MetadataRequest{}, &metadata)
	if metadata.TypeName != "hermes_webhook" {
		t.Fatalf("type name = %q", metadata.TypeName)
	}
	var response resource.SchemaResponse
	NewResource().Schema(context.Background(), resource.SchemaRequest{}, &response)
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "profile", "name", "description", "events", "prompt", "script", "skills", "deliver", "deliver_chat_id", "deliver_only", "signature", "secret_env", "enabled", "url"} {
		if _, ok := response.Schema.Attributes[name]; !ok {
			t.Fatalf("webhook schema is missing %q", name)
		}
	}
	if _, ok := response.Schema.Attributes["secret"]; ok {
		t.Fatal("webhook schema must not carry the secret itself")
	}
}

func TestWebhookLifecycle(t *testing.T) {
	t.Setenv(secretVariable, "first-secret")
	fake, client := newFakeHermes(t, true)
	instance := &Resource{client: client}

	state, diagnostics := createResource(t, instance, plan(map[string]tftypes.Value{"events": list("push", "release"), "prompt": text("Summarize the change.")}))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	stored := fake.webhook("deploys")
	if stored == nil || stored.Secret != "first-secret" || len(stored.Events) != 2 || stored.Prompt != "Summarize the change." {
		t.Fatalf("stored webhook = %#v", stored)
	}
	if attribute(t, state, "id") != "assistant:deploys" || attribute(t, state, "signature") != "generic" || attribute(t, state, "url") != "https://hermes.example.com/webhooks/deploys" || attribute(t, state, "description") != "Dashboard-created subscription: deploys" {
		t.Fatalf("created state: id = %q, signature = %q, url = %q, description = %q", attribute(t, state, "id"), attribute(t, state, "signature"), attribute(t, state, "url"), attribute(t, state, "description"))
	}
	if strings.Contains(state.Raw.String(), "first-secret") {
		t.Fatal("state contains the webhook secret")
	}

	t.Setenv(secretVariable, "second-secret")
	state, diagnostics = updateResource(t, instance, state, plan(map[string]tftypes.Value{"id": text("assistant:deploys"), "description": text("Deploy events"), "signature": text("github"), "enabled": tftypes.NewValue(tftypes.Bool, false), "url": text("https://hermes.example.com/webhooks/deploys")}))
	if diagnostics.HasError() {
		t.Fatalf("Update diagnostics: %v", diagnostics)
	}
	stored = fake.webhook("deploys")
	if stored == nil || stored.Secret != "second-secret" || stored.Signature != "github" || stored.Enabled || stored.Description != "Deploy events" {
		t.Fatalf("updated webhook = %#v", stored)
	}
	var enabled types.Bool
	state.GetAttribute(context.Background(), fwpath.Root("enabled"), &enabled)
	if enabled.ValueBool() || !listIsNull(t, state, "events") {
		t.Fatalf("updated state: enabled = %v, events null = %v", enabled, listIsNull(t, state, "events"))
	}

	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || attribute(t, state, "description") != "Deploy events" {
		t.Fatalf("Read: removed = %v, description = %q, diagnostics = %v", removed, attribute(t, state, "description"), diagnostics)
	}

	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete diagnostics: %v", diagnostics)
	}
	if fake.webhook("deploys") != nil {
		t.Fatal("destroy left the webhook in place")
	}
	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete of an already missing webhook: %v", diagnostics)
	}
	if _, removed, diagnostics = readResource(instance, state); diagnostics.HasError() || !removed {
		t.Fatalf("Read of a missing webhook: removed = %v, diagnostics = %v", removed, diagnostics)
	}
}

func TestWebhookScriptAndChatTarget(t *testing.T) {
	t.Setenv(secretVariable, "a-secret")
	fake, client := newFakeHermes(t, true)
	instance := &Resource{client: client}

	state, diagnostics := createResource(t, instance, plan(map[string]tftypes.Value{"script": text("  /opt/scripts/triage.sh\n"), "deliver": text("telegram"), "deliver_chat_id": text("-100123")}))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	stored := fake.webhook("deploys")
	if stored == nil || stored.Script != "/opt/scripts/triage.sh" || stored.ChatID != "-100123" {
		t.Fatalf("stored webhook = %#v", stored)
	}
	if got := attribute(t, state, "script"); got != "  /opt/scripts/triage.sh\n" {
		t.Fatalf("script in state = %q, want the configured text (Hermes strips it)", got)
	}
	if got := attribute(t, state, "deliver_chat_id"); got != "-100123" {
		t.Fatalf("deliver_chat_id in state = %q", got)
	}

	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || attribute(t, state, "script") != "  /opt/scripts/triage.sh\n" || attribute(t, state, "deliver_chat_id") != "-100123" {
		t.Fatalf("Read: script = %q, chat id = %q, removed = %v, diagnostics = %v", attribute(t, state, "script"), attribute(t, state, "deliver_chat_id"), removed, diagnostics)
	}

	fake.setScript("deploys", "/opt/scripts/other.sh")
	state, _, diagnostics = readResource(instance, state)
	if diagnostics.HasError() || attribute(t, state, "script") != "/opt/scripts/other.sh" {
		t.Fatalf("Read of a changed script: script = %q, diagnostics = %v", attribute(t, state, "script"), diagnostics)
	}
}

func TestWebhookWithoutScriptShowsNoDiff(t *testing.T) {
	t.Setenv(secretVariable, "a-secret")
	fake, client := newFakeHermes(t, true)
	instance := &Resource{client: client}

	state, diagnostics := createResource(t, instance, plan(nil))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if stored := fake.webhook("deploys"); stored == nil || stored.Script != "" || stored.ChatID != "" {
		t.Fatalf("stored webhook = %#v, want no script and no chat target", stored)
	}
	state, _, diagnostics = readResource(instance, state)
	var script, chatID types.String
	state.GetAttribute(context.Background(), fwpath.Root("script"), &script)
	state.GetAttribute(context.Background(), fwpath.Root("deliver_chat_id"), &chatID)
	if diagnostics.HasError() || !script.IsNull() || !chatID.IsNull() {
		t.Fatalf("omitted script = %v, chat id = %v, diagnostics = %v; want both null", script, chatID, diagnostics)
	}
}

func TestWebhookRefusesUnsafeOrIncompletePlans(t *testing.T) {
	t.Setenv(secretVariable, "a-secret")
	cases := map[string]map[string]tftypes.Value{
		"uppercase name":          {"name": text("Deploys")},
		"unknown signature":       {"signature": text("sha1")},
		"direct delivery to log":  {"deliver_only": tftypes.NewValue(tftypes.Bool, true)},
		"unset secret variable":   {"secret_env": text("HERMES_TEST_WEBHOOK_SECRET_UNSET")},
		"blank secret variable":   {"secret_env": text(" ")},
		"invalid profile":         {"profile": text("../assistant")},
		"name with path elements": {"name": text("a/b")},
	}
	for name, overrides := range cases {
		fake, client := newFakeHermes(t, true)
		if _, diagnostics := createResource(t, &Resource{client: client}, plan(overrides)); !diagnostics.HasError() || fake.posts() != 0 {
			t.Fatalf("%s: diagnostics = %v, posts = %d; want an error and no request", name, diagnostics, fake.posts())
		}
	}
}

func TestWebhookNeedsEnabledPlatform(t *testing.T) {
	t.Setenv(secretVariable, "a-secret")
	fake, client := newFakeHermes(t, false)

	_, diagnostics := createResource(t, &Resource{client: client}, plan(nil))
	if !diagnostics.HasError() || fake.posts() != 0 || !strings.Contains(diagnostics.Errors()[0].Detail(), "disabled") {
		t.Fatalf("disabled platform: diagnostics = %v, posts = %d", diagnostics, fake.posts())
	}
}

func TestWebhookImport(t *testing.T) {
	_, client := newFakeHermes(t, true)
	instance := &Resource{client: client}

	response := resource.ImportStateResponse{State: stateFor(t, nil)}
	instance.ImportState(context.Background(), resource.ImportStateRequest{ID: "assistant:deploys"}, &response)
	if response.Diagnostics.HasError() || attribute(t, response.State, "profile") != "assistant" || attribute(t, response.State, "name") != "deploys" {
		t.Fatalf("import state = %q/%q, diagnostics = %v", attribute(t, response.State, "profile"), attribute(t, response.State, "name"), response.Diagnostics)
	}
	for _, invalid := range []string{"", "deploys", "assistant:", ":deploys", "Assistant:deploys", "assistant:a/b"} {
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
	return tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, elements)
}

// plan is a create plan as Terraform would send it: defaults applied,
// computed values unknown, optional values null unless overridden.
func plan(overrides map[string]tftypes.Value) map[string]tftypes.Value {
	values := map[string]tftypes.Value{
		"id":                        tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"profile":              text("assistant"),
		"name":                    text("deploys"),
		"description":      tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"events":                tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, nil),
		"prompt":                tftypes.NewValue(tftypes.String, nil),
		"script":                tftypes.NewValue(tftypes.String, nil),
		"skills":                tftypes.NewValue(tftypes.List{ElementType: tftypes.String}, nil),
		"deliver":              text("log"),
		"deliver_chat_id": tftypes.NewValue(tftypes.String, nil),
		"deliver_only":    tftypes.NewValue(tftypes.Bool, false),
		"signature":          tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"secret_env":        text(secretVariable),
		"enabled":              tftypes.NewValue(tftypes.Bool, true),
		"url":                      tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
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

func listIsNull(t *testing.T, state tfsdk.State, name string) bool {
	t.Helper()
	var value types.List
	if diagnostics := state.GetAttribute(context.Background(), fwpath.Root(name), &value); diagnostics.HasError() {
		t.Fatalf("read attribute %q: %v", name, diagnostics)
	}
	return value.IsNull()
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

type storedWebhook struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Events      []string `json:"events"`
	Prompt      string   `json:"prompt"`
	Script      string   `json:"script"`
	Skills      []string `json:"skills"`
	Deliver     string   `json:"deliver"`
	DeliverOnly bool     `json:"deliver_only"`
	Secret      string   `json:"secret,omitempty"`
	Signature   string   `json:"signature"`
	Enabled     bool     `json:"enabled"`
	URL         string   `json:"url"`

	// ChatID is what Hermes stores as deliver_extra; it never appears in a response.
	ChatID string `json:"deliver_chat_id,omitempty"`
}

// fakeHermes is an in-memory stand-in for the dashboard webhook routes. Like
// Hermes it replaces a subscription on POST, re-enables it, defaults the
// description and signature, and never returns the secret on a list.
type fakeHermes struct {
	mu       sync.Mutex
	enabled  bool
	webhooks map[string]*storedWebhook
	posted   int
}

func newFakeHermes(t *testing.T, platformEnabled bool) (*fakeHermes, *hermes.Client) {
	t.Helper()
	fake := &fakeHermes{enabled: platformEnabled, webhooks: map[string]*storedWebhook{}}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	client, err := hermes.NewClient(server.URL, "terraform", "not-a-real-password")
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return fake, client
}

func (f *fakeHermes) webhook(name string) *storedWebhook {
	f.mu.Lock()
	defer f.mu.Unlock()
	stored, ok := f.webhooks[name]
	if !ok {
		return nil
	}
	copied := *stored
	return &copied
}

func (f *fakeHermes) setScript(name, script string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.webhooks[name].Script = script
}

func (f *fakeHermes) posts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.posted
}

func (f *fakeHermes) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	name := strings.TrimPrefix(r.URL.Path, "/api/webhooks/")
	switch {
	case r.URL.Path == "/auth/password-login":
		w.WriteHeader(http.StatusOK)
	case r.URL.Path == "/api/webhooks" && r.Method == http.MethodGet:
		subscriptions := make([]storedWebhook, 0, len(f.webhooks))
		for _, stored := range f.webhooks {
			redacted := *stored
			redacted.Secret = ""
			redacted.ChatID = ""
			subscriptions = append(subscriptions, redacted)
		}
		writeJSON(w, http.StatusOK, map[string]any{"enabled": f.enabled, "subscriptions": subscriptions})
	case r.URL.Path == "/api/webhooks" && r.Method == http.MethodPost:
		f.posted++
		var body storedWebhook
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Events == nil || body.Skills == nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": "invalid body"})
			return
		}
		if body.Description == "" {
			body.Description = "Dashboard-created subscription: " + body.Name
		}
		if body.Signature == "" {
			body.Signature = "generic"
			if previous, ok := f.webhooks[body.Name]; ok {
				body.Signature = previous.Signature
			}
		}
		body.Script = strings.TrimSpace(body.Script)
		body.Enabled = true
		body.URL = "https://hermes.example.com/webhooks/" + body.Name
		f.webhooks[body.Name] = &body
		reply := body
		reply.ChatID = ""
		writeJSON(w, http.StatusOK, reply)
	case strings.HasSuffix(name, "/enabled") && r.Method == http.MethodPut:
		stored, ok := f.webhooks[strings.TrimSuffix(name, "/enabled")]
		var body struct {
			Enabled bool `json:"enabled"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"detail": "No subscription"})
			return
		}
		stored.Enabled = body.Enabled
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	case name != r.URL.Path && r.Method == http.MethodDelete:
		if _, ok := f.webhooks[name]; !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"detail": "No subscription"})
			return
		}
		delete(f.webhooks, name)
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
