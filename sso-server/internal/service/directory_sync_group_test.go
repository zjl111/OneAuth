package service

import (
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"sso-server/internal/model"
	"sso-server/internal/repository"
)

// getGroupRepoFixture 在 scopeFixture 基础上补齐用户组相关模型 + groupRepo。
func getGroupRepoFixture(t *testing.T, f *scopeFixture) *scopeFixture {
	t.Helper()
	if err := f.db.AutoMigrate(&model.UserGroup{}, &model.UserGroupMember{}); err != nil {
		t.Fatal(err)
	}
	f.svc.groupRepo = repository.NewUserGroupRepository(f.db)
	return f
}

func createGroup(t *testing.T, db *gorm.DB, name string) *model.UserGroup {
	t.Helper()
	g := &model.UserGroup{Name: name}
	if err := db.Create(g).Error; err != nil {
		t.Fatal(err)
	}
	return g
}

func inGroup(t *testing.T, db *gorm.DB, userID, groupID uuid.UUID) bool {
	t.Helper()
	var c int64
	db.Table("sso_user_group_members").
		Where("user_id = ? AND user_group_id = ?", userID, groupID).Count(&c)
	return c > 0
}

// 场景1：用户按「部门 → 用户组」规则加入对应用户组，且默认组叠加生效。
func TestSyncAssignsGroupByDepartmentRule(t *testing.T) {
	f := getGroupRepoFixture(t, newScopeFixture(t, ""))

	nq := model.Department{Name: "南区", ParentID: &f.mount}
	f.db.Create(&nq)
	ps := model.Department{Name: "专业服务部", ParentID: &nq.ID}
	f.db.Create(&ps)
	s7 := model.Department{Name: "销售七部", ParentID: &ps.ID}
	f.db.Create(&s7)

	gSales := createGroup(t, f.db, "销售组")
	gDefault := createGroup(t, f.db, "全员组")

	f.cfg.StripPrefix = "FIT2CLOUD"
	f.cfg.DepartmentMappings = []DepartmentMapping{
		{RemotePath: "/FIT2CLOUD/南区", LocalDepartmentID: nq.ID.String(), Include: true},
	}
	f.cfg.DefaultGroupIDs = []string{gDefault.ID.String()}
	f.cfg.GroupMappings = []DepartmentGroupMapping{
		{RemotePath: "/FIT2CLOUD/南区/专业服务部/销售七部/*", GroupIDs: []string{gSales.ID.String()}},
	}

	snap := &directorySnapshot{
		Departments: []map[string]any{
			{"path": "/FIT2CLOUD/南区"},
			{"path": "/FIT2CLOUD/南区/专业服务部"},
			{"path": "/FIT2CLOUD/南区/专业服务部/销售七部"},
			{"path": "/FIT2CLOUD/南区/专业服务部/销售七部/销售格字季组"},
		},
		Users: []map[string]any{{
			"externalId":      "u1",
			"userId":          "u1",
			"userName":        "甲",
			"departmentPath":  "/FIT2CLOUD/南区/专业服务部/销售七部/销售格字季组",
			"departmentPaths": []any{"/FIT2CLOUD/南区/专业服务部/销售七部/销售格字季组"},
		}},
	}
	f.runSync(t, snap)

	if !inGroup(t, f.db, f.userID, gSales.ID) {
		t.Fatalf("用户应加入部门规则命中的「销售组」")
	}
	if !inGroup(t, f.db, f.userID, gDefault.ID) {
		t.Fatalf("用户应叠加加入默认组「全员组」")
	}
}

