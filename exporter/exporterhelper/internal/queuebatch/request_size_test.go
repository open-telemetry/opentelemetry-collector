// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatch // import "go.opentelemetry.io/collector/exporter/exporterhelper/internal/queuebatch"

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/consumer/consumererror"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
	"go.opentelemetry.io/collector/internal/testutil"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pdata/testdata"
)

// These tests check how logs, metrics, and traces requests use request.SizeCache:
// that a cached size always equals a from-scratch computation over the request's
// current content, across merges and splits in both sizer dimensions.

// sizeCacheSignal describes one telemetry type for the shared size-cache tests.
type sizeCacheSignal struct {
	name string
	// newReq builds a request holding a generated payload of the given size.
	newReq     func(count int) request.Request
	retryError func() error
	// freshSizes returns the from-scratch item count and byte size for a
	// request's current content, bypassing whatever the request has cached.
	freshSizes func(request.Request) (items, bytes int)
	// bytesOf returns the serialized size of a generated payload, used to pick
	// a split threshold for the bytes dimension.
	bytesOf func(count int) int
	// appendPayload adds more data to a request behind its back, without going
	// through merge/split, so a cached size becomes observably stale.
	appendPayload func(r request.Request, count int)
	// exactByteSplitAccounting reports whether the incremental byte accounting in
	// split matches a from-scratch marshal of the remainder.
	//
	// It does not for metrics, and the cause is in the extract*DataPoints
	// functions rather than in the cache: they report a removed size that sums
	// the moved data points, but ignore the enclosing Gauge/Sum/Histogram message
	// losing a byte of length prefix when its content drops below a varint width
	// boundary. The reported size is then too small and the remainder too large.
	// This predates the cache; split has always stored the same value. Logs and
	// traces apply that correction at every level they split, so they are exact.
	exactByteSplitAccounting bool
}

func sizeCacheSignals() []sizeCacheSignal {
	return []sizeCacheSignal{
		{
			name:       "logs",
			newReq:     func(count int) request.Request { return newLogsRequest(testdata.GenerateLogs(count)) },
			retryError: func() error { return consumererror.NewLogs(errors.New("retry"), testdata.GenerateLogs(2)) },
			freshSizes: func(r request.Request) (int, int) {
				dst := plog.NewLogs()
				r.(*logsRequest).ld.CopyTo(dst)
				clone := newLogsRequest(dst)
				return clone.ItemsCount(), clone.BytesSize()
			},
			bytesOf: func(count int) int { return logsMarshaler.LogsSize(testdata.GenerateLogs(count)) },
			appendPayload: func(r request.Request, count int) {
				testdata.GenerateLogs(count).ResourceLogs().MoveAndAppendTo(r.(*logsRequest).ld.ResourceLogs())
			},
			exactByteSplitAccounting: true,
		},
		{
			name:       "metrics",
			newReq:     func(count int) request.Request { return newMetricsRequest(testdata.GenerateMetrics(count)) },
			retryError: func() error { return consumererror.NewMetrics(errors.New("retry"), testdata.GenerateMetrics(2)) },
			freshSizes: func(r request.Request) (int, int) {
				dst := pmetric.NewMetrics()
				r.(*metricsRequest).md.CopyTo(dst)
				clone := newMetricsRequest(dst)
				return clone.ItemsCount(), clone.BytesSize()
			},
			bytesOf: func(count int) int { return metricsMarshaler.MetricsSize(testdata.GenerateMetrics(count)) },
			appendPayload: func(r request.Request, count int) {
				testdata.GenerateMetrics(count).ResourceMetrics().MoveAndAppendTo(r.(*metricsRequest).md.ResourceMetrics())
			},
		},
		{
			name:       "traces",
			newReq:     func(count int) request.Request { return newTracesRequest(testdata.GenerateTraces(count)) },
			retryError: func() error { return consumererror.NewTraces(errors.New("retry"), testdata.GenerateTraces(2)) },
			freshSizes: func(r request.Request) (int, int) {
				dst := ptrace.NewTraces()
				r.(*tracesRequest).td.CopyTo(dst)
				clone := newTracesRequest(dst)
				return clone.ItemsCount(), clone.BytesSize()
			},
			bytesOf: func(count int) int { return tracesMarshaler.TracesSize(testdata.GenerateTraces(count)) },
			appendPayload: func(r request.Request, count int) {
				testdata.GenerateTraces(count).ResourceSpans().MoveAndAppendTo(r.(*tracesRequest).td.ResourceSpans())
			},
			exactByteSplitAccounting: true,
		},
	}
}

