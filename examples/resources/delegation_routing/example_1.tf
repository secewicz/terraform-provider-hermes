resource "hermes_delegation_routing" "assistant" {
  profile = "assistant"
  backend = "model_map"

  model_map = {
    default = "quick"
    options = [
      {
        name        = "quick"
        description = "Fast, cheap answers for lookups and summaries."
        provider    = "openrouter"
        model       = "deepseek/deepseek-v4-pro"
        api_key_env = "HERMES_ROUTE_QUICK_API_KEY"
      },
      {
        name                   = "deep"
        description            = "Slow, careful reasoning for hard problems."
        provider               = "openrouter"
        model                  = "anthropic/claude-opus-4.8"
        reasoning_effort       = "high"
        toolsets               = ["web", "files"]
        request_overrides_json = jsonencode({ temperature = 0.2 })
        fallback_providers_json = jsonencode([
          { provider = "openrouter", model = "anthropic/claude-sonnet-5-5" },
        ])
      },
    ]
  }
}
