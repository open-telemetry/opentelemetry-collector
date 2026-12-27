// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol

import (
	"bytes"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/receiver/xreceiver"
	"go.opentelemetry.io/collector/service/pipelines"
)

func validatingReceiverFactories(validate xreceiver.ValidateWithExtensionsFunc) map[component.Type]receiver.Factory {
	f := xreceiver.NewFactory(component.MustNewType("nop"),
		func() component.Config { return &errConfig{} },
		xreceiver.WithValidateWithExtensions(validate))
	return map[component.Type]receiver.Factory{f.Type(): f}
}

func TestValidateReceiverExtensions(t *testing.T) {
	cfg := generateConfig()
	id := component.MustNewIDWithName("nop", "named")
	ext := &errConfig{}
	cfg.Extensions[id] = ext
	cfg.Service.Extensions = append(cfg.Service.Extensions, id)
	rcv := cfg.Receivers[component.MustNewID("nop")]
	factories := validatingReceiverFactories(func(got component.Config, resolve func(component.ID) (component.Config, bool)) error {
		require.Same(t, rcv, got)
		gotExt, ok := resolve(id)
		require.True(t, ok)
		require.Same(t, ext, gotExt)
		return errInvalidRecvConfig
	})
	err := validateReceiverExtensions(cfg, factories)
	require.ErrorIs(t, err, errInvalidRecvConfig)
	require.EqualError(t, err, "receivers::nop: invalid receiver config")
}

func TestValidateReceiverExtensionsIgnoresDisabledExtensions(t *testing.T) {
	cfg := generateConfig()
	id := component.MustNewIDWithName("nop", "disabled")
	cfg.Extensions[id] = &errConfig{}
	called := false
	factories := validatingReceiverFactories(func(_ component.Config, resolve func(component.ID) (component.Config, bool)) error {
		called = true
		got, ok := resolve(id)
		require.False(t, ok)
		require.Nil(t, got)
		return nil
	})
	require.NoError(t, validateReceiverExtensions(cfg, factories))
	require.True(t, called)
}

func TestValidateReceiverExtensionsOnlyPipelineReceivers(t *testing.T) {
	cfg := generateConfig()
	used := cfg.Receivers[component.MustNewID("nop")]
	cfg.Receivers[component.MustNewIDWithName("nop", "unused")] = &errConfig{}
	cfg.Service.Pipelines[pipeline.NewID(pipeline.SignalMetrics)] = &pipelines.PipelineConfig{
		Receivers: []component.ID{component.MustNewID("nop")},
		Exporters: []component.ID{component.MustNewID("nop")},
	}
	calls := 0
	factories := validatingReceiverFactories(func(got component.Config, _ func(component.ID) (component.Config, bool)) error {
		calls++
		require.Same(t, used, got)
		return nil
	})
	require.NoError(t, validateReceiverExtensions(cfg, factories))
	require.Equal(t, 1, calls)
}

func TestValidateReceiverExtensionsDeterministicOrder(t *testing.T) {
	factories := validatingReceiverFactories(func(component.Config, func(component.ID) (component.Config, bool)) error {
		return errInvalidRecvConfig
	})
	for range 20 {
		cfg := generateConfig()
		a := component.MustNewIDWithName("nop", "a")
		b := component.MustNewIDWithName("nop", "b")
		cfg.Receivers[a] = &errConfig{}
		cfg.Receivers[b] = &errConfig{}
		cfg.Service.Pipelines[pipeline.NewID(pipeline.SignalTraces)].Receivers = []component.ID{b}
		cfg.Service.Pipelines[pipeline.NewID(pipeline.SignalMetrics)] = &pipelines.PipelineConfig{
			Receivers: []component.ID{b, a},
			Exporters: []component.ID{component.MustNewID("nop")},
		}
		require.EqualError(t, validateReceiverExtensions(cfg, factories), "receivers::nop/a: invalid receiver config")
	}
}

