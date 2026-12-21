package hermes

import (
	"context"
	"net/http"
)

// MoaSlot is one provider/model slot of a Mixture-of-Agents preset.
// ReasoningEffort is omitted when unset; Enabled is only meaningful on
// reference slots (Hermes drops it from the aggregator).
type MoaSlot struct {
	Provider        string `json:"provider"`
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoning_effort,omitempty"`
	Enabled         *bool  `json:"enabled,omitempty"`
}

// MoaPreset is one named preset as Hermes accepts and returns it.
type MoaPreset struct {
	Enabled                 bool      `json:"enabled"`
	ReferenceModels         []MoaSlot `json:"reference_models"`
	Aggregator              MoaSlot   `json:"aggregator"`
	ReferenceTemperature    *float64  `json:"reference_temperature"`
	AggregatorTemperature   *float64  `json:"aggregator_temperature"`
	ReferenceTimeout        *float64  `json:"reference_timeout"`
	DegradedReferencePolicy string    `json:"degraded_reference_policy"`
	Fanout                  string    `json:"fanout"`
}

// MoaConfig is the preset form of the MoA configuration. Hermes also returns
// flat copies of the default preset and a privacy_filter setting; neither is
// modelled.
type MoaConfig struct {
	DefaultPreset string               `json:"default_preset"`
	ActivePreset  string               `json:"active_preset"`
	Presets       map[string]MoaPreset `json:"presets"`
}

// GetMoaConfig reads the profile's Mixture-of-Agents configuration.
func (c *Client) GetMoaConfig(ctx context.Context, profile string) (MoaConfig, error) {
	var result MoaConfig
	if err := c.requestJSON(ctx, http.MethodGet, "/api/model/moa", profileQuery(profile), nil, &result); err != nil {
		return MoaConfig{}, err
	}
	return result, nil
}

// PutMoaConfig replaces the profile's presets and returns what Hermes stored.
func (c *Client) PutMoaConfig(ctx context.Context, profile string, config MoaConfig) (MoaConfig, error) {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	var result MoaConfig
	if err := c.requestJSON(ctx, http.MethodPut, "/api/model/moa", profileQuery(profile), config, &result); err != nil {
		return MoaConfig{}, err
	}
	return result, nil
}
