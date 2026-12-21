resource "hermes_plugin" "reviewed" {
  # Replace this placeholder with a curated catalog name or a reviewed
  # owner/repository source before applying.
  identifier = "owner/repository"
  ref        = "0123456789012345678901234567890123456789"
  enabled    = false
}

# A curated catalog entry, held to the commit that was reviewed: Hermes refuses
# the install if the catalog has been re-pinned since.
resource "hermes_plugin" "catalog" {
  catalog_name  = "calendar"
  inspected_sha = "0123456789abcdef0123456789abcdef01234567"
}
