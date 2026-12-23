package cron

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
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
	for _, name := range []string{
		"id", "profile", "name", "prompt", "schedule", "deliver", "skills", "model", "model_provider",
		"base_url", "context_from", "enabled_toolsets", "workdir", "paused", "enabled", "state",
		"timezone", "grace_minutes", "catch_up", "wrap_response",
		"next_run_at", "last_run_at", "last_status",
		"script", "no_agent", "reasoning_effort",
	} {
		if _, ok := response.Schema.Attributes[name]; !ok {
			t.Fatalf("schema is missing %q", name)
		}
	}
}

func TestValidateConfig(t *testing.T) {
	skills, diagnostics := types.ListValueFrom(context.Background(), types.StringType, []string{"morning-brief"})
	if diagnostics.HasError() {
		t.Fatalf("skills value: %v", diagnostics)
	}
	valid := resourceModel{
		Profile:  types.StringValue("assistant"),
		Prompt:   types.StringValue("Check my tasks"),
		Schedule: types.StringValue("every 1h"),
		Deliver:  types.StringValue("local"),
		Skills:   skills,
	}
	if err := validateConfig(context.Background(), valid); err != nil {
		t.Fatalf("valid cron config: %v", err)
	}

	skillOnly := valid
	skillOnly.Prompt = types.StringValue("")
	if err := validateConfig(context.Background(), skillOnly); err != nil {
		t.Fatalf("skill-only cron config: %v", err)
	}
	for _, test := range []struct {
		name   string
		mutate func(*resourceModel)
	}{
		{name: "invalid profile", mutate: func(model *resourceModel) { model.Profile = types.StringValue("Assistant") }},
		{name: "missing schedule", mutate: func(model *resourceModel) { model.Schedule = types.StringValue("") }},
		{name: "empty payload", mutate: func(model *resourceModel) {
			model.Prompt = types.StringValue("")
			model.Skills = types.ListNull(types.StringType)
		}},
		{name: "invalid base URL", mutate: func(model *resourceModel) { model.BaseURL = types.StringValue("llama:8080") }},
	} {
		t.Run(test.name, func(t *testing.T) {
			candidate := valid
			test.mutate(&candidate)
			if err := validateConfig(context.Background(), candidate); err == nil {
				t.Fatalf("validateConfig(%#v) succeeded, want an error", candidate)
			}
		})
	}
}

func TestResourceCreateUpdateAndReadLifecycle(t *testing.T) {
	client := &fakeCronClient{}
	instance := &Resource{client: client}
	skills, diagnostics := types.ListValueFrom(context.Background(), types.StringType, []string{"morning-brief"})
	if diagnostics.HasError() {
		t.Fatalf("skills value: %v", diagnostics)
	}
	plan := resourceModel{
		Profile: types.StringValue("assistant"),
		Name:    types.StringValue("task-check"), Prompt: types.StringValue("Check my tasks"),
		Schedule: types.StringValue("every 1h"), Deliver: types.StringValue("local"), Skills: skills,
		Model: types.StringValue("local-model"), ModelProvider: types.StringValue("custom"),
		Paused: types.BoolValue(false), ContextFrom: types.ListNull(types.StringType), EnabledToolsets: types.ListNull(types.StringType),
	}
	planState := cronState(t, plan)
	createResponse := frameworkresource.CreateResponse{State: planState}
	instance.Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(planState)}, &createResponse)
	if createResponse.Diagnostics.HasError() {
		t.Fatalf("Create diagnostics: %v", createResponse.Diagnostics)
	}
	var created resourceModel
	createResponse.Diagnostics.Append(createResponse.State.Get(context.Background(), &created)...)
	if createResponse.Diagnostics.HasError() {
		t.Fatalf("decode Create state: %v", createResponse.Diagnostics)
	}
	if created.ID.ValueString() != "assistant:job123" || created.Schedule.ValueString() != "every 1h" || created.Skills.Elements()[0].(types.String).ValueString() != "morning-brief" {
		t.Fatalf("created state = %#v, want decoded Hermes job", created)
	}

	updatedPlan := created
	updatedPlan.Prompt = types.StringValue("Updated prompt")
	updatedPlan.Paused = types.BoolValue(true)
	updatedPlanState := cronState(t, updatedPlan)
	updateResponse := frameworkresource.UpdateResponse{State: createResponse.State}
	instance.Update(context.Background(), frameworkresource.UpdateRequest{
		Plan: tfsdk.Plan(updatedPlanState), State: createResponse.State,
	}, &updateResponse)
	if updateResponse.Diagnostics.HasError() {
		t.Fatalf("Update diagnostics: %v", updateResponse.Diagnostics)
	}
	if client.job.Prompt != "Updated prompt" || !client.job.IsPaused() {
		t.Fatalf("updated job = %#v, want updated prompt and paused state", client.job)
	}

	readRequest := frameworkresource.ReadRequest{State: updateResponse.State}
	readResponse := frameworkresource.ReadResponse{State: readRequest.State}
	instance.Read(context.Background(), readRequest, &readResponse)
	if readResponse.Diagnostics.HasError() {
		t.Fatalf("Read diagnostics: %v", readResponse.Diagnostics)
	}
	var read resourceModel
	readResponse.Diagnostics.Append(readResponse.State.Get(context.Background(), &read)...)
	if readResponse.Diagnostics.HasError() || !read.Paused.ValueBool() || read.Prompt.ValueString() != "Updated prompt" {
		t.Fatalf("read state = %#v, diagnostics = %v", read, readResponse.Diagnostics)
	}
}

