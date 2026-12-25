// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatch

import (
	"context"
	"errors"
	"fmt"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/metric/metricdata/metricdatatest"
	"go.uber.org/zap"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configstorage"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/hosttest"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/metadatatest"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/queue"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/requesttest"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/storagetest"
	"go.opentelemetry.io/collector/exporter/exportertest"
	queuebatchtelemetry "go.opentelemetry.io/collector/internal/telemetry/queuebatch"
	"go.opentelemetry.io/collector/pipeline"
)

type partitionKey struct{}

func TestMultiBatcher_NoTimeout(t *testing.T) {
	cfg := BatchConfig{
		FlushTimeout: 0,
		Sizer:        request.SizerTypeItems,
		MinSize:      10,
		Partition:    NewDefaultPartitionConfig(),
	}
	sink := requesttest.NewSink()

	ba, err := newMultiBatcher(cfg,
		request.NewItemsSizer(),
		newWorkerPool(1),
		batcherSettings[request.Request]{
			partitioner: NewPartitioner(func(ctx context.Context, _ request.Request) string {
				return ctx.Value(partitionKey{}).(string)
			}),
			next:   sink.Export,
			logger: zap.NewNop(),
		},
	)

	require.NoError(t, err)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() {
		require.NoError(t, ba.Shutdown(context.Background()))
	})

	done := newFakeDone()
	assert.Equal(t, int64(0), ba.getActivePartitionsCount())
	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p1"), &requesttest.FakeRequest{Items: 8}, done)
	assert.Equal(t, int64(1), ba.getActivePartitionsCount())
	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p2"), &requesttest.FakeRequest{Items: 6}, done)
	assert.Equal(t, int64(2), ba.getActivePartitionsCount())

	// Neither batch should be flushed since they haven't reached min threshold.
	assert.Equal(t, 0, sink.RequestsCount())
	assert.Equal(t, 0, sink.ItemsCount())

	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p1"), &requesttest.FakeRequest{Items: 8}, done)

	assert.Eventually(t, func() bool {
		return sink.RequestsCount() == 1 && sink.ItemsCount() == 16
	}, 500*time.Millisecond, 10*time.Millisecond)

	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p2"), &requesttest.FakeRequest{Items: 6}, done)

	assert.Eventually(t, func() bool {
		return sink.RequestsCount() == 2 && sink.ItemsCount() == 28
	}, 500*time.Millisecond, 10*time.Millisecond)

	// Check that done callback is called for the right amount of times.
	assert.EqualValues(t, 0, done.errors.Load())
	assert.EqualValues(t, 4, done.success.Load())

	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))
}

func TestMultiBatcher_Timeout(t *testing.T) {
	cfg := BatchConfig{
		FlushTimeout: 100 * time.Millisecond,
		Sizer:        request.SizerTypeItems,
		MinSize:      100,
		Partition:    NewDefaultPartitionConfig(),
	}
	sink := requesttest.NewSink()

	ba, err := newMultiBatcher(cfg,
		request.NewItemsSizer(),
		newWorkerPool(1),
		batcherSettings[request.Request]{
			partitioner: NewPartitioner(func(ctx context.Context, _ request.Request) string {
				return ctx.Value(partitionKey{}).(string)
			}),
			next:   sink.Export,
			logger: zap.NewNop(),
		},
	)

	require.NoError(t, err)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() {
		require.NoError(t, ba.Shutdown(context.Background()))
	})

	done := newFakeDone()
	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p1"), &requesttest.FakeRequest{Items: 8}, done)
	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p2"), &requesttest.FakeRequest{Items: 6}, done)

	// Neither batch should be flushed since they haven't reached min threshold.
	assert.Equal(t, 0, sink.RequestsCount())
	assert.Equal(t, 0, sink.ItemsCount())

	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p1"), &requesttest.FakeRequest{Items: 8}, done)
	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p2"), &requesttest.FakeRequest{Items: 6}, done)

	assert.Eventually(t, func() bool {
		return sink.RequestsCount() == 2 && sink.ItemsCount() == 28
	}, 1*time.Second, 10*time.Millisecond)
	// Check that done callback is called for the right amount of times.
	assert.EqualValues(t, 0, done.errors.Load())
	assert.EqualValues(t, 4, done.success.Load())

	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))
}

