// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	config "go.opentelemetry.io/contrib/otelconf/v0.3.0"
	xotelconf "go.opentelemetry.io/contrib/otelconf/x"
	"go.uber.org/zap/zapcore"

	"go.opentelemetry.io/collector/config/configtelemetry"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"
)

func TestUnmarshalLogsConfigV030(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.3.0_logs.yaml"))
	require.NoError(t, err)

	cfg := LogsConfigV030{}
	require.NoError(t, cm.Unmarshal(&cfg))
	require.Len(t, cfg.Processors, 3)
	// check the endpoint is prefixed w/ https
	require.Equal(t, "https://127.0.0.1:4317", *cfg.Processors[0].Batch.Exporter.OTLP.Endpoint)
	// check the endpoint is prefixed w/ http
	require.Equal(t, "http://127.0.0.1:4317", *cfg.Processors[2].Simple.Exporter.OTLP.Endpoint)
	// ensure migration flag is not set for native v0.3.0 config
	require.False(t, cfg.MigratedFromV02)
}

func TestMarshalLogsConfigV030(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.3.0_logs.yaml"))
	require.NoError(t, err)
	cm2, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.3.0_logs_marshaled.yaml"))
	require.NoError(t, err)

	cfg := LogsConfigV030{}
	require.NoError(t, cm.Unmarshal(&cfg))
	cm3 := confmap.New()
	require.NoError(t, cm3.Marshal(&cfg))

	assert.Equal(t, cm2.ToStringMap(), cm3.ToStringMap())
}

func TestUnmarshalTracesConfigV030(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.3.0_traces.yaml"))
	require.NoError(t, err)

	cfg := TracesConfigV030{}
	require.NoError(t, cm.Unmarshal(&cfg))
	require.Len(t, cfg.Processors, 3)
	// check the endpoint is prefixed w/ https
	require.Equal(t, "https://127.0.0.1:4317", *cfg.Processors[0].Batch.Exporter.OTLP.Endpoint)
	// check the endpoint is prefixed w/ http
	require.Equal(t, "http://127.0.0.1:4317", *cfg.Processors[2].Simple.Exporter.OTLP.Endpoint)
	// ensure migration flag is not set for native v0.3.0 config
	require.False(t, cfg.MigratedFromV02)
}

func TestMarshalTracesConfigV030(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.3.0_traces.yaml"))
	require.NoError(t, err)
	cm2, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.3.0_traces_marshaled.yaml"))
	require.NoError(t, err)

	cfg := TracesConfigV030{}
	require.NoError(t, cm.Unmarshal(&cfg))
	cm3 := confmap.New()
	require.NoError(t, cm3.Marshal(&cfg))

	assert.Equal(t, cm2.ToStringMap(), cm3.ToStringMap())
}

func TestUnmarshalMetricsConfigV030(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.3.0_metrics.yaml"))
	require.NoError(t, err)

	cfg := MetricsConfigV030{}
	require.NoError(t, cm.Unmarshal(&cfg))
	require.Len(t, cfg.Readers, 2)

	// check the endpoint is prefixed w/ https
	require.Equal(t, "https://127.0.0.1:4317", *cfg.Readers[0].Periodic.Exporter.OTLP.Endpoint)
	// ensure migration flag is not set for native v0.3.0 config
	require.False(t, cfg.MigratedFromV02)

	// check that Prometheus exporter defaults are applied even when not explicitly set
	prom := cfg.Readers[1].Pull.Exporter.Prometheus
	require.NotNil(t, prom)
	require.NotNil(t, prom.WithoutScopeInfo, "WithoutScopeInfo should default to non-nil")
	require.True(t, *prom.WithoutScopeInfo, "WithoutScopeInfo should default to true")
	require.NotNil(t, prom.WithoutUnits, "WithoutUnits should default to non-nil")
	require.True(t, *prom.WithoutUnits, "WithoutUnits should default to true")
	require.NotNil(t, prom.WithoutTypeSuffix, "WithoutTypeSuffix should default to non-nil")
	require.True(t, *prom.WithoutTypeSuffix, "WithoutTypeSuffix should default to true")
}

