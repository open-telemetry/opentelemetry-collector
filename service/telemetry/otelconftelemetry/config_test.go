// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelconftelemetry

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	xotelconf "go.opentelemetry.io/contrib/otelconf/x"
	"go.uber.org/zap"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configtelemetry"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"
	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/service/telemetry"
	"go.opentelemetry.io/collector/service/telemetry/otelconftelemetry/internal/migration"
)

func TestComponentConfigStruct(t *testing.T) {
	require.NoError(t, componenttest.CheckConfigStruct(
		NewFactory().CreateDefaultConfig(),
	))
}

func TestUnmarshalDefaultConfig(t *testing.T) {
	factory := NewFactory()
	cfg := factory.CreateDefaultConfig()
	require.NoError(t, confmap.New().Unmarshal(&cfg))
	assert.Equal(t, factory.CreateDefaultConfig(), cfg)
}

func TestDefaultConfig_DoesNotEnableResourceConstantLabels(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	require.Len(t, cfg.Metrics.Readers, 1)
	require.NotNil(t, cfg.Metrics.Readers[0].Pull)
	require.NotNil(t, cfg.Metrics.Readers[0].Pull.Exporter.PrometheusDevelopment)
	assert.Nil(t, cfg.Metrics.Readers[0].Pull.Exporter.PrometheusDevelopment.WithResourceConstantLabels)
}

func TestConfig(t *testing.T) {
	t.Parallel()

	type testcase struct {
		setup        func(*testing.T) // optional testcase setup
		config       *Config
		unmarshalErr string
		validateErr  string
	}

	tests := map[string]testcase{
		"config_empty.yaml": {
			config: createDefaultConfig().(*Config),
		},
		"config_logs.yaml": {
			config: func() *Config {
				cfg := createDefaultConfig().(*Config)
				cfg.Logs.MigratedFromV03 = true
				cfg.Logs.Development = true
				cfg.Logs.DisableCaller = true
				cfg.Logs.DisableStacktrace = true
				cfg.Logs.InitialFields = map[string]any{"fieldKey": "fieldValue"}
				cfg.Logs.Level = zap.InfoLevel
				cfg.Logs.Sampling = &LogsSamplingConfig{
					Enabled:    false,
					Tick:       1 * time.Second,
					Initial:    234,
					Thereafter: 567,
				}
				cfg.Logs.Processors = []xotelconf.LogRecordProcessor{{
					Batch: &xotelconf.BatchLogRecordProcessor{
						Exporter: xotelconf.LogRecordExporter{
							Console: xotelconf.ConsoleExporter{},
						},
					},
				}}
				return cfg
			}(),
		},
		"config_metrics_empty_readers.yaml": {
			config: func() *Config {
				cfg := createDefaultConfig().(*Config)
				cfg.Metrics.MigratedFromV03 = true
				cfg.Metrics.Level = configtelemetry.LevelNone
				cfg.Metrics.Readers = []xotelconf.MetricReader{}
				return cfg
			}(),
		},
		"config_invalid_unknown_field.yaml": {
			unmarshalErr: `invalid keys: unknown`,
		},
		"config_invalid_metrics_empty_readers.yaml": {
			validateErr: `collector telemetry metrics reader should exist when metric level is not none`,
		},
		"config_invalid_metrics_views_level.yaml": {
			validateErr: `service::telemetry::metrics::views can only be set when service::telemetry::metrics::level is detailed`,
		},
		"config_prometheus_host_only.yaml": {
			config: func() *Config {
				cfg := createDefaultConfig().(*Config)
				host := "[::0]"
				cfg.Logs.MigratedFromV03 = true
				cfg.Metrics.MigratedFromV03 = true
				cfg.Metrics.Readers = []xotelconf.MetricReader{
					{
						Pull: &xotelconf.PullMetricReader{Exporter: xotelconf.PullMetricExporter{PrometheusDevelopment: &xotelconf.ExperimentalPrometheusMetricExporter{
							WithoutScopeInfo:    new(true),
							TranslationStrategy: new(xotelconf.ExperimentalPrometheusTranslationStrategyUnderscoreEscapingWithoutSuffixes),
							Host:                &host,
							Port:                new(8888),
						}}},
					},
				}
				return cfg
			}(),
		},
	}

	for filename, test := range tests {
		t.Run(filename, func(t *testing.T) {
			if test.setup != nil {
				test.setup(t)
			}

			cm, err := confmaptest.LoadConf(filepath.Join("testdata", filename))
			require.NoError(t, err)

			cfg := createDefaultConfig().(*Config)
			err = cm.Unmarshal(cfg)
			if test.unmarshalErr != "" {
				assert.ErrorContains(t, err, test.unmarshalErr)
				return
			}
			require.NoError(t, err)

			err = confmap.Validate(cfg)
			if test.validateErr != "" {
				assert.ErrorContains(t, err, test.validateErr)
				return
			}
			require.NoError(t, err)

			assert.Equal(t, test.config, cfg)
		})
	}
}

