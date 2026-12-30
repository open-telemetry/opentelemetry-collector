// Copyright The OpenTelemetry Authors
// SPDX-License-Identifier: Apache-2.0

package queuebatch // import "go.opentelemetry.io/collector/exporter/exporterhelper/internal/queuebatch"

import (
	"context"
	"sync"
	"time"

	"go.uber.org/multierr"
	"go.uber.org/zap"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/queue"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/request"
	"go.opentelemetry.io/collector/exporter/exporterhelper/internal/sender"
)

var _ Batcher[request.Request] = (*partitionBatcher)(nil)

// streamingSplitter is optionally implemented by request types that can yield
// merged and split chunks one at a time instead of materializing all chunks
// before flushing.
type streamingSplitter interface {
	mergeSplitStream(maxSize int, szt request.SizerType, r2 request.Request, yield func(request.Request)) error
}

type batch struct {
	ctx      context.Context
	req      request.Request
	done     multiDone
	deadline time.Time
}

// partitionBatcher continuously batch incoming requests and flushes asynchronously if minimum size limit is met or on timeout.
type partitionBatcher struct {
	cfg            BatchConfig
	wp             *workerPool
	sizer          request.Sizer
	mergeCtx       func(context.Context, context.Context) context.Context
	consumeFunc    sender.SendFunc[request.Request]
	stopWG         sync.WaitGroup
	currentBatchMu sync.Mutex
	currentBatch   *batch
	timer          *time.Timer
	shutdownCh     chan struct{}
	logger         *zap.Logger
	onEmpty        func()        // callback triggered when partition is idle for given time period.
	idleTimeout    time.Duration // duration after which an empty partition is removed.
	lastDataTime   time.Time     // tracks when data was last present
	active         bool          // indicates if partition is still active i.e timer is running and shutdown is not called yet. If Consume is called on inactive partition then data is flushed sync because timer is not running.
	activeStreams  int           // number of in-flight streaming splits owning batch data outside currentBatch.
}

func newPartitionBatcher(
	cfg BatchConfig,
	sizer request.Sizer,
	mergeCtx func(context.Context, context.Context) context.Context,
	wp *workerPool,
	next sender.SendFunc[request.Request],
	logger *zap.Logger,
	onEmpty func(),
) *partitionBatcher {
	return &partitionBatcher{
		cfg:          cfg,
		wp:           wp,
		sizer:        sizer,
		mergeCtx:     mergeCtx,
		consumeFunc:  next,
		shutdownCh:   make(chan struct{}, 1),
		logger:       logger,
		onEmpty:      onEmpty,
		idleTimeout:  cfg.Partition.IdleTimeout,
		lastDataTime: time.Now(),
		active:       true,
	}
}

func (qb *partitionBatcher) resetTimer() {
	if qb.cfg.FlushTimeout > 0 {
		qb.timer.Reset(qb.cfg.FlushTimeout)
	}
}

// setNewCurrentBatchLocked installs a new currentBatch with a fresh FlushTimeout deadline.
// Caller must hold qb.currentBatchMu.
func (qb *partitionBatcher) setNewCurrentBatchLocked(b *batch) {
	if qb.cfg.FlushTimeout > 0 {
		b.deadline = time.Now().Add(qb.cfg.FlushTimeout)
	}
	qb.currentBatch = b
	qb.resetTimer()
}

// requeueBatchLocked attempts to install b as currentBatch while qb.currentBatchMu is held.
// When preserveDeadline is true, it keeps b.deadline instead of starting a new FlushTimeout,
// and returns false if that deadline has already elapsed so the caller flushes immediately.
func (qb *partitionBatcher) requeueBatchLocked(b *batch, preserveDeadline bool, now time.Time) bool {
	if !qb.active || qb.currentBatch != nil {
		return false
	}
	if qb.cfg.FlushTimeout > 0 {
		if preserveDeadline && !b.deadline.IsZero() {
			remaining := b.deadline.Sub(now)
			if remaining <= 0 {
				return false
			}
			qb.timer.Reset(remaining)
		} else {
			b.deadline = now.Add(qb.cfg.FlushTimeout)
			qb.resetTimer()
		}
	}
	qb.currentBatch = b
	return true
}

