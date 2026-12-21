resource "hermes_team_file" "review_policy" {
  path    = "policies/code-review.md"
  content = file("${path.module}/team/policies/code-review.md")
}
