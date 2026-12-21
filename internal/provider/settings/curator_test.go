package settings

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-go/tftypes"
)

func curatorPlan(paused bool, overrides map[string]tftypes.Value) map[string]tftypes.Value {
	values := map[string]tftypes.Value{
		"id":                 unknownText(),
		"profile":            text("assistant"),
		"paused":             flag(paused),
		"enabled":            tftypes.NewValue(tftypes.Bool, tftypes.UnknownValue),
		"interval_hours":     tftypes.NewValue(tftypes.Number, tftypes.UnknownValue),
		"last_run_at":        unknownText(),
		"min_idle_hours":     tftypes.NewValue(tftypes.Number, tftypes.UnknownValue),
		"stale_after_days":   tftypes.NewValue(tftypes.Number, tftypes.UnknownValue),
		"archive_after_days": tftypes.NewValue(tftypes.Number, tftypes.UnknownValue),
	}
	for name, value := range overrides {
		values[name] = value
	}
	return values
}

func TestCuratorSchemaContract(t *testing.T) {
	typeName, response := schemaOf(NewCuratorResource())
	if typeName != "hermes_curator" {
		t.Fatalf("type name = %q", typeName)
	}
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "profile", "paused", "enabled", "interval_hours", "last_run_at", "min_idle_hours", "stale_after_days", "archive_after_days"} {
		attribute, ok := response.Schema.Attributes[name]
		if !ok || (attribute.GetDescription() == "" && name != "id") {
			t.Fatalf("curator schema: attribute %q missing or undocumented", name)
		}
	}
	for _, name := range []string{"enabled", "interval_hours", "last_run_at", "min_idle_hours", "stale_after_days", "archive_after_days"} {
		if !response.Schema.Attributes[name].IsComputed() || response.Schema.Attributes[name].IsOptional() {
			t.Fatalf("%s must be read-only", name)
		}
	}
}

func TestCuratorLifecycle(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &CuratorResource{client: client}

	state, diagnostics := createResource(t, instance, curatorPlan(true, nil))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	if !fake.curatorPaused || fake.lastProfile != "assistant" || attribute(t, state, "id") != "assistant" || !boolAttribute(t, state, "paused") || !boolAttribute(t, state, "enabled") {
		t.Fatalf("created: paused = %v, profile = %q", fake.curatorPaused, fake.lastProfile)
	}
	if int64Attribute(t, state, "interval_hours") != 168 || int64Attribute(t, state, "stale_after_days") != 30 || !int64IsNull(t, state, "archive_after_days") || attribute(t, state, "last_run_at") != "<null>" {
		t.Fatalf("reported fields: interval = %d, stale = %d, archive null = %v, last run = %q", int64Attribute(t, state, "interval_hours"), int64Attribute(t, state, "stale_after_days"), int64IsNull(t, state, "archive_after_days"), attribute(t, state, "last_run_at"))
	}

	ran := "2026-12-01T03:00:00Z"
	fake.curatorRan = &ran
	state, diagnostics = updateResource(t, instance, state, curatorPlan(false, map[string]tftypes.Value{"id": text("assistant")}))
	if diagnostics.HasError() || fake.curatorPaused || boolAttribute(t, state, "paused") || attribute(t, state, "last_run_at") != ran {
		t.Fatalf("Update: paused = %v, last run = %q, diagnostics = %v", fake.curatorPaused, attribute(t, state, "last_run_at"), diagnostics)
	}

	fake.curatorPaused = true
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || !boolAttribute(t, state, "paused") {
		t.Fatalf("drifted Read: removed = %v, paused = %v, diagnostics = %v", removed, boolAttribute(t, state, "paused"), diagnostics)
	}

	if diagnostics = deleteResource(instance, state); diagnostics.HasError() || fake.curatorPaused {
		t.Fatalf("Delete must resume the curator: paused = %v, diagnostics = %v", fake.curatorPaused, diagnostics)
	}
}

func TestCuratorNeverStartsARun(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &CuratorResource{client: client}
	state, diagnostics := createResource(t, instance, curatorPlan(true, nil))
	if diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", diagnostics)
	}
	readResource(instance, state)
	deleteResource(instance, state)
	// Only the pause route is ever written; two writes are the create and the delete.
	if fake.writeCount() != 2 {
		t.Fatalf("writes = %d, want 2 (pause and resume)", fake.writeCount())
	}
}

func TestCuratorRefusals(t *testing.T) {
	fake, client := newFakeHermes(t)
	for _, profile := range []string{"../assistant", "Assistant", ""} {
		if _, diagnostics := createResource(t, &CuratorResource{client: client}, curatorPlan(true, map[string]tftypes.Value{"profile": text(profile)})); !diagnostics.HasError() || fake.writeCount() != 0 {
			t.Fatalf("profile %q: diagnostics = %v, writes = %d; want an error and no request", profile, diagnostics, fake.writeCount())
		}
	}
}

func TestCuratorReadRemovesMissingProfile(t *testing.T) {
	fake, client := newFakeHermes(t)
	instance := &CuratorResource{client: client}
	state, diagnostics := createResource(t, instance, curatorPlan(false, nil))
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

func TestCuratorImport(t *testing.T) {
	fake, client := newFakeHermes(t)
	fake.curatorPaused = true
	instance := &CuratorResource{client: client}

	state, diagnostics := importResource(t, instance, "assistant")
	if diagnostics.HasError() || attribute(t, state, "profile") != "assistant" || attribute(t, state, "id") != "assistant" {
		t.Fatalf("import state: profile = %q, diagnostics = %v", attribute(t, state, "profile"), diagnostics)
	}
	state, removed, diagnostics := readResource(instance, state)
	if diagnostics.HasError() || removed || !boolAttribute(t, state, "paused") {
		t.Fatalf("Read after import: removed = %v, paused = %v, diagnostics = %v", removed, boolAttribute(t, state, "paused"), diagnostics)
	}
	for _, invalid := range []string{"", "Assistant", "a/b"} {
		if _, diagnostics := importResource(t, instance, invalid); !diagnostics.HasError() {
			t.Fatalf("import of %q succeeded, want an error", invalid)
		}
	}
}
