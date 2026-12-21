// Package gatewayconnection manages saved remote gateway connections.
package gatewayconnection

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

const labelMax = 64

var (
	idPattern         = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	headerNamePattern = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")
	envNamePattern    = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
)

// forbiddenHeaders are the request headers Hermes refuses to store.
var forbiddenHeaders = map[string]bool{
	"authorization": true, "connection": true, "content-length": true, "content-type": true,
	"cookie": true, "host": true, "origin": true, "referer": true, "te": true, "trailer": true,
	"transfer-encoding": true, "upgrade": true, "x-hermes-session-token": true,
}

type model struct {
	ID        types.String `tfsdk:"id"`
	Label     types.String `tfsdk:"label"`
	URL       types.String `tfsdk:"url"`
	TokenEnv  types.String `tfsdk:"token_env"`
	HeaderEnv types.Map    `tfsdk:"header_env"`
	Primary   types.Bool   `tfsdk:"primary"`
}

// Resource manages one saved remote gateway connection.
type Resource struct{ client *hermes.Client }

func NewResource() resource.Resource { return &Resource{} }

func (r *Resource) Metadata(_ context.Context, _ resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = "hermes_gateway_connection"
}

func (r *Resource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: "Manages one saved remote gateway connection of a Hermes instance (Settings, Saved connections in the app). Only token-authenticated remote gateways are managed: the session token and header values come from environment variables and are never stored in state. Sign-in flows, SSH connections, connection tests and the launch mode are not managed.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown(), stringplanmodifier.RequiresReplace()},
				Description:   "Connection id: lowercase letters, digits, hyphens and underscores. Omit it and Hermes derives one from the label. The id `local` is reserved.",
			},
			"label": schema.StringAttribute{
				Required:    true,
				Description: "Display name of the connection, at most 64 characters. Hermes requires it to be unique among the saved connections.",
			},
			"url": schema.StringAttribute{
				Required:    true,
				Description: "Base URL of the remote gateway, http or https, without a query string or fragment and without a trailing slash.",
			},
			"token_env": schema.StringAttribute{
				Required:    true,
				Description: "Name of an environment variable of the Terraform process that holds the gateway session token. The token is read during apply and is never stored in state. A changed token is sent on the next apply that changes this resource.",
			},
			"header_env": schema.MapAttribute{
				Optional:    true,
				ElementType: types.StringType,
				Description: "Extra request headers sent to the gateway: a map from header name to the name of an environment variable that holds the header value. Values are read during apply and never stored in state. A header removed from this map is cleared in Hermes.",
			},
			"primary": schema.BoolAttribute{
				Optional:      true,
				Computed:      true,
				PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
				Description:   "Set to `true` to make this the primary connection. Hermes has only one primary, so `false` cannot be requested: make another connection primary instead. Reports the current state.",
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

// normalizeURL mirrors how Hermes stores a gateway URL: lowercase scheme and
// host, default port dropped, trailing slashes removed.
func normalizeURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return raw
	}
	scheme := strings.ToLower(parsed.Scheme)
	host := strings.ToLower(parsed.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	port := parsed.Port()
	if (scheme == "http" && port == "80") || (scheme == "https" && port == "443") {
		port = ""
	}
	if port != "" {
		host += ":" + port
	}
	userinfo := ""
	if parsed.User != nil {
		userinfo = parsed.User.String() + "@"
	}
	return scheme + "://" + userinfo + host + strings.TrimRight(parsed.Path, "/")
}

func validateURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("url %q must be an absolute http:// or https:// URL", raw)
	}
	if parsed.RawQuery != "" || parsed.Fragment != "" || strings.Contains(raw, "?") || strings.Contains(raw, "#") {
		return fmt.Errorf("url %q must not carry a query string or fragment", raw)
	}
	if strings.HasSuffix(raw, "/") {
		return fmt.Errorf("url %q must not end with a slash", raw)
	}
	return nil
}

