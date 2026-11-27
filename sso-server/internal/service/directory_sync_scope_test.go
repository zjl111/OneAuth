package service

import (
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"sso-server/internal/model"
)

func newScopeTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+uuid.NewString()+"?mode=memory&cache=shared"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(&model.User{}, &model.Department{}, &model.DirectorySyncBinding{}, &model.DirectorySyncBuffer{}); err != nil {
		t.Fatal(err)
	}
	// SQLite 共享内存库：限制单连接，避免事务与连接池并发导致持锁卡死。
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	return db
}

// scopeFixture 构造「已纳管用户被远端调到未勾选部门」的初始状态：
// 本地 公司 / 已勾选部门 / 子部门A，用户 u1 归属 子部门A 且已建 user binding。
type scopeFixture struct {
	db     *gorm.DB
	svc    *DirectorySyncService
	cfg    DirectorySyncConfig
	userID uuid.UUID
	mount  uuid.UUID
	sel    uuid.UUID
	remote map[string]any
}

func newScopeFixture(t *testing.T, remoteDeptPath string) *scopeFixture {
	t.Helper()
	db := newScopeTestDB(t)

	mount := model.Department{Name: "公司"}
	db.Create(&mount)
	sel := model.Department{Name: "已勾选部门", ParentID: &mount.ID}
	db.Create(&sel)
	subA := model.Department{Name: "子部门A", ParentID: &sel.ID}
	db.Create(&subA)

	u := model.User{
		ID: uuid.New(), Username: "zhangsan", Nickname: "张三", PasswordHash: "x",
		UserSource: "platform", HireStatus: "active", DepartmentID: &subA.ID,
		IsActive: true, DomainAccount: "u1",
	}
	db.Create(&u)
	db.Create(&model.DirectorySyncBinding{
		Provider: "wecom", ExternalType: "user", ExternalID: "u1", LocalID: u.ID,
	})
	db.Create(&model.DirectorySyncBinding{
		Provider: "wecom", ExternalType: "department", ExternalID: "mapped:path:已勾选部门", LocalID: sel.ID,
	})

	return &scopeFixture{
		db:     db,
		svc:    &DirectorySyncService{db: db},
		userID: u.ID,
		mount:  mount.ID,
		sel:    sel.ID,
		cfg: DirectorySyncConfig{
			PlatformType:      "wecom",
			MappingMode:       true,
			DeactivateMissing: true,
			MountDepartmentID: mount.ID.String(),
			StripPrefix:       "公司",
			FieldMapping:      defaultDirectoryFieldMapping(),
			DepartmentMappings: []DepartmentMapping{
				{RemotePath: "/公司/已勾选部门", LocalDepartmentID: sel.ID.String(), Include: true},
			},
		},
		remote: map[string]any{
			"externalId":     "u1",
			"userId":         "zhangsan",
			"userName":       "张三",
			"departmentPath": remoteDeptPath,
		},
	}
}

func (f *scopeFixture) runSync(t *testing.T, snap *directorySnapshot) *DirectorySyncSummary {
	t.Helper()
	if err := f.svc.storeSnapshot(snap, f.cfg); err != nil {
		t.Fatalf("storeSnapshot: %v", err)
	}
	summary := &DirectorySyncSummary{}
	if err := f.db.Transaction(func(tx *gorm.DB) error {
		return f.svc.applySnapshot(tx, f.cfg, snap, false, summary, nil)
	}); err != nil {
		t.Fatalf("applySnapshot: %v", err)
	}
	return summary
}

// 已纳管用户的远端部门被调到未勾选范围时：跟随迁移到新部门，且不被误禁用。
func TestSyncFollowsDepartmentMoveOutsideSelection(t *testing.T) {
	f := newScopeFixture(t, "/公司/未勾选部门/子部门B")
	snap := &directorySnapshot{
		Departments: []map[string]any{
			{"path": "/公司/已勾选部门", "id": "d1"},
			{"path": "/公司/未勾选部门", "id": "d2"},
			{"path": "/公司/未勾选部门/子部门B", "id": "d3"},
		},
		Users: []map[string]any{f.remote},
	}
	summary := f.runSync(t, snap)

	var got model.User
	f.db.First(&got, "id = ?", f.userID)
	if !got.IsActive {
		t.Fatalf("用户被误禁用（应保持启用）")
	}
	if got.DepartmentID == nil {
		t.Fatal("部门被清空")
	}
	var dept model.Department
	f.db.First(&dept, "id = ?", *got.DepartmentID)
	if dept.Name != "子部门B" {
		t.Fatalf("部门未跟随迁移，实际=%q", dept.Name)
	}
	if dept.ParentID == nil {
		t.Fatal("新部门缺少父级")
	}
	var parent model.Department
	f.db.First(&parent, "id = ?", *dept.ParentID)
	if parent.Name != "未勾选部门" {
		t.Fatalf("父部门应为「未勾选部门」，实际=%q", parent.Name)
	}
	if summary.UserDisabled != 0 {
		t.Fatalf("不应禁用任何用户，实际禁用 %d", summary.UserDisabled)
	}
}

// 远端确实已无该用户（快照为空）时：照常禁用。
func TestSyncDisablesUserWhenRemoteEmpty(t *testing.T) {
	f := newScopeFixture(t, "/公司/未勾选部门/子部门B")
	snap := &directorySnapshot{
		Departments: []map[string]any{{"path": "/公司/已勾选部门", "id": "d1"}},
		Users:       []map[string]any{},
	}
	summary := f.runSync(t, snap)

	var got model.User
	f.db.First(&got, "id = ?", f.userID)
	if got.IsActive {
		t.Fatal("远端已无该用户，应被禁用但仍是启用状态")
	}
	if got.HireStatus != "resigned" || got.LockReason != "source_missing" {
		t.Fatalf("禁用状态不正确: hire=%q lock=%q", got.HireStatus, got.LockReason)
	}
	if summary.UserDisabled != 1 {
		t.Fatalf("应禁用 1 个用户，实际 %d", summary.UserDisabled)
	}
}
