resource "hermes_terminal_backend" "assistant" {
  profile = "assistant"
  backend = "docker"
}

output "assistant_terminal_status" {
  value = hermes_terminal_backend.assistant.status
}
