package settings

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

var memoryProviderPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// builtInMemory is the name this resource stores when a profile uses the
// built-in memory store.
const builtInMemory = "built-in"

// isBuiltInMemory reports whether name selects the built-in store. Hermes
// treats these names (compared case-insensitively) as "no external provider".
func isBuiltInMemory(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "", "default", "builtin", "built-in", "none":
		return true
	}
	return false
}

type memoryProviderModel struct {
	ID           types.String `tfsdk:"id"`
	Profile      types.String `tfsdk:"profile"`
	ProviderName types.String `tfsdk:"provider_name"`
}

// MemoryProviderResource selects the memory provider of one profile.
type MemoryProviderResource struct{ client *hermes.Client }

func NewMemoryProviderResource() resource.Resource { return &MemoryProviderResource{} }

func (r *MemoryProviderResource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_memory_provider"
}

func (r *MemoryProviderResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Selects the memory provider a Hermes profile uses. Destroying it switches the profile back to the built-in memory store. Provider settings are managed by hermes_memory_provider_config.",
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
			"provider_name": schema.StringAttribute{
				Required:    true,
				Description: "Name of the external memory provider, or `built-in` to use only the built-in memory store. Hermes refuses a provider that is unknown or not ready.",
			},
		},
	}
}

func (r *MemoryProviderResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if c := clientFrom(req.ProviderData, &resp.Diagnostics); c != nil {
		r.client = c
	}
}

func (r *MemoryProviderResource) write(ctx context.Context, plan *memoryProviderModel) error {
	profile, provider := plan.Profile.ValueString(), plan.ProviderName.ValueString()
	if err := validateProfile(profile); err != nil {
		return err
	}
	if provider != "" && !memoryProviderPattern.MatchString(provider) {
		return fmt.Errorf("provider_name %q must be built-in or a provider name of letters, digits, dots, hyphens and underscores", provider)
	}
	if err := r.client.SetMemoryProvider(ctx, profile, provider); err != nil {
		return refused(err, fmt.Sprintf("memory provider %q", provider), "the provider is unknown or not ready, or the profile's configuration is read-only. Configure the provider in Hermes first; this provider does not manage provider settings")
	}
	return r.refresh(ctx, plan)
}

// refresh reads the active provider back and stores it in the model.
func (r *MemoryProviderResource) refresh(ctx context.Context, state *memoryProviderModel) error {
	profile := state.Profile.ValueString()
	active, err := r.client.GetMemoryProvider(ctx, profile)
	if err != nil {
		return err
	}
	state.ID = types.StringValue(profile)
	switch {
	case active != "":
		state.ProviderName = types.StringValue(active)
	case state.ProviderName.IsNull() || state.ProviderName.IsUnknown() || !isBuiltInMemory(state.ProviderName.ValueString()):
		state.ProviderName = types.StringValue(builtInMemory)
	}
	return nil
}

func (r *MemoryProviderResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan memoryProviderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to set memory provider", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *MemoryProviderResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state memoryProviderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.refresh(ctx, &state); err != nil {
		if hermes.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read memory provider", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *MemoryProviderResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan memoryProviderModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to update memory provider", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *MemoryProviderResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state memoryProviderModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.SetMemoryProvider(ctx, state.Profile.ValueString(), ""); err != nil && !hermes.IsNotFound(err) {
		resp.Diagnostics.AddError("Unable to reset memory provider", err.Error())
	}
}

func (r *MemoryProviderResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if err := validateProfile(req.ID); err != nil {
		resp.Diagnostics.AddError("Invalid import ID", "Use the profile name, for example assistant or default.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile"), req.ID)...)
}
