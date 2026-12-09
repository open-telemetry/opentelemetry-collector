// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelconftelemetry // import "go.opentelemetry.io/collector/service/telemetry"

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	xotelconf "go.opentelemetry.io/contrib/otelconf/x"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	semconv "go.opentelemetry.io/otel/semconv/v1.40.0"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	internalTelemetry "go.opentelemetry.io/collector/internal/telemetry"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.opentelemetry.io/collector/service/internal/componentattribute"
	"go.opentelemetry.io/collector/service/telemetry"
	"go.opentelemetry.io/collector/service/telemetry/otelconftelemetry/internal/migration"
)

const (
	version       = "1.2.3"
	service       = "test-service"
	testAttribute = "test-attribute"
	testValue     = "test-value"
)

func TestCreateLogger(t *testing.T) {
	tests := []struct {
		name         string
		wantCoreType any
		wantErr      error
		cfg          Config
	}{
		{
			name:    "no log config",
			cfg:     Config{},
			wantErr: errors.New("no encoder name specified"),
		},
		{
			name: "log config with invalid processors",
			cfg: Config{
				Logs: LogsConfig{
					Level:             zapcore.DebugLevel,
					Development:       true,
					Encoding:          "console",
					DisableCaller:     true,
					DisableStacktrace: true,
					InitialFields:     map[string]any{"fieldKey": "filed-value"},
					Processors: []xotelconf.LogRecordProcessor{
						{
							Batch: &xotelconf.BatchLogRecordProcessor{
								Exporter: xotelconf.LogRecordExporter{
									/* no exporter configured */
								},
							},
						},
					},
				},
			},
			wantErr: errors.New("no valid log exporter"),
		},
		{
			name: "log config with no processors",
			cfg: Config{
				Logs: LogsConfig{
					Level:             zapcore.DebugLevel,
					Development:       true,
					Encoding:          "console",
					DisableCaller:     true,
					DisableStacktrace: true,
					InitialFields:     map[string]any{"fieldKey": "filed-value"},
				},
			},
		},
		{
			name: "log config with processors",
			cfg: Config{
				Logs: LogsConfig{
					Level:             zapcore.DebugLevel,
					Development:       true,
					Encoding:          "console",
					DisableCaller:     true,
					DisableStacktrace: true,
					InitialFields:     map[string]any{"fieldKey": "filed-value"},
					Processors: []xotelconf.LogRecordProcessor{
						{
							Batch: &xotelconf.BatchLogRecordProcessor{
								Exporter: xotelconf.LogRecordExporter{
									Console: xotelconf.ConsoleExporter{},
								},
							},
						},
					},
				},
			},
		},
		{
			name: "log config with sampling",
			cfg: Config{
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
					OutputPaths:       []string{"stderr"},
					ErrorOutputPaths:  []string{"stderr"},
					DisableCaller:     false,
					DisableStacktrace: false,
					InitialFields:     map[string]any(nil),
				},
			},
		},
		{
			name: "log config with `disable_resource_attributes` enabled",
			cfg: Config{
				Logs: LogsConfig{
					Level:              zapcore.InfoLevel,
					Development:        false,
					Encoding:           "console",
					OutputPaths:        []string{"stderr"},
					ErrorOutputPaths:   []string{"stderr"},
					DisableCaller:      false,
					DisableStacktrace:  false,
					InitialFields:      map[string]any(nil),
					DisableZapResource: true,
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			buildInfo := component.BuildInfo{}
			factory := NewFactory()
			resource, _, err := factory.CreateResource(context.Background(), telemetry.Settings{BuildInfo: buildInfo}, &tt.cfg)
			require.NoError(t, err)

			_, provider, err := factory.CreateLogger(
				context.Background(), telemetry.LoggerSettings{
					Settings:       telemetry.Settings{BuildInfo: buildInfo, Resource: &resource},
					BuildZapLogger: zap.Config.Build,
				}, &tt.cfg,
			)
			if tt.wantErr != nil {
				require.ErrorContains(t, err, tt.wantErr.Error())
			} else {
				require.NoError(t, err)
				require.NoError(t, provider.Shutdown(context.Background()))
			}
		})
	}
}

