// Package moa manages the Mixture-of-Agents presets of a Hermes profile.
package moa

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strconv"
	"strings"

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
	fanoutPattern  = regexp.MustCompile(`^every_n:([0-9]+)$`)
)

var reasoningEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}

type model struct {
	ID            types.String      `tfsdk:"id"`
	Profile       types.String      `tfsdk:"profile"`
	DefaultPreset types.String      `tfsdk:"default_preset"`
	ActivePreset  types.String      `tfsdk:"active_preset"`
	Presets       map[string]preset `tfsdk:"presets"`
}

type preset struct {
	Enabled                 types.Bool    `tfsdk:"enabled"`
	ReferenceModels         []slot        `tfsdk:"reference_models"`
	Aggregator              aggregator    `tfsdk:"aggregator"`
	ReferenceTemperature    types.Float64 `tfsdk:"reference_temperature"`
	AggregatorTemperature   types.Float64 `tfsdk:"aggregator_temperature"`
	ReferenceTimeout        types.Float64 `tfsdk:"reference_timeout"`
	DegradedReferencePolicy types.String  `tfsdk:"degraded_reference_policy"`
	Fanout                  types.String  `tfsdk:"fanout"`
}

type slot struct {
	Provider        types.String `tfsdk:"provider"`
	Model           types.String `tfsdk:"model"`
	ReasoningEffort types.String `tfsdk:"reasoning_effort"`
	Enabled         types.Bool   `tfsdk:"enabled"`
}

type aggregator struct {
	Provider        types.String `tfsdk:"provider"`
	Model           types.String `tfsdk:"model"`
	ReasoningEffort types.String `tfsdk:"reasoning_effort"`
}

// Resource manages the Mixture-of-Agents configuration of one Hermes profile.
type Resource struct{ client *hermes.Client }

func NewResource() resource.Resource { return &Resource{} }

