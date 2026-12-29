// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatch

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/multierr"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/queue"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/requesttest"
	"go.opentelemetry.io/collector/featuregate"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

type testContextKey string

const timestampKey testContextKey = "timestamp"

func TestPartitionBatcher_NoSplit_MinThresholdZero_TimeoutDisabled(t *testing.T) {
	tests := []struct {
		name       string
		sizerType  request.SizerType
		sizer      request.Sizer
		maxWorkers int
	}{
		{
			name:       "items/one_worker",
			sizerType:  request.SizerTypeItems,
			sizer:      request.NewItemsSizer(),
			maxWorkers: 1,
		},
		{
			name:       "items/three_workers",
			sizerType:  request.SizerTypeItems,
			sizer:      request.NewItemsSizer(),
			maxWorkers: 3,
		},
		{
			name:       "bytes/one_worker",
			sizerType:  request.SizerTypeBytes,
			sizer:      request.NewBytesSizer(),
			maxWorkers: 1,
		},
		{
			name:       "bytes/three_workers",
			sizerType:  request.SizerTypeBytes,
			sizer:      request.NewBytesSizer(),
			maxWorkers: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := BatchConfig{
				FlushTimeout: 0,
				Sizer:        tt.sizerType,
				MinSize:      0,
			}

			sink := requesttest.NewSink()
			ba := newPartitionBatcher(cfg, tt.sizer, nil, newWorkerPool(tt.maxWorkers), sink.Export, zap.NewNop(), nil)
			require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))
			t.Cleanup(func() {
				require.NoError(t, ba.Shutdown(context.Background()))
			})

			done := newFakeDone()
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 8, Bytes: 8}, done)
			sink.SetExportErr(errors.New("transient error"))
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 8, Bytes: 8}, done)
			<-time.After(10 * time.Millisecond)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 17, Bytes: 17}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 13, Bytes: 13}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 35, Bytes: 35}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 2, Bytes: 2}, done)
			assert.Eventually(t, func() bool {
				return sink.RequestsCount() == 5 && (sink.ItemsCount() == 75 || sink.BytesCount() == 75) &&
					done.errors.Load() == 1 && done.success.Load() == 5
			}, 1*time.Second, 10*time.Millisecond)
		})
	}
}

func TestPartitionBatcher_NoSplit_TimeoutDisabled(t *testing.T) {
	tests := []struct {
		name       string
		sizerType  request.SizerType
		sizer      request.Sizer
		maxWorkers int
	}{
		{
			name:       "items/one_worker",
			sizerType:  request.SizerTypeItems,
			sizer:      request.NewItemsSizer(),
			maxWorkers: 1,
		},
		{
			name:       "items/three_workers",
			sizerType:  request.SizerTypeItems,
			sizer:      request.NewItemsSizer(),
			maxWorkers: 3,
		},
		{
			name:       "bytes/one_worker",
			sizerType:  request.SizerTypeBytes,
			sizer:      request.NewBytesSizer(),
			maxWorkers: 1,
		},
		{
			name:       "bytes/three_workers",
			sizerType:  request.SizerTypeBytes,
			sizer:      request.NewBytesSizer(),
			maxWorkers: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := BatchConfig{
				FlushTimeout: 0,
				Sizer:        tt.sizerType,
				MinSize:      10,
			}

			sink := requesttest.NewSink()
			ba := newPartitionBatcher(cfg, tt.sizer, nil, newWorkerPool(tt.maxWorkers), sink.Export, zap.NewNop(), nil)
			require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

			done := newFakeDone()
			// These two requests will be dropped because of export error.
			sink.SetExportErr(errors.New("transient error"))
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 8, Bytes: 8}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 8, Bytes: 8}, done)
			<-time.After(10 * time.Millisecond)

			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 7, Bytes: 7}, done)
			// This requests will be dropped because of merge error.
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 8, Bytes: 8, MergeErr: errors.New("transient error")}, done)

			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 13, Bytes: 13}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 35, Bytes: 35}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 2, Bytes: 2}, done)

			// Only the requests with 7+13 and 35 will be flushed.
			assert.Eventually(t, func() bool {
				return sink.RequestsCount() == 2 && (sink.ItemsCount() == 55 || sink.BytesCount() == 55)
			}, 1*time.Second, 10*time.Millisecond)

			require.NoError(t, ba.Shutdown(context.Background()))

			// After shutdown the pending "current batch" is also flushed.
			assert.Equal(t, 3, sink.RequestsCount())
			assert.True(t, sink.ItemsCount() == 57 || sink.BytesCount() == 57)

			// Check that done callback is called for the right number of times.
			assert.EqualValues(t, 3, done.errors.Load())
			assert.EqualValues(t, 4, done.success.Load())
		})
	}
}

func TestPartitionBatcher_NoSplit_WithTimeout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Skipping test on Windows, see https://github.com/open-telemetry/opentelemetry-collector/issues/11869")
	}

	tests := []struct {
		name       string
		sizerType  request.SizerType
		sizer      request.Sizer
		maxWorkers int
	}{
		{
			name:       "items/one_worker",
			sizerType:  request.SizerTypeItems,
			sizer:      request.NewItemsSizer(),
			maxWorkers: 1,
		},
		{
			name:       "items/three_workers",
			sizerType:  request.SizerTypeItems,
			sizer:      request.NewItemsSizer(),
			maxWorkers: 3,
		},
		{
			name:       "bytes/one_worker",
			sizerType:  request.SizerTypeBytes,
			sizer:      request.NewBytesSizer(),
			maxWorkers: 1,
		},
		{
			name:       "bytes/three_workers",
			sizerType:  request.SizerTypeBytes,
			sizer:      request.NewBytesSizer(),
			maxWorkers: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := BatchConfig{
				FlushTimeout: 50 * time.Millisecond,
				Sizer:        tt.sizerType,
				MinSize:      100,
			}

			sink := requesttest.NewSink()
			ba := newPartitionBatcher(cfg, tt.sizer, nil, newWorkerPool(tt.maxWorkers), sink.Export, zap.NewNop(), nil)
			require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))
			t.Cleanup(func() {
				require.NoError(t, ba.Shutdown(context.Background()))
			})

			done := newFakeDone()
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 8, Bytes: 8}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 17, Bytes: 17}, done)
			// This requests will be dropped because of merge error.
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 8, Bytes: 8, MergeErr: errors.New("transient error")}, done)

			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 13, Bytes: 13}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 35, Bytes: 35}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 2, Bytes: 2}, done)
			assert.Eventually(t, func() bool {
				return sink.RequestsCount() == 1 && (sink.ItemsCount() == 75 || sink.BytesCount() == 75)
			}, 1*time.Second, 10*time.Millisecond)

			// Check that done callback is called for the right number of times.
			assert.EqualValues(t, 1, done.errors.Load())
			assert.EqualValues(t, 5, done.success.Load())
		})
	}
}