func (qb *partitionBatcher) consumeInternal(ctx context.Context, req request.Request, done queue.Done) bool {
	qb.currentBatchMu.Lock()
	isActive := qb.active
	qb.lastDataTime = time.Now()
	if qb.currentBatch == nil {
		if ss, ok := req.(streamingSplitter); ok {
			qb.activeStreams++
			if isActive {
				qb.stopWG.Add(1)
			}
			qb.currentBatchMu.Unlock()
			qb.runStreaming(ctx, nil, ss, nil, done, isActive)
			return isActive
		}
		reqList, mergeSplitErr := req.MergeSplit(ctx, int(qb.cfg.MaxSize), qb.cfg.Sizer, nil)
		if mergeSplitErr != nil {
			// Do not return in case of error if there are data, try to export as much as possible.
			qb.logger.Warn("Failed to split request.", zap.Error(mergeSplitErr))
		}

		if len(reqList) == 0 {
			done.OnDone(mergeSplitErr)
			qb.currentBatchMu.Unlock()
			return isActive
		}

		// If more than one flush is required for this request, call done only when all flushes are done.
		numRefs := len(reqList)
		// Need to also inform about the mergeSplitErr, consider the errored data as 1 batch.
		if mergeSplitErr != nil {
			numRefs++
		}
		if numRefs > 1 {
			done = newRefCountDone(done, int64(numRefs))
			if mergeSplitErr != nil {
				done.OnDone(mergeSplitErr)
			}
		}

		// We have at least one result in the reqList. Last in the list may not have enough data to be flushed.
		// Find if it has at least MinSize, and if it does then move that as the current batch.
		lastReq := reqList[len(reqList)-1]
		if qb.sizer.Sizeof(lastReq) < qb.cfg.MinSize {
			// Do not flush the last item and add it to the current batch.
			reqList = reqList[:len(reqList)-1]
			qb.setNewCurrentBatchLocked(&batch{
				ctx:  ctx,
				req:  lastReq,
				done: multiDone{done},
			})
		}

		qb.currentBatchMu.Unlock()
		for i := 0; i < len(reqList); i++ {
			qb.flush(ctx, reqList[i], done)
		}

		return isActive
	}

	if ss, ok := qb.currentBatch.req.(streamingSplitter); ok {
		existing := qb.currentBatch
		qb.currentBatch = nil
		qb.activeStreams++
		if isActive {
			qb.stopWG.Add(1)
		}
		qb.currentBatchMu.Unlock()
		qb.runStreaming(ctx, existing, ss, req, done, isActive)
		return isActive
	}

	reqList, mergeSplitErr := qb.currentBatch.req.MergeSplit(ctx, int(qb.cfg.MaxSize), qb.cfg.Sizer, req)
	// If failed to merge signal all Done callbacks from the current batch as well as the current request and reset the current batch.
	if mergeSplitErr != nil {
		// Do not return in case of error if there are data, try to export as much as possible.
		qb.logger.Warn("Failed to split request.", zap.Error(mergeSplitErr))
	}

	if len(reqList) == 0 {
		done.OnDone(mergeSplitErr)
		qb.currentBatchMu.Unlock()
		return isActive
	}

	// If more than one flush is required for this request, call done only when all flushes are done.
	numRefs := len(reqList)
	// Need to also inform about the mergeSplitErr, consider the errored data as 1 batch.
	if mergeSplitErr != nil {
		numRefs++
	}
	if numRefs > 1 {
		done = newRefCountDone(done, int64(numRefs))
		if mergeSplitErr != nil {
			done.OnDone(mergeSplitErr)
		}
	}

	// We have at least one result in the reqList, if more results here is what that means:
	// - First result will contain items from the current batch + some results from the current request.
	// - All other results except first will contain items only from the current request.
	// - Last result may not have enough data to be flushed.

	// Logic on how to deal with the current batch:
	qb.currentBatch.req = reqList[0]
	qb.currentBatch.done = append(qb.currentBatch.done, done)

	mergedCtx := context.Background() //nolint:contextcheck
	if qb.mergeCtx != nil {
		mergedCtx = qb.mergeCtx(qb.currentBatch.ctx, ctx)
	}
	qb.currentBatch.ctx = contextWithMergedLinks(mergedCtx, qb.currentBatch.ctx, ctx)

	// Save the "currentBatch" if we need to flush it, because we want to execute flush without holding the lock, and
	// cannot unlock and re-lock because we are not done processing all the responses.
	var firstBatch *batch
	// Need to check the currentBatch if more than 1 result returned or if 1 result return but larger than MinSize.
	if len(reqList) > 1 || qb.sizer.Sizeof(qb.currentBatch.req) >= qb.cfg.MinSize {
		firstBatch = qb.currentBatch
		qb.currentBatch = nil
	}
	// At this moment we dealt with the first result which is iter in the currentBatch or in the `firstBatch` we will flush.
	reqList = reqList[1:]

	// If we still have results to process, then we need to check if the last result has enough data to flush, or we add it to the currentBatch.
	if len(reqList) > 0 {
		lastReq := reqList[len(reqList)-1]
		if qb.sizer.Sizeof(lastReq) < qb.cfg.MinSize {
			// Do not flush the last item and add it to the current batch.
			reqList = reqList[:len(reqList)-1]
			qb.setNewCurrentBatchLocked(&batch{
				ctx:  ctx,
				req:  lastReq,
				done: multiDone{done},
			})
		}
	}

	qb.currentBatchMu.Unlock()
	if firstBatch != nil {
		qb.flush(firstBatch.ctx, firstBatch.req, firstBatch.done)
	}
	for i := 0; i < len(reqList); i++ {
		qb.flush(ctx, reqList[i], done)
	}
	return isActive
}

