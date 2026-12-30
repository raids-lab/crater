// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package model

import "time"

// DeviceLogin is shared by API replicas. It never contains a reusable session token.
type DeviceLogin struct {
	DeviceHash string    `gorm:"primaryKey;size:64"`
	CodeHash   string    `gorm:"uniqueIndex;size:64"`
	ExpiresAt  time.Time `gorm:"index;not null"`
	UserID     uint
	Denied     bool
}
