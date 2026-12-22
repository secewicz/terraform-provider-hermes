package profile

import (
	"context"
	"testing"

	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestReadRemovesMissingProfile(t *testing.T) {
	instance := &Resource{client: &fakeProfileClient{}}
	state := profileState(t, resourceModel{ID: types.StringValue("gone"), Name: types.StringValue("gone")})
	response := frameworkresource.ReadResponse{State: state}
	instance.Read(context.Background(), frameworkresource.ReadRequest{State: state}, &response)
	if response.Diagnostics.HasError() {
		t.Fatalf("Read diagnostics: %v", response.Diagnostics)
	}
	if !response.State.Raw.IsNull() {
		t.Fatal("an object deleted out of band did not become a null state")
	}
}
