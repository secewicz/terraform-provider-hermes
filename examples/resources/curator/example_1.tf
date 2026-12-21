resource "hermes_curator" "assistant" {
  profile = "assistant"
  paused  = true
}

output "assistant_curator_interval_hours" {
  value = hermes_curator.assistant.interval_hours
}
