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

## Fields and routes on managed surfaces that the provider does not expose

"New" marks what Hermes added after `v0.21.6`; the rest already existed.

| Resource | Hermes surface | Provider |
| --- | --- | --- |
| `hermes_cron_job` | New: `timezone`, `grace_minutes`, `catch_up`, `wrap_response` | not exposed |
| `hermes_profile` | New: `soul`, `mirror_credentials`, `share_auth` on create. Existing: `PUT /api/profiles/{name}/description`, `PUT /api/profiles/{name}/model` | not exposed (`hermes_profile_soul` covers SOUL.md) |
| `hermes_mcp_server` | New: `PUT /api/mcp/servers/{name}/tools` (`include`, `exclude`) | not exposed |
| `hermes_skill` | New: `PUT /api/skills/lock` | not exposed |
| `hermes_toolset` | Existing: `PUT .../provider`, `.../model`, `.../env`, `GET .../config` | toggle only |
| `hermes_plugin` | New: `inspected_sha`, `capability_consent` on install; plugin auto-update | not exposed |

## Configuration surfaces with no resource

| Hermes routes | Possible resource | Note |
| --- | --- | --- |
| `/api/webhooks`, `/api/webhooks/{name}`, `.../enabled` | `hermes_webhook` | full create/read/delete |
| `/api/env` | `hermes_env_var` | values are secrets; needs the `env_from` pattern used by messaging |
| `/api/memory/provider`, `/api/memory/providers/{name}/config` | `hermes_memory_provider` | |
| `/api/delegation/backend`, `.../model_map`, `.../profile_routes` | `hermes_delegation_routing` | new in 1.0 |
| `/api/model/moa`, `/api/model/auxiliary` | `hermes_model_moa` | singleton setting |
| `/api/tools/terminal/backend` | `hermes_terminal_backend` | singleton setting |
| `/api/curator/paused` | `hermes_curator` | singleton setting |
| `/api/ops/hooks` | `hermes_hook` | shell hooks: a code-execution boundary |
| `/api/credentials/pool` | `hermes_credential` | secrets |
| `/api/mcp/catalog/install`, `/api/messaging/catalog/{name}/install` | catalog installs | |
| `/api/gateway-connections` | `hermes_gateway_connection` | includes SSH and OAuth flows |
| `/api/hermes/update/channel`, `/api/dashboard/plugins/auto-update`, `/api/shared-metrics/consent` | instance settings | |

## Deliberately outside a Terraform provider

Sessions and chat, audio, file browsing (`/api/fs`, `/api/files` beyond the
two content resources), Git review, analytics, backup and transfer, Hermes
Cloud machines, local model downloads, pairing and onboarding flows, gateway
start/stop/restart, and interface preferences. These are runtime actions or
per-user state, not declarative configuration.
