package hermes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientSetsProfileModel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/auth/password-login":
			response.WriteHeader(http.StatusOK)
		case request.Method == http.MethodPut && request.URL.Path == "/api/profiles/assistant/model":
			var body struct {
				Provider string `json:"provider"`
				Model    string `json:"model"`
			}
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Errorf("decode profile model: %v", err)
			}
			if body.Provider != "anthropic" || body.Model != "claude-sonnet-5-5" {
				t.Errorf("profile model = %#v", body)
			}
			response.Header().Set("Content-Type", "application/json")
			_, _ = response.Write([]byte(`{"ok":true,"provider":"anthropic","model":"claude-sonnet-5-5"}`))
		default:
			response.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "iac", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SetProfileModel(context.Background(), "assistant", "anthropic", "claude-sonnet-5-5"); err != nil {
		t.Fatalf("SetProfileModel: %v", err)
	}
}