func TestPartitionBatcher_Split_TimeoutDisabled(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Skipping test on Windows, see https://github.com/open-telemetry/opentelemetry-collector/issues/11847")
	}

	tests := []struct {
		name       string
		sizerType  request.SizerType
		sizer      request.Sizer
		maxWorkers int
	}{
		{
			name:       "items/one_worker",
			sizerType:  request.SizerTypeItems,
			sizer:      request.NewItemsSizer(),
			maxWorkers: 1,
		},
		{
			name:       "items/three_workers",
			sizerType:  request.SizerTypeItems,
			sizer:      request.NewItemsSizer(),
			maxWorkers: 3,
		},
		{
			name:       "bytes/one_worker",
			sizerType:  request.SizerTypeBytes,
			sizer:      request.NewBytesSizer(),
			maxWorkers: 1,
		},
		{
			name:       "bytes/three_workers",
			sizerType:  request.SizerTypeBytes,
			sizer:      request.NewBytesSizer(),
			maxWorkers: 3,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := BatchConfig{
				FlushTimeout: 0,
				Sizer:        tt.sizerType,
				MinSize:      100,
				MaxSize:      100,
			}

			sink := requesttest.NewSink()
			ba := newPartitionBatcher(cfg, tt.sizer, nil, newWorkerPool(tt.maxWorkers), sink.Export, zap.NewNop(), nil)
			require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

			done := newFakeDone()
			// This requests will be dropped because of merge error.
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 8, Bytes: 8, MergeErr: errors.New("transient error")}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 8, Bytes: 8}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 17, Bytes: 17}, done)
			// This requests will be dropped because of merge error.
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 8, Bytes: 8, MergeErr: errors.New("transient error")}, done)

			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 13, Bytes: 13}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 35, Bytes: 35}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 2, Bytes: 2}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 30, Bytes: 30}, done)
			assert.Eventually(t, func() bool {
				return sink.RequestsCount() == 1 && (sink.ItemsCount() == 100 || sink.BytesCount() == 100)
			}, 1*time.Second, 10*time.Millisecond)

			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 900, Bytes: 900}, done)
			assert.Eventually(t, func() bool {
				return sink.RequestsCount() == 10 && (sink.ItemsCount() == 1000 || sink.BytesCount() == 1000)
			}, 1*time.Second, 10*time.Millisecond)

			// At this point the 7th not failing request is still pending.
			assert.EqualValues(t, 6, done.success.Load())

			require.NoError(t, ba.Shutdown(context.Background()))

			// After shutdown the pending "current batch" is also flushed.
			assert.Equal(t, 11, sink.RequestsCount())
			assert.True(t, sink.ItemsCount() == 1005 || sink.BytesCount() == 1005)

			// Check that done callback is called for the right number of times.
			assert.EqualValues(t, 2, done.errors.Load())
			assert.EqualValues(t, 7, done.success.Load())
		})
	}
}

func TestPartitionBatcher_Shutdown(t *testing.T) {
	cfg := BatchConfig{
		FlushTimeout: 100 * time.Second,
		Sizer:        request.SizerTypeItems,
		MinSize:      10,
	}

	sink := requesttest.NewSink()
	ba := newPartitionBatcher(cfg, request.NewItemsSizer(), nil, newWorkerPool(2), sink.Export, zap.NewNop(), nil)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

	done := newFakeDone()
	ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 1, Bytes: 1}, done)
	ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 2, Bytes: 2}, done)

	assert.Equal(t, 0, sink.RequestsCount())
	assert.Equal(t, 0, sink.ItemsCount())

	require.NoError(t, ba.Shutdown(context.Background()))

	assert.Equal(t, 1, sink.RequestsCount())
	assert.Equal(t, 3, sink.ItemsCount())

	// Check that done callback is called for the right number of times.
	assert.EqualValues(t, 0, done.errors.Load())
	assert.EqualValues(t, 2, done.success.Load())
}

func TestPartitionBatcher_MergeError(t *testing.T) {
	cfg := BatchConfig{
		FlushTimeout: 200 * time.Second,
		Sizer:        request.SizerTypeItems,
		MinSize:      5,
		MaxSize:      7,
	}

	sink := requesttest.NewSink()
	ba := newPartitionBatcher(cfg, request.NewItemsSizer(), nil, newWorkerPool(2), sink.Export, zap.NewNop(), nil)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() {
		require.NoError(t, ba.Shutdown(context.Background()))
	})

	done := newFakeDone()
	ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 9, Bytes: 9}, done)
	assert.Eventually(t, func() bool {
		return sink.RequestsCount() == 1 && sink.ItemsCount() == 7
	}, 1*time.Second, 10*time.Millisecond)

	sink.SetExportErr(errors.New("transient error"))
	ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 4, Bytes: 4}, done)
	assert.Eventually(t, func() bool {
		return done.errors.Load() == 2
	}, 1*time.Second, 10*time.Millisecond)

	// Check that done callback is called for the right number of times.
	assert.EqualValues(t, 2, done.errors.Load())
	assert.EqualValues(t, 0, done.success.Load())
}

func TestPartitionBatcher_PartialSuccessError(t *testing.T) {
	cfg := BatchConfig{
		FlushTimeout: 0,
		Sizer:        request.SizerTypeBytes,
		MinSize:      10,
		MaxSize:      15,
	}

	core, observed := observer.New(zap.WarnLevel)
	logger := zap.New(core)
	sink := requesttest.NewSink()
	ba := newPartitionBatcher(cfg, request.NewItemsSizer(), nil, newWorkerPool(1), sink.Export, logger, nil)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

	done := newFakeDone()
	req := &requesttest.FakeRequest{
		Items:          100,
		Bytes:          100,
		MergeErr:       errors.New("split error"),
		MergeErrResult: []request.Request{&requesttest.FakeRequest{Items: 10, Bytes: 15}},
	}
	ba.Consume(context.Background(), req, done)

	assert.Eventually(t, func() bool {
		logs := observed.All()
		if len(logs) == 0 {
			return false
		}
		log := logs[0]
		return log.Level == zap.WarnLevel &&
			log.Message == "Failed to split request."
	}, time.Second, 10*time.Millisecond)

	require.NoError(t, ba.Shutdown(context.Background()))

	// Verify that done callback was called with the returned batch and error for the split.
	assert.Equal(t, int64(1), done.errors.Load())
	assert.Equal(t, 1, sink.RequestsCount())
	assert.Equal(t, 10, sink.ItemsCount())
	assert.Equal(t, 15, sink.BytesCount())
}

func TestSPartitionBatcher_PartialSuccessError_AfterOkRequest(t *testing.T) {
	cfg := BatchConfig{
		FlushTimeout: 0,
		Sizer:        request.SizerTypeBytes,
		MinSize:      10,
		MaxSize:      15,
	}

	core, observed := observer.New(zap.WarnLevel)
	logger := zap.New(core)
	sink := requesttest.NewSink()
	ba := newPartitionBatcher(cfg, request.NewItemsSizer(), nil, newWorkerPool(1), sink.Export, logger, nil)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

	done := newFakeDone()
	ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 5, Bytes: 5}, done)
	req := &requesttest.FakeRequest{
		Items:          100,
		Bytes:          100,
		MergeErr:       errors.New("split error"),
		MergeErrResult: []request.Request{&requesttest.FakeRequest{Items: 10, Bytes: 15}},
	}
	ba.Consume(context.Background(), req, done)

	assert.Eventually(t, func() bool {
		logs := observed.All()
		if len(logs) == 0 {
			return false
		}
		log := logs[0]
		return log.Level == zap.WarnLevel &&
			log.Message == "Failed to split request."
	}, time.Second, 10*time.Millisecond)

	require.NoError(t, ba.Shutdown(context.Background()))

	// Verify that done callback was called with the success for the returned batch and error for the split.
	assert.Equal(t, int64(1), done.errors.Load())
	assert.Equal(t, int64(1), done.success.Load())
	assert.Equal(t, 1, sink.RequestsCount())
	assert.Equal(t, 10, sink.ItemsCount())
	assert.Equal(t, 15, sink.BytesCount())
}

