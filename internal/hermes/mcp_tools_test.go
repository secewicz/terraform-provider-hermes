package hermes

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
)

func TestMCPServerDecodesToolsFilterShapes(t *testing.T) {
	var servers struct {
		Servers []MCPServer `json:"servers"`
	}
	payload := `{"servers":[
		{"name":"a","tools":{"include":["x","y"]}},
		{"name":"b","tools":{"exclude":["z"]}},
		{"name":"c","tools":null},
		{"name":"d"},
		{"name":"e","tools":["legacy"]},
		{"name":"f","tools":{"include":[]}}
	]}`
	if err := json.Unmarshal([]byte(payload), &servers); err != nil {
		t.Fatalf("decode: %v", err)
	}
	want := []MCPToolsFilter{
		{Include: []string{"x", "y"}},
		{Exclude: []string{"z"}},
		{},
		{},
		{},
		{Include: []string{}},
	}
	for index, filter := range want {
		if !reflect.DeepEqual(servers.Servers[index].Tools, filter) {
			t.Errorf("server %s tools = %#v, want %#v", servers.Servers[index].Name, servers.Servers[index].Tools, filter)
		}
	}
}

func TestClientSetsMCPServerTools(t *testing.T) {
	var bodies []map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch {
		case request.URL.Path == "/auth/password-login":
			response.WriteHeader(http.StatusOK)
		case request.Method == http.MethodPut && request.URL.Path == "/api/mcp/servers/docs/tools":
			if request.URL.Query().Get("profile") != "assistant" {
				t.Errorf("profile query = %q, want assistant", request.URL.Query().Get("profile"))
			}
			var body map[string]any
			if err := json.NewDecoder(request.Body).Decode(&body); err != nil {
				t.Errorf("decode tools request: %v", err)
			}
			bodies = append(bodies, body)
			response.Header().Set("Content-Type", "application/json")
			_, _ = response.Write([]byte(`{"ok":true,"name":"docs","tools":null}`))
		default:
			response.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	client, err := NewClient(server.URL, "iac", "secret")
	if err != nil {
		t.Fatal(err)
	}
	if err := client.SetMCPServerTools(context.Background(), "assistant", "docs", []string{"search"}, nil); err != nil {
		t.Fatalf("SetMCPServerTools include: %v", err)
	}
	if err := client.SetMCPServerTools(context.Background(), "assistant", "docs", nil, nil); err != nil {
		t.Fatalf("SetMCPServerTools clear: %v", err)
	}
	if err := client.SetMCPServerTools(context.Background(), "assistant", "docs", []string{}, nil); err != nil {
		t.Fatalf("SetMCPServerTools empty include: %v", err)
	}
	if len(bodies) != 3 {
		t.Fatalf("bodies = %#v, want three requests", bodies)
	}
	if !reflect.DeepEqual(bodies[0]["include"], []any{"search"}) || bodies[0]["exclude"] != nil {
		t.Errorf("include request = %#v", bodies[0])
	}
	if bodies[1]["include"] != nil || bodies[1]["exclude"] != nil {
		t.Errorf("clear request = %#v, want both null", bodies[1])
	}
	if !reflect.DeepEqual(bodies[2]["include"], []any{}) {
		t.Errorf("empty include request = %#v, want an empty list", bodies[2])
	}
}
