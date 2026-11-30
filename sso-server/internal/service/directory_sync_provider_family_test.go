package service

import (
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"sso-server/internal/model"
)

// 线上真实隐患（2026-11-30）：早期版本默认 provider 是 wecom_attendance（企微考勤桥接），
// 后来配置改为 wecom，历史 binding / 缓冲数据分裂在两个 provider 名下。
// external_id 同为企微 userid 命名空间，但下列三处只认当前 provider，导致：
//
//  1. disableMissingUsers 查不到旧 provider 的 binding → 远端还在的人被误禁用（方跃强案例）
//  2. managedUserMatcher 漏认已纳管用户 → keepAlive 豁免失效
//  3. storeSnapshot 只清当前 provider 的缓冲 → 8 月旧缓冲永远清不掉（瞿林燕排查干扰源）
//
// 修复口径：企微族 provider（wecom / wecom_attendance）互相认亲；写入仍统一走当前 provider。

// legacyBinding 在旧 provider（wecom_attendance）名下建立 binding。
func legacyBinding(t *testing.T, db *gorm.DB, externalID string, localID uuid.UUID) {
	t.Helper()
	db.Create(&model.DirectorySyncBinding{
		Provider:     DirectoryProviderWeComAttendance,
		ExternalType: "user",
		ExternalID:   externalID,
		LocalID:      localID,
	})
}

func platformUser(id, username, nickname string) model.User {
	email := username + "@corp.com"
	return model.User{
		ID:            uuid.MustParse(id),
		Username:      username,
		Nickname:      nickname,
		PasswordHash:  "x",
		Email:         &email,
		UserSource:    "platform",
		HireStatus:    "active",
		IsActive:      true,
		DomainAccount: username,
	}
}

// TestDisableMissingUsersKeepsUserBoundUnderLegacyProvider 复现方跃强案例：
// 用户的 binding 挂在旧 provider 名下，但人仍在最新远端通讯录（当前 provider 的缓冲表）里。
// 修复前：binding 按 provider 精确匹配查不到 → username/email 也兜不住 → 误禁用。
// 修复后：binding 不限 provider，external_id 命中缓冲表即视为远端仍存在。
func TestDisableMissingUsersKeepsUserBoundUnderLegacyProvider(t *testing.T) {
	f := newLocalGuardFixture(t)

	// 最新远端通讯录（当前 provider = wecom）：仅有 张三
	f.db.Create(&model.DirectorySyncBuffer{
		Provider:   DirectoryProviderWeCom,
		ExternalID: "WeComZhang",
		Username:   "zhangsan2",
		Name:       "张三",
		Email:      "zhangsan2@corp.com",
	})

	// u1：binding 挂在旧 provider，external_id 命中最新缓冲 → 不应被禁用
	u1 := platformUser(uuid.NewString(), "fangyueqiang", "方跃强")
	u1.DomainAccount = "FangYueQiang"
	f.db.Create(&u1)
	legacyBinding(t, f.db, "WeComZhang", u1.ID)

	// u2：binding 挂在旧 provider，人已从远端消失 → 应被禁用（瞿林燕类案例）
	u2 := platformUser(uuid.NewString(), "qulinyan", "瞿林燕")
	f.db.Create(&u2)
	legacyBinding(t, f.db, "QuLinYanGone", u2.ID)

	summary := &DirectorySyncSummary{}
	if err := f.svc.disableMissingUsers(f.db, f.cfg, false, summary, nil, nil); err != nil {
		t.Fatalf("disableMissingUsers: %v", err)
	}

	var u1After, u2After model.User
	f.db.Where("id = ?", u1.ID).First(&u1After)
	if !u1After.IsActive {
		t.Error("方跃强：binding 在旧 provider 名下但人仍在远端，不应被误禁用")
	}
	f.db.Where("id = ?", u2.ID).First(&u2After)
	if u2After.IsActive || u2After.HireStatus != "resigned" {
		t.Error("瞿林燕类用户：远端已不存在，应被禁用")
	}
}

// TestStoreSnapshotWipesLegacyProviderBufferRows 复现瞿林燕排查干扰源：
// 旧 provider 的缓冲残留（如 8 月的 35 条 wecom_attendance 行）在 storeSnapshot
// 重建缓冲时应一并清掉，否则会永远留着污染排查。
func TestStoreSnapshotWipesLegacyProviderBufferRows(t *testing.T) {
	f := newLocalGuardFixture(t)

	// 旧 provider 的历史残留
	f.db.Create(&model.DirectorySyncBuffer{
		Provider:   DirectoryProviderWeComAttendance,
		ExternalID: "OldRow",
		Username:   "qulinyan",
		Name:       "瞿林燕",
		Email:      "linyan.qu@corp.com",
	})

	snap := &directorySnapshot{
		Departments: []map[string]any{{"path": "/公司/研发部", "id": "d1"}},
		Users: []map[string]any{
			{
				"externalId": "u1", "userId": "lisi", "userName": "李四",
				"email": "lisi@corp.com", "departmentPath": "/公司/研发部",
			},
		},
	}
	if err := f.svc.storeSnapshot(snap, f.cfg); err != nil {
		t.Fatalf("storeSnapshot: %v", err)
	}

	var stale []model.DirectorySyncBuffer
	f.db.Where("provider = ?", DirectoryProviderWeComAttendance).Find(&stale)
	if len(stale) != 0 {
		t.Errorf("旧 provider 的缓冲残留应被清空，实际剩 %d 条", len(stale))
	}
	var fresh []model.DirectorySyncBuffer
	f.db.Where("provider = ?", DirectoryProviderWeCom).Find(&fresh)
	if len(fresh) != 1 || fresh[0].ExternalID != "u1" {
		t.Errorf("当前 provider 的缓冲应只有本次快照的 1 条，实际 %d 条", len(fresh))
	}
}

// TestManagedUserMatcherRecognizesLegacyBinding：旧 provider 的 binding 也算「已纳管」，
// 保证被调到范围外的用户仍能进入 keepAlive 豁免名单。
func TestManagedUserMatcherRecognizesLegacyBinding(t *testing.T) {
	f := newLocalGuardFixture(t)

	u := platformUser(uuid.NewString(), "wangwu", "王五")
	f.db.Create(&u)
	legacyBinding(t, f.db, "WangWuExt", u.ID)

	keepUser, err := f.svc.managedUserMatcher(f.db, f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if !keepUser(map[string]any{"externalId": "WangWuExt"}) {
		t.Error("旧 provider 名下的 binding 应被认定为已纳管用户")
	}
}
