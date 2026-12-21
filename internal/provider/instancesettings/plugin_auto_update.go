package instancesettings

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

const pluginAutoUpdateID = "plugin_auto_update"

type pluginAutoUpdateModel struct {
	ID      types.String `tfsdk:"id"`
	Enabled types.Bool   `tfsdk:"enabled"`
}

// PluginAutoUpdateResource manages the plugin auto-update switch.
type PluginAutoUpdateResource struct{ client *hermes.Client }

func NewPluginAutoUpdateResource() resource.Resource { return &PluginAutoUpdateResource{} }

func (r *PluginAutoUpdateResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_plugin_auto_update"
}

func (r *PluginAutoUpdateResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages whether Hermes updates installed plugins on its own (Capabilities, Plugins in the app). Turning it on makes the gateway check and apply plugin updates at its next housekeeping tick. A widened plugin pin or a flagged update is never applied unattended; it waits for a review. Hermes refuses the change on an install whose configuration is managed by a package manager.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Description:   "Always `plugin_auto_update`: an install has one switch.",
			},
			"enabled": schema.BoolAttribute{
				Required:    true,
				Description: "Whether Hermes applies plugin updates unattended.",
			},
		},
	}
}

func (r *PluginAutoUpdateResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configure(req, resp)
}

func (r *PluginAutoUpdateResource) write(ctx context.Context, plan *pluginAutoUpdateModel) error {
	if _, err := r.client.SetPluginAutoUpdate(ctx, plan.Enabled.ValueBool()); err != nil {
		return err
	}
	plan.ID = types.StringValue(pluginAutoUpdateID)
	return nil
}

func (r *PluginAutoUpdateResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan pluginAutoUpdateModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to set plugin auto-update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *PluginAutoUpdateResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan pluginAutoUpdateModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to set plugin auto-update", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *PluginAutoUpdateResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state pluginAutoUpdateModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	current, err := r.client.GetPluginAutoUpdate(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read plugin auto-update", err.Error())
		return
	}
	state.ID = types.StringValue(pluginAutoUpdateID)
	state.Enabled = types.BoolValue(current.AutoApply)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Delete forgets the setting and leaves the switch as it is: removing the
// resource must not silently change how plugins are updated.
func (r *PluginAutoUpdateResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	// Nothing to undo in Hermes.
}

func (r *PluginAutoUpdateResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	importSingleton(ctx, req, resp, pluginAutoUpdateID)
}
