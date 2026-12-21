package hermes

import (
	"context"
	"net/http"
	"net/url"
	"strings"
)

// Toolset is a built-in, configurable Hermes capability group. Toolsets are
// toggles rather than independently created remote objects.
type Toolset struct {
	Name          string   `json:"name"`
	Label         string   `json:"label"`
	Description   string   `json:"description"`
	Platform      string   `json:"platform"`
	PlatformLabel string   `json:"platform_label"`
	Enabled       bool     `json:"enabled"`
	Available     bool     `json:"available"`
	Configured    bool     `json:"configured"`
	Tools         []string `json:"tools"`
}

// ToolsetToggleResult is the response from Hermes after changing a toolset.
// Enabling some toolsets may start an asynchronous post-setup operation.
type ToolsetToggleResult struct {
	OK               bool    `json:"ok"`
	Name             string  `json:"name"`
	Platform         string  `json:"platform"`
	Enabled          bool    `json:"enabled"`
	PostSetupStarted *string `json:"post_setup_started"`
}

type toolsetToggleRequest struct {
	Enabled bool   `json:"enabled"`
	Profile string `json:"profile,omitempty"`
}

// ListToolsets returns Hermes' built-in configurable toolsets for a profile.
func (c *Client) ListToolsets(ctx context.Context, profile string) ([]Toolset, error) {
	var result []Toolset
	if err := c.requestJSON(ctx, http.MethodGet, "/api/tools/toolsets", profileQuery(profile), nil, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// SetToolsetEnabled changes only a built-in toolset toggle. Hermes may start
// a post-setup action as a side effect when enabling a capability; that action
// is surfaced to state but is not silently polled or retried here.
func (c *Client) SetToolsetEnabled(ctx context.Context, profile, name string, enabled bool) (ToolsetToggleResult, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	var result ToolsetToggleResult
	body := toolsetToggleRequest{Enabled: enabled, Profile: profile}
	path := "/api/tools/toolsets/" + url.PathEscape(name)
	if err := c.requestJSON(ctx, http.MethodPut, path, profileQuery(profile), body, &result); err != nil {
		return ToolsetToggleResult{}, err
	}
	return result, nil
}

// ToolsetConfig is the part of Hermes' provider matrix this provider reads:
// whether the toolset has selectable providers and which one is active. Key
// status and environment-variable rows in the same response are ignored.
type ToolsetConfig struct {
	HasCategory    bool    `json:"has_category"`
	ActiveProvider *string `json:"active_provider"`
}

// ToolsetModels is the model catalog state of a toolset backend. Only the
// image_gen and video_gen toolsets have one.
type ToolsetModels struct {
	HasModels bool    `json:"has_models"`
	Provider  *string `json:"provider"`
	Current   *string `json:"current"`
}

// ToolsetProviderResult is Hermes' answer to a provider selection. When the
// chosen row is a managed Nous row without Portal entitlement, Hermes still
// writes the selection but reports that it will not activate.
type ToolsetProviderResult struct {
	OK            bool   `json:"ok"`
	NeedsNousAuth bool   `json:"needs_nous_auth"`
	Feature       string `json:"feature"`
}

// GetToolsetConfig reads the provider matrix summary of one toolset.
func (c *Client) GetToolsetConfig(ctx context.Context, profile, name string) (ToolsetConfig, error) {
	var result ToolsetConfig
	path := "/api/tools/toolsets/" + url.PathEscape(name) + "/config"
	if err := c.requestJSON(ctx, http.MethodGet, path, profileQuery(profile), nil, &result); err != nil {
		return ToolsetConfig{}, err
	}
	return result, nil
}

// GetToolsetModels reads the model catalog state of one toolset. An empty
// provider asks about the active provider.
func (c *Client) GetToolsetModels(ctx context.Context, profile, name, provider string) (ToolsetModels, error) {
	query := url.Values{}
	if strings.TrimSpace(profile) != "" {
		query.Set("profile", profile)
	}
	if strings.TrimSpace(provider) != "" {
		query.Set("provider", provider)
	}
	var result ToolsetModels
	path := "/api/tools/toolsets/" + url.PathEscape(name) + "/models"
	if err := c.requestJSON(ctx, http.MethodGet, path, query.Encode(), nil, &result); err != nil {
		return ToolsetModels{}, err
	}
	return result, nil
}

// SetToolsetProvider selects the provider of a toolset. Hermes only writes
// configuration keys for this route: credentials and post-setup actions are
// separate routes that this client never calls.
func (c *Client) SetToolsetProvider(ctx context.Context, profile, name, provider string) (ToolsetProviderResult, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Provider string `json:"provider"`
		Profile  string `json:"profile,omitempty"`
	}{Provider: provider, Profile: profile}
	var result ToolsetProviderResult
	path := "/api/tools/toolsets/" + url.PathEscape(name) + "/provider"
	if err := c.requestJSON(ctx, http.MethodPut, path, profileQuery(profile), body, &result); err != nil {
		return ToolsetProviderResult{}, err
	}
	return result, nil
}

// SetToolsetModel selects the backend model of an image_gen or video_gen
// toolset. An empty provider targets the active provider.
func (c *Client) SetToolsetModel(ctx context.Context, profile, name, provider, model string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Model    string `json:"model"`
		Provider string `json:"provider,omitempty"`
		Profile  string `json:"profile,omitempty"`
	}{Model: model, Provider: provider, Profile: profile}
	path := "/api/tools/toolsets/" + url.PathEscape(name) + "/model"
	return c.requestJSON(ctx, http.MethodPut, path, profileQuery(profile), body, nil)
}