func TestValidateReceiverExtensionsWithoutHook(t *testing.T) {
	cfg := generateConfig()
	factories, err := nopFactories()
	require.NoError(t, err)
	require.NoError(t, validateReceiverExtensions(cfg, factories.Receivers))
}

func TestValidateReceiverExtensionsWrappedFactory(t *testing.T) {
	cfg := generateConfig()
	f := validatingReceiverFactories(func(component.Config, func(component.ID) (component.Config, bool)) error {
		return errInvalidRecvConfig
	})[component.MustNewType("nop")].(xreceiver.Factory)

	// A wrapper that forwards the validator keeps the hook.
	forwarding := struct {
		xreceiver.Factory
		xreceiver.ExtensionsValidator
	}{f, f.(xreceiver.ExtensionsValidator)}
	err := validateReceiverExtensions(cfg, map[component.Type]receiver.Factory{f.Type(): forwarding})
	require.ErrorIs(t, err, errInvalidRecvConfig)

	// A wrapper that implements xreceiver.Factory without the validator is skipped.
	wrapped := struct{ xreceiver.Factory }{f}
	require.NoError(t, validateReceiverExtensions(cfg, map[component.Type]receiver.Factory{f.Type(): wrapped}))

	// A wrapper that embeds only receiver.Factory hides the hook.
	opaque := struct{ receiver.Factory }{f}
	require.NoError(t, validateReceiverExtensions(cfg, map[component.Type]receiver.Factory{f.Type(): opaque}))
}

func TestCollectorValidatesReceiverExtensions(t *testing.T) {
	newCol := func(t *testing.T) *Collector {
		factories, err := nopFactories()
		require.NoError(t, err)
		factories.Receivers = validatingReceiverFactories(func(component.Config, func(component.ID) (component.Config, bool)) error {
			return errInvalidRecvConfig
		})
		col, err := NewCollector(CollectorSettings{
			BuildInfo:              component.NewDefaultBuildInfo(),
			Factories:              func() (Factories, error) { return factories, nil },
			ConfigProviderSettings: newDefaultConfigProviderSettings(t, []string{filepath.Join("testdata", "otelcol-nop.yaml")}),
		})
		require.NoError(t, err)
		return col
	}

	t.Run("dry_run", func(t *testing.T) {
		err := newCol(t).DryRun(t.Context())
		require.ErrorIs(t, err, errInvalidRecvConfig)
		require.EqualError(t, err, "receivers::nop: invalid receiver config")
	})

	t.Run("run", func(t *testing.T) {
		err := newCol(t).Run(t.Context())
		require.ErrorIs(t, err, errInvalidRecvConfig)
		require.EqualError(t, err, "invalid configuration: receivers::nop: invalid receiver config")
	})
}

func TestPrintConfigValidatesReceiverExtensions(t *testing.T) {
	for _, mode := range []string{"redacted", "unredacted"} {
		for _, validate := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s_validate_%t", mode, validate), func(t *testing.T) {
				factories, err := nopFactories()
				require.NoError(t, err)
				factories.Receivers = validatingReceiverFactories(func(component.Config, func(component.ID) (component.Config, bool)) error {
					return errInvalidRecvConfig
				})
				cmd := newConfigPrintSubCommand(CollectorSettings{
					Factories:              func() (Factories, error) { return factories, nil },
					ConfigProviderSettings: newDefaultConfigProviderSettings(t, []string{filepath.Join("testdata", "otelcol-nop.yaml")}),
				}, flags(featuregate.GlobalRegistry()))
				cmd.SetOut(&bytes.Buffer{})
				cmd.SetArgs([]string{"--mode", mode, fmt.Sprintf("--validate=%t", validate)})

				err = cmd.Execute()
				if validate {
					require.ErrorIs(t, err, errInvalidRecvConfig)
					require.EqualError(t, err, "invalid configuration: receivers::nop: invalid receiver config")
				} else {
					require.NoError(t, err)
				}
			})
		}
	}
}
