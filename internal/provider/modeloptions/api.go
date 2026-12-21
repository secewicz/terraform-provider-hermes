package modeloptions

import (
	"context"

	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

type modelOptionsClient interface {
	GetModelOptions(context.Context, string, bool, bool, bool) (hermes.ModelOptions, error)
}