func TestConfigMarshalResource(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	cfg.Resource = migration.ResourceConfigV120{
		Resource: xotelconf.Resource{
			Attributes: []xotelconf.AttributeNameValue{
				{Name: "service.name", Value: "custom-service"},
			},
		},
		LegacyAttributes: map[string]any{
			"legacy.attr":     "legacy-value",
			"service.version": nil,
		},
	}

	cm := confmap.New()
	require.NoError(t, cm.Marshal(cfg))
	raw := cm.ToStringMap()

	resourceRaw, ok := raw["resource"].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "legacy-value", resourceRaw["legacy.attr"])
	assert.Contains(t, resourceRaw, "service.version")
	assert.Nil(t, resourceRaw["service.version"])

	attrs, ok := resourceRaw["attributes"].([]any)
	require.True(t, ok)
	require.Len(t, attrs, 1)
	attr, ok := attrs[0].(map[string]any)
	require.True(t, ok)
	assert.Equal(t, "service.name", attr["name"])
	assert.Equal(t, "custom-service", attr["value"])
}

func TestConfigResourceDetectionDevelopmentE2E(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "config_resource_detection_development.yaml"))
	require.NoError(t, err)

	cfg := createDefaultConfig().(*Config)
	require.NoError(t, cm.Unmarshal(cfg))
	require.NoError(t, confmap.Validate(cfg))
	require.NotNil(t, cfg.Resource.DetectionDevelopment)
	require.Len(t, cfg.Resource.DetectionDevelopment.Detectors, 1)
	require.NotNil(t, cfg.Resource.DetectionDevelopment.Detectors[0].Host)

	set := telemetry.Settings{BuildInfo: component.BuildInfo{Command: "otelcol", Version: "latest"}}
	res, _, err := createResource(t.Context(), set, cfg)
	require.NoError(t, err)

	raw := res.Attributes().AsRaw()
	assert.Equal(t, "bar", raw["foo"])
	assert.Contains(t, raw, "host.name")
	assert.Contains(t, raw, "os.type")
	assert.Contains(t, raw, "os.description")
}

func setV1SchemaGate(t *testing.T, enabled bool) {
	t.Helper()
	const id = "pkg.service.telemetry.v1Schema"
	require.NoError(t, featuregate.GlobalRegistry().Set(id, enabled))
	t.Cleanup(func() { require.NoError(t, featuregate.GlobalRegistry().Set(id, false)) })
}