func (qb *partitionBatcher) runStreaming(
	ctx context.Context,
	existing *batch,
	target streamingSplitter,
	incoming request.Request,
	done queue.Done,
	trackStopWG bool,
) {
	defer func() {
		qb.currentBatchMu.Lock()
		qb.activeStreams--
		qb.lastDataTime = time.Now()
		qb.currentBatchMu.Unlock()
		if trackStopWG {
			qb.stopWG.Done()
		}
	}()
	qb.consumeStreaming(ctx, existing, target, incoming, done)
}

// consumeStreaming merges incoming into existing (if non-nil) and flushes split chunks
// as they are produced, retaining at most one lookahead chunk in addition to the chunk
// currently being handed to a worker. Caller must not hold qb.currentBatchMu.
func (qb *partitionBatcher) consumeStreaming(
	ctx context.Context,
	existing *batch,
	target streamingSplitter,
	incoming request.Request,
	done queue.Done,
) {
	var (
		prev         request.Request
		prevIsFirst  bool
		firstCtx     context.Context
		rcd          *refCountDone
		existingGate *deferredDone
		chunkDone    = done
	)

	if existing != nil {
		mergedCtx := context.Background() //nolint:contextcheck
		if qb.mergeCtx != nil {
			mergedCtx = qb.mergeCtx(existing.ctx, ctx)
		}
		firstCtx = contextWithMergedLinks(mergedCtx, existing.ctx, ctx)
	}

	mergeSplitErr := target.mergeSplitStream(int(qb.cfg.MaxSize), qb.cfg.Sizer, incoming, func(chunk request.Request) {
		if prev == nil {
			prev = chunk
			prevIsFirst = existing != nil
			return
		}

		if rcd == nil {
			// Initialize with 2 refs: one for prev (flushed below) and one for chunk.
			rcd = newRefCountDone(done, 2).(*refCountDone)
			chunkDone = rcd
		} else {
			rcd.addRef()
		}

		if prevIsFirst {
			// Hold existing.done until both chunk 0 finishes exporting and mergeSplitStream
			// returns, so an early callback (e.g. pdata.useProtoPooling Unref) cannot recycle
			// existing.req while splitting continues.
			existingGate = newDeferredDone(existing.done)
			qb.flush(firstCtx, prev, multiDone{existingGate, chunkDone})
			prevIsFirst = false
		} else {
			qb.flush(ctx, prev, chunkDone)
		}
		prev = chunk
	})
	if existingGate != nil {
		existingGate.release()
	}
	if mergeSplitErr != nil {
		// Do not return in case of error if there are data, try to export as much as possible.
		qb.logger.Warn("Failed to split request.", zap.Error(mergeSplitErr))
	}

	if prev == nil {
		if existing != nil {
			qb.restoreBatch(existing)
		}
		done.OnDone(mergeSplitErr)
		return
	}

	if mergeSplitErr != nil {
		if rcd == nil {
			// 2 refs: one for mergeSplitErr and one for prev.
			rcd = newRefCountDone(done, 2).(*refCountDone)
			chunkDone = rcd
		} else {
			rcd.addRef()
		}
		rcd.onSplitError(mergeSplitErr)
	}

	finalCtx := ctx
	var finalDoneList multiDone
	finalDone := chunkDone
	if prevIsFirst {
		finalCtx = firstCtx
		existing.done = append(existing.done, chunkDone)
		finalDoneList = existing.done
		finalDone = finalDoneList
	}

	if qb.sizer.Sizeof(prev) < qb.cfg.MinSize {
		qb.currentBatchMu.Lock()
		if qb.active && qb.currentBatch == nil {
			now := time.Now()
			qb.lastDataTime = now
			if finalDoneList == nil {
				finalDoneList = multiDone{chunkDone}
			}
			b := &batch{
				ctx:  finalCtx,
				req:  prev,
				done: finalDoneList,
			}
			if prevIsFirst {
				b.deadline = existing.deadline
			}
			if qb.requeueBatchLocked(b, prevIsFirst, now) {
				qb.currentBatchMu.Unlock()
				return
			}
		}
		qb.currentBatchMu.Unlock()
	}

	qb.flush(finalCtx, prev, finalDone)
}