func TestMultiBatcher_PartitionRemovedAfterIdleTimeout(t *testing.T) {
	// Use a short idle timeout so the partition is evicted quickly.
	cfg := BatchConfig{
		FlushTimeout: 10 * time.Millisecond,
		Sizer:        request.SizerTypeItems,
		MinSize:      100, // High min size to prevent immediate flush
		Partition:    PartitionConfig{CacheSize: 10, IdleTimeout: 100 * time.Millisecond},
	}
	sink := requesttest.NewSink()

	ba, err := newMultiBatcher(cfg,
		request.NewItemsSizer(),
		newWorkerPool(1),
		batcherSettings[request.Request]{
			partitioner: NewPartitioner(func(ctx context.Context, _ request.Request) string {
				return ctx.Value(partitionKey{}).(string)
			}),
			next:   sink.Export,
			logger: zap.NewNop(),
		},
	)

	require.NoError(t, err)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() {
		require.NoError(t, ba.Shutdown(context.Background()))
	})

	done := newFakeDone()

	// Create a partition
	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p1"), &requesttest.FakeRequest{Items: 5}, done)
	assert.Equal(t, int64(1), ba.getActivePartitionsCount())

	// Wait for the batch to flush via timeout
	assert.Eventually(t, func() bool {
		return sink.RequestsCount() == 1
	}, 500*time.Millisecond, 10*time.Millisecond)

	// Wait for the idle timeout (100ms). After this, the partition should be removed from the LRU cache.
	assert.Eventually(t, func() bool {
		return ba.getActivePartitionsCount() == 0
	}, 500*time.Millisecond, 10*time.Millisecond)
}

func TestMultiBatcher_CacheSizeEviction(t *testing.T) {
	cfg := BatchConfig{
		FlushTimeout: 0,
		Sizer:        request.SizerTypeItems,
		MinSize:      100,
		Partition:    PartitionConfig{CacheSize: 2, IdleTimeout: time.Minute},
	}
	sink := requesttest.NewSink()

	// A single worker is enough because evicted partition shutdown runs off the worker pool
	// and only its final flush acquires a worker.
	ba, err := newMultiBatcher(cfg,
		request.NewItemsSizer(),
		newWorkerPool(1),
		batcherSettings[request.Request]{
			partitioner: NewPartitioner(func(ctx context.Context, _ request.Request) string {
				return ctx.Value(partitionKey{}).(string)
			}),
			next:   sink.Export,
			logger: zap.NewNop(),
		},
	)
	require.NoError(t, err)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() {
		require.NoError(t, ba.Shutdown(context.Background()))
	})

	done := newFakeDone()
	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p1"), &requesttest.FakeRequest{Items: 5}, done)
	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p2"), &requesttest.FakeRequest{Items: 5}, done)
	assert.Equal(t, int64(2), ba.getActivePartitionsCount())

	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p3"), &requesttest.FakeRequest{Items: 5}, done)
	assert.Equal(t, int64(2), ba.getActivePartitionsCount())
	assert.False(t, ba.partitions.Contains("p1"))
	assert.True(t, ba.partitions.Contains("p2"))
	assert.True(t, ba.partitions.Contains("p3"))
	assert.Eventually(t, func() bool {
		return sink.RequestsCount() == 1 && sink.ItemsCount() == 5
	}, time.Second, 10*time.Millisecond)
}

