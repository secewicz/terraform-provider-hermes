package cron

import (
	"context"
	"testing"

	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

// goneCronClient behaves like Hermes after the job was deleted out of band.
type goneCronClient struct{ fakeCronClient }

func (goneCronClient) GetCronJob(context.Context, string, string) (hermes.CronJob, error) {
	return hermes.CronJob{}, &hermes.HTTPError{Method: "GET", Path: "/api/cron/jobs/job123", StatusCode: 404}
}

func TestReadRemovesMissingJob(t *testing.T) {
	instance := &Resource{client: &goneCronClient{}}
	state := cronState(t, resourceModel{
		ID: types.StringValue("assistant:job123"), Profile: types.StringValue("assistant"),
		Name: types.StringValue("task-check"), Prompt: types.StringValue("Check my tasks"),
		Schedule: types.StringValue("every 1h"), Deliver: types.StringValue("local"),
		Skills: types.ListNull(types.StringType), ContextFrom: types.ListNull(types.StringType),
		EnabledToolsets: types.ListNull(types.StringType), Paused: types.BoolValue(false),
	})
	response := frameworkresource.ReadResponse{State: state}
	instance.Read(context.Background(), frameworkresource.ReadRequest{State: state}, &response)
	if response.Diagnostics.HasError() {
		t.Fatalf("Read diagnostics: %v", response.Diagnostics)
	}
	if !response.State.Raw.IsNull() {
		t.Fatal("a job deleted out of band did not become a null state")
	}
}
