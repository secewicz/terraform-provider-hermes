// Package hook manages one Hermes shell hook of a profile.
package hook

import (
	"context"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

const (
	defaultTimeout = 60
	maxTimeout     = 300
)

var (
	profilePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	eventPattern   = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

// toolEvents are the only events for which Hermes honours a matcher.
var toolEvents = map[string]bool{"pre_tool_call": true, "on_tool_start": true, "post_tool_call": true}

type model struct {
	ID         types.String `tfsdk:"id"`
	Profile    types.String `tfsdk:"profile"`
	Event      types.String `tfsdk:"event"`
	Command    types.String `tfsdk:"command"`
	Matcher    types.String `tfsdk:"matcher"`
	Timeout    types.Int64  `tfsdk:"timeout"`
	Approve    types.Bool   `tfsdk:"approve"`
	Allowed    types.Bool   `tfsdk:"allowed"`
	ApprovedAt types.String `tfsdk:"approved_at"`
	Executable types.Bool   `tfsdk:"executable"`
}

// Resource manages one shell hook of one Hermes profile.
type Resource struct{ client *hermes.Client }

func NewResource() resource.Resource { return &Resource{} }

func (r *Resource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_hook"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages one shell hook of a Hermes profile: a command the agent runs when an event fires. A shell hook executes arbitrary commands on the Hermes host, so approval is an explicit decision and has no default.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"profile": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Lowercase Hermes profile that owns the hook. Use `default` for the default profile.",
			},
			"event": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Hermes hook event that triggers the command, such as `pre_tool_call` or `post_llm_call`. Hermes lists the valid events and refuses any other.",
			},
			"command": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Shell command Hermes runs on the Hermes host when the event fires. It must not start or end with whitespace. Together with `event` it identifies the hook.",
			},
			"matcher": schema.StringAttribute{
				Optional:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Regular expression a tool name must match for the hook to fire. Hermes honours it only for `pre_tool_call`, `on_tool_start` and `post_tool_call`; the provider refuses it for any other event.",
			},
			"timeout": schema.Int64Attribute{
				Optional:      true,
				Computed:      true,
				Default:       int64default.StaticInt64(defaultTimeout),
				PlanModifiers: []planmodifier.Int64{int64planmodifier.RequiresReplace()},
				Description:   "Seconds the command may run, from 1 to 300. Defaults to 60.",
			},
			"approve": schema.BoolAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.RequiresReplace()},
				Description:   "Whether the provider also records Hermes' consent for this command. Required, with no default: `true` lets the command run without any further prompt, `false` writes the hook but Hermes will not run it until someone approves it in Hermes.",
			},
			"allowed": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether Hermes currently holds a consent record for this event and command.",
			},
			"approved_at": schema.StringAttribute{
				Computed:    true,
				Description: "When the consent record was written, as reported by Hermes. Empty when there is none.",
			},
			"executable": schema.BoolAttribute{
				Computed:    true,
				Description: "Whether the command's script exists on the Hermes host and can be run as configured.",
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

func identity(profile, event, command string) string {
	return profile + "/" + event + "/" + command
}

func validate(plan *model) error {
	profile, event, command := plan.Profile.ValueString(), plan.Event.ValueString(), plan.Command.ValueString()
	if !profilePattern.MatchString(profile) {
		return fmt.Errorf("profile %q must be a lowercase profile name; use default for the default profile", profile)
	}
	if !eventPattern.MatchString(event) {
		return fmt.Errorf("event %q must be a lowercase Hermes hook event name", event)
	}
	if strings.TrimSpace(command) == "" || strings.TrimSpace(command) != command {
		return fmt.Errorf("command must not be empty or start or end with whitespace")
	}
	if plan.Approve.IsNull() || plan.Approve.IsUnknown() {
		return fmt.Errorf("approve must be set explicitly to true or false: a shell hook runs arbitrary commands, so consent is never assumed")
	}
	matcher := plan.Matcher.ValueString()
	if matcher != "" {
		if strings.TrimSpace(matcher) != matcher {
			return fmt.Errorf("matcher must not start or end with whitespace")
		}
		if !toolEvents[event] {
			return fmt.Errorf("matcher is only honoured for pre_tool_call, on_tool_start and post_tool_call, not for %s", event)
		}
	}
	if timeout := plan.Timeout.ValueInt64(); !plan.Timeout.IsNull() && !plan.Timeout.IsUnknown() && (timeout < 1 || timeout > maxTimeout) {
		return fmt.Errorf("timeout must be between 1 and %d seconds", maxTimeout)
	}
	return nil
}

func findHook(hooks []hermes.Hook, event, command string) *hermes.Hook {
	for i := range hooks {
		if hooks[i].Event == event && hooks[i].Command == command {
			return &hooks[i]
		}
	}
	return nil
}

// setState copies what Hermes reports into the model. The approve attribute
// is only raised, never lowered: Hermes can run a hook without a consent
// record when it is configured to accept every hook, so an absent record is
// shown through allowed but is not treated as drift that must be repaired.
func setState(state *model, profile string, hook hermes.Hook, raiseApprove bool) {
	state.ID = types.StringValue(identity(profile, hook.Event, hook.Command))
	state.Profile = types.StringValue(profile)
	state.Event = types.StringValue(hook.Event)
	state.Command = types.StringValue(hook.Command)
	if hook.Matcher != nil && *hook.Matcher != "" {
		state.Matcher = types.StringValue(*hook.Matcher)
	} else {
		state.Matcher = types.StringNull()
	}
	state.Timeout = types.Int64Value(int64(hook.Timeout))
	if raiseApprove && hook.Allowed && !state.Approve.ValueBool() {
		state.Approve = types.BoolValue(true)
	}
	state.Allowed = types.BoolValue(hook.Allowed)
	if hook.ApprovedAt != nil && *hook.ApprovedAt != "" {
		state.ApprovedAt = types.StringValue(*hook.ApprovedAt)
	} else {
		state.ApprovedAt = types.StringNull()
	}
	state.Executable = types.BoolValue(hook.Executable)
}

func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := validate(&plan); err != nil {
		resp.Diagnostics.AddError("Unable to create hook", err.Error())
		return
	}
	profile, event, command := plan.Profile.ValueString(), plan.Event.ValueString(), plan.Command.ValueString()

	hooks, validEvents, err := r.client.ListHooks(ctx, profile)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create hook", err.Error())
		return
	}
	if len(validEvents) > 0 && !contains(validEvents, event) {
		resp.Diagnostics.AddError("Unable to create hook", fmt.Sprintf("Hermes does not know the event %q; it accepts: %s", event, strings.Join(validEvents, ", ")))
		return
	}
	if findHook(hooks, event, command) != nil {
		resp.Diagnostics.AddError("Unable to create hook", fmt.Sprintf("profile %s already has a %s hook that runs this command; Hermes would add a duplicate and one delete would remove both. Import the existing hook instead.", profile, event))
		return
	}

	timeout := int(plan.Timeout.ValueInt64())
	created, err := r.client.CreateHook(ctx, profile, hermes.HookRequest{
		Event:   event,
		Command: command,
		Matcher: plan.Matcher.ValueString(),
		Timeout: &timeout,
		Approve: plan.Approve.ValueBool(),
	})
	if err != nil {
		resp.Diagnostics.AddError("Unable to create hook", err.Error())
		return
	}
	hooks, _, err = r.client.ListHooks(ctx, profile)
	if err != nil {
		resp.Diagnostics.AddError("Unable to confirm hook", "Hermes accepted the hook but the hook list could not be read afterwards, so it is not tracked: "+err.Error())
		return
	}
	remote := findHook(hooks, event, command)
	if remote == nil {
		resp.Diagnostics.AddError("Unable to confirm hook", "Hermes accepted the hook but does not list it afterwards")
		return
	}
	setState(&plan, profile, *remote, false)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
	if plan.Approve.ValueBool() && !created.Approved {
		// The hook is saved but its consent record could not be written.
		// Failing after the state is set marks the resource tainted, so the
		// next apply recreates it instead of leaving a hook that never runs.
		resp.Diagnostics.AddError("Hook saved without consent", "Hermes wrote the hook but could not record its approval, so it will not run. The resource is marked tainted and will be replaced on the next apply.")
		return
	}
	if !plan.Approve.ValueBool() && remote.Allowed {
		resp.Diagnostics.AddWarning("Hook is already approved", "approve is false, but Hermes already holds a consent record for this event and command from an earlier hook, so it will run. The next plan will show approve as true.")
	}
}

func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	profile := state.Profile.ValueString()
	hooks, _, err := r.client.ListHooks(ctx, profile)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read hook", err.Error())
		return
	}
	remote := findHook(hooks, state.Event.ValueString(), state.Command.ValueString())
	if remote == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	setState(&state, profile, *remote, true)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update is never reached with a change: every configurable attribute
// replaces the hook, because Hermes has no route to edit one.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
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
	if err := r.client.DeleteHook(ctx, state.Profile.ValueString(), state.Event.ValueString(), state.Command.ValueString()); err != nil && !hermes.IsNotFound(err) {
		resp.Diagnostics.AddError("Unable to delete hook", err.Error())
	}
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.SplitN(req.ID, "/", 3)
	if len(parts) != 3 || !profilePattern.MatchString(parts[0]) || !eventPattern.MatchString(parts[1]) || strings.TrimSpace(parts[2]) == "" || strings.TrimSpace(parts[2]) != parts[2] {
		resp.Diagnostics.AddError("Invalid import ID", "Use <profile>/<event>/<command>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("event"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("command"), parts[2])...)
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
