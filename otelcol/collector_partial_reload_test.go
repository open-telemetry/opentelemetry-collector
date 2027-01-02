// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package otelcol

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
	"go.uber.org/zap/zaptest/observer"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/extension"
	"go.opentelemetry.io/collector/extension/extensioncapabilities"
	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/receiver"
	"go.opentelemetry.io/collector/service/hostcapabilities"
	"go.opentelemetry.io/collector/service/telemetry"
	"go.opentelemetry.io/collector/service/telemetry/telemetrytest"
)

type countingProcessorConfig struct {
	Generation int `mapstructure:"generation"`
}

// countingProcessorFactories returns nop factories plus a processor that
// counts how many times it is created.
func countingProcessorFactories(t *testing.T, creates *atomic.Int32) Factories {
	t.Helper()
	factories, err := nopFactories()
	require.NoError(t, err)

	procType := component.MustNewType("countingproc")
	factories.Processors, err = MakeFactoryMap(processor.NewFactory(
		procType,
		func() component.Config { return &countingProcessorConfig{} },
		processor.WithTraces(func(_ context.Context, _ processor.Settings, _ component.Config, next consumer.Traces) (processor.Traces, error) {
			creates.Add(1)
			return &countingProcessor{Traces: next}, nil
		}, component.StabilityLevelStable),
	))
	require.NoError(t, err)
	return factories
}

type countingProcessor struct {
	consumer.Traces
	component.StartFunc
	component.ShutdownFunc
}

func (*countingProcessor) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{}
}

func processorReloadConf(processorGeneration int, extraExtension, extraReceiver bool) map[string]any {
	extensions := map[string]any{}
	serviceExtensions := []any{}
	if extraExtension {
		// Extensions cannot be reloaded partially.
		extensions["nop"] = map[string]any{}
		serviceExtensions = append(serviceExtensions, "nop")
	}
	receivers := map[string]any{"nop": map[string]any{}}
	pipelineReceivers := []any{"nop"}
	if extraReceiver {
		receivers["nop/b"] = map[string]any{}
		pipelineReceivers = append(pipelineReceivers, "nop/b")
	}
	return map[string]any{
		"receivers":  receivers,
		"processors": map[string]any{"countingproc": map[string]any{"generation": processorGeneration}},
		"exporters":  map[string]any{"nop": map[string]any{}},
		"extensions": extensions,
		"service": map[string]any{
			"extensions": serviceExtensions,
			"pipelines": map[string]any{
				"traces": map[string]any{
					"receivers":  pipelineReceivers,
					"processors": []any{"countingproc"},
					"exporters":  []any{"nop"},
				},
			},
		},
	}
}

func hasLog(logs *observer.ObservedLogs, msg string) bool {
	for _, entry := range logs.All() {
		if entry.Message == msg {
			return true
		}
	}
	return false
}

