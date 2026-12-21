package hermes

import (
	"context"
	"net/http"
	"net/url"
)

// MemoryProviderField is one configuration field a memory provider declares,
// as Hermes reports it. For a secret field Hermes returns an empty Value and
// only whether the secret is set.
type MemoryProviderField struct {
	Key   string `json:"key"`
	Kind  string `json:"kind"`
	Value any    `json:"value"`
	IsSet bool   `json:"is_set"`
}

// GetMemoryProviderConfig returns the declared fields of one memory provider.
// Hermes answers an unknown provider with an empty field list.
func (c *Client) GetMemoryProviderConfig(ctx context.Context, profile, name string) ([]MemoryProviderField, error) {
	var result struct {
		Fields []MemoryProviderField `json:"fields"`
	}
	path := "/api/memory/providers/" + url.PathEscape(name) + "/config"
	if err := c.requestJSON(ctx, http.MethodGet, path, profileQuery(profile), nil, &result); err != nil {
		return nil, err
	}
	return result.Fields, nil
}

// PutMemoryProviderConfig saves field values of one memory provider. Hermes
// leaves fields that are not submitted unchanged, stores a non-blank secret in
// the profile's .env file and makes the provider the active one.
func (c *Client) PutMemoryProviderConfig(ctx context.Context, profile, name string, values map[string]string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Values map[string]string `json:"values"`
	}{Values: values}
	path := "/api/memory/providers/" + url.PathEscape(name) + "/config"
	return c.requestJSON(ctx, http.MethodPut, path, profileQuery(profile), body, nil)
}
