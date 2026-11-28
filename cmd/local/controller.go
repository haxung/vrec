package main

import (
	"context"
	"errors"
	"sync"

	"go.uber.org/zap"

	"vrec/internal/model"
	"vrec/internal/repository"
)

var errBatchCanceled = errors.New("batch task canceled by user")
var errBatchConflict = errors.New("batch task is unavailable")

type batchController struct {
	ctx      context.Context
	shutdown context.CancelFunc
	store    *repository.BatchStore
	imported map[string]fileTask
	slots    chan struct{}
	run      func(context.Context, fileTask) error
	log      *zap.Logger

	mu     sync.Mutex
	active map[int64]context.CancelCauseFunc
	wg     sync.WaitGroup
}

func newBatchController(ctx context.Context, store *repository.BatchStore, imported map[string]fileTask, workers int, run func(context.Context, fileTask) error, log *zap.Logger) *batchController {
	ctx, cancel := context.WithCancel(ctx)
	return &batchController{
		ctx: ctx, shutdown: cancel, store: store, imported: imported, slots: make(chan struct{}, workers),
		run: run, log: log, active: make(map[int64]context.CancelCauseFunc),
	}
}

func (b *batchController) status(f repository.BatchFile) (active, startable bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	_, active = b.active[f.ID]
	task, imported := b.imported[f.AudioPath]
	return active, imported && !task.complete && !active && f.Status != model.OrderStatusSuccess
}

func (b *batchController) start(ctx context.Context, id int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.ctx.Err() != nil || b.active[id] != nil {
		return errBatchConflict
	}
	state, err := b.store.Get(ctx, id)
	if err != nil {
		return err
	}
	task, ok := b.imported[state.AudioPath]
	if !ok || task.complete || state.Status == model.OrderStatusSuccess {
		return errBatchConflict
	}
	state.Status = model.OrderStatusPending
	state.Failure = ""
	if err := b.store.Save(ctx, state); err != nil {
		return err
	}
	task.state = &state
	jobCtx, cancel := context.WithCancelCause(b.ctx)
	b.active[id] = cancel
	b.wg.Go(func() {
		defer cancel(nil)
		defer func() {
			b.mu.Lock()
			delete(b.active, id)
			b.mu.Unlock()
		}()
		select {
		case b.slots <- struct{}{}:
			defer func() { <-b.slots }()
		case <-jobCtx.Done():
		}
		if err := b.run(jobCtx, task); err != nil && jobCtx.Err() == nil {
			b.log.Error("failed to process batch audio", zap.Int64("id", id), zap.Error(err))
		}
	})
	return nil
}

func (b *batchController) cancel(id int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	cancel := b.active[id]
	if cancel == nil {
		return errBatchConflict
	}
	cancel(errBatchCanceled)
	return nil
}

func (b *batchController) close() {
	b.mu.Lock()
	b.shutdown()
	b.mu.Unlock()
	b.wg.Wait()
}