func TestBuildUpdates(t *testing.T) {
	skills, diagnostics := types.ListValueFrom(context.Background(), types.StringType, []string{"one", "two"})
	if diagnostics.HasError() {
		t.Fatalf("skills value: %v", diagnostics)
	}
	plan := resourceModel{
		Name: types.StringValue("new name"), Prompt: types.StringValue("new prompt"),
		Schedule: types.StringValue("every 2h"), Deliver: types.StringValue("local"), Skills: skills,
		Model: types.StringNull(), ModelProvider: types.StringValue("custom"),
		ContextFrom: types.ListNull(types.StringType), EnabledToolsets: types.ListNull(types.StringType),
	}
	state := resourceModel{
		Name: types.StringValue("old name"), Prompt: types.StringValue("old prompt"),
		Schedule: types.StringValue("every 1h"), Deliver: types.StringValue("local"),
		Model: types.StringValue("old-model"), ModelProvider: types.StringNull(),
		Skills: types.ListNull(types.StringType), ContextFrom: types.ListNull(types.StringType), EnabledToolsets: types.ListNull(types.StringType),
	}
	updates, err := buildUpdates(context.Background(), plan, state)
	if err != nil {
		t.Fatalf("buildUpdates: %v", err)
	}
	if updates["name"] != "new name" || updates["prompt"] != "new prompt" || updates["schedule"] != "every 2h" || updates["model"] != nil || updates["provider"] != "custom" {
		t.Fatalf("updates = %#v, want changed cron fields", updates)
	}
	if !reflect.DeepEqual(updates["skills"], []string{"one", "two"}) {
		t.Fatalf("skills update = %#v", updates["skills"])
	}
}

func TestParseID(t *testing.T) {
	profile, jobID, err := parseID("assistant:job123")
	if err != nil || profile != "assistant" || jobID != "job123" {
		t.Fatalf("parseID = (%q, %q, %v)", profile, jobID, err)
	}
	for _, id := range []string{"", "assistant", "Assistant:job123", "assistant:bad/id"} {
		if _, _, err := parseID(id); err == nil {
			t.Fatalf("parseID(%q) succeeded, want error", id)
		}
	}
}

type fakeCronClient struct {
	job hermes.CronJob
}

func (f *fakeCronClient) GetCronJob(context.Context, string, string) (hermes.CronJob, error) {
	return f.job, nil
}

func (f *fakeCronClient) CreateCronJob(_ context.Context, profile string, request hermes.CronJobRequest) (hermes.CronJob, error) {
	provider := request.Provider
	model := request.Model
	f.job = hermes.CronJob{
		ID: "job123", Profile: profile, Name: request.Name, Prompt: request.Prompt,
		Schedule: json.RawMessage(`{"display":"every 1h"}`), ScheduleDisplay: request.Schedule,
		Deliver: json.RawMessage(`"local"`), Skills: request.Skills, Model: &model, Provider: &provider,
		Enabled: !request.Paused, State: "scheduled",
	}
	if request.Paused {
		f.job.State = "paused"
	}
	return f.job, nil
}

