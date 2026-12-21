// Package delegation manages Hermes delegation routing: which backend runs
// subagents and the model and profile routes the built-in routing backends use.
package delegation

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
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

var (
	profilePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	backendPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
)

var (
	reasoningEfforts = []string{"none", "minimal", "low", "medium", "high", "xhigh", "max", "ultra", "persistent"}
	serviceTiers     = []string{"normal", "fast", "ultrafast"}
)

type model struct {
	ID            types.String   `tfsdk:"id"`
	Profile       types.String   `tfsdk:"profile"`
	Backend       types.String   `tfsdk:"backend"`
	BlockedReason types.String   `tfsdk:"blocked_reason"`
	ModelMap      *modelMap      `tfsdk:"model_map"`
	ProfileRoutes *profileRoutes `tfsdk:"profile_routes"`
}

type modelMap struct {
	Default types.String `tfsdk:"default"`
	Options []route      `tfsdk:"options"`
}

type route struct {
	Name                  types.String `tfsdk:"name"`
	Description           types.String `tfsdk:"description"`
	Provider              types.String `tfsdk:"provider"`
	Model                 types.String `tfsdk:"model"`
	BaseURL               types.String `tfsdk:"base_url"`
	APIMode               types.String `tfsdk:"api_mode"`
	APIKeyEnv             types.String `tfsdk:"api_key_env"`
	ReasoningEffort       types.String `tfsdk:"reasoning_effort"`
	ServiceTier           types.String `tfsdk:"service_tier"`
	Label                 types.String `tfsdk:"label"`
	Instructions          types.String `tfsdk:"instructions"`
	Toolsets              types.List   `tfsdk:"toolsets"`
	RequestOverridesJSON  types.String `tfsdk:"request_overrides_json"`
	FallbackProvidersJSON types.String `tfsdk:"fallback_providers_json"`
}

type profileRoutes struct {
	Default  types.String   `tfsdk:"default"`
	Profiles []profileRoute `tfsdk:"profiles"`
}

type profileRoute struct {
	Name        types.String `tfsdk:"name"`
	Description types.String `tfsdk:"description"`
}

// Resource manages the delegation routing of one Hermes profile.
type Resource struct{ client *hermes.Client }

func NewResource() resource.Resource { return &Resource{} }

