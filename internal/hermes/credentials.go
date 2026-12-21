package hermes

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

// CredentialEntry is the redacted summary Hermes returns for one entry of a
// provider's credential pool. The token itself is never part of it.
type CredentialEntry struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Label    string `json:"label"`
	AuthType string `json:"auth_type"`
	Source   string `json:"source"`
}

// CredentialPool is the pool of one provider.
type CredentialPool struct {
	Provider string            `json:"provider"`
	Entries  []CredentialEntry `json:"entries"`
}

// ListCredentialPool returns the entries of one provider's credential pool in
// pool order, with their one-based positions. A provider without entries
// returns none.
func (c *Client) ListCredentialPool(ctx context.Context, profile, provider string) ([]CredentialEntry, error) {
	var result struct {
		Providers []CredentialPool `json:"providers"`
	}
	if err := c.requestJSON(ctx, http.MethodGet, "/api/credentials/pool", profileQuery(profile), nil, &result); err != nil {
		return nil, err
	}
	for _, pool := range result.Providers {
		if pool.Provider == provider {
			return pool.Entries, nil
		}
	}
	return nil, nil
}

// AddCredential appends one API-key entry to the provider's pool.
func (c *Client) AddCredential(ctx context.Context, profile, provider, apiKey, label string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Provider string `json:"provider"`
		APIKey   string `json:"api_key"`
		Label    string `json:"label"`
	}{Provider: provider, APIKey: apiKey, Label: label}
	return c.requestJSON(ctx, http.MethodPost, "/api/credentials/pool", profileQuery(profile), body, nil)
}

// RemoveCredentialMatching resolves the entry with the given id to its
// current position and deletes it, holding the client's write lock across both
// steps. It returns false when no entry has that id or when the entry no
// longer carries the expected label, so a pool that was reordered or edited
// outside Terraform can never lead to another credential being removed.
func (c *Client) RemoveCredentialMatching(ctx context.Context, profile, provider, entryID, label string) (bool, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	var result struct {
		Providers []CredentialPool `json:"providers"`
	}
	if err := c.requestJSON(ctx, http.MethodGet, "/api/credentials/pool", profileQuery(profile), nil, &result); err != nil {
		return false, err
	}
	for _, pool := range result.Providers {
		if pool.Provider != provider {
			continue
		}
		for _, entry := range pool.Entries {
			if entry.ID != entryID || entry.Label != label {
				continue
			}
			path := "/api/credentials/pool/" + url.PathEscape(provider) + "/" + strconv.Itoa(entry.Index)
			if err := c.requestJSON(ctx, http.MethodDelete, path, profileQuery(profile), nil, nil); err != nil {
				return false, err
			}
			return true, nil
		}
	}
	return false, nil
}
