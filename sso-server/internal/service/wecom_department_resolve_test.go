package service

import (
	"testing"

	"github.com/google/uuid"
)

// 企微成员的典型形态：主部门是上级、兼职才是末级小组。
// 旧实现只看主部门 external_id，匹配不到就返回 nil（部门留空），
// 新实现必须遍历全部部门，命中兼职里的末级小组。
func TestMatchMappingByExternalIDUsesPartTimeDepartment(t *testing.T) {
	deptID := uuid.New()
	cfg := DirectorySyncConfig{
		DepartmentMappings: []DepartmentMapping{
			{Include: true, RemoteExternalID: "100", RemotePath: "/公司/南区", LocalDepartmentID: uuid.NewString()},
			{Include: true, RemoteExternalID: "200", RemotePath: "/公司/南区/一体机小组", LocalDepartmentID: deptID.String()},
		},
	}
	// 主部门 100（上级）也在映射里——但用户真正的末级小组是 200。
	// 这里先命中 100 属于旧行为，为保证「取最具体」，调用方传入顺序应把主部门放最前；
	// 本用例验证的是：主部门 999 不在映射里时，兼职部门 200 能被命中。
	got := matchMappingByExternalID(cfg, []int{999, 200})
	if got == nil {
		t.Fatal("主部门未命中时应回退到兼职部门，实际返回 nil")
	}
	if *got != deptID {
		t.Fatalf("应命中兼职末级小组 %s，实际 %s", deptID, *got)
	}
}

// 勾选的是父部门、用户挂在子部门：本地已由同步建出同路径子部门时，必须挂到子部门而不是父部门。
func TestMatchDepartmentByRemotePathPrefersExistingLocalLeaf(t *testing.T) {
	mountID := uuid.New()
	parentLocal := uuid.New()
	leafLocal := uuid.New()
	cfg := DirectorySyncConfig{
		StripPrefix:       "公司",
		MountDepartmentID: mountID.String(),
		DepartmentMappings: []DepartmentMapping{
			{Include: true, RemotePath: "/公司/南区", LocalDepartmentID: parentLocal.String()},
		},
	}
	remotePaths := map[int]string{200: "/公司/南区/一体机小组"}
	localByPath := map[string]uuid.UUID{
		"南区":         parentLocal,
		"南区/一体机小组": leafLocal,
	}

	got := matchDepartmentByRemotePathFrom(cfg, []int{200}, remotePaths, localByPath)
	if got == nil {
		t.Fatal("本地已有同路径子部门时应命中，实际返回 nil")
	}
	if *got != leafLocal {
		t.Fatalf("应挂到末级小组 %s，实际 %s", leafLocal, *got)
	}
}

// 本地没有子部门时，回退到映射里的父部门（取最深的前缀映射），而不是把部门留空。
func TestMatchDepartmentByRemotePathFallsBackToMappedAncestor(t *testing.T) {
	parentLocal := uuid.New()
	otherLocal := uuid.New()
	cfg := DirectorySyncConfig{
		StripPrefix: "公司",
		DepartmentMappings: []DepartmentMapping{
			{Include: true, RemotePath: "/公司", LocalDepartmentID: otherLocal.String()},
			{Include: true, RemotePath: "/公司/南区", LocalDepartmentID: parentLocal.String()},
		},
	}
	remotePaths := map[int]string{200: "/公司/南区/一体机小组"}

	got := matchDepartmentByRemotePathFrom(cfg, []int{200}, remotePaths, map[string]uuid.UUID{})
	if got == nil {
		t.Fatal("应回退到映射里的父部门，实际返回 nil")
	}
	if *got != parentLocal {
		t.Fatalf("应取最深的前缀映射 %s，实际 %s", parentLocal, *got)
	}
}

// 路径正好等于 strip_prefix（整条被裁掉）时不能当成命中，应继续尝试其它候选。
func TestMatchDepartmentByRemotePathSkipsStrippedRoot(t *testing.T) {
	leafLocal := uuid.New()
	cfg := DirectorySyncConfig{StripPrefix: "公司"}
	remotePaths := map[int]string{
		100: "/公司",             // 裁剪后为空串
		200: "/公司/南区/小组A", // 有效
	}
	localByPath := map[string]uuid.UUID{"南区/小组A": leafLocal}

	got := matchDepartmentByRemotePathFrom(cfg, []int{100, 200}, remotePaths, localByPath)
	if got == nil || *got != leafLocal {
		t.Fatalf("应跳过被裁空的根路径并命中子部门，实际 %v", got)
	}
}
