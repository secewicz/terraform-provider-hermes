package skillinstallation

import (
	"context"
	"testing"

	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestReadRemovesMissingInstallation(t *testing.T) {
	instance := &Resource{client: &fakeSkillInstallationClient{}}
	state := installationState(t, resourceModel{
		ID: types.StringValue("assistant:official%2Fproductivity%2Fmorning-brief"), Profile: types.StringValue("assistant"),
		Identifier: types.StringValue("official/productivity/morning-brief"),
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