func TestCreateLogger_MissingResource(t *testing.T) {
	cfg := createDefaultConfig().(*Config)

	_, shutdown, err := createLogger(t.Context(), telemetry.LoggerSettings{
		BuildZapLogger: zap.Config.Build,
	}, cfg)
	require.ErrorIs(t, err, errMissingCollectorResource)
	assert.Nil(t, shutdown)
}

func TestCreateLogger_BuildZapLoggerError(t *testing.T) {
	cfg := createDefaultConfig().(*Config)
	resource, _, err := createResource(t.Context(), telemetry.Settings{}, cfg)
	require.NoError(t, err)

	_, shutdown, err := createLogger(t.Context(), telemetry.LoggerSettings{
		Settings: telemetry.Settings{Resource: &resource},
		BuildZapLogger: func(zap.Config, ...zap.Option) (*zap.Logger, error) {
			return nil, assert.AnError
		},
	}, cfg)
	require.ErrorIs(t, err, assert.AnError)
	assert.Nil(t, shutdown)
}

func TestCreateLoggerWithResource(t *testing.T) {
	tests := []struct {
		name           string
		buildInfo      component.BuildInfo
		resourceConfig migration.ResourceConfigV120
		wantFields     map[string]string
		wantSchemaURL  string
		setConfig      func(cfg *Config)
	}{
		{
			name: "auto-populated fields only",
			buildInfo: component.BuildInfo{
				Command: "mycommand",
				Version: "1.0.0",
			},
			resourceConfig: migration.ResourceConfigV120{},
			wantFields: map[string]string{
				"service.name":        "mycommand",
				"service.version":     "1.0.0",
				"service.instance.id": "",
			},
		},
		{
			name: "override service.name",
			buildInfo: component.BuildInfo{
				Command: "mycommand",
				Version: "1.0.0",
			},
			resourceConfig: migration.ResourceConfigV120{
				Resource: xotelconf.Resource{
					Attributes: []xotelconf.AttributeNameValue{
						{Name: "service.name", Value: "custom-service"},
					},
				},
			},
			wantFields: map[string]string{
				"service.name":        "custom-service",
				"service.version":     "1.0.0",
				"service.instance.id": "",
			},
		},
		{
			name: "override service.version",
			buildInfo: component.BuildInfo{
				Command: "mycommand",
				Version: "1.0.0",
			},
			resourceConfig: migration.ResourceConfigV120{
				Resource: xotelconf.Resource{
					Attributes: []xotelconf.AttributeNameValue{
						{Name: "service.version", Value: "2.0.0"},
					},
				},
			},
			wantFields: map[string]string{
				"service.name":        "mycommand",
				"service.version":     "2.0.0",
				"service.instance.id": "",
			},
		},
		{
			name: "custom field with auto-populated",
			buildInfo: component.BuildInfo{
				Command: "mycommand",
				Version: "1.0.0",
			},
			resourceConfig: migration.ResourceConfigV120{
				Resource: xotelconf.Resource{
					Attributes: []xotelconf.AttributeNameValue{
						{Name: "custom.field", Value: "custom-value"},
					},
				},
			},
			wantFields: map[string]string{
				"service.name":        "mycommand",
				"service.version":     "1.0.0",
				"service.instance.id": "", // Just check presence
				"custom.field":        "custom-value",
			},
		},
		{
			name:           "resource with no attributes",
			buildInfo:      component.BuildInfo{},
			resourceConfig: migration.ResourceConfigV120{},
			wantFields: map[string]string{
				// A random UUID is injected for service.instance.id by default
				"service.instance.id": "", // Just check presence
			},
		},
		{
			name: "validate `DisableResourceAttributes=true` shouldn't add resource fields",
			buildInfo: component.BuildInfo{
				Command: "mycommand",
				Version: "1.0.0",
			},
			resourceConfig: migration.ResourceConfigV120{},
			wantFields:     map[string]string{},
			setConfig: func(cfg *Config) {
				cfg.Logs.DisableZapResource = true
			},
		},
		{
			name: "schema URL is propagated",
			buildInfo: component.BuildInfo{
				Command: "mycommand",
				Version: "1.0.0",
			},
			resourceConfig: migration.ResourceConfigV120{
				Resource: xotelconf.Resource{
					SchemaUrl: new(semconv.SchemaURL),
				},
			},
			wantFields: map[string]string{
				"service.name":        "mycommand",
				"service.version":     "1.0.0",
				"service.instance.id": "",
			},
			wantSchemaURL: string(semconv.SchemaURL),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core, observedLogs := observer.New(zapcore.DebugLevel)

			cfg := &Config{
				Logs: LogsConfig{
					Level:    zapcore.InfoLevel,
					Encoding: "json",
				},
				Resource: tt.resourceConfig,
			}
			if tt.setConfig != nil {
				tt.setConfig(cfg)
			}

			resource, schemaURL, err := createResource(t.Context(), telemetry.Settings{BuildInfo: tt.buildInfo}, cfg)
			require.NoError(t, err)
			assert.Equal(t, tt.wantSchemaURL, schemaURL)

			set := telemetry.LoggerSettings{
				Settings: telemetry.Settings{BuildInfo: tt.buildInfo, Resource: &resource, SchemaURL: schemaURL},
				BuildZapLogger: func(zap.Config, ...zap.Option) (*zap.Logger, error) {
					// Redirect logs to the observer core
					return zap.New(core), nil
				},
			}

			logger, loggerProvider, err := createLogger(t.Context(), set, cfg)
			require.NoError(t, err)
			defer func() {
				assert.NoError(t, loggerProvider.Shutdown(t.Context()))
			}()

			logger.Info("Test log message")
			require.Len(t, observedLogs.All(), 1)

			entry := observedLogs.All()[0]
			// treat empty map as "no expected fields"
			if len(tt.wantFields) == 0 {
				assert.Empty(t, entry.Context)
				return
			}

			assert.Equal(t, "resource", entry.Context[0].Key)
			dict := entry.Context[0].Interface.(zapcore.ObjectMarshaler)
			enc := zapcore.NewMapObjectEncoder()
			require.NoError(t, dict.MarshalLogObject(enc))

			// Verify all expected fields
			for k, v := range tt.wantFields {
				if k == "service.instance.id" {
					// For service.instance.id just verify it exists since it's auto-generated
					assert.Contains(t, enc.Fields, k)
				} else {
					assert.Equal(t, v, enc.Fields[k])
				}
			}
		})
	}
}

