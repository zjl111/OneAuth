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

// 已纳管用户的远端部门被调到未勾选范围时：严格范围——不建范围外部门、不迁移，
// 用户留在原部门；且不能被误禁用（因 keepAlive 豁免）。
func TestSyncStrictScopeDoesNotCreateOutOfScopeDepartment(t *testing.T) {
	f := newScopeFixture(t, "/公司/未勾选部门/子部门B")
	snap := &directorySnapshot{
		Departments: []map[string]any{
			{"path": "/公司/已勾选部门", "id": "d1"},
			{"path": "/公司/未勾选部门", "id": "d2"},
			{"path": "/公司/未勾选部门/子部门B", "id": "d3"},
		},
		Users: []map[string]any{f.remote},
	}
	// 走真实链路：先按范围过滤（含 keepUser 路由到 OutOfScope）
	keepUser, err := f.svc.managedUserMatcher(f.db, f.cfg)
	if err != nil {
		t.Fatalf("managedUserMatcher: %v", err)
	}
	roots := mappingRoots(f.cfg)
	filtered := filterDirectorySnapshot(snap, roots, f.cfg, keepUser)
	if len(filtered.Users) != 0 {
		t.Fatalf("范围外用户不应进入快照用户列表，实际 %d 个", len(filtered.Users))
	}
	if len(filtered.OutOfScope) != 1 || filtered.OutOfScope[0] != "u1" {
		t.Fatalf("OutOfScope 应为 [u1]，实际 %v", filtered.OutOfScope)
	}
	if len(filtered.Departments) != 1 || filtered.Departments[0]["path"] != "/公司/已勾选部门" {
		t.Fatalf("范围外部门应被过滤掉，实际 %v", filtered.Departments)
	}

	summary := f.runSync(t, filtered)

	var got model.User
	f.db.First(&got, "id = ?", f.userID)
	if !got.IsActive {
		t.Fatalf("用户被误禁用（应保持启用，只是留在原部门）")
	}
	if got.DepartmentID == nil {
		t.Fatal("部门被清空")
	}
	var dept model.Department
	f.db.First(&dept, "id = ?", *got.DepartmentID)
	if dept.Name != "子部门A" {
		t.Fatalf("用户应留在原部门「子部门A」，实际=%q（不应被迁往范围外部门）", dept.Name)
	}
	// 不能出现范围外部门
	var cnt int64
	f.db.Model(&model.Department{}).Where("name in ?", []string{"未勾选部门", "子部门B"}).Count(&cnt)
	if cnt != 0 {
		t.Fatalf("不应创建范围外部门，实际创建 %d 个", cnt)
	}
	if summary.UserDisabled != 0 {
		t.Fatalf("不应禁用任何用户，实际禁用 %d", summary.UserDisabled)
	}
	if summary.DepartmentCreated != 0 {
		t.Fatalf("不应新建部门，实际 %d", summary.DepartmentCreated)
	}
}

// 用户「主部门=上级、兼职部门含末级小组」时，应挂到最具体的末级小组，
// 而不是停在上级部门（否则末级小组建出来却永远没人）。
func TestSyncAssignsDeepestDepartment(t *testing.T) {
	// 本地：公司(挂载) > 南区 > 专业服务部 > 销售七部，勾选并映射「销售七部」
	f := newScopeFixture(t, "")
	nq := model.Department{Name: "南区", ParentID: &f.mount}
	f.db.Create(&nq)
	ps := model.Department{Name: "专业服务部", ParentID: &nq.ID}
	f.db.Create(&ps)
	s7 := model.Department{Name: "销售七部", ParentID: &ps.ID}
	f.db.Create(&s7)

	f.cfg.StripPrefix = "FIT2CLOUD"
	f.cfg.DepartmentMappings = []DepartmentMapping{
		{RemotePath: "/FIT2CLOUD/南区/专业服务部/销售七部", LocalDepartmentID: s7.ID.String(), Include: true},
	}

	snap := &directorySnapshot{
		Departments: []map[string]any{
			{"path": "/FIT2CLOUD/南区"},
			{"path": "/FIT2CLOUD/南区/专业服务部"},
			{"path": "/FIT2CLOUD/南区/专业服务部/销售七部"},
			{"path": "/FIT2CLOUD/南区/专业服务部/销售七部/销售格字季组"},
			{"path": "/FIT2CLOUD/南区/专业服务部/销售七部/销售林达策部"},
		},
		Users: []map[string]any{{
			"externalId":     "u1",
			"userId":         "u1",
			"userName":       "甲",
			"departmentPath": "/FIT2CLOUD/南区/专业服务部/销售七部", // 主部门=上级
			"departmentPaths": []any{
				"/FIT2CLOUD/南区/专业服务部/销售七部",
				"/FIT2CLOUD/南区/专业服务部/销售七部/销售格字季组", // 兼职=末级小组
			},
		}},
	}
	f.runSync(t, snap)

	var got model.User
	f.db.First(&got, "domain_account = ?", "u1")
	if got.DepartmentID == nil {
		t.Fatal("用户未分配到部门")
	}
	var dept model.Department
	f.db.First(&dept, "id = ?", *got.DepartmentID)
	if dept.Name != "销售格字季组" {
		t.Fatalf("应挂到末级小组「销售格字季组」，实际=%q（用户堆在上级部门）", dept.Name)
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