// 场景2：用户调离到不再命中规则的部门后，同步写入的成员自动退出，但默认组仍保留。
func TestSyncReconcilesGroupWhenUserMovesOut(t *testing.T) {
	f := getGroupRepoFixture(t, newScopeFixture(t, ""))
	nq := model.Department{Name: "南区", ParentID: &f.mount}
	f.db.Create(&nq)
	ps := model.Department{Name: "专业服务部", ParentID: &nq.ID}
	f.db.Create(&ps)
	s7 := model.Department{Name: "销售七部", ParentID: &ps.ID}
	f.db.Create(&s7)
	as := model.Department{Name: "售后部", ParentID: &nq.ID}
	f.db.Create(&as)

	gSales := createGroup(t, f.db, "销售组")
	gDefault := createGroup(t, f.db, "全员组")

	f.cfg.StripPrefix = "FIT2CLOUD"
	f.cfg.DepartmentMappings = []DepartmentMapping{
		{RemotePath: "/FIT2CLOUD/南区", LocalDepartmentID: nq.ID.String(), Include: true},
	}
	f.cfg.DefaultGroupIDs = []string{gDefault.ID.String()}
	f.cfg.GroupMappings = []DepartmentGroupMapping{
		{RemotePath: "/FIT2CLOUD/南区/专业服务部/销售七部/*", GroupIDs: []string{gSales.ID.String()}},
	}

	// 第一次：在销售七部 → 加入销售组
	snap1 := &directorySnapshot{
		Departments: []map[string]any{
			{"path": "/FIT2CLOUD/南区"},
			{"path": "/FIT2CLOUD/南区/专业服务部"},
			{"path": "/FIT2CLOUD/南区/专业服务部/销售七部"},
		},
		Users: []map[string]any{{
			"externalId":      "u1",
			"userId":          "u1",
			"userName":        "甲",
			"departmentPath":  "/FIT2CLOUD/南区/专业服务部/销售七部",
			"departmentPaths": []any{"/FIT2CLOUD/南区/专业服务部/销售七部"},
		}},
	}
	f.runSync(t, snap1)
	if !inGroup(t, f.db, f.userID, gSales.ID) {
		t.Fatalf("首次同步后应在「销售组」")
	}

	// 第二次：调到售后部 → 退出销售组，默认组保留
	snap2 := &directorySnapshot{
		Departments: []map[string]any{
			{"path": "/FIT2CLOUD/南区"},
			{"path": "/FIT2CLOUD/南区/售后部"},
		},
		Users: []map[string]any{{
			"externalId":      "u1",
			"userId":          "u1",
			"userName":        "甲",
			"departmentPath":  "/FIT2CLOUD/南区/售后部",
			"departmentPaths": []any{"/FIT2CLOUD/南区/售后部"},
		}},
	}
	f.runSync(t, snap2)
	if inGroup(t, f.db, f.userID, gSales.ID) {
		t.Fatalf("用户调离销售部门后应自动退出「销售组」")
	}
	if !inGroup(t, f.db, f.userID, gDefault.ID) {
		t.Fatalf("默认组「全员组」应保留")
	}
}

// 场景3：管理员手工加进组的成员不受同步回收影响（即使不再命中规则）。
func TestSyncReconcileKeepsManualMembers(t *testing.T) {
	f := getGroupRepoFixture(t, newScopeFixture(t, ""))
	nq := model.Department{Name: "南区", ParentID: &f.mount}
	f.db.Create(&nq)
	as := model.Department{Name: "售后部", ParentID: &nq.ID}
	f.db.Create(&as)

	gSales := createGroup(t, f.db, "销售组")

	f.cfg.StripPrefix = "FIT2CLOUD"
	f.cfg.DepartmentMappings = []DepartmentMapping{
		{RemotePath: "/FIT2CLOUD/南区", LocalDepartmentID: nq.ID.String(), Include: true},
	}
	f.cfg.GroupMappings = []DepartmentGroupMapping{
		{RemotePath: "/FIT2CLOUD/南区/专业服务部/销售七部/*", GroupIDs: []string{gSales.ID.String()}},
	}

	// 手工把用户加进销售组（source=manual）
	if err := f.svc.groupRepo.AddMember(gSales.ID, f.userID); err != nil {
		t.Fatal(err)
	}

	// 用户明明在售后部（不命中规则）
	snap := &directorySnapshot{
		Departments: []map[string]any{
			{"path": "/FIT2CLOUD/南区"},
			{"path": "/FIT2CLOUD/南区/售后部"},
		},
		Users: []map[string]any{{
			"externalId":      "u1",
			"userId":          "u1",
			"userName":        "甲",
			"departmentPath":  "/FIT2CLOUD/南区/售后部",
			"departmentPaths": []any{"/FIT2CLOUD/南区/售后部"},
		}},
	}
	f.runSync(t, snap)
	if !inGroup(t, f.db, f.userID, gSales.ID) {
		t.Fatalf("管理员手工加入的成员不应被同步回收")
	}
}