// TestRequestSizesAreCached asserts that the size accessors serve the cache
// instead of recomputing. It appends to the request's payload out of band, which
// merge/split never do, so only a recomputation would observe the new data: a
// size that still reports the pre-append value proves it came from the cache.
func TestRequestSizesAreCached(t *testing.T) {
	for _, sig := range sizeCacheSignals() {
		t.Run(sig.name, func(t *testing.T) {
			req := sig.newReq(5)
			items, bytes := req.ItemsCount(), req.BytesSize()

			sig.appendPayload(req, 3)

			// The append must be big enough to change both dimensions, otherwise
			// this test would pass against a cache that never caches.
			grownItems, grownBytes := sig.freshSizes(req)
			require.Greater(t, grownItems, items)
			require.Greater(t, grownBytes, bytes)

			assert.Equal(t, items, req.ItemsCount(), "ItemsCount must serve the cached value")
			assert.Equal(t, bytes, req.BytesSize(), "BytesSize must serve the cached value")
		})
	}
}

func TestRequestMergePreservesCachedSizes(t *testing.T) {
	for _, sig := range sizeCacheSignals() {
		for _, szt := range []request.SizerType{request.SizerTypeItems, request.SizerTypeBytes} {
			t.Run(sig.name+"/"+szt.String(), func(t *testing.T) {
				batch, incoming := sig.newReq(5), sig.newReq(7)
				// The queue measured both requests before batching.
				wantItems := batch.ItemsCount() + incoming.ItemsCount()
				wantBytes := batch.BytesSize() + incoming.BytesSize()

				res, err := batch.MergeSplit(t.Context(), 0, szt, incoming)
				require.NoError(t, err)
				require.Len(t, res, 1)
				merged := res[0]
				items, bytes := sig.freshSizes(merged)
				require.Equal(t, wantItems, items)
				require.Equal(t, wantBytes, bytes)
				assert.Zero(t, incoming.ItemsCount())
				assert.Zero(t, incoming.BytesSize())

				// Only a cache miss would see this out-of-band append.
				sig.appendPayload(merged, 3)
				assert.Equal(t, wantItems, merged.ItemsCount())
				assert.Equal(t, wantBytes, merged.BytesSize())
			})
		}
	}
}

func TestRetryRequestsSharePayload(t *testing.T) {
	for _, sig := range sizeCacheSignals() {
		for _, mergeBy := range []request.SizerType{request.SizerTypeItems, request.SizerTypeBytes} {
			t.Run(sig.name+"/"+mergeBy.String(), func(t *testing.T) {
				handler := sig.newReq(4).(request.ErrorHandler)
				retry := sig.retryError()
				dst, src := handler.OnError(retry), handler.OnError(retry)
				require.NotSame(t, dst, src)
				items, bytes := sig.freshSizes(dst)
				checkSizes := func(r request.Request) {
					t.Helper()
					assert.Equal(t, items, r.ItemsCount())
					assert.Equal(t, bytes, r.BytesSize())
				}
				// Warm both caches before moving the shared resource slice to itself.
				checkSizes(dst)
				checkSizes(src)
				merged, err := dst.MergeSplit(t.Context(), 0, mergeBy, src)
				require.NoError(t, err)
				require.Len(t, merged, 1)
				checkSizes(merged[0])
				checkSizes(src)

				splitBy, limit := request.SizerTypeBytes, bytes
				if mergeBy == request.SizerTypeBytes {
					splitBy, limit = request.SizerTypeItems, items
				}
				parts, err := merged[0].MergeSplit(t.Context(), limit, splitBy, nil)
				require.NoError(t, err)
				require.Len(t, parts, 1)
				gotItems, gotBytes := sig.freshSizes(parts[0])
				assert.Equal(t, items, gotItems)
				assert.Equal(t, bytes, gotBytes)
			})
		}
	}
}

