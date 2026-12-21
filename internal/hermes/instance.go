package hermes

import (
	"context"
	"net/http"
	"net/url"
)

// GatewayConnection is the public view Hermes returns for one saved gateway
// connection. Token and header values never leave Hermes.
type GatewayConnection struct {
	ID          string   `json:"id"`
	Kind        string   `json:"kind"`
	Label       string   `json:"label"`
	URL         string   `json:"url"`
	AuthMode    string   `json:"authMode"`
	TokenSet    bool     `json:"tokenSet"`
	HeaderNames []string `json:"headerNames"`
}

// GatewayConnectionRegistry is the public view of the machine's saved
// gateway list.
type GatewayConnectionRegistry struct {
	Primary     string              `json:"primary"`
	Connections []GatewayConnection `json:"connections"`
}

// GatewayConnectionRequest is the save payload of a remote gateway
// connection. A header missing from Headers is cleared on an edit.
type GatewayConnectionRequest struct {
	ID       string            `json:"id,omitempty"`
	Kind     string            `json:"kind"`
	Label    string            `json:"label"`
	URL      string            `json:"url"`
	AuthMode string            `json:"authMode"`
	Token    string            `json:"token"`
	Headers  map[string]string `json:"headers"`
}

// ListGatewayConnections returns the machine's saved gateway connections.
func (c *Client) ListGatewayConnections(ctx context.Context) (GatewayConnectionRegistry, error) {
	var result GatewayConnectionRegistry
	if err := c.requestJSON(ctx, http.MethodGet, "/api/gateway-connections", "", nil, &result); err != nil {
		return GatewayConnectionRegistry{}, err
	}
	return result, nil
}

// SaveGatewayConnection creates a connection, or edits the one whose id the
// request names, and returns it with the registry after the save.
func (c *Client) SaveGatewayConnection(ctx context.Context, request GatewayConnectionRequest) (GatewayConnection, GatewayConnectionRegistry, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	if request.Headers == nil {
		request.Headers = map[string]string{}
	}
	var result struct {
		Connection GatewayConnection         `json:"connection"`
		Registry   GatewayConnectionRegistry `json:"registry"`
	}
	if err := c.requestJSON(ctx, http.MethodPost, "/api/gateway-connections", "", request, &result); err != nil {
		return GatewayConnection{}, GatewayConnectionRegistry{}, err
	}
	return result.Connection, result.Registry, nil
}

// SetPrimaryGatewayConnection makes one saved connection the primary one.
func (c *Client) SetPrimaryGatewayConnection(ctx context.Context, id string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	return c.requestJSON(ctx, http.MethodPost, "/api/gateway-connections/"+url.PathEscape(id)+"/primary", "", nil, nil)
}

// DeleteGatewayConnection removes one saved connection.
func (c *Client) DeleteGatewayConnection(ctx context.Context, id string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	return c.requestJSON(ctx, http.MethodDelete, "/api/gateway-connections/"+url.PathEscape(id), "", nil, nil)
}

// UpdateCheck is the part of Hermes' update check this provider reads.
type UpdateCheck struct {
	Channel           string `json:"channel"`
	ChannelSelectable bool   `json:"channel_selectable"`
}

// GetUpdateCheck reads the update check without forcing a refresh and
// without applying anything.
func (c *Client) GetUpdateCheck(ctx context.Context) (UpdateCheck, error) {
	var result UpdateCheck
	if err := c.requestJSON(ctx, http.MethodGet, "/api/hermes/update/check", "", nil, &result); err != nil {
		return UpdateCheck{}, err
	}
	return result, nil
}

// SetUpdateChannel persists the update channel and returns the fresh check
// Hermes answers with. It never starts an update.
func (c *Client) SetUpdateChannel(ctx context.Context, channel string) (UpdateCheck, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Channel string `json:"channel"`
	}{Channel: channel}
	var result UpdateCheck
	if err := c.requestJSON(ctx, http.MethodPost, "/api/hermes/update/channel", "", body, &result); err != nil {
		return UpdateCheck{}, err
	}
	return result, nil
}

// PluginAutoUpdate is the plugin auto-update switch of the dashboard profile.
type PluginAutoUpdate struct {
	AutoApply  bool `json:"auto_apply"`
	CheckHours any  `json:"check_hours"`
}

// GetPluginAutoUpdate reads the plugin auto-update switch.
func (c *Client) GetPluginAutoUpdate(ctx context.Context) (PluginAutoUpdate, error) {
	var result PluginAutoUpdate
	if err := c.requestJSON(ctx, http.MethodGet, "/api/dashboard/plugins/auto-update", "", nil, &result); err != nil {
		return PluginAutoUpdate{}, err
	}
	return result, nil
}

// SetPluginAutoUpdate writes the plugin auto-update switch.
func (c *Client) SetPluginAutoUpdate(ctx context.Context, enabled bool) (PluginAutoUpdate, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Enabled bool `json:"enabled"`
	}{Enabled: enabled}
	var result PluginAutoUpdate
	if err := c.requestJSON(ctx, http.MethodPut, "/api/dashboard/plugins/auto-update", "", body, &result); err != nil {
		return PluginAutoUpdate{}, err
	}
	return result, nil
}

// SharedMetricsConsent is one profile's shared-metrics answer.
type SharedMetricsConsent struct {
	Enabled bool `json:"enabled"`
	Send    bool `json:"send"`
	Decided bool `json:"decided"`
	Managed bool `json:"managed"`
}

// GetSharedMetricsConsent reads the shared-metrics answer of a profile.
func (c *Client) GetSharedMetricsConsent(ctx context.Context, profile string) (SharedMetricsConsent, error) {
	var result SharedMetricsConsent
	if err := c.requestJSON(ctx, http.MethodGet, "/api/shared-metrics/consent", profileQuery(profile), nil, &result); err != nil {
		return SharedMetricsConsent{}, err
	}
	return result, nil
}

// PutSharedMetricsConsent records the shared-metrics answer of a profile.
func (c *Client) PutSharedMetricsConsent(ctx context.Context, profile string, enabled, send bool) (SharedMetricsConsent, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Enabled bool `json:"enabled"`
		Send    bool `json:"send"`
	}{Enabled: enabled, Send: send}
	var result SharedMetricsConsent
	if err := c.requestJSON(ctx, http.MethodPut, "/api/shared-metrics/consent", profileQuery(profile), body, &result); err != nil {
		return SharedMetricsConsent{}, err
	}
	return result, nil
}
