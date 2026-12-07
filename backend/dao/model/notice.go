package model

import "gorm.io/gorm"

// Notice 面向用户端展示的运维通知。
type Notice struct {
	gorm.Model

	Title   string `gorm:"type:varchar(200);not null;comment:通知标题"`
	Content string `gorm:"type:text;not null;comment:通知正文"`
	Active  bool   `gorm:"not null;default:true;index;comment:是否生效中"`
}

// TableName 指定表名
func (Notice) TableName() string {
	return "notices"
}
