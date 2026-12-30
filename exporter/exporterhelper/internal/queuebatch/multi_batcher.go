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
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/experr"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/queue"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/sender"
	queuebatchtelemetry "go.opentelemetry.io/collector/internal/telemetry/queuebatch"
)

var errBatcherShutdown = experr.NewShutdownErr(errors.New("batcher is shutting down"))

type multiBatcher struct {
	cfg          BatchConfig
	wp           *workerPool
	sizer        request.Sizer
	partitioner  Partitioner[request.Request]
	mergeCtx     func(context.Context, context.Context) context.Context
	consumeFunc  sender.SendFunc[request.Request]
	partitions   *lru.LRU[string, *partitionBatcher]
	logger       *zap.Logger
	lock         sync.Mutex
	shuttingDown bool
	consumeWG    sync.WaitGroup
	evictWG      sync.WaitGroup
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

	// Create LRU cache with eviction callback
	cache, err := lru.NewLRU[string, *partitionBatcher](cacheSize, func(_ string, pb *partitionBatcher) {
		// Run eviction shutdown off the export worker pool so shutdown waiting on
		// pending flushes or active streams cannot deadlock with worker pool tokens.
		if mb.shuttingDown {
			return
		}
		mb.evictWG.Go(pb.shutdownInternal)
	})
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

func (mb *multiBatcher) getPartition(ctx context.Context, req request.Request) *partitionBatcher {
	key := mb.partitioner.GetKey(ctx, req)

	mb.lock.Lock()
	defer mb.lock.Unlock()
	return mb.getPartitionLocked(ctx, key)
}

func (mb *multiBatcher) getPartitionLocked(ctx context.Context, key string) *partitionBatcher {
	if mb.shuttingDown {
		return nil
	}

	// Fast path: partition already exists
	if pb, ok := mb.partitions.Get(key); ok {
		return pb
	}

	// Create new partition with onEmpty callback to remove from LRU after idle timeout
	var newPB *partitionBatcher
	newPB = newPartitionBatcher(mb.cfg, mb.sizer, mb.mergeCtx, mb.wp, mb.consumeFunc, mb.logger, func() {
		mb.lock.Lock()
		defer mb.lock.Unlock()
		if cur, ok := mb.partitions.Peek(key); ok && cur == newPB {
			mb.partitions.Remove(key)
		}
	})
	_ = mb.partitions.Add(key, newPB)
	_ = newPB.Start(ctx, nil)
	return newPB
}

func (mb *multiBatcher) Start(context.Context, component.Host) error {
	return nil
}

func (mb *multiBatcher) admitConsume(ctx context.Context, key string) (*partitionBatcher, bool) {
	mb.lock.Lock()
	if mb.shuttingDown {
		mb.lock.Unlock()
		return nil, false
	}
	shard := mb.getPartitionLocked(ctx, key)
	// Reserve a stopWG reference before releasing mb.lock so eviction shutdown
	// cannot finish Wait while this consumer is still submitting flushes
	// (including after active becomes false).
	shard.stopWG.Add(1)
	mb.consumeWG.Add(1)
	mb.lock.Unlock()
	return shard, true
}

func (mb *multiBatcher) Consume(ctx context.Context, req request.Request, done queue.Done) {
	key := mb.partitioner.GetKey(ctx, req)

	shard, ok := mb.admitConsume(ctx, key)
	if !ok {
		done.OnDone(errBatcherShutdown)
		return
	}

	defer mb.consumeWG.Done()
	defer shard.stopWG.Done()
	shard.Consume(ctx, req, done)
}

func (mb *multiBatcher) getActivePartitionsCount() int64 {
	mb.lock.Lock()
	defer mb.lock.Unlock()
	return int64(mb.partitions.Len())
}

func (mb *multiBatcher) Shutdown(ctx context.Context) error {
	mb.lock.Lock()
	if !mb.shuttingDown {
		mb.shuttingDown = true
		for _, key := range mb.partitions.Keys() {
			if pb, ok := mb.partitions.Peek(key); ok {
				mb.evictWG.Go(func() {
					_ = pb.Shutdown(ctx)
				})
			}
		}
		mb.partitions.Purge()
	}
	mb.lock.Unlock()
	mb.consumeWG.Wait()
	mb.evictWG.Wait()
	mb.wp.wait()
	return nil
}
