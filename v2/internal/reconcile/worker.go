// Package reconcile 消费事务事件的目标状态，并在重启后按数据库重新建立运行态。
package reconcile

import (
	"context"
	"log"
	"sync"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/engine"
	"github.com/Ele-W/oryumo/v2/internal/repository"
)

// Worker 单实例顺序调和，数据库唯一预留与 Engine 幂等应用共同防止重复监听。
type Worker struct {
	store  *repository.Store
	engine engine.Engine
	wake   chan struct{}
	cancel context.CancelFunc
	done   chan struct{}
	once   sync.Once
}

// Start 在读取管理状态前清除残留的“运行中”；不持有数据库事务等待网络。
func Start(parent context.Context, store *repository.Store, backend engine.Engine) (*Worker, error) {
	if err := store.ResetRuntime(parent); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(parent)
	w := &Worker{store: store, engine: backend, wake: make(chan struct{}, 1), cancel: cancel, done: make(chan struct{})}
	go w.run(ctx)
	return w, nil
}

// Wake 合并短时间内的重复通知；即使进程在通知前崩溃，数据库目标状态仍会被重读。
func (w *Worker) Wake() {
	select {
	case w.wake <- struct{}{}:
	default:
	}
}
func (w *Worker) Close() { w.once.Do(w.cancel); <-w.done }

// run 每轮重读最新版本，失败自动重试，不反复生成配置版本。
func (w *Worker) run(ctx context.Context) {
	// 心跳独立于目标探测，多个失败目标不能拖延其他正常设备的保活。
	heartbeatDone := make(chan struct{})
	go func() {
		defer close(heartbeatDone)
		timer := time.NewTicker(5 * time.Second)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
				if p, ok := w.engine.(interface{ Ping(context.Context) }); ok {
					p.Ping(ctx)
				}
			}
		}
	}()
	defer func() { w.cancel(); <-heartbeatDone; close(w.done) }()
	tick := time.NewTicker(500 * time.Millisecond)
	defer tick.Stop()
	for {
		generation := w.store.RuntimeGeneration()
		items, err := w.store.RuntimeItems(ctx)
		if err != nil && ctx.Err() == nil {
			log.Printf("读取配置调和快照失败：%v", err)
		}
		for _, item := range items {
			if ctx.Err() != nil {
				return
			}
			// 删除后整轮旧快照失效，下一轮重新读取，避免再次打开已释放的入口。
			var result engine.Result
			if !w.store.ApplySnapshot(generation, func() {
				if !item.Allowed {
					w.engine.DisconnectUnauthorizedDevice(item.Tunnel.DeviceID)
				}
				apply, cancel := context.WithTimeout(ctx, 5*time.Second)
				defer cancel()
				result = w.engine.Apply(apply, item.Tunnel, item.Allowed)
			}) {
				break
			}
			if item.Tunnel.State == result.State && item.Tunnel.AppliedVersion == result.AppliedVersion && item.Tunnel.LastError == result.Error {
				continue
			}
			if err = w.store.RecordRuntime(ctx, item, result.State, result.AppliedVersion, result.Error); err != nil && ctx.Err() == nil {
				log.Printf("保存配置回执失败：%v", err)
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-w.wake:
		case <-tick.C:
		}
	}
}