func TestCollectorPartialProcessorReload(t *testing.T) {
	tests := []struct {
		name          string
		receiverGate  bool
		processorGate bool
		// Config served after the initial one.
		newProcessorGeneration int
		newExtraExtension      bool
		newExtraReceiver       bool
		wantPartial            bool
	}{
		{
			name:                   "processor_change_reloads_partially",
			processorGate:          true,
			newProcessorGeneration: 1,
			wantPartial:            true,
		},
		{
			name:                   "receiver_and_processor_change_reload_partially_together",
			receiverGate:           true,
			processorGate:          true,
			newProcessorGeneration: 1,
			newExtraReceiver:       true,
			wantPartial:            true,
		},
		{
			name:                   "receiver_and_processor_change_with_receiver_gate_disabled_reload_fully",
			processorGate:          true,
			newProcessorGeneration: 1,
			newExtraReceiver:       true,
			wantPartial:            false,
		},
		{
			name:                   "processor_and_extension_change_reloads_fully",
			receiverGate:           true,
			processorGate:          true,
			newProcessorGeneration: 1,
			newExtraExtension:      true,
			wantPartial:            false,
		},
		{
			name:                   "processor_gate_disabled_reloads_fully",
			receiverGate:           true,
			newProcessorGeneration: 1,
			wantPartial:            false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := featuregate.GlobalRegistry()
			require.NoError(t, reg.Set("service.partialReload", true))
			require.NoError(t, reg.Set("service.partialReloadReceivers", tt.receiverGate))
			require.NoError(t, reg.Set("service.partialReloadProcessors", tt.processorGate))
			defer func() {
				require.NoError(t, reg.Set("service.partialReload", false))
				require.NoError(t, reg.Set("service.partialReloadReceivers", true))
				require.NoError(t, reg.Set("service.partialReloadProcessors", true))
			}()

			observerCore, observedLogs := observer.New(zapcore.InfoLevel)
			var creates atomic.Int32
			factories := countingProcessorFactories(t, &creates)
			factories.Telemetry = telemetry.NewFactory(
				func() component.Config { return fakeTelemetryConfig{} },
				telemetrytest.WithLogger(zap.New(observerCore), nil),
			)

			var reloaded atomic.Bool
			var watcher confmap.WatcherFunc
			provider := newFakeProvider("file", func(_ context.Context, _ string, w confmap.WatcherFunc) (*confmap.Retrieved, error) {
				watcher = w
				if reloaded.Load() {
					return confmap.NewRetrieved(processorReloadConf(tt.newProcessorGeneration, tt.newExtraExtension, tt.newExtraReceiver))
				}
				return confmap.NewRetrieved(processorReloadConf(0, false, false))
			})

			col, err := NewCollector(CollectorSettings{
				BuildInfo: component.NewDefaultBuildInfo(),
				Factories: func() (Factories, error) { return factories, nil },
				ConfigProviderSettings: ConfigProviderSettings{
					ResolverSettings: confmap.ResolverSettings{
						URIs:              []string{"file:cfg"},
						ProviderFactories: []confmap.ProviderFactory{provider},
					},
				},
			})
			require.NoError(t, err)

			wg := startCollector(context.Background(), t, col)
			assert.Eventually(t, func() bool {
				return StateRunning == col.GetState()
			}, 2*time.Second, 50*time.Millisecond)
			require.EqualValues(t, 1, creates.Load())

			reloaded.Store(true)
			watcher(&confmap.ChangeEvent{})

			wantMsg := "Config updated, restart service"
			if tt.wantPartial {
				wantMsg = "Config updated, performing partial reload"
			}
			assert.Eventually(t, func() bool { return hasLog(observedLogs, wantMsg) }, 2*time.Second, 50*time.Millisecond)
			assert.Eventually(t, func() bool {
				return StateRunning == col.GetState() && creates.Load() == 2
			}, 2*time.Second, 50*time.Millisecond)
			assert.Equal(t, !tt.wantPartial, hasLog(observedLogs, "Config updated, restart service"))
			assert.Equal(t, tt.wantPartial, hasLog(observedLogs, "Config updated, performing partial reload"))

			col.Shutdown()
			wg.Wait()
			assert.Equal(t, StateClosed, col.GetState())
		})
	}
}

// A pipeline fed by a connector cannot reload its processors in place, so the
// collector attempts a partial reload and falls back to a full reload.
func TestCollectorPartialProcessorReloadConnectorFedFallsBack(t *testing.T) {
	reg := featuregate.GlobalRegistry()
	require.NoError(t, reg.Set("service.partialReload", true))
	defer func() { require.NoError(t, reg.Set("service.partialReload", false)) }()

	conf := func(generation int) map[string]any {
		return map[string]any{
			"receivers":  map[string]any{"nop": map[string]any{}},
			"processors": map[string]any{"countingproc": map[string]any{"generation": generation}},
			"exporters":  map[string]any{"nop": map[string]any{}},
			"connectors": map[string]any{"nop/conn": map[string]any{}},
			"service": map[string]any{
				"pipelines": map[string]any{
					"traces/in": map[string]any{
						"receivers": []any{"nop"},
						"exporters": []any{"nop/conn"},
					},
					"traces/out": map[string]any{
						"receivers":  []any{"nop/conn"},
						"processors": []any{"countingproc"},
						"exporters":  []any{"nop"},
					},
				},
			},
		}
	}

	observerCore, observedLogs := observer.New(zapcore.InfoLevel)
	var creates atomic.Int32
	factories := countingProcessorFactories(t, &creates)
	factories.Telemetry = telemetry.NewFactory(
		func() component.Config { return fakeTelemetryConfig{} },
		telemetrytest.WithLogger(zap.New(observerCore), nil),
	)

	var reloaded atomic.Bool
	var watcher confmap.WatcherFunc
	provider := newFakeProvider("file", func(_ context.Context, _ string, w confmap.WatcherFunc) (*confmap.Retrieved, error) {
		watcher = w
		if reloaded.Load() {
			return confmap.NewRetrieved(conf(1))
		}
		return confmap.NewRetrieved(conf(0))
	})

	col, err := NewCollector(CollectorSettings{
		BuildInfo: component.NewDefaultBuildInfo(),
		Factories: func() (Factories, error) { return factories, nil },
		ConfigProviderSettings: ConfigProviderSettings{
			ResolverSettings: confmap.ResolverSettings{
				URIs:              []string{"file:cfg"},
				ProviderFactories: []confmap.ProviderFactory{provider},
			},
		},
	})
	require.NoError(t, err)

	wg := startCollector(context.Background(), t, col)
	assert.Eventually(t, func() bool {
		return StateRunning == col.GetState()
	}, 2*time.Second, 50*time.Millisecond)
	require.EqualValues(t, 1, creates.Load())

	reloaded.Store(true)
	watcher(&confmap.ChangeEvent{})

	assert.Eventually(t, func() bool { return hasLog(observedLogs, "Config updated, restart service") }, 2*time.Second, 50*time.Millisecond)
	assert.Eventually(t, func() bool {
		return StateRunning == col.GetState() && creates.Load() == 2
	}, 2*time.Second, 50*time.Millisecond)

	col.Shutdown()
	wg.Wait()
	assert.Equal(t, StateClosed, col.GetState())
}

