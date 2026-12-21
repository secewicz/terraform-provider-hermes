package settings

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

type curatorModel struct {
	ID               types.String  `tfsdk:"id"`
	Profile          types.String  `tfsdk:"profile"`
	Paused           types.Bool    `tfsdk:"paused"`
	Enabled          types.Bool    `tfsdk:"enabled"`
	IntervalHours    types.Int64   `tfsdk:"interval_hours"`
	LastRunAt        types.String  `tfsdk:"last_run_at"`
	MinIdleHours     types.Float64 `tfsdk:"min_idle_hours"`
	StaleAfterDays   types.Int64   `tfsdk:"stale_after_days"`
	ArchiveAfterDays types.Int64   `tfsdk:"archive_after_days"`
}

// CuratorResource pauses or resumes the skill curator of one profile.
type CuratorResource struct{ client *hermes.Client }

func NewCuratorResource() resource.Resource { return &CuratorResource{} }

func (r *CuratorResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_curator"
}

func (r *CuratorResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Pauses or resumes the background skill curator of a Hermes profile and reports its schedule. Destroying it resumes the curator. The provider never starts a curator run.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"profile": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Lowercase Hermes profile. Use `default` for the default profile. One resource per profile.",
			},
			"paused": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Whether the curator is paused. A paused curator does not review or archive skills on its schedule.",
			},
			"enabled": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether the curator is enabled in the profile's configuration. Read-only.",
			},
			"interval_hours": schema.Int64Attribute{
				Computed:    true,
				Description: "Hours between curator reviews. Null when Hermes does not report it.",
			},
			"last_run_at": schema.StringAttribute{
				Computed:    true,
				Description: "Time of the last curator run as Hermes reports it. Null when it has not run.",
			},
			"min_idle_hours": schema.Float64Attribute{
				Computed:    true,
				Description: "Hours of inactivity required before a review starts. Null when Hermes does not report it.",
			},
			"stale_after_days": schema.Int64Attribute{
				Computed:    true,
				Description: "Days without use after which a skill counts as stale. Null when Hermes does not report it.",
			},
			"archive_after_days": schema.Int64Attribute{
				Computed:    true,
				Description: "Days without use after which a skill is archived. Null when Hermes does not report it.",
			},
		},
	}
}

func (r *CuratorResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c := clientFrom(req.ProviderData, &resp.Diagnostics); c != nil {
		r.client = c
	}
}

func (r *CuratorResource) write(ctx context.Context, plan *curatorModel) error {
	profile := plan.Profile.ValueString()
	if err := validateProfile(profile); err != nil {
		return err
	}
	if err := r.client.SetCuratorPaused(ctx, profile, plan.Paused.ValueBool()); err != nil {
		return err
	}
	return r.refresh(ctx, plan)
}

// refresh reads the curator status back into the model.
func (r *CuratorResource) refresh(ctx context.Context, state *curatorModel) error {
	profile := state.Profile.ValueString()
	curator, err := r.client.GetCurator(ctx, profile)
	if err != nil {
		return err
	}
	state.ID = types.StringValue(profile)
	state.Paused = types.BoolValue(curator.Paused)
	state.Enabled = types.BoolValue(curator.Enabled)
	state.IntervalHours = int64OrNull(curator.IntervalHours)
	state.MinIdleHours = float64OrNull(curator.MinIdleHours)
	state.StaleAfterDays = int64OrNull(curator.StaleAfterDays)
	state.ArchiveAfterDays = int64OrNull(curator.ArchiveAfterDays)
	state.LastRunAt = types.StringPointerValue(curator.LastRunAt)
	return nil
}

func int64OrNull(value *float64) types.Int64 {
	if value == nil {
		return types.Int64Null()
	}
	return types.Int64Value(int64(*value))
}

func float64OrNull(value *float64) types.Float64 {
	return types.Float64PointerValue(value)
}

func (r *CuratorResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan curatorModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to set curator pause", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *CuratorResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state curatorModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.refresh(ctx, &state); err != nil {
		if hermes.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read curator", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *CuratorResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan curatorModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to update curator pause", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *CuratorResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state curatorModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.SetCuratorPaused(ctx, state.Profile.ValueString(), false); err != nil && !hermes.IsNotFound(err) {
		resp.Diagnostics.AddError("Unable to resume curator", err.Error())
	}
}

func (r *CuratorResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if err := validateProfile(req.ID); err != nil {
		resp.Diagnostics.AddError("Invalid import ID", "Use the profile name, for example assistant or default.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile"), req.ID)...)
}
