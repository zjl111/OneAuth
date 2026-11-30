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

// 场景4（真实业务形态）：同步范围只选最上级「南区」，但用户组按下属各部门细分。
//
//	南区/线上（客户成功部）→ 客户成功组
//	南区/线下（客户成功部）→ 客户成功组
//	南区/售前            → 售前组
//	南区/销售            → 销售组
//
// 另外同时配了一条「南区/* → 南区本部组」：因为所有人在南区下面，若无优先级区分，
// 每个用户都会既进本职组又进本部组。期望：具体规则优先，本部组只兜底没被任何
// 子部门规则覆盖的人。
func TestSyncGroupBySubDepartmentUnderTopLevelScope(t *testing.T) {
	f := getGroupRepoFixture(t, newScopeFixture(t, ""))
	nq := model.Department{Name: "南区", ParentID: &f.mount}
	f.db.Create(&nq)

	gCS := createGroup(t, f.db, "客户成功组")
	gPre := createGroup(t, f.db, "售前组")
	gSales := createGroup(t, f.db, "销售组")
	gHQ := createGroup(t, f.db, "南区本部组")

	f.cfg.StripPrefix = "FIT2CLOUD"
	// 范围只勾最上级南区（含全部子部门）
	f.cfg.DepartmentMappings = []DepartmentMapping{
		{RemotePath: "/FIT2CLOUD/南区", LocalDepartmentID: nq.ID.String(), Include: true},
	}
	f.cfg.GroupMappings = []DepartmentGroupMapping{
		{RemotePath: "/FIT2CLOUD/南区/线上/*", GroupIDs: []string{gCS.ID.String()}},
		{RemotePath: "/FIT2CLOUD/南区/线下/*", GroupIDs: []string{gCS.ID.String()}},
		{RemotePath: "/FIT2CLOUD/南区/售前/*", GroupIDs: []string{gPre.ID.String()}},
		{RemotePath: "/FIT2CLOUD/南区/销售/*", GroupIDs: []string{gSales.ID.String()}},
		{RemotePath: "/FIT2CLOUD/南区/*", GroupIDs: []string{gHQ.ID.String()}},
	}

	snap := &directorySnapshot{
		Departments: []map[string]any{
			{"path": "/FIT2CLOUD/南区"},
			{"path": "/FIT2CLOUD/南区/线上"},
			{"path": "/FIT2CLOUD/南区/线上/客户成功一部"},
			{"path": "/FIT2CLOUD/南区/线下"},
			{"path": "/FIT2CLOUD/南区/线下/客户成功二部"},
			{"path": "/FIT2CLOUD/南区/售前"},
			{"path": "/FIT2CLOUD/南区/售前/方案组"},
			{"path": "/FIT2CLOUD/南区/销售"},
			{"path": "/FIT2CLOUD/南区/销售/华南大区"},
			{"path": "/FIT2CLOUD/南区/行政部"},
		},
		Users: []map[string]any{
			userAt("u-online", "/FIT2CLOUD/南区/线上/客户成功一部"),
			userAt("u-offline", "/FIT2CLOUD/南区/线下/客户成功二部"),
			userAt("u-pre", "/FIT2CLOUD/南区/售前/方案组"),
			userAt("u-sales", "/FIT2CLOUD/南区/销售/华南大区"),
			userAt("u-admin", "/FIT2CLOUD/南区/行政部"),
		},
	}
	if err := f.svc.storeSnapshot(snap, f.cfg); err != nil {
		t.Fatal(err)
	}
	keepUser, err := f.svc.managedUserMatcher(f.db, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	filtered := filterDirectorySnapshot(snap, mappingRoots(f.cfg), f.cfg, keepUser)
	if len(filtered.Users) != 5 {
		t.Fatalf("勾选最上级南区后其下 5 个用户都应进入同步范围，实际 %d", len(filtered.Users))
	}
	f.runSync(t, filtered)

	cases := []struct {
		ext    string
		want   *model.UserGroup
		reject []*model.UserGroup
	}{
		{"u-online", gCS, []*model.UserGroup{gPre, gSales, gHQ}},
		{"u-offline", gCS, []*model.UserGroup{gPre, gSales, gHQ}},
		{"u-pre", gPre, []*model.UserGroup{gCS, gSales, gHQ}},
		{"u-sales", gSales, []*model.UserGroup{gCS, gPre, gHQ}},
		{"u-admin", gHQ, []*model.UserGroup{gCS, gPre, gSales}},
	}
	for _, c := range cases {
		uid := userIDByExternal(t, f.db, c.ext)
		if !inGroup(t, f.db, uid, c.want.ID) {
			t.Fatalf("%s 应属于「%s」", c.ext, c.want.Name)
		}
		for _, g := range c.reject {
			if inGroup(t, f.db, uid, g.ID) {
				t.Fatalf("%s 不应属于「%s」（父级规则应被更具体的子部门规则压制）", c.ext, g.Name)
			}
		}
	}
}

func userAt(ext, deptPath string) map[string]any {
	return map[string]any{
		"externalId":      ext,
		"userId":          ext,
		"userName":        ext,
		"departmentPath":  deptPath,
		"departmentPaths": []any{deptPath},
	}
}

func userIDByExternal(t *testing.T, db *gorm.DB, ext string) uuid.UUID {
	t.Helper()
	var b model.DirectorySyncBinding
	if err := db.Where("external_type = ? AND external_id = ?", "user", ext).First(&b).Error; err != nil {
		t.Fatalf("找不到 %s 的绑定: %v", ext, err)
	}
	return b.LocalID
}

// 一行规则可勾选多个部门：任一路径命中都加入同一组，且仍遵守「就近生效」
// 与「旧单值 remote_path 兼容」。
func TestSyncGroupRuleWithMultipleDepartmentsPerRow(t *testing.T) {
	f := getGroupRepoFixture(t, newScopeFixture(t, ""))
	nq := model.Department{Name: "南区", ParentID: &f.mount}
	f.db.Create(&nq)

	gCS := createGroup(t, f.db, "客户成功组")
	gSales := createGroup(t, f.db, "销售组")
	gHQ := createGroup(t, f.db, "南区本部组")

	f.cfg.StripPrefix = "FIT2CLOUD"
	f.cfg.DepartmentMappings = []DepartmentMapping{
		{RemotePath: "/FIT2CLOUD/南区", LocalDepartmentID: nq.ID.String(), Include: true},
	}
	f.cfg.GroupMappings = []DepartmentGroupMapping{
		// 一行同时挂 线上 + 线下 两个部门 → 客户成功组（多选新写法）
		{RemotePaths: []string{"/FIT2CLOUD/南区/线上/*", "/FIT2CLOUD/南区/线下/*"}, GroupIDs: []string{gCS.ID.String()}},
		// 另一行仍用历史单值写法，验证老配置继续生效
		{RemotePath: "/FIT2CLOUD/南区/销售/*", GroupIDs: []string{gSales.ID.String()}},
		{RemotePath: "/FIT2CLOUD/南区/*", GroupIDs: []string{gHQ.ID.String()}},
	}

	snap := &directorySnapshot{
		Departments: []map[string]any{
			{"path": "/FIT2CLOUD/南区"},
			{"path": "/FIT2CLOUD/南区/线上/客户成功一部"},
			{"path": "/FIT2CLOUD/南区/线下/客户成功二部"},
			{"path": "/FIT2CLOUD/南区/销售/华南大区"},
			{"path": "/FIT2CLOUD/南区/行政部"},
		},
		Users: []map[string]any{
			userAt("u-online", "/FIT2CLOUD/南区/线上/客户成功一部"),
			userAt("u-offline", "/FIT2CLOUD/南区/线下/客户成功二部"),
			userAt("u-sales", "/FIT2CLOUD/南区/销售/华南大区"),
			userAt("u-admin", "/FIT2CLOUD/南区/行政部"),
		},
	}
	if err := f.svc.storeSnapshot(snap, f.cfg); err != nil {
		t.Fatal(err)
	}
	keepUser, err := f.svc.managedUserMatcher(f.db, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	filtered := filterDirectorySnapshot(snap, mappingRoots(f.cfg), f.cfg, keepUser)
	f.runSync(t, filtered)

	cases := []struct {
		ext    string
		want   *model.UserGroup
		reject []*model.UserGroup
	}{
		// 线上、线下走同一行多部门规则
		{"u-online", gCS, []*model.UserGroup{gSales, gHQ}},
		{"u-offline", gCS, []*model.UserGroup{gSales, gHQ}},
		// 销售走历史单值写法
		{"u-sales", gSales, []*model.UserGroup{gCS, gHQ}},
		// 没被子规则覆盖的人落到上级兜底规则
		{"u-admin", gHQ, []*model.UserGroup{gCS, gSales}},
	}
	for _, c := range cases {
		uid := userIDByExternal(t, f.db, c.ext)
		if !inGroup(t, f.db, uid, c.want.ID) {
			t.Fatalf("%s 应属于「%s」", c.ext, c.want.Name)
		}
		for _, g := range c.reject {
			if inGroup(t, f.db, uid, g.ID) {
				t.Fatalf("%s 不应属于「%s」", c.ext, g.Name)
			}
		}
	}
}
