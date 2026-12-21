package hermes

import (
	"context"
	"net/http"
)

// Hook is one configured shell hook with its consent status.
type Hook struct {
	Event      string  `json:"event"`
	Matcher    *string `json:"matcher"`
	Command    string  `json:"command"`
	Timeout    int     `json:"timeout"`
	Allowed    bool    `json:"allowed"`
	ApprovedAt *string `json:"approved_at"`
	Executable bool    `json:"executable"`
}

// HookRequest is accepted by Hermes' hook create route.
type HookRequest struct {
	Event   string `json:"event"`
	Command string `json:"command"`
	Matcher string `json:"matcher,omitempty"`
	Timeout *int   `json:"timeout,omitempty"`
	Approve bool   `json:"approve"`
}

// HookCreated is Hermes' answer to a create: Approved is false when the
// consent record could not be written even though the hook itself was.
type HookCreated struct {
	Approved bool `json:"approved"`
}

// ListHooks returns the profile's configured shell hooks and the event names
// Hermes accepts.
func (c *Client) ListHooks(ctx context.Context, profile string) (hooks []Hook, validEvents []string, err error) {
	var result struct {
		Hooks       []Hook   `json:"hooks"`
		ValidEvents []string `json:"valid_events"`
	}
	if err := c.requestJSON(ctx, http.MethodGet, "/api/ops/hooks", profileQuery(profile), nil, &result); err != nil {
		return nil, nil, err
	}
	return result.Hooks, result.ValidEvents, nil
}

// CreateHook appends a shell hook to the profile's configuration. Hermes does
// not deduplicate: posting the same event and command twice writes two entries.
func (c *Client) CreateHook(ctx context.Context, profile string, request HookRequest) (HookCreated, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	var result HookCreated
	if err := c.requestJSON(ctx, http.MethodPost, "/api/ops/hooks", profileQuery(profile), request, &result); err != nil {
		return HookCreated{}, err
	}
	return result, nil
}

// DeleteHook removes every hook of the event that runs the command and
// revokes the command's consent record.
func (c *Client) DeleteHook(ctx context.Context, profile, event, command string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Event   string `json:"event"`
		Command string `json:"command"`
	}{Event: event, Command: command}
	return c.requestJSON(ctx, http.MethodDelete, "/api/ops/hooks", profileQuery(profile), body, nil)
}
