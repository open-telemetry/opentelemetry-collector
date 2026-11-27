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

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/featuregate"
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
				assert.Contains(t, stderr.String(), "otelcol.component.id")
				if tt.createErr != nil {
					assert.Contains(t, stderr.String(), "exporter creation failed")
				}
			} else {
				assert.NotContains(t, stderr.String(), "deprecated exporter configuration")
				assert.NotContains(t, stderr.String(), "exporter creation failed")
			}
			assert.NotContains(t, stderr.String(), "validation debug message")
			assert.NotContains(t, stderr.String(), "validation info message")
			assert.Empty(t, stdout.String())
		})
	}
}

type validateTestExporter struct {
	exporter.Traces
	started *bool
}

func (e *validateTestExporter) Start(context.Context, component.Host) error {
	*e.started = true
	return nil
}
