resource "hermes_gateway_connection" "homelab" {
  label     = "Homelab"
  url       = "https://hermes.home.example.com"
  token_env = "HERMES_HOMELAB_GATEWAY_TOKEN"

  header_env = {
    "X-Forwarded-Org" = "HERMES_HOMELAB_ORG_HEADER"
  }

  primary = true
}