func TestCreateLoggerWarnsOnLegacyResourceAttributes(t *testing.T) {
	core, observedLogs := observer.New(zapcore.DebugLevel)
	cfg := &Config{
		Logs: LogsConfig{
			Level:    zapcore.InfoLevel,
			Encoding: "json",
		},
		Resource: migration.ResourceConfigV120{
			LegacyAttributes: map[string]any{
				"service.name": nil,
				"legacy.attr":  "value",
			},
		},
	}

	resource, _, err := createResource(t.Context(), telemetry.Settings{}, cfg)
	require.NoError(t, err)

	set := telemetry.LoggerSettings{
		Settings: telemetry.Settings{Resource: &resource},
		BuildZapLogger: func(zap.Config, ...zap.Option) (*zap.Logger, error) {
			return zap.New(core), nil
		},
	}

	_, shutdown, err := createLogger(t.Context(), set, cfg)
	require.NoError(t, err)
	defer func() {
		assert.NoError(t, shutdown.Shutdown(t.Context()))
	}()

	logs := observedLogs.All()
	require.NotEmpty(t, logs)
	first := logs[0]
	assert.Equal(t, zapcore.WarnLevel, first.Level)
	assert.Contains(t, first.Message, "legacy service.telemetry.resource inline map format")
}

func TestCreateLogger_020MigrationWarning(t *testing.T) {
	core, observedLogs := observer.New(zapcore.DebugLevel)

	cfg := &Config{
		Logs: LogsConfig{
			Level:           zapcore.InfoLevel,
			Encoding:        "json",
			MigratedFromV02: true,
		},
	}

	resource, _, err := createResource(t.Context(), telemetry.Settings{}, cfg)
	require.NoError(t, err)

	set := telemetry.LoggerSettings{
		Settings: telemetry.Settings{Resource: &resource},
		BuildZapLogger: func(zap.Config, ...zap.Option) (*zap.Logger, error) {
			return zap.New(core), nil
		},
	}

	_, loggerProvider, err := createLogger(t.Context(), set, cfg)
	require.NoError(t, err)
	defer func() {
		assert.NoError(t, loggerProvider.Shutdown(t.Context()))
	}()

	require.Equal(t, 1, observedLogs.Len())
	entry := observedLogs.All()[0]
	assert.Equal(t, zapcore.WarnLevel, entry.Level)
	assert.Equal(t, "Telemetry logs configuration is using the deprecated v0.2.0 Declarative Configuration format, please migrate to the v0.3.0 format", entry.Message)
	assert.Equal(t, "https://opentelemetry.io/docs/specs/otel/configuration/#declarative-configuration", entry.ContextMap()["url"])
}

