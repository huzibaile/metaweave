package embedding

import (
	"context"
	"sync"
	"time"
)

// slidingWindow 是每个提供方独立的 RPM 限流器：窗口内最多 limit 次请求，
// 满额时在调用方 context 约束下等待最早一次请求滑出窗口。limit<=0 表示不限流。
type slidingWindow struct {
	mu     sync.Mutex
	limit  int
	window time.Duration
	times  []time.Time
	now    func() time.Time
}

func newSlidingWindow(limit int, window time.Duration, now func() time.Time) *slidingWindow {
	return &slidingWindow{limit: limit, window: window, now: now}
}

// acquire 阻塞直到获得一次配额；context 取消时返回其错误且不消耗配额。
func (l *slidingWindow) acquire(ctx context.Context) error {
	if l == nil || l.limit <= 0 {
		return nil
	}
	for {
		l.mu.Lock()
		now := l.now()
		cutoff := now.Add(-l.window)
		keep := l.times[:0]
		for _, at := range l.times {
			if at.After(cutoff) {
				keep = append(keep, at)
			}
		}
		l.times = keep
		if len(l.times) < l.limit {
			l.times = append(l.times, now)
			l.mu.Unlock()
			return nil
		}
		wait := l.times[0].Add(l.window).Sub(now)
		l.mu.Unlock()
		if wait <= 0 {
			wait = time.Millisecond
		}
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
	}
}

// circuitBreaker 是每个提供方独立的连续失败熔断器。
// 连续失败达到 threshold 后打开，cooldown 内直接跳过；冷却到期后只放行
// 一个半开探测请求，成功即恢复，失败立即重新打开冷却。
type circuitBreaker struct {
	mu                  sync.Mutex
	threshold           int
	cooldown            time.Duration
	now                 func() time.Time
	consecutiveFailures int
	opened              bool
	openUntil           time.Time
	probing             bool
}

func newCircuitBreaker(threshold int, cooldown time.Duration, now func() time.Time) *circuitBreaker {
	return &circuitBreaker{threshold: threshold, cooldown: cooldown, now: now}
}

// acquire 报告当前请求是否可以使用该提供方；半开状态下至多一个请求获准探测。
func (b *circuitBreaker) acquire() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.opened {
		return true
	}
	if b.now().Before(b.openUntil) || b.probing {
		return false
	}
	b.probing = true
	return true
}

func (b *circuitBreaker) recordSuccess() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.consecutiveFailures = 0
	b.opened = false
	b.probing = false
	b.openUntil = time.Time{}
}

func (b *circuitBreaker) recordFailure() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.consecutiveFailures++
	b.probing = false
	if b.consecutiveFailures >= b.threshold {
		b.opened = true
		b.openUntil = b.now().Add(b.cooldown)
	}
}

// cancelProbe 在调用方 context 取消而未产生提供方结论时释放半开探测名额。
func (b *circuitBreaker) cancelProbe() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.probing = false
}

// state 返回熔断器是否处于冷却打开状态、连续失败数与冷却截止时间。
func (b *circuitBreaker) state() (open bool, consecutiveFailures int, openUntil time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()
	open = b.opened && b.now().Before(b.openUntil)
	if open {
		openUntil = b.openUntil
	}
	return open, b.consecutiveFailures, openUntil
}
