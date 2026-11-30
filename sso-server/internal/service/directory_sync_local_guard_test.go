package service

import (
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"sso-server/internal/model"
)

// localGuardFixture 构造「本地手工创建用户」被远端同名同邮账号撞上的场景：
//   - 本地用户 localUser：username=zhangsan、email=zhangsan@corp.com、user_source=local、无任何 binding
//   - 远端账号 u1：userId=zhangsan、email=zhangsan@corp.com（与本地同账号同邮箱）
//
// 期望：同步不得修改该本地用户的任何属性，不得为其建绑定，不得把它拉进用户组。
type localGuardFixture struct {
	db       *gorm.DB
	svc      *DirectorySyncService
	cfg      DirectorySyncConfig
	localID  uuid.UUID
	mount    uuid.UUID
	remoteID uuid.UUID
	group    uuid.UUID
	remote   map[string]any
}

func newLocalGuardFixture(t *testing.T) *localGuardFixture {
	t.Helper()
	db := newScopeTestDB(t)
	if err := db.AutoMigrate(&model.UserGroup{}, &model.UserGroupMember{}); err != nil {
		t.Fatal(err)
	}

	mount := model.Department{Name: "公司"}
	db.Create(&mount)
	dept := model.Department{Name: "研发部", ParentID: &mount.ID}
	db.Create(&dept)

	email := "zhangsan@corp.com"
	local := model.User{
		ID: uuid.New(), Username: "zhangsan", Nickname: "张叁（本地建的）", PasswordHash: "x",
		Email: &email, UserSource: "local", HireStatus: "active",
		DepartmentID: &dept.ID, IsActive: true, Position: "本地职位",
	}
	db.Create(&local)

	grp := model.UserGroup{ID: uuid.New(), Name: "研发组"}
	db.Create(&grp)

	return &localGuardFixture{
		db:      db,
		svc:     &DirectorySyncService{db: db, groupRepo: nil},
		localID: local.ID,
		mount:   mount.ID,
		group:   grp.ID,
		cfg: DirectorySyncConfig{
			PlatformType:       "wecom",
			MappingMode:        true,
			DeactivateMissing:  true,
			MountDepartmentID:  mount.ID.String(),
			StripPrefix:        "公司",
			DefaultGroupIDs:    []string{grp.ID.String()},
			FieldMapping:       defaultDirectoryFieldMapping(),
			DepartmentMappings: []DepartmentMapping{{RemotePath: "/公司/研发部", LocalDepartmentID: dept.ID.String(), Include: true}},
		},
		remote: map[string]any{
			"externalId":     "u1",
			"userId":         "zhangsan",
			"userName":       "张三（企微）",
			"email":          "zhangsan@corp.com",
			"departmentPath": "/公司/研发部",
		},
	}
}

func (f *localGuardFixture) runSync(t *testing.T, snap *directorySnapshot) *DirectorySyncSummary {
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

// 本地创建的账号（user_source=local、无 binding）被远端同名同邮账号命中时，
// 同步必须完全跳过：不改昵称/职位/部门/状态，不建绑定，不加用户组。
func TestSyncDoesNotTouchLocallyCreatedUser(t *testing.T) {
	f := newLocalGuardFixture(t)

	snap := &directorySnapshot{
		Departments: []map[string]any{{"path": "/公司/研发部", "id": "d1"}},
		Users:       []map[string]any{f.remote},
	}
	summary := f.runSync(t, snap)

	var got model.User
	if err := f.db.First(&got, "id = ?", f.localID).Error; err != nil {
		t.Fatalf("本地用户不应被删除: %v", err)
	}
	if got.Nickname != "张叁（本地建的）" {
		t.Fatalf("本地用户昵称被同步修改，实际=%q", got.Nickname)
	}
	if got.Position != "本地职位" {
		t.Fatalf("本地用户职位被同步修改，实际=%q", got.Position)
	}
	if !got.IsActive || got.HireStatus != "active" {
		t.Fatalf("本地用户状态被同步修改: active=%v hire=%q", got.IsActive, got.HireStatus)
	}
	if got.DepartmentID == nil {
		t.Fatal("本地用户部门被清空")
	}
	var dept model.Department
	f.db.First(&dept, "id = ?", *got.DepartmentID)
	if dept.Name != "研发部" {
		t.Fatalf("本地用户部门被改，实际=%q", dept.Name)
	}

	var bindCnt int64
	f.db.Model(&model.DirectorySyncBinding{}).
		Where("external_type = ? AND local_id = ?", "user", f.localID).Count(&bindCnt)
	if bindCnt != 0 {
		t.Fatalf("不应为本地创建用户建立同步绑定，实际 %d 条", bindCnt)
	}

	var memberCnt int64
	f.db.Model(&model.UserGroupMember{}).Where("user_id = ?", f.localID).Count(&memberCnt)
	if memberCnt != 0 {
		t.Fatalf("不应把本地创建用户加入任何用户组，实际 %d 条", memberCnt)
	}

	if summary.UserSkipped == 0 {
		t.Fatal("应把该远端账号计为已跳过")
	}
	if summary.UserUpdated != 0 {
		t.Fatalf("不应更新任何本地用户，实际 UserUpdated=%d", summary.UserUpdated)
	}
}

// 远端账号已离职（status=5）时，也不能把同名的本地创建用户禁用。
func TestSyncDoesNotDisableLocallyCreatedUserOnDeparture(t *testing.T) {
	f := newLocalGuardFixture(t)
	remote := map[string]any{
		"externalId":     "u1",
		"userId":         "zhangsan",
		"userName":       "张三（企微）",
		"email":          "zhangsan@corp.com",
		"status":         "5",
		"departmentPath": "/公司/研发部",
	}
	snap := &directorySnapshot{
		Departments: []map[string]any{{"path": "/公司/研发部", "id": "d1"}},
		Users:       []map[string]any{remote},
	}
	f.runSync(t, snap)

	var got model.User
	f.db.First(&got, "id = ?", f.localID)
	if !got.IsActive {
		t.Fatal("本地创建用户被远端离职账号误禁用")
	}
	if got.LockReason != "" {
		t.Fatalf("本地创建用户被写入锁定原因: %q", got.LockReason)
	}
}
