// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatch // import "go.opentelemetry.io/collector/exporter/exporterhelper/internal/queuebatch"
import (
	"context"
	"errors"
	"sync"

	lru "github.com/hashicorp/golang-lru/v2/simplelru"
	"go.uber.org/zap"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/queue"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/sender"
	queuebatchtelemetry "go.opentelemetry.io/collector/internal/telemetry/queuebatch"
)

type multiBatcher struct {
	cfg         BatchConfig
	wp          *workerPool
	sizer       request.Sizer
	partitioner Partitioner[request.Request]
	mergeCtx    func(context.Context, context.Context) context.Context
	consumeFunc sender.SendFunc[request.Request]
	partitions  *lru.LRU[string, *partitionBatcher]
	logger      *zap.Logger
	lock        sync.Mutex
	// removedWG tracks the shutdown of partitions removed from the cache, so Shutdown waits for their final flush.
	removedWG sync.WaitGroup
}

func newMultiBatcher(
	bCfg BatchConfig,
	sizer request.Sizer,
	wp *workerPool,
	set batcherSettings[request.Request],
) (*multiBatcher, error) {
	mb := &multiBatcher{
		cfg:         bCfg,
		wp:          wp,
		sizer:       sizer,
		partitioner: set.partitioner,
		mergeCtx:    set.mergeCtx,
		consumeFunc: set.next,
		logger:      set.logger,
	}

	cacheSize := bCfg.Partition.CacheSize

	// No eviction callback: removals are explicit so evicted partitions are shut down without holding mb.lock.
	cache, err := lru.NewLRU[string, *partitionBatcher](cacheSize, nil)
	if err != nil {
		return nil, err
	}

	mb.partitions = cache

	if err := errors.Join(
		set.obsMetrics.RegisterInt(queuebatchtelemetry.MetricPartitionCacheSize, mb.getActivePartitionsCount),
		set.obsMetrics.RegisterInt(queuebatchtelemetry.MetricPartitionCacheCapacity, func() int64 { return int64(cacheSize) }),
	); err != nil {
		return nil, err
	}

	return mb, nil
}

func (mb *multiBatcher) getPartition(ctx context.Context, req request.Request) (*partitionBatcher, *partitionBatcher) {
	key := mb.partitioner.GetKey(ctx, req)

	mb.lock.Lock()
	defer mb.lock.Unlock()

	// Fast path: partition already exists
	if pb, ok := mb.partitions.Get(key); ok {
		return pb, nil
	}

	var evicted *partitionBatcher
	if mb.partitions.Len() >= mb.cfg.Partition.CacheSize {
		if _, oldest, ok := mb.partitions.RemoveOldest(); ok {
			evicted = oldest
			mb.removedWG.Add(1)
		}
	}
	pb := newPartitionBatcher(mb.cfg, mb.sizer, mb.mergeCtx, mb.wp, mb.consumeFunc, mb.logger, nil)
	// Remove the partition from the LRU after the idle timeout.
	pb.onEmpty = func() { mb.removeIdle(key, pb) }
	_ = mb.partitions.Add(key, pb)
	_ = pb.Start(ctx, nil)
	return pb, evicted
}

// removeIdle removes pb after its idle timeout, unless pb was already evicted and key now maps to a newer partition.
func (mb *multiBatcher) removeIdle(key string, pb *partitionBatcher) {
	mb.lock.Lock()
	defer mb.lock.Unlock()
	if cur, ok := mb.partitions.Peek(key); ok && cur == pb {
		mb.partitions.Remove(key)
		// Run shutdown off pb's timer goroutine (which is tracked by pb.stopWG and would self-deadlock on stopWG.Wait).
		// Idle partitions are empty, so shutdownInternal does not acquire a worker unless a concurrent Consume raced.
		mb.removedWG.Go(pb.shutdownInternal)
	}
}

func (mb *multiBatcher) Start(context.Context, component.Host) error {
	return nil
}

func (mb *multiBatcher) Consume(ctx context.Context, req request.Request, done queue.Done) {
	shard, evicted := mb.getPartition(ctx, req)
	if evicted != nil {
		defer mb.removedWG.Done()
	}
	shard.Consume(ctx, req, done)
	if evicted != nil {
		// Shut down the evicted partition synchronously outside mb.lock and without holding a worker pool token:
		// preserves queue backpressure while never blocking mb.lock or deadlocking a single-worker pool.
		evicted.shutdownInternal()
	}
}

func (mb *multiBatcher) getActivePartitionsCount() int64 {
	mb.lock.Lock()
	defer mb.lock.Unlock()
	return int64(mb.partitions.Len())
}

func (mb *multiBatcher) Shutdown(ctx context.Context) error {
	mb.lock.Lock()
	pbs := mb.partitions.Values()
	mb.partitions.Purge()
	mb.lock.Unlock()

	var wg sync.WaitGroup
	for _, pb := range pbs {
		wg.Go(func() {
			_ = pb.Shutdown(ctx)
		})
	}
	wg.Wait()
	mb.removedWG.Wait()
	return nil
}