func TestUnmarshalMetricsConfigV030_PrometheusExplicitFalse(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.3.0_metrics_prom_explicit.yaml"))
	require.NoError(t, err)

	cfg := MetricsConfigV030{}
	require.NoError(t, cm.Unmarshal(&cfg))
	require.Len(t, cfg.Readers, 1)

	// When explicitly set to false, values should remain false
	prom := cfg.Readers[0].Pull.Exporter.Prometheus
	require.NotNil(t, prom)
	require.NotNil(t, prom.WithoutScopeInfo)
	require.False(t, *prom.WithoutScopeInfo, "WithoutScopeInfo should be false when explicitly set")
	require.NotNil(t, prom.WithoutUnits)
	require.False(t, *prom.WithoutUnits, "WithoutUnits should be false when explicitly set")
	require.NotNil(t, prom.WithoutTypeSuffix)
	require.False(t, *prom.WithoutTypeSuffix, "WithoutTypeSuffix should be false when explicitly set")
}

func TestMarshalMetricsConfigV030(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.3.0_metrics.yaml"))
	require.NoError(t, err)
	cm2, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.3.0_metrics_marshaled.yaml"))
	require.NoError(t, err)

	cfg := MetricsConfigV030{}
	require.NoError(t, cm.Unmarshal(&cfg))
	cm3 := confmap.New()
	require.NoError(t, cm3.Marshal(&cfg))

	assert.Equal(t, cm2.ToStringMap(), cm3.ToStringMap())
}

func TestResourceConfigV030UnmarshalLegacyFormat(t *testing.T) {
	t.Run("unknown keys treated as legacy", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any{
			"service.name": "my-service",
		})
		var cfg ResourceConfigV030
		require.NoError(t, conf.Unmarshal(&cfg))
		assert.Empty(t, cfg.Attributes)
		assert.Equal(t, "my-service", cfg.LegacyAttributes["service.name"])
	})

	t.Run("schema_url declared", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any{
			"schema_url": "https://opentelemetry.io/schemas/1.38.0",
		})
		var cfg ResourceConfigV030
		require.NoError(t, conf.Unmarshal(&cfg))
		assert.Empty(t, cfg.Attributes)
		require.NotNil(t, cfg.SchemaUrl)
		assert.Equal(t, "https://opentelemetry.io/schemas/1.38.0", *cfg.SchemaUrl)
	})

	t.Run("no declarative keys", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any{
			"custom.attr": "value",
		})
		var cfg ResourceConfigV030
		require.NoError(t, conf.Unmarshal(&cfg))
		assert.Empty(t, cfg.Attributes)
		assert.Equal(t, "value", cfg.LegacyAttributes["custom.attr"])
	})

	t.Run("legacy with removed values", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any{
			"service.name":  nil,
			"service.other": "value",
		})
		var cfg ResourceConfigV030
		require.NoError(t, conf.Unmarshal(&cfg))
		assert.Equal(t, "value", cfg.LegacyAttributes["service.other"])
	})

	t.Run("legacy validation error", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any{
			"bad.value": map[string]any{"nested": "value"},
		})
		var cfg ResourceConfigV030
		require.NoError(t, conf.Unmarshal(&cfg))
		require.Error(t, confmap.Validate(&cfg))
	})
}

