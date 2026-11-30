package model

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type User struct {
	ID            uuid.UUID `gorm:"type:char(36);primaryKey" json:"id"`
	Username      string    `gorm:"size:150;uniqueIndex;not null" json:"username"`
	Nickname      string    `gorm:"size:150" json:"nickname"`
	Email         *string   `gorm:"size:254;uniqueIndex" json:"email"`
	Phone         *string   `gorm:"size:20;uniqueIndex" json:"phone"`
	PasswordHash  string    `gorm:"size:256;not null" json:"-"`
	Avatar        string    `gorm:"size:512" json:"avatar"`
	Position      string    `gorm:"size:150" json:"position"`
	Gender        string    `gorm:"size:10" json:"gender"`                                         // male | female | ""
	EmployeeNo    string    `gorm:"size:64" json:"employee_no"`                                    // 员工编号
	DomainAccount string    `gorm:"size:128" json:"domain_account"`                                // AD/域账号
	UserSource    string    `gorm:"column:user_source;size:30;default:'local'" json:"user_source"` // local | platform
	// ProfileManuallyEdited 标记：管理员在后台手动编辑过该（同步）用户的登录账号。
	// 一旦为 true，目录同步（applyRemoteUser 更新分支）不再规整其 username，保留手动调整。
	// 邮箱以 sso 已存为准（同步从不覆盖已存在用户的邮箱），故无需本标记保护邮箱。
	ProfileManuallyEdited bool       `gorm:"default:false" json:"profile_manually_edited"`
	HireStatus            string     `gorm:"size:20;default:'active'" json:"hire_status"` // active | resigned
	SortOrder             int        `gorm:"default:0" json:"sort_order"`
	DepartmentID          *uuid.UUID `gorm:"type:char(36);index" json:"department_id"`
	IsActive              bool       `gorm:"default:true" json:"is_active"`
	IsStaff               bool       `gorm:"default:false" json:"is_staff"`
	IsLocked              bool       `gorm:"default:false" json:"is_locked"`
	LockUntil             *time.Time `gorm:"index" json:"lock_until"`
	LockReason            string     `gorm:"size:50" json:"lock_reason"` // "" | "manual" | "inactivity" | "login_failure" | "wecom_missing" | "source_missing"
	LastLogin             *time.Time `json:"last_login"`
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`

	Department *Department `gorm:"foreignKey:DepartmentID" json:"department,omitempty"`
	Roles      []Role      `gorm:"many2many:sso_user_roles;" json:"roles,omitempty"`
	Groups     []UserGroup `gorm:"many2many:sso_user_group_members;" json:"groups,omitempty"`
}

func (User) TableName() string { return "sso_user" }

func (u *User) BeforeCreate(tx *gorm.DB) error {
	if u.ID == uuid.Nil {
		u.ID = uuid.New()
	}
	return nil
}

type Department struct {
	ID          uuid.UUID  `gorm:"type:char(36);primaryKey" json:"id"`
	Name        string     `gorm:"size:255;not null" json:"name"`
	ParentID    *uuid.UUID `gorm:"type:char(36);index" json:"parent_id"`
	SortOrder   int        `gorm:"default:0" json:"sort_order"`
	LeaderID    *uuid.UUID `gorm:"type:char(36)" json:"leader_id"`
	Description string     `gorm:"type:text" json:"description"`
	CreatedAt   time.Time  `json:"created_at"`

	Children []*Department `gorm:"-" json:"children,omitempty"`
}

func (Department) TableName() string { return "sso_department" }

func (d *Department) BeforeCreate(tx *gorm.DB) error {
	if d.ID == uuid.Nil {
		d.ID = uuid.New()
	}
	return nil
}

type UserGroup struct {
	ID          uuid.UUID `gorm:"type:char(36);primaryKey" json:"id"`
	Name        string    `gorm:"size:255;not null" json:"name"`
	Description string    `gorm:"type:text" json:"description"`
	SortOrder   int       `gorm:"default:0" json:"sort_order"`
	CreatedAt   time.Time `json:"created_at"`

	Members []User `gorm:"many2many:sso_user_group_members;" json:"members,omitempty"`
}

// UserGroupMember 显式建模组成员关系表。
// 早期版本只用 GORM many2many，无法区分「谁是同步加的、谁是手工加的」；
// 目录同步需要按规则回收成员（调离即退出），因此必须记来源。
type UserGroupMember struct {
	UserGroupID uuid.UUID `gorm:"type:char(36);primaryKey;column:user_group_id" json:"user_group_id"`
	UserID      uuid.UUID `gorm:"type:char(36);primaryKey;column:user_id" json:"user_id"`
	// Source 成员来源：""/"manual" = 手工；"sync" = 目录同步写入。
	Source    string    `gorm:"size:20;default:''" json:"source"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (UserGroupMember) TableName() string { return "sso_user_group_members" }

func (UserGroup) TableName() string { return "sso_user_group" }

func (g *UserGroup) BeforeCreate(tx *gorm.DB) error {
	if g.ID == uuid.Nil {
		g.ID = uuid.New()
	}
	return nil
}
