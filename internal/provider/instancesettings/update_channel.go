package instancesettings

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

const updateChannelID = "update_channel"

type updateChannelModel struct {
	ID      types.String `tfsdk:"id"`
	Channel types.String `tfsdk:"channel"`
}

// UpdateChannelResource manages the update channel of a source install.
type UpdateChannelResource struct{ client *hermes.Client }

func NewUpdateChannelResource() resource.Resource { return &UpdateChannelResource{} }

func (r *UpdateChannelResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_update_channel"
}

func (r *UpdateChannelResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the update channel of this Hermes install (Settings in the app). Setting the channel only saves the choice and refreshes Hermes' update check: it never applies an update. Only git source installs that are not managed externally can change channel; Hermes refuses the change on any other install.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Description:   "Always `update_channel`: an install has one update channel.",
			},
			"channel": schema.StringAttribute{
				Required:    true,
				Description: "Update channel: `stable`, `canary` or `main`.",
			},
		},
	}
}

func (r *UpdateChannelResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configure(req, resp)
}

func (r *UpdateChannelResource) write(ctx context.Context, plan *updateChannelModel) error {
	channel := plan.Channel.ValueString()
	switch channel {
	case "stable", "canary", "main":
	default:
		return fmt.Errorf("channel %q must be stable, canary or main", channel)
	}
	check, err := r.client.GetUpdateCheck(ctx)
	if err != nil {
		return err
	}
	if !check.ChannelSelectable {
		return fmt.Errorf("this Hermes install cannot change its update channel: only git source installs that are not managed externally can")
	}
	if _, err := r.client.SetUpdateChannel(ctx, channel); err != nil {
		return err
	}
	plan.ID = types.StringValue(updateChannelID)
	return nil
}

func (r *UpdateChannelResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan updateChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to set update channel", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *UpdateChannelResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan updateChannelModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to set update channel", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *UpdateChannelResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state updateChannelModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	check, err := r.client.GetUpdateCheck(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read update channel", err.Error())
		return
	}
	// Hermes leaves the channel out of the check when it could not reach the
	// update source; the last known channel then stands.
	if check.Channel != "" {
		state.Channel = types.StringValue(check.Channel)
	}
	state.ID = types.StringValue(updateChannelID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Delete forgets the setting: Hermes has no way to unset a channel, so the
// install keeps the last one chosen.
func (r *UpdateChannelResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	// Nothing to undo in Hermes.
}

func (r *UpdateChannelResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importSingleton(ctx, req, resp, updateChannelID)
}
