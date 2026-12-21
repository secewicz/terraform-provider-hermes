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
| `inspected_sha`, `capability_consent` on plugin install | `inspected_sha`, `capability_consent_sha`, `capability_consent_hash` on `hermes_plugin` |
| `/api/memory/providers/{name}/config` | `hermes_memory_provider_config` |
| `/api/model/set` with scope `auxiliary` | `hermes_model_assignment` (already covered auxiliary slots) |
| Profile create `mirror_credentials`, `share_auth` | on `hermes_profile` |
| Delegation route keys `request_overrides`, `fallback_providers` | `request_overrides_json`, `fallback_providers_json` on `hermes_delegation_routing` |
| Webhook `script`, `deliver_chat_id` | on `hermes_webhook` |
| `/api/tools/toolsets/{name}/env` | `hermes_env_var` (same `.env` file) |
| `/api/messaging/catalog/{name}/install` | `hermes_plugin` with `catalog_name` (a catalog platform is a catalog plugin) |

## Still not managed, and why

| Hermes surface | Reason |
| --- | --- |
| `/api/memory/providers/{name}/setup`, toolset post-setup | run installers and shell commands |
| `/api/mcp/catalog/install` | Hermes answers 410: the MCP catalog was removed |
| SSH, Cloud and OAuth gateway connections | need an interactive sign-in |
| OAuth and env-seeded credential pool entries | interactive, or re-created by Hermes from their source |
| Deleting a custom skill | Hermes has no route that deletes a locally created skill |
| Plugin inspection (sha and capability hash) | no HTTP route; copy both from the review in Hermes |
| Auxiliary `reasoning_effort` on a model assignment | not built |
| Backend-declared delegation route keys | shapes are defined by each backend plugin |

## Deliberately outside a Terraform provider

Sessions and chat, audio, file browsing (`/api/fs`, `/api/files` beyond the
two content resources), Git review, analytics, backup and transfer, Hermes
Cloud machines, local model downloads, pairing and onboarding flows, gateway
start/stop/restart, and interface preferences. These are runtime actions or
per-user state, not declarative configuration.
