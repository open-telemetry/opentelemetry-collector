// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package migration

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	configv02 "go.opentelemetry.io/contrib/otelconf/v0.2.0"
	config "go.opentelemetry.io/contrib/otelconf/v0.3.0"
	xotelconf "go.opentelemetry.io/contrib/otelconf/x"
	"go.uber.org/zap/zapcore"

	"go.opentelemetry.io/collector/config/configtelemetry"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/confmaptest"
)

func TestUnmarshalLogsConfigV020(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.2.0_logs.yaml"))
	require.NoError(t, err)

	cfg := LogsConfigV030{
		Encoding: "console",
	}
	require.NoError(t, cm.Unmarshal(&cfg))
	require.Len(t, cfg.Processors, 3)
	// check the endpoint is prefixed w/ https
	require.Equal(t, "https://127.0.0.1:4317", *cfg.Processors[0].Batch.Exporter.OTLP.Endpoint)
	// check the endpoint is prefixed w/ http
	require.Equal(t, "http://127.0.0.1:4317", *cfg.Processors[2].Simple.Exporter.OTLP.Endpoint)
	// ensure defaults set in the original config object are not lost
	require.Equal(t, "console", cfg.Encoding)
	// ensure migration flag is set
	require.True(t, cfg.MigratedFromV02)
}

func TestUnmarshalTracesConfigV020(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.2.0_traces.yaml"))
	require.NoError(t, err)

	cfg := TracesConfigV030{
		Level: configtelemetry.LevelNone,
	}
	require.NoError(t, cm.Unmarshal(&cfg))
	require.Len(t, cfg.Processors, 3)
	// check the endpoint is prefixed w/ https
	require.Equal(t, "https://127.0.0.1:4317", *cfg.Processors[0].Batch.Exporter.OTLP.Endpoint)
	// check the endpoint is prefixed w/ http
	require.Equal(t, "http://127.0.0.1:4317", *cfg.Processors[2].Simple.Exporter.OTLP.Endpoint)
	// ensure defaults set in the original config object are not lost
	require.Equal(t, configtelemetry.LevelNone, cfg.Level)
	// ensure migration flag is set
	require.True(t, cfg.MigratedFromV02)
}

func TestUnmarshalMetricsConfigV020(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.2.0_metrics.yaml"))
	require.NoError(t, err)

	cfg := MetricsConfigV030{
		Level: configtelemetry.LevelBasic,
	}
	require.NoError(t, cm.Unmarshal(&cfg))
	require.Len(t, cfg.Readers, 2)
	// check the endpoint is prefixed w/ https
	require.Equal(t, "https://127.0.0.1:4317", *cfg.Readers[0].Periodic.Exporter.OTLP.Endpoint)
	require.ElementsMatch(t, []config.NameStringValuePair{{Name: "key1", Value: new("value1")}, {Name: "key2", Value: new("value2")}}, cfg.Readers[0].Periodic.Exporter.OTLP.Headers)
	// ensure defaults set in the original config object are not lost
	require.Equal(t, configtelemetry.LevelBasic, cfg.Level)
	// ensure migration flag is set
	require.True(t, cfg.MigratedFromV02)
}

func TestUnmarshalTracesConfigV020ToV120(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.2.0_traces.yaml"))
	require.NoError(t, err)

	cfg := TracesConfigV120{Level: configtelemetry.LevelNone}
	require.NoError(t, cm.Unmarshal(&cfg))
	assert.True(t, cfg.MigratedFromV02)
	assert.False(t, cfg.MigratedFromV03)
	assert.Equal(t, configtelemetry.LevelNone, cfg.Level)
	require.Len(t, cfg.Processors, 3)

	batch := cfg.Processors[0].Batch
	require.NotNil(t, batch)
	require.NotNil(t, batch.Exporter.OTLPHttp)
	assert.Nil(t, batch.Exporter.OTLPGrpc)
	assert.Nil(t, batch.Exporter.OTLPHttp.Tls, "no TLS option set, so no TLS block")
	// the scheme-less endpoint is prefixed w/ https
	assert.Equal(t, "https://127.0.0.1:4317", *batch.Exporter.OTLPHttp.Endpoint)
	assert.ElementsMatch(t,
		[]xotelconf.NameStringValuePair{{Name: "key1", Value: new("value1")}},
		batch.Exporter.OTLPHttp.Headers)

	simple := cfg.Processors[2].Simple
	require.NotNil(t, simple)
	require.NotNil(t, simple.Exporter.OTLPHttp)
	assert.Equal(t, "http://127.0.0.1:4317", *simple.Exporter.OTLPHttp.Endpoint)
	assert.Nil(t, simple.Exporter.OTLPHttp.Tls)
}