// build validates the plan and resolves every secret from its environment
// variable. Nothing is sent before it succeeds.
func build(ctx context.Context, plan model) (hermes.GatewayConnectionRequest, error) {
	label := plan.Label.ValueString()
	if strings.TrimSpace(label) == "" || strings.TrimSpace(label) != label {
		return hermes.GatewayConnectionRequest{}, fmt.Errorf("label must not be empty or start or end with whitespace")
	}
	if utf8.RuneCountInString(label) > labelMax {
		return hermes.GatewayConnectionRequest{}, fmt.Errorf("label is longer than %d characters", labelMax)
	}
	if err := validateURL(plan.URL.ValueString()); err != nil {
		return hermes.GatewayConnectionRequest{}, err
	}
	id := plan.ID.ValueString()
	if !plan.ID.IsNull() && !plan.ID.IsUnknown() && (!idPattern.MatchString(id) || id == "local") {
		return hermes.GatewayConnectionRequest{}, fmt.Errorf("id %q must use lowercase letters, digits, hyphens and underscores, and cannot be local", id)
	}
	if !plan.Primary.IsNull() && !plan.Primary.IsUnknown() && !plan.Primary.ValueBool() {
		return hermes.GatewayConnectionRequest{}, fmt.Errorf("primary cannot be set to false; make another connection primary instead, or omit the attribute")
	}
	token, err := fromEnvironment("token_env", plan.TokenEnv.ValueString())
	if err != nil {
		return hermes.GatewayConnectionRequest{}, err
	}
	headers := map[string]string{}
	if !plan.HeaderEnv.IsNull() && !plan.HeaderEnv.IsUnknown() {
		references := map[string]string{}
		if diagnostics := plan.HeaderEnv.ElementsAs(ctx, &references, false); diagnostics.HasError() {
			return hermes.GatewayConnectionRequest{}, fmt.Errorf("header_env must map header names to environment variable names")
		}
		for name, variable := range references {
			if !headerNamePattern.MatchString(name) || forbiddenHeaders[strings.ToLower(name)] {
				return hermes.GatewayConnectionRequest{}, fmt.Errorf("header_env: %q is not a header Hermes accepts", name)
			}
			value, err := fromEnvironment("header_env["+name+"]", variable)
			if err != nil {
				return hermes.GatewayConnectionRequest{}, err
			}
			headers[name] = value
		}
	}
	request := hermes.GatewayConnectionRequest{
		Kind:     "remote",
		Label:    label,
		URL:      plan.URL.ValueString(),
		AuthMode: "token",
		Token:    token,
		Headers:  headers,
	}
	if !plan.ID.IsNull() && !plan.ID.IsUnknown() {
		request.ID = id
	}
	return request, nil
}

func fromEnvironment(attribute, variable string) (string, error) {
	variable = strings.TrimSpace(variable)
	if !envNamePattern.MatchString(variable) {
		return "", fmt.Errorf("%s must name an environment variable", attribute)
	}
	value := strings.TrimSpace(os.Getenv(variable))
	if value == "" {
		return "", fmt.Errorf("environment variable %s is empty or unset; %s needs it", variable, attribute)
	}
	return value, nil
}

func (r *Resource) save(ctx context.Context, plan *model) error {
	request, err := build(ctx, *plan)
	if err != nil {
		return err
	}
	connection, registry, err := r.client.SaveGatewayConnection(ctx, request)
	if err != nil {
		return err
	}
	primary := registry.Primary
	if plan.Primary.ValueBool() && primary != connection.ID {
		if err := r.client.SetPrimaryGatewayConnection(ctx, connection.ID); err != nil {
			return err
		}
		primary = connection.ID
	}
	plan.ID = types.StringValue(connection.ID)
	plan.Label = types.StringValue(connection.Label)
	plan.Primary = types.BoolValue(primary == connection.ID)
	return nil
}

func (r *Resource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.save(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to create gateway connection", err.Error())
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *Resource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan model
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.save(ctx, &plan); err != nil {
		resp.Diagnostics.AddError("Unable to update gateway connection", err.Error())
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
	registry, err := r.client.ListGatewayConnections(ctx)
	if err != nil {
		resp.Diagnostics.AddError("Unable to read gateway connection", err.Error())
		return
	}
	id := state.ID.ValueString()
	for _, connection := range registry.Connections {
		if connection.ID != id {
			continue
		}
		if connection.Kind != "remote" {
			resp.Diagnostics.AddError("Unable to read gateway connection", fmt.Sprintf("connection %q is of kind %q; this resource manages only remote connections", id, connection.Kind))
			return
		}
		state.Label = types.StringValue(connection.Label)
		if state.URL.IsNull() || normalizeURL(state.URL.ValueString()) != connection.URL {
			state.URL = types.StringValue(connection.URL)
		}
		state.Primary = types.BoolValue(registry.Primary == id)
		state.HeaderEnv = reconcileHeaders(ctx, state.HeaderEnv, connection.HeaderNames)
		resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
		return
	}
	resp.State.RemoveResource(ctx)
}

// reconcileHeaders drops the configured headers Hermes no longer holds, so
// the next plan puts them back. Hermes reports names only, so a header added
// outside Terraform is left to the next apply that rewrites the connection.
func reconcileHeaders(ctx context.Context, prior types.Map, remote []string) types.Map {
	if prior.IsNull() || prior.IsUnknown() {
		return prior
	}
	held := map[string]bool{}
	for _, name := range remote {
		held[name] = true
	}
	references := map[string]string{}
	if diagnostics := prior.ElementsAs(ctx, &references, false); diagnostics.HasError() {
		return prior
	}
	kept := map[string]string{}
	for name, variable := range references {
		if held[name] {
			kept[name] = variable
		}
	}
	value, diagnostics := types.MapValueFrom(ctx, types.StringType, kept)
	if diagnostics.HasError() {
		return prior
	}
	return value
}

func (r *Resource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state model
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if err := r.client.DeleteGatewayConnection(ctx, state.ID.ValueString()); err != nil && !hermes.IsNotFound(err) {
		resp.Diagnostics.AddError("Unable to delete gateway connection", err.Error())
	}
}

func (r *Resource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !idPattern.MatchString(req.ID) || req.ID == "local" {
		resp.Diagnostics.AddError("Invalid import ID", "Use the connection id, for example `homelab`.")
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), req.ID)...)
}
