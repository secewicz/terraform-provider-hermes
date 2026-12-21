package hermes

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/url"
)

// MCPServer is the dashboard summary returned for a configured MCP server.
// Config contains the server's non-secret fields as returned by Hermes. The
// provider intentionally does not expose bearer tokens or environment values
// from this response.
type MCPServer struct {
	Name      string         `json:"name"`
	Transport string         `json:"transport"`
	URL       string         `json:"url"`
	Command   string         `json:"command"`
	Args      []string       `json:"args"`
	Auth      string         `json:"auth"`
	Tools     MCPToolsFilter `json:"tools"`
	Enabled   bool           `json:"enabled"`
}

// MCPToolsFilter is the per-server tool filter Hermes reports under "tools".
// Hermes keeps include and exclude exclusive: when include is set, exclude is
// dropped. Include is nil when no include list is configured, and an empty,
// non-nil slice when the server is configured to expose no tools.
type MCPToolsFilter struct {
	Include []string
	Exclude []string
}

// UnmarshalJSON accepts the object form Hermes writes. Null and any other
// shape (older versions listed tool names as an array) read as no filter.
func (f *MCPToolsFilter) UnmarshalJSON(data []byte) error {
	*f = MCPToolsFilter{}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil
	}
	var raw struct {
		Include []string `json:"include"`
		Exclude []string `json:"exclude"`
	}
	if err := json.Unmarshal(trimmed, &raw); err != nil {
		return nil
	}
	f.Include = raw.Include
	f.Exclude = raw.Exclude
	return nil
}

type mcpListResponse struct {
	Servers []MCPServer `json:"servers"`
}

// MCPServerRequest is the HTTP/SSE registration contract. Stdio command
// execution is intentionally not represented by this resource because it
// creates a host-process execution boundary.
type MCPServerRequest struct {
	Name        string `json:"name"`
	URL         string `json:"url,omitempty"`
	Auth        string `json:"auth,omitempty"`
	BearerToken string `json:"bearer_token,omitempty"`
	Profile     string `json:"profile,omitempty"`
}

// ListMCPServers returns the configured server summaries for a profile.
func (c *Client) ListMCPServers(ctx context.Context, profile string) ([]MCPServer, error) {
	var result mcpListResponse
	if err := c.requestJSON(ctx, http.MethodGet, "/api/mcp/servers", profileQuery(profile), nil, &result); err != nil {
		return nil, err
	}
	return result.Servers, nil
}

// CreateMCPServer registers an HTTP/SSE MCP server.
func (c *Client) CreateMCPServer(ctx context.Context, request MCPServerRequest) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	return c.requestJSON(ctx, http.MethodPost, "/api/mcp/servers", profileQuery(request.Profile), request, nil)
}

// ReplaceMCPServers replaces Hermes' complete server map. It is deliberately
// not used by the singleton MCP resource: callers must provide the complete
// map because Hermes treats this endpoint as authoritative and removes every
// omitted server.
func (c *Client) ReplaceMCPServers(ctx context.Context, profile string, servers map[string]map[string]any) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Servers map[string]map[string]any `json:"servers"`
		Profile string                    `json:"profile,omitempty"`
	}{Servers: servers, Profile: profile}
	return c.requestJSON(ctx, http.MethodPut, "/api/mcp/servers", profileQuery(profile), body, nil)
}

// DeleteMCPServer removes one MCP server from a profile.
func (c *Client) DeleteMCPServer(ctx context.Context, profile, name string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	return c.requestJSON(ctx, http.MethodDelete, "/api/mcp/servers/"+url.PathEscape(name), profileQuery(profile), nil, nil)
}

// SetMCPServerEnabled changes only the enabled flag and preserves the server
// registration itself.
func (c *Client) SetMCPServerEnabled(ctx context.Context, profile, name string, enabled bool) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Enabled bool   `json:"enabled"`
		Profile string `json:"profile,omitempty"`
	}{Enabled: enabled, Profile: profile}
	path := "/api/mcp/servers/" + url.PathEscape(name) + "/enabled"
	return c.requestJSON(ctx, http.MethodPut, path, profileQuery(profile), body, nil)
}

// SetMCPServerTools replaces the include/exclude tool filter of one server.
// A nil list is sent as null; Hermes removes the filter when both are null.
// An empty, non-nil include list is sent as [] and exposes no tools.
func (c *Client) SetMCPServerTools(ctx context.Context, profile, name string, include, exclude []string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	body := struct {
		Include []string `json:"include"`
		Exclude []string `json:"exclude"`
		Profile string   `json:"profile,omitempty"`
	}{Include: include, Exclude: exclude, Profile: profile}
	path := "/api/mcp/servers/" + url.PathEscape(name) + "/tools"
	return c.requestJSON(ctx, http.MethodPut, path, profileQuery(profile), body, nil)
}
