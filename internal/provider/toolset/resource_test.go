package toolset

import (
	"context"
	"errors"
	"testing"

	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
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
	for _, name := range []string{"id", "profile", "name", "enabled", "backend_provider", "model", "label", "description", "platform", "platform_label", "available", "configured", "tools", "post_setup_started"} {
		if _, ok := response.Schema.Attributes[name]; !ok {
			t.Fatalf("toolset schema is missing %q", name)
		}
	}
}

func TestValidateConfigAndID(t *testing.T) {
	valid := resourceModel{Profile: types.StringValue("assistant"), Name: types.StringValue("web"), Enabled: types.BoolValue(true)}
	if err := validateConfig(valid); err != nil {
		t.Fatalf("valid toolset config: %v", err)
	}
	if profile, name, err := parseID("assistant:web"); err != nil || profile != "assistant" || name != "web" {
		t.Fatalf("parseID = (%q, %q, %v)", profile, name, err)
	}
	for _, invalid := range []string{"", "assistant", "Assistant:web", "assistant:Web", "assistant:tool set"} {
		if _, _, err := parseID(invalid); err == nil {
			t.Fatalf("parseID(%q) succeeded, want error", invalid)
		}
	}
}

func TestResourceCreateUpdateAndDelete(t *testing.T) {
	client := &fakeToolsetClient{toolsets: []hermes.Toolset{{
		Name: "web", Label: "Web", Description: "Browser tools", Platform: "cli", PlatformLabel: "CLI",
		Enabled: true, Available: true, Configured: true, Tools: []string{"browser", "search"},
	}}}
	instance := &Resource{client: client}
	plan := resourceModel{
		Profile:          types.StringValue("assistant"),
		Name:             types.StringValue("web"),
		Enabled:          types.BoolValue(true),
		Tools:            types.ListNull(types.StringType),
		PostSetupStarted: types.StringNull(),
	}
	state := toolsetState(t, plan)
	createResponse := frameworkresource.CreateResponse{State: state}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(state)}, &createResponse)
	if createResponse.Diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", createResponse.Diagnostics)
	}
	var created resourceModel
	createResponse.Diagnostics.Append(createResponse.State.Get(context.Background(), &created)...)
	if createResponse.Diagnostics.HasError() || created.ID.ValueString() != "assistant:web" || len(created.Tools.Elements()) != 2 {
		t.Fatalf("created state = %#v, diagnostics = %v", created, createResponse.Diagnostics)
	}

	updated := created
	updated.Enabled = types.BoolValue(false)
	updateState := toolsetState(t, updated)
	updateResponse := frameworkresource.UpdateResponse{State: createResponse.State}
	instance.Update(context.Background(), frameworkresource.UpdateRequest{Plan: tfsdk.Plan(updateState), State: createResponse.State}, &updateResponse)
	if updateResponse.Diagnostics.HasError() {
		t.Fatalf("Update diagnostics: %v", updateResponse.Diagnostics)
	}
	if client.lastEnabled == nil || *client.lastEnabled {
		t.Fatalf("last enabled = %#v, want false", client.lastEnabled)
	}

	deleteResponse := frameworkresource.DeleteResponse{State: updateResponse.State}
	instance.Delete(context.Background(), frameworkresource.DeleteRequest{State: updateResponse.State}, &deleteResponse)
	if deleteResponse.Diagnostics.HasError() {
		t.Fatalf("Delete diagnostics: %v", deleteResponse.Diagnostics)
	}
	if client.lastEnabled == nil || *client.lastEnabled {
		t.Fatalf("delete enabled = %#v, want false", client.lastEnabled)
	}
}

type fakeToolsetClient struct {
	toolsets      []hermes.Toolset
	lastEnabled   *bool
	provider      string
	model         string
	providerCalls int
	modelCalls    int
	configCalls   int
	modelsCalls   int
	needsNousAuth bool
	modelErr      error
}

func (f *fakeToolsetClient) GetToolsetConfig(context.Context, string, string) (hermes.ToolsetConfig, error) {
	f.configCalls++
	config := hermes.ToolsetConfig{HasCategory: true}
	if f.provider != "" {
		active := f.provider
		config.ActiveProvider = &active
	}
	return config, nil
}

func (f *fakeToolsetClient) GetToolsetModels(context.Context, string, string, string) (hermes.ToolsetModels, error) {
	f.modelsCalls++
	models := hermes.ToolsetModels{HasModels: true}
	if f.model != "" {
		current := f.model
		models.Current = &current
	}
	return models, nil
}

func (f *fakeToolsetClient) SetToolsetProvider(_ context.Context, _, _, provider string) (hermes.ToolsetProviderResult, error) {
	f.providerCalls++
	f.provider = provider
	return hermes.ToolsetProviderResult{OK: true, NeedsNousAuth: f.needsNousAuth, Feature: "image_gen"}, nil
}

