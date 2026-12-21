// Package webhook manages Hermes webhook subscriptions.
package webhook

import (
	"context"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

var (
	profilePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	namePattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
)

type model struct {
	ID            types.String `tfsdk:"id"`
	Profile       types.String `tfsdk:"profile"`
	Name          types.String `tfsdk:"name"`
	Description   types.String `tfsdk:"description"`
	Events        types.List   `tfsdk:"events"`
	Prompt        types.String `tfsdk:"prompt"`
	Script        types.String `tfsdk:"script"`
	Skills        types.List   `tfsdk:"skills"`
	Deliver       types.String `tfsdk:"deliver"`
	DeliverChatID types.String `tfsdk:"deliver_chat_id"`
	DeliverOnly   types.Bool   `tfsdk:"deliver_only"`
	Signature     types.String `tfsdk:"signature"`
	SecretEnv     types.String `tfsdk:"secret_env"`
	Enabled       types.Bool   `tfsdk:"enabled"`
	URL           types.String `tfsdk:"url"`
}

// Resource manages one webhook subscription of one Hermes profile.
type Resource struct{ client *hermes.Client }

func NewResource() resource.Resource { return &Resource{} }

func (r *Resource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_webhook"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages one webhook subscription of a Hermes profile: the events it accepts, what the agent does with them, and where the result is delivered. The HMAC secret comes from an environment variable and is never stored in state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"profile": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Lowercase Hermes profile that owns the webhook. Use `default` for the default profile.",
			},
			"name": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Webhook name: lowercase letters, digits, hyphens and underscores. It is the last segment of the webhook URL.",
			},
			"description": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Description:   "Human-readable description. Hermes writes a default when omitted.",
			},
			"events": schema.ListAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Event names that trigger the webhook. Omit to accept every event.",
			},
			"prompt": schema.StringAttribute{
				Optional:    true,
				Description: "Prompt the agent runs for each accepted event.",
			},
			"script": schema.StringAttribute{
				Optional:    true,
				Description: "Script Hermes runs on each delivery before the agent. Setting it makes Hermes execute that script on every event this webhook accepts, so it is a code-execution boundary: only set it to a script you trust and control. Omit to run no script.",
			},
			"skills": schema.ListAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Hermes skills loaded for the run.",
			},
			"deliver": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString("log"),
				Description: "Where the result goes: `log` or a configured messaging platform such as `telegram`.",
			},
			"deliver_chat_id": schema.StringAttribute{
				Optional:    true,
				Description: "Chat or channel identifier on the `deliver` platform that receives the result, for example a Telegram chat ID. Hermes accepts it on write but never returns it, so the provider cannot detect a change made outside Terraform.",
			},
			"deliver_only": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Deliver the event payload directly without running the agent. Needs a `deliver` target other than `log`.",
			},
			"signature": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Description:   "Signature scheme the sender uses: `generic`, `github`, `gitlab` or `linear`. Hermes pins a new webhook to `generic` when omitted.",
			},
			"secret_env": schema.StringAttribute{
				Required:    true,
				Description: "Name of an environment variable of the Terraform process that holds the HMAC secret. The secret is read during apply and is never stored in state.",
			},
			"enabled": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(true),
				Description: "Whether Hermes accepts events for this webhook. A disabled webhook stays configured and answers 403.",
			},
			"url": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Description:   "URL senders post events to.",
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

