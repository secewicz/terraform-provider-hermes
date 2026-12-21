package gatewayconnection

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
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
	tokenVariable  = "HERMES_TEST_GATEWAY_TOKEN"
	headerVariable = "HERMES_TEST_GATEWAY_HEADER"
)

func TestSchemaContract(t *testing.T) {
	var metadata resource.MetadataResponse
	NewResource().Metadata(context.Background(), resource.MetadataRequest{}, &metadata)
	if metadata.TypeName != "hermes_gateway_connection" {
		t.Fatalf("type name = %q", metadata.TypeName)
	}
	var response resource.SchemaResponse
	NewResource().Schema(context.Background(), resource.SchemaRequest{}, &response)
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "label", "url", "token_env", "header_env", "primary"} {
		attribute, ok := response.Schema.Attributes[name]
		if !ok {
			t.Fatalf("gateway connection schema is missing %q", name)
		}
		if attribute.GetDescription() == "" {
			t.Fatalf("attribute %q has no description", name)
		}
	}
	for _, name := range []string{"token", "headers"} {
		if _, ok := response.Schema.Attributes[name]; ok {
			t.Fatalf("schema must not carry %q values itself", name)
		}
	}
}

func TestGatewayConnectionLifecycle(t *testing.T) {
	t.Setenv(tokenVariable, "first-token-value")
	t.Setenv(headerVariable, "org-header-value")
	fake, client := newFakeHermes(t)
	instance := &Resource{client: client}

	state, diagnostics := createResource(t, instance, plan(map[string]tftypes.Value{"header_env": headers(map[string]string{"X-Org": headerVariable})}))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	stored := fake.connection("homelab")
	if stored == nil || stored.Token != "first-token-value" || stored.Headers["X-Org"] != "org-header-value" || stored.Kind != "remote" || stored.AuthMode != "token" {
		t.Fatalf("stored connection = %#v", stored)
	}
	if attribute(t, state, "id") != "homelab" || boolAttribute(t, state, "primary") {
		t.Fatalf("created state: id = %q, primary = %v", attribute(t, state, "id"), boolAttribute(t, state, "primary"))
	}
	for _, secret := range []string{"first-token-value", "org-header-value"} {
		if strings.Contains(state.Raw.String(), secret) {
			t.Fatalf("state contains the secret %q", secret)
		}
	}

	t.Setenv(tokenVariable, "second-token-value")
	state, diagnostics = updateResource(t, instance, state, plan(map[string]tftypes.Value{
		"id":      text("homelab"),
		"label":   text("Homelab gateway"),
		"url":     text("https://hermes.example.com:8443"),
		"primary": tftypes.NewValue(tftypes.Bool, true),
	}))
	if diagnostics.HasError() {
		t.Fatalf("Update diagnostics: %v", diagnostics)
	}
	stored = fake.connection("homelab")
	if stored == nil || stored.Token != "second-token-value" || stored.Label != "Homelab gateway" || stored.URL != "https://hermes.example.com:8443" || len(stored.Headers) != 0 || fake.primary() != "homelab" {
		t.Fatalf("updated connection = %#v, primary = %q", stored, fake.primary())
	}
	if !boolAttribute(t, state, "primary") {
		t.Fatal("updated state is not primary")
	}

	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || attribute(t, state, "label") != "Homelab gateway" || !boolAttribute(t, state, "primary") {
		t.Fatalf("Read: removed = %v, label = %q, diagnostics = %v", removed, attribute(t, state, "label"), diagnostics)
	}

	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete diagnostics: %v", diagnostics)
	}
	if fake.connection("homelab") != nil || fake.primary() != "local" {
		t.Fatal("destroy left the connection in place")
	}
	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete of an already missing connection: %v", diagnostics)
	}
	if _, removed, diagnostics = readResource(instance, state); diagnostics.HasError() || !removed {
		t.Fatalf("Read of a missing connection: removed = %v, diagnostics = %v", removed, diagnostics)
	}
}

func TestGatewayConnectionKeepsEquivalentURLAndDropsMissingHeaders(t *testing.T) {
	t.Setenv(tokenVariable, "a-token")
	t.Setenv(headerVariable, "a-header")
	fake, client := newFakeHermes(t)
	instance := &Resource{client: client}

	state, diagnostics := createResource(t, instance, plan(map[string]tftypes.Value{
		"url":        text("HTTPS://Hermes.Example.com:443"),
		"header_env": headers(map[string]string{"X-Org": headerVariable, "X-Team": headerVariable}),
	}))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	fake.dropHeader("homelab", "X-Team")
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed {
		t.Fatalf("Read: removed = %v, diagnostics = %v", removed, diagnostics)
	}
	if attribute(t, state, "url") != "HTTPS://Hermes.Example.com:443" {
		t.Fatalf("url = %q, want the configured spelling kept", attribute(t, state, "url"))
	}
	var references map[string]string
	var value types.Map
	state.GetAttribute(context.Background(), fwpath.Root("header_env"), &value)
	value.ElementsAs(context.Background(), &references, false)
	if len(references) != 1 || references["X-Org"] != headerVariable {
		t.Fatalf("header_env after drift = %#v", references)
	}
}

