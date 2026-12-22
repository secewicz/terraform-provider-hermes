package hermes

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAuthenticateSucceedsOnce(t *testing.T) {
	logins := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		logins++
		w.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "user", "pass")
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := client.Authenticate(context.Background()); err != nil {
			t.Fatalf("Authenticate() = %v", err)
		}
	}
	if logins != 1 {
		t.Fatalf("logins = %d, want 1 (session reused)", logins)
	}
}

func TestAuthenticateReportsWrongCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "user", "wrong")
	if err != nil {
		t.Fatal(err)
	}
	err = client.Authenticate(context.Background())
	if err == nil || !strings.Contains(err.Error(), "HTTP 401") {
		t.Fatalf("Authenticate() = %v, want an HTTP 401 error", err)
	}
}
