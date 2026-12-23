resource "hermes_cron_job" "task_check" {
  profile  = "default"
  name     = "task-check"
  prompt   = "Review my outstanding tasks and summarize the next actions."
  schedule = "every 1h"
  deliver  = "local"
  timezone = "Europe/Warsaw"
}

# A job that runs a script already on the host, with no model call.
resource "hermes_cron_job" "health_sweep" {
  profile  = "default"
  name     = "health-sweep"
  script   = "health-sweep.py"
  no_agent = true
  schedule = "*/15 * * * *"
  deliver  = "local"
}
