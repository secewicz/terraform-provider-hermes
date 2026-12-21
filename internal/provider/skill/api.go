package skill

import (
	"context"

	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

type skillClient interface {
	ListSkills(context.Context, string) ([]hermes.Skill, error)
	SetSkillEnabled(context.Context, string, string, bool) error
	SetSkillLocked(context.Context, string, string, bool) error
}