type fakeDone struct {
	errors  *atomic.Int64
	success *atomic.Int64
}

func newFakeDone() fakeDone {
	return fakeDone{
		errors:  &atomic.Int64{},
		success: &atomic.Int64{},
	}
}

func (fd fakeDone) OnDone(err error) {
	if err != nil {
		fd.errors.Add(1)
	} else {
		fd.success.Add(1)
	}
}

func TestShardBatcher_EmptyRequestList(t *testing.T) {
	cfg := BatchConfig{
		FlushTimeout: 0,
		MinSize:      0,
	}

	sink := requesttest.NewSink()
	ba := newPartitionBatcher(cfg, request.NewItemsSizer(), nil, newWorkerPool(1), sink.Export, zap.NewNop(), nil)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() {
		require.NoError(t, ba.Shutdown(context.Background()))
	})

	done := newFakeDone()
	req := &requesttest.FakeRequest{
		Items:    1,
		MergeErr: errors.New("force empty list"),
	}
	ba.Consume(context.Background(), req, done)

	assert.Eventually(t, func() bool {
		return done.errors.Load() == 1
	}, time.Second, 10*time.Millisecond)
	assert.Equal(t, int64(0), done.success.Load())
	assert.Equal(t, 0, sink.RequestsCount())
}

func TestPartitionBatcher_ContextMerging(t *testing.T) {
	tests := []struct {
		name         string
		mergeCtxFunc func(ctx1, ctx2 context.Context) context.Context
	}{
		{
			name: "merge_context_with_timestamp",
			mergeCtxFunc: func(ctx1, _ context.Context) context.Context {
				return context.WithValue(ctx1, timestampKey, 1234)
			},
		},
		{
			name: "merge_context_returns_background",
			mergeCtxFunc: func(_, _ context.Context) context.Context {
				return context.Background()
			},
		},
		{
			name:         "nil_merge_context",
			mergeCtxFunc: nil,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := BatchConfig{
				FlushTimeout: 0,
				Sizer:        request.SizerTypeItems,
				MinSize:      10,
			}
			sink := requesttest.NewSink()
			ba := newPartitionBatcher(cfg, request.NewItemsSizer(), tt.mergeCtxFunc, newWorkerPool(1), sink.Export, zap.NewNop(), nil)
			require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

			done := newFakeDone()
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 8, Bytes: 8}, done)
			ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 8, Bytes: 8}, done)
			<-time.After(10 * time.Millisecond)
			assert.Equal(t, 1, sink.RequestsCount())
			assert.EqualValues(t, 2, done.success.Load())
		})
	}
}

func TestPartitionBatcher_OnEmptyCallbackTriggered(t *testing.T) {
	// Use a short idle timeout so the partition is reported empty quickly.
	cfg := BatchConfig{
		FlushTimeout: 10 * time.Millisecond,
		Sizer:        request.SizerTypeItems,
		MinSize:      100, // High min size to ensure data doesn't flush immediately
		Partition:    PartitionConfig{IdleTimeout: 100 * time.Millisecond},
	}

	sink := requesttest.NewSink()
	onEmptyCalled := &atomic.Int64{}
	onEmpty := func() {
		onEmptyCalled.Add(1)
	}

	ba := newPartitionBatcher(cfg, request.NewItemsSizer(), nil, newWorkerPool(1), sink.Export, zap.NewNop(), onEmpty)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() {
		require.NoError(t, ba.Shutdown(context.Background()))
	})

	// Consume some data below min threshold so it stays in currentBatch
	done := newFakeDone()
	ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 5}, done)

	// Wait for the batch to be flushed by timeout
	assert.Eventually(t, func() bool {
		return sink.RequestsCount() == 1
	}, 500*time.Millisecond, 10*time.Millisecond)

	// Now wait for the idle timeout (100ms).
	// The onEmpty callback should be called after the partition is idle for this duration.
	assert.Eventually(t, func() bool {
		return onEmptyCalled.Load() >= 1
	}, 500*time.Millisecond, 10*time.Millisecond)
}

func TestPartitionBatcher_OnEmptyNotCalledWithActiveData(t *testing.T) {
	// Test that onEmpty is NOT called when data keeps flowing
	cfg := BatchConfig{
		FlushTimeout: 20 * time.Millisecond,
		Sizer:        request.SizerTypeItems,
		MinSize:      5,
		Partition:    NewDefaultPartitionConfig(),
	}

	sink := requesttest.NewSink()
	onEmptyCalled := &atomic.Int64{}
	onEmpty := func() {
		onEmptyCalled.Add(1)
	}

	ba := newPartitionBatcher(cfg, request.NewItemsSizer(), nil, newWorkerPool(1), sink.Export, zap.NewNop(), onEmpty)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))
	t.Cleanup(func() {
		require.NoError(t, ba.Shutdown(context.Background()))
	})

	done := newFakeDone()
	// Keep sending data to prevent idle timeout
	for range 5 {
		ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 5}, done)
		time.Sleep(15 * time.Millisecond)
	}

	// Data was flowing, onEmpty should not have been called
	assert.Equal(t, int64(0), onEmptyCalled.Load())
	// But data should have been flushed
	assert.GreaterOrEqual(t, sink.RequestsCount(), 1)
}

