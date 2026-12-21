package plugin

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	frameworkschema "github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

func TestSchemaContract(t *testing.T) {
	var response frameworkresource.SchemaResponse
	NewResource().Schema(context.Background(), frameworkresource.SchemaRequest{}, &response)
	if response.Diagnostics.HasError() {
		t.Fatalf("schema diagnostics: %v", response.Diagnostics)
	}
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "identifier", "catalog_name", "ref", "inspected_sha", "capability_consent_sha", "capability_consent_hash", "force", "enabled", "name", "version", "description", "source", "runtime_status", "has_dashboard_manifest", "can_remove", "can_update_git", "auth_required", "auth_command", "user_hidden", "removed_reason"} {
		if _, ok := response.Schema.Attributes[name]; !ok {
			t.Fatalf("plugin schema is missing %q", name)
		}
	}
}

func TestValidateConfig(t *testing.T) {
	valid := resourceModel{Identifier: types.StringValue("example/calendar"), Ref: types.StringValue("0123456789012345678901234567890123456789"), Enabled: types.BoolValue(true), Force: types.BoolValue(false)}
	if err := validateConfig(valid); err != nil {
		t.Fatalf("valid plugin config: %v", err)
	}
	for _, test := range []struct {
		name  string
		model resourceModel
	}{
		{name: "neither source", model: resourceModel{Enabled: types.BoolValue(true), Force: types.BoolValue(false)}},
		{name: "both sources", model: resourceModel{Identifier: types.StringValue("example/calendar"), CatalogName: types.StringValue("calendar"), Enabled: types.BoolValue(true), Force: types.BoolValue(false)}},
		{name: "local source", model: resourceModel{Identifier: types.StringValue("file:///tmp/plugin"), Enabled: types.BoolValue(true), Force: types.BoolValue(false)}},
		{name: "insecure source", model: resourceModel{Identifier: types.StringValue("http://example/plugin.git"), Enabled: types.BoolValue(true), Force: types.BoolValue(false)}},
		{name: "short ref", model: resourceModel{Identifier: types.StringValue("example/calendar"), Ref: types.StringValue("main"), Enabled: types.BoolValue(true), Force: types.BoolValue(false)}},
		{name: "unpinned custom source", model: resourceModel{Identifier: types.StringValue("example/calendar"), Enabled: types.BoolValue(true), Force: types.BoolValue(false)}},
		{name: "catalog ref", model: resourceModel{CatalogName: types.StringValue("calendar"), Ref: types.StringValue("0123456789012345678901234567890123456789"), Enabled: types.BoolValue(true), Force: types.BoolValue(false)}},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := validateConfig(test.model); err == nil {
				t.Fatalf("validateConfig(%#v) succeeded, want error", test.model)
			}
		})
	}
}

func TestPluginIDRoundTrip(t *testing.T) {
	name := "category/calendar"
	id := pluginID(name)
	if id != "plugin:category%2Fcalendar" {
		t.Fatalf("pluginID = %q", id)
	}
	parsed, err := parseID(id)
	if err != nil || parsed != name {
		t.Fatalf("parseID = (%q, %v), want %q", parsed, err, name)
	}
}

