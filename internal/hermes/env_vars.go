package hermes

import (
	"context"
	"net/http"
)

// EnvVar is the redacted row Hermes returns for one environment variable of a
// profile. Only the fields the provider needs are decoded: Hermes also sends a
// masked preview of the value, which the provider deliberately ignores because
// it contains the first and last characters of a secret.
type EnvVar struct {
	IsSet bool `json:"is_set"`
}

// ListEnvVars returns every environment variable Hermes knows for the profile,
// keyed by name, with whether each one is set in the profile's .env file.
func (c *Client) ListEnvVars(ctx context.Context, profile string) (map[string]EnvVar, error) {
	result := map[string]EnvVar{}
	if err := c.requestJSON(ctx, http.MethodGet, "/api/env", profileQuery(profile), nil, &result); err != nil {
		return nil, err
	}
	return result, nil
}

// PutEnvVar writes one environment variable into the profile's .env file.
func (c *Client) PutEnvVar(ctx context.Context, profile, key, value string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Key   string `json:"key"`
		Value string `json:"value"`
	}{Key: key, Value: value}
	return c.requestJSON(ctx, http.MethodPut, "/api/env", profileQuery(profile), body, nil)
}

// DeleteEnvVar removes one environment variable from the profile's .env file.
func (c *Client) DeleteEnvVar(ctx context.Context, profile, key string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Key string `json:"key"`
	}{Key: key}
	return c.requestJSON(ctx, http.MethodDelete, "/api/env", profileQuery(profile), body, nil)
}