func TestCreateLogger_NoMigrationWarning(t *testing.T) {
	core, observedLogs := observer.New(zapcore.DebugLevel)

	cfg := &Config{
		Logs: LogsConfig{
			Level:    zapcore.InfoLevel,
			Encoding: "json",
		},
	}

	resource, _, err := createResource(t.Context(), telemetry.Settings{}, cfg)
	require.NoError(t, err)

	set := telemetry.LoggerSettings{
		Settings: telemetry.Settings{Resource: &resource},
		BuildZapLogger: func(zap.Config, ...zap.Option) (*zap.Logger, error) {
			return zap.New(core), nil
		},
	}

	_, loggerProvider, err := createLogger(t.Context(), set, cfg)
	require.NoError(t, err)
	defer func() {
		assert.NoError(t, loggerProvider.Shutdown(t.Context()))
	}()

	assert.Zero(t, observedLogs.Len())
}

func TestCreateLoggerSetsOpenTelemetryErrorHandler(t *testing.T) {
	core, observedLogs := observer.New(zapcore.DebugLevel)

	cfg := &Config{
		Logs: LogsConfig{
			Level:    zapcore.InfoLevel,
			Encoding: "json",
		},
	}

	resource, _, err := createResource(t.Context(), telemetry.Settings{}, cfg)
	require.NoError(t, err)

	set := telemetry.LoggerSettings{
		Settings: telemetry.Settings{Resource: &resource},
		BuildZapLogger: func(zap.Config, ...zap.Option) (*zap.Logger, error) {
			return zap.New(core), nil
		},
	}

	_, shutdown, err := createLogger(t.Context(), set, cfg)
	require.NoError(t, err)
	defer func() {
		assert.NoError(t, shutdown.Shutdown(t.Context()))
	}()

	// Simulate an OTel SDK-internal error, e.g. a failed metric export,
	// the same way the SDK itself reports one.
	otel.Handle(errors.New("failed to upload metrics: connection refused"))

	entries := observedLogs.All()
	require.Len(t, entries, 1)
	assert.Equal(t, zapcore.ErrorLevel, entries[0].Level)
	assert.Equal(t, "OpenTelemetry internal telemetry error", entries[0].Message)
	assert.Contains(t, entries[0].ContextMap()["error"], "failed to upload metrics")
}

