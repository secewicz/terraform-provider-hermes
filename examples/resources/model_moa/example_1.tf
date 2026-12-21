resource "hermes_model_moa" "assistant" {
  profile        = "assistant"
  default_preset = "review"
  active_preset  = "review"

  presets = {
    review = {
      reference_models = [
        { provider = "openai-codex", model = "gpt-6.1-sol" },
        { provider = "openrouter", model = "deepseek/deepseek-v4-pro" },
      ]
      aggregator = {
        provider         = "openrouter"
        model            = "anthropic/claude-opus-4.8"
        reasoning_effort = "high"
      }
      reference_temperature = 0.7
      reference_timeout     = 300
      fanout                = "user_turn"
    }
  }
}