func TestGatewayConnectionRefusesUnsafeOrIncompletePlans(t *testing.T) {
	t.Setenv(tokenVariable, "a-token")
	t.Setenv(headerVariable, "a-header")
	cases := map[string]map[string]tftypes.Value{
		"url without a scheme":    {"url": text("hermes.example.com")},
		"ftp url":                 {"url": text("ftp://hermes.example.com")},
		"trailing slash":          {"url": text("https://hermes.example.com/")},
		"query string":            {"url": text("https://hermes.example.com?a=b")},
		"empty label":             {"label": text(" ")},
		"padded label":            {"label": text(" Homelab")},
		"long label":              {"label": text(strings.Repeat("a", 65))},
		"unset token variable":    {"token_env": text("HERMES_TEST_GATEWAY_TOKEN_UNSET")},
		"invalid token variable":  {"token_env": text("not a name")},
		"reserved id":             {"id": text("local")},
		"uppercase id":            {"id": text("Homelab")},
		"primary false":           {"primary": tftypes.NewValue(tftypes.Bool, false)},
		"forbidden header":        {"header_env": headers(map[string]string{"Authorization": headerVariable})},
		"invalid header name":     {"header_env": headers(map[string]string{"X Org": headerVariable})},
		"unset header variable":   {"header_env": headers(map[string]string{"X-Org": "HERMES_TEST_GATEWAY_HEADER_UNSET"})},
		"header variable is junk": {"header_env": headers(map[string]string{"X-Org": "a b"})},
	}
	for name, overrides := range cases {
		fake, client := newFakeHermes(t)
		if _, diagnostics := createResource(t, &Resource{client: client}, plan(overrides)); !diagnostics.HasError() || fake.posts() != 0 {
			t.Fatalf("%s: diagnostics = %v, posts = %d; want an error and no request", name, diagnostics, fake.posts())
		}
	}
}

func TestGatewayConnectionRefusesAConnectionOfAnotherKind(t *testing.T) {
	fake, client := newFakeHermes(t)
	fake.add(&storedConnection{ID: "box", Kind: "ssh", Label: "Box"})
	instance := &Resource{client: client}

	_, _, diagnostics := readResource(instance, stateFor(t, plan(map[string]tftypes.Value{"id": text("box"), "primary": tftypes.NewValue(tftypes.Bool, false)})))
	if !diagnostics.HasError() {
		t.Fatal("Read of an ssh connection succeeded, want an error")
	}
}

func TestGatewayConnectionImport(t *testing.T) {
	_, client := newFakeHermes(t)
	instance := &Resource{client: client}

	response := resource.ImportStateResponse{State: stateFor(t, nil)}
	instance.ImportState(context.Background(), resource.ImportStateRequest{ID: "homelab"}, &response)
	if response.Diagnostics.HasError() || attribute(t, response.State, "id") != "homelab" {
		t.Fatalf("import state id = %q, diagnostics = %v", attribute(t, response.State, "id"), response.Diagnostics)
	}
	for _, invalid := range []string{"", "local", "Homelab", "a/b", "a:b"} {
		response = resource.ImportStateResponse{State: stateFor(t, nil)}
		instance.ImportState(context.Background(), resource.ImportStateRequest{ID: invalid}, &response)
		if !response.Diagnostics.HasError() {
			t.Fatalf("import of %q succeeded, want an error", invalid)
		}
	}
}

func text(value string) tftypes.Value { return tftypes.NewValue(tftypes.String, value) }

func headers(values map[string]string) tftypes.Value {
	elements := map[string]tftypes.Value{}
	for name, value := range values {
		elements[name] = text(value)
	}
	return tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, elements)
}

