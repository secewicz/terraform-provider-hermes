# Two keys for one provider: Hermes rotates between the pool entries.
resource "hermes_credential" "openrouter_primary" {
  profile     = "assistant"
  provider_id = "openrouter"
  label       = "terraform-primary"
  api_key_env = "HERMES_OPENROUTER_PRIMARY_KEY"
}

resource "hermes_credential" "openrouter_backup" {
  profile       = "assistant"
  provider_id   = "openrouter"
  label         = "terraform-backup"
  api_key_env   = "HERMES_OPENROUTER_BACKUP_KEY"
  value_version = "1"
}