func (f *fakeCronClient) UpdateCronJob(_ context.Context, _, _ string, updates map[string]any) (hermes.CronJob, error) {
	if value, ok := updates["name"].(string); ok {
		f.job.Name = value
	}
	if value, ok := updates["prompt"].(string); ok {
		f.job.Prompt = value
	}
	if value, ok := updates["schedule"].(string); ok {
		f.job.ScheduleDisplay = value
	}
	if value, ok := updates["skills"].([]string); ok {
		f.job.Skills = value
	}
	return f.job, nil
}

func (f *fakeCronClient) DeleteCronJob(context.Context, string, string) error {
	f.job = hermes.CronJob{}
	return nil
}

func (f *fakeCronClient) PauseCronJob(context.Context, string, string) (hermes.CronJob, error) {
	f.job.Enabled = false
	f.job.State = "paused"
	return f.job, nil
}

func (f *fakeCronClient) ResumeCronJob(context.Context, string, string) (hermes.CronJob, error) {
	f.job.Enabled = true
	f.job.State = "scheduled"
	return f.job, nil
}

func cronState(t *testing.T, model resourceModel) tfsdk.State {
	t.Helper()
	schema := resourceSchema(context.Background(), frameworkresource.SchemaRequest{})
	return tfsdk.State{
		Raw:    tftypes.NewValue(schema.Type().TerraformType(context.Background()), cronTerraformValue(t, model)),
		Schema: schema,
	}
}

func cronTerraformValue(t *testing.T, model resourceModel) map[string]tftypes.Value {
	t.Helper()
	return map[string]tftypes.Value{
		"id":               tftypes.NewValue(tftypes.String, terraformString(model.ID)),
		"profile":          tftypes.NewValue(tftypes.String, terraformString(model.Profile)),
		"name":             tftypes.NewValue(tftypes.String, terraformString(model.Name)),
		"prompt":           tftypes.NewValue(tftypes.String, terraformString(model.Prompt)),
		"schedule":         tftypes.NewValue(tftypes.String, terraformString(model.Schedule)),
		"deliver":          tftypes.NewValue(tftypes.String, terraformString(model.Deliver)),
		"skills":           terraformList(t, model.Skills),
		"model":            tftypes.NewValue(tftypes.String, terraformString(model.Model)),
		"model_provider":   tftypes.NewValue(tftypes.String, terraformString(model.ModelProvider)),
		"base_url":         tftypes.NewValue(tftypes.String, terraformString(model.BaseURL)),
		"context_from":     terraformList(t, model.ContextFrom),
		"enabled_toolsets": terraformList(t, model.EnabledToolsets),
		"workdir":          tftypes.NewValue(tftypes.String, terraformString(model.Workdir)),
		"script":           tftypes.NewValue(tftypes.String, terraformString(model.Script)),
		"no_agent":         tftypes.NewValue(tftypes.Bool, terraformBool(model.NoAgent)),
		"reasoning_effort": tftypes.NewValue(tftypes.String, terraformString(model.ReasoningEffort)),
		"timezone":         tftypes.NewValue(tftypes.String, terraformString(model.Timezone)),
		"grace_minutes":    tftypes.NewValue(tftypes.Number, terraformInt64(model.GraceMinutes)),
		"catch_up":         tftypes.NewValue(tftypes.Bool, terraformBool(model.CatchUp)),
		"wrap_response":    tftypes.NewValue(tftypes.Bool, terraformBool(model.WrapResponse)),
		"paused":           tftypes.NewValue(tftypes.Bool, terraformBool(model.Paused)),
		"enabled":          tftypes.NewValue(tftypes.Bool, terraformBool(model.Enabled)),
		"state":            tftypes.NewValue(tftypes.String, terraformString(model.State)),
		"next_run_at":      tftypes.NewValue(tftypes.String, terraformString(model.NextRunAt)),
		"last_run_at":      tftypes.NewValue(tftypes.String, terraformString(model.LastRunAt)),
		"last_status":      tftypes.NewValue(tftypes.String, terraformString(model.LastStatus)),
	}
}

