package model

import (
	"context"
	"testing"

	frameworkresource "github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// An assignment without a scope is a main-model assignment, and the provider writes
// "main" into state. The attribute therefore has to be computed, or Terraform rejects
// the apply with an inconsistent result and plans the default again on every run.
func TestScopeIsComputedSoTheDefaultCanBeRecorded(t *testing.T) {
	var response frameworkresource.SchemaResponse
	NewAssignmentResource().Schema(context.Background(), frameworkresource.SchemaRequest{}, &response)
	scope, ok := response.Schema.Attributes["scope"].(schema.StringAttribute)
	if !ok {
		t.Fatalf("scope is %T, want a string attribute", response.Schema.Attributes["scope"])
	}
	if !scope.Optional || !scope.Computed {
		t.Fatalf("scope optional = %v, computed = %v; both must be set", scope.Optional, scope.Computed)
	}

	// With the scope unset the plan carries an unknown value, which must come out as a known "main".
	for _, test := range []struct {
		name    string
		profile types.String
		want    string
	}{
		{"default profile", types.StringNull(), "main"},
		{"named profile", types.StringValue("assistant"), "assistant:main"},
	} {
		t.Run(test.name, func(t *testing.T) {
			model := modelAssignmentModel{Scope: types.StringUnknown(), Profile: test.profile}
			setModelIdentity(&model)
			if model.Scope.IsUnknown() || model.Scope.ValueString() != "main" || model.ID.ValueString() != test.want {
				t.Fatalf("scope = %s, id = %s, want main and %s", model.Scope, model.ID, test.want)
			}
		})
	}
}

func TestAssignmentRequestDefaultsScopeToMain(t *testing.T) {
	for _, scope := range []types.String{types.StringNull(), types.StringUnknown(), types.StringValue("")} {
		request := assignmentFromModel(modelAssignmentModel{Scope: scope, ModelProvider: types.StringValue("custom"), Model: types.StringValue("m")})
		if request.Scope != "main" {
			t.Fatalf("scope %s sent as %q, want main", scope, request.Scope)
		}
	}
	request := assignmentFromModel(modelAssignmentModel{Scope: types.StringValue("auxiliary"), Task: types.StringValue("vision")})
	if request.Scope != "auxiliary" || request.Task != "vision" {
		t.Fatalf("auxiliary request = %+v", request)
	}
}
