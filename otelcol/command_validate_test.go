// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/connector"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/receiver"
)

func TestValidateSubCommandNoConfig(t *testing.T) {
	cmd := newValidateSubCommand(CollectorSettings{Factories: nopFactories}, flags(featuregate.GlobalRegistry()))
	err := cmd.Execute()
	require.ErrorContains(t, err, "at least one config flag must be provided")
}

func TestValidateSubCommandInvalidComponents(t *testing.T) {
	filePath := filepath.Join("testdata", "otelcol-invalid-components.yaml")
	fileProvider := newFakeProvider("file", func(_ context.Context, _ string, _ confmap.WatcherFunc) (*confmap.Retrieved, error) {
		return confmap.NewRetrieved(newConfFromFile(t, filePath))
	})
	cmd := newValidateSubCommand(CollectorSettings{Factories: nopFactories, ConfigProviderSettings: ConfigProviderSettings{
		ResolverSettings: confmap.ResolverSettings{
			URIs:              []string{filePath},
			ProviderFactories: []confmap.ProviderFactory{fileProvider},
			DefaultScheme:     "file",
		},
	}}, flags(featuregate.GlobalRegistry()))
	err := cmd.Execute()
	require.ErrorContains(t, err, "unknown type: \"nosuchprocessor\"")
}

func TestValidateSubCommandInvalidArguments(t *testing.T) {
	for _, tt := range []struct {
		name    string
		args    []string
		wantErr string
	}{
		{name: "missing_config", args: []string{"--show-warnings"}, wantErr: "at least one config flag must be provided"},
		{name: "invalid_boolean", args: []string{"--show-warnings=invalid"}, wantErr: "invalid argument"},
		{name: "unexpected_argument", args: []string{"--show-warnings", "unexpected"}, wantErr: "accepts 0 arg(s)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			factoriesCalled := false
			cmd := newValidateSubCommand(CollectorSettings{Factories: func() (Factories, error) {
				factoriesCalled = true
				return nopFactories()
			}}, flags(featuregate.GlobalRegistry()))
			var output bytes.Buffer
			cmd.SetOut(&output)
			cmd.SetErr(&output)
			cmd.SetArgs(tt.args)
			require.ErrorContains(t, cmd.Execute(), tt.wantErr)
			assert.False(t, factoriesCalled)
		})
	}
}

func TestValidateSubCommandShowWarnings(t *testing.T) {
	for _, tt := range []struct {
		name         string
		args         []string
		showWarnings bool
		createErr    error
	}{
		{name: "default"},
		{name: "disabled", args: []string{"--show-warnings=false"}},
		{name: "enabled", args: []string{"--show-warnings"}, showWarnings: true},
		{name: "explicitly_enabled", args: []string{"--show-warnings=true"}, showWarnings: true},
		{name: "creation_error_default", createErr: errors.New("cannot create exporter")},
		{name: "creation_error_enabled", args: []string{"--show-warnings"}, showWarnings: true, createErr: errors.New("cannot create exporter")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			created, started := false, false
			factory := exporter.NewFactory(
				exportertest.NopType,
				func() component.Config { return &struct{}{} },
				exporter.WithTraces(func(ctx context.Context, set exporter.Settings, cfg component.Config) (exporter.Traces, error) {
					created = true
					set.Logger.Debug("validation debug message")
					set.Logger.Info("validation info message")
					set.Logger.Warn("deprecated exporter configuration")
					set.Logger.Error("validation error message")
					if tt.createErr != nil {
						set.Logger.Error("exporter creation failed")
						return nil, tt.createErr
					}
					exp, err := exportertest.NewNopFactory().CreateTraces(ctx, set, cfg)
					return &validateTestExporter{Traces: exp, started: &started}, err
				}, component.StabilityLevelStable),
			)
			fileProvider := newFakeProvider("file", func(context.Context, string, confmap.WatcherFunc) (*confmap.Retrieved, error) {
				return confmap.NewRetrieved(map[string]any{
					"receivers": map[string]any{"nop": nil},
					"exporters": map[string]any{"nop": nil},
					"service": map[string]any{
						"pipelines": map[string]any{
							"traces": map[string]any{"receivers": []any{"nop"}, "exporters": []any{"nop"}},
						},
					},
				})
			})
			cmd := NewCommand(CollectorSettings{
				Factories: func() (Factories, error) {
					factories, err := nopFactories()
					factories.Exporters[exportertest.NopType] = factory
					return factories, err
				},
				ConfigProviderSettings: ConfigProviderSettings{
					ResolverSettings: confmap.ResolverSettings{
						URIs:              []string{"file:config.yaml"},
						ProviderFactories: []confmap.ProviderFactory{fileProvider},
						DefaultScheme:     "file",
					},
				},
			})
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			cmd.SetArgs(append([]string{"validate"}, tt.args...))
			err := cmd.Execute()
			if tt.createErr != nil {
				require.ErrorIs(t, err, tt.createErr)
			} else {
				require.NoError(t, err)
			}
			assert.True(t, created)
			assert.False(t, started)
			if tt.showWarnings {
				assert.Contains(t, stderr.String(), "deprecated exporter configuration")
				assert.Contains(t, stderr.String(), "validation error message")
				assert.Contains(t, stderr.String(), "otelcol.component.id")
				if tt.createErr != nil {
					assert.Contains(t, stderr.String(), "exporter creation failed")
				}
			} else {
				assert.NotContains(t, stderr.String(), "deprecated exporter configuration")
				assert.NotContains(t, stderr.String(), "validation error message")
				assert.NotContains(t, stderr.String(), "exporter creation failed")
			}
			assert.NotContains(t, stderr.String(), "validation debug message")
			assert.NotContains(t, stderr.String(), "validation info message")
			assert.Empty(t, stdout.String())
		})
	}
}

