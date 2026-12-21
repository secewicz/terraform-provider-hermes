package provider

import (
	"context"
	"testing"

	frameworkproviderschema "github.com/hashicorp/terraform-plugin-framework/provider/schema"
)

func TestProviderSchemaHasOptionalDataDir(t *testing.T) {
	attribute, ok := providerSchema().Attributes["data_dir"].(frameworkproviderschema.StringAttribute)
	if !ok {
		t.Fatal("data_dir is not a string attribute")
	}
	if !attribute.Optional || attribute.Sensitive || attribute.Description == "" {
		t.Fatalf("data_dir = %#v, want optional, not sensitive, described", attribute)
	}
	schemaValue := providerSchema()
	if diagnostics := schemaValue.ValidateImplementation(context.Background()); diagnostics.HasError() {
		t.Fatalf("schema diagnostics: %v", diagnostics)
	}
}

func TestValidateDataDir(t *testing.T) {
	for _, valid := range []string{"/opt/data", "/srv/hermes", "/home/hermes/.hermes"} {
		if err := validateDataDir(valid); err != nil {
			t.Fatalf("validateDataDir(%q) = %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "/", "opt/data", "/opt/data/", "/opt//data", "/opt/../etc", "/opt/./data"} {
		if err := validateDataDir(invalid); err == nil {
			t.Fatalf("validateDataDir(%q) succeeded, want an error", invalid)
		}
	}
}
