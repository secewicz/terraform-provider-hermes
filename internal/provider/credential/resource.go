// Package credential manages one API-key entry of a Hermes credential pool.
package credential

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

// manualSource is the source Hermes records for an API key added through the
// pool route. Entries seeded from an environment variable, an OAuth login or a
// custom provider carry other sources and are never managed here.
const manualSource = "manual"

var (
	profilePattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	providerPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._:-]{0,127}$`)
	envNamePattern  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

type model struct {
	ID           types.String `tfsdk:"id"`
	Profile      types.String `tfsdk:"profile"`
	ProviderID   types.String `tfsdk:"provider_id"`
	Label        types.String `tfsdk:"label"`
	APIKeyEnv    types.String `tfsdk:"api_key_env"`
	ValueVersion types.String `tfsdk:"value_version"`
	EntryID      types.String `tfsdk:"entry_id"`
}

// Resource manages one API-key entry of one provider's credential pool.
type Resource struct{ client *hermes.Client }

func NewResource() resource.Resource { return &Resource{} }

func (r *Resource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_credential"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages one API-key entry in the credential pool of a Hermes provider. Hermes rotates between pooled keys. The key comes from an environment variable of the Terraform process and is never stored in state.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"profile": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Lowercase Hermes profile that owns the pool. Use `default` for the default profile.",
			},
			"provider_id": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Hermes provider the key belongs to, lowercase, such as `openrouter` or `anthropic`.",
			},
			"label": schema.StringAttribute{
				Required:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Name of the pool entry. It must be unique within the provider's pool and must not start or end with whitespace. The provider uses it to prove it is touching the right entry.",
			},
			"api_key_env": schema.StringAttribute{
				Required:    true,
				Description: "Name of an environment variable of the Terraform process that holds the API key. The key is read during apply and is never stored in state. Changing this name does not send the key again; change `value_version` for that.",
			},
			"value_version": schema.StringAttribute{
				Optional:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
				Description:   "Any string. Changing it replaces the pool entry with the key currently held by `api_key_env`, which is how a rotated key is rolled out. Hermes has no route to change a pooled key in place.",
			},
			"entry_id": schema.StringAttribute{
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
				Description:   "Stable identifier Hermes assigned to the pool entry. Deletion resolves the entry by this identifier, never by its position.",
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

func identity(profile, provider, label string) string {
	return profile + "/" + provider + "/" + label
}

func validate(plan *model) error {
	profile, provider, label := plan.Profile.ValueString(), plan.ProviderID.ValueString(), plan.Label.ValueString()
	if !profilePattern.MatchString(profile) {
		return fmt.Errorf("profile %q must be a lowercase profile name; use default for the default profile", profile)
	}
	if !providerPattern.MatchString(provider) {
		return fmt.Errorf("provider %q must be a lowercase Hermes provider ID", provider)
	}
	if strings.TrimSpace(label) == "" || strings.TrimSpace(label) != label {
		return fmt.Errorf("label must not be empty or start or end with whitespace")
	}
	if strings.Contains(label, "/") {
		return fmt.Errorf("label %q must not contain a slash", label)
	}
	if !envNamePattern.MatchString(plan.APIKeyEnv.ValueString()) {
		return fmt.Errorf("api_key_env must name an environment variable of the Terraform process that holds the API key")
	}
	return nil
}

func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := validate(&plan); err != nil {
		resp.Diagnostics.AddError("Unable to create credential", err.Error())
		return
	}
	profile, provider, label := plan.Profile.ValueString(), plan.ProviderID.ValueString(), plan.Label.ValueString()
	apiKey := os.Getenv(plan.APIKeyEnv.ValueString())
	if strings.TrimSpace(apiKey) == "" {
		resp.Diagnostics.AddError("Unable to create credential", fmt.Sprintf("environment variable %s is empty or unset; it must hold the API key", plan.APIKeyEnv.ValueString()))
		return
	}

	before, err := r.client.ListCredentialPool(ctx, profile, provider)
	if err != nil {
		resp.Diagnostics.AddError("Unable to create credential", err.Error())
		return
	}
	known := map[string]bool{}
	for _, entry := range before {
		if entry.Label == label {
			resp.Diagnostics.AddError("Unable to create credential", fmt.Sprintf("the %s pool of profile %s already has an entry labelled %q; labels must be unique so the entry can be told apart later. Import it or choose another label.", provider, profile, label))
			return
		}
		known[entry.ID] = true
	}

	if err := r.client.AddCredential(ctx, profile, provider, apiKey, label); err != nil {
		resp.Diagnostics.AddError("Unable to create credential", err.Error())
		return
	}
	after, err := r.client.ListCredentialPool(ctx, profile, provider)
	if err != nil {
		resp.Diagnostics.AddError("Unable to confirm credential", "Hermes accepted the key but the pool could not be listed afterwards, so the new entry is not tracked: "+err.Error())
		return
	}
	var created []hermes.CredentialEntry
	for _, entry := range after {
		if entry.Label == label && !known[entry.ID] {
			created = append(created, entry)
		}
	}
	if len(created) != 1 {
		resp.Diagnostics.AddError("Unable to confirm credential", fmt.Sprintf("Hermes accepted the key but %d new entries labelled %q were found in the pool; remove any stray entry in Hermes before applying again", len(created), label))
		return
	}
	plan.ID = types.StringValue(identity(profile, provider, label))
	plan.EntryID = types.StringValue(created[0].ID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	profile, provider := state.Profile.ValueString(), state.ProviderID.ValueString()
	entries, err := r.client.ListCredentialPool(ctx, profile, provider)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read credential", err.Error())
		return
	}
	var found *hermes.CredentialEntry
	if entryID := state.EntryID.ValueString(); entryID != "" {
		for i := range entries {
			if entries[i].ID == entryID {
				found = &entries[i]
			}
		}
	} else {
		// Imported by label: labels are unique, so more than one match means
		// the pool was edited and the entry cannot be identified safely.
		matches := 0
		for i := range entries {
			if entries[i].Label == state.Label.ValueString() {
				found = &entries[i]
				matches++
			}
		}
		if matches > 1 {
			resp.Diagnostics.AddError("Unable to read credential", fmt.Sprintf("%d pool entries are labelled %q; rename them in Hermes so the label is unique", matches, state.Label.ValueString()))
			return
		}
	}
	if found == nil {
		resp.State.RemoveResource(ctx)
		return
	}
	if found.Source != manualSource {
		resp.Diagnostics.AddError("Unable to read credential", fmt.Sprintf("pool entry %q has source %q; only manually added API keys can be managed, because Hermes re-creates every other source", found.Label, found.Source))
		return
	}
	state.ID = types.StringValue(identity(profile, provider, found.Label))
	state.Label = types.StringValue(found.Label)
	state.EntryID = types.StringValue(found.ID)
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// Update only records a new api_key_env name: every other attribute replaces
// the entry, and the key itself is not re-sent.
func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := validate(&plan); err != nil {
		resp.Diagnostics.AddError("Unable to update credential", err.Error())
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
	if state.EntryID.ValueString() == "" {
		resp.Diagnostics.AddError("Unable to delete credential", "the entry has no recorded identifier; refresh the state first so the entry can be identified")
		return
	}
	// The position is resolved from a fresh listing under the client's write
	// lock and the entry must still carry the recorded identifier and label,
	// so a pool that changed outside Terraform never loses another entry.
	if _, err := r.client.RemoveCredentialMatching(ctx, state.Profile.ValueString(), state.ProviderID.ValueString(), state.EntryID.ValueString(), state.Label.ValueString()); err != nil && !hermes.IsNotFound(err) {
		resp.Diagnostics.AddError("Unable to delete credential", err.Error())
	}
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	parts := strings.SplitN(req.ID, "/", 3)
	if len(parts) != 3 || !profilePattern.MatchString(parts[0]) || !providerPattern.MatchString(parts[1]) || strings.TrimSpace(parts[2]) == "" || strings.TrimSpace(parts[2]) != parts[2] {
		resp.Diagnostics.AddError("Invalid import ID", "Use <profile>/<provider>/<label>.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("profile"), parts[0])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("provider_id"), parts[1])...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("label"), parts[2])...)
}
