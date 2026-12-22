---
page_title: "hermes Provider"
description: |-
  Manages Hermes dashboard configuration through its authenticated REST API.
---

# Hermes provider

The Hermes provider manages durable Hermes dashboard configuration through its authenticated management API.

## Example usage

```terraform
terraform {
  required_providers {
    hermes = {
      source  = "secewicz/hermes"
      version = "~> 0.1"
    }
  }
}

provider "hermes" {
  endpoint = "https://hermes.example.com"
}
```

The provider accepts `HERMES_DASHBOARD_URL`, `HERMES_DASHBOARD_USERNAME`, and `HERMES_DASHBOARD_PASSWORD` environment variables. Prefer environment variables or an external secret manager for machine credentials.

`hermes_team_file` and `hermes_skill_file` write below the Hermes data directory, `/opt/data` in the official container image. If your install keeps its data elsewhere, set `data_dir` or the `HERMES_DATA_DIR` environment variable. Hermes' status API reports its home path only when dashboard authentication is not required, so the provider cannot rely on it and does not guess.

## Resources

- [`hermes_model_assignment`](resources/model_assignment.md) assigns a main or auxiliary Hermes model.
- [`hermes_custom_provider`](resources/custom_provider.md) manages a named OpenAI-compatible endpoint.
- [`hermes_profile`](resources/profile.md) manages a named Hermes profile.
- [`hermes_mcp_server`](resources/mcp_server.md) manages an HTTP/SSE MCP registration.
- [`hermes_cron_job`](resources/cron_job.md) manages a durable Hermes cron job.
- [`hermes_messaging_platform`](resources/messaging_platform.md) manages a fixed messaging platform without storing credentials in state.
- [`hermes_skill`](resources/skill.md) manages activation state for an existing skill.
- [`hermes_skill_installation`](resources/skill_installation.md) manages a scanned skill-hub installation.
- [`hermes_toolset`](resources/toolset.md) manages a built-in toolset toggle.
- [`hermes_plugin`](resources/plugin.md) manages an explicitly reviewed agent-plugin installation.
- [`hermes_profile_soul`](resources/profile_soul.md) manages a profile's SOUL.md.
- [`hermes_custom_skill`](resources/custom_skill.md) manages the SKILL.md of a custom skill.
- [`hermes_skill_file`](resources/skill_file.md) manages one file of a vendored skill.
- [`hermes_team_file`](resources/team_file.md) manages one shared team file.
- [`hermes_webhook`](resources/webhook.md) manages a webhook subscription.
- [`hermes_memory_provider`](resources/memory_provider.md) selects the memory provider of a profile.
- [`hermes_terminal_backend`](resources/terminal_backend.md) selects the terminal backend of a profile.
- [`hermes_curator`](resources/curator.md) pauses or resumes the skill curator of a profile.
- [`hermes_gateway_connection`](resources/gateway_connection.md) manages a saved remote gateway connection without storing its token in state.
- [`hermes_update_channel`](resources/update_channel.md) manages the update channel of a source install.
- [`hermes_plugin_auto_update`](resources/plugin_auto_update.md) manages the plugin auto-update switch.
- [`hermes_shared_metrics_consent`](resources/shared_metrics_consent.md) records a profile's shared-metrics answer.
- [`hermes_delegation_routing`](resources/delegation_routing.md) manages how a profile delegates work to subagents.
- [`hermes_model_moa`](resources/model_moa.md) manages the Mixture-of-Agents presets of a profile.
- [`hermes_env_var`](resources/env_var.md) manages one environment variable of a profile without storing its value in state.
- [`hermes_credential`](resources/credential.md) manages one API-key entry of a provider credential pool without storing the key in state.
- [`hermes_hook`](resources/hook.md) manages one shell hook, which runs a command on the Hermes host.
- [`hermes_memory_provider_config`](resources/memory_provider_config.md) manages the settings of one memory provider; its secrets come from environment variables and are never stored in state.

## Names in Hermes 1.0

Hermes 1.0 renamed several things in its app. Its API kept the earlier names,
and so do these resources.

| Hermes 1.0 app | API and this provider |
| --- | --- |
| Agents | profiles: `hermes_profile`, `hermes_profile_soul` |
| Routines | cron jobs: `hermes_cron_job` |
| Connections | MCP servers: `hermes_mcp_server` |
| Capabilities | skills, toolsets and plugins: `hermes_skill`, `hermes_custom_skill`, `hermes_skill_file`, `hermes_skill_installation`, `hermes_toolset`, `hermes_plugin` |
| Hermes Market | the skill hub and plugin catalog behind `hermes_skill_installation` and `hermes_plugin` |

## Data sources

- [`hermes_model_options`](data-sources/model_options.md) reads available provider/model options.
- [`hermes_status`](data-sources/status.md) reads non-secret Hermes and gateway status.

Dashboard-only plugin discovery remains outside the resource surface because
it is filesystem-backed and not generic CRUD. See
[`docs/v0.1.0-scope.md`](https://github.com/secewicz/terraform-provider-hermes/blob/main/docs/v0.1.0-scope.md) for the implementation contract.

<!-- schema generated by tfplugindocs -->
## Schema

### Optional

- `data_dir` (String) Absolute path of the Hermes data directory on the Hermes host. `hermes_team_file` writes below its `team` directory and `hermes_skill_file` below its `skills` directory. Defaults to `HERMES_DATA_DIR`, then `/opt/data`.
- `endpoint` (String) Hermes dashboard URL. The dashboard API, not the API-server listener, is used for management.
- `password` (String, Sensitive) Password for Hermes' basic dashboard provider. Prefer `HERMES_DASHBOARD_PASSWORD`.
- `skip_credentials_validation` (Boolean) Skip the dashboard login performed while the provider is configured, so wrong credentials or an unreachable endpoint only fail when a resource is first used. Defaults to `false`.
- `username` (String) Username for Hermes' optional machine-friendly basic dashboard provider.
