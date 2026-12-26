package model

import (
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
)

// NoticeSeverity describes how prominently a notice should be displayed.
type NoticeSeverity string

const (
	NoticeSeverityNormal    NoticeSeverity = "normal"
	NoticeSeverityImportant NoticeSeverity = "important"
	NoticeSeverityUrgent    NoticeSeverity = "urgent"
)

// NoticeAudience controls who can see a notice.
type NoticeAudience string

const (
	NoticeAudiencePlatform NoticeAudience = "platform"
	NoticeAudienceUser     NoticeAudience = "user"
)

// NoticeSource records whether an administrator or a system event created a notice.
type NoticeSource string

const (
	NoticeSourceAdmin  NoticeSource = "admin"
	NoticeSourceSystem NoticeSource = "system"
)

const (
	NoticeRelatedTypeJob           = "job"
	NoticeRelatedTypeApprovalOrder = "approval_order"
)

// Notice is one platform announcement or one personal notification.
// Platform announcements are stored once; personal notifications have a recipient.
type Notice struct {
	gorm.Model

	Title          string         `gorm:"type:varchar(200);not null;comment:通知标题"`
	Content        string         `gorm:"type:text;not null;comment:通知正文 fallback/管理员原文"`
	Category       string         `gorm:"type:varchar(64);comment:管理员填写的类别，仅用于展示"`
	Severity       NoticeSeverity `gorm:"type:varchar(16);not null;default:normal;index;comment:重要程度"`
	Audience       NoticeAudience `gorm:"type:varchar(16);not null;default:platform;index:idx_notices_audience_user,priority:1;comment:接收范围"`
	UserID         *uint          `gorm:"index:idx_notices_audience_user,priority:2;comment:指定接收用户"`
	Recipient      *User          `gorm:"foreignKey:UserID;references:ID"`
	Source         NoticeSource   `gorm:"type:varchar(16);not null;default:admin;index;comment:通知来源"`
	SourceKey      *string        `gorm:"type:varchar(200);uniqueIndex:idx_notices_source_key;comment:系统通知幂等键"`
	TemplateKey    string         `gorm:"type:varchar(128);comment:系统通知四语模板 key"`
	TemplateParams datatypes.JSON `gorm:"comment:系统通知模板参数"`
	RelatedType    *string        `gorm:"type:varchar(32);comment:关联对象类型"`
	RelatedID      *string        `gorm:"type:varchar(128);comment:关联对象 ID"`
	CreatedBy      string         `gorm:"type:varchar(64);comment:发布者用户名或 system"`
	Active         bool           `gorm:"not null;default:true;index;comment:是否生效中"`
}

// TableName specifies the table name.
func (Notice) TableName() string {
	return "notices"
}

// NoticeRead is the server-side read state for one personal notification.
type NoticeRead struct {
	ID       uint      `gorm:"primaryKey"`
	NoticeID uint      `gorm:"not null;uniqueIndex:idx_notice_read_user,priority:1"`
	UserID   uint      `gorm:"not null;uniqueIndex:idx_notice_read_user,priority:2"`
	ReadAt   time.Time `gorm:"not null"`
}

// TableName specifies the table name.
func (NoticeRead) TableName() string {
	return "notice_reads"
}