func TestCreateLoggerErrorHandlerDoesNotRecurse(t *testing.T) {
	core, observedLogs := observer.New(zapcore.DebugLevel)

	// A log backend that rejects every export: the SDK reports each failure
	// through the global error handler.
	exports := atomic.Int32{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		exports.Add(1)
		w.WriteHeader(http.StatusBadRequest)
	}))
	t.Cleanup(srv.Close)

	cfg := &Config{
		Logs: LogsConfig{
			Level:    zapcore.InfoLevel,
			Encoding: "json",
			// No sampling: nothing else limits how often the handler logs.
			Sampling: nil,
			// A simple processor exports synchronously, on the logging goroutine.
			Processors: []xotelconf.LogRecordProcessor{{
				Simple: &xotelconf.SimpleLogRecordProcessor{
					Exporter: xotelconf.LogRecordExporter{
						OTLPHttp: &xotelconf.OTLPHttpExporter{
							Endpoint: new(srv.URL),
						},
					},
				},
			}},
		},
	}

	resource, _, err := createResource(t.Context(), telemetry.Settings{}, cfg)
	require.NoError(t, err)

	set := telemetry.LoggerSettings{
		Settings: telemetry.Settings{Resource: &resource},
		BuildZapLogger: func(zap.Config, ...zap.Option) (*zap.Logger, error) {
			return zap.New(core), nil
		},
	}

	logger, shutdown, err := createLogger(t.Context(), set, cfg)
	require.NoError(t, err)
	defer func() {
		assert.NoError(t, shutdown.Shutdown(t.Context()))
	}()

	// The export of this record fails and is reported by the error handler.
	// The handler's own record must not be exported through the same
	// LoggerProvider, or it would fail and re-enter the handler indefinitely.
	logger.Info("Test log message")

	assert.Equal(t, int32(1), exports.Load())
	entries := observedLogs.All()
	require.Len(t, entries, 2)
	assert.Equal(t, "Test log message", entries[0].Message)
	assert.Equal(t, zapcore.ErrorLevel, entries[1].Level)
	assert.Equal(t, "OpenTelemetry internal telemetry error", entries[1].Message)
}

func TestLogger_OTLP(t *testing.T) {
	// Create a backend to receive the logs and assert the content
	receivedLogs := 0
	var expectedSchemaURL string
	var logger *zap.Logger
	logger, expectedSchemaURL = newOTLPLogger(t, zapcore.InfoLevel, func(req plogotlp.ExportRequest) {
		logs := req.Logs()
		rl := logs.ResourceLogs().At(0)

		resourceAttrs := rl.Resource().Attributes().AsRaw()
		assert.Equal(t, service, resourceAttrs["service.name"])
		assert.Equal(t, version, resourceAttrs["service.version"])
		assert.Equal(t, testValue, resourceAttrs[testAttribute])

		// Check that the schema URL is propagated to emitted OTLP logs
		assert.Equal(t, expectedSchemaURL, rl.SchemaUrl())

		// Check that the resource attributes are not duplicated in the log records
		sl := rl.ScopeLogs().At(0)
		logRecord := sl.LogRecords().At(0)
		attrs := logRecord.Attributes().AsRaw()
		assert.NotContains(t, attrs, "service.name")
		assert.NotContains(t, attrs, "service.version")
		assert.NotContains(t, attrs, testAttribute)

		receivedLogs++
	})

	const totalLogs = 10
	for range totalLogs {
		logger.Info("Test log message")
	}

	// Ensure the correct number of logs were received
	require.Equal(t, totalLogs, receivedLogs)
}

