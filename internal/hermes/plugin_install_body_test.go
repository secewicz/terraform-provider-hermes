package hermes

import (
	"encoding/json"
	"testing"
)

func TestInstallRequestAlwaysCarriesIdentifier(t *testing.T) {
	// Hermes' request model requires the identifier key even for a catalog
	// install, so a missing key would be refused with HTTP 422.
	data, err := json.Marshal(AgentPluginInstallRequest{CatalogName: "calendar", InspectedSHA: "abc", Enable: true})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatal(err)
	}
	if identifier, ok := body["identifier"]; !ok || identifier != "" {
		t.Fatalf("body = %s, want an empty identifier key", data)
	}
	if body["catalog_name"] != "calendar" || body["inspected_sha"] != "abc" {
		t.Fatalf("body = %s, want the catalog name and reviewed commit", data)
	}
	if _, ok := body["ref"]; ok {
		t.Fatalf("body = %s, want no ref key when unset", data)
	}
}

func TestInstallRequestCarriesCapabilityConsent(t *testing.T) {
	data, err := json.Marshal(AgentPluginInstallRequest{
		CatalogName:       "calendar",
		CapabilityConsent: &PluginCapabilityConsent{SHA: "abc", Hash: "def"},
	})
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]any
	if err := json.Unmarshal(data, &body); err != nil {
		t.Fatal(err)
	}
	consent, ok := body["capability_consent"].(map[string]any)
	if !ok || consent["sha"] != "abc" || consent["hash"] != "def" {
		t.Fatalf("body = %s, want capability_consent with sha and hash", data)
	}
}
