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
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/xpdata/pref"
	pdatareq "go.opentelemetry.io/collector/pdata/xpdata/request"
)

var (
	logsMarshaler   = &plog.ProtoMarshaler{}
	logsUnmarshaler = &plog.ProtoUnmarshaler{}
)

// NewLogsQueueBatchSettings returns a new QueueBatchSettings to configure to WithQueueBatch when using plog.Logs.
// Experimental: This API is at the early stage of development and may change without backward compatibility
// until https://github.com/open-telemetry/opentelemetry-collector/issues/8122 is resolved.
func NewLogsQueueBatchSettings() Settings[request.Request] {
	return Settings[request.Request]{
		ReferenceCounter: logsReferenceCounter{},
		Encoding:         logsEncoding{},
	}
}

var (
	_ request.Request      = (*logsRequest)(nil)
	_ request.ErrorHandler = (*logsRequest)(nil)
)

type logsRequest struct {
	ld      plog.Logs
	sizes   sizer.SizeCache
	partial request.Request
	splits  []request.Request
}

var logsPool = sync.Pool{New: func() any {
	return &logsRequest{
		sizes: sizer.NewSizeCache(),
	}
}}

func newLogsRequest(ld plog.Logs) request.Request {
	l := logsPool.Get().(*logsRequest)
	l.ld = ld
	// reset the size cache
	l.sizes.Update(sizer.SizerTypeItems, -1)
	return l
}

func (req *logsRequest) Dispose() {
	if req.partial != nil {
		req.partial.Dispose()
	}
	for _, s := range req.splits {
		s.Dispose()
	}
	logsPool.Put(req)
}

type logsEncoding struct{}

var _ encoding[request.Request] = logsEncoding{}

func (logsEncoding) Unmarshal(bytes []byte) (context.Context, request.Request, error) {
	ctx, logs, err := pdatareq.UnmarshalLogs(bytes)
	if errors.Is(err, pdatareq.ErrInvalidFormat) {
		// fall back to unmarshaling without context
		logs, err = logsUnmarshaler.UnmarshalLogs(bytes)
	}
	return ctx, newLogsRequest(logs), err
}

func (logsEncoding) Marshal(ctx context.Context, req request.Request) ([]byte, error) {
	return pdatareq.MarshalLogs(ctx, req.(*logsRequest).ld)
}

var _ queue.ReferenceCounter[request.Request] = logsReferenceCounter{}

type logsReferenceCounter struct{}

func (logsReferenceCounter) Ref(req request.Request) {
	pref.RefLogs(req.(*logsRequest).ld)
}

func (logsReferenceCounter) Unref(req request.Request) {
	pref.UnrefLogs(req.(*logsRequest).ld)
}

func (req *logsRequest) OnError(err error) request.Request {
	if logError, ok := errors.AsType[consumererror.Logs](err); ok {
		subRequest := newLogsRequest(logError.Data())
		req.partial = subRequest
		return subRequest
	}
	return req
}

func (req *logsRequest) ItemsCount() int {
	return req.sizes.SizeOf(sizer.SizerTypeItems, func() int { return req.ld.LogRecordCount() })
}

func (req *logsRequest) size(sz sizer.Sizer) int {
	return req.sizes.SizeOf(sz.SizerType, func() int { return sz.LogsSize(req.ld) })
}

func (req *logsRequest) BytesSize() int {
	return req.sizes.SizeOf(sizer.SizerTypeBytes, func() int { return logsMarshaler.LogsSize(req.ld) })
}

// RequestConsumeFromLogs returns a RequestConsumeFunc that consumes plog.Logs.
func RequestConsumeFromLogs(pusher consumer.ConsumeLogsFunc) request.RequestConsumeFunc {
	return func(ctx context.Context, request request.Request) error {
		return pusher.ConsumeLogs(ctx, request.(*logsRequest).ld)
	}
}

// RequestFromLogs returns a RequestFromLogsFunc that converts plog.Logs into a Request.
func RequestFromLogs() request.RequestConverterFunc[plog.Logs] {
	return func(_ context.Context, ld plog.Logs) (request.Request, error) {
		return newLogsRequest(ld), nil
	}
}
