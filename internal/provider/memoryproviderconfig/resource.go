// Package memoryproviderconfig manages the settings of one Hermes memory provider.
package memoryproviderconfig

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

// secretNotSetMarker is written to value_version by Read when Hermes no longer
// holds a secret this resource sent. It never equals a configured value, so the
// next plan sends the secrets again.
const secretNotSetMarker = "secret-not-set-in-hermes"

var (
	profilePattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	providerPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)
	envNamePattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

type model struct {
	ID           types.String `tfsdk:"id"`
	Profile      types.String `tfsdk:"profile"`
	ProviderName types.String `tfsdk:"provider_name"`
	Values       types.Map    `tfsdk:"values"`
	SecretEnv    types.Map    `tfsdk:"secret_env"`
	ValueVersion types.String `tfsdk:"value_version"`
}

// Resource manages the settings of one memory provider of one Hermes profile.
type Resource struct{ client *hermes.Client }

func NewResource() resource.Resource { return &Resource{} }

func (r *Resource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_memory_provider_config"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages the settings of one Hermes memory provider in one profile. Plain settings are set in values; secrets are read from environment variables of the Terraform process named in secret_env and are never stored in state. Saving makes the provider the profile's active memory provider. The provider's setup action, which installs dependencies, is not run.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"profile": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Lowercase Hermes profile that owns the settings. Use `default` for the default profile.",
			},
			"provider_name": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Name of the memory provider, for example `honcho`. It must be a provider that Hermes can load and that declares configuration fields.",
			},
			"values": schema.MapAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Non-secret settings: a map from the provider's field key to its value as a string, for example `\"true\"` for a boolean. Each key must be a non-secret field of the provider. Read compares only the keys listed here, so write each value the way Hermes reports it. A key removed from this map keeps its stored value in Hermes.",
			},
			"secret_env": schema.MapAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Secret settings: a map from the provider's secret field key to the name of an environment variable of the Terraform process that holds the value. Values are read during apply and never stored in state. A key removed from this map keeps its stored secret in Hermes.",
			},
			"value_version": schema.StringAttribute{
				Optional:    true,
				Description: "Any string. Change it to send the secrets again, for example after rotating one. Terraform cannot see the values, so it cannot detect a rotation on its own. Read replaces it with a marker when Hermes reports a secret as not set, which makes the next apply send the secrets again.",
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

func stringMap(ctx context.Context, value types.Map) (map[string]string, error) {
	result := map[string]string{}
	if value.IsNull() || value.IsUnknown() {
		return result, nil
	}
	if diagnostics := value.ElementsAs(ctx, &result, false); diagnostics.HasError() {
		return nil, fmt.Errorf("%v", diagnostics)
	}
	return result, nil
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// display renders a value Hermes reports the way a configuration writes it.
func display(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case bool:
		return strconv.FormatBool(typed)
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return fmt.Sprint(typed)
		}
		return string(encoded)
	}
}

func fieldsByKey(fields []hermes.MemoryProviderField) map[string]hermes.MemoryProviderField {
	result := make(map[string]hermes.MemoryProviderField, len(fields))
	for _, field := range fields {
		result[field.Key] = field
	}
	return result
}

