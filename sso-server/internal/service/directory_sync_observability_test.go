package service

import (
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"sso-server/internal/model"
	"sso-server/internal/repository"
)

// newLogTestDB 建一个只含「同步日志 + 系统配置」的内存库，用于日志可观测性回归。
func newLogTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.SystemConfig{}, &model.DirectorySyncLog{}); err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	return db
}

// 定时任务被「启用同步」开关挡住时，必须留下 skipped 日志，否则页面上永远看不出它到底跑没跑。
// 同一天重复触发只允许写一条，避免长期关闭时日志刷屏。
func TestRecordSkippedOncePerDay(t *testing.T) {
	db := newLogTestDB(t)
	svc := &DirectorySyncService{db: db}
	cfg := DirectorySyncConfig{PlatformType: "wecom"}

	svc.RecordSkipped(cfg, "定时同步已跳过：配置中「启用同步」为关闭")
	svc.RecordSkipped(cfg, "定时同步已跳过：配置中「启用同步」为关闭")

	var rows []model.DirectorySyncLog
	if err := db.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("同一天应只写一条 skipped 日志，实际 %d 条", len(rows))
	}
	got := rows[0]
	if got.Status != SyncStatusSkipped {
		t.Fatalf("status 应为 %s，实际 %s", SyncStatusSkipped, got.Status)
	}
	if got.TriggerType != SyncTriggerScheduled {
		t.Fatalf("trigger_type 应为 %s，实际 %s", SyncTriggerScheduled, got.TriggerType)
	}
	if got.FinishedAt == nil {
		t.Fatal("skipped 日志必须有 finished_at，否则日志页会显示成运行中")
	}
}

