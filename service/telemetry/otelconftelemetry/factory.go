// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelconftelemetry // import "go.opentelemetry.io/collector/service/telemetry/otelconftelemetry"

import (
	"time"

	config "go.opentelemetry.io/contrib/otelconf/v0.3.0"
	configv120 "go.opentelemetry.io/contrib/otelconf/x"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
	"go.uber.org/zap/zapcore"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configtelemetry"
	"go.opentelemetry.io/collector/service/telemetry"
	"go.opentelemetry.io/collector/service/telemetry/otelconftelemetry/internal/migration"
)

// NewFactory creates a new telemetry.Factory that uses otelconf
// to configure opentelemetry-go SDK telemetry providers.
func NewFactory() telemetry.Factory {
	return telemetry.NewFactory(
		createDefaultConfig,
		telemetry.WithCreateResource(createResource),
		telemetry.WithCreateLogger(createLogger),
		telemetry.WithCreateMeterProvider(createMeterProvider),
		telemetry.WithCreateTracerProvider(createTracerProvider),
	)
}

func createDefaultConfig() component.Config {
	return &Config{
		Logs: LogsConfig{
			Level:       zapcore.InfoLevel,
			Development: false,
			Encoding:    "console",
			Sampling: &LogsSamplingConfig{
				Enabled:    true,
				Tick:       10 * time.Second,
				Initial:    10,
				Thereafter: 100,
			},
			OutputPaths:        []string{"stderr"},
			ErrorOutputPaths:   []string{"stderr"},
			DisableCaller:      false,
			DisableStacktrace:  false,
			InitialFields:      map[string]any(nil),
			DisableZapResource: false,
		},
		Metrics: MetricsConfig{
			Level: configtelemetry.LevelNormal,
			MeterProvider: configv120.MeterProvider{
				Readers: []configv120.MetricReader{
					{
						Pull: &configv120.PullMetricReader{Exporter: configv120.PullMetricExporter{PrometheusDevelopment: &configv120.ExperimentalPrometheusMetricExporter{
							WithoutScopeInfo:    new(true),
							TranslationStrategy: new(configv120.ExperimentalPrometheusTranslationStrategyUnderscoreEscapingWithoutSuffixes),
							Host:                new("localhost"),
							Port:                new(8888),
						}}},
					},
				},
			},
		},
		Resource: ResourceConfig{
			Resource: configv120.Resource{
				SchemaUrl: new(semconv.SchemaURL),
			},
		},
	}
}

// defaultConfigV030 returns the default configuration expressed with the
// legacy v0.3.0 types, used as the base when reading user configuration
// while the v1Schema feature gate is disabled.
func defaultConfigV030() configV030 {
	return configV030{
		Logs: migration.LogsConfigV030{
			Level:       zapcore.InfoLevel,
			Development: false,
			Encoding:    "console",
			Sampling: &migration.LogsSamplingConfig{
				Enabled:    true,
				Tick:       10 * time.Second,
				Initial:    10,
				Thereafter: 100,
			},
			OutputPaths:        []string{"stderr"},
			ErrorOutputPaths:   []string{"stderr"},
			DisableCaller:      false,
			DisableStacktrace:  false,
			InitialFields:      map[string]any(nil),
			DisableZapResource: false,
		},
		Metrics: migration.MetricsConfigV030{
			Level: configtelemetry.LevelNormal,
			MeterProvider: config.MeterProvider{
				Readers: []config.MetricReader{
					{
						Pull: &config.PullMetricReader{Exporter: config.PullMetricExporter{Prometheus: &config.Prometheus{
							WithoutScopeInfo:  new(true),
							WithoutUnits:      new(true),
							WithoutTypeSuffix: new(true),
							Host:              new("localhost"),
							Port:              new(8888),
						}}},
					},
				},
			},
		},
		Resource: migration.ResourceConfigV030{
			Resource: config.Resource{
				SchemaUrl: new(semconv.SchemaURL),
			},
		},
	}
}
