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
