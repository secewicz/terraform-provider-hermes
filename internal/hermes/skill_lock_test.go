package hermes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestClientLocksSkill(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/auth/password-login":
			response.WriteHeader(http.StatusOK)
		case request.Method == http.MethodPut && request.URL.Path == "/api/skills/lock":
			if request.URL.Query().Get("profile") != "assistant" {
				t.Errorf("profile query = %q, want assistant", request.URL.Query().Get("profile"))
			}
			var body skillLockRequest
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Errorf("decode skill lock: %v", err)
			}
			if body.Name != "morning-brief" || !body.Locked || body.Profile != "assistant" {
				t.Errorf("skill lock = %#v, want a locked assistant skill", body)
			}
			response.Header().Set("Content-Type", "application/json")
			_, _ = response.Write([]byte(`{"ok":true,"name":"morning-brief","locked":true}`))
		case request.Method == http.MethodGet && request.URL.Path == "/api/skills":
			response.Header().Set("Content-Type", "application/json")
			_, _ = response.Write([]byte(`[{"name":"morning-brief","enabled":true,"locked":true}]`))
		default:
			response.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "iac", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SetSkillLocked(context.Background(), "assistant", "morning-brief", true); err != nil {
		t.Fatalf("SetSkillLocked: %v", err)
	}
	skills, err := client.ListSkills(context.Background(), "assistant")
	if err != nil || len(skills) != 1 || !skills[0].Locked {
		t.Fatalf("ListSkills = %#v, %v, want a locked skill", skills, err)
	}
}
