package cron

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

func scriptJob() resourceModel {
	return resourceModel{
		Profile: types.StringValue("default"), Schedule: types.StringValue("every 1h"), Deliver: types.StringValue("local"),
		Script: types.StringValue("sweep.py"), NoAgent: types.BoolValue(true),
		Skills: types.ListNull(types.StringType), ContextFrom: types.ListNull(types.StringType),
		EnabledToolsets: types.ListNull(types.StringType),
	}
}

func TestValidateScriptJobs(t *testing.T) {
	gated := scriptJob()
	gated.NoAgent = types.BoolNull()
	effort := scriptJob()
	effort.ReasoningEffort = types.StringValue("low")
	for name, model := range map[string]resourceModel{"no_agent": scriptJob(), "script only": gated, "effort": effort} {
		if err := validateConfig(context.Background(), model); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	for _, script := range []string{"/etc/passwd", "../x.sh", "sub/x.py", "~x.sh", ".env", "echo hi", "x.sh;id", " x.sh", `a\b.py`} {
		model := scriptJob()
		model.Script = types.StringValue(script)
		if err := validateConfig(context.Background(), model); err == nil {
			t.Errorf("script %q was accepted", script)
		}
	}
	for name, mutate := range map[string]func(*resourceModel){
		"no_agent without script":   func(m *resourceModel) { m.Script = types.StringNull() },
		"no_agent with empty":       func(m *resourceModel) { m.Script = types.StringValue("") },
		"no_agent with only prompt": func(m *resourceModel) { m.Script = types.StringNull(); m.Prompt = types.StringValue("x") },
		"unknown effort":            func(m *resourceModel) { m.ReasoningEffort = types.StringValue("hgih") },
		"effort Hermes rewrites":    func(m *resourceModel) { m.ReasoningEffort = types.StringValue("High") },
	} {
		model := scriptJob()
		mutate(&model)
		if err := validateConfig(context.Background(), model); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
}

// droppingClient behaves like Hermes: the create route has no
// reasoning_effort field, the update route does.
type droppingClient struct {
	fakeCronClient
	sent      hermes.CronJobRequest
	updates   []map[string]any
	updateErr error
}

func (d *droppingClient) CreateCronJob(_ context.Context, profile string, request hermes.CronJobRequest) (hermes.CronJob, error) {
	d.sent = request
	script := request.Script
	d.job = hermes.CronJob{ID: "job1", Profile: profile, Script: &script, NoAgent: request.NoAgent, ScheduleDisplay: request.Schedule}
	return d.job, nil
}

func (d *droppingClient) UpdateCronJob(_ context.Context, _, _ string, updates map[string]any) (hermes.CronJob, error) {
	d.updates = append(d.updates, updates)
	if d.updateErr != nil {
		return hermes.CronJob{}, d.updateErr
	}
	if value, ok := updates["reasoning_effort"].(string); ok {
		d.job.ReasoningEffort = &value
	}
	return d.job, nil
}

func createJob(t *testing.T, client *droppingClient, plan resourceModel) (resourceModel, frameworkresource.CreateResponse) {
	t.Helper()
	planState := cronState(t, plan)
	response := frameworkresource.CreateResponse{State: planState}
	(&Resource{client: client}).Create(context.Background(), frameworkresource.CreateRequest{Plan: tfsdk.Plan(planState)}, &response)
	var state resourceModel
	if diagnostics := response.State.Get(context.Background(), &state); diagnostics.HasError() {
		t.Fatalf("decode state: %v", diagnostics)
	}
	return state, response
}

func TestCreateSendsScriptAndWritesReasoningEffort(t *testing.T) {
	client := &droppingClient{}
	plan := scriptJob()
	plan.ReasoningEffort = types.StringValue("high")
	state, response := createJob(t, client, plan)
	if response.Diagnostics.HasError() {
		t.Fatalf("Create: %v", response.Diagnostics)
	}
	encoded, err := json.Marshal(client.sent)
	if err != nil {
		t.Fatal(err)
	}
	var sent map[string]any
	if err := json.Unmarshal(encoded, &sent); err != nil {
		t.Fatal(err)
	}
	if sent["script"] != "sweep.py" || sent["no_agent"] != true {
		t.Fatalf("create body = %s", encoded)
	}
	if len(client.updates) != 1 || client.updates[0]["reasoning_effort"] != "high" {
		t.Fatalf("updates = %#v", client.updates)
	}
	if state.Script.ValueString() != "sweep.py" || !state.NoAgent.ValueBool() || state.ReasoningEffort.ValueString() != "high" {
		t.Fatalf("state = %#v", state)
	}
}

func TestCreateKeepsTheJobWhenReasoningEffortFails(t *testing.T) {
	client := &droppingClient{updateErr: errors.New("boom")}
	plan := scriptJob()
	plan.ReasoningEffort = types.StringValue("high")
	state, response := createJob(t, client, plan)
	if !response.Diagnostics.HasError() {
		t.Fatal("the failed write was not reported")
	}
	if state.ID.ValueString() != "default:job1" || !state.ReasoningEffort.IsNull() {
		t.Fatalf("state = %#v, want the created job without the pin", state)
	}
}

func TestUpdateAndClearScriptFields(t *testing.T) {
	state := scriptJob()
	state.ReasoningEffort = types.StringValue("low")
	plan := scriptJob()
	plan.Script = types.StringValue("")
	plan.NoAgent = types.BoolValue(false)
	plan.ReasoningEffort = types.StringValue("")
	updates, err := buildUpdates(context.Background(), plan, state)
	if err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(updates)
	if err != nil {
		t.Fatal(err)
	}
	if string(encoded) != `{"no_agent":false,"reasoning_effort":"","script":""}` {
		t.Fatalf("updates = %s", encoded)
	}

	read := plan
	var diagnostics diag.Diagnostics
	setRemoteState(context.Background(), &read, "default", hermes.CronJob{ID: "job1"}, &diagnostics)
	if !read.Script.Equal(types.StringValue("")) || !read.ReasoningEffort.Equal(types.StringValue("")) || read.NoAgent.ValueBool() {
		t.Fatalf("cleared values read back as %#v", read)
	}
}
