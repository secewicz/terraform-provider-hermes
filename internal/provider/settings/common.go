// Package settings manages small per-profile Hermes settings: the memory
// provider, the terminal backend and the skill curator's pause switch.
package settings

import (
	"errors"
	"fmt"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/secewicz/terraform-provider-hermes/internal/hermes"
)

var profilePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

func validateProfile(profile string) error {
	if !profilePattern.MatchString(profile) {
		return fmt.Errorf("profile %q must be a lowercase profile name; use default for the default profile", profile)
	}
	return nil
}

func clientFrom(data any, diagnostics *diag.Diagnostics) *hermes.Client {
	if data == nil {
		return nil
	}
	c, ok := data.(*hermes.Client)
	if !ok {
		diagnostics.AddError("Unexpected Hermes provider data", fmt.Sprintf("got %T", data))
		return nil
	}
	return c
}

// refused turns a 400 or 409 from a settings route into an error that says
// what Hermes declined. The client keeps no response body, so the text names
// the usual causes instead of quoting Hermes.
func refused(err error, what, hint string) error {
	var httpError *hermes.HTTPError
	if errors.As(err, &httpError) && (httpError.StatusCode == 400 || httpError.StatusCode == 409) {
		return fmt.Errorf("hermes refused %s (HTTP %d): %s", what, httpError.StatusCode, hint)
	}
	return err
}