func TestMultiBatcher_PartitionCacheMetrics(t *testing.T) {
	tt := componenttest.NewTelemetry()
	t.Cleanup(func() { require.NoError(t, tt.Shutdown(context.Background())) })

	exporterID := component.NewID(exportertest.NopType)
	cfg := BatchConfig{
		FlushTimeout: 0,
		Sizer:        request.SizerTypeItems,
		MinSize:      100,
		Partition:    PartitionConfig{CacheSize: 5, IdleTimeout: time.Minute},
	}
	sink := requesttest.NewSink()
	obsMetrics, err := queue.NewExporterObsMetrics(
		tt.NewTelemetrySettings(),
		exporterID,
		pipeline.SignalLogs,
		nil,
	)
	require.NoError(t, err)
	t.Cleanup(obsMetrics.Shutdown)

	ba, err := newMultiBatcher(cfg,
		request.NewItemsSizer(),
		newWorkerPool(1),
		batcherSettings[request.Request]{
			partitioner: NewPartitioner(func(ctx context.Context, _ request.Request) string {
				return ctx.Value(partitionKey{}).(string)
			}),
			next:       sink.Export,
			obsMetrics: obsMetrics,
			logger:     zap.NewNop(),
		},
	)
	require.NoError(t, err)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() {
		require.NoError(t, ba.Shutdown(context.Background()))
	})

	done := newFakeDone()
	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p1"), &requesttest.FakeRequest{Items: 5}, done)
	ba.Consume(context.WithValue(context.Background(), partitionKey{}, "p2"), &requesttest.FakeRequest{Items: 5}, done)

	attrs := attribute.NewSet(
		attribute.String("exporter", exporterID.String()),
		attribute.String("data_type", pipeline.SignalLogs.String()),
	)
	metadatatest.AssertEqualExporterQueueBatchPartitionCacheSize(t, tt,
		[]metricdata.DataPoint[int64]{
			{Attributes: attrs, Value: 2},
		}, metricdatatest.IgnoreTimestamp())
	metadatatest.AssertEqualExporterQueueBatchPartitionCacheCapacity(t, tt,
		[]metricdata.DataPoint[int64]{
			{Attributes: attrs, Value: 5},
		}, metricdatatest.IgnoreTimestamp())
}

func TestMultiBatcher_NewError(t *testing.T) {
	tests := []struct {
		name       string
		cacheSize  int
		obsMetrics queuebatchtelemetry.ObsMetrics
	}{
		{
			name:      "non_positive_cache_size",
			cacheSize: 0,
		},
		{
			name:      "callback_registration_failure",
			cacheSize: 5,
			obsMetrics: queuebatchtelemetry.ObsMetrics{
				RegisterIntFunc: func(queuebatchtelemetry.Metric, func() int64) error {
					return errors.New("failed to register callback")
				},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newMultiBatcher(
				BatchConfig{
					FlushTimeout: 0,
					Sizer:        request.SizerTypeItems,
					MinSize:      10,
					Partition:    PartitionConfig{CacheSize: tt.cacheSize, IdleTimeout: time.Minute},
				},
				request.NewItemsSizer(),
				newWorkerPool(1),
				batcherSettings[request.Request]{
					partitioner: NewPartitioner(func(_ context.Context, _ request.Request) string {
						return "p1"
					}),
					next:       requesttest.NewSink().Export,
					obsMetrics: tt.obsMetrics,
					logger:     zap.NewNop(),
				},
			)
			require.Error(t, err)
		})
	}
}

func withPartitionKey(k string) context.Context {
	return context.WithValue(context.Background(), partitionKey{}, k)
}

func finishesWithin(d time.Duration, f func()) bool {
	ch := make(chan struct{})
	go func() {
		f()
		close(ch)
	}()
	select {
	case <-ch:
		return true
	case <-time.After(d):
		return false
	}
}

