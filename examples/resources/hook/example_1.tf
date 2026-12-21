# This runs a command on the Hermes host before every matching tool call.
# approve = true lets it run without any further prompt: review the command.
resource "hermes_hook" "audit_terminal" {
  profile = "assistant"
  event   = "pre_tool_call"
  command = "/opt/hermes/hooks/audit-terminal.sh"
  matcher = "terminal"
  timeout = 20
  approve = true
}