type countingExporterConfig struct {
	Generation int `mapstructure:"generation"`
}

// countingExporterFactories returns the counting processor factories plus an
// exporter that counts how many times it is created.
func countingExporterFactories(t *testing.T, procCreates, expCreates *atomic.Int32) Factories {
	t.Helper()
	factories := countingProcessorFactories(t, procCreates)

	var err error
	factories.Exporters, err = MakeFactoryMap(exporter.NewFactory(
		component.MustNewType("countingexp"),
		func() component.Config { return &countingExporterConfig{} },
		exporter.WithTraces(func(context.Context, exporter.Settings, component.Config) (exporter.Traces, error) {
			expCreates.Add(1)
			return &nopComponent{}, nil
		}, component.StabilityLevelStable),
	))
	require.NoError(t, err)
	return factories
}

func exporterReloadConf(exporterGeneration, processorGeneration int, extraReceiver, extraExtension, exposing bool) map[string]any {
	receivers := map[string]any{"nop": map[string]any{}}
	pipelineReceivers := []any{"nop"}
	if extraReceiver {
		receivers["nop/b"] = map[string]any{}
		pipelineReceivers = append(pipelineReceivers, "nop/b")
	}
	if exposing {
		receivers["exposing"] = map[string]any{}
		pipelineReceivers = append(pipelineReceivers, "exposing")
	}
	extensions := map[string]any{}
	serviceExtensions := []any{}
	if extraExtension {
		// Extensions cannot be reloaded partially.
		extensions["nop"] = map[string]any{}
		serviceExtensions = append(serviceExtensions, "nop")
	}
	return map[string]any{
		"receivers":  receivers,
		"processors": map[string]any{"countingproc": map[string]any{"generation": processorGeneration}},
		"exporters":  map[string]any{"countingexp": map[string]any{"generation": exporterGeneration}},
		"extensions": extensions,
		"service": map[string]any{
			"extensions": serviceExtensions,
			"pipelines": map[string]any{
				"traces": map[string]any{
					"receivers":  pipelineReceivers,
					"processors": []any{"countingproc"},
					"exporters":  []any{"countingexp"},
				},
			},
		},
	}
}

// exposingReceiver gets the exporters from the host when it starts and keeps
// them, the way the Kubernetes cluster receiver does for its metadata exporters.
type exposingReceiver struct {
	component.ShutdownFunc
	exporters map[pipeline.Signal]map[component.ID]component.Component
}

func (r *exposingReceiver) Start(_ context.Context, host component.Host) error {
	//nolint:staticcheck // SA1019 the deprecated capability is what is being tested.
	r.exporters = host.(hostcapabilities.ExposeExporters).GetExporters()
	return nil
}

func withExposingReceiver(t *testing.T, factories Factories) Factories {
	t.Helper()
	exposing := receiver.NewFactory(component.MustNewType("exposing"),
		func() component.Config { return &struct{}{} },
		receiver.WithTraces(func(context.Context, receiver.Settings, component.Config, consumer.Traces) (receiver.Traces, error) {
			return &exposingReceiver{}, nil
		}, component.StabilityLevelStable),
	)
	factories.Receivers[exposing.Type()] = exposing
	return factories
}