func TestPartitionBatcher_SplitDoesNotEagerlyMaterializeChunks(t *testing.T) {
	const (
		numItems     = 64
		resourceSize = 128 * 1024
		itemSize     = 1024
		maxLiveDelta = 4 * 1024 * 1024
	)
	largeBytes := make([]byte, resourceSize)
	for i := range largeBytes {
		largeBytes[i] = 'r'
	}
	itemPayload := strings.Repeat("x", itemSize)

	tests := []struct {
		name    string
		newReq  func(n int) request.Request
		itemsOf func(request.Request) int
	}{
		{
			name: "logs",
			newReq: func(n int) request.Request {
				ld := plog.NewLogs()
				rl := ld.ResourceLogs().AppendEmpty()
				rl.Resource().Attributes().PutEmptyBytes("shared").FromRaw(largeBytes)
				lrs := rl.ScopeLogs().AppendEmpty().LogRecords()
				for range n {
					lrs.AppendEmpty().Body().SetStr(itemPayload)
				}
				return newLogsRequest(ld)
			},
			itemsOf: func(r request.Request) int { return r.ItemsCount() },
		},
		{
			name: "traces",
			newReq: func(n int) request.Request {
				td := ptrace.NewTraces()
				rs := td.ResourceSpans().AppendEmpty()
				rs.Resource().Attributes().PutEmptyBytes("shared").FromRaw(largeBytes)
				spans := rs.ScopeSpans().AppendEmpty().Spans()
				for range n {
					sp := spans.AppendEmpty()
					sp.SetName("s")
					sp.Attributes().PutStr("payload", itemPayload)
				}
				return newTracesRequest(td)
			},
			itemsOf: func(r request.Request) int { return r.ItemsCount() },
		},
		{
			name: "metrics",
			newReq: func(n int) request.Request {
				md := pmetric.NewMetrics()
				rm := md.ResourceMetrics().AppendEmpty()
				rm.Resource().Attributes().PutEmptyBytes("shared").FromRaw(largeBytes)
				dps := rm.ScopeMetrics().AppendEmpty().Metrics().AppendEmpty().SetEmptyGauge().DataPoints()
				for i := range n {
					dp := dps.AppendEmpty()
					dp.SetIntValue(int64(i))
					dp.Attributes().PutStr("payload", itemPayload)
				}
				return newMetricsRequest(md)
			},
			itemsOf: func(r request.Request) int { return r.ItemsCount() },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			singleSize := tt.newReq(1).BytesSize()
			req := tt.newReq(numItems)

			cfg := BatchConfig{
				FlushTimeout: 0,
				Sizer:        request.SizerTypeBytes,
				MinSize:      int64(singleSize),
				MaxSize:      int64(singleSize),
			}

			firstStarted := make(chan struct{})
			releaseFirst := make(chan struct{})
			var received atomic.Int64
			var once sync.Once

			ba := newPartitionBatcher(cfg, request.NewBytesSizer(), nil, newWorkerPool(1), func(_ context.Context, r request.Request) error {
				once.Do(func() {
					close(firstStarted)
					<-releaseFirst
				})
				received.Add(int64(tt.itemsOf(r)))
				return nil
			}, zap.NewNop(), nil)
			require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

			runtime.GC()
			var before runtime.MemStats
			runtime.ReadMemStats(&before)

			done := newFakeDone()
			consumeDone := make(chan struct{})
			go func() {
				defer close(consumeDone)
				ba.Consume(context.Background(), req, done)
			}()

			<-firstStarted
			time.Sleep(50 * time.Millisecond)

			runtime.GC()
			var during runtime.MemStats
			runtime.ReadMemStats(&during)

			var liveDelta int64
			if during.HeapAlloc > before.HeapAlloc {
				liveDelta = int64(during.HeapAlloc - before.HeapAlloc)
			}

			close(releaseFirst)
			<-consumeDone
			require.NoError(t, ba.Shutdown(context.Background()))

			t.Logf("live heap delta while worker 0 blocked: %d bytes", liveDelta)
			assert.Less(t, liveDelta, int64(maxLiveDelta),
				"expected streaming split to keep live heap delta under %d bytes while worker is blocked, got %d bytes",
				maxLiveDelta, liveDelta)
			assert.Equal(t, int64(numItems), received.Load())
			assert.Equal(t, int64(1), done.success.Load())
			assert.Equal(t, int64(0), done.errors.Load())
		})
	}
}

type countingStreamRequest struct {
	chunks         int
	extracted      *atomic.Int64
	mergeErr       error
	splitErr       error
	onMerge        func()
	afterYield     func(chunkIdx int)
	beforeSplitErr func()
}

var (
	_ request.Request   = (*countingStreamRequest)(nil)
	_ streamingSplitter = (*countingStreamRequest)(nil)
)

func (r *countingStreamRequest) ItemsCount() int { return r.chunks }
func (r *countingStreamRequest) BytesSize() int  { return r.chunks }

func (r *countingStreamRequest) MergeSplit(_ context.Context, maxSize int, szt request.SizerType, r2 request.Request) ([]request.Request, error) {
	var res []request.Request
	err := r.mergeSplitStream(maxSize, szt, r2, func(chunk request.Request) {
		res = append(res, chunk)
	})
	return res, err
}

func (r *countingStreamRequest) mergeSplitStream(maxSize int, _ request.SizerType, r2 request.Request, yield func(request.Request)) error {
	if r.mergeErr != nil {
		return r.mergeErr
	}
	total := r.chunks
	if r2 != nil {
		other, ok := r2.(*countingStreamRequest)
		if !ok {
			return errors.New("invalid input type")
		}
		if other.onMerge != nil {
			other.onMerge()
		}
		if other.mergeErr != nil {
			return other.mergeErr
		}
		total += other.chunks
		if r.splitErr == nil {
			r.splitErr = other.splitErr
		}
		if r.afterYield == nil {
			r.afterYield = other.afterYield
		}
	}
	if maxSize == 0 || total <= maxSize {
		r.extracted.Add(1)
		yield(&countingStreamRequest{chunks: total, extracted: r.extracted})
		if r.beforeSplitErr != nil {
			r.beforeSplitErr()
		}
		return r.splitErr
	}
	chunkIdx := 0
	for total > 0 {
		n := min(total, maxSize)
		total -= n
		r.extracted.Add(1)
		yield(&countingStreamRequest{chunks: n, extracted: r.extracted})
		chunkIdx++
		if r.afterYield != nil {
			r.afterYield(chunkIdx - 1)
		}
	}
	if r.beforeSplitErr != nil {
		r.beforeSplitErr()
	}
	return r.splitErr
}