func TestResourceCreateUpdateAndDelete(t *testing.T) {
	client := &fakePluginClient{plugins: []hermes.AgentPlugin{{
		Name: "calendar", Version: "1.2.3", Description: "Calendar tools", Source: "user",
		RuntimeStatus: "enabled", CanRemove: true, CanUpdateGit: true,
	}}}
	instance := &Resource{client: client}
	plan := resourceModel{
		Identifier: types.StringValue("example/calendar"),
		Ref:        types.StringValue("0123456789012345678901234567890123456789"),
		Force:      types.BoolValue(false),
		Enabled:    types.BoolValue(true),
		Name:       types.StringNull(),
	}
	state := pluginState(t, plan)
	createResponse := frameworkresource.CreateResponse{State: state}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(state)}, &createResponse)
	if createResponse.Diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", createResponse.Diagnostics)
	}
	var created resourceModel
	createResponse.Diagnostics.Append(createResponse.State.Get(context.Background(), &created)...)
	if createResponse.Diagnostics.HasError() || created.Name.ValueString() != "calendar" || created.ID.ValueString() != "plugin:calendar" {
		t.Fatalf("created state = %#v, diagnostics = %v", created, createResponse.Diagnostics)
	}

	updated := created
	updated.Enabled = types.BoolValue(false)
	updateState := pluginState(t, updated)
	updateResponse := frameworkresource.UpdateResponse{State: createResponse.State}
	instance.Update(context.Background(), frameworkresource.UpdateRequest{Plan: tfsdk.Plan(updateState), State: createResponse.State}, &updateResponse)
	if updateResponse.Diagnostics.HasError() || client.lastEnabled == nil || *client.lastEnabled {
		t.Fatalf("Update diagnostics = %v, lastEnabled = %#v", updateResponse.Diagnostics, client.lastEnabled)
	}

	deleteResponse := frameworkresource.DeleteResponse{State: updateResponse.State}
	instance.Delete(context.Background(), frameworkresource.DeleteRequest{State: updateResponse.State}, &deleteResponse)
	if deleteResponse.Diagnostics.HasError() || client.deleteCalls != 1 {
		t.Fatalf("Delete diagnostics = %v, deleteCalls = %d", deleteResponse.Diagnostics, client.deleteCalls)
	}
}

type fakePluginClient struct {
	plugins      []hermes.AgentPlugin
	lastInstall  hermes.AgentPluginInstallRequest
	installCalls int
	deleteCalls  int
	lastEnabled  *bool
}

func (f *fakePluginClient) ListAgentPlugins(context.Context) ([]hermes.AgentPlugin, error) {
	return append([]hermes.AgentPlugin(nil), f.plugins...), nil
}

func (f *fakePluginClient) InstallAgentPlugin(_ context.Context, request hermes.AgentPluginInstallRequest) (hermes.AgentPluginMutationResult, error) {
	f.installCalls++
	f.lastInstall = request
	return hermes.AgentPluginMutationResult{OK: true, PluginName: "calendar", Enabled: request.Enable}, nil
}

func (f *fakePluginClient) SetAgentPluginEnabled(_ context.Context, name string, enabled bool) (hermes.AgentPluginMutationResult, error) {
	f.lastEnabled = &enabled
	for index := range f.plugins {
		if f.plugins[index].Name == name {
			f.plugins[index].RuntimeStatus = "disabled"
			if enabled {
				f.plugins[index].RuntimeStatus = "enabled"
			}
		}
	}
	return hermes.AgentPluginMutationResult{OK: true, Name: name, Enabled: enabled}, nil
}

func (f *fakePluginClient) DeleteAgentPlugin(_ context.Context, name string) (hermes.AgentPluginMutationResult, error) {
	f.deleteCalls++
	for index := range f.plugins {
		if f.plugins[index].Name == name {
			f.plugins = append(f.plugins[:index], f.plugins[index+1:]...)
		}
	}
	return hermes.AgentPluginMutationResult{OK: true, Name: name}, nil
}

func pluginState(t *testing.T, model resourceModel) tfsdk.State {
	t.Helper()
	schema := resourceSchema(context.Background(), frameworkresource.SchemaRequest{})
	return tfsdk.State{
		Raw:    tftypes.NewValue(schema.Type().TerraformType(context.Background()), pluginTerraformValue(model)),
		Schema: schema,
	}
}

func pluginTerraformValue(model resourceModel) map[string]tftypes.Value {
	return map[string]tftypes.Value{
		"id":                      terraformString(model.ID),
		"identifier":              terraformString(model.Identifier),
		"catalog_name":            terraformString(model.CatalogName),
		"ref":                     terraformString(model.Ref),
		"inspected_sha":           terraformString(model.InspectedSHA),
		"capability_consent_sha":  terraformString(model.CapabilityConsentSHA),
		"capability_consent_hash": terraformString(model.CapabilityConsentHash),
		"force":                   terraformBool(model.Force),
		"enabled":                 terraformBool(model.Enabled),
		"name":                    terraformString(model.Name),
		"version":                 terraformString(model.Version),
		"description":             terraformString(model.Description),
		"source":                  terraformString(model.Source),
		"runtime_status":          terraformString(model.RuntimeStatus),
		"has_dashboard_manifest":  terraformBool(model.HasDashboardManifest),
		"can_remove":              terraformBool(model.CanRemove),
		"can_update_git":          terraformBool(model.CanUpdateGit),
		"auth_required":           terraformBool(model.AuthRequired),
		"auth_command":            terraformString(model.AuthCommand),
		"user_hidden":             terraformBool(model.UserHidden),
		"removed_reason":          terraformString(model.RemovedReason),
	}
}

