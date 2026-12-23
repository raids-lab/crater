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

package imagetarget

import (
	"fmt"
	"reflect"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

const ActiveIndex = "idx_images_owner_link_active"

// EnsureActiveIndex never edits historical images or sharing relationships.
func EnsureActiveIndex(db *gorm.DB) error {
	return db.Transaction(func(tx *gorm.DB) error {
		if tx.Name() == "postgres" {
			if err := tx.Exec("LOCK TABLE images IN SHARE ROW EXCLUSIVE MODE").Error; err != nil {
				return err
			}
		}
		report, err := Inspect(tx)
		if err != nil {
			return err
		}
		if len(report.Duplicates) > 0 || len(report.Overlaps) > 0 {
			return fmt.Errorf(
				"image target preflight found %d duplicate groups and %d build/import overlaps; "+
					"run make check-image-targets before retrying; no historical data was changed",
				len(report.Duplicates), len(report.Overlaps),
			)
		}
		return tx.Exec(
			"CREATE UNIQUE INDEX IF NOT EXISTS idx_images_owner_link_active ON images (user_id, image_link) WHERE deleted_at IS NULL",
		).Error
	})
}

func DropActiveIndex(db *gorm.DB) error {
	return db.Exec("DROP INDEX IF EXISTS idx_images_owner_link_active").Error
}

// Report is read-only. IDs identify records for a separately reviewed cleanup plan.
type Report struct {
	Duplicates []DuplicateGroup `json:"duplicates"`
	Overlaps   []BuildOverlap   `json:"build_import_overlaps"`
}

type DuplicateGroup struct {
	SuggestedKeepID *uint    `json:"suggested_keep_id,omitempty" gorm:"-"`
	UserID          uint     `json:"user_id"`
	ImageLink       string   `json:"image_link"`
	Records         []Record `json:"records" gorm:"-"`
}

type Record struct {
	Size            int64                 `json:"size"`
	ID              uint                  `json:"id"`
	Source          model.ImageSourceType `json:"source"`
	BuildName       *string               `json:"build_name"`
	Description     *string               `json:"description"`
	TaskType        model.JobType         `json:"task_type"`
	Architectures   []string              `json:"architectures"`
	Tags            []string              `json:"tags"`
	IsPublic        bool                  `json:"is_public"`
	EffectivePublic bool                  `json:"effective_public"`
	SharedUsers     []uint                `json:"shared_users"`
	SharedAccounts  []uint                `json:"shared_accounts"`
}

type BuildOverlap struct {
	UserID       uint   `json:"user_id"`
	ImageLink    string `json:"image_link"`
	ImageID      uint   `json:"image_id"`
	BuildName    string `json:"build_name,omitempty"`
	SubmissionID string `json:"submission_id,omitempty"`
}

func Inspect(db *gorm.DB) (*Report, error) {
	report := &Report{Duplicates: []DuplicateGroup{}, Overlaps: []BuildOverlap{}}
	err := db.Model(&model.Image{}).Select("user_id, image_link").Group("user_id, image_link").
		Having("COUNT(*) > ?", 1).Order("user_id, image_link").Scan(&report.Duplicates).Error
	if err != nil {
		return nil, err
	}
	for i := range report.Duplicates {
		if err := inspectGroup(db, &report.Duplicates[i]); err != nil {
			return nil, err
		}
	}
	if db.Migrator().HasTable(&model.Kaniko{}) {
		err = db.Table("images AS i").Select("i.user_id, i.image_link, i.id AS image_id, k.image_pack_name AS build_name").
			Joins("JOIN kanikos AS k ON k.user_id = i.user_id AND k.image_link = i.image_link").
			Where("i.deleted_at IS NULL AND k.deleted_at IS NULL").
			Where("k.status NOT IN ?", []model.BuildStatus{model.BuildJobFinished, model.BuildJobFailed, model.BuildJobCanceled}).
			Where("k.image_pack_name <> COALESCE(i.image_pack_name, '')").Order("i.id, k.id").Scan(&report.Overlaps).Error
		if err != nil {
			return nil, err
		}
	}
	if db.Migrator().HasTable(&model.ImageBuildSubmission{}) {
		var pending []BuildOverlap
		err = db.Table("images AS i").Select("i.user_id, i.image_link, i.id AS image_id, s.job_name AS build_name, s.id AS submission_id").
			Joins("JOIN image_build_submissions AS s ON s.user_id = i.user_id AND s.image_link = i.image_link").
			Where("i.deleted_at IS NULL AND s.job_name <> COALESCE(i.image_pack_name, '')").Order("i.id, s.id").Scan(&pending).Error
		if err != nil {
			return nil, err
		}
		report.Overlaps = append(report.Overlaps, pending...)
	}
	return report, nil
}

func inspectGroup(db *gorm.DB, group *DuplicateGroup) error {
	var images []model.Image
	if err := db.Where("user_id = ? AND image_link = ?", group.UserID, group.ImageLink).Order("id").Find(&images).Error; err != nil {
		return err
	}
	for index := range images {
		image := &images[index]
		record := Record{Size: image.Size, ID: image.ID, Source: image.ImageSource,
			BuildName: image.ImagePackName, Description: image.Description,
			TaskType: image.TaskType, Architectures: image.Archs.Data(), Tags: image.Tags.Data(), IsPublic: image.IsPublic,
			EffectivePublic: image.IsPublic, SharedUsers: []uint{}, SharedAccounts: []uint{}}
		if db.Migrator().HasTable(&model.ImageUser{}) {
			if err := db.Model(&model.ImageUser{}).Where("image_id = ?", image.ID).
				Order("user_id").Pluck("user_id", &record.SharedUsers).Error; err != nil {
				return err
			}
		}
		if db.Migrator().HasTable(&model.ImageAccount{}) {
			if err := db.Model(&model.ImageAccount{}).Where("image_id = ?", image.ID).
				Order("account_id").Pluck("account_id", &record.SharedAccounts).Error; err != nil {
				return err
			}
		}
		for _, id := range record.SharedAccounts {
			if id == model.DefaultAccountID {
				record.EffectivePublic = true
			}
		}
		group.Records = append(group.Records, record)
	}
	if equivalentImports(group.Records) {
		id := group.Records[0].ID
		group.SuggestedKeepID = &id
	}
	return nil
}

// A suggestion is intentionally limited to identical imported records. It never
// edits rows, copies grants, or chooses metadata for a conflicting group.
func equivalentImports(records []Record) bool {
	if len(records) < 2 {
		return false
	}
	first := records[0]
	first.ID = 0
	for index := range records {
		record := records[index]
		if record.Source != model.ImageUploadType || (record.BuildName != nil && *record.BuildName != "") {
			return false
		}
		record.ID = 0
		if !reflect.DeepEqual(first, record) {
			return false
		}
	}
	return true
}