func TestConfigUnmarshal_V1SchemaGate(t *testing.T) {
	// The same Prometheus pull exporter, written in each schema version.
	legacy := map[string]any{
		"metrics": map[string]any{"readers": []any{map[string]any{"pull": map[string]any{"exporter": map[string]any{
			"prometheus": map[string]any{"host": "0.0.0.0", "port": 9999, "without_units": true, "without_type_suffix": true},
		}}}}},
		"traces": map[string]any{"processors": []any{map[string]any{"simple": map[string]any{"exporter": map[string]any{
			"otlp": map[string]any{"protocol": "http/protobuf", "endpoint": "http://localhost:4318"},
		}}}}},
	}
	v1 := map[string]any{
		"metrics": map[string]any{"readers": []any{map[string]any{"pull": map[string]any{"exporter": map[string]any{
			"prometheus": map[string]any{"host": "0.0.0.0", "port": 9999, "translation_strategy": "underscore_escaping_without_suffixes"},
		}}}}},
		"traces": map[string]any{"processors": []any{map[string]any{"simple": map[string]any{"exporter": map[string]any{
			"otlp_http": map[string]any{"endpoint": "http://localhost:4318"},
		}}}}},
	}

	for name, tc := range map[string]struct {
		gate  bool
		input map[string]any
	}{
		"gate disabled reads v0.3.0": {gate: false, input: legacy},
		"gate enabled reads v1.2.0":  {gate: true, input: v1},
	} {
		t.Run(name, func(t *testing.T) {
			setV1SchemaGate(t, tc.gate)

			cfg := createDefaultConfig().(*Config)
			require.NoError(t, confmap.NewFromStringMap(tc.input).Unmarshal(cfg))

			require.Len(t, cfg.Metrics.Readers, 1)
			prom := cfg.Metrics.Readers[0].Pull.Exporter.PrometheusDevelopment
			require.NotNil(t, prom)
			assert.Equal(t, "0.0.0.0", *prom.Host)
			assert.Equal(t, 9999, *prom.Port)
			require.NotNil(t, prom.TranslationStrategy)
			assert.Equal(t, xotelconf.ExperimentalPrometheusTranslationStrategyUnderscoreEscapingWithoutSuffixes, *prom.TranslationStrategy)

			require.Len(t, cfg.Traces.Processors, 1)
			require.NotNil(t, cfg.Traces.Processors[0].Simple.Exporter.OTLPHttp)
			assert.Equal(t, "http://localhost:4318", *cfg.Traces.Processors[0].Simple.Exporter.OTLPHttp.Endpoint)

			// Only configuration read through the legacy schema is flagged as migrated.
			assert.Equal(t, !tc.gate, cfg.Metrics.MigratedFromV03)
			assert.Equal(t, !tc.gate, cfg.Traces.MigratedFromV03)
			// Sections that are not configured keep the defaults.
			assert.Equal(t, createDefaultConfig().(*Config).Logs, cfg.Logs)
		})
	}
}

func TestConfigUnmarshal_V030Errors(t *testing.T) {
	tests := []struct {
		name  string
		input map[string]any
		// wantErr is checked when the legacy v0.3.0 schema is read (gate disabled).
		wantErr string
	}{
		{
			name:    "invalid metrics level",
			input:   map[string]any{"metrics": map[string]any{"level": "not-a-level"}},
			wantErr: "level",
		},
		{
			name:    "invalid logs level",
			input:   map[string]any{"logs": map[string]any{"level": "not-a-level"}},
			wantErr: "level",
		},
		{
			name:    "traces processors has the wrong type",
			input:   map[string]any{"traces": map[string]any{"processors": "not-a-list"}},
			wantErr: "processors",
		},
		{
			name:    "metrics readers has the wrong type",
			input:   map[string]any{"metrics": map[string]any{"readers": "not-a-list"}},
			wantErr: "readers",
		},
		{
			// Reads fine as v0.3.0 but cannot be converted: v1.2.0 has no zipkin exporter.
			name: "zipkin traces exporter cannot be converted",
			input: map[string]any{"traces": map[string]any{"processors": []any{map[string]any{"batch": map[string]any{"exporter": map[string]any{
				"zipkin": map[string]any{"endpoint": "http://localhost:9411/api/v2/spans"},
			}}}}}},
			wantErr: "zipkin exporter is no longer supported",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setV1SchemaGate(t, false)
			cfg := createDefaultConfig().(*Config)
			err := confmap.NewFromStringMap(tt.input).Unmarshal(cfg)
			require.Error(t, err)
			assert.ErrorContains(t, err, tt.wantErr)
		})
	}
}
