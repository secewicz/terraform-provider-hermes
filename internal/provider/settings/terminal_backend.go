package settings

import (
	"context"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

var backendPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// defaultTerminalBackend is what Hermes uses when no backend is configured.
const defaultTerminalBackend = "local"

type terminalBackendModel struct {
	ID      types.String `tfsdk:"id"`
	Profile types.String `tfsdk:"profile"`
	Backend types.String `tfsdk:"backend"`
	Status  types.String `tfsdk:"status"`
	Detail  types.String `tfsdk:"detail"`
}

// TerminalBackendResource selects the terminal backend of one profile.
type TerminalBackendResource struct{ client *hermes.Client }

func NewTerminalBackendResource() resource.Resource { return &TerminalBackendResource{} }

func (r *TerminalBackendResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_terminal_backend"
}

func (r *TerminalBackendResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Selects the terminal backend a Hermes profile runs commands on. Destroying it switches the profile back to the `local` backend. Backend settings such as SSH hosts and credentials are not managed.",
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
			"backend": schema.StringAttribute{
				Required:    true,
				Description: "Terminal backend name, for example `local`, `docker` or `ssh`. Hermes refuses a name it does not know, but accepts a backend that still needs setup.",
			},
			"status": schema.StringAttribute{
				Computed:    true,
				Description: "Health Hermes reports for the active backend: `ready`, `needs_setup` or `unavailable`.",
			},
			"detail": schema.StringAttribute{
				Computed:    true,
				Description: "Explanation Hermes gives with the status of the active backend.",
			},
		},
	}
}

func (r *TerminalBackendResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c := clientFrom(req.ProviderData, &resp.Diagnostics); c != nil {
		r.client = c
	}
}

func (r *TerminalBackendResource) write(ctx context.Context, plan *terminalBackendModel) error {
	profile, backend := plan.Profile.ValueString(), plan.Backend.ValueString()
	if err := validateProfile(profile); err != nil {
		return err
	}
	if !backendPattern.MatchString(backend) {
		return fmt.Errorf("backend %q must be a lowercase backend name such as local, docker or ssh", backend)
	}
	if err := r.client.SetTerminalBackend(ctx, profile, backend); err != nil {
		return refused(err, fmt.Sprintf("terminal backend %q", backend), "the backend name is unknown, or the profile's configuration is read-only")
	}
	return r.refresh(ctx, plan)
}

// refresh reads the active backend and its health back into the model.
func (r *TerminalBackendResource) refresh(ctx context.Context, state *terminalBackendModel) error {
	profile := state.Profile.ValueString()
	active, err := r.client.GetTerminalBackend(ctx, profile)
	if err != nil {
		return err
	}
	state.ID = types.StringValue(profile)
	state.Backend = types.StringValue(active.Name)
	state.Status = types.StringValue(active.Status)
	state.Detail = types.StringValue(active.Detail)
	return nil
}

func (r *TerminalBackendResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan terminalBackendModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to set terminal backend", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *TerminalBackendResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state terminalBackendModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.refresh(ctx, &state); err != nil {
		if hermes.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read terminal backend", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *TerminalBackendResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan terminalBackendModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to update terminal backend", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *TerminalBackendResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state terminalBackendModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.SetTerminalBackend(ctx, state.Profile.ValueString(), defaultTerminalBackend); err != nil && !hermes.IsNotFound(err) {
		resp.Diagnostics.AddError("Unable to reset terminal backend", err.Error())
	}
}

func (r *TerminalBackendResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if err := validateProfile(req.ID); err != nil {
		resp.Diagnostics.AddError("Invalid import ID", "Use the profile name, for example assistant or default.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile"), req.ID)...)
}
