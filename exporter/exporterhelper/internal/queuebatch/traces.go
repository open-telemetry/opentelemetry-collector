// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatch // import "go.opentelemetry.io/collector/exporter/exporterhelper/internal/queuebatch"

import (
	"context"
	"errors"
	"sync"

	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumererror"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/queue"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/sizer"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pdata/xpdata/pref"
	pdatareq "go.opentelemetry.io/collector/pdata/xpdata/request"
)

var (
	tracesMarshaler   = &ptrace.ProtoMarshaler{}
	tracesUnmarshaler = &ptrace.ProtoUnmarshaler{}
)

// NewTracesQueueBatchSettings returns a new QueueBatchSettings to configure to WithQueueBatch when using ptrace.Traces.
// Experimental: This API is at the early stage of development and may change without backward compatibility
// until https://github.com/open-telemetry/opentelemetry-collector/issues/8122 is resolved.
func NewTracesQueueBatchSettings() Settings[request.Request] {
	return Settings[request.Request]{
		ReferenceCounter: tracesReferenceCounter{},
		Encoding:         tracesEncoding{},
	}
}

var (
	_ request.Request      = (*tracesRequest)(nil)
	_ request.ErrorHandler = (*tracesRequest)(nil)
)

type tracesRequest struct {
	td      ptrace.Traces
	sizes   sizer.SizeCache
	partial request.Request
	splits  []request.Request
}

var tracesPool = sync.Pool{New: func() any {
	return &tracesRequest{
		sizes: sizer.NewSizeCache(),
	}
}}

func newTracesRequest(td ptrace.Traces) request.Request {
	t := tracesPool.Get().(*tracesRequest)
	t.td = td
	// reset the size cache
	t.sizes.Update(sizer.SizerTypeItems, -1)
	return t
}

func (req *tracesRequest) Dispose() {
	if req.partial != nil {
		req.partial.Dispose()
	}
	for _, s := range req.splits {
		s.Dispose()
	}
	tracesPool.Put(req)
}

type tracesEncoding struct{}

var _ encoding[request.Request] = tracesEncoding{}

func (tracesEncoding) Unmarshal(bytes []byte) (context.Context, request.Request, error) {
	ctx, traces, err := pdatareq.UnmarshalTraces(bytes)
	if errors.Is(err, pdatareq.ErrInvalidFormat) {
		// fall back to unmarshaling without context
		traces, err = tracesUnmarshaler.UnmarshalTraces(bytes)
	}
	return ctx, newTracesRequest(traces), err
}

func (tracesEncoding) Marshal(ctx context.Context, req request.Request) ([]byte, error) {
	return pdatareq.MarshalTraces(ctx, req.(*tracesRequest).td)
}

var _ queue.ReferenceCounter[request.Request] = tracesReferenceCounter{}

type tracesReferenceCounter struct{}

func (tracesReferenceCounter) Ref(req request.Request) {
	pref.RefTraces(req.(*tracesRequest).td)
}

func (tracesReferenceCounter) Unref(req request.Request) {
	pref.UnrefTraces(req.(*tracesRequest).td)
}

func (req *tracesRequest) OnError(err error) request.Request {
	if traceError, ok := errors.AsType[consumererror.Traces](err); ok {
		subRequest := newTracesRequest(traceError.Data())
		req.partial = subRequest
		return subRequest
	}
	return req
}

func (req *tracesRequest) ItemsCount() int {
	return req.sizes.SizeOf(sizer.SizerTypeItems, func() int { return req.td.SpanCount() })
}

func (req *tracesRequest) size(sz sizer.Sizer) int {
	return req.sizes.SizeOf(sz.SizerType, func() int { return sz.TracesSize(req.td) })
}

func (req *tracesRequest) BytesSize() int {
	return req.sizes.SizeOf(sizer.SizerTypeBytes, func() int { return tracesMarshaler.TracesSize(req.td) })
}

// RequestConsumeFromTraces returns a RequestConsumeFunc that consumes ptrace.Traces.
func RequestConsumeFromTraces(pusher consumer.ConsumeTracesFunc) request.RequestConsumeFunc {
	return func(ctx context.Context, request request.Request) error {
		return pusher.ConsumeTraces(ctx, request.(*tracesRequest).td)
	}
}

// RequestFromTraces returns a RequestConverterFunc that converts ptrace.Traces into a Request.
func RequestFromTraces() request.RequestConverterFunc[ptrace.Traces] {
	return func(_ context.Context, traces ptrace.Traces) (request.Request, error) {
		return newTracesRequest(traces), nil
	}
}
