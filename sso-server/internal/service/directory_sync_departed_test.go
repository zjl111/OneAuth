package service

import (
	"testing"

	"sso-server/internal/model"
)

// 已绑定企微的本地创建账号，被远端标记离职（姓名「(已离职)」或 status=5）时：
// 必须自动禁用（防止离职后还能登录），但部门、职位、昵称、用户组一律不动。
func TestSyncDisablesBoundLocalUserOnDeparture(t *testing.T) {
	f := newLocalGuardFixture(t)
	// 本地账号「已绑定企微」（binding 精确命中 → 即使 user_source=local 也归同步处理）
	if err := f.db.Create(&model.DirectorySyncBinding{
		Provider: "wecom", ExternalType: "user", ExternalID: "u1", LocalID: f.localID,
	}).Error; err != nil {
		t.Fatal(err)
	}

	remote := map[string]any{
		"externalId":     "u1",
		"userId":         "zhangsan",
		"userName":       "张三（已离职）",
		"email":          "zhangsan@corp.com",
		"departmentPath": "/公司/研发部",
	}
	raw := &directorySnapshot{
		Departments: []map[string]any{{"path": "/公司/研发部", "id": "d1"}},
		Users:       []map[string]any{remote},
	}
	// 走真实链路：先按范围过滤，离职者被收口到 Departed（不进 Users）
	keepUser, err := f.svc.managedUserMatcher(f.db, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	snap := filterDirectorySnapshot(raw, mappingRoots(f.cfg), f.cfg, keepUser)
	if len(snap.Departed) != 1 || len(snap.Users) != 0 {
		t.Fatalf("离职者应被收口到 Departed，实际 departed=%d users=%d", len(snap.Departed), len(snap.Users))
	}
	summary := f.runSync(t, snap)

	var got model.User
	if err := f.db.First(&got, "id = ?", f.localID).Error; err != nil {
		t.Fatal(err)
	}
	if got.IsActive {
		t.Fatal("已绑定企微的本地账号在远端离职后应被禁用，实际仍启用")
	}
	if got.HireStatus != "resigned" || !got.IsLocked || got.LockReason != "source_missing" {
		t.Fatalf("离职禁用状态不正确: hire=%q locked=%v lock=%q", got.HireStatus, got.IsLocked, got.LockReason)
	}
	// 除禁用相关字段外，其余信息一律不动
	if got.Nickname != "张叁（本地建的）" {
		t.Fatalf("昵称不应被改动，实际=%q", got.Nickname)
	}
	if got.Position != "本地职位" {
		t.Fatalf("职位不应被改动，实际=%q", got.Position)
	}
	if got.DepartmentID == nil {
		t.Fatal("部门被清空")
	}
	var dept model.Department
	f.db.First(&dept, "id = ?", *got.DepartmentID)
	if dept.Name != "研发部" {
		t.Fatalf("部门不应被迁移，实际=%q", dept.Name)
	}
	var memberCnt int64
	f.db.Model(&model.UserGroupMember{}).Where("user_id = ?", f.localID).Count(&memberCnt)
	if memberCnt != 0 {
		t.Fatalf("不应改动用户组成员关系，实际 %d 条", memberCnt)
	}
	if summary.UserDisabled != 1 {
		t.Fatalf("应统计 1 个离职禁用，实际 %d", summary.UserDisabled)
	}
}

// 离职用户即使被调到「未勾选部门」，也必须照样禁用：
// 离职判定前置到范围过滤之前，不能被严格范围策略整体丢掉。
func TestSyncDisablesDepartedUserOutOfScope(t *testing.T) {
	f := newScopeFixture(t, "/公司/未勾选部门/子部门B")
	// 已绑定企微的账号在远端被标记离职，且所在部门已不在勾选范围
	f.remote["userName"] = "张三（已离职）"
	snap := &directorySnapshot{
		Departments: []map[string]any{
			{"path": "/公司/已勾选部门", "id": "d1"},
			{"path": "/公司/未勾选部门", "id": "d2"},
			{"path": "/公司/未勾选部门/子部门B", "id": "d3"},
		},
		Users: []map[string]any{f.remote},
	}
	keepUser, err := f.svc.managedUserMatcher(f.db, f.cfg)
	if err != nil {
		t.Fatalf("managedUserMatcher: %v", err)
	}
	filtered := filterDirectorySnapshot(snap, mappingRoots(f.cfg), f.cfg, keepUser)
	if len(filtered.Users) != 0 {
		t.Fatalf("离职用户不应进入普通用户列表，实际 %d 个", len(filtered.Users))
	}
	if len(filtered.Departed) != 1 {
		t.Fatalf("离职用户应进入 Departed 收口，实际 %d 个", len(filtered.Departed))
	}

	summary := f.runSync(t, filtered)
	var got model.User
	f.db.First(&got, "id = ?", f.userID)
	if got.IsActive {
		t.Fatal("范围外的离职用户仍未禁用（离职禁用不应受部门勾选范围限制）")
	}
	if got.DepartmentID == nil {
		t.Fatal("部门被清空（离职只禁用，不应动部门）")
	}
	var dept model.Department
	f.db.First(&dept, "id = ?", *got.DepartmentID)
	if dept.Name != "子部门A" {
		t.Fatalf("部门不应迁移，实际=%q", dept.Name)
	}
	if summary.UserDisabled != 1 {
		t.Fatalf("应统计 1 个离职禁用，实际 %d", summary.UserDisabled)
	}
}

// 未绑定的本地账号，即使同名同邮，也不能因为远端同名账号离职而被禁用（防误禁）。
func TestSyncDoesNotDisableUnboundLocalUserEvenIfDeparted(t *testing.T) {
	f := newLocalGuardFixture(t)
	remote := map[string]any{
		"externalId":     "u1",
		"userId":         "zhangsan",
		"userName":       "张三（已离职）",
		"email":          "zhangsan@corp.com",
		"departmentPath": "/公司/研发部",
	}
	snap := &directorySnapshot{
		Departments: []map[string]any{{"path": "/公司/研发部", "id": "d1"}},
		Users:       []map[string]any{remote},
	}
	// 未分类的原始快照也要生效（applySnapshot 内部合并 Departed）
	f.runSync(t, snap)

	var got model.User
	f.db.First(&got, "id = ?", f.localID)
	if !got.IsActive || got.LockReason != "" {
		t.Fatalf("未绑定的本地账号被误禁用: active=%v lock=%q", got.IsActive, got.LockReason)
	}
}

// 「同步用户」(pull) 只写缓冲、不落库：缓冲里不应包含离职用户（不建号/不迁移），
// 但也不会因此报错。
func TestStoreSnapshotSkipsDepartedUsers(t *testing.T) {
	f := newScopeFixture(t, "/公司/已勾选部门")
	keepUser, err := f.svc.managedUserMatcher(f.db, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	departed := map[string]any{
		"externalId":     "u9",
		"userId":         "lisi",
		"userName":       "李四（已离职）",
		"departmentPath": "/公司/已勾选部门",
	}
	snap := filterDirectorySnapshot(&directorySnapshot{
		Departments: []map[string]any{{"path": "/公司/已勾选部门", "id": "d1"}},
		Users:       []map[string]any{departed},
	}, mappingRoots(f.cfg), f.cfg, keepUser)
	if err := f.svc.storeSnapshot(snap, f.cfg); err != nil {
		t.Fatalf("storeSnapshot: %v", err)
	}
	var cnt int64
	f.db.Model(&model.DirectorySyncBuffer{}).Where("external_id = ?", "u9").Count(&cnt)
	if cnt != 0 {
		t.Fatalf("离职用户不应进入同步缓冲，实际 %d 条", cnt)
	}
}