func TestResourceConfigV030UnmarshalDeclarativeFormat(t *testing.T) {
	t.Run("attributes list", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any{
			"attributes": []any{
				map[string]any{"name": "service.name", "value": "svc"},
			},
		})
		var cfg ResourceConfigV030
		require.NoError(t, conf.Unmarshal(&cfg))
		assert.Len(t, cfg.Attributes, 1)
		assert.Equal(t, "service.name", cfg.Attributes[0].Name)
		assert.Equal(t, "svc", cfg.Attributes[0].Value)
		assert.Empty(t, cfg.LegacyAttributes)
	})

	t.Run("schema_url only", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any{
			"schema_url": "https://opentelemetry.io/schemas/1.38.0",
		})
		var cfg ResourceConfigV030
		require.NoError(t, conf.Unmarshal(&cfg))
		assert.Empty(t, cfg.Attributes)
		require.NotNil(t, cfg.SchemaUrl)
		assert.Equal(t, "https://opentelemetry.io/schemas/1.38.0", *cfg.SchemaUrl)
	})

	t.Run("schema keys with legacy attributes", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any{
			"schema_url":  "https://opentelemetry.io/schemas/1.38.0",
			"legacy.attr": "value",
			"remove.attr": nil,
		})
		var cfg ResourceConfigV030
		require.NoError(t, conf.Unmarshal(&cfg))
		assert.Equal(t, "value", cfg.LegacyAttributes["legacy.attr"])
	})

	t.Run("attributes with legacy attributes validation error", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any{
			"attributes":  []any{map[string]any{"name": "service.name", "value": "svc"}},
			"legacy.attr": "value",
		})
		var cfg ResourceConfigV030
		require.NoError(t, conf.Unmarshal(&cfg))
		require.ErrorContains(t, confmap.Validate(&cfg), "resource::attributes cannot be used together with legacy inline resource attributes")
	})

	t.Run("declarative only with forward-compatible detectors", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any{
			"detectors": map[string]any{
				"attributes": map[string]any{
					"included": []any{"host"},
				},
			},
		})
		var cfg ResourceConfigV030
		require.NoError(t, conf.Unmarshal(&cfg))
		assert.Empty(t, cfg.Attributes)
	})

	t.Run("experimental detection development", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any{
			"detection/development": map[string]any{
				"detectors": []any{
					map[string]any{"host": map[string]any{}},
				},
			},
		})
		var cfg ResourceConfigV030
		require.NoError(t, conf.Unmarshal(&cfg))
		require.NotNil(t, cfg.DetectionDevelopment)
		require.Len(t, cfg.DetectionDevelopment.Detectors, 1)
		assert.NotNil(t, cfg.DetectionDevelopment.Detectors[0].Host)
		require.NoError(t, confmap.Validate(&cfg))
	})

	t.Run("experimental detection development marshals", func(t *testing.T) {
		cfg := ResourceConfigV030{
			DetectionDevelopment: &xotelconf.ExperimentalResourceDetection{
				Detectors: []xotelconf.ExperimentalResourceDetector{
					{Host: xotelconf.ExperimentalHostResourceDetector{}},
				},
			},
			LegacyAttributes: map[string]any{
				"foo": "bar",
			},
		}

		cm := confmap.New()
		require.NoError(t, cm.Marshal(&cfg))

		raw := cm.ToStringMap()
		detectionRaw, ok := raw["detection/development"].(map[string]any)
		require.True(t, ok)
		assert.NotContains(t, detectionRaw, "attributes")
		assert.Equal(t, "bar", raw["foo"])
	})

	t.Run("nil raw map", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any(nil))
		var cfg ResourceConfigV030
		require.NoError(t, conf.Unmarshal(&cfg))
		assert.Empty(t, cfg.Attributes)
	})

	t.Run("declarative unmarshal error", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any{
			"attributes_list": 123,
		})
		var cfg ResourceConfigV030
		require.Error(t, conf.Unmarshal(&cfg))
	})

	t.Run("declarative null value allowed", func(t *testing.T) {
		conf := confmap.NewFromStringMap(map[string]any{
			"attributes": []any{
				map[string]any{"name": "service.name", "value": nil},
			},
		})
		var cfg ResourceConfigV030
		require.NoError(t, conf.Unmarshal(&cfg))
		require.NoError(t, confmap.Validate(&cfg))
	})
}

func TestOTLPV03ToV120_TLS(t *testing.T) {
	endpoint := "http://127.0.0.1:4317"
	plain := &config.OTLP{Endpoint: &endpoint}
	withCA := &config.OTLP{Endpoint: &endpoint, Certificate: new("ca.pem")}
	plainMetric := &config.OTLPMetric{Endpoint: &endpoint}
	withCAMetric := &config.OTLPMetric{Endpoint: &endpoint, Certificate: new("ca.pem")}

	// otelconf rejects a TLS block on plain http:// endpoints, so no TLS block
	// may be emitted unless an option is set.
	assert.Nil(t, otlpHTTPV03ToV120(plain).Tls)
	assert.Nil(t, otlpGRPCV03ToV120(plain).Tls)
	assert.Nil(t, otlpMetricHTTPV03ToV120(plainMetric).Tls)
	assert.Nil(t, otlpMetricGRPCV03ToV120(plainMetric).Tls)

	assert.Equal(t, "ca.pem", *otlpHTTPV03ToV120(withCA).Tls.CaFile)
	assert.Equal(t, "ca.pem", *otlpGRPCV03ToV120(withCA).Tls.CaFile)
	assert.Equal(t, "ca.pem", *otlpMetricHTTPV03ToV120(withCAMetric).Tls.CaFile)
	assert.Equal(t, "ca.pem", *otlpMetricGRPCV03ToV120(withCAMetric).Tls.CaFile)

	// insecure alone is enough to require a gRPC TLS block
	insecure := &config.OTLP{Endpoint: &endpoint, Insecure: new(true)}
	require.NotNil(t, otlpGRPCV03ToV120(insecure).Tls)
	assert.True(t, *otlpGRPCV03ToV120(insecure).Tls.Insecure)

	assert.Nil(t, otlpHTTPV03ToV120(nil))
	assert.Nil(t, otlpGRPCV03ToV120(nil))
}

