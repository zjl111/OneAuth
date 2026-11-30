package service

import (
	"testing"

	"sso-server/internal/model"
)

// 线上真实故障（2026-11-30）：曾子琪已离职，但仍出现在「用户导入」预览里可被导入。
//
// 「用户导入」表格读的是缓冲表 sso_directory_sync_buffer，而缓冲表由 storeSnapshot
// 遍历 snap.Users 写入。storeSnapshot 只判断「能否解析到本地部门」，**完全不看离职标记**。
// filterDirectorySnapshot 虽然会把离职者收口到 snap.Departed，但这条收口有两个洞：
//
//  1. len(cleanRoots)==0 时直接 return snap，压根不做离职分类；
//  2. 即便走了分类，storeSnapshot 拿到的仍可能是未分类快照（Pull/Sync 之外的老调用方、
//     以及未来新增入口），离职者依旧留在 Users 里被写进缓冲表。
//
// 结果就是：离职的人在预览里一行不少，还能勾选导入，甚至被重新建号。
//
// 这个 bug 与「勾选范围」无关——离职者只要落在勾选部门下，就一定会出现在预览里。
func TestStoreSnapshotExcludesDepartedUsers(t *testing.T) {
	f := newLocalGuardFixture(t)

	// 场景一：快照已被 filterDirectorySnapshot 分类过 → 离职者应在 Departed，不进 Users。
	raw := &directorySnapshot{
		Departments: []map[string]any{{"path": "/公司/研发部", "id": "d1"}},
		Users: []map[string]any{
			{
				"externalId": "u1", "userId": "zhangsan", "userName": "张三（已离职）",
				"email": "zhangsan@corp.com", "departmentPath": "/公司/研发部",
			},
			{
				"externalId": "u2", "userId": "lisi", "userName": "李四",
				"email": "lisi@corp.com", "departmentPath": "/公司/研发部",
			},
		},
	}
	keepUser, err := f.svc.managedUserMatcher(f.db, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	snap := filterDirectorySnapshot(raw, mappingRoots(f.cfg), f.cfg, keepUser)

	if err := f.svc.storeSnapshot(snap, f.cfg); err != nil {
		t.Fatalf("storeSnapshot: %v", err)
	}
	var rows []model.DirectorySyncBuffer
	f.db.Find(&rows)
	got := map[string]bool{}
	for _, r := range rows {
		got[r.ExternalID] = true
	}
	if got["u1"] {
		t.Error("离职用户 u1（张三（已离职））不应出现在用户导入预览的缓冲表里")
	}
	if !got["u2"] {
		t.Error("在职用户 u2（李四）应正常进入缓冲表")
	}
}

// 场景二：未经 filterDirectorySnapshot 分类的快照（离职者仍在 Users 里）直接建预览，
// 同样不能把离职者写进缓冲表。这是兜底防线——不是所有入口都会先走范围过滤。
func TestStoreSnapshotExcludesDepartedUsersWithoutPrefilter(t *testing.T) {
	f := newLocalGuardFixture(t)

	unfiltered := &directorySnapshot{
		Departments: []map[string]any{{"path": "/公司/研发部", "id": "d1"}},
		Users: []map[string]any{
			{
				"externalId": "u1", "userId": "zhangsan", "userName": "张三(已离职)",
				"email": "zhangsan@corp.com", "departmentPath": "/公司/研发部",
			},
			{
				// 企微 status=5 表示已退出企业，同样是离职凭据
				"externalId": "u3", "userId": "wangwu", "userName": "王五",
				"status": "5", "email": "wangwu@corp.com", "departmentPath": "/公司/研发部",
			},
			{
				// 企微 status=2 表示已禁用，同样不可同步、不可建号
				"externalId": "u4", "userId": "zhaoliu", "userName": "赵六",
				"status": "2", "email": "zhaoliu@corp.com", "departmentPath": "/公司/研发部",
			},
			{
				// 企微拉取端打上的 __departed 标记（status=5 的规范表达，新版快照才带）
				"externalId": "u5", "userId": "sunqi", "userName": "孙七",
				remoteDepartedField: "true", "email": "sunqi@corp.com", "departmentPath": "/公司/研发部",
			},
			{
				"externalId": "u2", "userId": "lisi", "userName": "李四",
				"email": "lisi@corp.com", "departmentPath": "/公司/研发部",
			},
		},
	}
	if err := f.svc.storeSnapshot(unfiltered, f.cfg); err != nil {
		t.Fatalf("storeSnapshot: %v", err)
	}
	var rows []model.DirectorySyncBuffer
	f.db.Find(&rows)
	got := map[string]bool{}
	for _, r := range rows {
		got[r.ExternalID] = true
	}
	if got["u1"] {
		t.Error("姓名含（已离职）的用户不应进入预览缓冲表")
	}
	if got["u3"] {
		t.Error("企微 status=5（退出企业）的用户不应进入预览缓冲表")
	}
	if got["u4"] {
		t.Error("企微 status=2（已禁用）的用户不应进入预览缓冲表")
	}
	if got["u5"] {
		t.Error("带 __departed 标记的用户不应进入预览缓冲表")
	}
	if !got["u2"] {
		t.Error("在职用户 u2（李四）应正常进入缓冲表")
	}
}

// 场景三：缓冲表里已有「修复前写入」的历史离职行 ——
// 即使写入侧已加固，读侧（预览展示 / 导入）也必须把这些脏行滤掉，
// 否则升级后打开「用户导入」仍能看到离职的人、仍能勾选导入。
func TestPreviewFiltersLegacyDepartedBufferRows(t *testing.T) {
	f := newLocalGuardFixture(t)

	legacy := []model.DirectorySyncBuffer{
		{
			Provider: "wecom", ExternalID: "zengziqi", Username: "zengziqi",
			Name: "曾子琪（已离职）", Email: "ziqi.zeng@corp.com",
			Department: "FIT2CLOUD/南区/销售八部/销售吴林锴组", Status: "update",
			Raw: `{"externalId":"zengziqi","userName":"曾子琪（已离职）","status":"1"}`,
		},
		{
			Provider: "wecom", ExternalID: "quituser", Username: "quituser",
			Name: "已退出企业的人", Email: "quit@corp.com",
			Department: "FIT2CLOUD/南区/销售八部", Status: "update",
			Raw: `{"externalId":"quituser","userName":"已退出企业的人","status":"5"}`,
		},
		{
			Provider: "wecom", ExternalID: "active1", Username: "active1",
			Name: "在职员工", Email: "active@corp.com",
			Department: "FIT2CLOUD/南区/销售八部", Status: "update",
			Raw: `{"externalId":"active1","userName":"在职员工","status":"1"}`,
		},
	}
	for i := range legacy {
		if err := f.db.Create(&legacy[i]).Error; err != nil {
			t.Fatal(err)
		}
	}

	cfg := f.cfg
	if !isDepartedBufferRow(legacy[0], cfg) {
		t.Error("姓名含（已离职）的历史行应判为离职")
	}
	if !isDepartedBufferRow(legacy[1], cfg) {
		t.Error("Raw 中 status=5 的历史行应判为离职")
	}
	if isDepartedBufferRow(legacy[2], cfg) {
		t.Error("在职用户不应被判为离职")
	}
}

// 钉住企微 status 语义：1=已激活 2=已禁用 4=未激活 5=退出企业。
// 只有 2 和 5 属于「不可作为在职员工同步」；1/4 仍要正常处理。
//
// 这是曾子琪案例的根因所在：成员主动退出后 30 天内 user/list 仍会返回他（status=5），
// 企微后台通讯录里却已经看不到，很容易被误认为「人已经删了」。
func TestIsDepartedRemoteUserWeComStatus(t *testing.T) {
	cfg := DirectorySyncConfig{PlatformType: "wecom", FieldMapping: defaultDirectoryFieldMapping()}
	cases := []struct {
		name   string
		remote map[string]any
		want   bool
	}{
		{"已激活(1) 不算离职", map[string]any{"externalId": "a", "userName": "张三", "status": "1"}, false},
		{"已禁用(2) 算离职", map[string]any{"externalId": "b", "userName": "李四", "status": "2"}, true},
		{"未激活(4) 不算离职", map[string]any{"externalId": "c", "userName": "王五", "status": "4"}, false},
		{"退出企业(5) 算离职", map[string]any{"externalId": "d", "userName": "赵六", "status": "5"}, true},
		{"姓名标记(已离职)", map[string]any{"externalId": "e", "userName": "孙七（已离职）", "status": "1"}, true},
		{"__departed 标记", map[string]any{"externalId": "f", "userName": "周八", remoteDepartedField: "true"}, true},
		{"无 status 字段不算离职", map[string]any{"externalId": "g", "userName": "吴九"}, false},
	}
	for _, c := range cases {
		if got := isDepartedRemoteUser(c.remote, cfg); got != c.want {
			t.Errorf("%s: isDepartedRemoteUser=%v, want %v", c.name, got, c.want)
		}
	}
}
