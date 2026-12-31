// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatch

import (
	"context"
	"fmt"
	"strconv"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configoptional"
	"go.opentelemetry.io/collector/config/configstorage"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/hosttest"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/queue"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/storagetest"
	"go.opentelemetry.io/collector/exporter/exportertest"
	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pipeline"
)

// benchTraces builds a deterministic trace payload with resource, scope and span attributes,
// spread over a few resources and scopes like a tail-sampled gateway batch.
func benchTraces(spans int) ptrace.Traces {
	td := ptrace.NewTraces()
	const resources, scopes = 4, 2
	perScope := spans / (resources * scopes)
	n := 0
	for r := range resources {
		rs := td.ResourceSpans().AppendEmpty()
		ra := rs.Resource().Attributes()
		ra.PutStr("service.name", "service-"+strconv.Itoa(r))
		ra.PutStr("service.namespace", "shop")
		ra.PutStr("k8s.pod.name", "checkout-7d9f8b6c5-x"+strconv.Itoa(r))
		ra.PutStr("k8s.namespace.name", "production")
		ra.PutStr("host.name", "ip-10-0-1-"+strconv.Itoa(r))
		for s := range scopes {
			ss := rs.ScopeSpans().AppendEmpty()
			ss.Scope().SetName("io.opentelemetry.instrumentation-" + strconv.Itoa(s))
			ss.Scope().SetVersion("2.10.0")
			for range perScope {
				sp := ss.Spans().AppendEmpty()
				var tid [16]byte
				var sid [8]byte
				tid[0], tid[1], sid[0], sid[1] = byte(n), byte(n>>8), byte(n), byte(n>>8)
				sp.SetTraceID(pcommon.TraceID(tid))
				sp.SetSpanID(pcommon.SpanID(sid))
				sp.SetName("GET /api/v1/orders/{id}")
				sp.SetKind(ptrace.SpanKindServer)
				sp.SetStartTimestamp(pcommon.Timestamp(1_700_000_000_000_000_000 + n))
				sp.SetEndTimestamp(pcommon.Timestamp(1_700_000_000_050_000_000 + n))
				a := sp.Attributes()
				a.PutStr("http.request.method", "GET")
				a.PutStr("url.path", "/api/v1/orders/"+strconv.Itoa(n))
				a.PutInt("http.response.status_code", 200)
				a.PutStr("server.address", "orders.production.svc.cluster.local")
				a.PutInt("server.port", 8080)
				a.PutStr("user_agent.original", "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36")
				a.PutStr("network.protocol.version", "1.1")
				a.PutDouble("app.cart.total", 123.45)
				sp.Status().SetCode(ptrace.StatusCodeOk)
				n++
			}
		}
	}
	return td
}

var benchSpanSizes = []int{512, 1024, 4096}

// BenchmarkTracesEncoding isolates the persistent queue trace encoding.
func BenchmarkTracesEncoding(b *testing.B) {
	enc := tracesEncoding{}
	for _, spans := range benchSpanSizes {
		td := benchTraces(spans)
		buf, err := enc.Marshal(context.Background(), newTracesRequest(td))
		require.NoError(b, err)
		b.Run(fmt.Sprintf("spans=%d/bytes=%d/Marshal", spans, len(buf)), func(b *testing.B) {
			req := newTracesRequest(td)
			b.ReportAllocs()
			b.SetBytes(int64(len(buf)))
			for b.Loop() {
				_, _ = enc.Marshal(context.Background(), req)
			}
		})
		b.Run(fmt.Sprintf("spans=%d/bytes=%d/Unmarshal", spans, len(buf)), func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(buf)))
			for b.Loop() {
				_, _, _ = enc.Unmarshal(buf)
			}
		})
		b.Run(fmt.Sprintf("spans=%d/bytes=%d/BytesSize", spans, len(buf)), func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				_ = newTracesRequest(td).BytesSize()
			}
		})
	}
}

// BenchmarkPersistentQueueTraces measures Offer, Read and Done for trace requests through the
// persistent queue with an in-memory storage client and an immediate sink.
func BenchmarkPersistentQueueTraces(b *testing.B) {
	for _, spans := range benchSpanSizes {
		for _, consumers := range []int{1, 10} {
			b.Run(fmt.Sprintf("spans=%d/consumers=%d", spans, consumers), func(b *testing.B) {
				benchmarkPersistentQueueTraces(b, spans, consumers)
			})
		}
	}
}

func benchmarkPersistentQueueTraces(b *testing.B, spans, consumers int) {
	const perIter = 32
	td := benchTraces(spans)

	var wg sync.WaitGroup
	storageID := component.MustNewIDWithName("file_storage", "bench")
	set := queue.Settings[request.Request]{
		SizerType:        request.SizerTypeBytes,
		Capacity:         1 << 34,
		NumConsumers:     consumers,
		BlockOnOverflow:  true,
		Signal:           pipeline.SignalTraces,
		StorageID:        configoptional.Some(configstorage.ID(storageID)),
		ReferenceCounter: tracesReferenceCounter{},
		Encoding:         tracesEncoding{},
		ID:               component.NewID(exportertest.NopType),
		Telemetry:        componenttest.NewNopTelemetrySettings(),
	}
	q, err := queue.NewQueue[request.Request](set, func(_ context.Context, _ request.Request, done queue.Done) {
		done.OnDone(nil)
		wg.Done()
	})
	require.NoError(b, err)
	host := hosttest.NewHost(map[component.ID]component.Component{
		storageID: storagetest.NewMockStorageExtension(nil),
	})
	require.NoError(b, q.Start(context.Background(), host))

	// Prebuild independent requests outside the timer; the queue does not mutate them.
	reqs := make([]request.Request, perIter)
	for i := range reqs {
		c := ptrace.NewTraces()
		td.CopyTo(c)
		reqs[i] = newTracesRequest(c)
	}

	b.ReportAllocs()
	b.ResetTimer()
	for b.Loop() {
		wg.Add(perIter)
		for _, r := range reqs {
			// Fresh size cache per offer, as a new request would have in production.
			r.(*tracesRequest).sizes = request.NewSizeCache()
			if err := q.Offer(context.Background(), r); err != nil {
				b.Fatal(err)
			}
		}
		wg.Wait()
	}
	b.StopTimer()
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*perIter), "ns/request")
	b.ReportMetric(float64(b.Elapsed().Nanoseconds())/float64(b.N*perIter*spans), "ns/span")
	require.NoError(b, q.Shutdown(context.Background()))
}
