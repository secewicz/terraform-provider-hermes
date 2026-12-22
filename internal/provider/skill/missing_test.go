package skill

import (
	"context"
	"testing"

	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestReadRemovesMissingEnabledSkill(t *testing.T) {
	instance := &Resource{client: &fakeSkillClient{}}
	state := skillState(t, resourceModel{
		ID: types.StringValue("assistant:gone"), Profile: types.StringValue("assistant"),
		Name: types.StringValue("gone"), Enabled: types.BoolValue(true),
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