func TestPartitionBatcher_StreamingSplitBoundsAndErrors(t *testing.T) {
	t.Run("extracts_bounded_chunks_while_worker_blocked", func(t *testing.T) {
		const numChunks = 20
		cfg := BatchConfig{
			FlushTimeout: 0,
			Sizer:        request.SizerTypeItems,
			MinSize:      1,
			MaxSize:      1,
		}
		var extracted atomic.Int64
		var received atomic.Int64
		firstStarted := make(chan struct{})
		releaseFirst := make(chan struct{})
		var once sync.Once

		ba := newPartitionBatcher(cfg, request.NewItemsSizer(), nil, newWorkerPool(1), func(_ context.Context, r request.Request) error {
			once.Do(func() {
				close(firstStarted)
				<-releaseFirst
			})
			received.Add(int64(r.ItemsCount()))
			return nil
		}, zap.NewNop(), nil)
		require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

		done := newFakeDone()
		consumeDone := make(chan struct{})
		go func() {
			defer close(consumeDone)
			ba.Consume(context.Background(), &countingStreamRequest{chunks: numChunks, extracted: &extracted}, done)
		}()

		<-firstStarted
		time.Sleep(50 * time.Millisecond)
		// At most 1 chunk in flight + 1 waiting on the worker + 1 lookahead triggering flush.
		assert.LessOrEqual(t, extracted.Load(), int64(3))

		close(releaseFirst)
		<-consumeDone
		require.NoError(t, ba.Shutdown(context.Background()))

		assert.Equal(t, int64(numChunks), extracted.Load())
		assert.Equal(t, int64(numChunks), received.Load())
		assert.Equal(t, int64(1), done.success.Load())
		assert.Equal(t, int64(0), done.errors.Load())
	})

	t.Run("existing_batch_merged_and_bounded_with_concurrent_shutdown", func(t *testing.T) {
		cfg := BatchConfig{
			FlushTimeout: 100 * time.Second,
			Sizer:        request.SizerTypeItems,
			MinSize:      5,
			MaxSize:      5,
		}
		var extracted atomic.Int64
		var received atomic.Int64
		firstStarted := make(chan struct{})
		releaseFirst := make(chan struct{})
		var once sync.Once

		ba := newPartitionBatcher(cfg, request.NewItemsSizer(), nil, newWorkerPool(1), func(_ context.Context, r request.Request) error {
			once.Do(func() {
				close(firstStarted)
				<-releaseFirst
			})
			received.Add(int64(r.ItemsCount()))
			return nil
		}, zap.NewNop(), nil)
		require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

		done1 := newFakeDone()
		ba.Consume(context.Background(), &countingStreamRequest{chunks: 2, extracted: &extracted}, done1)
		extracted.Store(0)

		done2 := newFakeDone()
		consumeDone := make(chan struct{})
		go func() {
			defer close(consumeDone)
			ba.Consume(context.Background(), &countingStreamRequest{chunks: 50, extracted: &extracted}, done2)
		}()

		<-firstStarted
		time.Sleep(50 * time.Millisecond)
		assert.LessOrEqual(t, extracted.Load(), int64(3))

		shutdownDone := make(chan struct{})
		go func() {
			defer close(shutdownDone)
			assert.NoError(t, ba.Shutdown(context.Background()))
		}()

		time.Sleep(20 * time.Millisecond)
		close(releaseFirst)
		<-consumeDone
		<-shutdownDone

		assert.Equal(t, int64(52), received.Load())
		assert.Equal(t, int64(1), done1.success.Load())
		assert.Equal(t, int64(0), done1.errors.Load())
		assert.Equal(t, int64(1), done2.success.Load())
		assert.Equal(t, int64(0), done2.errors.Load())
	})

	t.Run("existing_batch_preserved_on_merge_error", func(t *testing.T) {
		cfg := BatchConfig{
			FlushTimeout: 100 * time.Second,
			Sizer:        request.SizerTypeItems,
			MinSize:      10,
			MaxSize:      10,
		}
		var extracted atomic.Int64
		var reqs, items atomic.Int64
		ba := newPartitionBatcher(cfg, request.NewItemsSizer(), nil, newWorkerPool(1), func(_ context.Context, r request.Request) error {
			reqs.Add(1)
			items.Add(int64(r.ItemsCount()))
			return nil
		}, zap.NewNop(), nil)
		require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

		done1 := newFakeDone()
		ba.Consume(context.Background(), &countingStreamRequest{chunks: 3, extracted: &extracted}, done1)

		done2 := newFakeDone()
		ba.Consume(context.Background(), &requesttest.FakeRequest{Items: 2}, done2)
		assert.Equal(t, int64(1), done2.errors.Load())
		assert.Equal(t, int64(0), done2.success.Load())

		require.NoError(t, ba.Shutdown(context.Background()))
		assert.Equal(t, int64(1), reqs.Load())
		assert.Equal(t, int64(3), items.Load())
		assert.Equal(t, int64(1), done1.success.Load())
		assert.Equal(t, int64(0), done1.errors.Load())
	})

	t.Run("multi_chunk_partial_split_error_reports_once", func(t *testing.T) {
		cfg := BatchConfig{
			FlushTimeout: 0,
			Sizer:        request.SizerTypeItems,
			MinSize:      2,
			MaxSize:      2,
		}
		var extracted atomic.Int64
		var reqs, items atomic.Int64
		ba := newPartitionBatcher(cfg, request.NewItemsSizer(), nil, newWorkerPool(1), func(_ context.Context, r request.Request) error {
			reqs.Add(1)
			items.Add(int64(r.ItemsCount()))
			return nil
		}, zap.NewNop(), nil)
		require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

		done := newFakeDone()
		ba.Consume(context.Background(), &countingStreamRequest{chunks: 6, extracted: &extracted, splitErr: errors.New("oversized item")}, done)
		require.NoError(t, ba.Shutdown(context.Background()))

		assert.Equal(t, int64(3), reqs.Load())
		assert.Equal(t, int64(6), items.Load())
		assert.Equal(t, int64(1), done.errors.Load())
		assert.Equal(t, int64(0), done.success.Load())
	})

	t.Run("existing_batch_stays_buffered_below_min_size", func(t *testing.T) {
		cfg := BatchConfig{
			FlushTimeout: 100 * time.Second,
			Sizer:        request.SizerTypeItems,
			MinSize:      10,
			MaxSize:      10,
		}
		var extracted atomic.Int64
		var reqs, items atomic.Int64
		ba := newPartitionBatcher(cfg, request.NewItemsSizer(), nil, newWorkerPool(1), func(_ context.Context, r request.Request) error {
			reqs.Add(1)
			items.Add(int64(r.ItemsCount()))
			return nil
		}, zap.NewNop(), nil)
		require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

		done1 := newFakeDone()
		done2 := newFakeDone()
		ba.Consume(context.Background(), &countingStreamRequest{chunks: 3, extracted: &extracted}, done1)
		ba.Consume(context.Background(), &countingStreamRequest{chunks: 4, extracted: &extracted}, done2)
		assert.Equal(t, int64(0), reqs.Load())

		require.NoError(t, ba.Shutdown(context.Background()))
		assert.Equal(t, int64(1), reqs.Load())
		assert.Equal(t, int64(7), items.Load())
		assert.Equal(t, int64(1), done1.success.Load())
		assert.Equal(t, int64(1), done2.success.Load())
		assert.Equal(t, int64(0), done1.errors.Load())
		assert.Equal(t, int64(0), done2.errors.Load())
	})

	t.Run("zero_chunks_error_reports_once", func(t *testing.T) {
		cfg := BatchConfig{
			FlushTimeout: 0,
			Sizer:        request.SizerTypeItems,
			MinSize:      2,
			MaxSize:      2,
		}
		var extracted atomic.Int64
		var reqs atomic.Int64
		ba := newPartitionBatcher(cfg, request.NewItemsSizer(), nil, newWorkerPool(1), func(_ context.Context, _ request.Request) error {
			reqs.Add(1)
			return nil
		}, zap.NewNop(), nil)
		require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

		done := newFakeDone()
		ba.Consume(context.Background(), &countingStreamRequest{chunks: 2, extracted: &extracted, mergeErr: errors.New("boom")}, done)
		require.NoError(t, ba.Shutdown(context.Background()))

		assert.Equal(t, int64(0), reqs.Load())
		assert.Equal(t, int64(1), done.errors.Load())
		assert.Equal(t, int64(0), done.success.Load())
	})
}

