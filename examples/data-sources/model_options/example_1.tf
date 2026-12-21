data "hermes_model_options" "all" {
  profile = "default"
}

# Use the listing to choose a provider and model for a profile.
output "current_model" {
  value = "${data.hermes_model_options.all.current_provider}/${data.hermes_model_options.all.current_model}"
}

output "provider_slugs" {
  value = [for provider in data.hermes_model_options.all.providers : provider.slug]
}