func TestMultiBatcher_IdleEvictionDoesNotBlockMetricsDuringOutage(t *testing.T) {
	tt := componenttest.NewTelemetry()
	t.Cleanup(func() { require.NoError(t, tt.Shutdown(context.Background())) })

	exporterID := component.NewID(exportertest.NopType)
	obsMetrics, err := queue.NewExporterObsMetrics(tt.NewTelemetrySettings(), exporterID, pipeline.SignalLogs, nil)
	require.NoError(t, err)
	t.Cleanup(obsMetrics.Shutdown)

	sink := requesttest.NewSink()
	mb, err := newMultiBatcher(
		BatchConfig{
			FlushTimeout: 5 * time.Millisecond,
			Sizer:        request.SizerTypeItems,
			MinSize:      1,
			Partition:    PartitionConfig{CacheSize: 10, IdleTimeout: 30 * time.Millisecond},
		},
		request.NewItemsSizer(),
		newWorkerPool(2),
		batcherSettings[request.Request]{
			partitioner: NewPartitioner(func(ctx context.Context, _ request.Request) string {
				return ctx.Value(partitionKey{}).(string)
			}),
			next:       sink.Export,
			obsMetrics: obsMetrics,
			logger:     zap.NewNop(),
		},
	)
	require.NoError(t, err)

	mb.Consume(withPartitionKey("p1"), &requesttest.FakeRequest{Items: 1}, newFakeDone())
	require.Eventually(t, func() bool {
		return sink.RequestsCount() == 1 && len(mb.wp.workers) == 2
	}, time.Second, time.Millisecond)

	// Saturate every worker, as retrySender.Send does during a backend outage.
	<-mb.wp.workers
	<-mb.wp.workers

	require.Eventually(t, func() bool {
		var count int64
		if !finishesWithin(200*time.Millisecond, func() { count = mb.getActivePartitionsCount() }) {
			return false
		}
		return count == 0
	}, time.Second, 5*time.Millisecond, "idle partition was not removed or getActivePartitionsCount blocked")

	// Collecting an unrelated metric also runs every observable callback under the OTel SDK pipeline lock.
	scrapeOK := finishesWithin(500*time.Millisecond, func() {
		_, _ = tt.GetMetric("otelcol_exporter_queue_batch_partition_cache_capacity")
	})

	mb.wp.workers <- struct{}{}
	mb.wp.workers <- struct{}{}

	require.True(t, finishesWithin(2*time.Second, func() {
		require.NoError(t, mb.Shutdown(context.Background()))
	}), "Shutdown hung")
	assert.True(t, scrapeOK, "OTel SDK metrics collection blocked during outage")
}

func TestMultiBatcher_ConcurrentIdleEvictionsSingleWorker(t *testing.T) {
	for iter := range 10 {
		sink := requesttest.NewSink()
		mb, err := newMultiBatcher(
			BatchConfig{
				FlushTimeout: 5 * time.Millisecond,
				Sizer:        request.SizerTypeItems,
				MinSize:      1,
				Partition:    PartitionConfig{CacheSize: 100, IdleTimeout: 20 * time.Millisecond},
			},
			request.NewItemsSizer(),
			newWorkerPool(1),
			batcherSettings[request.Request]{
				partitioner: NewPartitioner(func(ctx context.Context, _ request.Request) string {
					return ctx.Value(partitionKey{}).(string)
				}),
				next:   sink.Export,
				logger: zap.NewNop(),
			},
		)
		require.NoError(t, err)

		for i := range 20 {
			mb.Consume(withPartitionKey(string(rune('a'+i))), &requesttest.FakeRequest{Items: 1}, newFakeDone())
		}
		require.Eventually(t, func() bool { return sink.RequestsCount() == 20 }, time.Second, time.Millisecond)
		require.Eventually(t, func() bool {
			return mb.getActivePartitionsCount() == 0 && len(mb.wp.workers) == 1
		}, 2*time.Second, time.Millisecond, "iteration %d: worker leaked or partitions remained", iter)
		require.True(t, finishesWithin(2*time.Second, func() {
			require.NoError(t, mb.Shutdown(context.Background()))
		}), "iteration %d: Shutdown hung", iter)
	}
}