func terraformList(t *testing.T, value types.List) tftypes.Value {
	t.Helper()
	terraformValue, err := value.ToTerraformValue(context.Background())
	if err != nil {
		t.Fatalf("convert list to Terraform value: %v", err)
	}
	return terraformValue
}

func terraformString(value types.String) any {
	if value.IsNull() {
		return nil
	}
	return value.ValueString()
}

func terraformBool(value types.Bool) any {
	if value.IsNull() {
		return nil
	}
	return value.ValueBool()
}

func terraformInt64(value types.Int64) any {
	if value.IsNull() {
		return nil
	}
	return value.ValueInt64()
}

func TestSchedulerOptionsRoundTrip(t *testing.T) {
	var diagnostics diag.Diagnostics
	model := resourceModel{
		Profile:      types.StringValue("assistant"),
		Schedule:     types.StringValue("0 7 * * *"),
		Prompt:       types.StringValue("Summarize the night."),
		Timezone:     types.StringValue("Europe/Warsaw"),
		GraceMinutes: types.Int64Value(0),
		CatchUp:      types.BoolValue(false),
		WrapResponse: types.BoolNull(),
	}
	request := requestFromModel(context.Background(), model, &diagnostics)
	if diagnostics.HasError() {
		t.Fatalf("request diagnostics: %v", diagnostics)
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatalf("encode request: %v", err)
	}
	var sent map[string]any
	if err := json.Unmarshal(encoded, &sent); err != nil {
		t.Fatalf("decode request: %v", err)
	}
	if sent["timezone"] != "Europe/Warsaw" || sent["grace_minutes"] != float64(0) || sent["catch_up"] != false {
		t.Fatalf("request = %s, want the timezone, a zero grace window and catch_up false", encoded)
	}
	if _, present := sent["wrap_response"]; present {
		t.Fatalf("request = %s, want wrap_response omitted so Hermes inherits its setting", encoded)
	}

	plan := model
	plan.Timezone = types.StringNull()
	plan.GraceMinutes = types.Int64Value(15)
	plan.CatchUp = types.BoolNull()
	plan.WrapResponse = types.BoolValue(true)
	updates, err := buildUpdates(context.Background(), plan, model)
	if err != nil {
		t.Fatalf("build updates: %v", err)
	}
	encoded, err = json.Marshal(updates)
	if err != nil {
		t.Fatalf("encode updates: %v", err)
	}
	if string(encoded) != `{"catch_up":null,"grace_minutes":15,"timezone":null,"wrap_response":true}` {
		t.Fatalf("updates = %s", encoded)
	}

	zone, grace, wrap := "Europe/Warsaw", int64(15), true
	var state resourceModel
	setRemoteState(context.Background(), &state, "assistant", hermes.CronJob{ID: "job1", Timezone: &zone, GraceMinutes: &grace, WrapResponse: &wrap}, &diagnostics)
	if diagnostics.HasError() {
		t.Fatalf("state diagnostics: %v", diagnostics)
	}
	if state.Timezone.ValueString() != "Europe/Warsaw" || state.GraceMinutes.ValueInt64() != 15 || !state.CatchUp.IsNull() || !state.WrapResponse.ValueBool() {
		t.Fatalf("state = %#v", state)
	}
}

func TestValidateSchedulerOptions(t *testing.T) {
	base := resourceModel{
		Profile:  types.StringValue("assistant"),
		Schedule: types.StringValue("every 1h"),
		Deliver:  types.StringValue("local"),
		Prompt:   types.StringValue("Check the queue."),
	}
	if err := validateConfig(context.Background(), base); err != nil {
		t.Fatalf("valid config: %v", err)
	}
	blank := base
	blank.Timezone = types.StringValue(" ")
	if err := validateConfig(context.Background(), blank); err == nil {
		t.Fatal("a blank timezone was accepted")
	}
	negative := base
	negative.GraceMinutes = types.Int64Value(-1)
	if err := validateConfig(context.Background(), negative); err == nil {
		t.Fatal("a negative grace_minutes was accepted")
	}
}
