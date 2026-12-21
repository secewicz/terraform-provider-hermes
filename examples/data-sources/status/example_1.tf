data "hermes_status" "current" {}

# Fail the plan early when the dashboard is not healthy.
check "hermes_is_up" {
  assert {
    condition     = data.hermes_status.current.gateway_running
    error_message = "The Hermes gateway is not running."
  }
}

output "hermes_version" {
  value = data.hermes_status.current.version
}