func TestValidateSubCommandPipelineWarnings(t *testing.T) {
	for _, showWarnings := range []bool{false, true} {
		name := "default"
		if showWarnings {
			name = "enabled"
		}
		t.Run(name, func(t *testing.T) {
			observerCore, logs := observer.New(zapcore.WarnLevel)
			cmd := NewCommand(CollectorSettings{
				Factories: func() (Factories, error) {
					factories, err := nopFactories()
					if err != nil {
						return Factories{}, err
					}
					nopType := component.MustNewType("nop")
					factories.Receivers[nopType] = warningReceiverFactory{factories.Receivers[nopType]}
					factories.Processors[nopType] = warningProcessorFactory{factories.Processors[nopType]}
					factories.Connectors[nopType] = warningConnectorFactory{factories.Connectors[nopType]}
					return factories, nil
				},
				ConfigProviderSettings: newDefaultConfigProviderSettings(t, []string{filepath.Join("testdata", "otelcol-nop.yaml")}),
				LoggingOptions: []zap.Option{zap.WrapCore(func(core zapcore.Core) zapcore.Core {
					return zapcore.NewTee(core, observerCore)
				})},
			})
			var stdout, stderr bytes.Buffer
			cmd.SetOut(&stdout)
			cmd.SetErr(&stderr)
			args := []string{"validate"}
			if showWarnings {
				args = append(args, "--show-warnings")
			}
			cmd.SetArgs(args)
			require.NoError(t, cmd.Execute())
			for _, message := range []string{"receiver warning", "processor warning", "connector warning"} {
				if showWarnings {
					assert.Contains(t, stderr.String(), message)
					assert.Equal(t, 1, logs.FilterMessage(message).Len())
				} else {
					assert.NotContains(t, stderr.String(), message)
					assert.Zero(t, logs.FilterMessage(message).Len())
				}
			}
			assert.Empty(t, stdout.String())
		})
	}
}

type warningReceiverFactory struct{ receiver.Factory }

func (f warningReceiverFactory) CreateTraces(ctx context.Context, set receiver.Settings, cfg component.Config, next consumer.Traces) (receiver.Traces, error) {
	set.Logger.Warn("receiver warning")
	return f.Factory.CreateTraces(ctx, set, cfg, next)
}

type warningProcessorFactory struct{ processor.Factory }

func (f warningProcessorFactory) CreateTraces(ctx context.Context, set processor.Settings, cfg component.Config, next consumer.Traces) (processor.Traces, error) {
	set.Logger.Warn("processor warning")
	return f.Factory.CreateTraces(ctx, set, cfg, next)
}

type warningConnectorFactory struct{ connector.Factory }

func (f warningConnectorFactory) CreateTracesToLogs(ctx context.Context, set connector.Settings, cfg component.Config, next consumer.Logs) (connector.Traces, error) {
	set.Logger.Warn("connector warning")
	return f.Factory.CreateTracesToLogs(ctx, set, cfg, next)
}

type validateTestExporter struct {
	exporter.Traces
	started *bool
}

func (e *validateTestExporter) Start(context.Context, component.Host) error {
	*e.started = true
	return nil
}
