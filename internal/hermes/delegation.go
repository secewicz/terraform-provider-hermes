package hermes

import (
	"context"
	"encoding/json"
	"net/http"
)

// DelegationRoute is one named model route of the model_map delegation
// backend. Only the keys this provider manages are modelled; Hermes keeps
// others (profile) that a write replaces. RequestOverrides (a JSON object)
// and FallbackProviders (a JSON array) are carried as raw JSON. APIKey is sent
// on write; on read Hermes returns a redacted preview that callers must
// ignore.
type DelegationRoute struct {
	Name              string          `json:"name"`
	Description       string          `json:"description,omitempty"`
	Provider          string          `json:"provider,omitempty"`
	Model             string          `json:"model,omitempty"`
	BaseURL           string          `json:"base_url,omitempty"`
	APIMode           string          `json:"api_mode,omitempty"`
	APIKey            string          `json:"api_key,omitempty"`
	ReasoningEffort   string          `json:"reasoning_effort,omitempty"`
	ServiceTier       string          `json:"service_tier,omitempty"`
	Label             string          `json:"label,omitempty"`
	Instructions      string          `json:"instructions,omitempty"`
	Toolsets          []string        `json:"toolsets,omitempty"`
	RequestOverrides  json.RawMessage `json:"request_overrides,omitempty"`
	FallbackProviders json.RawMessage `json:"fallback_providers,omitempty"`
}

// DelegationProfileRoute is one Hermes profile a subagent may run as.
type DelegationProfileRoute struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
}

// DelegationModelMap is the delegation.backends.model_map block.
type DelegationModelMap struct {
	Options []DelegationRoute `json:"options"`
	Default *string           `json:"default"`
}

// DelegationProfileRoutes is the delegation.backends.profile_routes block.
type DelegationProfileRoutes struct {
	Profiles []DelegationProfileRoute `json:"profiles"`
	Default  *string                  `json:"default"`
}

// DelegationRouting is the answer of GET /api/delegation/routing.
type DelegationRouting struct {
	Configured    string                  `json:"configured"`
	BlockedReason *string                 `json:"blocked_reason"`
	ModelMap      DelegationModelMap      `json:"model_map"`
	ProfileRoutes DelegationProfileRoutes `json:"profile_routes"`
}

// GetDelegationRouting reads the profile's delegation backend and route blocks.
func (c *Client) GetDelegationRouting(ctx context.Context, profile string) (DelegationRouting, error) {
	var result DelegationRouting
	if err := c.requestJSON(ctx, http.MethodGet, "/api/delegation/routing", profileQuery(profile), nil, &result); err != nil {
		return DelegationRouting{}, err
	}
	return result, nil
}

// SelectDelegationBackend sets delegation.backend. Hermes refuses a backend
// that cannot run for the profile.
func (c *Client) SelectDelegationBackend(ctx context.Context, profile, backend string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Backend string `json:"backend"`
	}{Backend: backend}
	return c.requestJSON(ctx, http.MethodPut, "/api/delegation/backend", profileQuery(profile), body, nil)
}

// PutDelegationModelMap replaces the whole model_map block.
func (c *Client) PutDelegationModelMap(ctx context.Context, profile string, options []DelegationRoute, defaultRoute string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	if options == nil {
		options = []DelegationRoute{}
	}
	body := struct {
		Options []DelegationRoute `json:"options"`
		Default string            `json:"default,omitempty"`
	}{Options: options, Default: defaultRoute}
	return c.requestJSON(ctx, http.MethodPut, "/api/delegation/backends/model_map", profileQuery(profile), body, nil)
}

// PutDelegationProfileRoutes replaces the whole profile_routes block.
func (c *Client) PutDelegationProfileRoutes(ctx context.Context, profile string, profiles []DelegationProfileRoute, defaultProfile string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	if profiles == nil {
		profiles = []DelegationProfileRoute{}
	}
	body := struct {
		Profiles []DelegationProfileRoute `json:"profiles"`
		Default  string                   `json:"default,omitempty"`
	}{Profiles: profiles, Default: defaultProfile}
	return c.requestJSON(ctx, http.MethodPut, "/api/delegation/backends/profile_routes", profileQuery(profile), body, nil)
}
