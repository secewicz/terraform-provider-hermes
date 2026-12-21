# The secret is read from the environment of the Terraform process, for example
# `export HERMES_HONCHO_KEY=...`. It never enters the configuration or state.
resource "hermes_memory_provider_config" "honcho" {
  profile       = "assistant"
  provider_name = "honcho"

  values = {
    base_url = "https://honcho.example.com"
    enabled  = "true"
  }

  secret_env = {
    api_key = "HERMES_HONCHO_KEY"
  }

  value_version = "2026-12"
}
