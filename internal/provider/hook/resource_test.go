package hook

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

const testCommand = "/opt/hermes/hooks/audit.sh --mode 'strict' && echo done"

func TestSchemaContract(t *testing.T) {
	var metadata resource.MetadataResponse
	NewResource().Metadata(context.Background(), resource.MetadataRequest{}, &metadata)
	if metadata.TypeName != "hermes_hook" {
		t.Fatalf("type name = %q", metadata.TypeName)
	}
	var response resource.SchemaResponse
	NewResource().Schema(context.Background(), resource.SchemaRequest{}, &response)
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "profile", "event", "command", "matcher", "timeout", "approve", "allowed", "approved_at", "executable"} {
		attribute, ok := response.Schema.Attributes[name]
		if !ok {
			t.Fatalf("hook schema is missing %q", name)
		}
		if attribute.GetDescription() == "" && name != "id" {
			t.Fatalf("attribute %q has no description", name)
		}
	}
	approve := response.Schema.Attributes["approve"]
	if !approve.IsRequired() {
		t.Fatal("approve must be required: consent to run a command is never defaulted")
	}
}

func TestHookLifecycle(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &Resource{client: client}

	state, diagnostics := createResource(t, instance, plan(map[string]tftypes.Value{"event": text("pre_tool_call"), "matcher": text("terminal|shell"), "timeout": number(30)}))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	stored := fake.hooks()
	if len(stored) != 1 || stored[0].Command != testCommand || stored[0].Matcher != "terminal|shell" || stored[0].Timeout != 30 || !fake.allowed("pre_tool_call", testCommand) {
		t.Fatalf("stored hooks = %#v", stored)
	}
	if attribute(t, state, "id") != "assistant/pre_tool_call/"+testCommand {
		t.Fatalf("created state: id = %q", attribute(t, state, "id"))
	}
	if !boolAttribute(t, state, "allowed") || !boolAttribute(t, state, "approve") || attribute(t, state, "approved_at") == "" {
		t.Fatalf("created state: allowed = %v, approve = %v, approved_at = %q", boolAttribute(t, state, "allowed"), boolAttribute(t, state, "approve"), attribute(t, state, "approved_at"))
	}

	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed {
		t.Fatalf("Read: removed = %v, diagnostics = %v", removed, diagnostics)
	}

	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete diagnostics: %v", diagnostics)
	}
	if len(fake.hooks()) != 0 || fake.allowed("pre_tool_call", testCommand) {
		t.Fatal("destroy left the hook or its consent in place")
	}
	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete of an already missing hook: %v", diagnostics)
	}
	if _, removed, diagnostics = readResource(instance, state); diagnostics.HasError() || !removed {
		t.Fatalf("Read of a missing hook: removed = %v, diagnostics = %v", removed, diagnostics)
	}
}

func TestHookWithoutApprovalIsWrittenButNotConsented(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &Resource{client: client}

	state, diagnostics := createResource(t, instance, plan(map[string]tftypes.Value{"approve": tftypes.NewValue(tftypes.Bool, false)}))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if len(fake.hooks()) != 1 || fake.allowed("post_llm_call", testCommand) || boolAttribute(t, state, "allowed") || boolAttribute(t, state, "approve") {
		t.Fatalf("hooks = %#v, allowed = %v, state allowed = %v, state approve = %v", fake.hooks(), fake.allowed("post_llm_call", testCommand), boolAttribute(t, state, "allowed"), boolAttribute(t, state, "approve"))
	}
	if attribute(t, state, "approved_at") != "" || attribute(t, state, "matcher") != "" {
		t.Fatalf("state: approved_at = %q, matcher = %q", attribute(t, state, "approved_at"), attribute(t, state, "matcher"))
	}

	// Someone approves the hook inside Hermes: that is drift worth showing.
	fake.grant("post_llm_call", testCommand)
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || !boolAttribute(t, state, "approve") || !boolAttribute(t, state, "allowed") {
		t.Fatalf("Read after an outside approval: approve = %v, allowed = %v, diagnostics = %v", boolAttribute(t, state, "approve"), boolAttribute(t, state, "allowed"), diagnostics)
	}
}

func TestHookReadShowsRevokedConsentWithoutLoweringApprove(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &Resource{client: client}
	state, diagnostics := createResource(t, instance, plan(nil))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	fake.revoke(testCommand)
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || boolAttribute(t, state, "allowed") || !boolAttribute(t, state, "approve") {
		t.Fatalf("Read after an outside revocation: allowed = %v, approve = %v, diagnostics = %v", boolAttribute(t, state, "allowed"), boolAttribute(t, state, "approve"), diagnostics)
	}
}