func TestUnmarshalMetricsConfigV020ToV120(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.2.0_metrics.yaml"))
	require.NoError(t, err)

	cfg := MetricsConfigV120{Level: configtelemetry.LevelBasic}
	require.NoError(t, cm.Unmarshal(&cfg))
	assert.True(t, cfg.MigratedFromV02)
	assert.False(t, cfg.MigratedFromV03)
	assert.Equal(t, configtelemetry.LevelBasic, cfg.Level)
	require.Len(t, cfg.Readers, 2)

	periodic := cfg.Readers[0].Periodic
	require.NotNil(t, periodic)
	require.NotNil(t, periodic.Exporter.OTLPHttp)
	assert.Equal(t, "https://127.0.0.1:4317", *periodic.Exporter.OTLPHttp.Endpoint)
	assert.Nil(t, periodic.Exporter.OTLPHttp.Tls)
	assert.ElementsMatch(t,
		[]xotelconf.NameStringValuePair{{Name: "key1", Value: new("value1")}, {Name: "key2", Value: new("value2")}},
		periodic.Exporter.OTLPHttp.Headers)

	pull := cfg.Readers[1].Pull
	require.NotNil(t, pull)
	require.NotNil(t, pull.Exporter.PrometheusDevelopment)
	assert.Equal(t, "127.0.0.1", *pull.Exporter.PrometheusDevelopment.Host)
	assert.Equal(t, 8902, *pull.Exporter.PrometheusDevelopment.Port)
}

func TestUnmarshalLogsConfigV020ToV120(t *testing.T) {
	cm, err := confmaptest.LoadConf(filepath.Join("testdata", "v0.2.0_logs.yaml"))
	require.NoError(t, err)

	cfg := LogsConfigV120{}
	require.NoError(t, cm.Unmarshal(&cfg))
	assert.True(t, cfg.MigratedFromV02)
	assert.False(t, cfg.MigratedFromV03)
	assert.Equal(t, zapcore.InfoLevel, cfg.Level)
	require.Len(t, cfg.Processors, 3)

	batch := cfg.Processors[0].Batch
	require.NotNil(t, batch)
	require.NotNil(t, batch.Exporter.OTLPHttp)
	assert.Equal(t, "https://127.0.0.1:4317", *batch.Exporter.OTLPHttp.Endpoint)
	assert.Nil(t, batch.Exporter.OTLPHttp.Tls)

	simple := cfg.Processors[2].Simple
	require.NotNil(t, simple)
	require.NotNil(t, simple.Exporter.OTLPHttp)
	assert.Equal(t, "http://127.0.0.1:4317", *simple.Exporter.OTLPHttp.Endpoint)
}

func TestOTLPV02ToV120_TLS(t *testing.T) {
	plain := &configv02.OTLP{Endpoint: "http://127.0.0.1:4317"}
	withCert := &configv02.OTLP{Endpoint: "https://127.0.0.1:4317", Certificate: new("ca.pem")}
	plainMetric := &configv02.OTLPMetric{Endpoint: "http://127.0.0.1:4317"}

	assert.Nil(t, otlpHTTPV02ToV120(plain).Tls)
	assert.Nil(t, otlpGRPCV02ToV120(plain).Tls)
	assert.Nil(t, otlpMetricHTTPV02ToV120(plainMetric).Tls)
	assert.Nil(t, otlpMetricGRPCV02ToV120(plainMetric).Tls)
	assert.Equal(t, "ca.pem", *otlpHTTPV02ToV120(withCert).Tls.CaFile)
	assert.Equal(t, "ca.pem", *otlpGRPCV02ToV120(withCert).Tls.CaFile)
}