func TestPartitionBatcher_StreamingSplit_FlushTimeout(t *testing.T) {
	t.Run("steady_arrivals_preserve_original_deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			var sent atomic.Int64
			ba := newPartitionBatcher(BatchConfig{
				FlushTimeout: time.Second,
				MinSize:      100,
				MaxSize:      100,
				Sizer:        request.SizerTypeItems,
			}, request.NewItemsSizer(), nil, newWorkerPool(1), func(_ context.Context, r request.Request) error {
				sent.Add(int64(r.ItemsCount()))
				return nil
			}, zap.NewNop(), nil)
			require.NoError(t, ba.Start(ctx, componenttest.NewNopHost()))

			done := newFakeDone()
			for i := range 4 {
				l := plog.NewLogs()
				l.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
				ba.Consume(ctx, newLogsRequest(l), done)
				synctest.Wait()
				assert.Equal(t, int64(0), sent.Load(), "arrival %d should remain buffered before 1s deadline", i)
				if i < 3 {
					time.Sleep(300 * time.Millisecond)
				}
			}
			// At 1.0s (100ms after the 4th arrival at 900ms), the original deadline expires.
			time.Sleep(100 * time.Millisecond)
			synctest.Wait()
			assert.Equal(t, int64(4), sent.Load())

			// Wait until 1.2s and send 4 more records spaced 300ms apart.
			time.Sleep(200 * time.Millisecond)
			for i := range 4 {
				l := plog.NewLogs()
				l.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
				ba.Consume(ctx, newLogsRequest(l), done)
				synctest.Wait()
				assert.Equal(t, int64(4), sent.Load(), "second batch arrival %d should remain buffered before its 1s deadline", i)
				if i < 3 {
					time.Sleep(300 * time.Millisecond)
				}
			}
			time.Sleep(100 * time.Millisecond)
			synctest.Wait()
			assert.Equal(t, int64(8), sent.Load())

			require.NoError(t, ba.Shutdown(ctx))
			assert.Equal(t, int64(8), done.success.Load())
			assert.Equal(t, int64(0), done.errors.Load())
		})
	})

	t.Run("expired_deadline_while_detached_flushes_immediately", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			var reqs, sent atomic.Int64
			ba := newPartitionBatcher(BatchConfig{
				FlushTimeout: time.Second,
				MinSize:      10,
				MaxSize:      10,
				Sizer:        request.SizerTypeItems,
			}, request.NewItemsSizer(), nil, newWorkerPool(1), func(_ context.Context, r request.Request) error {
				reqs.Add(1)
				sent.Add(int64(r.ItemsCount()))
				return nil
			}, zap.NewNop(), nil)
			require.NoError(t, ba.Start(ctx, componenttest.NewNopHost()))

			var extracted atomic.Int64
			done1 := newFakeDone()
			ba.Consume(ctx, &countingStreamRequest{chunks: 2, extracted: &extracted}, done1)

			time.Sleep(500 * time.Millisecond)
			entered := make(chan struct{})
			release := make(chan struct{})
			done2 := newFakeDone()
			consumeDone := make(chan struct{})
			go func() {
				defer close(consumeDone)
				ba.Consume(ctx, &countingStreamRequest{
					chunks:    3,
					extracted: &extracted,
					onMerge: func() {
						close(entered)
						<-release
					},
				}, done2)
			}()

			<-entered
			// Advance past the original 1s deadline while the batch is detached.
			time.Sleep(600 * time.Millisecond)
			synctest.Wait()
			assert.Equal(t, int64(0), sent.Load())

			close(release)
			<-consumeDone
			synctest.Wait()
			assert.Equal(t, int64(1), reqs.Load())
			assert.Equal(t, int64(5), sent.Load())

			require.NoError(t, ba.Shutdown(ctx))
			assert.Equal(t, int64(1), done1.success.Load())
			assert.Equal(t, int64(1), done2.success.Load())
			assert.Equal(t, int64(0), done1.errors.Load())
			assert.Equal(t, int64(0), done2.errors.Load())
		})
	})

	t.Run("expired_deadline_on_restore_batch_flushes_immediately", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			var reqs, sent atomic.Int64
			ba := newPartitionBatcher(BatchConfig{
				FlushTimeout: time.Second,
				MinSize:      10,
				MaxSize:      10,
				Sizer:        request.SizerTypeItems,
			}, request.NewItemsSizer(), nil, newWorkerPool(1), func(_ context.Context, r request.Request) error {
				reqs.Add(1)
				sent.Add(int64(r.ItemsCount()))
				return nil
			}, zap.NewNop(), nil)
			require.NoError(t, ba.Start(ctx, componenttest.NewNopHost()))

			var extracted atomic.Int64
			done1 := newFakeDone()
			ba.Consume(ctx, &countingStreamRequest{chunks: 2, extracted: &extracted}, done1)

			time.Sleep(500 * time.Millisecond)
			entered := make(chan struct{})
			release := make(chan struct{})
			done2 := newFakeDone()
			consumeDone := make(chan struct{})
			go func() {
				defer close(consumeDone)
				ba.Consume(ctx, &countingStreamRequest{
					chunks:    3,
					extracted: &extracted,
					mergeErr:  errors.New("merge failed"),
					onMerge: func() {
						close(entered)
						<-release
					},
				}, done2)
			}()

			<-entered
			time.Sleep(600 * time.Millisecond)
			synctest.Wait()
			assert.Equal(t, int64(0), sent.Load())

			close(release)
			<-consumeDone
			synctest.Wait()
			assert.Equal(t, int64(1), reqs.Load())
			assert.Equal(t, int64(2), sent.Load())
			assert.Equal(t, int64(1), done2.errors.Load())
			assert.Equal(t, int64(0), done2.success.Load())

			require.NoError(t, ba.Shutdown(ctx))
			assert.Equal(t, int64(1), done1.success.Load())
			assert.Equal(t, int64(0), done1.errors.Load())
		})
	})

	t.Run("concurrent_timer_reset_while_detached_preserves_deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			var sent atomic.Int64
			ba := newPartitionBatcher(BatchConfig{
				FlushTimeout: time.Second,
				MinSize:      10,
				MaxSize:      10,
				Sizer:        request.SizerTypeItems,
			}, request.NewItemsSizer(), nil, newWorkerPool(1), func(_ context.Context, r request.Request) error {
				sent.Add(int64(r.ItemsCount()))
				return nil
			}, zap.NewNop(), nil)
			require.NoError(t, ba.Start(ctx, componenttest.NewNopHost()))

			var extracted atomic.Int64
			done1 := newFakeDone()
			ba.Consume(ctx, &countingStreamRequest{chunks: 2, extracted: &extracted}, done1)

			time.Sleep(400 * time.Millisecond)
			entered := make(chan struct{})
			release := make(chan struct{})
			done2 := newFakeDone()
			consumeDone := make(chan struct{})
			go func() {
				defer close(consumeDone)
				ba.Consume(ctx, &countingStreamRequest{
					chunks:    3,
					extracted: &extracted,
					onMerge: func() {
						close(entered)
						<-release
					},
				}, done2)
			}()

			<-entered
			// At 700ms, a concurrent batch resets the shared timer to 1.7s and then flushes,
			// leaving currentBatch nil with the timer still armed for 1.7s.
			time.Sleep(300 * time.Millisecond)
			done3 := newFakeDone()
			ba.Consume(ctx, &countingStreamRequest{chunks: 4, extracted: &extracted}, done3)
			done4 := newFakeDone()
			ba.Consume(ctx, &countingStreamRequest{chunks: 6, extracted: &extracted}, done4)
			synctest.Wait()
			assert.Equal(t, int64(10), sent.Load())

			time.Sleep(100 * time.Millisecond)
			close(release)
			<-consumeDone
			synctest.Wait()
			assert.Equal(t, int64(10), sent.Load())

			// Original deadline is 1.0s (200ms away), not the concurrent batch's 1.7s.
			time.Sleep(200 * time.Millisecond)
			synctest.Wait()
			assert.Equal(t, int64(15), sent.Load())

			require.NoError(t, ba.Shutdown(ctx))
			assert.Equal(t, int64(1), done1.success.Load())
			assert.Equal(t, int64(1), done2.success.Load())
			assert.Equal(t, int64(1), done3.success.Load())
			assert.Equal(t, int64(1), done4.success.Load())
		})
	})

	t.Run("new_remainder_gets_fresh_flush_timeout", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			ctx := context.Background()
			var reqs, sent atomic.Int64
			ba := newPartitionBatcher(BatchConfig{
				FlushTimeout: time.Second,
				MinSize:      10,
				MaxSize:      10,
				Sizer:        request.SizerTypeItems,
			}, request.NewItemsSizer(), nil, newWorkerPool(1), func(_ context.Context, r request.Request) error {
				reqs.Add(1)
				sent.Add(int64(r.ItemsCount()))
				return nil
			}, zap.NewNop(), nil)
			require.NoError(t, ba.Start(ctx, componenttest.NewNopHost()))

			var extracted atomic.Int64
			done1 := newFakeDone()
			ba.Consume(ctx, &countingStreamRequest{chunks: 6, extracted: &extracted}, done1)

			time.Sleep(700 * time.Millisecond)
			done2 := newFakeDone()
			ba.Consume(ctx, &countingStreamRequest{chunks: 8, extracted: &extracted}, done2)
			synctest.Wait()
			assert.Equal(t, int64(1), reqs.Load())
			assert.Equal(t, int64(10), sent.Load())

			// Past original 1.0s deadline: the new 4-item remainder must still be buffered.
			time.Sleep(400 * time.Millisecond)
			synctest.Wait()
			assert.Equal(t, int64(1), reqs.Load())
			assert.Equal(t, int64(10), sent.Load())

			// At 1.7s (1.0s after the remainder was created), it flushes.
			time.Sleep(600 * time.Millisecond)
			synctest.Wait()
			assert.Equal(t, int64(2), reqs.Load())
			assert.Equal(t, int64(14), sent.Load())

			require.NoError(t, ba.Shutdown(ctx))
			assert.Equal(t, int64(1), done1.success.Load())
			assert.Equal(t, int64(1), done2.success.Load())
			assert.Equal(t, int64(0), done1.errors.Load())
			assert.Equal(t, int64(0), done2.errors.Load())
		})
	})
}