func newOTLPLogger(t *testing.T, level zapcore.Level, handler func(plogotlp.ExportRequest)) (*zap.Logger, string) {
	srv := createLogsBackend(t, "/v1/logs", handler)
	t.Cleanup(srv.Close)

	processors := []xotelconf.LogRecordProcessor{{
		Simple: &xotelconf.SimpleLogRecordProcessor{
			Exporter: xotelconf.LogRecordExporter{
				OTLPHttp: &xotelconf.OTLPHttpExporter{
					Endpoint: new(srv.URL),
				},
			},
		},
	}}

	cfg := &Config{
		Logs: LogsConfig{
			Level:      level,
			Encoding:   "json",
			Processors: processors,
			// OutputPaths is empty, so logs are only
			// written to the OTLP processor
		},
		Resource: migration.ResourceConfigV120{
			Resource: xotelconf.Resource{
				Attributes: []xotelconf.AttributeNameValue{
					{Name: "service.name", Value: service},
					{Name: "service.version", Value: version},
					{Name: testAttribute, Value: testValue},
				},
			},
		},
	}

	resource, schemaURL, err := createResource(t.Context(), telemetry.Settings{}, cfg)
	require.NoError(t, err)

	logger, shutdown, err := createLogger(t.Context(), telemetry.LoggerSettings{
		Settings:       telemetry.Settings{Resource: &resource, SchemaURL: schemaURL},
		BuildZapLogger: zap.Config.Build,
	}, cfg)
	require.NoError(t, err)
	t.Cleanup(func() {
		assert.NoError(t, shutdown.Shutdown(context.WithoutCancel(t.Context())))
	})
	return logger, schemaURL
}

func createLogsBackend(t *testing.T, endpoint string, handler func(plogotlp.ExportRequest)) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc(endpoint, func(_ http.ResponseWriter, request *http.Request) {
		body, err := io.ReadAll(request.Body)
		assert.NoError(t, err)
		defer request.Body.Close()

		// Unmarshal the protobuf body into logs
		req := plogotlp.NewExportRequest()
		err = req.UnmarshalProto(body)
		assert.NoError(t, err)

		handler(req)
	})
	return httptest.NewServer(mux)
}

func TestLogAttributeInjection(t *testing.T) {
	core, consoleLogs := observer.New(zapcore.DebugLevel)

	var otlpLogs []plogotlp.ExportRequest
	srv := createLogsBackend(t, "/v1/logs", func(req plogotlp.ExportRequest) {
		otlpLogs = append(otlpLogs, req)
	})
	t.Cleanup(srv.Close)

	cfg := &Config{
		Resource: migration.ResourceConfigV120{
			LegacyAttributes: map[string]any{
				"service.instance.id": nil,
				"service.name":        nil,
				"service.version":     nil,
			},
		},
		Logs: LogsConfig{
			Encoding: "json",
			// The SDK adds default resource attributes that would otherwise be
			// injected into every console log record.
			DisableZapResource: true,
			Processors: []xotelconf.LogRecordProcessor{{
				Simple: &xotelconf.SimpleLogRecordProcessor{
					Exporter: xotelconf.LogRecordExporter{
						OTLPHttp: &xotelconf.OTLPHttpExporter{
							// Send OTLP logs to the mock backend
							Endpoint: new(srv.URL),
						},
					},
				},
			}},
		},
	}

	resource, _, err := createResource(t.Context(), telemetry.Settings{}, cfg)
	require.NoError(t, err)

	set := telemetry.LoggerSettings{
		Settings: telemetry.Settings{Resource: &resource},
		BuildZapLogger: func(zap.Config, ...zap.Option) (*zap.Logger, error) {
			// Redirect console logs to the observer core
			return zap.New(core), nil
		},
	}

	sourceLogger, loggerProvider, err := createLogger(t.Context(), set, cfg)
	require.NoError(t, err)
	defer func() {
		assert.NoError(t, loggerProvider.Shutdown(t.Context()))
	}()
	consoleLogs.TakeAll()

	ts := componenttest.NewNopTelemetrySettings()
	ts.Logger = sourceLogger
	ts = componentattribute.TelemetrySettingsWithAttributes(ts, attribute.NewSet(
		attribute.String("injected1", "val"),
		attribute.String("injected2", "val"),
	))
	ts.Logger = ts.Logger.With(zap.String("after", "val"))

	fields, scope := checkScopes(t, ts.Logger, consoleLogs, &otlpLogs)
	assert.JSONEq(t, `{"injected1":"val","injected2":"val","after":"val","manual":"val"}`, fields)
	assert.JSONEq(t, `{"injected1":"val","injected2":"val"}`, scope)

	ts = internalTelemetry.DropInjectedAttributes(ts, "injected1")

	fields, scope = checkScopes(t, ts.Logger, consoleLogs, &otlpLogs)
	assert.JSONEq(t, `{"injected2":"val","after":"val","manual":"val"}`, fields)
	assert.JSONEq(t, `{"injected2":"val"}`, scope)
}

