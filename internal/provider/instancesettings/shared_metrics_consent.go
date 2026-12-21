package instancesettings

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

var profilePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

type sharedMetricsConsentModel struct {
	ID      types.String `tfsdk:"id"`
	Profile types.String `tfsdk:"profile"`
	Enabled types.Bool   `tfsdk:"enabled"`
	Send    types.Bool   `tfsdk:"send"`
}

// SharedMetricsConsentResource records one profile's shared-metrics answer.
type SharedMetricsConsentResource struct{ client *hermes.Client }

func NewSharedMetricsConsentResource() resource.Resource { return &SharedMetricsConsentResource{} }

func (r *SharedMetricsConsentResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_shared_metrics_consent"
}

func (r *SharedMetricsConsentResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Records a profile's answer to the shared-metrics offer (Settings, Safety in the app): whether Hermes collects bounded usage counters and whether it sends them to Nous once a day. This is a privacy consent, so the provider never sets it unless the configuration says so. Hermes refuses the change on an install whose configuration is managed by a package manager.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Description:   "Same as `profile`.",
			},
			"profile": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Lowercase Hermes profile the answer belongs to. Use `default` for the default profile.",
			},
			"enabled": schema.BoolAttribute{
				Required:    true,
				Description: "Whether Hermes collects shared metrics.",
			},
			"send": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Whether Hermes sends the collected metrics to Nous once a day. Needs `enabled` to be true.",
			},
		},
	}
}

func (r *SharedMetricsConsentResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = configure(req, resp)
}

func (r *SharedMetricsConsentResource) write(ctx context.Context, plan *sharedMetricsConsentModel) error {
	profile := plan.Profile.ValueString()
	if !profilePattern.MatchString(profile) {
		return fmt.Errorf("profile %q must be a lowercase profile name; use default for the default profile", profile)
	}
	if plan.Send.ValueBool() && !plan.Enabled.ValueBool() {
		return fmt.Errorf("send needs enabled to be true: Hermes cannot send what it does not collect")
	}
	current, err := r.client.GetSharedMetricsConsent(ctx, profile)
	if err != nil {
		return err
	}
	if current.Managed {
		return fmt.Errorf("the configuration of this Hermes install is managed, so the shared-metrics answer cannot be saved")
	}
	saved, err := r.client.PutSharedMetricsConsent(ctx, profile, plan.Enabled.ValueBool(), plan.Send.ValueBool())
	if err != nil {
		return err
	}
	plan.ID = types.StringValue(profile)
	plan.Enabled = types.BoolValue(saved.Enabled)
	plan.Send = types.BoolValue(saved.Send)
	return nil
}

func (r *SharedMetricsConsentResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan sharedMetricsConsentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to save shared-metrics consent", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *SharedMetricsConsentResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan sharedMetricsConsentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to save shared-metrics consent", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *SharedMetricsConsentResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state sharedMetricsConsentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	profile := state.Profile.ValueString()
	current, err := r.client.GetSharedMetricsConsent(ctx, profile)
	if err != nil {
		if hermes.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read shared-metrics consent", err.Error())
		return
	}
	// A profile that has no answer yet (or must be asked again) is not
	// recorded: the resource leaves the state so the next plan records it.
	if !current.Decided {
		resp.State.RemoveResource(ctx)
		return
	}
	state.ID = types.StringValue(profile)
	state.Enabled = types.BoolValue(current.Enabled)
	state.Send = types.BoolValue(current.Send)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Delete forgets the answer and leaves it as recorded: a consent is never
// revoked or granted as a side effect of removing a resource.
func (r *SharedMetricsConsentResource) Delete(_ context.Context, _ resource.DeleteRequest, _ *resource.DeleteResponse) {
	// Nothing to undo in Hermes.
}

func (r *SharedMetricsConsentResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !profilePattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "Use the profile name, for example `default`.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile"), req.ID)...)
}