func TestCollectorPartialExporterReload(t *testing.T) {
	tests := []struct {
		name         string
		exporterGate bool
		// Config served after the initial one.
		exporterGeneration  int
		processorGeneration int
		extraReceiver       bool
		extraExtension      bool
		// A component that was handed the exporters by the host, in both configs.
		exposing            bool
		wantPartial         bool
		wantProcessorCreate int32
		wantExporterCreate  int32
	}{
		{
			name:                "exporter_change_reloads_partially",
			exporterGate:        true,
			exporterGeneration:  1,
			wantPartial:         true,
			wantProcessorCreate: 2, // the processors of the pipeline are rebuilt around the exporter
			wantExporterCreate:  2,
		},
		{
			name:                "receiver_processor_and_exporter_changes_reload_partially_together",
			exporterGate:        true,
			exporterGeneration:  1,
			processorGeneration: 1,
			extraReceiver:       true,
			wantPartial:         true,
			wantProcessorCreate: 2,
			wantExporterCreate:  2,
		},
		{
			name:                "exporter_gate_disabled_reloads_fully",
			exporterGate:        false,
			exporterGeneration:  1,
			wantPartial:         false,
			wantProcessorCreate: 2,
			wantExporterCreate:  2,
		},
		{
			name:                "extension_change_reloads_fully",
			exporterGate:        true,
			exporterGeneration:  1,
			extraExtension:      true,
			wantPartial:         false,
			wantProcessorCreate: 2,
			wantExporterCreate:  2,
		},
		{
			name:                "exporter_change_after_a_component_got_the_exporters_reloads_fully",
			exporterGate:        true,
			exporterGeneration:  1,
			exposing:            true,
			wantPartial:         false,
			wantProcessorCreate: 2,
			wantExporterCreate:  2,
		},
		{
			name:                "processor_change_after_a_component_got_the_exporters_reloads_partially",
			exporterGate:        true,
			processorGeneration: 1,
			exposing:            true,
			wantPartial:         true,
			wantProcessorCreate: 2,
			wantExporterCreate:  1, // the exporter is not replaced
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			reg := featuregate.GlobalRegistry()
			require.NoError(t, reg.Set("service.partialReload", true))
			require.NoError(t, reg.Set("service.partialReloadExporters", tt.exporterGate))
			defer func() {
				require.NoError(t, reg.Set("service.partialReload", false))
				require.NoError(t, reg.Set("service.partialReloadExporters", true))
			}()

			observerCore, observedLogs := observer.New(zapcore.InfoLevel)
			var procCreates, expCreates atomic.Int32
			factories := withExposingReceiver(t, countingExporterFactories(t, &procCreates, &expCreates))
			factories.Telemetry = telemetry.NewFactory(
				func() component.Config { return fakeTelemetryConfig{} },
				telemetrytest.WithLogger(zap.New(observerCore), nil),
			)

			var reloaded atomic.Bool
			var watcher confmap.WatcherFunc
			provider := newFakeProvider("file", func(_ context.Context, _ string, w confmap.WatcherFunc) (*confmap.Retrieved, error) {
				watcher = w
				if reloaded.Load() {
					return confmap.NewRetrieved(exporterReloadConf(tt.exporterGeneration, tt.processorGeneration, tt.extraReceiver, tt.extraExtension, tt.exposing))
				}
				return confmap.NewRetrieved(exporterReloadConf(0, 0, false, false, tt.exposing))
			})

			col, err := NewCollector(CollectorSettings{
				BuildInfo: component.NewDefaultBuildInfo(),
				Factories: func() (Factories, error) { return factories, nil },
				ConfigProviderSettings: ConfigProviderSettings{
					ResolverSettings: confmap.ResolverSettings{
						URIs:              []string{"file:cfg"},
						ProviderFactories: []confmap.ProviderFactory{provider},
					},
				},
			})
			require.NoError(t, err)

			wg := startCollector(context.Background(), t, col)
			assert.Eventually(t, func() bool {
				return StateRunning == col.GetState()
			}, 2*time.Second, 50*time.Millisecond)
			require.EqualValues(t, 1, expCreates.Load())

			reloaded.Store(true)
			watcher(&confmap.ChangeEvent{})

			// The reload logs its outcome after the components are created, so wait for the log too.
			assert.Eventually(t, func() bool {
				return StateRunning == col.GetState() &&
					expCreates.Load() == tt.wantExporterCreate &&
					procCreates.Load() == tt.wantProcessorCreate &&
					hasLog(observedLogs, "Partial reload completed successfully") == tt.wantPartial &&
					hasLog(observedLogs, "Config updated, restart service") == !tt.wantPartial
			}, 2*time.Second, 50*time.Millisecond)
			assert.Equal(t, tt.wantPartial, hasLog(observedLogs, "Partial reload completed successfully"))
			assert.Equal(t, !tt.wantPartial, hasLog(observedLogs, "Config updated, restart service"))

			col.Shutdown()
			wg.Wait()
			assert.Equal(t, StateClosed, col.GetState())
		})
	}
}

