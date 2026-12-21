package settings

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func memoryPlan(provider string, overrides map[string]tftypes.Value) map[string]tftypes.Value {
	values := map[string]tftypes.Value{
		"id":            unknownText(),
		"profile":       text("assistant"),
		"provider_name": text(provider),
	}
	for name, value := range overrides {
		values[name] = value
	}
	return values
}

func TestMemoryProviderSchemaContract(t *testing.T) {
	typeName, response := schemaOf(NewMemoryProviderResource())
	if typeName != "hermes_memory_provider" {
		t.Fatalf("type name = %q", typeName)
	}
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "profile", "provider_name"} {
		attribute, ok := response.Schema.Attributes[name]
		if !ok || attribute.GetDescription() == "" && name != "id" {
			t.Fatalf("memory provider schema: attribute %q missing or undocumented", name)
		}
	}
}

func TestMemoryProviderLifecycle(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &MemoryProviderResource{client: client}

	state, diagnostics := createResource(t, instance, memoryPlan("mem0", nil))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if fake.memoryActive != "mem0" || fake.lastProfile != "assistant" || attribute(t, state, "id") != "assistant" || attribute(t, state, "provider_name") != "mem0" {
		t.Fatalf("created: active = %q, profile = %q, id = %q", fake.memoryActive, fake.lastProfile, attribute(t, state, "id"))
	}

	state, diagnostics = updateResource(t, instance, state, memoryPlan("built-in", map[string]tftypes.Value{"id": text("assistant")}))
	if diagnostics.HasError() || fake.memoryActive != "" || attribute(t, state, "provider_name") != "built-in" {
		t.Fatalf("Update to built-in: active = %q, provider = %q, diagnostics = %v", fake.memoryActive, attribute(t, state, "provider_name"), diagnostics)
	}
	// Hermes reports the built-in store as empty; that must not read as drift.
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || attribute(t, state, "provider_name") != "built-in" {
		t.Fatalf("Read: removed = %v, provider = %q, diagnostics = %v", removed, attribute(t, state, "provider_name"), diagnostics)
	}

	// A change made outside Terraform shows up as drift.
	fake.memoryActive = "mem0"
	state, _, diagnostics = readResource(instance, state)
	if diagnostics.HasError() || attribute(t, state, "provider_name") != "mem0" {
		t.Fatalf("drifted Read: provider = %q, diagnostics = %v", attribute(t, state, "provider_name"), diagnostics)
	}

	if diagnostics = deleteResource(instance, state); diagnostics.HasError() || fake.memoryActive != "" {
		t.Fatalf("Delete: active = %q, diagnostics = %v", fake.memoryActive, diagnostics)
	}
}

func TestMemoryProviderRefusals(t *testing.T) {
	cases := map[string]map[string]tftypes.Value{
		"invalid profile":     memoryPlan("mem0", map[string]tftypes.Value{"profile": text("../assistant")}),
		"uppercase profile":   memoryPlan("mem0", map[string]tftypes.Value{"profile": text("Assistant")}),
		"provider with path":  memoryPlan("a/b", nil),
		"provider whitespace": memoryPlan(" mem0", nil),
	}
	for name, values := range cases {
		fake, client := newFakeHermes(t)
		if _, diagnostics := createResource(t, &MemoryProviderResource{client: client}, values); !diagnostics.HasError() || fake.writeCount() != 0 {
			t.Fatalf("%s: diagnostics = %v, writes = %d; want an error and no request", name, diagnostics, fake.writeCount())
		}
	}
}

func TestMemoryProviderSurfacesProviderNotReady(t *testing.T) {
	fake, client := newFakeHermes(t)
	_, diagnostics := createResource(t, &MemoryProviderResource{client: client}, memoryPlan("honcho", nil))
	if !diagnostics.HasError() || fake.memoryActive != "" {
		t.Fatalf("provider that is not ready: diagnostics = %v, active = %q", diagnostics, fake.memoryActive)
	}
	detail := diagnostics.Errors()[0].Detail()
	if !strings.Contains(detail, "honcho") || !strings.Contains(detail, "not ready") || !strings.Contains(detail, "HTTP 400") {
		t.Fatalf("error does not say what Hermes refused: %s", detail)
	}
}

func TestMemoryProviderReadRemovesMissingProfile(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &MemoryProviderResource{client: client}
	state, diagnostics := createResource(t, instance, memoryPlan("mem0", nil))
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

func TestMemoryProviderImport(t *testing.T) {
	fake, client := newFakeHermes(t)
	fake.memoryActive = "mem0"
	instance := &MemoryProviderResource{client: client}

	state, diagnostics := importResource(t, instance, "assistant")
	if diagnostics.HasError() || attribute(t, state, "profile") != "assistant" || attribute(t, state, "id") != "assistant" {
		t.Fatalf("import state: profile = %q, diagnostics = %v", attribute(t, state, "profile"), diagnostics)
	}
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || attribute(t, state, "provider_name") != "mem0" {
		t.Fatalf("Read after import: removed = %v, provider = %q, diagnostics = %v", removed, attribute(t, state, "provider_name"), diagnostics)
	}

	fake.memoryActive = ""
	state, _ = importedRead(t, instance, "assistant")
	if attribute(t, state, "provider_name") != "built-in" {
		t.Fatalf("import of a profile with no external provider: provider = %q", attribute(t, state, "provider_name"))
	}
	for _, invalid := range []string{"", "Assistant", "a/b", "assistant:x"} {
		if _, diagnostics := importResource(t, instance, invalid); !diagnostics.HasError() {
			t.Fatalf("import of %q succeeded, want an error", invalid)
		}
	}
}

func importedRead(t *testing.T, instance resource.Resource, id string) (tfsdk.State, bool) {
	t.Helper()
	imported, diagnostics := importResource(t, instance, id)
	if diagnostics.HasError() {
		t.Fatalf("import %q: %v", id, diagnostics)
	}
	read, removed, diagnostics := readResource(instance, imported)
	if diagnostics.HasError() {
		t.Fatalf("read after import %q: %v", id, diagnostics)
	}
	return read, removed
}
