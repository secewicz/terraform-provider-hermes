package settings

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

func text(value string) tftypes.Value { return tftypes.NewValue(tftypes.String, value) }

func unknownText() tftypes.Value { return tftypes.NewValue(tftypes.String, tftypes.UnknownValue) }

func flag(value bool) tftypes.Value { return tftypes.NewValue(tftypes.Bool, value) }

func stateFor(t *testing.T, instance resource.Resource, values map[string]tftypes.Value) tfsdk.State {
	t.Helper()
	var response resource.SchemaResponse
	instance.Schema(context.Background(), resource.SchemaRequest{}, &response)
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
	if value.IsNull() {
		return "<null>"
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

func int64IsNull(t *testing.T, state tfsdk.State, name string) bool {
	t.Helper()
	var value types.Int64
	if diagnostics := state.GetAttribute(context.Background(), fwpath.Root(name), &value); diagnostics.HasError() {
		t.Fatalf("read attribute %q: %v", name, diagnostics)
	}
	return value.IsNull()
}

func int64Attribute(t *testing.T, state tfsdk.State, name string) int64 {
	t.Helper()
	var value types.Int64
	if diagnostics := state.GetAttribute(context.Background(), fwpath.Root(name), &value); diagnostics.HasError() {
		t.Fatalf("read attribute %q: %v", name, diagnostics)
	}
	return value.ValueInt64()
}

func createResource(t *testing.T, instance resource.Resource, values map[string]tftypes.Value) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	planned := stateFor(t, instance, values)
	response := resource.CreateResponse{State: planned}
	instance.Create(context.Background(), resource.CreateRequest{Plan: tfsdk.Plan(planned)}, &response)
	return response.State, response.Diagnostics
}

func updateResource(t *testing.T, instance resource.Resource, prior tfsdk.State, values map[string]tftypes.Value) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	planned := stateFor(t, instance, values)
	response := resource.UpdateResponse{State: prior}
	instance.Update(context.Background(), resource.UpdateRequest{Plan: tfsdk.Plan(planned), State: prior}, &response)
	return response.State, response.Diagnostics
}

func readResource(instance resource.Resource, state tfsdk.State) (tfsdk.State, bool, diag.Diagnostics) {
	response := resource.ReadResponse{State: state}
	instance.Read(context.Background(), resource.ReadRequest{State: state}, &response)
	if response.State.Raw.IsNull() {
		return state, true, response.Diagnostics
	}
	return response.State, false, response.Diagnostics
}

func deleteResource(instance resource.Resource, state tfsdk.State) diag.Diagnostics {
	response := resource.DeleteResponse{State: state}
	instance.Delete(context.Background(), resource.DeleteRequest{State: state}, &response)
	return response.Diagnostics
}

func importResource(t *testing.T, instance resource.ResourceWithImportState, id string) (tfsdk.State, diag.Diagnostics) {
	t.Helper()
	response := resource.ImportStateResponse{State: stateFor(t, instance, nil)}
	instance.ImportState(context.Background(), resource.ImportStateRequest{ID: id}, &response)
	return response.State, response.Diagnostics
}

func schemaOf(instance resource.Resource) (string, resource.SchemaResponse) {
	var metadata resource.MetadataResponse
	instance.Metadata(context.Background(), resource.MetadataRequest{}, &metadata)
	var response resource.SchemaResponse
	instance.Schema(context.Background(), resource.SchemaRequest{}, &response)
	return metadata.TypeName, response
}

// fakeHermes is an in-memory stand-in for the memory, terminal backend and
// curator routes of the dashboard API. It records every write.
type fakeHermes struct {
	mu            sync.Mutex
	missing       bool
	memoryActive  string
	memoryStatus  map[string]string
	terminal      string
	terminalRows  map[string]string
	curatorPaused bool
	curatorRan    *string
	writes        int
	lastProfile   string
}

func newFakeHermes(t *testing.T) (*fakeHermes, *hermes.Client) {
	t.Helper()
	fake := &fakeHermes{
		memoryStatus: map[string]string{"mem0": "ready", "honcho": "needs_setup"},
		terminal:     "local",
		terminalRows: map[string]string{"local": "ready", "docker": "unavailable", "ssh": "needs_setup"},
	}
	server := httptest.NewServer(http.HandlerFunc(fake.serve))
	t.Cleanup(server.Close)
	client, err := hermes.NewClient(server.URL, "terraform", "not-a-real-password")
	if err != nil {
		t.Fatalf("create client: %v", err)
	}
	return fake, client
}

func (f *fakeHermes) writeCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.writes
}

func (f *fakeHermes) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if r.URL.Path == "/auth/password-login" {
		w.WriteHeader(http.StatusOK)
		return
	}
	f.lastProfile = r.URL.Query().Get("profile")
	if f.missing {
		writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Profile not found"})
		return
	}
	if r.Method == http.MethodPut {
		f.writes++
	}
	switch {
	case r.URL.Path == "/api/memory" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{"active": f.memoryActive, "providers": []any{}, "builtin_files": map[string]int{"memory": 0, "user": 0}})
	case r.URL.Path == "/api/memory/provider" && r.Method == http.MethodPut:
		var body struct {
			Provider string `json:"provider"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": "invalid body"})
			return
		}
		name := strings.TrimSpace(body.Provider)
		switch strings.ToLower(name) {
		case "", "default", "builtin", "built-in", "none":
			name = ""
		}
		if name != "" && f.memoryStatus[name] != "ready" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "Memory provider '" + name + "' is not ready"})
			return
		}
		f.memoryActive = name
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "active": name})
	case r.URL.Path == "/api/tools/terminal/backends" && r.Method == http.MethodGet:
		backends := []map[string]any{}
		for name, status := range f.terminalRows {
			backends = append(backends, map[string]any{"name": name, "label": name, "description": "", "active": name == f.terminal, "status": status, "detail": "probe: " + status})
		}
		writeJSON(w, http.StatusOK, map[string]any{"active": f.terminal, "backends": backends})
	case r.URL.Path == "/api/tools/terminal/backend" && r.Method == http.MethodPut:
		var body struct {
			Backend string `json:"backend"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": "invalid body"})
			return
		}
		if _, ok := f.terminalRows[body.Backend]; !ok {
			writeJSON(w, http.StatusBadRequest, map[string]any{"detail": "Unknown terminal backend"})
			return
		}
		f.terminal = body.Backend
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "backend": body.Backend})
	case r.URL.Path == "/api/curator" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"enabled":            true,
			"paused":             f.curatorPaused,
			"interval_hours":     168,
			"last_run_at":        f.curatorRan,
			"min_idle_hours":     2.5,
			"stale_after_days":   30,
			"archive_after_days": nil,
		})
	case r.URL.Path == "/api/curator/paused" && r.Method == http.MethodPut:
		var body struct {
			Paused bool `json:"paused"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusUnprocessableEntity, map[string]any{"detail": "invalid body"})
			return
		}
		f.curatorPaused = body.Paused
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "paused": body.Paused})
	default:
		writeJSON(w, http.StatusNotFound, map[string]any{"detail": "Not found"})
	}
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