type snapshotWatcher struct {
	nopComponent
	notify func(*snapshotWatcher, extensioncapabilities.ConfigSnapshot) error
}

func (w *snapshotWatcher) NotifyConfigSnapshot(_ context.Context, snapshot extensioncapabilities.ConfigSnapshot) error {
	return w.notify(w, snapshot)
}

type failingSnapshotConfig struct{}

func (failingSnapshotConfig) Marshal(*confmap.Conf) error {
	return errors.New("forced snapshot marshal failure")
}

func TestCollectorPartialReloadConfigSnapshot(t *testing.T) {
	registry := featuregate.GlobalRegistry()
	require.NoError(t, registry.Set("service.partialReload", true))
	t.Cleanup(func() { require.NoError(t, registry.Set("service.partialReload", false)) })

	tests := []struct {
		name              string
		changeReceiver    bool
		changeProcessor   bool
		changeExporter    bool
		addUnusedReceiver bool
		failReceiverStart bool
		failWatcher       bool
		failMarshal       bool
		// Receiver Start calls made when the last snapshot is delivered. Full reload
		// sends its snapshot before starting the replacement receiver.
		wantStartsAtNotify int32
	}{
		{
			name:               "receiver_change_notifies_running_extension",
			changeReceiver:     true,
			wantStartsAtNotify: 2,
		},
		{
			name:               "processor_change_notifies_running_extension",
			changeProcessor:    true,
			wantStartsAtNotify: 2,
		},
		{
			name:               "exporter_change_notifies_running_extension",
			changeExporter:     true,
			wantStartsAtNotify: 2,
		},
		{
			name:               "receiver_processor_and_exporter_changes_notify_running_extension",
			changeReceiver:     true,
			changeProcessor:    true,
			changeExporter:     true,
			wantStartsAtNotify: 2,
		},
		{
			name:               "unused_receiver_change_notifies_without_restart",
			addUnusedReceiver:  true,
			wantStartsAtNotify: 1,
		},
		{
			name:               "receiver_start_failure_reloads_fully",
			changeReceiver:     true,
			failReceiverStart:  true,
			wantStartsAtNotify: 2,
		},
		{
			name:               "snapshot_notification_failure_keeps_partial_reload",
			changeReceiver:     true,
			failWatcher:        true,
			wantStartsAtNotify: 2,
		},
		{
			name:           "snapshot_marshal_failure_during_reload",
			changeReceiver: true,
			failMarshal:    true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			var startCalls, procCreates, expCreates atomic.Int32
			var failOnCall int32
			if tt.failReceiverStart {
				failOnCall = 2
			}
			factories := countingExporterFactories(t, &procCreates, &expCreates)
			flakyFactories := flakyStartFactories(t, &startCalls, failOnCall)
			factories.Receivers = flakyFactories.Receivers
			observerCore, observedLogs := observer.New(zapcore.WarnLevel)
			factories.Telemetry = telemetry.NewFactory(
				func() component.Config { return fakeTelemetryConfig{} },
				telemetrytest.WithLogger(zap.New(observerCore), nil),
			)

			type notification struct {
				watcher  *snapshotWatcher
				snapshot extensioncapabilities.ConfigSnapshot
				starts   int32
			}
			var notifications []notification
			var reloading bool
			watcherType := component.MustNewType("snapshotwatcher")
			factories.Extensions[watcherType] = extension.NewFactory(
				watcherType,
				func() component.Config {
					if reloading && tt.failMarshal {
						return &failingSnapshotConfig{}
					}
					return &struct{}{}
				},
				func(context.Context, extension.Settings, component.Config) (extension.Extension, error) {
					return &snapshotWatcher{notify: func(w *snapshotWatcher, snapshot extensioncapabilities.ConfigSnapshot) error {
						notifications = append(notifications, notification{w, snapshot, startCalls.Load()})
						if tt.failWatcher && len(notifications) == 2 && w == notifications[0].watcher {
							return errors.New("forced snapshot notification failure")
						}
						return nil
					}}, nil
				}, component.StabilityLevelStable,
			)

			provider := newFakeProvider("file", func(context.Context, string, confmap.WatcherFunc) (*confmap.Retrieved, error) {
				receiverGeneration := "${env:INT}"
				processorGeneration := 0
				exporterGeneration := 0
				if reloading && tt.changeExporter {
					exporterGeneration = 1
				}
				if reloading && tt.changeReceiver {
					receiverGeneration = "${env:PORT}"
				}
				if reloading && tt.changeProcessor {
					processorGeneration = 1
				}
				receivers := map[string]any{
					"flakystart": map[string]any{"generation": receiverGeneration},
				}
				if reloading && tt.addUnusedReceiver {
					receivers["flakystart/unused"] = map[string]any{"generation": 42}
				}
				return confmap.NewRetrieved(map[string]any{
					"receivers":  receivers,
					"processors": map[string]any{"countingproc": map[string]any{"generation": processorGeneration}},
					"exporters":  map[string]any{"countingexp": map[string]any{"generation": exporterGeneration}},
					"extensions": map[string]any{"snapshotwatcher": map[string]any{}},
					"service": map[string]any{
						"extensions": []any{"snapshotwatcher"},
						"pipelines": map[string]any{
							"traces": map[string]any{
								"receivers":  []any{"flakystart"},
								"processors": []any{"countingproc"},
								"exporters":  []any{"countingexp"},
							},
						},
					},
				})
			})
			col, err := NewCollector(CollectorSettings{
				BuildInfo: component.NewDefaultBuildInfo(),
				Factories: func() (Factories, error) { return factories, nil },
				ConfigProviderSettings: ConfigProviderSettings{
					ResolverSettings: confmap.ResolverSettings{
						URIs:              []string{"file:cfg"},
						ProviderFactories: []confmap.ProviderFactory{provider, newEnvProvider()},
					},
				},
			})
			require.NoError(t, err)
			t.Cleanup(func() { assert.NoError(t, col.configProvider.Shutdown(context.Background())) })
			require.NoError(t, col.setupConfigurationComponents(ctx))
			t.Cleanup(func() {
				if col.GetState() == StateRunning {
					assert.NoError(t, col.service.Shutdown(context.Background()))
				}
			})
			require.Len(t, notifications, 1)
			originalService, originalFingerprint := col.service, col.currentFingerprint

			reloading = true
			err = col.reloadConfiguration(ctx)
			if tt.failMarshal {
				require.ErrorContains(t, err, "failed to setup configuration components")
				require.ErrorContains(t, err, "forced snapshot marshal failure")
				assert.EqualValues(t, 1, startCalls.Load())
				assert.Len(t, notifications, 1)
				return
			}
			require.NoError(t, err)
			require.Len(t, notifications, 2)
			if tt.failWatcher {
				assert.Same(t, originalService, col.service)
				assert.NotEqual(t, originalFingerprint, col.currentFingerprint)
				assert.Equal(t, 1, observedLogs.FilterMessage("Failed to notify extensions of the configuration snapshot").Len())
			}
			last := notifications[1]
			if tt.failReceiverStart {
				assert.NotSame(t, notifications[0].watcher, last.watcher)
			} else {
				assert.Same(t, notifications[0].watcher, last.watcher)
			}
			assert.Equal(t, tt.wantStartsAtNotify, last.starts)

			effective, unexpanded := last.snapshot.Effective(), last.snapshot.Unexpanded()
			if tt.changeReceiver {
				assert.EqualValues(t, 3044, effective.Get("receivers::flakystart::generation"))
				assert.Equal(t, "${env:PORT}", unexpanded.Get("receivers::flakystart::generation"))
			}
			if tt.changeProcessor {
				assert.EqualValues(t, 1, effective.Get("processors::countingproc::generation"))
			}
			if tt.changeExporter {
				assert.EqualValues(t, 1, effective.Get("exporters::countingexp::generation"))
				assert.EqualValues(t, 1, unexpanded.Get("exporters::countingexp::generation"))
			}
			if tt.addUnusedReceiver {
				assert.EqualValues(t, 42, effective.Get("receivers::flakystart/unused::generation"))
			}
		})
	}
}
