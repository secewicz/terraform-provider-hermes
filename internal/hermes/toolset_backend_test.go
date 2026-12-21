package hermes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientSelectsToolsetProviderAndModel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/auth/password-login" {
			response.WriteHeader(http.StatusOK)
			return
		}
		if request.URL.Query().Get("profile") != "assistant" {
			t.Errorf("profile query = %q, want assistant for %s", request.URL.Query().Get("profile"), request.URL.Path)
		}
		response.Header().Set("Content-Type", "application/json")
		switch {
		case request.Method == http.MethodGet && request.URL.Path == "/api/tools/toolsets/image_gen/config":
			_, _ = response.Write([]byte(`{"name":"image_gen","has_category":true,"providers":[{"name":"fal","env_vars":[{"key":"FAL_KEY","is_set":true}]}],"active_provider":"fal"}`))
		case request.Method == http.MethodGet && request.URL.Path == "/api/tools/toolsets/image_gen/models":
			if request.URL.Query().Get("provider") != "fal" {
				t.Errorf("models provider query = %q, want fal", request.URL.Query().Get("provider"))
			}
			_, _ = response.Write([]byte(`{"name":"image_gen","has_models":true,"provider":"fal","models":[],"current":"flux-pro","default":"flux-dev"}`))
		case request.Method == http.MethodPut && request.URL.Path == "/api/tools/toolsets/image_gen/provider":
			var body struct {
				Provider   string  `json:"provider"`
				Capability *string `json:"capability"`
			}
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Errorf("decode provider request: %v", err)
			}
			if body.Provider != "fal" || body.Capability != nil {
				t.Errorf("provider request = %#v, want only the provider", body)
			}
			_, _ = response.Write([]byte(`{"ok":true,"name":"image_gen","provider":"fal","written":{"image_gen.provider":"fal"},"needs_nous_auth":true,"feature":"image_gen"}`))
		case request.Method == http.MethodPut && request.URL.Path == "/api/tools/toolsets/image_gen/model":
			var body struct {
				Model    string `json:"model"`
				Provider string `json:"provider"`
			}
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Errorf("decode model request: %v", err)
			}
			if body.Model != "flux-pro" || body.Provider != "fal" {
				t.Errorf("model request = %#v", body)
			}
			_, _ = response.Write([]byte(`{"ok":true,"name":"image_gen","model":"flux-pro","plugin":"fal"}`))
		default:
			response.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "iac", "secret")
	if err != nil {
		t.Fatal(err)
	}
	config, err := client.GetToolsetConfig(context.Background(), "assistant", "image_gen")
	if err != nil || !config.HasCategory || config.ActiveProvider == nil || *config.ActiveProvider != "fal" {
		t.Fatalf("GetToolsetConfig = %#v, %v", config, err)
	}
	models, err := client.GetToolsetModels(context.Background(), "assistant", "image_gen", "fal")
	if err != nil || !models.HasModels || models.Current == nil || *models.Current != "flux-pro" {
		t.Fatalf("GetToolsetModels = %#v, %v", models, err)
	}
	result, err := client.SetToolsetProvider(context.Background(), "assistant", "image_gen", "fal")
	if err != nil || !result.OK || !result.NeedsNousAuth || result.Feature != "image_gen" {
		t.Fatalf("SetToolsetProvider = %#v, %v", result, err)
	}
	if err := client.SetToolsetModel(context.Background(), "assistant", "image_gen", "fal", "flux-pro"); err != nil {
		t.Fatalf("SetToolsetModel: %v", err)
	}
}
