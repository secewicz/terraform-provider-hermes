resource "hermes_profile" "assistant" {
  name        = "assistant"
  description = "Household assistant for scheduling and reminders"
}

# Clone another profile and pin its main model. Take the provider and model
# values from the hermes_model_options data source.
resource "hermes_profile" "researcher" {
  name           = "researcher"
  description    = "Reads and summarizes long documents"
  clone_from     = hermes_profile.assistant.name
  model_provider = "anthropic"
  model          = "claude-sonnet-5-5"
}