func TestHookIsTaintedWhenConsentCannotBeRecorded(t *testing.T) {
	fake, client := newFakeHermes(t)
	fake.failConsent = true
	state, diagnostics := createResource(t, &Resource{client: client}, plan(nil))
	if !diagnostics.HasError() {
		t.Fatal("Create succeeded although Hermes could not record consent")
	}
	if state.Raw.IsNull() || attribute(t, state, "id") == "" {
		t.Fatal("the saved hook must stay in state so Terraform can taint and replace it")
	}
}

func TestHookRefusesUnsafeOrIncompletePlans(t *testing.T) {
	cases := []struct {
		name      string
		overrides map[string]tftypes.Value
		existing  bool
	}{
		{"approval not decided", map[string]tftypes.Value{"approve": tftypes.NewValue(tftypes.Bool, nil)}, false},
		{"matcher on an event that ignores it", map[string]tftypes.Value{"matcher": text("terminal")}, false},
		{"matcher with surrounding space", map[string]tftypes.Value{"event": text("pre_tool_call"), "matcher": text(" terminal")}, false},
		{"timeout of zero", map[string]tftypes.Value{"timeout": number(0)}, false},
		{"timeout above the limit", map[string]tftypes.Value{"timeout": number(301)}, false},
		{"event Hermes does not know", map[string]tftypes.Value{"event": text("on_coffee_break")}, false},
		{"event with uppercase", map[string]tftypes.Value{"event": text("Pre_Tool_Call")}, false},
		{"empty command", map[string]tftypes.Value{"command": text("")}, false},
		{"command with surrounding space", map[string]tftypes.Value{"command": text(" run.sh")}, false},
		{"invalid profile", map[string]tftypes.Value{"profile": text("../assistant")}, false},
		{"same event and command already configured", nil, true},
	}
	for _, test := range cases {
		fake, client := newFakeHermes(t)
		if test.existing {
			fake.add(storedHook{Event: "post_llm_call", Command: testCommand, Timeout: 60})
		}
		if _, diagnostics := createResource(t, &Resource{client: client}, plan(test.overrides)); !diagnostics.HasError() || fake.postCount() != 0 {
			t.Fatalf("%s: diagnostics = %v, posts = %d; want an error and no request", test.name, diagnostics, fake.postCount())
		}
	}
}

func TestHookImport(t *testing.T) {
	_, client := newFakeHermes(t)
	instance := &Resource{client: client}

	response := resource.ImportStateResponse{State: stateFor(t, nil)}
	instance.ImportState(context.Background(), resource.ImportStateRequest{ID: "assistant/post_llm_call/" + testCommand}, &response)
	if response.Diagnostics.HasError() || attribute(t, response.State, "event") != "post_llm_call" || attribute(t, response.State, "command") != testCommand || attribute(t, response.State, "profile") != "assistant" {
		t.Fatalf("import state: diagnostics = %v", response.Diagnostics)
	}
	for _, invalid := range []string{"", "assistant", "assistant/post_llm_call", "assistant/post_llm_call/", "assistant//run.sh", "Assistant/post_llm_call/run.sh", "assistant/Post/run.sh", "assistant/post_llm_call/ run.sh"} {
		response = resource.ImportStateResponse{State: stateFor(t, nil)}
		instance.ImportState(context.Background(), resource.ImportStateRequest{ID: invalid}, &response)
		if !response.Diagnostics.HasError() {
			t.Fatalf("import of %q succeeded, want an error", invalid)
		}
	}
}

func text(value string) tftypes.Value { return tftypes.NewValue(tftypes.String, value) }

func number(value int64) tftypes.Value { return tftypes.NewValue(tftypes.Number, value) }

// plan is a create plan as Terraform would send it: defaults applied,
// computed values unknown, optional values null unless overridden.
func plan(overrides map[string]tftypes.Value) map[string]tftypes.Value {
	values := map[string]tftypes.Value{
		"id":          tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"profile":     text("assistant"),
		"event":       text("post_llm_call"),
		"command":     text(testCommand),
		"matcher":     tftypes.NewValue(tftypes.String, nil),
		"timeout":     number(60),
		"approve":     tftypes.NewValue(tftypes.Bool, true),
		"allowed":     tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue),
		"approved_at": tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"executable":  tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue),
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
		// Not a string attribute: the caller asked for the wrong kind.
		return ""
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