func TestUnmarshalTracesConfigV120FromV030_NoEmptyTLS(t *testing.T) {
	cm := confmap.NewFromStringMap(map[string]any{
		"processors": []any{map[string]any{"simple": map[string]any{"exporter": map[string]any{
			"otlp": map[string]any{"protocol": "http/protobuf", "endpoint": "http://127.0.0.1:4318"},
		}}}},
	})
	var cfg TracesConfigV120
	require.NoError(t, cm.Unmarshal(&cfg))
	require.Len(t, cfg.Processors, 1)
	exp := cfg.Processors[0].Simple.Exporter.OTLPHttp
	require.NotNil(t, exp)
	assert.Equal(t, "http://127.0.0.1:4318", *exp.Endpoint)
	assert.Nil(t, exp.Tls)
	// the otlp shape is shared by v0.2.0 and v0.3.0, either legacy path is valid
	assert.True(t, cfg.MigratedFromV02 || cfg.MigratedFromV03)
}

// The v0.3.0 testdata uses name/value header lists, which the v0.2.0 types
// reject, so these exercise the v0.3.0 fallback of the V120 unmarshalers.

func TestUnmarshalTracesConfigV030ToV120(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.3.0_traces.yaml"))
	require.NoError(t, err)

	cfg := TracesConfigV120{Level: configtelemetry.LevelBasic}
	require.NoError(t, cm.Unmarshal(&cfg))
	assert.True(t, cfg.MigratedFromV03)
	assert.False(t, cfg.MigratedFromV02)
	assert.Equal(t, configtelemetry.LevelNone, cfg.Level)
	require.Len(t, cfg.Processors, 3)

	batch := cfg.Processors[0].Batch
	require.NotNil(t, batch)
	require.NotNil(t, batch.Exporter.OTLPHttp)
	assert.Equal(t, "https://127.0.0.1:4317", *batch.Exporter.OTLPHttp.Endpoint)
	assert.Nil(t, batch.Exporter.OTLPHttp.Tls)
	assert.Equal(t, []xotelconf.NameStringValuePair{{Name: "key1", Value: new("value1")}}, batch.Exporter.OTLPHttp.Headers)

	require.NotNil(t, cfg.Processors[1].Simple)
	assert.NotNil(t, cfg.Processors[1].Simple.Exporter.Console)

	simple := cfg.Processors[2].Simple
	require.NotNil(t, simple)
	require.NotNil(t, simple.Exporter.OTLPHttp)
	assert.Equal(t, "http://127.0.0.1:4317", *simple.Exporter.OTLPHttp.Endpoint)
}

func TestUnmarshalMetricsConfigV030ToV120(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.3.0_metrics.yaml"))
	require.NoError(t, err)

	cfg := MetricsConfigV120{Level: configtelemetry.LevelBasic}
	require.NoError(t, cm.Unmarshal(&cfg))
	assert.True(t, cfg.MigratedFromV03)
	assert.False(t, cfg.MigratedFromV02)
	assert.Equal(t, configtelemetry.LevelDetailed, cfg.Level)
	require.Len(t, cfg.Readers, 2)

	periodic := cfg.Readers[0].Periodic
	require.NotNil(t, periodic)
	require.NotNil(t, periodic.Exporter.OTLPHttp)
	assert.Equal(t, "https://127.0.0.1:4317", *periodic.Exporter.OTLPHttp.Endpoint)
	assert.Nil(t, periodic.Exporter.OTLPHttp.Tls)
	assert.Equal(t, []xotelconf.NameStringValuePair{{Name: "key1", Value: new("value1")}}, periodic.Exporter.OTLPHttp.Headers)

	// the stable `prometheus` key becomes `prometheus/development`
	pull := cfg.Readers[1].Pull
	require.NotNil(t, pull)
	require.NotNil(t, pull.Exporter.PrometheusDevelopment)
	assert.Equal(t, "127.0.0.1", *pull.Exporter.PrometheusDevelopment.Host)
	assert.Equal(t, 8902, *pull.Exporter.PrometheusDevelopment.Port)
}

