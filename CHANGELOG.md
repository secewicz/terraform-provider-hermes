# Changelog

All notable changes to this provider are documented here.

## [Unreleased]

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