func TestMultiBatcher_StaleIdleCallbackDoesNotRemoveReplacement(t *testing.T) {
	sink := requesttest.NewSink()
	mb, err := newMultiBatcher(
		BatchConfig{
			FlushTimeout: 5 * time.Millisecond,
			Sizer:        request.SizerTypeItems,
			MinSize:      1,
			Partition:    PartitionConfig{CacheSize: 1, IdleTimeout: 100 * time.Millisecond},
		},
		request.NewItemsSizer(),
		newWorkerPool(1),
		batcherSettings[request.Request]{
			partitioner: NewPartitioner(func(ctx context.Context, _ request.Request) string {
				return ctx.Value(partitionKey{}).(string)
			}),
			next:   sink.Export,
			logger: zap.NewNop(),
		},
	)
	require.NoError(t, err)

	mb.Consume(withPartitionKey("k1"), &requesttest.FakeRequest{Items: 1}, newFakeDone())
	require.Eventually(t, func() bool {
		return sink.RequestsCount() == 1 && len(mb.wp.workers) == 1
	}, time.Second, time.Millisecond)
	p1, ok := mb.partitions.Peek("k1")
	require.True(t, ok)

	<-mb.wp.workers
	go mb.Consume(withPartitionKey("k2"), &requesttest.FakeRequest{Items: 1}, newFakeDone())
	require.Eventually(t, func() bool {
		mb.lock.Lock()
		defer mb.lock.Unlock()
		return mb.partitions.Contains("k2")
	}, time.Second, time.Millisecond)

	time.Sleep(60 * time.Millisecond)
	go mb.Consume(withPartitionKey("k1"), &requesttest.FakeRequest{Items: 1}, newFakeDone())
	require.Eventually(t, func() bool {
		mb.lock.Lock()
		defer mb.lock.Unlock()
		cur, present := mb.partitions.Peek("k1")
		return present && cur != p1
	}, time.Second, time.Millisecond)

	// Wait past p1's 100ms idle timeout while the newer k1 partition is still fresh.
	time.Sleep(75 * time.Millisecond)

	type peekResult struct {
		pb *partitionBatcher
		ok bool
	}
	got := make(chan peekResult, 1)
	answered := finishesWithin(300*time.Millisecond, func() {
		mb.lock.Lock()
		cur, present := mb.partitions.Peek("k1")
		mb.lock.Unlock()
		got <- peekResult{cur, present}
	})

	mb.wp.workers <- struct{}{}
	require.Eventually(t, func() bool {
		return sink.RequestsCount() == 3 && len(mb.wp.workers) == 1
	}, 2*time.Second, time.Millisecond)

	require.True(t, answered, "mb.lock held while waiting for a worker")
	res := <-got
	assert.True(t, res.ok && res.pb != p1, "newer k1 partition was removed by evicted partition's idle callback")
	require.True(t, finishesWithin(2*time.Second, func() {
		require.NoError(t, mb.Shutdown(context.Background()))
	}), "Shutdown hung")
}

func TestMultiBatcher_CacheSizeEvictionSingleWorkerNoDeadlock(t *testing.T) {
	sink := requesttest.NewSink()
	mb, err := newMultiBatcher(
		BatchConfig{
			FlushTimeout: 0,
			Sizer:        request.SizerTypeItems,
			MinSize:      100,
			Partition:    PartitionConfig{CacheSize: 2, IdleTimeout: time.Minute},
		},
		request.NewItemsSizer(),
		newWorkerPool(1),
		batcherSettings[request.Request]{
			partitioner: NewPartitioner(func(ctx context.Context, _ request.Request) string {
				return ctx.Value(partitionKey{}).(string)
			}),
			next:   sink.Export,
			logger: zap.NewNop(),
		},
	)
	require.NoError(t, err)
	require.NoError(t, mb.Start(context.Background(), componenttest.NewNopHost()))

	done := newFakeDone()
	for _, k := range []string{"p1", "p2", "p3", "p4", "p5"} {
		require.True(t, finishesWithin(2*time.Second, func() {
			mb.Consume(withPartitionKey(k), &requesttest.FakeRequest{Items: 5}, done)
		}), "Consume(%s) blocked: single-worker pool deadlocked on eviction", k)
	}
	require.Eventually(t, func() bool {
		return sink.RequestsCount() == 3 && sink.ItemsCount() == 15
	}, 2*time.Second, time.Millisecond)

	// Pool must continue exporting live partitions after evictions.
	mb.Consume(withPartitionKey("p4"), &requesttest.FakeRequest{Items: 100}, done)
	require.Eventually(t, func() bool {
		return sink.RequestsCount() == 4 && sink.ItemsCount() == 120
	}, 2*time.Second, time.Millisecond)

	require.True(t, finishesWithin(2*time.Second, func() {
		require.NoError(t, mb.Shutdown(context.Background()))
	}), "Shutdown hung")
	assert.Equal(t, 5, sink.RequestsCount())
	assert.Equal(t, 125, sink.ItemsCount())
}