func checkScopes(t *testing.T, logger *zap.Logger, consoleLogs *observer.ObservedLogs, otlpLogs *[]plogotlp.ExportRequest) (string, string) {
	logger.Info("Test log message", zap.String("manual", "val"))

	require.Len(t, consoleLogs.All(), 1)
	log := consoleLogs.TakeAll()[0]
	enc := zapcore.NewJSONEncoder(zapcore.EncoderConfig{})
	fieldsBuf, err := enc.EncodeEntry(log.Entry, log.Context)
	require.NoError(t, err)
	fieldsStr := strings.TrimSuffix(fieldsBuf.String(), "\n")

	require.NotEmpty(t, *otlpLogs)
	var req plogotlp.ExportRequest
	for _, candidate := range *otlpLogs {
		rls := candidate.Logs().ResourceLogs()
		if rls.Len() == 0 {
			continue
		}
		sls := rls.At(0).ScopeLogs()
		if sls.Len() == 0 || sls.At(0).LogRecords().Len() == 0 {
			continue
		}
		if sls.At(0).LogRecords().At(0).Body().AsString() == "Test log message" {
			req = candidate
			break
		}
	}
	*otlpLogs = nil
	require.NotEqual(t, 0, req.Logs().ResourceLogs().Len(), "expected exported OTLP log for Test log message")
	rls := req.Logs().ResourceLogs()
	require.Equal(t, 1, rls.Len())
	sls := rls.At(0).ScopeLogs()
	require.Equal(t, 1, sls.Len())
	attrs := sls.At(0).Scope().Attributes()
	scopeBuf, err := json.Marshal(attrs.AsRaw())
	require.NoError(t, err)
	scopeStr := string(scopeBuf)

	return fieldsStr, scopeStr
}

func TestCreateLogger_030MigrationWarning(t *testing.T) {
	// The v0.3.0 warning is only emitted once the v1Schema gate is enabled, so
	// that users are not nagged while the legacy schema is still the default.
	for name, tc := range map[string]struct {
		gate     bool
		wantWarn bool
	}{
		"gate enabled warns":        {gate: true, wantWarn: true},
		"gate disabled stays quiet": {gate: false, wantWarn: false},
	} {
		t.Run(name, func(t *testing.T) {
			setV1SchemaGate(t, tc.gate)
			core, observedLogs := observer.New(zapcore.DebugLevel)

			cfg := &Config{
				Logs: LogsConfig{
					Level:           zapcore.InfoLevel,
					Encoding:        "json",
					MigratedFromV03: true,
				},
			}
			resource, _, err := createResource(t.Context(), telemetry.Settings{}, cfg)
			require.NoError(t, err)

			set := telemetry.LoggerSettings{
				Settings: telemetry.Settings{Resource: &resource},
				BuildZapLogger: func(zap.Config, ...zap.Option) (*zap.Logger, error) {
					return zap.New(core), nil
				},
			}
			_, loggerProvider, err := createLogger(t.Context(), set, cfg)
			require.NoError(t, err)
			defer func() {
				assert.NoError(t, loggerProvider.Shutdown(t.Context()))
			}()

			if !tc.wantWarn {
				assert.Zero(t, observedLogs.Len())
				return
			}
			require.Equal(t, 1, observedLogs.Len())
			entry := observedLogs.All()[0]
			assert.Equal(t, zapcore.WarnLevel, entry.Level)
			assert.Equal(t, "Telemetry logs configuration is using the deprecated v0.3.0 Declarative Configuration format, please migrate to the v1.2.0 format", entry.Message)
			assert.Equal(t, "https://opentelemetry.io/docs/specs/otel/configuration/#declarative-configuration", entry.ContextMap()["url"])
		})
	}
}