// write validates the plan against the fields Hermes declares, reads the
// secrets from the Terraform process environment and sends everything in one
// request. Secrets are sent only when sendSecrets is true.
func (r *Resource) write(ctx context.Context, plan *model, sendSecrets bool) error {
	profile, name := plan.Profile.ValueString(), plan.ProviderName.ValueString()
	if !profilePattern.MatchString(profile) {
		return fmt.Errorf("profile %q must be a lowercase profile name; use default for the default profile", profile)
	}
	if !providerPattern.MatchString(name) {
		return fmt.Errorf("provider_name %q must be a memory provider name", name)
	}
	values, err := stringMap(ctx, plan.Values)
	if err != nil {
		return fmt.Errorf("values: %w", err)
	}
	secretEnv, err := stringMap(ctx, plan.SecretEnv)
	if err != nil {
		return fmt.Errorf("secret_env: %w", err)
	}
	if len(values) == 0 && len(secretEnv) == 0 {
		return fmt.Errorf("set at least one entry in values or secret_env")
	}
	for key := range values {
		if _, clash := secretEnv[key]; clash {
			return fmt.Errorf("%q is in both values and secret_env", key)
		}
	}
	secrets := map[string]string{}
	for _, key := range sortedKeys(secretEnv) {
		variable := strings.TrimSpace(secretEnv[key])
		if !envNamePattern.MatchString(variable) {
			return fmt.Errorf("secret_env[%q] must name an environment variable of the Terraform process", key)
		}
		secret := os.Getenv(variable)
		if secret == "" {
			return fmt.Errorf("environment variable %s is empty or unset; it must hold the value for %s", variable, key)
		}
		if strings.HasPrefix(secret, "«redacted") || secret == "***" {
			return fmt.Errorf("environment variable %s holds a masked placeholder, not a value; Hermes refuses to store it", variable)
		}
		secrets[key] = secret
	}

	fields, err := r.client.GetMemoryProviderConfig(ctx, profile, name)
	if err != nil {
		return err
	}
	if len(fields) == 0 {
		return fmt.Errorf("memory provider %q is unknown to Hermes or declares no configuration fields", name)
	}
	declared := fieldsByKey(fields)
	for _, key := range sortedKeys(values) {
		field, ok := declared[key]
		if !ok {
			return fmt.Errorf("values[%q] is not a field of memory provider %q", key, name)
		}
		if field.Kind == "secret" {
			return fmt.Errorf("%q is a secret field of memory provider %q; set it in secret_env", key, name)
		}
	}
	for key := range secretEnv {
		field, ok := declared[key]
		if !ok {
			return fmt.Errorf("secret_env[%q] is not a field of memory provider %q", key, name)
		}
		if field.Kind != "secret" {
			return fmt.Errorf("%q is not a secret field of memory provider %q; set it in values", key, name)
		}
	}

	body := map[string]string{}
	for key, value := range values {
		body[key] = value
	}
	if sendSecrets {
		for key, secret := range secrets {
			body[key] = secret
		}
	}
	if len(body) == 0 {
		return nil
	}
	if err := r.client.PutMemoryProviderConfig(ctx, profile, name, body); err != nil {
		return err
	}
	plan.ID = types.StringValue(profile + ":" + name)
	return nil
}

func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.write(ctx, &plan, true); err != nil {
		resp.Diagnostics.AddError("Unable to save memory provider settings", err.Error())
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
	profile, name := state.Profile.ValueString(), state.ProviderName.ValueString()
	fields, err := r.client.GetMemoryProviderConfig(ctx, profile, name)
	if err != nil {
		if hermes.IsNotFound(err) {
			resp.State.RemoveResource(ctx)
			return
		}
		resp.Diagnostics.AddError("Unable to read memory provider settings", err.Error())
		return
	}
	if len(fields) == 0 {
		resp.State.RemoveResource(ctx)
		return
	}
	declared := fieldsByKey(fields)

	values, err := stringMap(ctx, state.Values)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read memory provider settings", err.Error())
		return
	}
	if !state.Values.IsNull() {
		current := map[string]string{}
		for key := range values {
			// A key Hermes no longer declares, or now declares as a secret, is
			// dropped so that the plan shows it.
			if field, ok := declared[key]; ok && field.Kind != "secret" {
				current[key] = display(field.Value)
			}
		}
		mapped, diagnostics := types.MapValueFrom(ctx, types.StringType, current)
		resp.Diagnostics.Append(diagnostics...)
		state.Values = mapped
	}

	// A secret is write-only: Hermes reports only whether it is set, and the
	// provider never compares or stores a value.
	secretEnv, err := stringMap(ctx, state.SecretEnv)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read memory provider settings", err.Error())
		return
	}
	for key := range secretEnv {
		if field, ok := declared[key]; !ok || field.Kind != "secret" || !field.IsSet {
			state.ValueVersion = types.StringValue(secretNotSetMarker)
			break
		}
	}
	state.ID = types.StringValue(profile + ":" + name)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, state model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// Secrets are sent again only when value_version or the set of secret
	// fields changed; a change to plain values alone leaves them untouched.
	sendSecrets := !plan.ValueVersion.Equal(state.ValueVersion) || !plan.SecretEnv.Equal(state.SecretEnv)
	if err := r.write(ctx, &plan, sendSecrets); err != nil {
		resp.Diagnostics.AddError("Unable to save memory provider settings", err.Error())
		return
	}
	plan.ID = types.StringValue(plan.Profile.ValueString() + ":" + plan.ProviderName.ValueString())
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// Delete only forgets the resource: Hermes has no route that clears a memory
// provider's settings or deactivates it, so the stored values stay.
func (r *Resource) Delete(_ context.Context, _ resource.DeleteRequest, resp *resource.DeleteResponse) {
	resp.Diagnostics.AddWarning(
		"Memory provider settings were left in place",
		"Hermes has no route that clears the settings of a memory provider or deactivates it, so destroying this resource only removes it from Terraform state. Change the provider with hermes_memory_provider if needed.",
	)
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	profile, name, ok := strings.Cut(req.ID, ":")
	if !ok || !profilePattern.MatchString(profile) || !providerPattern.MatchString(name) {
		resp.Diagnostics.AddError("Invalid import ID", "Use <profile>:<memory-provider-name>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile"), profile)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("provider_name"), name)...)
}
