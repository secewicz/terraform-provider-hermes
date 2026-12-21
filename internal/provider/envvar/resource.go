// Package envvar manages one Hermes environment variable of a profile.
package envvar

import (
	"context"
	"fmt"
	"os"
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

var (
	profilePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	namePattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

type model struct {
	ID           types.String `tfsdk:"id"`
	Profile      types.String `tfsdk:"profile"`
	Key          types.String `tfsdk:"key"`
	ValueEnv     types.String `tfsdk:"value_env"`
	ValueVersion types.String `tfsdk:"value_version"`
}

// Resource manages one environment variable of one Hermes profile.
type Resource struct{ client *hermes.Client }

func NewResource() resource.Resource { return &Resource{} }

func (r *Resource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_env_var"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages one environment variable in the .env file of a Hermes profile, such as a provider API key. The value comes from an environment variable of the Terraform process and is never stored in state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"profile": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Lowercase Hermes profile that owns the variable. Use `default` for the default profile.",
			},
			"key": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Name of the Hermes environment variable, for example `OPENROUTER_API_KEY`. Hermes refuses names that change how its processes start, such as `PATH`, `LD_PRELOAD` or `PYTHONPATH`.",
			},
			"value_env": schema.StringAttribute{
				Required:    true,
				Description: "Name of an environment variable of the Terraform process that holds the value. The value is read during apply and is never stored in state.",
			},
			"value_version": schema.StringAttribute{
				Optional:    true,
				Description: "Any string. Change it to send the value again, for example after rotating the secret behind `value_env`. Terraform cannot see the value, so it cannot detect a rotation on its own.",
			},
		},
	}
}

func (r *Resource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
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

// write validates the plan, reads the value from the Terraform process
// environment and sends it to Hermes. The value is never kept.
func (r *Resource) write(ctx context.Context, plan *model) error {
	profile, key := plan.Profile.ValueString(), plan.Key.ValueString()
	if !profilePattern.MatchString(profile) {
		return fmt.Errorf("profile %q must be a lowercase profile name; use default for the default profile", profile)
	}
	if !namePattern.MatchString(key) {
		return fmt.Errorf("key %q must be a valid environment variable name", key)
	}
	valueEnv := strings.TrimSpace(plan.ValueEnv.ValueString())
	if !namePattern.MatchString(valueEnv) {
		return fmt.Errorf("value_env must name an environment variable of the Terraform process that holds the value")
	}
	value := os.Getenv(valueEnv)
	if value == "" {
		return fmt.Errorf("environment variable %s is empty or unset; it must hold the value for %s", valueEnv, key)
	}
	if strings.HasPrefix(value, "«redacted") || value == "***" {
		return fmt.Errorf("environment variable %s holds a masked placeholder, not a value; Hermes refuses to store it", valueEnv)
	}
	if err := r.client.PutEnvVar(ctx, profile, key, value); err != nil {
		return err
	}
	plan.ID = types.StringValue(profile + ":" + key)
	return nil
}

func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to set environment variable", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	profile, key := state.Profile.ValueString(), state.Key.ValueString()
	variables, err := r.client.ListEnvVars(ctx, profile)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read environment variable", err.Error())
		return
	}
	// Hermes lists every variable it knows about, set or not, and returns
	// only a masked preview of a value. Presence is the only thing that can
	// drift, so that is all that is checked.
	if variable, ok := variables[key]; !ok || !variable.IsSet {
		resp.State.RemoveResource(ctx)
		return
	}
	state.ID = types.StringValue(profile + ":" + key)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to update environment variable", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteEnvVar(ctx, state.Profile.ValueString(), state.Key.ValueString()); err != nil && !hermes.IsNotFound(err) {
		resp.Diagnostics.AddError("Unable to remove environment variable", err.Error())
	}
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	profile, key, ok := strings.Cut(req.ID, ":")
	if !ok || !profilePattern.MatchString(profile) || !namePattern.MatchString(key) {
		resp.Diagnostics.AddError("Invalid import ID", "Use <profile>:<variable-name>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile"), profile)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("key"), key)...)
}