func (f *fakeToolsetClient) SetToolsetModel(_ context.Context, _, _, _, model string) error {
	f.modelCalls++
	if f.modelErr != nil {
		return f.modelErr
	}
	f.model = model
	return nil
}

func (f *fakeToolsetClient) ListToolsets(context.Context, string) ([]hermes.Toolset, error) {
	return append([]hermes.Toolset(nil), f.toolsets...), nil
}

func (f *fakeToolsetClient) SetToolsetEnabled(_ context.Context, _ string, name string, enabled bool) (hermes.ToolsetToggleResult, error) {
	f.lastEnabled = &enabled
	for index := range f.toolsets {
		if f.toolsets[index].Name == name {
			f.toolsets[index].Enabled = enabled
		}
	}
	return hermes.ToolsetToggleResult{OK: true, Name: name, Enabled: enabled}, nil
}

func toolsetState(t *testing.T, model resourceModel) tfsdk.State {
	t.Helper()
	schema := resourceSchema(context.Background(), frameworkresource.SchemaRequest{})
	return tfsdk.State{
		Raw:    tftypes.NewValue(schema.Type().TerraformType(context.Background()), toolsetTerraformValue(t, model)),
		Schema: schema,
	}
}

func toolsetTerraformValue(t *testing.T, model resourceModel) map[string]tftypes.Value {
	return map[string]tftypes.Value{
		"id":                 terraformString(model.ID),
		"profile":            terraformString(model.Profile),
		"name":               terraformString(model.Name),
		"enabled":            terraformBool(model.Enabled),
		"backend_provider":   terraformString(model.Provider),
		"model":              terraformString(model.Model),
		"label":              terraformString(model.Label),
		"description":        terraformString(model.Description),
		"platform":           terraformString(model.Platform),
		"platform_label":     terraformString(model.PlatformLabel),
		"available":          terraformBool(model.Available),
		"configured":         terraformBool(model.Configured),
		"tools":              terraformList(t, model.Tools),
		"post_setup_started": terraformString(model.PostSetupStarted),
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

func terraformList(t *testing.T, value types.List) tftypes.Value {
	t.Helper()
	terraformValue, err := value.ToTerraformValue(context.Background())
	if err != nil {
		t.Fatalf("convert list to Terraform value: %v", err)
	}
	return terraformValue
}

func imageGenClient() *fakeToolsetClient {
	return &fakeToolsetClient{toolsets: []hermes.Toolset{{
		Name: "image_gen", Label: "Image generation", Platform: "cli", PlatformLabel: "CLI", Enabled: true, Available: true, Configured: true,
	}}}
}

func imageGenPlan(provider, model types.String) resourceModel {
	return resourceModel{
		Profile:          types.StringValue("assistant"),
		Name:             types.StringValue("image_gen"),
		Enabled:          types.BoolValue(true),
		Provider:         provider,
		Model:            model,
		Tools:            types.ListNull(types.StringType),
		PostSetupStarted: types.StringNull(),
	}
}

func TestProviderAndModelLifecycle(t *testing.T) {
	client := imageGenClient()
	instance := &Resource{client: client}
	plan := imageGenPlan(types.StringValue("fal"), types.StringValue("flux-pro"))
	state := toolsetState(t, plan)
	create := frameworkresource.CreateResponse{State: state}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(state)}, &create)
	if create.Diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", create.Diagnostics)
	}
	if client.providerCalls != 1 || client.modelCalls != 1 || client.provider != "fal" || client.model != "flux-pro" {
		t.Fatalf("calls = provider %d model %d (%q, %q), want one of each", client.providerCalls, client.modelCalls, client.provider, client.model)
	}
	var created resourceModel
	create.Diagnostics.Append(create.State.Get(context.Background(), &created)...)
	if create.Diagnostics.HasError() || created.Provider.ValueString() != "fal" || created.Model.ValueString() != "flux-pro" {
		t.Fatalf("created state = %#v (%v)", created, create.Diagnostics)
	}

	// A no-op update sends nothing.
	update := frameworkresource.UpdateResponse{State: create.State}
	same := toolsetState(t, created)
	instance.Update(context.Background(), frameworkresource.UpdateRequest{Plan: tfsdk.Plan(same), State: create.State}, &update)
	if update.Diagnostics.HasError() || client.providerCalls != 1 || client.modelCalls != 1 {
		t.Fatalf("calls = provider %d model %d after a no-op update (%v), want 1 and 1", client.providerCalls, client.modelCalls, update.Diagnostics)
	}

	// A new model alone sends only the model.
	next := created
	next.Model = types.StringValue("flux-dev")
	nextState := toolsetState(t, next)
	instance.Update(context.Background(), frameworkresource.UpdateRequest{Plan: tfsdk.Plan(nextState), State: update.State}, &update)
	if update.Diagnostics.HasError() || client.providerCalls != 1 || client.modelCalls != 2 || client.model != "flux-dev" {
		t.Fatalf("calls = provider %d model %d (%v), want only the model written", client.providerCalls, client.modelCalls, update.Diagnostics)
	}

	// A new provider re-sends the model so Hermes validates the pair.
	moved := next
	moved.Provider = types.StringValue("openai")
	movedState := toolsetState(t, moved)
	instance.Update(context.Background(), frameworkresource.UpdateRequest{Plan: tfsdk.Plan(movedState), State: update.State}, &update)
	if update.Diagnostics.HasError() || client.providerCalls != 2 || client.modelCalls != 3 || client.provider != "openai" {
		t.Fatalf("calls = provider %d model %d (%v), want provider and model written", client.providerCalls, client.modelCalls, update.Diagnostics)
	}

	// Drift in Hermes shows up in Read.
	client.provider = "fal"
	read := frameworkresource.ReadResponse{State: update.State}
	instance.Read(context.Background(), frameworkresource.ReadRequest{State: update.State}, &read)
	var drifted resourceModel
	read.Diagnostics.Append(read.State.Get(context.Background(), &drifted)...)
	if read.Diagnostics.HasError() || drifted.Provider.ValueString() != "fal" {
		t.Fatalf("read state = %#v (%v), want the remote provider", drifted, read.Diagnostics)
	}
}

