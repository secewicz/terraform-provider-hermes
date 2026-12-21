# The value is read from the environment of the Terraform process, for example
# `export HERMES_OPENROUTER_KEY=...`. It never enters the configuration or state.
resource "hermes_env_var" "openrouter" {
  profile       = "assistant"
  key           = "OPENROUTER_API_KEY"
  value_env     = "HERMES_OPENROUTER_KEY"
  value_version = "2026-12"
}
