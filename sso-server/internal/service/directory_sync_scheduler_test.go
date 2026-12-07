package service

import (
	"context"
	"testing"
	"time"
)

// 回归：过去 target（含「刚刚到点」）必须立刻返回，不能卡在循环里。
// 旧实现用 `d := time.Until(next2AM()); for d > 0` —— next2AM 恒在未来，循环永不退出，
// 导致定时同步 4 个月一次都没触发过。
func TestWaitUntilPastTargetReturnsImmediately(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &DirectorySyncScheduler{ctx: ctx}

	done := make(chan bool, 1)
	go func() { done <- s.waitUntil(time.Now().Add(-time.Second)) }()

	select {
	case ok := <-done:
		if !ok {
			t.Fatal("target 已过期时应返回 true（已到点）")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("target 已过期却卡住了：定时同步将永远不会触发")
	}
}

// 到点后必须返回 true。
func TestWaitUntilReachesTarget(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	s := &DirectorySyncScheduler{ctx: ctx}

	start := time.Now()
	target := start.Add(150 * time.Millisecond)
	if !s.waitUntil(target) {
		t.Fatal("等待到点后应返回 true")
	}
	if elapsed := time.Since(start); elapsed < 140*time.Millisecond {
		t.Fatalf("提前返回: %v", elapsed)
	}
}

// 取消后必须尽快返回 false。
func TestWaitUntilCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	s := &DirectorySyncScheduler{ctx: ctx}

	done := make(chan bool, 1)
	go func() { done <- s.waitUntil(time.Now().Add(time.Hour)) }()
	time.Sleep(50 * time.Millisecond)
	cancel()

	select {
	case ok := <-done:
		if ok {
			t.Fatal("被取消时应返回 false")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("取消后未能及时退出")
	}
}

// next2AM 必须是未来时间点，且落在凌晨 2 点整。
func TestNext2AM(t *testing.T) {
	next := next2AM()
	if !next.After(time.Now()) {
		t.Fatalf("next2AM 应返回未来时间，实际 %v", next)
	}
	if next.Hour() != 2 || next.Minute() != 0 || next.Second() != 0 {
		t.Fatalf("next2AM 应为 02:00:00，实际 %v", next)
	}
	if d := time.Until(next); d > 24*time.Hour {
		t.Fatalf("距离下一个 2 点超过 24 小时: %v", d)
	}
}
