// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package internal // import "go.opentelemetry.io/collector/exporter/exporterhelper/internal"

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"go.uber.org/zap"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/metadata"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/queuebatch"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/requestmiddleware"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/sender"
)

// NewDefaultQueueConfig returns the default config for queuebatch.Config.
// By default:
//
// - the queue stores 1000 requests of telemetry
// - is non-blocking when full
// - concurrent exports limited to 10
// - emits batches of 8192 items, timeout 200ms
//
// Batching is disabled by default, unless the
// pkg.exporterhelper.queueBatchEnabled feature gate is enabled. See
// https://github.com/open-telemetry/opentelemetry-collector/blob/main/docs/rfcs/batching-migration.md.
func NewDefaultQueueConfig() queuebatch.Config {
	batchCfg := queuebatch.NewDefaultBatchConfig()
	var batch configoptional.Optional[queuebatch.BatchConfig]
	if metadata.PkgExporterhelperQueueBatchEnabledFeatureGate.IsEnabled() {
		batch = configoptional.Some(batchCfg)
	} else {
		batch = configoptional.Default(batchCfg)
	}
	return queuebatch.Config{
		Sizer:           request.SizerTypeRequests,
		NumConsumers:    10,
		QueueSize:       1_000,
		BlockOnOverflow: false,
		Batch:           batch,
	}
}

func NewQueueSender(
	qSet queuebatch.AllSettings[request.Request],
	qCfg queuebatch.Config,
	exportFailureMessage string,
	next sender.Sender[request.Request],
) (sender.Sender[request.Request], error) {
	qs := &queueSender{next: next, mwIDs: qCfg.RequestMiddlewares, settings: requestmiddleware.NewSettings(qSet.ID, qSet.Signal, qSet.Telemetry)}
	exportFunc := func(ctx context.Context, req request.Request) error {
		// Have to read the number of items before sending the request since the request can
		// be modified by the downstream components like the batcher.
		itemsCount := req.ItemsCount()
		if errSend := qs.next.Send(ctx, req); errSend != nil {
			qSet.Telemetry.Logger.Error("Exporting failed. Dropping data."+exportFailureMessage,
				zap.Error(errSend), zap.Int("dropped_items", itemsCount))
			return errSend
		}
		return nil
	}

	qb, err := queuebatch.NewQueueBatch(qSet, qCfg, exportFunc)
	if err != nil {
		return nil, err
	}
	qs.QueueBatch = qb
	if len(qs.mwIDs) == 0 {
		return qb, nil
	}
	return qs, nil
}

type queueSender struct {
	*queuebatch.QueueBatch
	next     sender.Sender[request.Request]
	mwIDs    []component.ID
	settings requestmiddleware.Settings
	wrappers []component.Component
	started  bool
}

func (qs *queueSender) Start(ctx context.Context, host component.Host) error {
	if !metadata.PkgExporterhelperRequestMiddlewareFeatureGate.IsEnabled() {
		return errors.New("request_middlewares requires the pkg.exporterhelper.RequestMiddleware feature gate")
	}
	middlewares := make([]requestmiddleware.RequestMiddleware, 0, len(qs.mwIDs))
	extensions := host.GetExtensions()
	seen := make(map[component.ID]struct{}, len(qs.mwIDs))
	for _, id := range qs.mwIDs {
		if _, exists := seen[id]; exists {
			return fmt.Errorf("duplicate request middleware ID %q", id)
		}
		seen[id] = struct{}{}
		ext, exists := extensions[id]
		if !exists {
			return fmt.Errorf("request middleware extension %q not found", id)
		}
		mw, ok := ext.(requestmiddleware.RequestMiddleware)
		if !ok {
			return fmt.Errorf("extension %q does not implement xexporterhelper.RequestMiddleware", id)
		}
		middlewares = append(middlewares, mw)
	}
	wrapped := qs.next
	for i, middleware := range slices.Backward(middlewares) {
		next := sender.NewSender(wrapped.Send)
		current, err := middleware.WrapSender(qs.settings, next)
		if err != nil {
			return errors.Join(fmt.Errorf("failed to wrap sender for %q: %w", qs.mwIDs[i], err), qs.shutdownWrappers(ctx))
		}
		if current == nil {
			return errors.Join(fmt.Errorf("request middleware %q returned nil sender", qs.mwIDs[i]), qs.shutdownWrappers(ctx))
		}
		qs.wrappers = append(qs.wrappers, current)
		if err = current.Start(ctx, host); err != nil {
			return errors.Join(fmt.Errorf("failed to start request middleware %q: %w", qs.mwIDs[i], err), qs.shutdownWrappers(ctx))
		}
		wrapped = current
	}
	original := qs.next
	qs.next = wrapped
	if err := qs.QueueBatch.Start(ctx, host); err != nil {
		qs.next = original
		return errors.Join(err, qs.shutdownWrappers(ctx))
	}
	qs.started = true
	return nil
}

func (qs *queueSender) shutdownWrappers(ctx context.Context) error {
	var err error
	for _, v := range slices.Backward(qs.wrappers) {
		err = errors.Join(err, v.Shutdown(ctx))
	}
	qs.wrappers = nil
	return err
}

func (qs *queueSender) Shutdown(ctx context.Context) error {
	var err error
	if qs.started {
		err = qs.QueueBatch.Shutdown(ctx)
		qs.started = false
	}
	return errors.Join(err, qs.shutdownWrappers(ctx))
}
