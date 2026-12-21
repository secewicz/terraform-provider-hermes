# secewicz fork

Upstream: https://github.com/stevenhansel/terraform-provider-hermes (MPL-2.0), base commit `7f89c64`.

Changes on top of upstream:

- `hermes_profile_soul`, `hermes_custom_skill`, `hermes_skill_file` and `hermes_team_file`
  (`internal/provider/content`, `internal/hermes/content.go`).

The provider address in `main.go` is still upstream's. Do not `terraform init` this build against the
public registry; use a dev override or a filesystem mirror.