func TestUnmarshalLogsConfigV030ToV120(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.3.0_logs.yaml"))
	require.NoError(t, err)

	cfg := LogsConfigV120{}
	require.NoError(t, cm.Unmarshal(&cfg))
	assert.True(t, cfg.MigratedFromV03)
	assert.False(t, cfg.MigratedFromV02)
	assert.Equal(t, zapcore.InfoLevel, cfg.Level)
	require.Len(t, cfg.Processors, 3)

	batch := cfg.Processors[0].Batch
	require.NotNil(t, batch)
	require.NotNil(t, batch.Exporter.OTLPHttp)
	assert.Equal(t, "https://127.0.0.1:4317", *batch.Exporter.OTLPHttp.Endpoint)
	assert.Nil(t, batch.Exporter.OTLPHttp.Tls)
	assert.Equal(t, []xotelconf.NameStringValuePair{{Name: "key1", Value: new("value1")}}, batch.Exporter.OTLPHttp.Headers)

	require.NotNil(t, cfg.Processors[1].Simple)
	assert.NotNil(t, cfg.Processors[1].Simple.Exporter.Console)

	simple := cfg.Processors[2].Simple
	require.NotNil(t, simple)
	require.NotNil(t, simple.Exporter.OTLPHttp)
	assert.Equal(t, "http://127.0.0.1:4317", *simple.Exporter.OTLPHttp.Endpoint)
}

func TestUnmarshalGRPCExportersV030ToV120(t *testing.T) {
	// v0.3.0 headers are a name/value list, which v0.2.0 rejects.
	insecure, secure := grpcExporterInputs([]any{map[string]any{"name": "key1", "value": "value1"}})

	t.Run("traces", func(t *testing.T) {
		cm := confmap.NewFromStringMap(map[string]any{"processors": []any{
			map[string]any{"batch": map[string]any{"exporter": insecure}},
			map[string]any{"simple": map[string]any{"exporter": secure}},
		}})
		var cfg TracesConfigV120
		require.NoError(t, cm.Unmarshal(&cfg))
		require.True(t, cfg.MigratedFromV03)
		require.False(t, cfg.MigratedFromV02)
		require.Len(t, cfg.Processors, 2)
		requireGRPCExporters(t, cfg.Processors[0].Batch.Exporter, cfg.Processors[1].Simple.Exporter, spanGRPC)
	})

	t.Run("metrics", func(t *testing.T) {
		cm := confmap.NewFromStringMap(map[string]any{"readers": []any{
			map[string]any{"periodic": map[string]any{"exporter": insecure}},
			map[string]any{"periodic": map[string]any{"exporter": secure}},
		}})
		var cfg MetricsConfigV120
		require.NoError(t, cm.Unmarshal(&cfg))
		require.True(t, cfg.MigratedFromV03)
		require.False(t, cfg.MigratedFromV02)
		require.Len(t, cfg.Readers, 2)
		requireGRPCExporters(t, cfg.Readers[0].Periodic.Exporter, cfg.Readers[1].Periodic.Exporter, metricGRPC)
	})

	t.Run("logs", func(t *testing.T) {
		cm := confmap.NewFromStringMap(map[string]any{"processors": []any{
			map[string]any{"batch": map[string]any{"exporter": insecure}},
			map[string]any{"simple": map[string]any{"exporter": secure}},
		}})
		var cfg LogsConfigV120
		require.NoError(t, cm.Unmarshal(&cfg))
		require.True(t, cfg.MigratedFromV03)
		require.False(t, cfg.MigratedFromV02)
		require.Len(t, cfg.Processors, 2)
		requireGRPCExporters(t, cfg.Processors[0].Batch.Exporter, cfg.Processors[1].Simple.Exporter, logGRPC)
	})
}
