package hermes

import (
	"context"
	"encoding/base64"
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

type contentBody struct {
	Content string `json:"content"`
}

type skillContentBody struct {
	Name     string `json:"name"`
	Content  string `json:"content"`
	Category string `json:"category,omitempty"`
	Profile  string `json:"profile,omitempty"`
}

// GetProfileSoul returns a profile's SOUL.md; exists is false when it was never written.
func (c *Client) GetProfileSoul(ctx context.Context, profile string) (content string, exists bool, err error) {
	var result struct {
		Content string `json:"content"`
		Exists  bool   `json:"exists"`
	}
	err = c.requestJSON(ctx, http.MethodGet, "/api/profiles/"+url.PathEscape(profile)+"/soul", "", nil, &result)
	return result.Content, result.Exists, err
}

// SetProfileSoul replaces a profile's SOUL.md.
func (c *Client) SetProfileSoul(ctx context.Context, profile, content string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.requestJSON(ctx, http.MethodPut, "/api/profiles/"+url.PathEscape(profile)+"/soul", "", contentBody{Content: content}, nil)
}

// GetSkillContent returns the SKILL.md text of a skill in the profile.
func (c *Client) GetSkillContent(ctx context.Context, profile, name string) (string, error) {
	q := url.Values{"name": []string{name}}
	if profile != "" {
		q.Set("profile", profile)
	}
	var result contentBody
	if err := c.requestJSON(ctx, http.MethodGet, "/api/skills/content", q.Encode(), nil, &result); err != nil {
		return "", err
	}
	return result.Content, nil
}

// CreateSkill writes a new SKILL.md. Hermes refuses a name that already exists.
func (c *Client) CreateSkill(ctx context.Context, profile, name, category, content string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	body := skillContentBody{Name: name, Content: content, Category: category, Profile: profile}
	return c.requestJSON(ctx, http.MethodPost, "/api/skills", profileQuery(profile), body, nil)
}

// UpdateSkillContent rewrites the SKILL.md of an existing skill.
func (c *Client) UpdateSkillContent(ctx context.Context, profile, name, content string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	body := skillContentBody{Name: name, Content: content, Profile: profile}
	return c.requestJSON(ctx, http.MethodPut, "/api/skills/content", profileQuery(profile), body, nil)
}

type fileUploadBody struct {
	Path      string `json:"path"`
	DataURL   string `json:"data_url"`
	Overwrite bool   `json:"overwrite"`
}

type fileDeleteBody struct {
	Path string `json:"path"`
}

// WriteFile writes a text file at an absolute path through the dashboard files API.
func (c *Client) WriteFile(ctx context.Context, path, content string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	body := fileUploadBody{
		Path:      path,
		DataURL:   "data:text/plain;base64," + base64.StdEncoding.EncodeToString([]byte(content)),
		Overwrite: true,
	}
	return c.requestJSON(ctx, http.MethodPost, "/api/files/upload", "", body, nil)
}

// ReadFile returns the text of a file at an absolute path.
func (c *Client) ReadFile(ctx context.Context, path string) (string, error) {
	var result struct {
		DataURL string `json:"data_url"`
	}
	if err := c.requestJSON(ctx, http.MethodGet, "/api/files/read", url.Values{"path": []string{path}}.Encode(), nil, &result); err != nil {
		return "", err
	}
	_, encoded, ok := strings.Cut(result.DataURL, ",")
	if !ok {
		return "", fmt.Errorf("hermes returned a malformed data URL for %s", path)
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	return string(raw), err
}

// DeleteFile removes a single file at an absolute path.
func (c *Client) DeleteFile(ctx context.Context, path string) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.requestJSON(ctx, http.MethodDelete, "/api/files", "", fileDeleteBody{Path: path}, nil)
}
