package hermes

import (
	"context"
	"net/http"
	"net/url"
)

// Webhook is the redacted summary Hermes returns for one webhook
// subscription. The HMAC secret is never part of it.
type Webhook struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Events      []string `json:"events"`
	Deliver     string   `json:"deliver"`
	DeliverOnly bool     `json:"deliver_only"`
	Prompt      string   `json:"prompt"`
	Script      string   `json:"script"`
	Skills      []string `json:"skills"`
	URL         string   `json:"url"`
	Signature   any      `json:"signature"`
	Enabled     bool     `json:"enabled"`
}

// SignatureText returns the pinned signature scheme. Hermes can hold a
// non-string value for routes written by older versions; those read as unset.
func (w Webhook) SignatureText() string {
	text, _ := w.Signature.(string)
	return text
}

// WebhookRequest is accepted by Hermes' create route. Posting a name that
// already exists replaces that subscription, including its secret.
type WebhookRequest struct {
	Name          string   `json:"name"`
	Description   string   `json:"description,omitempty"`
	Events        []string `json:"events"`
	Prompt        string   `json:"prompt,omitempty"`
	Script        string   `json:"script,omitempty"`
	Skills        []string `json:"skills"`
	Deliver       string   `json:"deliver,omitempty"`
	DeliverChatID string   `json:"deliver_chat_id,omitempty"`
	DeliverOnly   bool     `json:"deliver_only"`
	Secret        string   `json:"secret,omitempty"`
	Signature     string   `json:"signature,omitempty"`
}

// ListWebhooks returns the profile's subscriptions and whether its webhook
// platform is enabled at all.
func (c *Client) ListWebhooks(ctx context.Context, profile string) (platformEnabled bool, webhooks []Webhook, err error) {
	var result struct {
		Enabled       bool      `json:"enabled"`
		Subscriptions []Webhook `json:"subscriptions"`
	}
	if err := c.requestJSON(ctx, http.MethodGet, "/api/webhooks", profileQuery(profile), nil, &result); err != nil {
		return false, nil, err
	}
	return result.Enabled, result.Subscriptions, nil
}

// PutWebhook creates the subscription or replaces the one of the same name.
func (c *Client) PutWebhook(ctx context.Context, profile string, request WebhookRequest) (Webhook, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	if request.Events == nil {
		request.Events = []string{}
	}
	if request.Skills == nil {
		request.Skills = []string{}
	}
	var result Webhook
	if err := c.requestJSON(ctx, http.MethodPost, "/api/webhooks", profileQuery(profile), request, &result); err != nil {
		return Webhook{}, err
	}
	return result, nil
}

// SetWebhookEnabled turns one subscription on or off without removing it.
func (c *Client) SetWebhookEnabled(ctx context.Context, profile, name string, enabled bool) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Enabled bool `json:"enabled"`
	}{Enabled: enabled}
	return c.requestJSON(ctx, http.MethodPut, "/api/webhooks/"+url.PathEscape(name)+"/enabled", profileQuery(profile), body, nil)
}

// DeleteWebhook removes one subscription.
func (c *Client) DeleteWebhook(ctx context.Context, profile, name string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	return c.requestJSON(ctx, http.MethodDelete, "/api/webhooks/"+url.PathEscape(name), profileQuery(profile), nil, nil)
}
