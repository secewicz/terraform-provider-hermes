package content

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

type skillModel struct {
	ID       types.String `tfsdk:"id"`
	Profile  types.String `tfsdk:"profile"`
	Name     types.String `tfsdk:"name"`
	Category types.String `tfsdk:"category"`
	Content  types.String `tfsdk:"content"`
}

// SkillResource manages the SKILL.md of one custom skill in one profile.
type SkillResource struct{ client *hermes.Client }

func NewSkillResource() resource.Resource { return &SkillResource{} }

func (r *SkillResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_custom_skill"
}

func (r *SkillResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages a custom skill (SKILL.md only) in one Hermes profile. If a skill with the name already " +
			"exists it is adopted and its SKILL.md rewritten. Hermes has no delete API for local skills, so destroy " +
			"only forgets it and leaves a warning.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"profile": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Profile that gets the skill. Use `default` for the default profile.",
			},
			"name": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Skill name (lowercase, hyphens).",
			},
			"category": schema.StringAttribute{
				Optional: true,
				Computed: true,
				PlanModifiers: []planmodifier.String{
					stringplanmodifier.UseStateForUnknown(),
					stringplanmodifier.RequiresReplace(),
				},
				Description: "Category directory used when the skill is created. When it is not set, the category " +
					"Hermes reports for the skill is recorded, so an imported skill plans no change.",
			},
			"content": schema.StringAttribute{Required: true, Description: "Full SKILL.md text including YAML frontmatter."},
		},
	}
}

func (r *SkillResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func skillID(profile, name string) string { return profile + "/" + name }

func (r *SkillResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan skillModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, n := plan.Profile.ValueString(), plan.Name.ValueString()
	// Adopt an existing skill of the same name instead of failing.
	_, err := r.client.GetSkillContent(ctx, p, n)
	switch {
	case err == nil:
		err = r.client.UpdateSkillContent(ctx, p, n, plan.Content.ValueString())
	case hermes.IsNotFound(err):
		err = r.client.CreateSkill(ctx, p, n, plan.Category.ValueString(), plan.Content.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to write skill", err.Error())
		return
	}
	plan.ID = types.StringValue(skillID(p, n))
	plan.Category = r.knownCategory(ctx, p, n, plan.Category)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *SkillResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state skillModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	text, err := r.client.GetSkillContent(ctx, state.Profile.ValueString(), state.Name.ValueString())
	if hermes.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	if err != nil {
		resp.Diagnostics.AddError("Unable to read skill", err.Error())
		return
	}
	state.Content = types.StringValue(text)
	// Refresh repairs an id lost by an earlier failed apply.
	state.ID = types.StringValue(skillID(state.Profile.ValueString(), state.Name.ValueString()))
	// The category is only recorded when state has none (an import, or state written before the
	// attribute was read back). A recorded value is left alone: the skill is never moved after creation.
	if state.Category.IsNull() || state.Category.IsUnknown() {
		state.Category = r.knownCategory(ctx, state.Profile.ValueString(), state.Name.ValueString(), state.Category)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *SkillResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan skillModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	p, n := plan.Profile.ValueString(), plan.Name.ValueString()
	if err := r.client.UpdateSkillContent(ctx, p, n, plan.Content.ValueString()); err != nil {
		resp.Diagnostics.AddError("Unable to update skill", err.Error())
		return
	}
	// The id is Computed; without this the state keeps an unknown value and Terraform rejects the apply.
	plan.ID = types.StringValue(skillID(p, n))
	plan.Category = r.knownCategory(ctx, p, n, plan.Category)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// knownCategory returns the configured category, or the one Hermes lists for the
// skill when none was configured. Hermes lists a skill without a category as "" and
// a skill it does not list (disabled, for instance) not at all; both stay null. A
// failed lookup also stays null, because the category is not worth failing a refresh.
func (r *SkillResource) knownCategory(ctx context.Context, profile, name string, current types.String) types.String {
	if !current.IsNull() && !current.IsUnknown() {
		return current
	}
	skills, err := r.client.ListSkills(ctx, profile)
	if err != nil {
		return types.StringNull()
	}
	for _, skill := range skills {
		if skill.Name == name && strings.TrimSpace(skill.Category) != "" {
			return types.StringValue(skill.Category)
		}
	}
	return types.StringNull()
}

func (r *SkillResource) Delete(_ context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state skillModel
	resp.Diagnostics.Append(req.State.Get(context.Background(), &state)...)
	resp.Diagnostics.AddWarning("Skill left in place",
		"Hermes has no delete API for local skills; "+state.ID.ValueString()+" was removed from state only. Remove it from the profile's skills directory by hand if needed.")
}

func (r *SkillResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	profile, name, ok := strings.Cut(req.ID, "/")
	if !ok || profile == "" || name == "" {
		resp.Diagnostics.AddError("Invalid import ID", "Use <profile>/<skill-name>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile"), profile)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
}
