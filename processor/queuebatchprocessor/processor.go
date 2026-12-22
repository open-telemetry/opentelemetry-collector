// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatchprocessor // import "go.opentelemetry.io/collector/processor/queuebatchprocessor"

import (
	"context"

	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/xconsumer"
	"go.opentelemetry.io/collector/exporter"
	"go.opentelemetry.io/collector/exporter/exporterhelper"
	"go.opentelemetry.io/collector/exporter/exporterhelper/xexporterhelper"
	queuebatchtelemetry "go.opentelemetry.io/collector/internal/telemetry/queuebatch"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/collector/pipeline/xpipeline"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/xprocessor"
)

func exporterSettings(set processor.Settings) exporter.Settings {
	return exporter.Settings{
		ID:                set.ID,
		TelemetrySettings: set.TelemetrySettings,
		BuildInfo:         set.BuildInfo,
	}
}

// queueOptions returns the exporterhelper options shared by every signal.
func queueOptions(cfg *Config, next consumer.Capabilities, set processor.Settings) []exporterhelper.Option {
	var mutates bool
	switch {
	case cfg.Batch.HasValue():
		mutates = true
	case cfg.StorageID.HasValue():
		mutates = false
	default:
		mutates = next.MutatesData
	}
	return []exporterhelper.Option{
		exporterhelper.WithQueue(configoptional.Some(cfg.QueueBatchConfig)),
		exporterhelper.WithTimeout(exporterhelper.TimeoutConfig{Timeout: 0}),
		exporterhelper.WithCapabilities(consumer.Capabilities{MutatesData: mutates}),
		exporterhelper.WithTracer(
			set.TracerProvider.Tracer("go.opentelemetry.io/collector/processor/queuebatchprocessor"),
		),
	}
}

func newProcessor[P any](
	set processor.Settings,
	signal pipeline.Signal,
	sizer exporterhelper.RequestSizerType,
	create func(queuebatchtelemetry.ObsMetrics) (P, error),
) (P, error) {
	obsMetrics, err := newObsMetrics(set.TelemetrySettings, set.ID, signal, sizer)
	if err != nil {
		var zero P
		return zero, err
	}
	p, err := create(obsMetrics)
	if err != nil {
		obsMetrics.Shutdown()
	}
	return p, err
}

func newTracesProcessor(ctx context.Context, set processor.Settings, cfg *Config, next consumer.Traces) (processor.Traces, error) {
	return newProcessor(set, pipeline.SignalTraces, cfg.Sizer, func(obsMetrics queuebatchtelemetry.ObsMetrics) (processor.Traces, error) {
		options := append(queueOptions(cfg, next.Capabilities(), set), exporterhelper.WithObsMetrics(obsMetrics))
		return exporterhelper.NewTraces(ctx, exporterSettings(set), cfg, next.ConsumeTraces, options...)
	})
}

func newMetricsProcessor(ctx context.Context, set processor.Settings, cfg *Config, next consumer.Metrics) (processor.Metrics, error) {
	return newProcessor(set, pipeline.SignalMetrics, cfg.Sizer, func(obsMetrics queuebatchtelemetry.ObsMetrics) (processor.Metrics, error) {
		options := append(queueOptions(cfg, next.Capabilities(), set), exporterhelper.WithObsMetrics(obsMetrics))
		return exporterhelper.NewMetrics(ctx, exporterSettings(set), cfg, next.ConsumeMetrics, options...)
	})
}

func newLogsProcessor(ctx context.Context, set processor.Settings, cfg *Config, next consumer.Logs) (processor.Logs, error) {
	return newProcessor(set, pipeline.SignalLogs, cfg.Sizer, func(obsMetrics queuebatchtelemetry.ObsMetrics) (processor.Logs, error) {
		options := append(queueOptions(cfg, next.Capabilities(), set), exporterhelper.WithObsMetrics(obsMetrics))
		return exporterhelper.NewLogs(ctx, exporterSettings(set), cfg, next.ConsumeLogs, options...)
	})
}

func newProfilesProcessor(ctx context.Context, set processor.Settings, cfg *Config, next xconsumer.Profiles) (xprocessor.Profiles, error) {
	return newProcessor(set, xpipeline.SignalProfiles, cfg.Sizer, func(obsMetrics queuebatchtelemetry.ObsMetrics) (xprocessor.Profiles, error) {
		options := append(queueOptions(cfg, next.Capabilities(), set), exporterhelper.WithObsMetrics(obsMetrics))
		return xexporterhelper.NewProfiles(ctx, exporterSettings(set), cfg, next.ConsumeProfiles, options...)
	})
}
