// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package migration // import "go.opentelemetry.io/collector/service/telemetry/otelconftelemetry/internal/migration"

import (
	"encoding/json"
	"fmt"

	config "go.opentelemetry.io/contrib/otelconf/v0.3.0"
	xotelconf "go.opentelemetry.io/contrib/otelconf/x"
)

// convertViaJSON converts between structurally compatible otelconf types
// that share JSON field names but live in different packages.
func convertViaJSON[Out, In any](in In) (Out, error) {
	var out Out
	b, err := json.Marshal(in)
	if err != nil {
		return out, err
	}
	if err = json.Unmarshal(b, &out); err != nil {
		return out, err
	}
	return out, nil
}

// ViewsV030ToV120 converts v0.3.0 metric views to their v1.2.0 equivalent.
func ViewsV030ToV120(in []config.View) ([]xotelconf.View, error) {
	if in == nil {
		return nil, nil
	}
	out, err := convertViaJSON[[]xotelconf.View](in)
	if err != nil {
		return nil, fmt.Errorf("converting metric views: %w", err)
	}
	// Aggregations such as drop are empty maps, which are omitted by the JSON
	// encoding, so they have to be carried over explicitly.
	for i, v := range in {
		if v.Stream == nil || v.Stream.Aggregation == nil || out[i].Stream.Aggregation == nil {
			continue
		}
		a, o := v.Stream.Aggregation, out[i].Stream.Aggregation
		if a.Default != nil {
			o.Default = xotelconf.DefaultAggregation{}
		}
		if a.Drop != nil {
			o.Drop = xotelconf.DropAggregation{}
		}
		if a.LastValue != nil {
			o.LastValue = xotelconf.LastValueAggregation{}
		}
		if a.Sum != nil {
			o.Sum = xotelconf.SumAggregation{}
		}
	}
	return out, nil
}

// FromV030 sets c from the equivalent v0.3.0 configuration.
func (c *LogsConfigV120) FromV030(v3 LogsConfigV030) error {
	if err := logsConfigV03ToV120(v3, c); err != nil {
		return err
	}
	c.MigratedFromV02 = v3.MigratedFromV02
	c.MigratedFromV03 = true
	return nil
}

// FromV030 sets c from the equivalent v0.3.0 configuration.
func (c *TracesConfigV120) FromV030(v3 TracesConfigV030) error {
	if err := tracesConfigV03ToV120(v3, c); err != nil {
		return err
	}
	c.MigratedFromV02 = v3.MigratedFromV02
	c.MigratedFromV03 = true
	return nil
}

// FromV030 sets c from the equivalent v0.3.0 configuration.
func (c *MetricsConfigV120) FromV030(v3 MetricsConfigV030) error {
	if err := metricsConfigV03ToV120(v3, c); err != nil {
		return err
	}
	c.MigratedFromV02 = v3.MigratedFromV02
	c.MigratedFromV03 = true
	return nil
}

// FromV030 sets c from the equivalent v0.3.0 configuration.
func (c *ResourceConfigV120) FromV030(v3 ResourceConfigV030) error {
	attrs, err := convertViaJSON[[]xotelconf.AttributeNameValue](v3.Attributes)
	if err != nil {
		return fmt.Errorf("converting resource attributes: %w", err)
	}
	c.Attributes = attrs
	c.SchemaUrl = xotelconf.ResourceSchemaUrl(v3.SchemaUrl)
	c.AttributesList = xotelconf.ResourceAttributesList(v3.AttributesList)
	c.DetectionDevelopment = v3.DetectionDevelopment
	c.LegacyAttributes = v3.LegacyAttributes
	return nil
}