func (qb *partitionBatcher) restoreBatch(existing *batch) {
	qb.currentBatchMu.Lock()
	if qb.requeueBatchLocked(existing, true, time.Now()) {
		qb.currentBatchMu.Unlock()
		return
	}
	qb.currentBatchMu.Unlock()
	qb.flush(existing.ctx, existing.req, existing.done)
}

func (qb *partitionBatcher) Consume(ctx context.Context, req request.Request, done queue.Done) {
	if !qb.consumeInternal(ctx, req, done) {
		// Not active partition then flush else let the timer/Shutdown do it's work.
		qb.flushCurrentBatchOrRemovePartition()
	}
}

// Start starts the goroutine that reads from the queue and flushes asynchronously.
func (qb *partitionBatcher) Start(context.Context, component.Host) error {
	if qb.cfg.FlushTimeout <= 0 {
		return nil
	}
	qb.timer = time.NewTimer(qb.cfg.FlushTimeout)
	qb.stopWG.Go(func() {
		for {
			select {
			case <-qb.shutdownCh:
				return
			case <-qb.timer.C:
				qb.flushCurrentBatchOrRemovePartition()
			}
		}
	})
	return nil
}

// shutdownInternal ensures that queue and all Batcher are stopped.
func (qb *partitionBatcher) shutdownInternal() {
	qb.currentBatchMu.Lock()
	if !qb.active {
		qb.currentBatchMu.Unlock()
		return
	}
	qb.active = false
	// don't need to trigger onEmpty during shutdown as partitionBatcher will be purged anyway.
	qb.onEmpty = nil
	qb.currentBatchMu.Unlock()
	close(qb.shutdownCh)
	// Make sure execute one last flush if necessary.
	qb.flushCurrentBatchOrRemovePartition()
	qb.stopWG.Wait()
}

// Shutdown ensures that queue and all Batcher are stopped.
func (qb *partitionBatcher) Shutdown(context.Context) error {
	qb.shutdownInternal()
	return nil
}