func TestSequentialRetryViews(t *testing.T) {
	for _, sig := range sizeCacheSignals() {
		for _, tc := range []struct {
			name    string
			mergeBy request.SizerType
			partial bool
		}{
			{"items", request.SizerTypeItems, false},
			{"bytes", request.SizerTypeBytes, false},
			{"partial", request.SizerTypeItems, true},
		} {
			t.Run(sig.name+"/"+tc.name, func(t *testing.T) {
				dst := sig.newReq(2)
				handler := dst.(request.ErrorHandler)
				retry := sig.retryError()
				a, b := handler.OnError(retry), handler.OnError(retry)
				// Only warm the dimension the merge won't measure.
				for _, r := range []request.Request{dst, a, b} {
					if tc.mergeBy == request.SizerTypeItems {
						r.BytesSize()
					} else {
						r.ItemsCount()
					}
				}

				// Moving all or part of a changes b's payload behind its cache.
				if tc.partial {
					parts, err := a.MergeSplit(t.Context(), 1, tc.mergeBy, nil)
					require.NoError(t, err)
					require.Greater(t, len(parts), 1)
				} else {
					first, err := dst.MergeSplit(t.Context(), 0, tc.mergeBy, a)
					require.NoError(t, err)
					require.Len(t, first, 1)
					dst = first[0]
				}
				merged, err := dst.MergeSplit(t.Context(), 0, tc.mergeBy, b)
				require.NoError(t, err)
				require.Len(t, merged, 1)
				items, bytes := sig.freshSizes(merged[0])
				assert.Equal(t, items, merged[0].ItemsCount())
				assert.Equal(t, bytes, merged[0].BytesSize())

				splitBy, limit := request.SizerTypeBytes, bytes
				if tc.mergeBy == request.SizerTypeBytes {
					splitBy, limit = request.SizerTypeItems, items
				}
				parts, err := merged[0].MergeSplit(t.Context(), limit, splitBy, nil)
				require.NoError(t, err)
				require.Len(t, parts, 1)
			})
		}
	}
}

func TestMetricsByteSplitThenItemMerge(t *testing.T) {
	measured := func() request.Request {
		req := newMetricsRequest(testdata.GenerateMetrics(2))
		req.BytesSize()
		return req
	}
	tail := func(t *testing.T) request.Request {
		t.Helper()
		// Splitting inside a metric can leave the tail's cached byte size one byte high.
		parts, err := measured().MergeSplit(t.Context(), 200, request.SizerTypeBytes, nil)
		require.NoError(t, err)
		require.Greater(t, len(parts), 1)
		return parts[len(parts)-1]
	}
	failedSplit := func(t *testing.T) request.Request {
		t.Helper()
		// The empty resource fits, but there is no room for a data point.
		md := pmetric.NewMetrics()
		md.ResourceMetrics().AppendEmpty().SetSchemaUrl("meta")
		testdata.GenerateMetrics(2).ResourceMetrics().MoveAndAppendTo(md.ResourceMetrics())
		req := newMetricsRequest(md)
		parts, err := req.MergeSplit(t.Context(), 16, request.SizerTypeBytes, nil)
		require.Error(t, err)
		require.Empty(t, parts)
		return req
	}
	checkMerge := func(t *testing.T, dst, src request.Request, wantPoints int) {
		t.Helper()
		out, err := dst.MergeSplit(t.Context(), 0, request.SizerTypeItems, src)
		require.NoError(t, err)
		require.Len(t, out, 1)
		wire, err := metricsMarshaler.MarshalMetrics(out[0].(*metricsRequest).md)
		require.NoError(t, err)
		assert.Equal(t, len(wire), out[0].BytesSize())

		// At exactly the encoded size there must be no empty second request.
		bounded, err := out[0].MergeSplit(t.Context(), len(wire), request.SizerTypeBytes, nil)
		require.NoError(t, err)
		require.Len(t, bounded, 1)
		assert.Equal(t, wantPoints, bounded[0].(*metricsRequest).md.DataPointCount())
		assert.Equal(t, wantPoints, bounded[0].ItemsCount())
	}

	t.Run("tail_as_destination", func(t *testing.T) { checkMerge(t, tail(t), measured(), 5) })
	t.Run("tail_as_source", func(t *testing.T) { checkMerge(t, measured(), tail(t), 5) })
	t.Run("tail_self", func(t *testing.T) {
		req := tail(t)
		checkMerge(t, req, req, 1)
	})
	t.Run("failed_split_destination", func(t *testing.T) { checkMerge(t, failedSplit(t), measured(), 8) })
	t.Run("failed_split_source", func(t *testing.T) { checkMerge(t, measured(), failedSplit(t), 8) })
}

// BenchmarkRequestBatchSendSizeBytes measures enqueue and send size reporting
// with item-based batching. Payload generation is excluded from the timing.
func BenchmarkRequestBatchSendSizeBytes(b *testing.B) {
	testutil.SkipGCHeavyBench(b)
	for _, sig := range sizeCacheSignals() {
		b.Run(sig.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				batch, incoming := sig.newReq(128), sig.newReq(128)
				b.StartTimer()

				batch.ItemsCount()
				batch.BytesSize()
				incoming.ItemsCount()
				incoming.BytesSize()
				res, err := batch.MergeSplit(b.Context(), 0, request.SizerTypeItems, incoming)
				if err != nil {
					b.Fatal(err)
				}
				res[0].ItemsCount()
				res[0].BytesSize()
			}
		})
	}
}

