// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatch

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/sdk/metric/metricdata"
	"go.opentelemetry.io/otel/sdk/metric/metricdata/metricdatatest"
	"go.uber.org/zap"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/experr"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/metadatatest"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/queue"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/requesttest"
	"go.opentelemetry.io/collector/exporter/exportertest"
	queuebatchtelemetry "go.opentelemetry.io/collector/internal/telemetry/queuebatch"
	"go.opentelemetry.io/collector/pdata/plog"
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

	// Eviction shutdown runs off the export worker pool, so a single worker cannot deadlock.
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

func TestMultiBatcher_IdleAndCapacityEvictionWithStreamingSplit(t *testing.T) {
	newSingleLog := func() request.Request {
		ld := plog.NewLogs()
		ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
		return newLogsRequest(ld)
	}

	t.Run("idle_eviction", func(t *testing.T) {
		ctx := context.Background()
		cfg := NewDefaultBatchConfig()
		cfg.FlushTimeout = 10 * time.Millisecond
		cfg.Partition.IdleTimeout = 20 * time.Millisecond
		cfg.MinSize = 10

		wp := newWorkerPool(1)
		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		var sends, records atomic.Int64

		mb, err := newMultiBatcher(cfg, request.NewItemsSizer(), wp, batcherSettings[request.Request]{
			partitioner: NewPartitioner(func(context.Context, request.Request) string { return "p" }),
			mergeCtx: func(a, _ context.Context) context.Context {
				once.Do(func() {
					close(entered)
					<-release
				})
				return a
			},
			next: func(_ context.Context, r request.Request) error {
				sends.Add(1)
				records.Add(int64(r.(*logsRequest).ld.LogRecordCount()))
				return nil
			},
			logger: zap.NewNop(),
		})
		require.NoError(t, err)
		require.NoError(t, mb.Start(ctx, componenttest.NewNopHost()))

		done := newFakeDone()
		mb.Consume(ctx, newSingleLog(), done)

		complete := make(chan struct{})
		go func() {
			defer close(complete)
			mb.Consume(ctx, newSingleLog(), done)
		}()

		<-entered
		// Wait past both FlushTimeout and IdleTimeout while the stream owns detached data.
		time.Sleep(60 * time.Millisecond)
		assert.Equal(t, int64(1), mb.getActivePartitionsCount())

		close(release)
		select {
		case <-complete:
		case <-time.After(time.Second):
			t.Fatal("streaming Consume deadlocked during idle timeout")
		}

		// After the stream finishes and the partition stays idle, it is evicted cleanly with one worker.
		assert.Eventually(t, func() bool {
			return mb.getActivePartitionsCount() == 0
		}, time.Second, 5*time.Millisecond)

		require.NoError(t, mb.Shutdown(ctx))
		assert.Equal(t, int64(1), sends.Load())
		assert.Equal(t, int64(2), records.Load())
		assert.Equal(t, int64(2), done.success.Load())
		assert.Equal(t, int64(0), done.errors.Load())
	})

	t.Run("capacity_eviction", func(t *testing.T) {
		ctx := context.Background()
		cfg := NewDefaultBatchConfig()
		cfg.FlushTimeout = 10 * time.Millisecond
		cfg.Partition.CacheSize = 1
		cfg.Partition.IdleTimeout = time.Minute
		cfg.MinSize = 10

		wp := newWorkerPool(1)
		entered := make(chan struct{})
		release := make(chan struct{})
		var once sync.Once
		var sends, records atomic.Int64

		mb, err := newMultiBatcher(cfg, request.NewItemsSizer(), wp, batcherSettings[request.Request]{
			partitioner: NewPartitioner(func(ctx context.Context, _ request.Request) string {
				return ctx.Value(partitionKey{}).(string)
			}),
			mergeCtx: func(a, _ context.Context) context.Context {
				once.Do(func() {
					close(entered)
					<-release
				})
				return a
			},
			next: func(_ context.Context, r request.Request) error {
				sends.Add(1)
				records.Add(int64(r.(*logsRequest).ld.LogRecordCount()))
				return nil
			},
			logger: zap.NewNop(),
		})
		require.NoError(t, err)
		require.NoError(t, mb.Start(ctx, componenttest.NewNopHost()))

		ctxP1 := context.WithValue(ctx, partitionKey{}, "p1")
		ctxP2 := context.WithValue(ctx, partitionKey{}, "p2")
		done := newFakeDone()
		mb.Consume(ctxP1, newSingleLog(), done)

		completeP1 := make(chan struct{})
		go func() {
			defer close(completeP1)
			mb.Consume(ctxP1, newSingleLog(), done)
		}()

		<-entered
		// Evict p1 via capacity limit while p1's streaming split holds detached data and wp has 1 worker.
		mb.Consume(ctxP2, newSingleLog(), done)
		assert.Equal(t, int64(1), mb.getActivePartitionsCount())
		assert.False(t, mb.partitions.Contains("p1"))
		assert.True(t, mb.partitions.Contains("p2"))

		close(release)
		select {
		case <-completeP1:
		case <-time.After(time.Second):
			t.Fatal("evicted partition deadlocked during streaming split")
		}

		require.NoError(t, mb.Shutdown(ctx))
		assert.Equal(t, int64(2), sends.Load())
		assert.Equal(t, int64(3), records.Load())
		assert.Equal(t, int64(3), done.success.Load())
		assert.Equal(t, int64(0), done.errors.Load())
	})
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

func TestMultiBatcher_ShutdownDrainsEvictedAndConcurrentConsumes(t *testing.T) {
	t.Run("evicted_handle", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			cfg := NewDefaultBatchConfig()
			cfg.MinSize = 10
			cfg.FlushTimeout = time.Hour
			cfg.Partition.CacheSize = 1

			started := make(chan struct{})
			release := make(chan struct{})
			quit := make(chan struct{})
			var extracted atomic.Int64
			reqA := &countingStreamRequest{chunks: 1, extracted: &extracted}
			reqB := &countingStreamRequest{chunks: 2, extracted: &extracted}

			mb, err := newMultiBatcher(cfg, request.NewItemsSizer(), newWorkerPool(1), batcherSettings[request.Request]{
				partitioner: NewPartitioner(func(_ context.Context, r request.Request) string {
					if r == reqA {
						return "a"
					}
					return "b"
				}),
				logger: zap.NewNop(),
				next: func(context.Context, request.Request) error {
					close(started)
					<-release
					return nil
				},
			})
			require.NoError(t, err)

			// Simulate a consumer pausing after getPartition("a") while "b" evicts "a".
			evicted := mb.getPartition(ctx, reqA)
			mb.getPartition(ctx, reqB)
			mb.evictWG.Wait()

			done := &captureDone{}
			evicted.Consume(ctx, reqA, done)
			<-started

			go func() {
				assert.NoError(t, mb.Shutdown(ctx))
				close(quit)
			}()
			synctest.Wait()

			select {
			case <-quit:
				t.Fatal("Shutdown returned while evicted partition export was still blocked")
			default:
			}
			assert.Empty(t, done.errors())

			close(release)
			<-quit
			evicted.stopWG.Wait()
			errs := done.errors()
			require.Len(t, errs, 1)
			assert.NoError(t, errs[0])
		})
	})

	t.Run("concurrent_consume_during_shutdown", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			cfg := NewDefaultBatchConfig()
			cfg.MinSize = 10
			cfg.FlushTimeout = time.Hour
			cfg.Partition.CacheSize = 1

			started := make(chan struct{})
			release := make(chan struct{})
			quit := make(chan struct{})
			var extracted atomic.Int64
			reqA := &countingStreamRequest{chunks: 1, extracted: &extracted}
			reqB := &countingStreamRequest{chunks: 2, extracted: &extracted}

			mb, err := newMultiBatcher(cfg, request.NewItemsSizer(), newWorkerPool(1), batcherSettings[request.Request]{
				partitioner: NewPartitioner(func(_ context.Context, r request.Request) string {
					if r == reqA {
						return "a"
					}
					return "b"
				}),
				logger: zap.NewNop(),
				next: func(context.Context, request.Request) error {
					close(started)
					<-release
					return nil
				},
			})
			require.NoError(t, err)

			doneA := &captureDone{}
			doneB := &captureDone{}
			mb.Consume(ctx, reqA, doneA)

			go func() {
				assert.NoError(t, mb.Shutdown(ctx))
				close(quit)
			}()
			<-started

			// Concurrent Consume during Shutdown must not allocate a partition or block on the worker pool.
			mb.Consume(ctx, reqB, doneB)
			assert.Equal(t, int64(0), mb.getActivePartitionsCount())
			assert.Nil(t, mb.getPartition(ctx, reqB))
			errsB := doneB.errors()
			require.Len(t, errsB, 1)
			assert.True(t, experr.IsShutdownErr(errsB[0]))

			close(release)
			<-quit
			errsA := doneA.errors()
			require.Len(t, errsA, 1)
			assert.NoError(t, errsA[0])
		})
	})

	t.Run("stale_on_empty_preserves_replacement", func(t *testing.T) {
		ctx := context.Background()
		cfg := NewDefaultBatchConfig()
		cfg.MinSize = 10
		cfg.FlushTimeout = 0
		cfg.Partition.CacheSize = 1

		mb, err := newMultiBatcher(cfg, request.NewItemsSizer(), newWorkerPool(1), batcherSettings[request.Request]{
			partitioner: NewPartitioner(func(ctx context.Context, _ request.Request) string {
				return ctx.Value(partitionKey{}).(string)
			}),
			logger: zap.NewNop(),
			next:   requesttest.NewSink().Export,
		})
		require.NoError(t, err)
		t.Cleanup(func() {
			require.NoError(t, mb.Shutdown(ctx))
		})

		ctxA := context.WithValue(ctx, partitionKey{}, "a")
		ctxB := context.WithValue(ctx, partitionKey{}, "b")
		p1 := mb.getPartition(ctxA, &requesttest.FakeRequest{Items: 1})
		require.NotNil(t, p1)
		p1.currentBatchMu.Lock()
		staleOnEmpty := p1.onEmpty
		p1.currentBatchMu.Unlock()
		require.NotNil(t, staleOnEmpty)

		// Evict p1 and install a new partition p2 under the same key "a".
		mb.getPartition(ctxB, &requesttest.FakeRequest{Items: 1})
		mb.evictWG.Wait()
		p2 := mb.getPartition(ctxA, &requesttest.FakeRequest{Items: 1})
		require.NotNil(t, p2)
		require.NotSame(t, p1, p2)

		staleOnEmpty()
		assert.Equal(t, int64(1), mb.getActivePartitionsCount())
		assert.Same(t, p2, mb.getPartition(ctxA, &requesttest.FakeRequest{Items: 1}))
	})

	t.Run("concurrent_shutdown_waits_for_in_flight_drain", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			cfg := NewDefaultBatchConfig()
			cfg.MinSize = 10
			cfg.FlushTimeout = time.Hour
			cfg.Partition.CacheSize = 2

			started := make(chan struct{})
			release := make(chan struct{})
			quit1 := make(chan struct{})
			quit2 := make(chan struct{})
			var extracted atomic.Int64
			reqA := &countingStreamRequest{chunks: 1, extracted: &extracted}

			mb, err := newMultiBatcher(cfg, request.NewItemsSizer(), newWorkerPool(1), batcherSettings[request.Request]{
				partitioner: NewPartitioner(func(context.Context, request.Request) string { return "a" }),
				logger:      zap.NewNop(),
				next: func(context.Context, request.Request) error {
					close(started)
					<-release
					return nil
				},
			})
			require.NoError(t, err)

			doneA := &captureDone{}
			mb.Consume(ctx, reqA, doneA)

			go func() {
				assert.NoError(t, mb.Shutdown(ctx))
				close(quit1)
			}()
			<-started

			go func() {
				assert.NoError(t, mb.Shutdown(ctx))
				close(quit2)
			}()
			synctest.Wait()

			select {
			case <-quit1:
				t.Fatal("first Shutdown returned early")
			case <-quit2:
				t.Fatal("second Shutdown returned early")
			default:
			}

			close(release)
			<-quit1
			<-quit2
			errsA := doneA.errors()
			require.Len(t, errsA, 1)
			assert.NoError(t, errsA[0])
		})
	})

	t.Run("admitted_consume_on_evicted_partition_drains_before_shutdown", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			cfg := NewDefaultBatchConfig()
			cfg.MinSize = 10
			cfg.FlushTimeout = time.Hour
			cfg.Partition.CacheSize = 1

			started := make(chan struct{})
			release := make(chan struct{})
			quit := make(chan struct{})
			var extracted atomic.Int64
			reqA := &countingStreamRequest{chunks: 1, extracted: &extracted}
			reqB := &countingStreamRequest{chunks: 2, extracted: &extracted}

			mb, err := newMultiBatcher(cfg, request.NewItemsSizer(), newWorkerPool(1), batcherSettings[request.Request]{
				partitioner: NewPartitioner(func(_ context.Context, r request.Request) string {
					if r == reqA {
						return "a"
					}
					return "b"
				}),
				logger: zap.NewNop(),
				next: func(context.Context, request.Request) error {
					close(started)
					<-release
					return nil
				},
			})
			require.NoError(t, err)

			// Mirror Consume's admission contract: hold both stopWG and consumeWG across eviction before shard.Consume.
			evicted, ok := mb.admitConsume(ctx, "a")
			require.True(t, ok)

			mb.getPartition(ctx, reqB)
			synctest.Wait()

			// Eviction has marked the partition inactive and must stay parked in stopWG.Wait
			// until the admitted consumer finishes submitting flushes and releases its reservation.
			evicted.currentBatchMu.Lock()
			active := evicted.active
			evicted.currentBatchMu.Unlock()
			assert.False(t, active)

			go func() {
				assert.NoError(t, mb.Shutdown(ctx))
				close(quit)
			}()
			synctest.Wait()

			select {
			case <-quit:
				t.Fatal("Shutdown returned while admitted consumer was still in flight")
			default:
			}

			done := &captureDone{}
			evicted.Consume(ctx, reqA, done)
			<-started
			evicted.stopWG.Done()
			mb.consumeWG.Done()
			synctest.Wait()

			select {
			case <-quit:
				t.Fatal("Shutdown returned while export started by admitted consumer was still blocked")
			default:
			}
			assert.Empty(t, done.errors())

			close(release)
			<-quit
			errs := done.errors()
			require.Len(t, errs, 1)
			assert.NoError(t, errs[0])
		})
	})

	t.Run("eviction_overlaps_admitted_consume", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			newReq func(*atomic.Int64) request.Request
		}{
			{
				name: "streaming",
				newReq: func(extracted *atomic.Int64) request.Request {
					return &countingStreamRequest{chunks: 1, extracted: extracted}
				},
			},
			{
				name: "fallback",
				newReq: func(_ *atomic.Int64) request.Request {
					return &requesttest.FakeRequest{Items: 1}
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				for range 1000 {
					synctest.Test(t, func(t *testing.T) {
						ctx := context.Background()
						cfg := NewDefaultBatchConfig()
						cfg.Partition.CacheSize = 1
						cfg.MinSize = 1
						cfg.FlushTimeout = time.Hour

						var extracted atomic.Int64
						reqA := tc.newReq(&extracted)
						reqB := tc.newReq(&extracted)
						release := make(chan struct{})

						mb, err := newMultiBatcher(cfg, request.NewItemsSizer(), newWorkerPool(2), batcherSettings[request.Request]{
							partitioner: NewPartitioner(func(_ context.Context, r request.Request) string {
								if r == reqB {
									return "b"
								}
								return "a"
							}),
							logger: zap.NewNop(),
							next: func(context.Context, request.Request) error {
								<-release
								return nil
							},
						})
						require.NoError(t, err)

						done := make(chanDone, 3)
						mb.Consume(ctx, reqA, done)

						// Pause an admitted consumer for "a" while "b" evicts "a" and parks eviction in stopWG.Wait.
						p, ok := mb.admitConsume(ctx, "a")
						require.True(t, ok)

						mb.getPartition(ctx, reqB)
						synctest.Wait()

						// Unblock the older export and resume immediately as its callback runs (before its deferred stopWG.Done).
						close(release)
						require.NoError(t, <-done)
						p.Consume(ctx, tc.newReq(&extracted), done)
						p.stopWG.Done()
						mb.consumeWG.Done()

						require.NoError(t, mb.Shutdown(ctx))
						require.NoError(t, <-done)
					})
				}
			})
		}
	})
}

type chanDone chan error

func (d chanDone) OnDone(err error) { d <- err }