// grpcExporterInputs returns two gRPC OTLP exporter configurations: an insecure
// one without a scheme, and a secure one with a CA certificate. Headers are given
// in the form of the schema version under test (map in v0.2.0, list in v0.3.0).
func grpcExporterInputs(headers any) (insecure, secure map[string]any) {
	insecure = map[string]any{"otlp": map[string]any{
		"protocol": "grpc", "endpoint": "127.0.0.1:4317", "insecure": true, "headers": headers,
	}}
	secure = map[string]any{"otlp": map[string]any{
		"protocol": "grpc", "endpoint": "collector.example:4317", "certificate": "ca.pem",
	}}
	return insecure, secure
}

// requireGRPCExporters checks the shared expectations of grpcExporterInputs after migration.
func requireGRPCExporters[T any](t *testing.T, insecure, secure T, grpcOf func(T) (endpoint string, tls *xotelconf.GrpcTls, headers []xotelconf.NameStringValuePair, isGRPCOnly bool)) {
	t.Helper()

	endpoint, tls, headers, grpcOnly := grpcOf(insecure)
	assert.True(t, grpcOnly, "insecure exporter must be gRPC and not HTTP")
	assert.Equal(t, "http://127.0.0.1:4317", endpoint, "insecure exporters get an http scheme")
	require.NotNil(t, tls)
	require.NotNil(t, tls.Insecure)
	assert.True(t, *tls.Insecure)
	assert.Equal(t, []xotelconf.NameStringValuePair{{Name: "key1", Value: new("value1")}}, headers)

	endpoint, tls, _, grpcOnly = grpcOf(secure)
	assert.True(t, grpcOnly, "secure exporter must be gRPC and not HTTP")
	assert.Equal(t, "https://collector.example:4317", endpoint, "exporters default to an https scheme")
	require.NotNil(t, tls)
	require.NotNil(t, tls.CaFile)
	assert.Equal(t, "ca.pem", *tls.CaFile)
	assert.Nil(t, tls.Insecure)
}

func spanGRPC(e xotelconf.SpanExporter) (string, *xotelconf.GrpcTls, []xotelconf.NameStringValuePair, bool) {
	if e.OTLPGrpc == nil {
		return "", nil, nil, false
	}
	return *e.OTLPGrpc.Endpoint, e.OTLPGrpc.Tls, e.OTLPGrpc.Headers, e.OTLPHttp == nil
}

func logGRPC(e xotelconf.LogRecordExporter) (string, *xotelconf.GrpcTls, []xotelconf.NameStringValuePair, bool) {
	if e.OTLPGrpc == nil {
		return "", nil, nil, false
	}
	return *e.OTLPGrpc.Endpoint, e.OTLPGrpc.Tls, e.OTLPGrpc.Headers, e.OTLPHttp == nil
}

func metricGRPC(e xotelconf.PushMetricExporter) (string, *xotelconf.GrpcTls, []xotelconf.NameStringValuePair, bool) {
	if e.OTLPGrpc == nil {
		return "", nil, nil, false
	}
	return *e.OTLPGrpc.Endpoint, e.OTLPGrpc.Tls, e.OTLPGrpc.Headers, e.OTLPHttp == nil
}

func TestUnmarshalGRPCExportersV020ToV120(t *testing.T) {
	insecure, secure := grpcExporterInputs(map[string]any{"key1": "value1"})

	t.Run("traces", func(t *testing.T) {
		cm := confmap.NewFromStringMap(map[string]any{"processors": []any{
			map[string]any{"batch": map[string]any{"exporter": insecure}},
			map[string]any{"simple": map[string]any{"exporter": secure}},
		}})
		var cfg TracesConfigV120
		require.NoError(t, cm.Unmarshal(&cfg))
		assert.True(t, cfg.MigratedFromV02)
		assert.False(t, cfg.MigratedFromV03)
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
		assert.True(t, cfg.MigratedFromV02)
		assert.False(t, cfg.MigratedFromV03)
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
		assert.True(t, cfg.MigratedFromV02)
		assert.False(t, cfg.MigratedFromV03)
		require.Len(t, cfg.Processors, 2)
		requireGRPCExporters(t, cfg.Processors[0].Batch.Exporter, cfg.Processors[1].Simple.Exporter, logGRPC)
	})
}
