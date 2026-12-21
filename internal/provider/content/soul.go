// Package content holds resources that write file content Hermes already
// accepts through its dashboard API: a profile's SOUL.md and custom skills.
package content

import (
	"context"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stevenhansel/terraform-provider-hermes/internal/hermes"
)

type soulModel struct {
	ID      types.String `tfsdk:"id"`
	Profile types.String `tfsdk:"profile"`
	Content types.String `tfsdk:"content"`
}

// SoulResource manages a profile's SOUL.md.
type SoulResource struct{ client *hermes.Client }

func NewSoulResource() resource.Resource { return &SoulResource{} }

func (r *SoulResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_profile_soul"
}

func (r *SoulResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the SOUL.md (persona and standing rules) of one Hermes profile. Destroying it empties the file.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true},
			"profile": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Profile name. Use `default` for the default profile.",
			},
			"content": schema.StringAttribute{Required: true, Description: "Full SOUL.md text."},
		},
	}
}

func (r *SoulResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*hermes.Client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected Hermes provider data", fmt.Sprintf("got %T", req.ProviderData))
		return
	}
	r.client = c
}

func (r *SoulResource) write(ctx context.Context, plan *soulModel) error {
	if err := r.client.SetProfileSoul(ctx, plan.Profile.ValueString(), plan.Content.ValueString()); err != nil {
		return err
	}
	plan.ID = plan.Profile
	return nil
}

func (r *SoulResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan soulModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to write SOUL.md", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *SoulResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state soulModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	text, exists, err := r.client.GetProfileSoul(ctx, state.Profile.ValueString())
	if hermes.IsNotFound(err) || (err == nil && !exists) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read SOUL.md", err.Error())
		return
	}
	state.Content = types.StringValue(text)
	state.ID = state.Profile
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *SoulResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan soulModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to write SOUL.md", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *SoulResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state soulModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.SetProfileSoul(ctx, state.Profile.ValueString(), ""); err != nil && !hermes.IsNotFound(err) {
		resp.Diagnostics.AddError("Unable to empty SOUL.md", err.Error())
	}
}

func (r *SoulResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
