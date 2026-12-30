package model

import (
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
)

const (
	InvalidUserID      = 0
	ImageQuotaInfinity = -1
)

// UserAttributeForScan is used for scan.
// For example:
//
//	var attributes []model.UserAttributeForScan
//	if err := u.WithContext(c).Select(u.Attributes).Scan(&attributes); err != nil {
//		return err
//	}
type UserAttributeForScan struct {
	Attributes datatypes.JSONType[UserAttribute]
}

// Optional fields for user
type UserAttribute struct {
	ID uint `json:"id,omitempty"` // ID

	Name     string `json:"name,omitempty"`     // 账号
	Nickname string `json:"nickname,omitempty"` // 昵称，如果没有指定，则与账号相同

	EmployeeNumber *string `json:"employeeNumber,omitempty"`
	Email          *string `json:"email,omitempty"`     // 邮箱
	Identity       *string `json:"identity,omitempty"`  // 身份或职务（与权限角色无关）
	Teacher        *string `json:"teacher,omitempty"`   // 老师
	Group          *string `json:"group,omitempty"`     // 课题组
	ExpiredAt      *string `json:"expiredAt,omitempty"` // 过期时间

	Phone  *string `json:"phone,omitempty"`  // 电话
	Avatar *string `json:"avatar,omitempty"` // 头像

	// UID and GID are used for Filesystem
	UID *string `json:"uid,omitempty"` // UID
	GID *string `json:"gid,omitempty"` // GID
}

// UserBanRestrictions describes which capabilities are blocked for one banned user.
type UserBanRestrictions struct {
	PlatformAccess  bool `json:"platformAccess"`
	JobSubmission   bool `json:"jobSubmission"`
	ImageBuild      bool `json:"imageBuild"`
	ModelDownload   bool `json:"modelDownload"`
	DatasetDownload bool `json:"datasetDownload"`
}

func (r UserBanRestrictions) Any() bool {
	return r.PlatformAccess || r.JobSubmission || r.ImageBuild || r.ModelDownload || r.DatasetDownload
}

// User is the basic entity of the system
type User struct {
	gorm.Model
	ContainerSysAdminEnabled bool `gorm:"not null;default:false;comment:Container SYS_ADMIN grant"`

	Name           string  `gorm:"uniqueIndex;type:varchar(64);not null;comment:用户名"`
	Nickname       string  `gorm:"type:varchar(64);comment:昵称"`
	EmployeeNumber *string `gorm:"index;type:varchar(64);comment:学工号" json:"-"`
	// The original, case-sensitive CAS identity is independent of the platform username.
	CASLoginName        *string                                 `gorm:"uniqueIndex;type:text" json:"-"`
	Password            *string                                 `gorm:"type:varchar(256);comment:密码"`
	Role                Role                                    `gorm:"index:role;not null;comment:用户在平台的角色 (guest, user, admin)"`
	Status              Status                                  `gorm:"index:status;not null;comment:用户状态 (pending, active, inactive)"`
	Space               string                                  `gorm:"uniqueIndex;type:varchar(256);not null;comment:用户空间绝对路径"`
	ImageQuota          int64                                   `gorm:"type:bigint;default:-1;comment:用户在镜像仓库的配额"`
	SpaceQuota          int64                                   `gorm:"type:bigint;default:-1;comment:User storage quota in bytes"`
	ExtraBalance        int64                                   `gorm:"type:bigint;not null;default:0;comment:用户额外点数余额(内部微点, 充值/奖励)"`
	LastLoginAt         *time.Time                              `gorm:"comment:最后一次成功登录时间"`
	LastEmailVerifiedAt *time.Time                              `gorm:"comment:最后一次邮箱验证时间"`
	BannedTimestamp     *time.Time                              `gorm:"index;comment:用户封禁截止时间，晚于当前时间表示封禁中"`
	BanRestrictions     datatypes.JSONType[UserBanRestrictions] `gorm:"type:jsonb;not null;default:'{}';comment:最近一次封禁配置的限制内容，仅在封禁截止时间有效时生效"`

	Attributes   datatypes.JSONType[UserAttribute] `gorm:"comment:用户的额外属性 (昵称、邮箱、电话、头像等)"`
	UserAccounts []UserAccount
	UserDatasets []UserDataset
}

type UserInfo struct {
	Username string `json:"username"`
	Nickname string `json:"nickname"`
}
