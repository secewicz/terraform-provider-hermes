resource "hermes_custom_skill" "release_notes" {
  profile  = "assistant"
  name     = "release-notes"
  category = "writing"
  content  = <<-EOT
    ---
    name: release-notes
    description: Draft release notes from merged pull requests.
    ---

    Group the changes by area and lead with what users will notice.
  EOT
}
