// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatch

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/multierr"
	"go.uber.org/zap"

	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/consumer/consumererror"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
)

type recordingDone struct {
	mu   sync.Mutex
	errs []error
}

func (d *recordingDone) OnDone(err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.errs = append(d.errs, err)
}

func (d *recordingDone) joined() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	var err error
	for _, e := range d.errs {
		err = multierr.Append(err, e)
	}
	return err
}

func TestPartitionBatcherExportsValidItemsBesideOversizedRecord(t *testing.T) {
	var mu sync.Mutex
	var exported []string
	consume := func(_ context.Context, req request.Request) error {
		mu.Lock()
		defer mu.Unlock()
		exported = append(exported, logBodies([]request.Request{req})...)
		return nil
	}

	cfg := BatchConfig{
		FlushTimeout: 0,
		Sizer:        request.SizerTypeBytes,
		MinSize:      1,
		MaxSize:      100,
	}
	ba := newPartitionBatcher(cfg, request.NewBytesSizer(), nil, newWorkerPool(1), consume, zap.NewNop(), nil)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

	done := &recordingDone{}
	oversized := strings.Repeat("x", 1000)
	ba.Consume(context.Background(), newLogsRequest(newLogsWithBodies(oversized, "a", "b", "c")), done)
	require.NoError(t, ba.Shutdown(context.Background()))

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(exported) == 3
	}, time.Second, 10*time.Millisecond)

	mu.Lock()
	got := append([]string(nil), exported...)
	mu.Unlock()
	assert.Equal(t, []string{"a", "b", "c"}, got, "valid records in the same batch must still be exported")
	assert.True(t, consumererror.IsPermanent(done.joined()))
}

func TestPartitionBatcherExportsValidPointsBesideOversizedDataPoint(t *testing.T) {
	var mu sync.Mutex
	var exported []int64
	consume := func(_ context.Context, req request.Request) error {
		mu.Lock()
		defer mu.Unlock()
		exported = append(exported, metricValues([]request.Request{req})...)
		return nil
	}

	small := newGaugeMetricWithValues([]int64{2}, nil)
	maxSize := int64(metricsMarshaler.MetricsSize(small) + 40)
	cfg := BatchConfig{
		FlushTimeout: 0,
		Sizer:        request.SizerTypeBytes,
		MinSize:      1,
		MaxSize:      maxSize,
	}
	ba := newPartitionBatcher(cfg, request.NewBytesSizer(), nil, newWorkerPool(1), consume, zap.NewNop(), nil)
	require.NoError(t, ba.Start(context.Background(), componenttest.NewNopHost()))

	done := &recordingDone{}
	ba.Consume(context.Background(), newMetricsRequest(newGaugeMetricWithValues([]int64{1, 2, 3, 4}, map[int]bool{0: true})), done)
	require.NoError(t, ba.Shutdown(context.Background()))

	require.Eventually(t, func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(exported) == 3
	}, time.Second, 10*time.Millisecond)

	mu.Lock()
	got := append([]int64(nil), exported...)
	mu.Unlock()
	assert.Equal(t, []int64{2, 3, 4}, got, "valid data points in the same batch must still be exported")
	assert.True(t, consumererror.IsPermanent(done.joined()))
}