func TestOmittedBackendIsNeverWrittenOrRead(t *testing.T) {
	client := imageGenClient()
	instance := &Resource{client: client}
	plan := imageGenPlan(types.StringNull(), types.StringNull())
	state := toolsetState(t, plan)
	create := frameworkresource.CreateResponse{State: state}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(state)}, &create)
	if create.Diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", create.Diagnostics)
	}
	if client.providerCalls+client.modelCalls+client.configCalls+client.modelsCalls != 0 {
		t.Fatalf("calls = %#v, want no provider or model traffic when neither is configured", client)
	}
	var created resourceModel
	create.Diagnostics.Append(create.State.Get(context.Background(), &created)...)
	if create.Diagnostics.HasError() || !created.Provider.IsNull() || !created.Model.IsNull() {
		t.Fatalf("created state = %#v (%v), want null provider and model", created, create.Diagnostics)
	}
}

func TestEntitlementWarningDoesNotFailCreate(t *testing.T) {
	client := imageGenClient()
	client.needsNousAuth = true
	instance := &Resource{client: client}
	state := toolsetState(t, imageGenPlan(types.StringValue("nous"), types.StringNull()))
	create := frameworkresource.CreateResponse{State: state}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(state)}, &create)
	if create.Diagnostics.HasError() || create.Diagnostics.WarningsCount() != 1 {
		t.Fatalf("diagnostics = %v, want exactly one warning and no error", create.Diagnostics)
	}
}

func TestModelRefusalFailsCreate(t *testing.T) {
	client := imageGenClient()
	client.modelErr = errors.New("unknown model")
	instance := &Resource{client: client}
	state := toolsetState(t, imageGenPlan(types.StringValue("fal"), types.StringValue("nope")))
	create := frameworkresource.CreateResponse{State: state}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(state)}, &create)
	if !create.Diagnostics.HasError() {
		t.Fatal("Create succeeded although Hermes refused the model")
	}
	if client.lastEnabled != nil {
		t.Fatal("the toolset was toggled although the backend selection failed")
	}
}

func TestValidateBackendRefusals(t *testing.T) {
	web := resourceModel{Profile: types.StringValue("assistant"), Name: types.StringValue("web"), Enabled: types.BoolValue(true)}
	for _, test := range []struct {
		name   string
		mutate func(*resourceModel)
	}{
		{"model on a toolset without a catalog", func(m *resourceModel) { m.Model = types.StringValue("x") }},
		{"empty provider", func(m *resourceModel) { m.Provider = types.StringValue(" ") }},
		{"empty model", func(m *resourceModel) {
			m.Name = types.StringValue("image_gen")
			m.Model = types.StringValue("")
		}},
	} {
		candidate := web
		test.mutate(&candidate)
		if err := validateConfig(candidate); err == nil {
			t.Errorf("%s: validateConfig succeeded, want an error", test.name)
		}
	}
	ok := web
	ok.Name = types.StringValue("video_gen")
	ok.Model = types.StringValue("m")
	ok.Provider = types.StringValue("p")
	if err := validateConfig(ok); err != nil {
		t.Fatalf("video_gen with provider and model: %v", err)
	}
}
