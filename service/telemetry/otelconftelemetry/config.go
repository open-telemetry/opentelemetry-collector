// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelconftelemetry // import "go.opentelemetry.io/collector/service/telemetry/otelconftelemetry"

import (
	"errors"

	"go.opentelemetry.io/collector/config/configtelemetry"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/service/internal/metadata"
	"go.opentelemetry.io/collector/service/telemetry/otelconftelemetry/internal/migration"
)

// Config defines the configurable settings for service telemetry.
type Config struct {
	Logs    LogsConfig    `mapstructure:"logs"`
	Metrics MetricsConfig `mapstructure:"metrics"`
	Traces  TracesConfig  `mapstructure:"traces,omitempty"`

	// Resource specifies user-defined attributes to include with all emitted telemetry.
	// Note that some attributes are added automatically (e.g. service.version) even
	// if they are not specified here. In order to suppress such attributes the
	// attribute must be specified with a null value in the configuration.
	//
	// Supports both the declarative config resource schema and the legacy inline
	// attribute map format for backward compatibility.
	Resource ResourceConfig `mapstructure:"resource,omitempty"`
}

// LogsConfig defines the configurable settings for service telemetry logs.
// This MUST be compatible with zap.Config. Cannot use directly zap.Config because
// the collector uses mapstructure and not yaml tags.
type LogsConfig = migration.LogsConfigV120

// LogsSamplingConfig sets a sampling strategy for the logger. Sampling caps the
// global CPU and I/O load that logging puts on your process while attempting
// to preserve a representative subset of your logs.
type LogsSamplingConfig = migration.LogsSamplingConfig

// MetricsConfig exposes the common Telemetry configuration for one component.
// Experimental: *NOTE* this structure is subject to change or removal in the future.
type MetricsConfig = migration.MetricsConfigV120

// TracesConfig exposes the common Telemetry configuration for collector's internal spans.
// Experimental: *NOTE* this structure is subject to change or removal in the future.
type TracesConfig = migration.TracesConfigV120

// ResourceConfig exposes the configuration settings for the service telemetry resource.
// Experimental: *NOTE* this structure is subject to change or removal in the future.
type ResourceConfig = migration.ResourceConfigV120

// configV030 has the shape of Config using the legacy v0.3.0 types. It is used
// to read user configuration while the v1Schema feature gate is disabled.
type configV030 struct {
	Logs     migration.LogsConfigV030     `mapstructure:"logs"`
	Metrics  migration.MetricsConfigV030  `mapstructure:"metrics"`
	Traces   migration.TracesConfigV030   `mapstructure:"traces,omitempty"`
	Resource migration.ResourceConfigV030 `mapstructure:"resource,omitempty"`
}

var _ confmap.Unmarshaler = (*Config)(nil)

// Unmarshal reads the configuration. When the v1Schema feature gate is enabled
// the configuration is read directly into the v1.2.0 types. Otherwise it is read
// using the legacy v0.3.0 types, and then converted to the v1.2.0 types.
func (c *Config) Unmarshal(conf *confmap.Conf) error {
	if metadata.PkgServiceTelemetryV1SchemaFeatureGate.IsEnabled() {
		// confmap skips the top-level Unmarshal for this Conf, so this does not recurse.
		return conf.Unmarshal(c)
	}

	legacy := defaultConfigV030()
	if err := conf.Unmarshal(&legacy); err != nil {
		return err
	}
	// Sections absent from the configuration keep the v1.2.0 defaults.
	if conf.IsSet("logs") {
		if err := c.Logs.FromV030(legacy.Logs); err != nil {
			return err
		}
	}
	if conf.IsSet("metrics") {
		if err := c.Metrics.FromV030(legacy.Metrics); err != nil {
			return err
		}
	}
	if conf.IsSet("traces") {
		if err := c.Traces.FromV030(legacy.Traces); err != nil {
			return err
		}
	}
	if conf.IsSet("resource") {
		return c.Resource.FromV030(legacy.Resource)
	}
	return nil
}

// Validate checks whether the current configuration is valid
func (c *Config) Validate() error {
	// Check when service telemetry metric level is not none, the metrics readers should not be empty
	if c.Metrics.Level != configtelemetry.LevelNone && len(c.Metrics.Readers) == 0 {
		return errors.New("collector telemetry metrics reader should exist when metric level is not none")
	}

	if c.Metrics.Views != nil && c.Metrics.Level != configtelemetry.LevelDetailed {
		return errors.New("service::telemetry::metrics::views can only be set when service::telemetry::metrics::level is detailed")
	}

	return nil
}