// flushCurrentBatchOrRemovePartition flushes the current batch if not empty,
// or removes the partition from the parent if it's been idle for too long.
func (qb *partitionBatcher) flushCurrentBatchOrRemovePartition() {
	qb.currentBatchMu.Lock()
	if qb.currentBatch == nil {
		// No data to flush - check if idle for too long AND no one holding a reference
		idleDuration := time.Since(qb.lastDataTime)

		if qb.activeStreams == 0 && idleDuration >= qb.idleTimeout && qb.onEmpty != nil {
			onEmpty := qb.onEmpty
			qb.currentBatchMu.Unlock()
			onEmpty()
			return
		}
		if qb.timer != nil {
			qb.resetTimer()
		}
		qb.currentBatchMu.Unlock()
		return
	}

	// Has data to flush - update lastDataTime
	qb.lastDataTime = time.Now()
	batchToFlush := qb.currentBatch
	qb.currentBatch = nil
	// Reset timer while holding the lock to prevent data race with Consume() which
	// also calls resetTimer() under the same lock.
	qb.resetTimer()
	qb.currentBatchMu.Unlock()
	// flush() blocks until successfully started a goroutine for flushing.
	qb.flush(batchToFlush.ctx, batchToFlush.req, batchToFlush.done)
}

// flush starts a goroutine that calls consumeFunc. It blocks until a worker is available if necessary.
func (qb *partitionBatcher) flush(ctx context.Context, req request.Request, done queue.Done) {
	qb.stopWG.Add(1)
	qb.wp.execute(func() {
		defer qb.stopWG.Done()
		done.OnDone(qb.consumeFunc(ctx, req))
	})
}

type workerPool struct {
	workers chan struct{}
	wg      sync.WaitGroup
}

func newWorkerPool(maxWorkers int) *workerPool {
	workers := make(chan struct{}, maxWorkers)
	for range maxWorkers {
		workers <- struct{}{}
	}
	return &workerPool{workers: workers}
}

func (wp *workerPool) execute(f func()) {
	<-wp.workers
	wp.wg.Add(1)
	go func() {
		defer func() {
			wp.workers <- struct{}{}
			wp.wg.Done()
		}()
		f()
	}()
}

func (wp *workerPool) wait() {
	wp.wg.Wait()
}

type multiDone []queue.Done

func (mdc multiDone) OnDone(err error) {
	for _, d := range mdc {
		d.OnDone(err)
	}
}

type refCountDone struct {
	done     queue.Done
	mu       sync.Mutex
	refCount int64
	splitErr error
	err      error
}

func newRefCountDone(done queue.Done, refCount int64) queue.Done {
	return &refCountDone{
		done:     done,
		refCount: refCount,
	}
}

func (rcd *refCountDone) addRef() {
	rcd.mu.Lock()
	rcd.refCount++
	rcd.mu.Unlock()
}

func (rcd *refCountDone) onSplitError(err error) {
	rcd.mu.Lock()
	defer rcd.mu.Unlock()
	rcd.splitErr = multierr.Append(rcd.splitErr, err)
	rcd.decrementLocked()
}

func (rcd *refCountDone) OnDone(err error) {
	rcd.mu.Lock()
	defer rcd.mu.Unlock()
	rcd.err = multierr.Append(rcd.err, err)
	rcd.decrementLocked()
}

func (rcd *refCountDone) decrementLocked() {
	rcd.refCount--
	if rcd.refCount == 0 {
		// No more references, call done.
		rcd.done.OnDone(multierr.Append(rcd.splitErr, rcd.err))
	}
}

// deferredDone holds inner.OnDone until both the primary export completes (OnDone)
// and the active streaming split releases its hold (release). Only the primary
// export's error is forwarded to inner.OnDone.
type deferredDone struct {
	inner      queue.Done
	mu         sync.Mutex
	refs       int64
	primaryErr error
}

func newDeferredDone(inner queue.Done) *deferredDone {
	return &deferredDone{
		inner: inner,
		refs:  2, // One for chunk 0 export, one for the active mergeSplitStream call.
	}
}

func (dd *deferredDone) OnDone(err error) {
	dd.mu.Lock()
	dd.primaryErr = err
	dd.refs--
	ready := dd.refs == 0
	dd.mu.Unlock()
	if ready {
		dd.inner.OnDone(err)
	}
}

func (dd *deferredDone) release() {
	dd.mu.Lock()
	dd.refs--
	ready := dd.refs == 0
	err := dd.primaryErr
	dd.mu.Unlock()
	if ready {
		dd.inner.OnDone(err)
	}
}
