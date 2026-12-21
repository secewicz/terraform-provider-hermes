resource "hermes_skill" "morning_brief" {
  profile = "default"
  name    = "morning-brief"
  enabled = true
}

# Keep the agent from editing a skill you maintain by hand.
resource "hermes_skill" "house_rules" {
  profile = "default"
  name    = "house-rules"
  enabled = true
  locked  = true
}
