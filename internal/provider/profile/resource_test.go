package profile

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

func TestProfileSchemaContract(t *testing.T) {
	instance := NewResource()
	var response frameworkresource.SchemaResponse
	instance.Schema(context.Background(), frameworkresource.SchemaRequest{}, &response)
	if response.Diagnostics.HasError() {
		t.Fatalf("schema diagnostics: %v", response.Diagnostics)
	}
	if diagnostics := response.Schema.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema validation diagnostics: %v", diagnostics)
	}
	for _, name := range []string{"id", "name", "description", "clone_from", "clone_all", "no_skills", "mirror_credentials", "share_auth", "is_default", "model", "model_provider", "has_env", "skill_count", "gateway_running"} {
		if _, ok := response.Schema.Attributes[name]; !ok {
			t.Fatalf("profile schema is missing %q", name)
		}
	}
}

func TestValidateProfileName(t *testing.T) {
	for _, test := range []struct {
		name      string
		value     string
		wantError bool
	}{
		{name: "valid", value: "assistant"},
		{name: "hyphen", value: "personal-helper"},
		{name: "default protected", value: "default", wantError: true},
		{name: "uppercase", value: "Assistant", wantError: true},
		{name: "space", value: "personal helper", wantError: true},
		{name: "empty", wantError: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := validateName(types.StringValue(test.value))
			if (err != nil) != test.wantError {
				t.Fatalf("validateName(%q) error = %v, wantError = %t", test.value, err, test.wantError)
			}
		})
	}
}

func TestFindProfileAndRemoteState(t *testing.T) {
	model := &resourceModel{}
	remote := hermes.Profile{
		Name:           "assistant",
		IsDefault:      false,
		Description:    "Personal helper",
		HasEnv:         true,
		SkillCount:     4,
		GatewayRunning: true,
	}
	if found, ok := findProfile([]hermes.Profile{remote}, "assistant"); !ok || found.Name != "assistant" {
		t.Fatalf("findProfile() = %#v, %t; want assistant", found, ok)
	}
	if _, ok := findProfile([]hermes.Profile{remote}, "missing"); ok {
		t.Fatal("findProfile found a missing profile")
	}
	setRemoteState(model, remote)
	if model.ID.ValueString() != "assistant" || model.Description.ValueString() != "Personal helper" || !model.HasEnv.ValueBool() || model.SkillCount.ValueInt64() != 4 || !model.GatewayRunning.ValueBool() {
		t.Fatalf("remote state = %#v, want decoded profile", model)
	}
}

func TestResourceCreateAndReadLifecycle(t *testing.T) {
	client := &fakeProfileClient{}
	instance := &Resource{client: client}
	plan := resourceModel{
		Name:        types.StringValue("assistant"),
		Description: types.StringValue("Personal helper"),
		CloneFrom:   types.StringValue("default"),
		NoSkills:    types.BoolValue(true),
	}
	planState := profileState(t, plan)
	createRequest := frameworkresource.CreateRequest{Plan: tfsdk.Plan(planState)}
	createResponse := frameworkresource.CreateResponse{State: planState}
	instance.Create(context.Background(), createRequest, &createResponse)
	if createResponse.Diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", createResponse.Diagnostics)
	}
	if client.created.Name != "assistant" || client.created.CloneFrom != "default" || !client.created.NoSkills {
		t.Fatalf("create request = %#v, want clone options", client.created)
	}
	if client.created.MirrorCredentials != nil || client.created.ShareAuth != nil {
		t.Fatalf("create request = %#v, want unset credential options to stay unset", client.created)
	}

	var created resourceModel
	createResponse.Diagnostics.Append(createResponse.State.Get(context.Background(), &created)...)
	if createResponse.Diagnostics.HasError() {
		t.Fatalf("decode Create state: %v", createResponse.Diagnostics)
	}
	if created.ID.ValueString() != "assistant" || created.Name.ValueString() != "assistant" || created.SkillCount.ValueInt64() != 3 {
		t.Fatalf("created state = %#v, want remote profile values", created)
	}

	readRequest := frameworkresource.ReadRequest{State: createResponse.State}
	readResponse := frameworkresource.ReadResponse{State: readRequest.State}
	instance.Read(context.Background(), readRequest, &readResponse)
	if readResponse.Diagnostics.HasError() {
		t.Fatalf("Read diagnostics: %v", readResponse.Diagnostics)
	}
	var read resourceModel
	readResponse.Diagnostics.Append(readResponse.State.Get(context.Background(), &read)...)
	if readResponse.Diagnostics.HasError() || read.Description.ValueString() != "Personal helper" {
		t.Fatalf("read state = %#v, diagnostics = %v", read, readResponse.Diagnostics)
	}
}