// write validates the plan, replaces the subscription in Hermes and copies
// the result into the plan. Hermes has no partial update: every write posts
// the whole subscription, so the secret is read and sent each time.
func (r *Resource) write(ctx context.Context, plan *model) error {
	profile, name := plan.Profile.ValueString(), plan.Name.ValueString()
	if !profilePattern.MatchString(profile) {
		return fmt.Errorf("profile %q must be a lowercase profile name; use default for the default profile", profile)
	}
	if !namePattern.MatchString(name) {
		return fmt.Errorf("name %q must use lowercase letters, digits, hyphens and underscores", name)
	}
	signature := plan.Signature.ValueString()
	switch signature {
	case "", "generic", "github", "gitlab", "linear":
	default:
		return fmt.Errorf("signature %q must be generic, github, gitlab or linear", signature)
	}
	deliver := strings.TrimSpace(plan.Deliver.ValueString())
	if deliver == "" {
		deliver = "log"
	}
	if plan.DeliverOnly.ValueBool() && deliver == "log" {
		return fmt.Errorf("deliver_only needs a deliver target other than log")
	}
	secretEnv := strings.TrimSpace(plan.SecretEnv.ValueString())
	if secretEnv == "" {
		return fmt.Errorf("secret_env must name an environment variable that holds the webhook secret")
	}
	secret := os.Getenv(secretEnv)
	if secret == "" {
		return fmt.Errorf("environment variable %s is empty or unset; it must hold the webhook secret", secretEnv)
	}
	events, err := stringList(ctx, plan.Events)
	if err != nil {
		return fmt.Errorf("events: %w", err)
	}
	skills, err := stringList(ctx, plan.Skills)
	if err != nil {
		return fmt.Errorf("skills: %w", err)
	}

	platformEnabled, _, err := r.client.ListWebhooks(ctx, profile)
	if err != nil {
		return err
	}
	if !platformEnabled {
		return fmt.Errorf("the webhook platform is disabled in profile %s; enable it in Hermes first (this provider does not, because enabling it restarts the gateway)", profile)
	}

	webhook, err := r.client.PutWebhook(ctx, profile, hermes.WebhookRequest{
		Name:          name,
		Description:   plan.Description.ValueString(),
		Events:        events,
		Prompt:        plan.Prompt.ValueString(),
		Script:        plan.Script.ValueString(),
		Skills:        skills,
		Deliver:       deliver,
		DeliverChatID: plan.DeliverChatID.ValueString(),
		DeliverOnly:   plan.DeliverOnly.ValueBool(),
		Secret:        secret,
		Signature:     signature,
	})
	if err != nil {
		return err
	}
	// A replaced subscription comes back enabled, so a disabled one is turned
	// off again after every write.
	if !plan.Enabled.IsNull() && !plan.Enabled.IsUnknown() && !plan.Enabled.ValueBool() {
		if err := r.client.SetWebhookEnabled(ctx, profile, name, false); err != nil {
			return err
		}
		webhook.Enabled = false
	}
	setState(plan, profile, webhook)
	return nil
}

func setState(state *model, profile string, webhook hermes.Webhook) {
	state.ID = types.StringValue(profile + ":" + webhook.Name)
	state.Profile = types.StringValue(profile)
	state.Name = types.StringValue(webhook.Name)
	state.Description = types.StringValue(webhook.Description)
	state.Events = listOrNull(state.Events, webhook.Events)
	if webhook.Prompt != "" || !state.Prompt.IsNull() {
		state.Prompt = types.StringValue(webhook.Prompt)
	}
	// Hermes strips the script, so a value that differs only by surrounding
	// whitespace is the same script.
	if webhook.Script != "" || !state.Script.IsNull() {
		if strings.TrimSpace(state.Script.ValueString()) != webhook.Script {
			state.Script = types.StringValue(webhook.Script)
		}
	}
	state.Skills = listOrNull(state.Skills, webhook.Skills)
	state.Deliver = types.StringValue(webhook.Deliver)
	state.DeliverOnly = types.BoolValue(webhook.DeliverOnly)
	if text := webhook.SignatureText(); text != "" {
		state.Signature = types.StringValue(text)
	} else {
		state.Signature = types.StringNull()
	}
	state.Enabled = types.BoolValue(webhook.Enabled)
	state.URL = types.StringValue(webhook.URL)
}

// listOrNull keeps an omitted list null when Hermes reports it as empty, so
// leaving `events` or `skills` out of the configuration never shows a diff.
func listOrNull(prior types.List, remote []string) types.List {
	if len(remote) == 0 && (prior.IsNull() || prior.IsUnknown()) {
		return types.ListNull(types.StringType)
	}
	elements := make([]attr.Value, 0, len(remote))
	for _, value := range remote {
		elements = append(elements, types.StringValue(value))
	}
	return types.ListValueMust(types.StringType, elements)
}

func stringList(ctx context.Context, value types.List) ([]string, error) {
	result := []string{}
	if value.IsNull() || value.IsUnknown() {
		return result, nil
	}
	if diagnostics := value.ElementsAs(ctx, &result, false); diagnostics.HasError() {
		return nil, fmt.Errorf("must contain only strings")
	}
	return result, nil
}

func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to create webhook", err.Error())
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
	profile, name := state.Profile.ValueString(), state.Name.ValueString()
	_, webhooks, err := r.client.ListWebhooks(ctx, profile)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read webhook", err.Error())
		return
	}
	for _, webhook := range webhooks {
		if webhook.Name == name {
			setState(&state, profile, webhook)
			resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
			return
		}
	}
	resp.State.RemoveResource(ctx)
}

func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to update webhook", err.Error())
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
	if err := r.client.DeleteWebhook(ctx, state.Profile.ValueString(), state.Name.ValueString()); err != nil && !hermes.IsNotFound(err) {
		resp.Diagnostics.AddError("Unable to delete webhook", err.Error())
	}
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	profile, name, ok := strings.Cut(req.ID, ":")
	if !ok || !profilePattern.MatchString(profile) || !namePattern.MatchString(name) {
		resp.Diagnostics.AddError("Invalid import ID", "Use <profile>:<webhook-name>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile"), profile)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
}
