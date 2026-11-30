package service

import (
	"testing"

	"sso-server/internal/model"
)

// 用生产真实配置回放本次故障，确认修复效果。
//
// 生产事实（下载的 sso.db）：
//
//	selected_department_paths = ["/南区", "/一体机研发部"]
//	department_mappings: /南区 include=true、/一体机研发部 include=true
//	strip_prefix = "南区"        ← 错在这里
//	结果：17:41 的同步只写进 6 条（全是一体机研发部），南区 0 条
func TestProductionIncidentReplay(t *testing.T) {
	f := getGroupRepoFixture(t, newScopeFixture(t, ""))

	nq := model.Department{Name: "南区", ParentID: &f.mount}
	f.db.Create(&nq)
	yiti := model.Department{Name: "一体机研发部", ParentID: &f.mount}
	f.db.Create(&yiti)
	s7 := model.Department{Name: "销售七部", ParentID: &nq.ID}
	f.db.Create(&s7)

	// 快照：企微侧路径**不带**公司根（生产缓冲表 groups 实证为 "/一体机研发部"），
	// 因为应用可见范围被裁剪后 pathOf 只能拼出可见的那一段。
	snap := &directorySnapshot{
		Departments: []map[string]any{
			{"path": "/南区"},
			{"path": "/南区/销售七部"},
			{"path": "/一体机研发部"},
		},
		Users: []map[string]any{
			{
				"externalId": "u-nq", "userId": "nq_user", "userName": "南区的人",
				"departmentPath":  "/南区/销售七部",
				"departmentPaths": []any{"/南区/销售七部"},
			},
			{
				"externalId": "u-yiti", "userId": "yiti_user", "userName": "一体机的人",
				"departmentPath":  "/一体机研发部",
				"departmentPaths": []any{"/一体机研发部"},
			},
		},
	}

	build := func(strip string) DirectorySyncConfig {
		c := f.cfg
		c.StripPrefix = strip
		c.SelectedDepartmentPaths = []string{"/南区", "/一体机研发部"}
		c.DepartmentMappings = []DepartmentMapping{
			{RemotePath: "/南区", LocalDepartmentID: nq.ID.String(), Include: true},
			{RemotePath: "/一体机研发部", LocalDepartmentID: yiti.ID.String(), Include: true},
		}
		return c
	}

	// ① 事故配置：保存/同步前就该被校验拦下
	if err := validateDirectoryConfig(build("南区"), true); err == nil {
		t.Fatal("strip_prefix=南区（与勾选部门同名）必须被拦下")
	}

	// ② 修正后的配置：前缀清空，两个部门都必须进来
	cfg := build("")
	if err := validateDirectoryConfig(cfg, true); err != nil {
		t.Fatalf("清空前缀后不应报错: %v", err)
	}
	keepUser, err := f.svc.managedUserMatcher(f.db, cfg)
	if err != nil {
		t.Fatal(err)
	}
	filtered := filterDirectorySnapshot(snap, mappingRoots(cfg), cfg, keepUser)
	if len(filtered.Users) != 2 {
		t.Fatalf("两个部门的用户都应保留，实际 %d 个", len(filtered.Users))
	}
	if len(filtered.Departments) < 3 {
		t.Fatalf("两棵子树都应保留，实际 %d 个部门", len(filtered.Departments))
	}

	// 真正落库：两条用户都必须进缓冲表、挂到正确部门
	f.cfg = cfg
	f.runSync(t, filtered)

	var bufCnt int64
	f.db.Model(&model.DirectorySyncBuffer{}).Where("provider = ?", "wecom").Count(&bufCnt)
	if bufCnt != 2 {
		t.Fatalf("缓冲表应有 2 条（南区+一体机各一），实际 %d 条", bufCnt)
	}

	for _, want := range []string{"nq_user", "yiti_user"} {
		var u model.User
		if err := f.db.First(&u, "username = ?", want).Error; err != nil {
			t.Fatalf("用户 %s 未被创建: %v", want, err)
		}
	}
	// 南区的人必须挂在「销售七部」而不是南区根
	var nqUser model.User
	f.db.First(&nqUser, "username = ?", "nq_user")
	var d model.Department
	f.db.First(&d, "id = ?", *nqUser.DepartmentID)
	if d.Name != "销售七部" {
		t.Fatalf("南区用户应挂到最末级部门 销售七部，实际 %q", d.Name)
	}
}