type fakeProfileClient struct {
	profiles   []hermes.Profile
	created    hermes.CreateProfileRequest
	modelCalls int
	modelErr   error
}

func (f *fakeProfileClient) SetProfileModel(_ context.Context, name, provider, model string) error {
	f.modelCalls++
	if f.modelErr != nil {
		return f.modelErr
	}
	for index := range f.profiles {
		if f.profiles[index].Name == name {
			f.profiles[index].Provider = &provider
			f.profiles[index].Model = &model
		}
	}
	return nil
}

func (f *fakeProfileClient) ListProfiles(context.Context) ([]hermes.Profile, error) {
	if len(f.profiles) == 0 {
		f.profiles = []hermes.Profile{{Name: "assistant", Description: "Personal helper", SkillCount: 3}}
	}
	return f.profiles, nil
}

func (f *fakeProfileClient) CreateProfile(_ context.Context, request hermes.CreateProfileRequest) error {
	f.created = request
	f.profiles = []hermes.Profile{{Name: request.Name, Description: request.Description, SkillCount: 3}}
	return nil
}

func (f *fakeProfileClient) RenameProfile(_ context.Context, name, newName string) error {
	for index := range f.profiles {
		if f.profiles[index].Name == name {
			f.profiles[index].Name = newName
		}
	}
	return nil
}

func (f *fakeProfileClient) UpdateProfileDescription(_ context.Context, name, description string) error {
	for index := range f.profiles {
		if f.profiles[index].Name == name {
			f.profiles[index].Description = description
		}
	}
	return nil
}

func (f *fakeProfileClient) DeleteProfile(_ context.Context, name string) error {
	for index := range f.profiles {
		if f.profiles[index].Name == name {
			f.profiles = append(f.profiles[:index], f.profiles[index+1:]...)
			break
		}
	}
	return nil
}

func profileState(t *testing.T, model resourceModel) tfsdk.State {
	t.Helper()
	schema := resourceSchema(context.Background(), frameworkresource.SchemaRequest{})
	return tfsdk.State{
		Raw:    tftypes.NewValue(schema.Type().TerraformType(context.Background()), profileTerraformValue(model)),
		Schema: schema,
	}
}

func profileTerraformValue(model resourceModel) map[string]tftypes.Value {
	return map[string]tftypes.Value{
		"id":                 terraformString(model.ID),
		"name":               terraformString(model.Name),
		"description":        terraformString(model.Description),
		"clone_from":         terraformString(model.CloneFrom),
		"clone_all":          terraformBool(model.CloneAll),
		"no_skills":          terraformBool(model.NoSkills),
		"mirror_credentials": terraformBool(model.MirrorCredentials),
		"share_auth":         terraformBool(model.ShareAuth),
		"is_default":         terraformBool(model.IsDefault),
		"model":              terraformString(model.Model),
		"model_provider":     terraformString(model.ModelProvider),
		"has_env":            terraformBool(model.HasEnv),
		"skill_count":        terraformInt64(model.SkillCount),
		"gateway_running":    terraformBool(model.GatewayRunning),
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

func terraformInt64(value types.Int64) tftypes.Value {
	if value.IsNull() {
		return tftypes.NewValue(tftypes.Number, nil)
	}
	return tftypes.NewValue(tftypes.Number, value.ValueInt64())
}

func TestModelSelectionLifecycle(t *testing.T) {
	client := &fakeProfileClient{}
	instance := &Resource{client: client}
	plan := resourceModel{
		Name:          types.StringValue("assistant"),
		Description:   types.StringValue("Personal helper"),
		Model:         types.StringValue("claude-sonnet-5-5"),
		ModelProvider: types.StringValue("anthropic"),
	}
	planState := profileState(t, plan)
	create := frameworkresource.CreateResponse{State: planState}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(planState)}, &create)
	if create.Diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", create.Diagnostics)
	}
	if client.modelCalls != 1 {
		t.Fatalf("model calls = %d, want 1", client.modelCalls)
	}
	var created resourceModel
	create.Diagnostics.Append(create.State.Get(context.Background(), &created)...)
	if create.Diagnostics.HasError() || created.Model.ValueString() != "claude-sonnet-5-5" || created.ModelProvider.ValueString() != "anthropic" {
		t.Fatalf("created state = %#v (%v), want the selected model", created, create.Diagnostics)
	}

	// An unchanged model sends nothing; a changed one sends exactly one call.
	same := profileState(t, created)
	update := frameworkresource.UpdateResponse{State: create.State}
	instance.Update(context.Background(), frameworkresource.UpdateRequest{Plan: tfsdk.Plan(same), State: create.State}, &update)
	if update.Diagnostics.HasError() || client.modelCalls != 1 {
		t.Fatalf("model calls = %d after a no-op update (%v), want 1", client.modelCalls, update.Diagnostics)
	}
	next := created
	next.Model = types.StringValue("claude-opus-5-5")
	nextState := profileState(t, next)
	instance.Update(context.Background(), frameworkresource.UpdateRequest{Plan: tfsdk.Plan(nextState), State: update.State}, &update)
	if update.Diagnostics.HasError() || client.modelCalls != 2 || *client.profiles[0].Model != "claude-opus-5-5" {
		t.Fatalf("model calls = %d (%v), want the new model written", client.modelCalls, update.Diagnostics)
	}
}