func (r *Resource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_model_moa"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the Mixture-of-Agents presets of one Hermes profile: named presets that fan a prompt out to reference models and combine their answers in an aggregator model. Hermes treats the preset map as authoritative, so presets not listed here are deleted. Destroying the resource only removes it from state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"profile": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Lowercase Hermes profile whose Mixture-of-Agents configuration is managed. Use `default` for the default profile.",
			},
			"default_preset": schema.StringAttribute{
				Required:    true,
				Description: "Name of the preset used when none is chosen. It must be a key of `presets`.",
			},
			"active_preset": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Default:     stringdefault.StaticString(""),
				Description: "Name of the preset that is active, or empty for none. It must be a key of `presets` when set.",
			},
			"presets": schema.MapNestedAttribute{
				Required:    true,
				Description: "Named presets. At least one is required.",
				NestedObject: schema.NestedAttributeObject{
					Attributes: map[string]schema.Attribute{
						"enabled": schema.BoolAttribute{
							Optional:    true,
							Computed:    true,
							Default:     booldefault.StaticBool(true),
							Description: "Whether a plain model switch may select this preset by name.",
						},
						"reference_models": schema.ListNestedAttribute{
							Required:    true,
							Description: "Reference models that each answer the prompt. At least one is required.",
							NestedObject: schema.NestedAttributeObject{
								Attributes: map[string]schema.Attribute{
									"provider": schema.StringAttribute{
										Required:    true,
										Description: "Hermes provider of the slot. The Mixture-of-Agents provider itself is refused.",
									},
									"model": schema.StringAttribute{
										Required:    true,
										Description: "Model the slot runs.",
									},
									"reasoning_effort": schema.StringAttribute{
										Optional:    true,
										Description: "Reasoning effort: `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, `ultra` or `persistent`. Omit for the provider default.",
									},
									"enabled": schema.BoolAttribute{
										Optional:    true,
										Computed:    true,
										Default:     booldefault.StaticBool(true),
										Description: "Whether this reference model takes part.",
									},
								},
							},
						},
						"aggregator": schema.SingleNestedAttribute{
							Required:    true,
							Description: "Model that combines the reference answers into the final one.",
							Attributes: map[string]schema.Attribute{
								"provider": schema.StringAttribute{
									Required:    true,
									Description: "Hermes provider of the aggregator. The Mixture-of-Agents provider itself is refused.",
								},
								"model": schema.StringAttribute{
									Required:    true,
									Description: "Model the aggregator runs.",
								},
								"reasoning_effort": schema.StringAttribute{
									Optional:    true,
									Description: "Reasoning effort of the aggregator, from the same values as for reference models.",
								},
							},
						},
						"reference_temperature": schema.Float64Attribute{
							Optional:    true,
							Description: "Sampling temperature for reference models. Omit to use the provider default.",
						},
						"aggregator_temperature": schema.Float64Attribute{
							Optional:    true,
							Description: "Sampling temperature for the aggregator. Omit to use the provider default.",
						},
						"reference_timeout": schema.Float64Attribute{
							Optional:    true,
							Description: "Seconds to wait for the reference models. Omit to inherit the auxiliary moa_reference timeout.",
						},
						"degraded_reference_policy": schema.StringAttribute{
							Optional:    true,
							Computed:    true,
							Default:     stringdefault.StaticString("loud"),
							Description: "What happens when a reference model fails: `loud` discloses it, `silent` does not.",
						},
						"fanout": schema.StringAttribute{
							Optional:    true,
							Computed:    true,
							Default:     stringdefault.StaticString("user_turn"),
							Description: "When the reference models run: `user_turn` once per user turn, `per_iteration` on every tool iteration, or `every_n:N` (N of 2 or more) on the first iteration and every Nth after it.",
						},
					},
				},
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

func oneOf(value string, allowed []string) bool {
	for _, candidate := range allowed {
		if candidate == value {
			return true
		}
	}
	return false
}

func checkSlot(label string, provider, modelName, effort types.String) (hermes.MoaSlot, error) {
	built := hermes.MoaSlot{Provider: provider.ValueString(), Model: modelName.ValueString()}
	for _, field := range []struct{ name, value string }{{"provider", built.Provider}, {"model", built.Model}} {
		if strings.TrimSpace(field.value) == "" {
			return built, fmt.Errorf("%s: %s is required", label, field.name)
		}
		if strings.TrimSpace(field.value) != field.value {
			return built, fmt.Errorf("%s: %s must not start or end with whitespace, because Hermes trims it", label, field.name)
		}
	}
	if strings.EqualFold(built.Provider, "moa") {
		return built, fmt.Errorf("%s: the Mixture-of-Agents provider cannot be used inside a preset (recursive MoA)", label)
	}
	if !effort.IsNull() && !effort.IsUnknown() {
		built.ReasoningEffort = effort.ValueString()
		if !oneOf(built.ReasoningEffort, reasoningEfforts) {
			return built, fmt.Errorf("%s: reasoning_effort %q must be one of %s", label, built.ReasoningEffort, strings.Join(reasoningEfforts, ", "))
		}
	}
	return built, nil
}

func number(label string, value types.Float64, positive bool) (*float64, error) {
	if value.IsNull() || value.IsUnknown() {
		return nil, nil
	}
	plain := value.ValueFloat64()
	if math.IsNaN(plain) || math.IsInf(plain, 0) || (positive && plain <= 0) {
		if positive {
			return nil, fmt.Errorf("%s must be a finite number greater than zero", label)
		}
		return nil, fmt.Errorf("%s must be a finite number", label)
	}
	return &plain, nil
}

func buildPreset(name string, in preset) (hermes.MoaPreset, error) {
	label := fmt.Sprintf("preset %q", name)
	out := hermes.MoaPreset{Enabled: in.Enabled.IsNull() || in.Enabled.IsUnknown() || in.Enabled.ValueBool()}
	if len(in.ReferenceModels) == 0 {
		return out, fmt.Errorf("%s needs at least one reference model", label)
	}
	for index, entry := range in.ReferenceModels {
		built, err := checkSlot(fmt.Sprintf("%s reference_models[%d]", label, index), entry.Provider, entry.Model, entry.ReasoningEffort)
		if err != nil {
			return out, err
		}
		enabled := entry.Enabled.IsNull() || entry.Enabled.IsUnknown() || entry.Enabled.ValueBool()
		built.Enabled = &enabled
		out.ReferenceModels = append(out.ReferenceModels, built)
	}
	aggregated, err := checkSlot(label+" aggregator", in.Aggregator.Provider, in.Aggregator.Model, in.Aggregator.ReasoningEffort)
	if err != nil {
		return out, err
	}
	out.Aggregator = aggregated
	if out.ReferenceTemperature, err = number(label+" reference_temperature", in.ReferenceTemperature, false); err != nil {
		return out, err
	}
	if out.AggregatorTemperature, err = number(label+" aggregator_temperature", in.AggregatorTemperature, false); err != nil {
		return out, err
	}
	if out.ReferenceTimeout, err = number(label+" reference_timeout", in.ReferenceTimeout, true); err != nil {
		return out, err
	}
	out.DegradedReferencePolicy = in.DegradedReferencePolicy.ValueString()
	if out.DegradedReferencePolicy == "" {
		out.DegradedReferencePolicy = "loud"
	}
	if out.DegradedReferencePolicy != "loud" && out.DegradedReferencePolicy != "silent" {
		return out, fmt.Errorf("%s: degraded_reference_policy %q must be loud or silent", label, out.DegradedReferencePolicy)
	}
	out.Fanout = in.Fanout.ValueString()
	if out.Fanout == "" {
		out.Fanout = "user_turn"
	}
	if out.Fanout != "user_turn" && out.Fanout != "per_iteration" {
		match := fanoutPattern.FindStringSubmatch(out.Fanout)
		count, parseErr := 0, error(nil)
		if match != nil {
			count, parseErr = strconv.Atoi(match[1])
		}
		if match == nil || parseErr != nil || count < 2 || strconv.Itoa(count) != match[1] {
			return out, fmt.Errorf("%s: fanout %q must be user_turn, per_iteration or every_n:N with N of 2 or more", label, out.Fanout)
		}
	}
	return out, nil
}

// write validates the plan before any request, replaces the presets and
// reads the stored configuration back into the model.
func (r *Resource) write(ctx context.Context, plan *model) error {
	profile := plan.Profile.ValueString()
	if !profilePattern.MatchString(profile) {
		return fmt.Errorf("profile %q must be a lowercase profile name; use default for the default profile", profile)
	}
	if len(plan.Presets) == 0 {
		return fmt.Errorf("presets needs at least one preset")
	}
	names := make([]string, 0, len(plan.Presets))
	for name := range plan.Presets {
		names = append(names, name)
	}
	sort.Strings(names)
	config := hermes.MoaConfig{Presets: map[string]hermes.MoaPreset{}}
	for _, name := range names {
		if strings.TrimSpace(name) == "" || strings.TrimSpace(name) != name {
			return fmt.Errorf("preset name %q must not be blank or start or end with whitespace", name)
		}
		built, err := buildPreset(name, plan.Presets[name])
		if err != nil {
			return err
		}
		config.Presets[name] = built
	}
	config.DefaultPreset = plan.DefaultPreset.ValueString()
	if _, ok := config.Presets[config.DefaultPreset]; !ok {
		return fmt.Errorf("default_preset %q is not a key of presets", config.DefaultPreset)
	}
	config.ActivePreset = plan.ActivePreset.ValueString()
	if _, ok := config.Presets[config.ActivePreset]; config.ActivePreset != "" && !ok {
		return fmt.Errorf("active_preset %q is not a key of presets", config.ActivePreset)
	}

	if _, err := r.client.PutMoaConfig(ctx, profile, config); err != nil {
		return err
	}
	return r.refresh(ctx, plan)
}

func (r *Resource) refresh(ctx context.Context, state *model) error {
	profile := state.Profile.ValueString()
	remote, err := r.client.GetMoaConfig(ctx, profile)
	if err != nil {
		return err
	}
	state.ID = types.StringValue(profile)
	state.DefaultPreset = types.StringValue(remote.DefaultPreset)
	state.ActivePreset = types.StringValue(remote.ActivePreset)
	state.Presets = make(map[string]preset, len(remote.Presets))
	for name, entry := range remote.Presets {
		state.Presets[name] = presetState(entry)
	}
	return nil
}

func optionalValue(remote string) types.String {
	if remote == "" {
		return types.StringNull()
	}
	return types.StringValue(remote)
}

func optionalNumber(remote *float64) types.Float64 {
	if remote == nil {
		return types.Float64Null()
	}
	return types.Float64Value(*remote)
}

func presetState(remote hermes.MoaPreset) preset {
	slots := make([]slot, 0, len(remote.ReferenceModels))
	for _, entry := range remote.ReferenceModels {
		enabled := entry.Enabled == nil || *entry.Enabled
		slots = append(slots, slot{
			Provider:        types.StringValue(entry.Provider),
			Model:           types.StringValue(entry.Model),
			ReasoningEffort: optionalValue(entry.ReasoningEffort),
			Enabled:         types.BoolValue(enabled),
		})
	}
	return preset{
		Enabled:         types.BoolValue(remote.Enabled),
		ReferenceModels: slots,
		Aggregator: aggregator{
			Provider:        types.StringValue(remote.Aggregator.Provider),
			Model:           types.StringValue(remote.Aggregator.Model),
			ReasoningEffort: optionalValue(remote.Aggregator.ReasoningEffort),
		},
		ReferenceTemperature:    optionalNumber(remote.ReferenceTemperature),
		AggregatorTemperature:   optionalNumber(remote.AggregatorTemperature),
		ReferenceTimeout:        optionalNumber(remote.ReferenceTimeout),
		DegradedReferencePolicy: types.StringValue(remote.DegradedReferencePolicy),
		Fanout:                  types.StringValue(remote.Fanout),
	}
}

func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to apply Mixture-of-Agents configuration", err.Error())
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
	if err := r.refresh(ctx, &state); err != nil {
		resp.Diagnostics.AddError("Unable to read Mixture-of-Agents configuration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to apply Mixture-of-Agents configuration", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete leaves the configuration in Hermes: the preset map can only be
// replaced, never removed, and Hermes reseeds defaults when it is empty.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.AddWarning("Mixture-of-Agents configuration left in place",
		"Hermes cannot delete the Mixture-of-Agents presets; the configuration of profile "+id.ValueString()+" was removed from state only. Change it in Hermes if needed.")
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !profilePattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "Use the profile name, for example default or assistant.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile"), req.ID)...)
}
