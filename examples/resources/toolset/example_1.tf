resource "hermes_toolset" "web" {
  profile = "default"
  name    = "web"
  enabled = true
}

# Select the backend of an image generation toolset. Credentials for the
# provider are not managed here and Hermes' post-setup action is never run.
resource "hermes_toolset" "image_gen" {
  profile          = "default"
  name             = "image_gen"
  enabled          = true
  backend_provider = "fal"
  model            = "flux-pro"
}
