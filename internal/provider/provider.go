package provider

import (
	"context"
	"fmt"
	"os"
	pathpkg "path"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/provider"
	"github.com/hashicorp/terraform-plugin-framework/provider/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/content"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/credential"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/cron"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/custom"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/delegation"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/envvar"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/gatewayconnection"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/hook"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/instancesettings"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/mcp"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/memoryproviderconfig"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/messaging"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/moa"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/model"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/modeloptions"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/plugin"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/profile"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/settings"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/skill"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/skillinstallation"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/status"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/toolset"
	"github.com/secewicz/terraform-provider-hermes/internal/provider/webhook"
)

const (
	defaultEndpoint = "http://127.0.0.1:9119"
	envEndpoint     = "HERMES_DASHBOARD_URL"
	envUsername     = "HERMES_DASHBOARD_USERNAME"
	envPassword     = "HERMES_DASHBOARD_PASSWORD"
	envDataDir      = "HERMES_DATA_DIR"
)

type Provider struct {
	version string
}

type providerConfig struct {
	Endpoint types.String `tfsdk:"endpoint"`
	Username types.String `tfsdk:"username"`
	Password types.String `tfsdk:"password"`
	DataDir  types.String `tfsdk:"data_dir"`

	SkipCredentialsValidation types.Bool `tfsdk:"skip_credentials_validation"`
}

func New(version string) func() provider.Provider {
	return func() provider.Provider {
		return &Provider{version: version}
	}
}

func (p *Provider) Metadata(_ context.Context, _ provider.MetadataRequest, response *provider.MetadataResponse) {
	response.TypeName = "hermes"
	response.Version = p.version
}

func (p *Provider) Schema(_ context.Context, _ provider.SchemaRequest, response *provider.SchemaResponse) {
	response.Schema = providerSchema()
}

func (p *Provider) Configure(ctx context.Context, request provider.ConfigureRequest, response *provider.ConfigureResponse) {
	var config providerConfig
	response.Diagnostics.Append(request.Config.Get(ctx, &config)...)
	if response.Diagnostics.HasError() {
		return
	}

	endpoint, ok := configuredString(config.Endpoint, "endpoint", envEndpoint, defaultEndpoint, &response.Diagnostics)
	if !ok {
		return
	}
	username, ok := configuredString(config.Username, "username", envUsername, "", &response.Diagnostics)
	if !ok {
		return
	}
	password, ok := configuredString(config.Password, "password", envPassword, "", &response.Diagnostics)
	if !ok {
		return
	}

	dataDir, ok := configuredString(config.DataDir, "data_dir", envDataDir, hermes.DefaultDataDir, &response.Diagnostics)
	if !ok {
		return
	}
	if err := validateDataDir(dataDir); err != nil {
		response.Diagnostics.AddAttributeError(path.Root("data_dir"), "Invalid Hermes data directory", err.Error())
		return
	}

	client, err := NewClientWithVersion(endpoint, username, password, p.version)
	if err != nil {
		response.Diagnostics.AddError("Invalid Hermes provider configuration", err.Error())
		return
	}

	client.SetDataDir(dataDir)

	if config.SkipCredentialsValidation.IsUnknown() {
		response.Diagnostics.AddAttributeError(
			path.Root("skip_credentials_validation"),
			"Unknown provider configuration",
			"The provider cannot be configured because skip_credentials_validation is only known after apply. Set a static value.",
		)
		return
	}
	if !config.SkipCredentialsValidation.ValueBool() {
		if err := client.Authenticate(ctx); err != nil {
			response.Diagnostics.AddError(
				"Unable to authenticate to the Hermes dashboard",
				fmt.Sprintf("%s\n\nCheck endpoint (%s), username and password (or %s, %s and %s). Set skip_credentials_validation = true to defer this check.", err, endpoint, envEndpoint, envUsername, envPassword),
			)
			return
		}
	}

	response.ResourceData = client
	response.DataSourceData = client
}

