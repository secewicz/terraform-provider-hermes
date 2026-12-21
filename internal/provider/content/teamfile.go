package content

import (
	"context"
	"fmt"
	"path"
	"strings"

	fwpath "github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

// teamDir is the directory below the Hermes data directory where shared
// reference files (projects, policies, routines) live.
const teamDir = "team"

type teamFileModel struct {
	ID      types.String `tfsdk:"id"`
	Path    types.String `tfsdk:"path"`
	Content types.String `tfsdk:"content"`
}

// TeamFileResource manages one text file under <data dir>/team.
type TeamFileResource struct{ client *hermes.Client }

func NewTeamFileResource() resource.Resource { return &TeamFileResource{} }

func (r *TeamFileResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_team_file"
}

func (r *TeamFileResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages one text file under the team directory of the Hermes data directory, /opt/data/team by default (projects, policies, routines), that agents read as shared context.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true},
			"path": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Relative path below the team directory, for example `projects/example.yaml`.",
			},
			"content": schema.StringAttribute{Required: true, Description: "File text."},
		},
	}
}

func (r *TeamFileResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

func fullPath(dataDir, rel string) (string, error) {
	clean := path.Clean(rel)
	if rel == "" || path.IsAbs(rel) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", fmt.Errorf("path %q must be relative and stay below %s/%s", rel, dataDir, teamDir)
	}
	return dataDir + "/" + teamDir + "/" + clean, nil
}

func (r *TeamFileResource) write(ctx context.Context, plan *teamFileModel) error {
	full, err := fullPath(r.client.DataDir(), plan.Path.ValueString())
	if err != nil {
		return err
	}
	if err := r.client.WriteFile(ctx, full, plan.Content.ValueString()); err != nil {
		return err
	}
	plan.ID = types.StringValue(full)
	return nil
}

func (r *TeamFileResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan teamFileModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to write team file", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *TeamFileResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state teamFileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	full, err := fullPath(r.client.DataDir(), state.Path.ValueString())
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
	resp.Diagnostics.AddError("Unable to read team file", err.Error())
}

func (r *TeamFileResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan teamFileModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to write team file", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *TeamFileResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state teamFileModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	full, err := fullPath(r.client.DataDir(), state.Path.ValueString())
	if err == nil {
		err = r.client.DeleteFile(ctx, full)
	}
	if err != nil && !hermes.IsNotFound(err) {
		resp.Diagnostics.AddError("Unable to delete team file", err.Error())
	}
}

// ImportState takes the path below the team directory; Read then loads the content.
func (r *TeamFileResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	full, err := fullPath(r.client.DataDir(), req.ID)
	if err != nil {
		resp.Diagnostics.AddError("Invalid import ID", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, fwpath.Root("id"), full)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, fwpath.Root("path"), req.ID)...)
}
