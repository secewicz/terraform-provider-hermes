resource "hermes_skill_file" "review_skill" {
  profile = "assistant"
  path    = "my-team/code-review/SKILL.md"
  content = file("${path.module}/skills/code-review/SKILL.md")
}

resource "hermes_skill_file" "review_checklist" {
  profile = "assistant"
  path    = "my-team/code-review/references/checklist.md"
  content = file("${path.module}/skills/code-review/references/checklist.md")
}