// When the incoming request lacks the other dimension, the merged request
// must compute it lazily. Appending before the first read exposes an eager computation.
func TestRequestSizeCacheCrossDimension(t *testing.T) {
	for _, sig := range sizeCacheSignals() {
		t.Run(sig.name+"/merge_by_items_then_read_bytes", func(t *testing.T) {
			batch := sig.newReq(5)
			// Populate BOTH caches so a missing invalidation would surface as staleness.
			_ = batch.ItemsCount()
			_ = batch.BytesSize()

			res, err := batch.MergeSplit(context.Background(), 0, request.SizerTypeItems, sig.newReq(7))
			require.NoError(t, err)
			merged := res[len(res)-1]

			wantItems, _ := sig.freshSizes(merged)
			assert.Equal(t, wantItems, merged.ItemsCount(), "items after items-merge")
			sig.appendPayload(merged, 3)
			_, wantBytes := sig.freshSizes(merged)
			assert.Equal(t, wantBytes, merged.BytesSize(), "bytes must be recomputed, not stale")
		})

		t.Run(sig.name+"/merge_by_bytes_then_read_items", func(t *testing.T) {
			batch := sig.newReq(5)
			_ = batch.ItemsCount()
			_ = batch.BytesSize()

			res, err := batch.MergeSplit(context.Background(), 0, request.SizerTypeBytes, sig.newReq(7))
			require.NoError(t, err)
			merged := res[len(res)-1]

			_, wantBytes := sig.freshSizes(merged)
			assert.Equal(t, wantBytes, merged.BytesSize(), "bytes after bytes-merge")
			sig.appendPayload(merged, 3)
			wantItems, _ := sig.freshSizes(merged)
			assert.Equal(t, wantItems, merged.ItemsCount(), "items must be recomputed, not stale")
		})
	}
}

// TestRequestCachedSizeMatchesRecompute exercises long merge/split sequences
// for both sizer dimensions and asserts that every resulting request's cached
// ItemsCount()/BytesSize() equals a from-scratch recomputation over identical
// content. This covers the incremental cache maintenance in both mergeTo and
// split (including the split boundary that produces multiple requests).
func TestRequestCachedSizeMatchesRecompute(t *testing.T) {
	for _, sig := range sizeCacheSignals() {
		cases := []struct {
			name    string
			szt     request.SizerType
			maxSize int
		}{
			{"items_no_split", request.SizerTypeItems, 0},
			{"items_forced_splits", request.SizerTypeItems, 20},
			{"bytes_no_split", request.SizerTypeBytes, 0},
			{"bytes_forced_splits", request.SizerTypeBytes, sig.bytesOf(20)},
		}

		for _, tc := range cases {
			t.Run(sig.name+"/"+tc.name, func(t *testing.T) {
				// A bytes-dimension split feeds the incremental accounting of the
				// extract* helpers into the cache, and that is not exact for metrics.
				inexact := !sig.exactByteSplitAccounting &&
					tc.szt == request.SizerTypeBytes && tc.maxSize > 0
				sawDrift := false

				batch := sig.newReq(3)
				for i := range 50 {
					res, err := batch.MergeSplit(context.Background(), tc.maxSize, tc.szt, sig.newReq(11))
					require.NoError(t, err)
					require.NotEmpty(t, res)
					for _, r := range res {
						wantItems, wantBytes := sig.freshSizes(r)
						assert.Equalf(t, wantItems, r.ItemsCount(), "iter %d: ItemsCount", i)
						if !inexact {
							assert.Equalf(t, wantBytes, r.BytesSize(), "iter %d: BytesSize", i)
							continue
						}
						// Pin the direction of the drift rather than ignore it. The
						// cached value must never undercount, so a batch built from
						// it cannot exceed max_size.
						gotBytes := r.BytesSize()
						assert.GreaterOrEqualf(t, gotBytes, wantBytes, "iter %d: BytesSize must not undercount", i)
						sawDrift = sawDrift || gotBytes != wantBytes
					}
					batch = res[len(res)-1]
				}

				if inexact {
					// If the accounting ever becomes exact, drop exactByteSplitAccounting
					// for this signal instead of leaving a check that no longer applies.
					assert.True(t, sawDrift, "expected inexact byte accounting, but every value matched a recompute")
				}
			})
		}
	}
}