func TestMultiBatcher_ShutdownWaitsForEvictedPartitions(t *testing.T) {
	sink := requesttest.NewSink()
	mb, err := newMultiBatcher(
		BatchConfig{
			FlushTimeout: 0,
			Sizer:        request.SizerTypeItems,
			MinSize:      100,
			Partition:    PartitionConfig{CacheSize: 1, IdleTimeout: time.Minute},
		},
		request.NewItemsSizer(),
		newWorkerPool(2),
		batcherSettings[request.Request]{
			partitioner: NewPartitioner(func(ctx context.Context, _ request.Request) string {
				return ctx.Value(partitionKey{}).(string)
			}),
			next:   sink.Export,
			logger: zap.NewNop(),
		},
	)
	require.NoError(t, err)

	mb.Consume(withPartitionKey("p1"), &requesttest.FakeRequest{Items: 5}, newFakeDone())
	<-mb.wp.workers
	<-mb.wp.workers

	consumeDone := make(chan struct{})
	go func() {
		defer close(consumeDone)
		mb.Consume(withPartitionKey("p2"), &requesttest.FakeRequest{Items: 5}, newFakeDone())
	}()

	// Wait deterministically until p2 is installed and p1 is evicted before starting Shutdown.
	require.Eventually(t, func() bool {
		mb.lock.Lock()
		defer mb.lock.Unlock()
		return mb.partitions.Contains("p2") && !mb.partitions.Contains("p1")
	}, time.Second, time.Millisecond)

	shutdownDone := make(chan struct{})
	go func() {
		defer close(shutdownDone)
		require.NoError(t, mb.Shutdown(context.Background()))
	}()

	// Shutdown must wait while workers are held and the evicted partition has not flushed.
	select {
	case <-shutdownDone:
		t.Fatal("Shutdown returned before evicted partition flushed")
	case <-time.After(50 * time.Millisecond):
	}

	mb.wp.workers <- struct{}{}
	mb.wp.workers <- struct{}{}

	select {
	case <-shutdownDone:
	case <-time.After(2 * time.Second):
		t.Fatal("Shutdown hung after workers became available")
	}
	<-consumeDone
	assert.Equal(t, 10, sink.ItemsCount(), "Shutdown returned before every partition flushed")
}

type partitionKeyEncoding struct {
	unmarshals atomic.Int64
}

func (e *partitionKeyEncoding) Marshal(ctx context.Context, req request.Request) ([]byte, error) {
	key, _ := ctx.Value(partitionKey{}).(string)
	fr := req.(*requesttest.FakeRequest)
	return []byte(fmt.Sprintf("%s|%d", key, fr.Items)), nil
}

func (e *partitionKeyEncoding) Unmarshal(b []byte) (context.Context, request.Request, error) {
	e.unmarshals.Add(1)
	parts := strings.SplitN(string(b), "|", 2)
	items, err := strconv.Atoi(parts[1])
	if err != nil {
		return context.Background(), nil, err
	}
	return withPartitionKey(parts[0]), &requesttest.FakeRequest{Items: items}, nil
}

