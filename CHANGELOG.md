# Changelog

All notable changes to this provider are documented here.

## [Unreleased]

- Add `script`, `no_agent` and `reasoning_effort` to `hermes_cron_job`. `script`
  is the file name of a script already on the Hermes host. A job now needs a
  `prompt`, a `skills` entry or a `script`.
- Add the authenticated Hermes dashboard client with session handling,
  bounded responses, and redacted errors.
- Add `hermes_model_assignment`, `hermes_custom_provider`, `hermes_profile`,
  `hermes_mcp_server`, `hermes_messaging_platform`, `hermes_cron_job`,
  `hermes_skill`, `hermes_skill_installation`, `hermes_toolset`, and
  `hermes_plugin` resources.
- Add `hermes_status` and `hermes_model_options` data sources.
- Add `hermes_profile_soul`, `hermes_custom_skill`, `hermes_skill_file`, and
  `hermes_team_file` resources for SOUL.md, custom skills, vendored skill files,
  and shared team files.
- Publish under `registry.terraform.io/secewicz/hermes`.
- Add `timezone`, `grace_minutes`, `catch_up`, and `wrap_response` to
  `hermes_cron_job` (Hermes 1.0).
- Add the `hermes_webhook` resource.
- Add `capability_consent_sha` and `capability_consent_hash` to `hermes_plugin`.
- Add `hermes_env_var`, `hermes_credential`, and `hermes_hook`. Secret values
  are read from environment variables and are never stored in state.
- Add `hermes_memory_provider`, `hermes_terminal_backend`, and `hermes_curator`.
- Add `hermes_delegation_routing` and `hermes_model_moa`.
- Add `hermes_gateway_connection`, `hermes_update_channel`,
  `hermes_plugin_auto_update`, and `hermes_shared_metrics_consent`.
- Add `tools_include` and `tools_exclude` to `hermes_mcp_server`, `locked` to
  `hermes_skill`, `model` and `model_provider` to `hermes_profile`,
  `backend_provider` and `model` to `hermes_toolset`, and `inspected_sha` to
  `hermes_plugin`.
- Add `hermes_memory_provider_config`. Secrets are read from environment
  variables and are never stored in state.
- Fix catalog plugin installs, which omitted the `identifier` field Hermes
  requires.
- Add `mirror_credentials` and `share_auth` to `hermes_profile`, and
  `request_overrides_json` and `fallback_providers_json` to the model routes of
  `hermes_delegation_routing`.
- Add `data_dir` to the provider (`HERMES_DATA_DIR`) so `hermes_team_file` and
  `hermes_skill_file` work on installs not under `/opt/data`; add import to both;
  add `script` and `deliver_chat_id` to `hermes_webhook`.
- Fix `hermes_cron_job` for a prompt with leading or trailing whitespace, such as a
  YAML block scalar. Hermes stores the trimmed text, so the apply failed with an
  inconsistent result and every later plan showed the same change. The configured
  prompt is now kept when it differs from the stored one only by surrounding
  whitespace.
- Fix the import of `hermes_custom_skill`: the category is now read back from
  Hermes, so an imported skill plans no change instead of a replacement. An unset
  `category` takes the value Hermes reports.
- Fix `hermes_model_assignment` when `scope` is not set. The request now sends
  `main`, which Hermes 1.1 requires (an empty scope was refused with HTTP 400),
  and `scope` is optional and computed, so recording `main` is no longer an
  inconsistent result after apply.
