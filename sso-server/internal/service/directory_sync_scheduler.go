package service

import (
	"context"
	"log"
	"sync"
	"time"
)

// DirectorySyncScheduler 目录同步定时调度器：每天凌晨 2:00 触发一次完整同步。
// 是否真正执行由配置中的「启用同步」(DirectorySyncConfig.Enabled) 决定——未启用则整点跳过。
// 完整同步逻辑与前端「同步用户」按钮完全一致（拉取远端 → 写入缓冲表 → 应用到用户）。
type DirectorySyncScheduler struct {
	svc    *DirectorySyncService
	cancel context.CancelFunc
	ctx    context.Context
	wg     sync.WaitGroup
}

// NewDirectorySyncScheduler 创建目录同步调度器。
func NewDirectorySyncScheduler(svc *DirectorySyncService) *DirectorySyncScheduler {
	return &DirectorySyncScheduler{svc: svc}
}

// Start 启动调度器，阻塞在独立 goroutine 中等待每天的 02:00 触发。
func (s *DirectorySyncScheduler) Start(ctx context.Context) {
	ctx, cancel := context.WithCancel(ctx)
	s.ctx = ctx
	s.cancel = cancel
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		for {
			// 每轮都重新计算「下一个 02:00」，不用固定 24h ticker，避免执行耗时导致长期漂移。
			if !s.waitUntil(next2AM()) {
				return // 被 ctx 取消
			}
			s.tick()
		}
	}()
	log.Println("[dir-sync] 定时同步调度器已启动（每日 02:00，受「启用同步」开关控制）")
}

// Stop 停止调度器并等待 goroutine 退出。
func (s *DirectorySyncScheduler) Stop() {
	if s.cancel != nil {
		s.cancel()
	}
	s.wg.Wait()
}

// tick 执行一次定时同步（先判断是否启用）。
func (s *DirectorySyncScheduler) tick() {
	if s.svc == nil {
		return
	}
	cfg := s.svc.LoadConfig(false)
	if !cfg.Enabled {
		// 只打 stdout 是不够的：容器日志会滚动、用户在页面上也看不到，
		// 「昨晚到底有没有自动同步」永远无从判断。这里同步落一条 skipped 日志（每天最多一条）。
		log.Printf("[dir-sync] 定时同步跳过：配置中「启用同步」为关闭")
		s.svc.RecordSkipped(cfg, "定时同步已跳过：配置中「启用同步」为关闭")
		return
	}
	log.Printf("[dir-sync] 定时同步开始（每日 02:00）")
	if _, err := s.svc.SyncScheduled(); err != nil {
		log.Printf("[dir-sync] 定时同步失败: %v", err)
		return
	}
	log.Printf("[dir-sync] 定时同步完成")
}

// waitUntil 阻塞到 target 时间点（最长睡 1 分钟就醒一次，便于及时响应取消）。
// 返回 true 表示已到点，false 表示中途被 ctx 取消。
//
// 注意：绝对不能写成「d := time.Until(next2AM()); for d > 0 { ... d = time.Until(next2AM()) }」。
// next2AM() 永远返回**未来**时间，d 恒大于 0，循环永远不会退出——tick() 一辈子不会被调用。
// 这正是 v1.0.x 线上「每晚自动同步」从未真正触发过的原因（同步日志里 02 点记录为 0 条）。
func (s *DirectorySyncScheduler) waitUntil(target time.Time) bool {
	for {
		d := time.Until(target)
		if d <= 0 {
			return true
		}
		select {
		case <-s.ctx.Done():
			return false
		case <-time.After(minDuration(d, time.Minute)):
		}
	}
}

// next2AM 返回当前时区下一个凌晨 2:00 的时间点。
func next2AM() time.Time {
	now := time.Now()
	next := time.Date(now.Year(), now.Month(), now.Day(), 2, 0, 0, 0, now.Location())
	if !next.After(now) {
		next = next.AddDate(0, 0, 1)
	}
	return next
}

func minDuration(a, b time.Duration) time.Duration {
	if a < b {
		return a
	}
	return b
}
