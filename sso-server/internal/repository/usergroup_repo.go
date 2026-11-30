package repository

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"sso-server/internal/model"
)

type UserGroupRepository struct{ db *gorm.DB }

func NewUserGroupRepository(db *gorm.DB) *UserGroupRepository { return &UserGroupRepository{db: db} }

func (r *UserGroupRepository) DB() *gorm.DB { return r.db }

func (r *UserGroupRepository) List() ([]model.UserGroup, error) {
	var items []model.UserGroup
	err := r.db.Order("sort_order ASC, created_at DESC").Find(&items).Error
	return items, err
}

// ListWithCount 列表 + 每个组的成员数（避免 N+1）
type UserGroupWithCount struct {
	model.UserGroup
	MemberCount int64 `json:"member_count"`
}

func (r *UserGroupRepository) ListWithCount() ([]UserGroupWithCount, error) {
	var groups []model.UserGroup
	if err := r.db.Order("sort_order ASC, created_at DESC").Find(&groups).Error; err != nil {
		return nil, err
	}
	if len(groups) == 0 {
		return []UserGroupWithCount{}, nil
	}
	type row struct {
		UserGroupID uuid.UUID
		Cnt         int64
	}
	var rows []row
	r.db.Table("sso_user_group_members").
		Joins("JOIN sso_user u ON u.id = sso_user_group_members.user_id").
		Select("user_group_id, COUNT(DISTINCT sso_user_group_members.user_id) as cnt").
		Group("user_group_id").
		Scan(&rows)
	cntMap := make(map[uuid.UUID]int64, len(rows))
	for _, x := range rows {
		cntMap[x.UserGroupID] = x.Cnt
	}
	out := make([]UserGroupWithCount, 0, len(groups))
	for _, g := range groups {
		out = append(out, UserGroupWithCount{UserGroup: g, MemberCount: cntMap[g.ID]})
	}
	return out, nil
}

func (r *UserGroupRepository) Get(id uuid.UUID) (*model.UserGroup, error) {
	var g model.UserGroup
	if err := r.db.First(&g, "id = ?", id).Error; err != nil {
		return nil, err
	}
	return &g, nil
}

func (r *UserGroupRepository) Create(g *model.UserGroup) error { return r.db.Create(g).Error }

func (r *UserGroupRepository) Update(g *model.UserGroup) error {
	return r.db.Model(g).Updates(map[string]any{
		"name":        g.Name,
		"description": g.Description,
		"sort_order":  g.SortOrder,
	}).Error
}

func (r *UserGroupRepository) Delete(id uuid.UUID) error {
	// 解绑成员关系（GORM many2many 不会自动级联），再删组
	if err := r.db.Exec("DELETE FROM sso_user_group_members WHERE user_group_id = ?", id).Error; err != nil {
		return err
	}
	return r.db.Delete(&model.UserGroup{}, "id = ?", id).Error
}

// ListMembers 拉取组的全部成员（含部门 / 角色 preload）
func (r *UserGroupRepository) ListMembers(id uuid.UUID) ([]model.User, error) {
	var g model.UserGroup
	err := r.db.Preload("Members.Department").Preload("Members.Roles").
		Preload("Members", func(tx *gorm.DB) *gorm.DB {
			return tx.Order("sso_user.created_at DESC")
		}).
		First(&g, "id = ?", id).Error
	if err != nil {
		return nil, err
	}
	return g.Members, nil
}

// SetMembers 全量重置组成员列表（管理员手工操作）。
// 手工设置意味着管理员认领了这份名单，因此：
//   - 本次提交的成员来源统一置为 manual（此后目录同步不会再回收他们）；
//   - 不在本次名单里的成员全部移除（包括同步写入的）。
func (r *UserGroupRepository) SetMembers(id uuid.UUID, userIDs []uuid.UUID) error {
	userIDs = uniqUUIDs(userIDs)
	return r.db.Transaction(func(tx *gorm.DB) error {
		kept := make(map[string]struct{}, len(userIDs))
		for _, uid := range userIDs {
			kept[uid.String()] = struct{}{}
		}
		var existing []model.UserGroupMember
		if err := tx.Where("user_group_id = ?", id).Find(&existing).Error; err != nil {
			return err
		}
		for _, m := range existing {
			if _, ok := kept[m.UserID.String()]; ok {
				continue
			}
			if err := tx.Exec("DELETE FROM sso_user_group_members WHERE user_group_id = ? AND user_id = ?", id, m.UserID).Error; err != nil {
				return err
			}
		}
		// 只保留真实存在的用户，避免产生孤儿成员关系
		var valid []uuid.UUID
		if len(userIDs) > 0 {
			if err := tx.Model(&model.User{}).Where("id IN ?", userIDs).Pluck("id", &valid).Error; err != nil {
				return err
			}
		}
		for _, uid := range valid {
			if err := upsertGroupMember(tx, id, uid, GroupMemberSourceManual); err != nil {
				return err
			}
		}
		return nil
	})
}

// 成员来源常量。空字符串（历史数据）等同 manual。
const (
	GroupMemberSourceManual = "manual"
	GroupMemberSourceSync   = "sync"
)

// AddMember 往组里追加一个成员（不覆盖已有的，来源记为 manual）
func (r *UserGroupRepository) AddMember(groupID uuid.UUID, userID uuid.UUID) error {
	return upsertGroupMember(r.db, groupID, userID, GroupMemberSourceManual)
}

// AddMemberTx 与 AddMember 等价，但使用调用方传入的事务（tx），便于在同步事务内连同用户创建一起提交。
func (r *UserGroupRepository) AddMemberTx(tx *gorm.DB, groupID uuid.UUID, userID uuid.UUID) error {
	return upsertGroupMember(tx, groupID, userID, GroupMemberSourceManual)
}

// AddSyncMemberTx 由目录同步写入成员关系：来源标记为 sync，用户调离部门后可由同步回收。
// 若成员已存在且来源为 manual，保持不变（手工授权优先，同步不会把它降级）。
func (r *UserGroupRepository) AddSyncMemberTx(tx *gorm.DB, groupID uuid.UUID, userID uuid.UUID) error {
	return upsertGroupMember(tx, groupID, userID, GroupMemberSourceSync)
}

// upsertGroupMember 幂等写入成员关系。已存在时保留更强来源：
// manual 优先于 sync，避免同步把管理员的显式授权覆盖成"可回收"。
func upsertGroupMember(db *gorm.DB, groupID, userID uuid.UUID, source string) error {
	sql := `INSERT INTO sso_user_group_members (user_group_id, user_id, source, updated_at)
VALUES (?, ?, ?, ?)
ON CONFLICT (user_group_id, user_id) DO UPDATE SET
  source = CASE WHEN sso_user_group_members.source = 'manual' THEN 'manual' ELSE excluded.source END,
  updated_at = excluded.updated_at`
	return db.Exec(sql, groupID, userID, source, time.Now()).Error
}

func uniqUUIDs(ids []uuid.UUID) []uuid.UUID {
	if len(ids) < 2 {
		return ids
	}
	seen := make(map[uuid.UUID]struct{}, len(ids))
	out := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if id == uuid.Nil {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
