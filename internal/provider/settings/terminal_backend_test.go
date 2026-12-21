package settings

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func terminalPlan(backend string, overrides map[string]tftypes.Value) map[string]tftypes.Value {
	values := map[string]tftypes.Value{
		"id":      unknownText(),
		"profile": text("assistant"),
		"backend": text(backend),
		"status":  unknownText(),
		"detail":  unknownText(),
	}
	for name, value := range overrides {
		values[name] = value
	}
	return values
}

func TestTerminalBackendSchemaContract(t *testing.T) {
	typeName, response := schemaOf(NewTerminalBackendResource())
	if typeName != "hermes_terminal_backend" {
		t.Fatalf("type name = %q", typeName)
	}
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "profile", "backend", "status", "detail"} {
		attribute, ok := response.Schema.Attributes[name]
		if !ok || (attribute.GetDescription() == "" && name != "id") {
			t.Fatalf("terminal backend schema: attribute %q missing or undocumented", name)
		}
	}
	for _, name := range []string{"status", "detail"} {
		if !response.Schema.Attributes[name].IsComputed() || response.Schema.Attributes[name].IsOptional() {
			t.Fatalf("%s must be read-only", name)
		}
	}
}

func TestTerminalBackendLifecycle(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &TerminalBackendResource{client: client}

	state, diagnostics := createResource(t, instance, terminalPlan("ssh", nil))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if fake.terminal != "ssh" || fake.lastProfile != "assistant" || attribute(t, state, "id") != "assistant" || attribute(t, state, "backend") != "ssh" {
		t.Fatalf("created: backend = %q, profile = %q", fake.terminal, fake.lastProfile)
	}
	// A backend that needs setup is accepted and reported, not refused.
	if attribute(t, state, "status") != "needs_setup" || attribute(t, state, "detail") != "probe: needs_setup" {
		t.Fatalf("status = %q, detail = %q", attribute(t, state, "status"), attribute(t, state, "detail"))
	}

	state, diagnostics = updateResource(t, instance, state, terminalPlan("local", map[string]tftypes.Value{"id": text("assistant")}))
	if diagnostics.HasError() || fake.terminal != "local" || attribute(t, state, "status") != "ready" {
		t.Fatalf("Update: backend = %q, status = %q, diagnostics = %v", fake.terminal, attribute(t, state, "status"), diagnostics)
	}

	fake.terminalRows["local"] = "unavailable"
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || attribute(t, state, "status") != "unavailable" {
		t.Fatalf("Read: removed = %v, status = %q, diagnostics = %v", removed, attribute(t, state, "status"), diagnostics)
	}

	fake.terminal = "docker"
	state, _, _ = readResource(instance, state)
	if attribute(t, state, "backend") != "docker" {
		t.Fatalf("drifted Read: backend = %q", attribute(t, state, "backend"))
	}
	if diagnostics = deleteResource(instance, state); diagnostics.HasError() || fake.terminal != "local" {
		t.Fatalf("Delete: backend = %q, diagnostics = %v", fake.terminal, diagnostics)
	}
}

func TestTerminalBackendRefusals(t *testing.T) {
	cases := map[string]map[string]tftypes.Value{
		"invalid profile":   terminalPlan("local", map[string]tftypes.Value{"profile": text("../assistant")}),
		"uppercase backend": terminalPlan("Docker", nil),
		"empty backend":     terminalPlan("", nil),
		"backend with path": terminalPlan("a/b", nil),
	}
	for name, values := range cases {
		fake, client := newFakeHermes(t)
		if _, diagnostics := createResource(t, &TerminalBackendResource{client: client}, values); !diagnostics.HasError() || fake.writeCount() != 0 {
			t.Fatalf("%s: diagnostics = %v, writes = %d; want an error and no request", name, diagnostics, fake.writeCount())
		}
	}

	fake, client := newFakeHermes(t)
	_, diagnostics := createResource(t, &TerminalBackendResource{client: client}, terminalPlan("kubernetes", nil))
	if !diagnostics.HasError() || fake.terminal != "local" {
		t.Fatalf("backend Hermes does not know: diagnostics = %v, backend = %q", diagnostics, fake.terminal)
	}
}

func TestTerminalBackendReadRemovesMissingProfile(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &TerminalBackendResource{client: client}
	state, diagnostics := createResource(t, instance, terminalPlan("docker", nil))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	fake.missing = true
	if _, removed, diagnostics := readResource(instance, state); diagnostics.HasError() || !removed {
		t.Fatalf("Read of a missing profile: removed = %v, diagnostics = %v", removed, diagnostics)
	}
	if diagnostics = deleteResource(instance, state); diagnostics.HasError() {
		t.Fatalf("Delete of a missing profile: %v", diagnostics)
	}
}

func TestTerminalBackendImport(t *testing.T) {
	fake, client := newFakeHermes(t)
	fake.terminal = "docker"
	instance := &TerminalBackendResource{client: client}

	state, diagnostics := importResource(t, instance, "default")
	if diagnostics.HasError() || attribute(t, state, "profile") != "default" || attribute(t, state, "id") != "default" {
		t.Fatalf("import state: profile = %q, diagnostics = %v", attribute(t, state, "profile"), diagnostics)
	}
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || attribute(t, state, "backend") != "docker" || fake.lastProfile != "default" {
		t.Fatalf("Read after import: removed = %v, backend = %q, diagnostics = %v", removed, attribute(t, state, "backend"), diagnostics)
	}
	for _, invalid := range []string{"", "Default", "a/b"} {
		if _, diagnostics := importResource(t, instance, invalid); !diagnostics.HasError() {
			t.Fatalf("import of %q succeeded, want an error", invalid)
		}
	}
}
