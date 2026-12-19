package model

import (
	"time"

	"gorm.io/datatypes"
	corev1 "k8s.io/api/core/v1"
)

// ServingUsage is a durable billing checkpoint for one native inference Pod.
// PodUID separates replacements; DeploymentID separates reused service names.
type ServingUsage struct {
	PodUID              string                                  `gorm:"primaryKey;type:varchar(128)"`
	DeploymentID        string                                  `gorm:"type:varchar(128);not null;index"`
	Namespace           string                                  `gorm:"type:varchar(63);not null"`
	ServiceName         string                                  `gorm:"type:varchar(63);not null"`
	UserID              uint                                    `gorm:"not null;index"`
	AccountID           uint                                    `gorm:"not null;index"`
	Resources           datatypes.JSONType[corev1.ResourceList] `gorm:"not null"`
	StartedAt           time.Time
	ObservedUntil       time.Time
	EndedAt             *time.Time
	LastSettledAt       *time.Time
	SettlementBlockedAt *time.Time
	BilledPointsTotal   int64  `gorm:"not null;default:0"`
	BillingFraction     string `gorm:"type:text;not null;default:''"`
	UpdatedAt           time.Time
}

// ServingPriceChange keeps the rates on either side of a price update for delayed Pod observations.
type ServingPriceChange struct {
	ID            uint      `gorm:"primaryKey"`
	ResourceName  string    `gorm:"not null;index:idx_serving_price_time,priority:1"`
	EffectiveAt   time.Time `gorm:"not null;index:idx_serving_price_time,priority:2"`
	PreviousPrice int64     `gorm:"not null"`
	UnitPrice     int64     `gorm:"not null"`
}

// ServingBillingChange preserves enablement on both sides of an effective billing change.
type ServingBillingChange struct {
	ID              uint      `gorm:"primaryKey"`
	EffectiveAt     time.Time `gorm:"not null;index"`
	PreviousEnabled bool      `gorm:"not null"`
	Enabled         bool      `gorm:"not null"`
}
