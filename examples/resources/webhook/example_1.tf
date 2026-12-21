resource "hermes_webhook" "deploys" {
  profile     = "assistant"
  name        = "deploys"
  description = "Deploy events from the build system"
  events      = ["deployment", "release"]
  prompt      = "Summarize what was deployed and flag anything that failed."
  deliver     = "telegram"
  signature   = "github"
  secret_env  = "HERMES_WEBHOOK_DEPLOYS_SECRET"
}

output "deploys_webhook_url" {
  value = hermes_webhook.deploys.url
}
