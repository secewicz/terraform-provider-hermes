package delegation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/types"
)

// jsonText validates an optional JSON text attribute and returns it as raw
// JSON for the request. open is '{' for an object and '[' for an array. A null
// or unknown value yields nil, which leaves the key out of the request.
func jsonText(label string, value types.String, open byte) (json.RawMessage, error) {
	if value.IsNull() || value.IsUnknown() {
		return nil, nil
	}
	kind := "a JSON object"
	if open == '[' {
		kind = "a JSON array"
	}
	text := strings.TrimSpace(value.ValueString())
	if text == "" {
		return nil, fmt.Errorf("%s must not be blank; omit it instead", label)
	}
	if !json.Valid([]byte(text)) {
		return nil, fmt.Errorf("%s must be valid JSON: %s", label, kind)
	}
	if text[0] != open {
		return nil, fmt.Errorf("%s must be %s", label, kind)
	}
	return json.RawMessage(text), nil
}

// canonicalJSON re-encodes JSON with sorted object keys and no insignificant
// whitespace, keeping numbers as written, so two texts compare equal exactly
// when they mean the same value.
func canonicalJSON(raw []byte) (string, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return "", err
	}
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return "", err
	}
	return strings.TrimSpace(out.String()), nil
}

// emptyJSON reports whether raw JSON carries nothing: absent, null, {} or [].
func emptyJSON(raw []byte) bool {
	switch text, err := canonicalJSON(raw); {
	case len(bytes.TrimSpace(raw)) == 0:
		return true
	case err != nil:
		return false
	default:
		return text == "null" || text == "{}" || text == "[]"
	}
}

// jsonState maps the value Hermes reports back into state. A value that means
// the same as the configured text keeps the configured text, so formatting
// causes no diff. Hermes drops an empty request_overrides object, so a
// configured empty value also stays when Hermes reports nothing; a configured
// non-empty value that Hermes no longer reports is drift and reads as null.
func jsonState(prior types.String, remote json.RawMessage) types.String {
	configured := !prior.IsNull() && !prior.IsUnknown()
	if emptyJSON(remote) {
		if configured {
			if text := strings.TrimSpace(prior.ValueString()); text != "" && emptyJSON([]byte(text)) {
				return prior
			}
		}
		return types.StringNull()
	}
	reported, err := canonicalJSON(remote)
	if err != nil {
		return types.StringValue(string(remote))
	}
	if configured {
		if want, err := canonicalJSON([]byte(prior.ValueString())); err == nil && want == reported {
			return prior
		}
	}
	return types.StringValue(reported)
}
