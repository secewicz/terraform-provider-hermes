// Package instancesettings manages instance-wide Hermes settings that exist
// exactly once: the update channel, the plugin auto-update switch and a
// profile's shared-metrics consent.
package instancesettings

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

func configure(req resource.ConfigureRequest, resp *resource.ConfigureResponse) *hermes.Client {
	if req.ProviderData == nil {
		return nil
	}
	c, ok := req.ProviderData.(*hermes.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Hermes provider data", fmt.Sprintf("got %T", req.ProviderData))
		return nil
	}
	return c
}


// importSingleton accepts only the fixed id of a singleton resource.
func importSingleton(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse, id string) {
	if req.ID != id {
		resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("Use %s.", id))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), id)...)
}