func TestMultiBatcher_PersistentQueueBackpressureUnderOutage(t *testing.T) {
	for _, flushTimeout := range []time.Duration{500 * time.Millisecond, 10 * time.Millisecond} {
		t.Run(fmt.Sprintf("flush_%s", flushTimeout), func(t *testing.T) {
			const (
				numConsumers = 2
				cacheSize    = 5
				numExtra     = 200
			)
			storageID := component.MustNewIDWithName("file_storage", "storage")
			storeID := configstorage.ID(storageID)
			enc := &partitionKeyEncoding{}

			tt := componenttest.NewTelemetry()
			t.Cleanup(func() { require.NoError(t, tt.Shutdown(context.Background())) })
			exporterID := component.NewID(exportertest.NopType)
			obsMetrics, err := queue.NewExporterObsMetrics(tt.NewTelemetrySettings(), exporterID, pipeline.SignalLogs, nil)
			require.NoError(t, err)
			t.Cleanup(obsMetrics.Shutdown)

			cfg := Config{
				Sizer:        request.SizerTypeItems,
				QueueSize:    5000,
				NumConsumers: numConsumers,
				StorageID:    configoptional.Some(storeID),
				Batch: configoptional.Some(BatchConfig{
					FlushTimeout: flushTimeout,
					Sizer:        request.SizerTypeItems,
					MinSize:      100,
					Partition:    PartitionConfig{CacheSize: cacheSize, IdleTimeout: time.Minute},
				}),
			}
			set := AllSettings[request.Request]{
				Signal:     pipeline.SignalLogs,
				ID:         exporterID,
				Telemetry:  tt.NewTelemetrySettings(),
				ObsMetrics: obsMetrics,
				Settings: Settings[request.Request]{
					Encoding: enc,
					Partitioner: NewPartitioner(func(ctx context.Context, _ request.Request) string {
						return ctx.Value(partitionKey{}).(string)
					}),
				},
			}

			var inFlight atomic.Int64
			var exportedItems atomic.Int64
			release := make(chan struct{})
			qb, err := NewQueueBatch(set, cfg, func(_ context.Context, req request.Request) error {
				inFlight.Add(1)
				<-release
				exportedItems.Add(int64(req.ItemsCount()))
				return nil
			})
			require.NoError(t, err)

			host := hosttest.NewHost(map[component.ID]component.Component{
				storageID: storagetest.NewMockStorageExtension(nil),
			})
			require.NoError(t, qb.Start(context.Background(), host))

			baseGoroutines := runtime.NumGoroutine()

			for i := range cacheSize {
				require.NoError(t, qb.Send(withPartitionKey(fmt.Sprintf("cached-%d", i)), &requesttest.FakeRequest{Items: 1}))
			}
			require.Eventually(t, func() bool { return enc.unmarshals.Load() == cacheSize }, 2*time.Second, time.Millisecond)

			for i := range numConsumers {
				require.NoError(t, qb.Send(withPartitionKey(fmt.Sprintf("cached-%d", cacheSize-1-i)), &requesttest.FakeRequest{Items: 100}))
			}
			require.Eventually(t, func() bool { return inFlight.Load() == numConsumers }, 2*time.Second, time.Millisecond)

			for i := range numExtra {
				require.NoError(t, qb.Send(withPartitionKey(fmt.Sprintf("p-%d", i)), &requesttest.FakeRequest{Items: 1}))
			}
			time.Sleep(150 * time.Millisecond)

			unmarshaled := enc.unmarshals.Load()
			goroutineDelta := runtime.NumGoroutine() - baseGoroutines
			scrapeOK := finishesWithin(500*time.Millisecond, func() {
				_, _ = tt.GetMetric("otelcol_exporter_queue_batch_partition_cache_size")
			})

			close(release)
			require.Eventually(t, func() bool {
				return qb.queue.Size() == 0
			}, 5*time.Second, 5*time.Millisecond)
			require.NoError(t, qb.Shutdown(context.Background()))

			assert.True(t, scrapeOK, "metrics scrape blocked during outage eviction")
			assert.Equal(t, int64(cacheSize+numConsumers*100+numExtra), exportedItems.Load())
			assert.LessOrEqual(t, unmarshaled, int64(cacheSize+numConsumers*2+5),
				"persistent queue drained off disk into RAM during outage: unmarshaled=%d", unmarshaled)
			assert.LessOrEqual(t, goroutineDelta, cacheSize*2+numConsumers*4+15,
				"unbounded goroutines spawned during outage: goroutineDelta=%d", goroutineDelta)
		})
	}
}