func createResource(t *testing.T, instance *Resource, values map[string]tftypes.Value) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	planned := stateFor(t, values)
	response := resource.CreateResponse{State: planned}
	instance.Create(context.Background(), resource.CreateRequest{Plan: tfsdk.Plan(planned)}, &response)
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

type storedHook struct {
	Event   string `json:"event"`
	Command string `json:"command"`
	Matcher string `json:"matcher"`
	Timeout int    `json:"timeout"`
}

// fakeHermes is an in-memory stand-in for the dashboard hook routes. Like
// Hermes it appends without deduplicating, keeps a consent allowlist keyed by
// event and command, removes every matching hook on delete and revokes the
// command's consent for all events.
type fakeHermes struct {
	mu          sync.Mutex
	list        []storedHook
	consent     map[string]string
	posts       int
	failConsent bool
}

func newFakeHermes(t *testing.T) (*fakeHermes, *hermes.Client) {
	t.Helper()
	fake := &fakeHermes{consent: map[string]string{}}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	client, err := hermes.NewClient(server.URL, "terraform", "not-a-real-password")
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return fake, client
}

func (f *fakeHermes) hooks() []storedHook {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]storedHook(nil), f.list...)
}

func (f *fakeHermes) add(hook storedHook) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.list = append(f.list, hook)
}

func (f *fakeHermes) postCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.posts
}

func (f *fakeHermes) allowed(event, command string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	_, ok := f.consent[event+"\x00"+command]
	return ok
}

func (f *fakeHermes) grant(event, command string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.consent[event+"\x00"+command] = "2026-01-02T03:04:05Z"
}

func (f *fakeHermes) revoke(command string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revokeLocked(command)
}

func (f *fakeHermes) revokeLocked(command string) {
	for key := range f.consent {
		if strings.HasSuffix(key, "\x00"+command) {
			delete(f.consent, key)
		}
	}
}

func (f *fakeHermes) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	validEvents := []string{"on_tool_start", "post_llm_call", "post_tool_call", "pre_llm_call", "pre_tool_call"}
	switch {
	case r.URL.Path == "/auth/password-login":
		w.WriteHeader(http.StatusOK)
	case r.URL.Path == "/api/ops/hooks" && r.Method == http.MethodGet:
		rows := []map[string]any{}
		for _, hook := range f.list {
			approvedAt, allowed := f.consent[hook.Event+"\x00"+hook.Command]
			row := map[string]any{"event": hook.Event, "matcher": nil, "command": hook.Command, "timeout": hook.Timeout, "allowed": allowed, "approved_at": nil, "executable": true}
			if hook.Matcher != "" {
				row["matcher"] = hook.Matcher
			}
			if allowed {
				row["approved_at"] = approvedAt
			}
			rows = append(rows, row)
		}
		writeJSON(w, http.StatusOK, map[string]any{"hooks": rows, "valid_events": validEvents})
	case r.URL.Path == "/api/ops/hooks" && r.Method == http.MethodPost:
		f.posts++
		var body struct {
			Event   string `json:"event"`
			Command string `json:"command"`
			Matcher string `json:"matcher"`
			Timeout *int   `json:"timeout"`
			Approve bool   `json:"approve"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Event == "" || body.Command == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "event and command are required"})
			return
		}
		timeout := 60
		if body.Timeout != nil {
			timeout = *body.Timeout
		}
		f.list = append(f.list, storedHook{Event: body.Event, Command: body.Command, Matcher: body.Matcher, Timeout: timeout})
		approved := false
		if body.Approve && !f.failConsent {
			f.consent[body.Event+"\x00"+body.Command] = "2026-01-02T03:04:05Z"
			approved = true
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "event": body.Event, "command": body.Command, "approved": approved})
	case r.URL.Path == "/api/ops/hooks" && r.Method == http.MethodDelete:
		var body struct {
			Event   string `json:"event"`
			Command string `json:"command"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "invalid"})
			return
		}
		kept := []storedHook{}
		for _, hook := range f.list {
			if hook.Event != body.Event || hook.Command != body.Command {
				kept = append(kept, hook)
			}
		}
		removed := len(kept) < len(f.list)
		f.list = kept
		f.revokeLocked(body.Command)
		if !removed {
			writeJSON(w, http.StatusNotFound, map[string]any{"detail": "No matching hook found"})
			return
		}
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