func (r *Resource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_delegation_routing"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	optionalText := func(description string) schema.StringAttribute {
		return schema.StringAttribute{Optional: true, Description: description}
	}
	resp.Schema = schema.Schema{
		Description: "Manages how one Hermes profile delegates work to subagents: the delegation backend, the named model routes of the model_map backend and the profile routes of the profile_routes backend. Hermes replaces each route block as a whole. Destroying the resource only removes it from state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"profile": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Lowercase Hermes profile whose delegation routing is managed. Use `default` for the default profile.",
			},
			"backend": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Description:   "Delegation backend that runs subagents: `default` or the name of a registered backend such as `model_map` or `profile_routes`. Hermes refuses a backend that cannot run for the profile. Omit to leave the backend as it is.",
			},
			"blocked_reason": schema.StringAttribute{
				Computed:    true,
				Description: "Why the configured backend cannot run in this profile, or empty when it can. Hermes refuses every subagent while it is set.",
			},
			"model_map": schema.SingleNestedAttribute{
				Optional:    true,
				Description: "Named model routes of the `model_map` backend. When set, the whole block is written to Hermes, so routes not listed here are deleted. Omit to leave the block unmanaged.",
				Attributes: map[string]schema.Attribute{
					"default": schema.StringAttribute{
						Optional:    true,
						Description: "Name of the route used when the agent does not pick one. It must be one of the options.",
					},
					"options": schema.ListNestedAttribute{
						Required:    true,
						Description: "The routes, in the order the agent sees them. Route names must be unique.",
						NestedObject: schema.NestedAttributeObject{
							Attributes: map[string]schema.Attribute{
								"name": schema.StringAttribute{
									Required:    true,
									Description: "Route name the agent selects by.",
								},
								"description": schema.StringAttribute{
									Required:    true,
									Description: "What the route is good for. The agent reads it to choose the route.",
								},
								"provider": schema.StringAttribute{
									Optional:    true,
									Description: "Hermes provider the route calls. Required unless `base_url` is set.",
								},
								"model": schema.StringAttribute{
									Required:    true,
									Description: "Model the route runs.",
								},
								"base_url":    optionalText("Custom OpenAI-compatible endpoint. Required unless `provider` is set."),
								"api_mode":    optionalText("API mode Hermes uses for the endpoint."),
								"api_key_env": optionalText("Name of an environment variable of the Terraform process that holds the route's API key. The key is read during apply, sent to Hermes and never stored in state."),
								"reasoning_effort": schema.StringAttribute{
									Optional:    true,
									Description: "Reasoning effort: `none`, `minimal`, `low`, `medium`, `high`, `xhigh`, `max`, `ultra` or `persistent`.",
								},
								"service_tier": schema.StringAttribute{
									Optional:    true,
									Description: "Service tier: `normal`, `fast` or `ultrafast`.",
								},
								"label":        optionalText("Short text shown with the subagent's progress and result."),
								"instructions": optionalText("Standing instructions added to the subagent's system prompt."),
								"toolsets": schema.ListAttribute{
									Optional:    true,
									ElementType: types.StringType,
									Description: "Toolset names that narrow the subagent's tools. A route can take tools away but never add one.",
								},
								"request_overrides_json": schema.StringAttribute{
									Optional:    true,
									Description: "Extra request parameters Hermes sends with this route's model calls, as a JSON object (for example from jsonencode). Hermes returns the stored value, which is kept in state: do not put secrets in it. Formatting and key order do not matter.",
								},
								"fallback_providers_json": schema.StringAttribute{
									Optional:    true,
									Description: "Providers Hermes tries when this route's provider fails, as a JSON array (for example from jsonencode). Hermes returns the stored value, which is kept in state: do not put secrets in it. Formatting does not matter, element order does.",
								},
							},
						},
					},
				},
			},
			"profile_routes": schema.SingleNestedAttribute{
				Optional:    true,
				Description: "Profiles subagents may run as, for the `profile_routes` backend. When set, the whole block is written to Hermes. Omit to leave the block unmanaged.",
				Attributes: map[string]schema.Attribute{
					"default": schema.StringAttribute{
						Optional:    true,
						Description: "Name of the profile used when the agent does not pick one. It must be one of the listed profiles.",
					},
					"profiles": schema.ListNestedAttribute{
						Required:    true,
						Description: "The profiles a subagent may run as. Each must exist in Hermes and be listed once.",
						NestedObject: schema.NestedAttributeObject{
							Attributes: map[string]schema.Attribute{
								"name": schema.StringAttribute{
									Required:    true,
									Description: "Name of an existing Hermes profile.",
								},
								"description": optionalText("What the profile is for. The agent reads it to choose the profile."),
							},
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

// trimmedText returns an optional text value, refusing a blank or padded string:
// Hermes trims text fields, so it would otherwise read back differently.
func trimmedText(label string, value types.String) (string, error) {
	if value.IsNull() || value.IsUnknown() {
		return "", nil
	}
	plain := value.ValueString()
	if strings.TrimSpace(plain) == "" {
		return "", fmt.Errorf("%s must not be blank; omit it instead", label)
	}
	if strings.TrimSpace(plain) != plain {
		return "", fmt.Errorf("%s must not start or end with whitespace, because Hermes trims it", label)
	}
	return plain, nil
}

func buildRoutes(ctx context.Context, options []route) ([]hermes.DelegationRoute, []string, error) {
	routes := make([]hermes.DelegationRoute, 0, len(options))
	names := make([]string, 0, len(options))
	for index, option := range options {
		label := fmt.Sprintf("model_map.options[%d]", index)
		var err error
		built := hermes.DelegationRoute{}
		fields := []struct {
			name   string
			value  types.String
			target *string
		}{
			{"name", option.Name, &built.Name},
			{"description", option.Description, &built.Description},
			{"provider", option.Provider, &built.Provider},
			{"model", option.Model, &built.Model},
			{"base_url", option.BaseURL, &built.BaseURL},
			{"api_mode", option.APIMode, &built.APIMode},
			{"reasoning_effort", option.ReasoningEffort, &built.ReasoningEffort},
			{"service_tier", option.ServiceTier, &built.ServiceTier},
			{"label", option.Label, &built.Label},
			{"instructions", option.Instructions, &built.Instructions},
		}
		for _, field := range fields {
			if *field.target, err = trimmedText(label+"."+field.name, field.value); err != nil {
				return nil, nil, err
			}
		}
		if built.Name == "" || built.Description == "" || built.Model == "" {
			return nil, nil, fmt.Errorf("%s needs a name, a description and a model", label)
		}
		if built.ReasoningEffort != "" && !oneOf(built.ReasoningEffort, reasoningEfforts) {
			return nil, nil, fmt.Errorf("model_map route %q: reasoning_effort %q must be one of %s", built.Name, built.ReasoningEffort, strings.Join(reasoningEfforts, ", "))
		}
		if built.ServiceTier != "" && !oneOf(built.ServiceTier, serviceTiers) {
			return nil, nil, fmt.Errorf("model_map route %q: service_tier %q must be one of %s", built.Name, built.ServiceTier, strings.Join(serviceTiers, ", "))
		}
		if built.Provider == "" && built.BaseURL == "" {
			return nil, nil, fmt.Errorf("model_map route %q needs provider or base_url", built.Name)
		}
		for _, previous := range names {
			if previous == built.Name {
				return nil, nil, fmt.Errorf("two model_map routes are named %q; route names must be unique", built.Name)
			}
		}
		if built.Toolsets, err = stringList(ctx, option.Toolsets); err != nil {
			return nil, nil, fmt.Errorf("%s.toolsets: %w", label, err)
		}
		if built.RequestOverrides, err = jsonText(label+".request_overrides_json", option.RequestOverridesJSON, '{'); err != nil {
			return nil, nil, err
		}
		if built.FallbackProviders, err = jsonText(label+".fallback_providers_json", option.FallbackProvidersJSON, '['); err != nil {
			return nil, nil, err
		}
		if !option.APIKeyEnv.IsNull() && !option.APIKeyEnv.IsUnknown() {
			variable := strings.TrimSpace(option.APIKeyEnv.ValueString())
			if variable == "" {
				return nil, nil, fmt.Errorf("model_map route %q: api_key_env must name an environment variable", built.Name)
			}
			if built.APIKey = os.Getenv(variable); built.APIKey == "" {
				return nil, nil, fmt.Errorf("environment variable %s is empty or unset; it must hold the API key of model_map route %q", variable, built.Name)
			}
		}
		names = append(names, built.Name)
		routes = append(routes, built)
	}
	return routes, names, nil
}

func oneOf(value string, allowed []string) bool {
	for _, candidate := range allowed {
		if candidate == value {
			return true
		}
	}
	return false
}

func checkDefault(kind string, value types.String, names []string) (string, error) {
	chosen, err := trimmedText(kind+" default", value)
	if err != nil || chosen == "" {
		return "", err
	}
	for _, name := range names {
		if name == chosen {
			return chosen, nil
		}
	}
	return "", fmt.Errorf("%s default %q is not in the list", kind, chosen)
}

// write validates the whole plan before the first request, then applies the
// backend, the model routes and the profile routes, and reads the result back.
func (r *Resource) write(ctx context.Context, plan *model) error {
	profile := plan.Profile.ValueString()
	if !profilePattern.MatchString(profile) {
		return fmt.Errorf("profile %q must be a lowercase profile name; use default for the default profile", profile)
	}
	backend := ""
	if !plan.Backend.IsNull() && !plan.Backend.IsUnknown() {
		backend = plan.Backend.ValueString()
		if !backendPattern.MatchString(backend) {
			return fmt.Errorf("backend %q must be lowercase letters, digits, hyphens and underscores", backend)
		}
	}

	var routes []hermes.DelegationRoute
	var modelDefault string
	if plan.ModelMap != nil {
		var names []string
		var err error
		if routes, names, err = buildRoutes(ctx, plan.ModelMap.Options); err != nil {
			return err
		}
		if modelDefault, err = checkDefault("model_map", plan.ModelMap.Default, names); err != nil {
			return err
		}
	}
	var profiles []hermes.DelegationProfileRoute
	var profileDefault string
	if plan.ProfileRoutes != nil {
		names := []string{}
		for index, entry := range plan.ProfileRoutes.Profiles {
			name, err := trimmedText(fmt.Sprintf("profile_routes.profiles[%d].name", index), entry.Name)
			if err != nil {
				return err
			}
			if name == "" {
				return fmt.Errorf("profile_routes.profiles[%d] needs a profile name", index)
			}
			for _, previous := range names {
				if previous == name {
					return fmt.Errorf("profile %q is listed twice in profile_routes", name)
				}
			}
			description, err := trimmedText(fmt.Sprintf("profile_routes.profiles[%d].description", index), entry.Description)
			if err != nil {
				return err
			}
			names = append(names, name)
			profiles = append(profiles, hermes.DelegationProfileRoute{Name: name, Description: description})
		}
		var err error
		if profileDefault, err = checkDefault("profile_routes", plan.ProfileRoutes.Default, names); err != nil {
			return err
		}
	}

	// The route blocks go first: Hermes may only accept a backend once its
	// routes exist.
	if plan.ModelMap != nil {
		if err := r.client.PutDelegationModelMap(ctx, profile, routes, modelDefault); err != nil {
			return err
		}
	}
	if plan.ProfileRoutes != nil {
		if err := r.client.PutDelegationProfileRoutes(ctx, profile, profiles, profileDefault); err != nil {
			return err
		}
	}
	if backend != "" {
		if err := r.client.SelectDelegationBackend(ctx, profile, backend); err != nil {
			return err
		}
	}
	return r.refresh(ctx, plan)
}

// refresh reads Hermes and copies its view into the model.
func (r *Resource) refresh(ctx context.Context, state *model) error {
	profile := state.Profile.ValueString()
	routing, err := r.client.GetDelegationRouting(ctx, profile)
	if err != nil {
		return err
	}
	state.ID = types.StringValue(profile)
	state.Backend = types.StringValue(routing.Configured)
	state.BlockedReason = types.StringValue("")
	if routing.BlockedReason != nil {
		state.BlockedReason = types.StringValue(*routing.BlockedReason)
	}
	if state.ModelMap != nil {
		state.ModelMap = modelMapState(*state.ModelMap, routing.ModelMap)
	}
	if state.ProfileRoutes != nil {
		state.ProfileRoutes = profileRoutesState(routing.ProfileRoutes)
	}
	return nil
}

func nullable(remote *string) types.String {
	if remote == nil || *remote == "" {
		return types.StringNull()
	}
	return types.StringValue(*remote)
}

func optionalValue(remote string) types.String {
	if remote == "" {
		return types.StringNull()
	}
	return types.StringValue(remote)
}

func modelMapState(prior modelMap, remote hermes.DelegationModelMap) *modelMap {
	known := map[string]route{}
	for _, option := range prior.Options {
		known[option.Name.ValueString()] = option
	}
	options := make([]route, 0, len(remote.Options))
	for _, entry := range remote.Options {
		before := known[entry.Name]
		options = append(options, route{
			Name:            types.StringValue(entry.Name),
			Description:     types.StringValue(entry.Description),
			Provider:        optionalValue(entry.Provider),
			Model:           types.StringValue(entry.Model),
			BaseURL:         optionalValue(entry.BaseURL),
			APIMode:         optionalValue(entry.APIMode),
			APIKeyEnv:       before.APIKeyEnv,
			ReasoningEffort: optionalValue(entry.ReasoningEffort),
			ServiceTier:     optionalValue(entry.ServiceTier),
			Label:           optionalValue(entry.Label),
			Instructions:    optionalValue(entry.Instructions),
			Toolsets:        listOrNull(before.Toolsets, entry.Toolsets),

			RequestOverridesJSON:  jsonState(before.RequestOverridesJSON, entry.RequestOverrides),
			FallbackProvidersJSON: jsonState(before.FallbackProvidersJSON, entry.FallbackProviders),
		})
	}
	return &modelMap{Default: nullable(remote.Default), Options: options}
}

func profileRoutesState(remote hermes.DelegationProfileRoutes) *profileRoutes {
	profiles := make([]profileRoute, 0, len(remote.Profiles))
	for _, entry := range remote.Profiles {
		profiles = append(profiles, profileRoute{Name: types.StringValue(entry.Name), Description: optionalValue(entry.Description)})
	}
	return &profileRoutes{Default: nullable(remote.Default), Profiles: profiles}
}

// listOrNull keeps an omitted list null when Hermes reports it as empty.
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
	if value.IsNull() || value.IsUnknown() {
		return nil, nil
	}
	result := []string{}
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
		resp.Diagnostics.AddError("Unable to apply delegation routing", err.Error())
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
		resp.Diagnostics.AddError("Unable to read delegation routing", err.Error())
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
		resp.Diagnostics.AddError("Unable to apply delegation routing", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete leaves the routing in Hermes: the routes can only be replaced, never
// removed, and the previous backend is not known.
func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var id types.String
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("id"), &id)...)
	resp.Diagnostics.AddWarning("Delegation routing left in place",
		"Hermes cannot delete delegation routes or restore the previous backend; routing of profile "+id.ValueString()+" was removed from state only. Change it in Hermes if needed.")
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !profilePattern.MatchString(req.ID) {
		resp.Diagnostics.AddError("Invalid import ID", "Use the profile name, for example default or assistant.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile"), req.ID)...)
}