func terraformString(value types.String) tftypes.Value {
	if value.IsNull() {
		return tftypes.NewValue(tftypes.String, nil)
	}
	return tftypes.NewValue(tftypes.String, value.ValueString())
}

func terraformBool(value types.Bool) tftypes.Value {
	if value.IsNull() {
		return tftypes.NewValue(tftypes.Bool, nil)
	}
	return tftypes.NewValue(tftypes.Bool, value.ValueBool())
}

func TestInspectedSHAValidation(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef01234567"
	valid := resourceModel{CatalogName: types.StringValue("calendar"), InspectedSHA: types.StringValue(sha), Enabled: types.BoolValue(true), Force: types.BoolValue(false)}
	if err := validateConfig(valid); err != nil {
		t.Fatalf("catalog install with a reviewed commit: %v", err)
	}
	for _, test := range []struct {
		name   string
		mutate func(*resourceModel)
	}{
		{"short", func(m *resourceModel) { m.InspectedSHA = types.StringValue("main") }},
		{"empty", func(m *resourceModel) { m.InspectedSHA = types.StringValue("") }},
		{"with custom source", func(m *resourceModel) {
			m.CatalogName = types.StringNull()
			m.Identifier = types.StringValue("example/calendar")
			m.Ref = types.StringValue(sha)
		}},
	} {
		candidate := valid
		test.mutate(&candidate)
		if err := validateConfig(candidate); err == nil {
			t.Errorf("%s: validateConfig succeeded, want an error", test.name)
		}
	}
}

func TestInstallForwardsInspectedSHA(t *testing.T) {
	sha := "0123456789abcdef0123456789abcdef01234567"
	client := &fakePluginClient{plugins: []hermes.AgentPlugin{{Name: "calendar", RuntimeStatus: "enabled", CanRemove: true}}}
	instance := &Resource{client: client}
	plan := resourceModel{CatalogName: types.StringValue("calendar"), InspectedSHA: types.StringValue(sha), Force: types.BoolValue(false), Enabled: types.BoolValue(true)}
	state := pluginState(t, plan)
	create := frameworkresource.CreateResponse{State: state}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(state)}, &create)
	if create.Diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", create.Diagnostics)
	}
	if client.lastInstall.InspectedSHA != sha || client.lastInstall.CatalogName != "calendar" || client.lastInstall.Ref != "" {
		t.Fatalf("install request = %#v, want the catalog name with the reviewed commit", client.lastInstall)
	}
	var created resourceModel
	create.Diagnostics.Append(create.State.Get(context.Background(), &created)...)
	if create.Diagnostics.HasError() || created.InspectedSHA.ValueString() != sha {
		t.Fatalf("created state = %#v (%v), want inspected_sha kept in state", created, create.Diagnostics)
	}
}

const (
	consentSHA  = "0123456789abcdef0123456789abcdef01234567"
	consentHash = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
)

