package service

import (
	"context"
	"sync"
	"sync/atomic"
	"time"
)

// 非流式请求在客户端断开后的上游续跑（后台等待）。
//
// 部分上游不绑定下游连接：非流式请求一旦发出，即使网关取消请求，上游仍会
// 跑完并计费。若客户端断开时连带取消上游请求，网关拿不到用量，这次请求就不会
// 计入用量记录。开启后，非流式上游请求与客户端 context 解绑，客户端断开后最多再等
// Timeout，拿到响应即照常解析用量并计费（响应写不回客户端无妨）。
//
// 只有显式调用 WithNonStreamDisconnectDrain 的入口（Anthropic 网关 handler）才会开启；
// 开启方同时负责在后台等待期间持有并发名额，并在结束时调用 Stop 释放 timer/context。

type nonStreamDisconnectDrainKey struct{}

// NonStreamDisconnectDrain 记录一次非流式请求的后台等待策略与客户端断开时刻。
type NonStreamDisconnectDrain struct {
	// Timeout 客户端断开后继续等待上游的总时长上限。
	Timeout time.Duration

	disconnectedAtUnixNano atomic.Int64
	stopAfterFunc          func() bool

	upstreamCtx    context.Context
	cancelUpstream context.CancelFunc

	mu    sync.Mutex
	timer *time.Timer
	done  bool
}

// WithNonStreamDisconnectDrain 为非流式请求开启客户端断开后的上游续跑。timeout<=0 时
// 不开启并返回 (ctx, nil)。返回的 ctx 保留原有取消语义，仅附带策略；调用方须在请求
// 结束时调用 Stop 回收断开监听、计时器与派生的上游 context。
func WithNonStreamDisconnectDrain(ctx context.Context, timeout time.Duration) (context.Context, *NonStreamDisconnectDrain) {
	if ctx == nil || timeout <= 0 {
		return ctx, nil
	}
	upstreamCtx, cancelUpstream := context.WithCancel(context.WithoutCancel(ctx))
	drain := &NonStreamDisconnectDrain{
		Timeout:        timeout,
		upstreamCtx:    upstreamCtx,
		cancelUpstream: cancelUpstream,
	}
	drain.stopAfterFunc = context.AfterFunc(ctx, func() {
		drain.disconnectedAtUnixNano.CompareAndSwap(0, time.Now().UnixNano())
		drain.mu.Lock()
		defer drain.mu.Unlock()
		if drain.done {
			return
		}
		if drain.timer == nil {
			drain.timer = time.AfterFunc(drain.Timeout, drain.cancelUpstream)
		}
	})
	return context.WithValue(ctx, nonStreamDisconnectDrainKey{}, drain), drain
}

// NonStreamDisconnectDrainFromContext 取出请求开启的非流式续跑策略；未开启返回 nil。
func NonStreamDisconnectDrainFromContext(ctx context.Context) *NonStreamDisconnectDrain {
	if ctx == nil {
		return nil
	}
	drain, _ := ctx.Value(nonStreamDisconnectDrainKey{}).(*NonStreamDisconnectDrain)
	return drain
}

// UpstreamContext 返回与客户端断开解绑、但在断开后受 Timeout 约束的上游 context。
func (d *NonStreamDisconnectDrain) UpstreamContext() context.Context {
	if d == nil || d.upstreamCtx == nil {
		return context.Background()
	}
	return d.upstreamCtx
}

// DisconnectedAt 返回客户端断开的时刻；尚未断开返回 false。
func (d *NonStreamDisconnectDrain) DisconnectedAt() (time.Time, bool) {
	if d == nil {
		return time.Time{}, false
	}
	nanos := d.disconnectedAtUnixNano.Load()
	if nanos == 0 {
		return time.Time{}, false
	}
	return time.Unix(0, nanos), true
}

// Stop 回收断开监听、计时器与上游 context（幂等）。
func (d *NonStreamDisconnectDrain) Stop() {
	if d == nil {
		return
	}
	if d.stopAfterFunc != nil {
		d.stopAfterFunc()
	}
	d.mu.Lock()
	d.done = true
	timer := d.timer
	d.timer = nil
	d.mu.Unlock()
	if timer != nil {
		timer.Stop()
	}
	if d.cancelUpstream != nil {
		d.cancelUpstream()
	}
}