// plan is a create plan as Terraform would send it: computed values unknown,
// optional values null unless overridden.
func plan(overrides map[string]tftypes.Value) map[string]tftypes.Value {
	values := map[string]tftypes.Value{
		"id":         tftypes.NewValue(tftypes.String, tftypes.UnknownValue),
		"label":      text("Homelab"),
		"url":        text("https://hermes.example.com"),
		"token_env":  text(tokenVariable),
		"header_env": tftypes.NewValue(tftypes.Map{ElementType: tftypes.String}, nil),
		"primary":    tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue),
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

type storedConnection struct {
	ID       string
	Kind     string
	Label    string
	URL      string
	AuthMode string
	Token    string
	Headers  map[string]string
}

// fakeHermes is an in-memory stand-in for the gateway connection routes. Like
// Hermes it derives an id from the label, requires a token for a remote
// connection, refuses a duplicate label, normalizes the URL and never returns
// a token or a header value.
type fakeHermes struct {
	mu          sync.Mutex
	connections []*storedConnection
	primaryID   string
	posted      int
}

func newFakeHermes(t *testing.T) (*fakeHermes, *hermes.Client) {
	t.Helper()
	fake := &fakeHermes{
		connections: []*storedConnection{{ID: "local", Kind: "local", Label: "This device"}},
		primaryID:   "local",
	}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	client, err := hermes.NewClient(server.URL, "terraform", "not-a-real-password")
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return fake, client
}

func (f *fakeHermes) add(connection *storedConnection) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.connections = append(f.connections, connection)
}

func (f *fakeHermes) connection(id string) *storedConnection {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, stored := range f.connections {
		if stored.ID == id {
			copied := *stored
			return &copied
		}
	}
	return nil
}

func (f *fakeHermes) dropHeader(id, name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, stored := range f.connections {
		if stored.ID == id {
			delete(stored.Headers, name)
		}
	}
}

func (f *fakeHermes) primary() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.primaryID
}

func (f *fakeHermes) posts() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.posted
}

var nonSlug = regexp.MustCompile(`[^a-z0-9]+`)

func (f *fakeHermes) public(stored *storedConnection) map[string]any {
	names := []string{}
	for name := range stored.Headers {
		names = append(names, name)
	}
	return map[string]any{
		"id": stored.ID, "kind": stored.Kind, "label": stored.Label, "url": stored.URL,
		"authMode": stored.AuthMode, "tokenSet": stored.Token != "", "tokenPreview": "set", "headerNames": names,
	}
}

func (f *fakeHermes) registry() map[string]any {
	rows := make([]map[string]any, 0, len(f.connections))
	for _, stored := range f.connections {
		rows = append(rows, f.public(stored))
	}
	return map[string]any{"version": 2, "primary": f.primaryID, "launchMode": "primary", "connections": rows}
}

func (f *fakeHermes) find(id string) *storedConnection {
	for _, stored := range f.connections {
		if stored.ID == id {
			return stored
		}
	}
	return nil
}

func (f *fakeHermes) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	rest := strings.TrimPrefix(r.URL.Path, "/api/gateway-connections/")
	switch {
	case r.URL.Path == "/auth/password-login":
		w.WriteHeader(http.StatusOK)
	case r.URL.Path == "/api/gateway-connections" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, f.registry())
	case r.URL.Path == "/api/gateway-connections" && r.Method == http.MethodPost:
		f.posted++
		var body struct {
			ID       string            `json:"id"`
			Kind     string            `json:"kind"`
			Label    string            `json:"label"`
			URL      string            `json:"url"`
			AuthMode string            `json:"authMode"`
			Token    string            `json:"token"`
			Headers  map[string]string `json:"headers"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil || body.Headers == nil || body.Kind != "remote" || body.Token == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "invalid body"})
			return
		}
		id := body.ID
		if id == "" {
			id = strings.Trim(nonSlug.ReplaceAllString(strings.ToLower(body.Label), "-"), "-")
		}
		for _, other := range f.connections {
			if other.ID != id && strings.EqualFold(other.Label, body.Label) {
				writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "duplicate label"})
				return
			}
		}
		stored := f.find(id)
		if stored == nil {
			stored = &storedConnection{ID: id}
			f.connections = append(f.connections, stored)
		}
		stored.Kind, stored.Label, stored.AuthMode, stored.Token, stored.Headers = "remote", body.Label, body.AuthMode, body.Token, body.Headers
		stored.URL = normalize(body.URL)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "connection": f.public(stored), "registry": f.registry()})
	case strings.HasSuffix(rest, "/primary") && r.Method == http.MethodPost:
		id := strings.TrimSuffix(rest, "/primary")
		if f.find(id) == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"detail": "No connection"})
			return
		}
		f.primaryID = id
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "registry": f.registry()})
	case rest != r.URL.Path && r.Method == http.MethodDelete:
		if f.find(rest) == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"detail": "No connection"})
			return
		}
		kept := f.connections[:0]
		for _, stored := range f.connections {
			if stored.ID != rest {
				kept = append(kept, stored)
			}
		}
		f.connections = kept
		if f.primaryID == rest {
			f.primaryID = "local"
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "registry": f.registry()})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Not found"})
	}
}

// normalize applies the same rules as Hermes' stored URL: lowercase scheme
// and host, default port dropped, no trailing slash.
func normalize(raw string) string {
	value := strings.ToLower(raw)
	value = strings.Replace(value, ":443", "", 1)
	return strings.TrimRight(value, "/")
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