func (p *Provider) Resources(_ context.Context) []func() resource.Resource {
	return []func() resource.Resource{
		model.NewAssignmentResource,
		profile.NewResource,
		mcp.NewResource,
		messaging.NewResource,
		cron.NewResource,
		custom.NewResource,
		plugin.NewResource,
		skill.NewResource,
		skillinstallation.NewResource,
		toolset.NewResource,
		content.NewSoulResource,
		content.NewSkillResource,
		content.NewTeamFileResource,
		content.NewSkillFileResource,
		webhook.NewResource,
		settings.NewMemoryProviderResource,
		settings.NewTerminalBackendResource,
		settings.NewCuratorResource,
		gatewayconnection.NewResource,
		instancesettings.NewUpdateChannelResource,
		instancesettings.NewPluginAutoUpdateResource,
		instancesettings.NewSharedMetricsConsentResource,
		delegation.NewResource,
		moa.NewResource,
		envvar.NewResource,
		credential.NewResource,
		hook.NewResource,
		memoryproviderconfig.NewResource,
	}
}

func (p *Provider) DataSources(_ context.Context) []func() datasource.DataSource {
	return []func() datasource.DataSource{
		status.NewDataSource,
		modeloptions.NewDataSource,
	}
}

func providerSchema() schema.Schema {
	return schema.Schema{
		Attributes: map[string]schema.Attribute{
			"endpoint": schema.StringAttribute{
				Optional:            true,
				Description:         "Hermes dashboard URL. The dashboard API, not the API-server listener, is used for management.",
				MarkdownDescription: "Hermes dashboard URL. The dashboard API, not the API-server listener, is used for management.",
			},
			"username": schema.StringAttribute{
				Optional:            true,
				Description:         "Username for Hermes' optional machine-friendly basic dashboard provider.",
				MarkdownDescription: "Username for Hermes' optional machine-friendly basic dashboard provider.",
			},
			"data_dir": schema.StringAttribute{
				Optional:            true,
				Description:         "Absolute path of the Hermes data directory on the Hermes host. hermes_team_file writes below its team directory and hermes_skill_file below its skills directory. Defaults to HERMES_DATA_DIR, then /opt/data.",
				MarkdownDescription: "Absolute path of the Hermes data directory on the Hermes host. `hermes_team_file` writes below its `team` directory and `hermes_skill_file` below its `skills` directory. Defaults to `HERMES_DATA_DIR`, then `/opt/data`.",
			},
			"skip_credentials_validation": schema.BoolAttribute{
				Optional:            true,
				Description:         "Skip the dashboard login performed while the provider is configured. Defaults to false.",
				MarkdownDescription: "Skip the dashboard login performed while the provider is configured, so wrong credentials or an unreachable endpoint only fail when a resource is first used. Defaults to `false`.",
			},
			"password": schema.StringAttribute{
				Optional:            true,
				Sensitive:           true,
				Description:         "Password for Hermes' basic dashboard provider. Prefer HERMES_DASHBOARD_PASSWORD.",
				MarkdownDescription: "Password for Hermes' basic dashboard provider. Prefer `HERMES_DASHBOARD_PASSWORD`.",
			},
		},
		Description:         "Manages Hermes dashboard configuration through its authenticated REST API.",
		MarkdownDescription: "Manages Hermes dashboard configuration through its authenticated REST API.",
	}
}

// validateDataDir accepts an absolute, already clean directory other than the
// filesystem root.
func validateDataDir(dir string) error {
	if !strings.HasPrefix(dir, "/") || dir == "/" || pathpkg.Clean(dir) != dir {
		return fmt.Errorf("data_dir %q must be an absolute path without a trailing slash, dot segments or double slashes, and not the root", dir)
	}
	return nil
}

func configuredString(value types.String, attribute, envName, fallback string, diagnostics *diag.Diagnostics) (string, bool) {
	if value.IsUnknown() {
		diagnostics.AddAttributeError(
			path.Root(attribute),
			"Unknown provider configuration",
			fmt.Sprintf("The provider cannot be configured because %s is only known after apply. Set a static value or the %s environment variable.", attribute, envName),
		)
		return "", false
	}
	if !value.IsNull() && strings.TrimSpace(value.ValueString()) != "" {
		return value.ValueString(), true
	}
	if fromEnv := strings.TrimSpace(os.Getenv(envName)); fromEnv != "" {
		return fromEnv, true
	}
	return fallback, true
}