func TestOmittedModelIsNeverWritten(t *testing.T) {
	client := &fakeProfileClient{}
	instance := &Resource{client: client}
	plan := resourceModel{Name: types.StringValue("assistant")}
	planState := profileState(t, plan)
	create := frameworkresource.CreateResponse{State: planState}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(planState)}, &create)
	if create.Diagnostics.HasError() || client.modelCalls != 0 {
		t.Fatalf("model calls = %d (%v), want none when the model is not configured", client.modelCalls, create.Diagnostics)
	}
}

func TestCreateRollsBackWhenModelIsRefused(t *testing.T) {
	client := &fakeProfileClient{modelErr: errors.New("model rejected")}
	instance := &Resource{client: client}
	plan := resourceModel{
		Name:          types.StringValue("assistant"),
		Model:         types.StringValue("nope"),
		ModelProvider: types.StringValue("anthropic"),
	}
	planState := profileState(t, plan)
	create := frameworkresource.CreateResponse{State: planState}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(planState)}, &create)
	if !create.Diagnostics.HasError() {
		t.Fatal("Create succeeded although Hermes refused the model")
	}
	if len(client.profiles) != 0 {
		t.Fatalf("profiles = %#v, want the new profile rolled back", client.profiles)
	}
}

func TestValidateModelRequiresBothValues(t *testing.T) {
	for _, test := range []struct {
		name      string
		model     types.String
		provider  types.String
		wantError bool
	}{
		{name: "neither", model: types.StringNull(), provider: types.StringNull()},
		{name: "both", model: types.StringValue("m"), provider: types.StringValue("p")},
		{name: "model only", model: types.StringValue("m"), provider: types.StringNull(), wantError: true},
		{name: "provider only", model: types.StringNull(), provider: types.StringValue("p"), wantError: true},
		{name: "blank", model: types.StringValue(" "), provider: types.StringValue("p"), wantError: true},
		{name: "unknown", model: types.StringUnknown(), provider: types.StringNull()},
	} {
		t.Run(test.name, func(t *testing.T) {
			err := validateModel(resourceModel{Model: test.model, ModelProvider: test.provider})
			if (err != nil) != test.wantError {
				t.Fatalf("validateModel error = %v, wantError = %t", err, test.wantError)
			}
		})
	}
}

func TestOmittedDescriptionStaysNull(t *testing.T) {
	state := resourceModel{Description: types.StringNull()}
	setRemoteState(&state, hermes.Profile{Name: "assistant"})
	if !state.Description.IsNull() {
		t.Fatalf("description = %#v, want null for an empty remote description", state.Description)
	}
}

func TestCreateRequestSendsExplicitCredentialOptions(t *testing.T) {
	request := createRequest(resourceModel{
		Name:              types.StringValue("isolated"),
		MirrorCredentials: types.BoolValue(false),
		ShareAuth:         types.BoolValue(false),
	})
	if request.MirrorCredentials == nil || *request.MirrorCredentials || request.ShareAuth == nil || *request.ShareAuth {
		t.Fatalf("create request = %#v, want both options sent as false", request)
	}
	body, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), `"mirror_credentials":false`) || !strings.Contains(string(body), `"share_auth":false`) {
		t.Fatalf("create body = %s, want explicit false values", body)
	}
	unset, err := json.Marshal(createRequest(resourceModel{Name: types.StringValue("plain")}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(unset), "mirror_credentials") || strings.Contains(string(unset), "share_auth") {
		t.Fatalf("create body = %s, want unset options omitted", unset)
	}
}
