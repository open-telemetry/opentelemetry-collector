// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcoltest

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/xreceiver"
	"go.opentelemetry.io/collector/service/pipelines"
)

func TestLoadConfig(t *testing.T) {
	factories, err := NopFactories()
	require.NoError(t, err)

	cfg, err := LoadConfig(filepath.Join("testdata", "config.yaml"), factories)
	require.NoError(t, err)

	// Verify extensions.
	require.Len(t, cfg.Extensions, 2)
	assert.Contains(t, cfg.Extensions, component.MustNewID("nop"))
	assert.Contains(t, cfg.Extensions, component.MustNewIDWithName("nop", "myextension"))

	// Verify receivers
	require.Len(t, cfg.Receivers, 2)
	assert.Contains(t, cfg.Receivers, component.MustNewID("nop"))
	assert.Contains(t, cfg.Receivers, component.MustNewIDWithName("nop", "myreceiver"))

	// Verify exporters
	assert.Len(t, cfg.Exporters, 2)
	assert.Contains(t, cfg.Exporters, component.MustNewID("nop"))
	assert.Contains(t, cfg.Exporters, component.MustNewIDWithName("nop", "myexporter"))

	// Verify procs
	assert.Len(t, cfg.Processors, 2)
	assert.Contains(t, cfg.Processors, component.MustNewID("nop"))
	assert.Contains(t, cfg.Processors, component.MustNewIDWithName("nop", "myprocessor"))

	// Verify connectors
	assert.Len(t, cfg.Connectors, 1)
	assert.Contains(t, cfg.Connectors, component.MustNewIDWithName("nop", "myconnector"))

	// Verify service.
	require.Len(t, cfg.Service.Extensions, 1)
	assert.Contains(t, cfg.Service.Extensions, component.MustNewID("nop"))
	require.Len(t, cfg.Service.Pipelines, 1)
	assert.Equal(t,
		&pipelines.PipelineConfig{
			Receivers:  []component.ID{component.MustNewID("nop")},
			Processors: []component.ID{component.MustNewID("nop")},
			Exporters:  []component.ID{component.MustNewID("nop")},
		},
		cfg.Service.Pipelines[pipeline.NewID(pipeline.SignalTraces)],
		"Did not load pipeline config correctly")

	// Verify telemetry
	assert.Equal(t, struct{}{}, cfg.Service.Telemetry)
}

func TestLoadConfig_DefaultNopTelemetry(t *testing.T) {
	factories, err := NopFactories()
	require.NoError(t, err)
	factories.Telemetry = nil

	cfg, err := LoadConfig(filepath.Join("testdata", "config.yaml"), factories)
	require.NoError(t, err)

	assert.Equal(t, struct{}{}, cfg.Service.Telemetry)
}

func TestLoadConfigAndValidate(t *testing.T) {
	factories, err := NopFactories()
	require.NoError(t, err)

	cfgValidate, errValidate := LoadConfigAndValidate(filepath.Join("testdata", "config.yaml"), factories)
	require.NoError(t, errValidate)

	cfg, errLoad := LoadConfig(filepath.Join("testdata", "config.yaml"), factories)
	require.NoError(t, errLoad)

	assert.Equal(t, cfg, cfgValidate)
}

func TestLoadConfigAndValidateReceiverExtensions(t *testing.T) {
	factories, err := NopFactories()
	require.NoError(t, err)
	errInvalid := errors.New("invalid extension reference")
	var validated []component.Config
	f := xreceiver.NewFactory(component.MustNewType("nop"),
		func() component.Config { return &struct{}{} },
		xreceiver.WithValidateWithExtensions(func(cfg component.Config, resolve func(component.ID) (component.Config, bool)) error {
			validated = append(validated, cfg)
			_, ok := resolve(component.MustNewID("nop"))
			assert.True(t, ok)
			_, ok = resolve(component.MustNewIDWithName("nop", "myextension"))
			assert.False(t, ok)
			return errInvalid
		}))
	factories.Receivers = map[component.Type]receiver.Factory{f.Type(): f}

	cfg, err := LoadConfigAndValidate(filepath.Join("testdata", "config.yaml"), factories)
	require.ErrorIs(t, err, errInvalid)
	require.EqualError(t, err, "receivers::nop: invalid extension reference")
	require.Len(t, validated, 1)
	assert.Same(t, cfg.Receivers[component.MustNewID("nop")], validated[0])
}

type invalidConfig struct{}

var errInvalidConfig = errors.New("invalid config")

func (*invalidConfig) Validate() error {
	return errInvalidConfig
}

func TestLoadConfigAndValidateSkipsReceiverExtensionsOnInvalidConfig(t *testing.T) {
	factories, err := NopFactories()
	require.NoError(t, err)
	called := false
	f := xreceiver.NewFactory(component.MustNewType("nop"),
		func() component.Config { return &invalidConfig{} },
		xreceiver.WithValidateWithExtensions(func(component.Config, func(component.ID) (component.Config, bool)) error {
			called = true
			return nil
		}))
	factories.Receivers = map[component.Type]receiver.Factory{f.Type(): f}

	_, err = LoadConfigAndValidate(filepath.Join("testdata", "config.yaml"), factories)
	require.ErrorIs(t, err, errInvalidConfig)
	assert.False(t, called)
}

func TestLoadConfigEnv(t *testing.T) {
	factories, err := NopFactories()
	require.NoError(t, err)

	for _, tt := range []struct {
		file string
	}{
		{file: filepath.Join("testdata", "config_env.yaml")},
		{file: filepath.Join("testdata", "config_default_scheme.yaml")},
	} {
		t.Run(tt.file, func(t *testing.T) {
			t.Setenv("RECEIVERS", "[nop]")
			cfg, err := LoadConfigAndValidate(tt.file, factories)
			require.NoError(t, err)

			assert.Equal(t, []component.ID{component.MustNewID("nop")}, cfg.Service.Pipelines[pipeline.NewID(pipeline.SignalTraces)].Receivers)
		})
	}
}
