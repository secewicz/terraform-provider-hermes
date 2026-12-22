package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

func TestConfiguredStringUnknownNamesAttribute(t *testing.T) {
	var diagnostics diag.Diagnostics
	_, ok := configuredString(types.StringUnknown(), "username", envUsername, "", &diagnostics)
	if ok || !diagnostics.HasError() {
		t.Fatalf("ok = %v, diagnostics = %v, want an error", ok, diagnostics)
	}
	withPath, isPath := diagnostics.Errors()[0].(diag.DiagnosticWithPath)
	if !isPath || !withPath.Path().Equal(path.Root("username")) {
		t.Fatalf("diagnostic = %#v, want an error on attribute username", diagnostics.Errors()[0])
	}
}

func TestConfiguredStringPrecedence(t *testing.T) {
	t.Setenv(envEndpoint, "http://from-env")
	var diagnostics diag.Diagnostics
	if got, _ := configuredString(types.StringValue("http://from-config"), "endpoint", envEndpoint, "fallback", &diagnostics); got != "http://from-config" {
		t.Fatalf("config value = %q", got)
	}
	if got, _ := configuredString(types.StringNull(), "endpoint", envEndpoint, "fallback", &diagnostics); got != "http://from-env" {
		t.Fatalf("env value = %q", got)
	}
	t.Setenv(envEndpoint, "")
	if got, _ := configuredString(types.StringNull(), "endpoint", envEndpoint, "fallback", &diagnostics); got != "fallback" {
		t.Fatalf("fallback value = %q", got)
	}
	if diagnostics.HasError() {
		t.Fatalf("unexpected diagnostics: %v", diagnostics)
	}
}
