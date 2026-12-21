package toolset

import (
	"context"

	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

type toolsetClient interface {
	ListToolsets(context.Context, string) ([]hermes.Toolset, error)
	SetToolsetEnabled(context.Context, string, string, bool) (hermes.ToolsetToggleResult, error)
	GetToolsetConfig(context.Context, string, string) (hermes.ToolsetConfig, error)
	GetToolsetModels(context.Context, string, string, string) (hermes.ToolsetModels, error)
	SetToolsetProvider(context.Context, string, string, string) (hermes.ToolsetProviderResult, error)
	SetToolsetModel(context.Context, string, string, string, string) error
}
