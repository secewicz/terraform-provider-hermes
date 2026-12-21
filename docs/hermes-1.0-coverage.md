# Hermes 1.0 API coverage

Audit date: 2026-12-21. Compared: the dashboard routes and request models in
`hermes_cli` of Hermes Agent `v0.21.6` (the line this provider was written
against) and `v1.0.8`. Method: every `@router.<verb>("...")` decorator and
every request model in `hermes_cli/web_models.py` at both tags. Response
bodies were not compared, and nothing here was run against a live Hermes.

## Compatibility of what the provider already calls

- Routes: `v0.21.6` has 287, `v1.0.8` has 378. None of the routes this
  provider calls was removed or renamed. The only changed decorator is
  `/api/mcp/servers/{name}/auth`, whose parameter became `{name:path}`.
- Request models: every change to a model the provider sends is additive and
  optional (`CronJobCreate`, `ProfileCreate`, `ConfigUpdate`, the agent-plugin
  install body). No field the provider sends was removed or retyped.
- Hermes 1.0 renamed things in its interface (Agents, Routines, Connections,
  Capabilities, Hermes Market). The routes kept their names: `/api/profiles`,
  `/api/cron/jobs`, `/api/mcp/servers`, `/api/skills`.

## Surfaces added after the audit

Every resource below follows the handlers and request models of `v1.0.8`.
None has been run against a live Hermes.

| Hermes routes | Resource |
| --- | --- |
| Cron `timezone`, `grace_minutes`, `catch_up`, `wrap_response` | `hermes_cron_job` |
| `/api/webhooks` | `hermes_webhook` |
| `/api/env` | `hermes_env_var` |
| `/api/credentials/pool` | `hermes_credential` (manual API-key entries) |
| `/api/ops/hooks` | `hermes_hook` |
| `/api/memory/provider` | `hermes_memory_provider` |
| `/api/tools/terminal/backend` | `hermes_terminal_backend` |
| `/api/curator/paused` | `hermes_curator` |
| `/api/delegation/backend`, `.../model_map`, `.../profile_routes` | `hermes_delegation_routing` |
| `/api/model/moa` | `hermes_model_moa` |
| `/api/gateway-connections` | `hermes_gateway_connection` (remote, token sign-in) |
| `/api/hermes/update/channel` | `hermes_update_channel` |
| `/api/dashboard/plugins/auto-update` | `hermes_plugin_auto_update` |
| `/api/shared-metrics/consent` | `hermes_shared_metrics_consent` |
| `PUT /api/mcp/servers/{name}/tools` | `tools_include`, `tools_exclude` on `hermes_mcp_server` |
| `PUT /api/skills/lock` | `locked` on `hermes_skill` |
| `PUT /api/profiles/{name}/model` | `model`, `model_provider` on `hermes_profile` |
| `PUT /api/tools/toolsets/{name}/provider`, `.../model` | `backend_provider`, `model` on `hermes_toolset` |
| `inspected_sha` on plugin install | `inspected_sha` on `hermes_plugin` |

## Still not managed, and why

| Hermes surface | Reason |
| --- | --- |
| `/api/memory/providers/{name}/config`, `/setup` | values can be secrets and setup runs code |
| `/api/tools/toolsets/{name}/env`, post-setup | secrets; post-setup starts a Hermes-side action |
| Plugin `capability_consent` | needs a hash from the interactive review dialog |
| `/api/mcp/catalog/install` | Hermes answers 410: the MCP catalog was removed |
| `/api/messaging/catalog/{name}/install` | installs third-party code and has no uninstall route |
| SSH, Cloud and OAuth gateway connections | need an interactive sign-in |
| OAuth and env-seeded credential pool entries | interactive, or re-created by Hermes from their source |
| Delegation route keys `request_overrides`, `fallback_providers`, backend-declared keys | shapes are not fixed by Hermes; a managed block drops them |
| `/api/model/auxiliary` | not built |
| Profile create options `mirror_credentials`, `share_auth` | not built |
| Webhook `script` and per-webhook chat target | run code or need a chat id lookup |

## Deliberately outside a Terraform provider

Sessions and chat, audio, file browsing (`/api/fs`, `/api/files` beyond the
two content resources), Git review, analytics, backup and transfer, Hermes
Cloud machines, local model downloads, pairing and onboarding flows, gateway
start/stop/restart, and interface preferences. These are runtime actions or
per-user state, not declarative configuration.
