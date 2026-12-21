package hermes

import (
	"context"
	"net/http"
)

// GetMemoryProvider returns the external memory provider the profile uses.
// An empty name means the built-in memory store.
func (c *Client) GetMemoryProvider(ctx context.Context, profile string) (string, error) {
	var result struct {
		Active string `json:"active"`
	}
	if err := c.requestJSON(ctx, http.MethodGet, "/api/memory", profileQuery(profile), nil, &result); err != nil {
		return "", err
	}
	return result.Active, nil
}

// SetMemoryProvider selects the memory provider. Hermes refuses a provider
// that is unknown or not ready.
func (c *Client) SetMemoryProvider(ctx context.Context, profile, provider string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Provider string `json:"provider"`
	}{Provider: provider}
	return c.requestJSON(ctx, http.MethodPut, "/api/memory/provider", profileQuery(profile), body, nil)
}

// TerminalBackend is the health report for the active terminal backend.
type TerminalBackend struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail"`
	Active bool   `json:"active"`
}

// GetTerminalBackend returns the name of the active terminal backend with the
// health probe Hermes ran for it.
func (c *Client) GetTerminalBackend(ctx context.Context, profile string) (TerminalBackend, error) {
	var result struct {
		Active   string            `json:"active"`
		Backends []TerminalBackend `json:"backends"`
	}
	if err := c.requestJSON(ctx, http.MethodGet, "/api/tools/terminal/backends", profileQuery(profile), nil, &result); err != nil {
		return TerminalBackend{}, err
	}
	for _, backend := range result.Backends {
		if backend.Name == result.Active {
			backend.Active = true
			return backend, nil
		}
	}
	return TerminalBackend{Name: result.Active, Active: true}, nil
}

// SetTerminalBackend selects the terminal backend. A backend that still needs
// setup is accepted; its status reports that.
func (c *Client) SetTerminalBackend(ctx context.Context, profile, backend string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Backend string `json:"backend"`
	}{Backend: backend}
	return c.requestJSON(ctx, http.MethodPut, "/api/tools/terminal/backend", profileQuery(profile), body, nil)
}

// Curator is the status Hermes reports for the background skill curator.
// Hermes reports a setting it cannot read as null.
type Curator struct {
	Enabled          bool     `json:"enabled"`
	Paused           bool     `json:"paused"`
	IntervalHours    *float64 `json:"interval_hours"`
	LastRunAt        *string  `json:"last_run_at"`
	MinIdleHours     *float64 `json:"min_idle_hours"`
	StaleAfterDays   *float64 `json:"stale_after_days"`
	ArchiveAfterDays *float64 `json:"archive_after_days"`
}

// GetCurator returns the curator status of one profile.
func (c *Client) GetCurator(ctx context.Context, profile string) (Curator, error) {
	var result Curator
	if err := c.requestJSON(ctx, http.MethodGet, "/api/curator", profileQuery(profile), nil, &result); err != nil {
		return Curator{}, err
	}
	return result, nil
}

// SetCuratorPaused pauses or resumes the curator. It never starts a run.
func (c *Client) SetCuratorPaused(ctx context.Context, profile string, paused bool) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Paused bool `json:"paused"`
	}{Paused: paused}
	return c.requestJSON(ctx, http.MethodPut, "/api/curator/paused", profileQuery(profile), body, nil)
}
