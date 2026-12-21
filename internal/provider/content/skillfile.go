package content

import (
	"context"
	"fmt"
	"path"
	"regexp"
	"strings"

	fwpath "github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

type skillFileModel struct {
	ID      types.String `tfsdk:"id"`
	Profile types.String `tfsdk:"profile"`
	Path    types.String `tfsdk:"path"`
	Content types.String `tfsdk:"content"`
}

// SkillFileResource manages one text file of a vendored skill below <profile home>/skills/vendor.
type SkillFileResource struct{ client *hermes.Client }

func NewSkillFileResource() resource.Resource { return &SkillFileResource{} }

func (r *SkillFileResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_skill_file"
}

func (r *SkillFileResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages one text file of a skill (SKILL.md or a reference file) under skills/vendor/ in the profile home. Unlike hermes_custom_skill it does not apply the 60-character description limit and can carry extra files.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true},
			"profile": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Profile that gets the file. Use `default` for the default profile.",
			},
			"path": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Relative path below skills/vendor, for example `my-team/my-skill/SKILL.md`.",
			},
			"content": schema.StringAttribute{Required: true, Description: "File text."},
		},
	}
}

func (r *SkillFileResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

var profileNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func skillFilePath(dataDir, profile, rel string) (string, error) {
	if !profileNamePattern.MatchString(profile) {
		return "", fmt.Errorf("invalid profile %q", profile)
	}
	clean := path.Clean(rel)
	if rel == "" || path.IsAbs(rel) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("path %q must be relative and stay below skills/vendor", rel)
	}
	home := dataDir
	if profile != "default" {
		home += "/profiles/" + profile
	}
	return home + "/skills/vendor/" + clean, nil
}

func (r *SkillFileResource) write(ctx context.Context, plan *skillFileModel) error {
	full, err := skillFilePath(r.client.DataDir(), plan.Profile.ValueString(), plan.Path.ValueString())
	if err != nil {
		return err
	}
	if err := r.client.WriteFile(ctx, full, plan.Content.ValueString()); err != nil {
		return err
	}
	plan.ID = types.StringValue(full)
	return nil
}

func (r *SkillFileResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan skillFileModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to write skill file", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *SkillFileResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state skillFileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	full, err := skillFilePath(r.client.DataDir(), state.Profile.ValueString(), state.Path.ValueString())
	if err == nil {
		var text string
		text, err = r.client.ReadFile(ctx, full)
		if err == nil {
			state.Content = types.StringValue(text)
			state.ID = types.StringValue(full)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	if hermes.IsNotFound(err) {
		resp.State.RemoveResource(ctx)
		return
	}
	resp.Diagnostics.AddError("Unable to read skill file", err.Error())
}

func (r *SkillFileResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan skillFileModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to write skill file", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *SkillFileResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state skillFileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	full, err := skillFilePath(r.client.DataDir(), state.Profile.ValueString(), state.Path.ValueString())
	if err == nil {
		err = r.client.DeleteFile(ctx, full)
	}
	if err != nil && !hermes.IsNotFound(err) {
		resp.Diagnostics.AddError("Unable to delete skill file", err.Error())
	}
}

// ImportState takes <profile>:<path below skills/vendor>; Read then loads the content.
func (r *SkillFileResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	profile, rel, ok := strings.Cut(req.ID, ":")
	if !ok {
		resp.Diagnostics.AddError("Invalid import ID", "Use <profile>:<path below skills/vendor>.")
		return
	}
	full, err := skillFilePath(r.client.DataDir(), profile, rel)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, fwpath.Root("id"), full)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, fwpath.Root("profile"), profile)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, fwpath.Root("path"), rel)...)
}