type captureDone struct {
	mu   sync.Mutex
	errs []error
}

func (cd *captureDone) OnDone(err error) {
	cd.mu.Lock()
	defer cd.mu.Unlock()
	cd.errs = append(cd.errs, err)
}

func (cd *captureDone) errors() []error {
	cd.mu.Lock()
	defer cd.mu.Unlock()
	out := make([]error, len(cd.errs))
	copy(out, cd.errs)
	return out
}

func TestPartitionBatcher_StreamingSplit_ErrorOrder(t *testing.T) {
	t.Run("oversized_log_record_precedes_export_errors", func(t *testing.T) {
		ctx := context.Background()
		ba := newPartitionBatcher(BatchConfig{
			MinSize: 1,
			MaxSize: 100,
			Sizer:   request.SizerTypeBytes,
		}, request.NewBytesSizer(), nil, newWorkerPool(1), func(context.Context, request.Request) error {
			return errors.New("export")
		}, zap.NewNop(), nil)

		ld := plog.NewLogs()
		records := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
		for _, n := range []int{60, 60, 60, 60, 500} {
			records.AppendEmpty().Body().SetStr(strings.Repeat("x", n))
		}

		done := &captureDone{}
		ba.Consume(ctx, newLogsRequest(ld), done)
		require.NoError(t, ba.Shutdown(ctx))

		got := done.errors()
		require.Len(t, got, 1)
		require.Error(t, got[0])
		assert.True(t, strings.HasPrefix(got[0].Error(), "single log record"), "got: %v", got[0])
		parts := multierr.Errors(got[0])
		require.Len(t, parts, 5)
		assert.True(t, strings.HasPrefix(parts[0].Error(), "single log record"), "got: %v", parts[0])
		for i := 1; i < len(parts); i++ {
			assert.Equal(t, "export", parts[i].Error())
		}
	})

	t.Run("split_error_precedes_already_completed_export_errors", func(t *testing.T) {
		ctx := context.Background()
		var exported atomic.Int64
		threeExported := make(chan struct{})
		var once sync.Once
		exportErr := errors.New("export failed")
		splitErr := errors.New("split failed")

		ba := newPartitionBatcher(BatchConfig{
			MinSize: 1,
			MaxSize: 1,
			Sizer:   request.SizerTypeItems,
		}, request.NewItemsSizer(), nil, newWorkerPool(1), func(context.Context, request.Request) error {
			if exported.Add(1) == 3 {
				once.Do(func() { close(threeExported) })
			}
			return exportErr
		}, zap.NewNop(), nil)

		var extracted atomic.Int64
		done := &captureDone{}
		ba.Consume(ctx, &countingStreamRequest{
			chunks:    4,
			extracted: &extracted,
			splitErr:  splitErr,
			beforeSplitErr: func() {
				// Wait until the first 3 dispatched chunks have completed their exports
				// before returning splitErr so workers definitely race ahead of splitErr.
				<-threeExported
			},
		}, done)
		require.NoError(t, ba.Shutdown(ctx))

		got := done.errors()
		require.Len(t, got, 1)
		parts := multierr.Errors(got[0])
		require.Len(t, parts, 5)
		assert.Equal(t, splitErr, parts[0])
		for i := 1; i < len(parts); i++ {
			assert.Equal(t, exportErr, parts[i])
		}
	})

	t.Run("single_chunk_split_error_precedes_export_error", func(t *testing.T) {
		ctx := context.Background()
		exportErr := errors.New("export failed")
		splitErr := errors.New("split failed")

		ba := newPartitionBatcher(BatchConfig{
			MinSize: 1,
			MaxSize: 1,
			Sizer:   request.SizerTypeItems,
		}, request.NewItemsSizer(), nil, newWorkerPool(1), func(context.Context, request.Request) error {
			return exportErr
		}, zap.NewNop(), nil)

		var extracted atomic.Int64
		done := &captureDone{}
		ba.Consume(ctx, &countingStreamRequest{
			chunks:    1,
			extracted: &extracted,
			splitErr:  splitErr,
		}, done)
		require.NoError(t, ba.Shutdown(ctx))

		got := done.errors()
		require.Len(t, got, 1)
		parts := multierr.Errors(got[0])
		require.Equal(t, []error{splitErr, exportErr}, parts)
	})
}

type unrefCaptureDone struct {
	unref   func(request.Request)
	req     request.Request
	capture *captureDone
	called  chan struct{}
	once    sync.Once
}

func (d *unrefCaptureDone) OnDone(err error) {
	if d.unref != nil {
		d.unref(d.req)
	}
	d.capture.OnDone(err)
	if d.called != nil {
		d.once.Do(func() { close(d.called) })
	}
}

