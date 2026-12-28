package cron

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

func TestPromptValue(t *testing.T) {
	for _, test := range []struct {
		name    string
		remote  string
		current types.String
		want    types.String
	}{
		{"trailing newline kept", "Run the report.", types.StringValue("Run the report.\n"), types.StringValue("Run the report.\n")},
		{"leading and trailing space kept", "Run the report.", types.StringValue("  Run the report.  \n"), types.StringValue("  Run the report.  \n")},
		{"identical", "Run the report.", types.StringValue("Run the report."), types.StringValue("Run the report.")},
		{"edited on the server", "Run another report.", types.StringValue("Run the report.\n"), types.StringValue("Run another report.")},
		{"inner whitespace differs", "Run  the report.", types.StringValue("Run the report.\n"), types.StringValue("Run  the report.")},
		{"import has no prior value", "Run the report.", types.StringNull(), types.StringValue("Run the report.")},
		{"unknown prior value", "Run the report.", types.StringUnknown(), types.StringValue("Run the report.")},
		{"empty on both sides", "", types.StringValue("\n"), types.StringValue("\n")},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := promptValue(test.remote, test.current); !got.Equal(test.want) {
				t.Fatalf("promptValue(%q, %s) = %s, want %s", test.remote, test.current, got, test.want)
			}
		})
	}
}

// Hermes stores the prompt trimmed. After create, update and refresh the state
// must still hold what the configuration says, or Terraform reports an
// inconsistent result and plans the same change again.
func TestSetRemoteStateKeepsPromptWhitespace(t *testing.T) {
	var diagnostics diag.Diagnostics
	job := hermes.CronJob{ID: "job1", Prompt: "Run the report."}

	state := resourceModel{Prompt: types.StringValue("Run the report.\n")}
	setRemoteState(context.Background(), &state, "assistant", job, &diagnostics)
	if diagnostics.HasError() {
		t.Fatalf("diagnostics: %v", diagnostics)
	}
	if state.Prompt.ValueString() != "Run the report.\n" {
		t.Fatalf("prompt = %q, want the configured value with its newline", state.Prompt.ValueString())
	}

	imported := resourceModel{}
	setRemoteState(context.Background(), &imported, "assistant", job, &diagnostics)
	if imported.Prompt.ValueString() != "Run the report." {
		t.Fatalf("imported prompt = %q", imported.Prompt.ValueString())
	}

	drifted := resourceModel{Prompt: types.StringValue("Run the report.\n")}
	setRemoteState(context.Background(), &drifted, "assistant", hermes.CronJob{ID: "job1", Prompt: "Something else."}, &diagnostics)
	if drifted.Prompt.ValueString() != "Something else." {
		t.Fatalf("a changed prompt was hidden: %q", drifted.Prompt.ValueString())
	}
}