// 同步中途提前 return（含 panic）时，日志行不能停留在 running。
func TestGuardSyncLogNeverLeavesRunning(t *testing.T) {
	db := newLogTestDB(t)
	svc := &DirectorySyncService{db: db}

	logRow, err := svc.beginSyncLog(DirectorySyncConfig{PlatformType: "wecom"}, false, SyncTriggerScheduled)
	if err != nil {
		t.Fatal(err)
	}
	summary := &DirectorySyncSummary{Status: SyncStatusSuccess}
	func() {
		defer svc.guardSyncLog(logRow, summary)
		// 模拟「一句话没说就返回」的路径
	}()

	var got model.DirectorySyncLog
	if err := db.First(&got, "id = ?", logRow.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status == SyncStatusRunning {
		t.Fatal("提前返回后日志仍是 running：页面上会永远显示「运行中」")
	}
	if got.FinishedAt == nil {
		t.Fatal("提前返回后 finished_at 未写入")
	}
	if got.Status != SyncStatusFailed {
		t.Fatalf("无消息的提前返回应记为 failed，实际 %s", got.Status)
	}
}

// panic 也必须把日志落到 failed，且异常继续向上抛（不吞掉）。
func TestGuardSyncLogMarksPanicAsFailed(t *testing.T) {
	db := newLogTestDB(t)
	svc := &DirectorySyncService{db: db}

	logRow, err := svc.beginSyncLog(DirectorySyncConfig{PlatformType: "wecom"}, false, SyncTriggerManual)
	if err != nil {
		t.Fatal(err)
	}
	summary := &DirectorySyncSummary{Status: SyncStatusSuccess}

	func() {
		defer func() {
			if r := recover(); r == nil {
				t.Error("panic 应继续向上抛，不能被吞掉")
			}
		}()
		defer svc.guardSyncLog(logRow, summary)
		panic("boom")
	}()

	var got model.DirectorySyncLog
	if err := db.First(&got, "id = ?", logRow.ID).Error; err != nil {
		t.Fatal(err)
	}
	if got.Status != SyncStatusFailed {
		t.Fatalf("panic 后状态应为 failed，实际 %s", got.Status)
	}
	if got.Message == "" {
		t.Fatal("panic 后应写入失败原因")
	}
}

// 历史僵尸行（>2h 仍是 running，旧版本无兜底留下）应被自动标记为 failed。
func TestCleanupStaleRunningLogs(t *testing.T) {
	db := newLogTestDB(t)
	svc := &DirectorySyncService{db: db}

	stale := model.DirectorySyncLog{
		Provider:  "wecom",
		Status:    SyncStatusRunning,
		StartedAt: time.Now().Add(-3 * time.Hour),
	}
	if err := db.Create(&stale).Error; err != nil {
		t.Fatal(err)
	}
	fresh := model.DirectorySyncLog{
		Provider:  "wecom",
		Status:    SyncStatusRunning,
		StartedAt: time.Now().Add(-5 * time.Minute),
	}
	if err := db.Create(&fresh).Error; err != nil {
		t.Fatal(err)
	}

	svc.cleanupStaleRunningLogs()

	var gotStale, gotFresh model.DirectorySyncLog
	if err := db.First(&gotStale, "id = ?", stale.ID).Error; err != nil {
		t.Fatal(err)
	}
	if gotStale.Status != SyncStatusFailed {
		t.Fatalf("3 小时前的 running 应被标记 failed，实际 %s", gotStale.Status)
	}
	if err := db.First(&gotFresh, "id = ?", fresh.ID).Error; err != nil {
		t.Fatal(err)
	}
	if gotFresh.Status != SyncStatusRunning {
		t.Fatalf("刚创建的 running 不应被动到，实际 %s", gotFresh.Status)
	}
}

// 老库升级：AutoMigrate 必须能给已有的 sso_directory_sync_log 补上 trigger_type 列，
// 且历史行落到默认值 manual（否则升级后启动即崩，或日志页显示空白）。
func TestDirectorySyncLogMigrateAddsTriggerColumn(t *testing.T) {
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, _ := db.DB()
	sqlDB.SetMaxOpenConns(1)

	// 旧版表结构（没有 trigger_type）
	if err := db.Exec(`CREATE TABLE sso_directory_sync_log (
		id char(36) primary key, provider text not null, status text not null,
		dry_run numeric, started_at datetime, finished_at datetime,
		department_created integer, department_matched integer,
		user_created integer, user_updated integer, user_disabled integer, user_skipped integer,
		message text, details text, created_at datetime)`).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(`INSERT INTO sso_directory_sync_log (id, provider, status) VALUES ('legacy-1', 'wecom', 'success')`).Error; err != nil {
		t.Fatal(err)
	}

	if err := db.AutoMigrate(&model.DirectorySyncLog{}); err != nil {
		t.Fatalf("老库升级失败（线上会启动即崩）：%v", err)
	}

	var trigger string
	if err := db.Raw("SELECT trigger_type FROM sso_directory_sync_log WHERE id = 'legacy-1'").Scan(&trigger).Error; err != nil {
		t.Fatalf("trigger_type 列不存在或不可读：%v", err)
	}
	if trigger != SyncTriggerManual {
		t.Fatalf("历史行应默认 manual，实际 %q", trigger)
	}
}

// 配置校验失败也必须在日志里留痕（旧版本在建日志行之前就 return，数据库零痕迹，
// 导致「每晚自动同步」实际每晚都失败却查无此事）。
func TestSyncConfigInvalidStillWritesFailedLog(t *testing.T) {
	db := newLogTestDB(t)
	svc := &DirectorySyncService{db: db, configRepo: repository.NewConfigRepository(db)}

	summary, err := svc.Sync(false)
	if err == nil {
		t.Fatal("未配置平台类型时同步应报错")
	}
	if summary == nil || summary.Status != SyncStatusFailed {
		t.Fatalf("返回摘要应为 failed，实际 %+v", summary)
	}

	var rows []model.DirectorySyncLog
	if err := db.Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) != 1 {
		t.Fatalf("校验失败也应写一条日志，实际 %d 条", len(rows))
	}
	if rows[0].Status != SyncStatusFailed {
		t.Fatalf("日志状态应为 failed，实际 %s", rows[0].Status)
	}
	if rows[0].FinishedAt == nil {
		t.Fatal("校验失败时 finished_at 不能为空")
	}
	if rows[0].TriggerType != SyncTriggerManual {
		t.Fatalf("手动调用 trigger_type 应为 manual，实际 %s", rows[0].TriggerType)
	}
}
