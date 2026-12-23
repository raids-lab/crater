// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package model

import (
	"time"

	"gorm.io/datatypes"
)

const (
	ImageBuildPrepared   = "Prepared"
	ImageBuildSubmitting = "Submitting"
)

// ImageBuildSubmission reserves a target until the Job has a durable Kaniko record.
// Rows are physically deleted on handoff or a confirmed pre-submission failure.
type ImageBuildSubmission struct {
	ID        string         `gorm:"type:varchar(36);primaryKey"`
	ImageLink string         `gorm:"type:varchar(512);not null;uniqueIndex"`
	UserID    uint           `gorm:"not null"`
	Namespace string         `gorm:"type:varchar(128);not null"`
	JobName   string         `gorm:"type:varchar(128);not null"`
	State     string         `gorm:"type:varchar(16);not null"`
	Payload   datatypes.JSON `gorm:"not null"`
	CreatedAt time.Time
	UpdatedAt time.Time
}
