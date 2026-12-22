package custom

import (
	"context"
	"testing"

	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

// otherEndpointClient lists a different endpoint than the one in state.
type otherEndpointClient struct{ fakeCustomProviderClient }

func (otherEndpointClient) ListCustomEndpoints(context.Context, string) (hermes.CustomEndpointsResponse, error) {
	return hermes.CustomEndpointsResponse{Endpoints: []hermes.CustomEndpoint{{ID: "other", Source: "providers"}}}, nil
}

func TestReadRemovesMissingEndpoint(t *testing.T) {
	instance := &Resource{client: &otherEndpointClient{}}
	state := customState(t, resourceModel{
		ID: types.StringValue("assistant:llama-cpp"), Profile: types.StringValue("assistant"),
		Name: types.StringValue("llama-cpp"), BaseURL: types.StringValue("http://llama:8080/v1"),
		Models: types.ListNull(types.StringType),
	})
	response := frameworkresource.ReadResponse{State: state}
	instance.Read(context.Background(), frameworkresource.ReadRequest{State: state}, &response)
	if response.Diagnostics.HasError() {
		t.Fatalf("Read diagnostics: %v", response.Diagnostics)
	}
	if !response.State.Raw.IsNull() {
		t.Fatal("an object deleted out of band did not become a null state")
	}
}