func TestPartitionBatcher_StreamingSplit_ProtoPooling(t *testing.T) {
	require.NoError(t, featuregate.GlobalRegistry().Set("pdata.useProtoPooling", true))
	t.Cleanup(func() {
		require.NoError(t, featuregate.GlobalRegistry().Set("pdata.useProtoPooling", false))
	})

	signals := []struct {
		name     string
		refCount queue.ReferenceCounter[request.Request]
		newReq   func(n int) request.Request
		countOf  func(request.Request) int
	}{
		{
			name:     "logs",
			refCount: logsReferenceCounter{},
			newReq: func(n int) request.Request {
				ld := plog.NewLogs()
				lrs := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty().LogRecords()
				for range n {
					lrs.AppendEmpty()
				}
				return newLogsRequest(ld)
			},
			countOf: func(r request.Request) int { return r.(*logsRequest).ld.LogRecordCount() },
		},
		{
			name:     "metrics",
			refCount: metricsReferenceCounter{},
			newReq: func(n int) request.Request {
				md := pmetric.NewMetrics()
				dps := md.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty().Metrics().AppendEmpty().SetEmptyGauge().DataPoints()
				for i := range n {
					dps.AppendEmpty().SetIntValue(int64(i))
				}
				return newMetricsRequest(md)
			},
			countOf: func(r request.Request) int { return r.(*metricsRequest).md.DataPointCount() },
		},
		{
			name:     "traces",
			refCount: tracesReferenceCounter{},
			newReq: func(n int) request.Request {
				td := ptrace.NewTraces()
				spans := td.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans()
				for range n {
					spans.AppendEmpty().SetName("s")
				}
				return newTracesRequest(td)
			},
			countOf: func(r request.Request) int { return r.(*tracesRequest).td.SpanCount() },
		},
	}

	for _, sig := range signals {
		t.Run(sig.name+"/exports_11_of_11_items", func(t *testing.T) {
			ctx := context.Background()
			var sentItems atomic.Int64
			ba := newPartitionBatcher(BatchConfig{
				FlushTimeout: time.Second,
				MinSize:      2,
				MaxSize:      2,
				Sizer:        request.SizerTypeItems,
			}, request.NewItemsSizer(), nil, newWorkerPool(1), func(_ context.Context, r request.Request) error {
				sentItems.Add(int64(sig.countOf(r)))
				return nil
			}, zap.NewNop(), nil)
			require.NoError(t, ba.Start(ctx, componenttest.NewNopHost()))

			capDone := &captureDone{}
			for _, size := range []int{1, 10} {
				r := sig.newReq(size)
				ba.Consume(ctx, r, &unrefCaptureDone{
					unref:   sig.refCount.Unref,
					req:     r,
					capture: capDone,
				})
			}
			require.NoError(t, ba.Shutdown(ctx))
			assert.Equal(t, int64(11), sentItems.Load())
			errs := capDone.errors()
			require.Len(t, errs, 2)
			assert.NoError(t, errs[0])
			assert.NoError(t, errs[1])
		})

		t.Run(sig.name+"/exports_all_items_and_preserves_first_chunk_error", func(t *testing.T) {
			ctx := context.Background()
			errChunk0 := errors.New("chunk 0 export failed")
			errChunk1 := errors.New("later chunk export failed")
			var sentItems atomic.Int64
			var sentChunks atomic.Int64

			ba := newPartitionBatcher(BatchConfig{
				FlushTimeout: time.Second,
				MinSize:      2,
				MaxSize:      2,
				Sizer:        request.SizerTypeItems,
			}, request.NewItemsSizer(), nil, newWorkerPool(1), func(_ context.Context, r request.Request) error {
				idx := sentChunks.Add(1) - 1
				sentItems.Add(int64(sig.countOf(r)))
				if idx == 0 {
					return errChunk0
				}
				return errChunk1
			}, zap.NewNop(), nil)
			require.NoError(t, ba.Start(ctx, componenttest.NewNopHost()))

			req1 := sig.newReq(1)
			done1 := &unrefCaptureDone{
				unref:   sig.refCount.Unref,
				req:     req1,
				capture: &captureDone{},
				called:  make(chan struct{}),
			}
			req2 := sig.newReq(10)
			done2 := &unrefCaptureDone{
				unref:   sig.refCount.Unref,
				req:     req2,
				capture: &captureDone{},
				called:  make(chan struct{}),
			}

			ba.Consume(ctx, req1, done1)
			ba.Consume(ctx, req2, done2)

			// Wait for existing.done to complete while the 1-item remainder is still buffered.
			select {
			case <-done1.called:
			case <-time.After(time.Second):
				t.Fatal("existing.done waited for buffered remainder")
			}

			assert.Eventually(t, func() bool {
				return sentChunks.Load() == 5 && sentItems.Load() == 10
			}, time.Second, 5*time.Millisecond)

			// Chaining another batch into the detached remainder must preserve all items without races.
			req3 := sig.newReq(10)
			done3 := &unrefCaptureDone{
				unref:   sig.refCount.Unref,
				req:     req3,
				capture: &captureDone{},
				called:  make(chan struct{}),
			}
			ba.Consume(ctx, req3, done3)

			select {
			case <-done2.called:
			case <-time.After(time.Second):
				t.Fatal("second request callback waited for buffered remainder")
			}

			require.NoError(t, ba.Shutdown(ctx))
			assert.Equal(t, int64(21), sentItems.Load())

			errs1 := done1.capture.errors()
			require.Len(t, errs1, 1)
			assert.Equal(t, []error{errChunk0}, multierr.Errors(errs1[0]))

			errs2 := done2.capture.errors()
			require.Len(t, errs2, 1)
			assert.Equal(t, []error{errChunk0, errChunk1, errChunk1, errChunk1, errChunk1, errChunk1}, multierr.Errors(errs2[0]))

			errs3 := done3.capture.errors()
			require.Len(t, errs3, 1)
			assert.Equal(t, []error{errChunk1, errChunk1, errChunk1, errChunk1, errChunk1, errChunk1}, multierr.Errors(errs3[0]))
		})
	}

	t.Run("existing_done_waits_for_split_loop_and_forwards_only_chunk0_error", func(t *testing.T) {
		ctx := context.Background()
		errChunk0 := errors.New("chunk 0 failed")
		errLater := errors.New("later chunk failed")
		splitErr := errors.New("split failed")

		chunk0Exported := make(chan struct{})
		releaseChunk2 := make(chan struct{})
		var exported atomic.Int64

		wp := newWorkerPool(1)
		ba := newPartitionBatcher(BatchConfig{
			FlushTimeout: 0,
			MinSize:      2,
			MaxSize:      2,
			Sizer:        request.SizerTypeItems,
		}, request.NewItemsSizer(), nil, wp, func(context.Context, request.Request) error {
			switch exported.Add(1) - 1 {
			case 0:
				defer close(chunk0Exported)
				return errChunk0
			case 2:
				<-releaseChunk2
				return errLater
			default:
				return errLater
			}
		}, zap.NewNop(), nil)

		var extracted atomic.Int64
		var checkedBeforeReturn atomic.Bool
		done1 := &captureDone{}
		done2 := &captureDone{}
		ba.Consume(ctx, &countingStreamRequest{chunks: 1, extracted: &extracted}, done1)

		consumeDone := make(chan struct{})
		go func() {
			defer close(consumeDone)
			ba.Consume(ctx, &countingStreamRequest{
				chunks:    5,
				extracted: &extracted,
				splitErr:  splitErr,
				afterYield: func(chunkIdx int) {
					if chunkIdx == 1 {
						// Wait until chunk 0's worker has returned its token (so OnDone already ran)
						// while mergeSplitStream is still running.
						<-chunk0Exported
						if assert.Eventually(t, func() bool {
							return len(wp.workers) == 1
						}, time.Second, time.Millisecond) {
							assert.Empty(t, done1.errors())
							checkedBeforeReturn.Store(true)
						}
					}
				},
			}, done2)
		}()

		<-consumeDone
		assert.True(t, checkedBeforeReturn.Load())
		// Once mergeSplitStream returns, existing.done fires with only chunk 0's error even while chunk 2 is blocked.
		errs1 := done1.errors()
		require.Len(t, errs1, 1)
		assert.Equal(t, []error{errChunk0}, multierr.Errors(errs1[0]))

		close(releaseChunk2)
		require.NoError(t, ba.Shutdown(ctx))

		errs2 := done2.errors()
		require.Len(t, errs2, 1)
		assert.Equal(t, []error{splitErr, errChunk0, errLater, errLater}, multierr.Errors(errs2[0]))
	})
}

func TestPartitionBatcher_IdleCallbackShutdownNoRace(t *testing.T) {
	for range 2000 {
		p := newPartitionBatcher(BatchConfig{}, request.NewItemsSizer(), nil, newWorkerPool(1), nil, zap.NewNop(), func() {})
		p.stopWG.Go(p.flushCurrentBatchOrRemovePartition)
		p.shutdownInternal()
		p.currentBatchMu.Lock()
		assert.Nil(t, p.onEmpty)
		p.currentBatchMu.Unlock()
	}
}