func TestCapabilityConsentValidation(t *testing.T) {
	valid := resourceModel{
		CatalogName:           types.StringValue("calendar"),
		CapabilityConsentSHA:  types.StringValue(consentSHA),
		CapabilityConsentHash: types.StringValue(consentHash),
		Enabled:               types.BoolValue(true),
		Force:                 types.BoolValue(false),
	}
	if err := validateConfig(valid); err != nil {
		t.Fatalf("catalog install with a reviewed disclosure: %v", err)
	}
	custom := valid
	custom.CatalogName = types.StringNull()
	custom.Identifier = types.StringValue("example/calendar")
	custom.Ref = types.StringValue(consentSHA)
	if err := validateConfig(custom); err != nil {
		t.Fatalf("custom install with a reviewed disclosure: %v", err)
	}
	for _, test := range []struct {
		name   string
		mutate func(*resourceModel)
	}{
		{"sha without hash", func(m *resourceModel) { m.CapabilityConsentHash = types.StringNull() }},
		{"hash without sha", func(m *resourceModel) { m.CapabilityConsentSHA = types.StringNull() }},
		{"short sha", func(m *resourceModel) { m.CapabilityConsentSHA = types.StringValue("main") }},
		{"uppercase sha", func(m *resourceModel) { m.CapabilityConsentSHA = types.StringValue(strings.ToUpper(consentSHA)) }},
		{"empty sha", func(m *resourceModel) { m.CapabilityConsentSHA = types.StringValue("") }},
		{"short hash", func(m *resourceModel) { m.CapabilityConsentHash = types.StringValue(consentSHA) }},
		{"uppercase hash", func(m *resourceModel) { m.CapabilityConsentHash = types.StringValue(strings.ToUpper(consentHash)) }},
		{"empty hash", func(m *resourceModel) { m.CapabilityConsentHash = types.StringValue("") }},
	} {
		candidate := valid
		test.mutate(&candidate)
		if err := validateConfig(candidate); err == nil {
			t.Errorf("%s: validateConfig succeeded, want an error", test.name)
		}
	}
}

func TestInstallForwardsCapabilityConsent(t *testing.T) {
	client := &fakePluginClient{plugins: []hermes.AgentPlugin{{Name: "calendar", RuntimeStatus: "enabled", CanRemove: true}}}
	instance := &Resource{client: client}
	plan := resourceModel{
		CatalogName:           types.StringValue("calendar"),
		CapabilityConsentSHA:  types.StringValue(consentSHA),
		CapabilityConsentHash: types.StringValue(consentHash),
		Force:                 types.BoolValue(false),
		Enabled:               types.BoolValue(true),
	}
	state := pluginState(t, plan)
	create := frameworkresource.CreateResponse{State: state}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(state)}, &create)
	if create.Diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", create.Diagnostics)
	}
	consent := client.lastInstall.CapabilityConsent
	if consent == nil || consent.SHA != consentSHA || consent.Hash != consentHash {
		t.Fatalf("install request = %#v, want the reviewed disclosure", client.lastInstall)
	}
	var created resourceModel
	create.Diagnostics.Append(create.State.Get(context.Background(), &created)...)
	if create.Diagnostics.HasError() || created.CapabilityConsentSHA.ValueString() != consentSHA || created.CapabilityConsentHash.ValueString() != consentHash {
		t.Fatalf("created state = %#v (%v), want the consent kept in state", created, create.Diagnostics)
	}
}

func TestInstallWithoutConsentSendsNone(t *testing.T) {
	client := &fakePluginClient{plugins: []hermes.AgentPlugin{{Name: "calendar", RuntimeStatus: "enabled", CanRemove: true}}}
	instance := &Resource{client: client}
	plan := resourceModel{CatalogName: types.StringValue("calendar"), Force: types.BoolValue(false), Enabled: types.BoolValue(true)}
	state := pluginState(t, plan)
	create := frameworkresource.CreateResponse{State: state}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(state)}, &create)
	if create.Diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", create.Diagnostics)
	}
	if client.lastInstall.CapabilityConsent != nil {
		t.Fatalf("install request = %#v, want no capability consent", client.lastInstall)
	}
	data, err := json.Marshal(client.lastInstall)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(data), "capability_consent") {
		t.Fatalf("body = %s, want no capability_consent key so existing installs are unchanged", data)
	}
}

func TestConsentAttributesAreReplaceTriggers(t *testing.T) {
	schema := resourceSchema(context.Background(), frameworkresource.SchemaRequest{})
	for _, name := range []string{"capability_consent_sha", "capability_consent_hash"} {
		attribute, ok := schema.Attributes[name].(frameworkschema.StringAttribute)
		if !ok || !attribute.Optional || attribute.Description == "" || len(attribute.PlanModifiers) != 1 {
			t.Errorf("%s = %#v, want an optional described string that forces replacement", name, schema.Attributes[name])
		}
	}
}
