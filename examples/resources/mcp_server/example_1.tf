resource "hermes_mcp_server" "docs" {
  profile = "default"
  name    = "docs"
  url     = "https://docs-mcp.example.com/mcp"
}

# For an adapter protected by a bearer token, inject TICKETS_MCP_TOKEN into
# the provider process through your runner's secret boundary. The token itself
# is never placed in this configuration or Terraform/OpenTofu state.
resource "hermes_mcp_server" "tickets" {
  profile          = "default"
  name             = "tickets"
  url              = "https://tickets-mcp.example.com/mcp"
  auth             = "header"
  bearer_token_env = "TICKETS_MCP_TOKEN"
}

# Expose only the tools you name. Use tools_exclude instead to hide some; the
# two cannot be combined.
resource "hermes_mcp_server" "search_only" {
  profile       = "default"
  name          = "search-only"
  url           = "https://search-mcp.example.com/mcp"
  tools_include = ["search", "fetch"]
}
