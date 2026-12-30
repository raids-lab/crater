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

package image

import (
	"context"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
)

// PublishBuild preserves user deletion and never replaces another image's metadata or ACL.
func PublishBuild(ctx context.Context, db *gorm.DB, build *model.Kaniko) error {
	return WithTargetTransaction(ctx, db, build.ImageLink, func(tx *gorm.DB) error {
		if build.ID != 0 {
			var current model.Kaniko
			if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).First(&current, build.ID).Error; err != nil {
				return err
			}
			if current.Status == model.BuildJobCanceled {
				return nil
			}
			// Commit the digest and finished status together with the registration.
			if current.Status != model.BuildJobFinished {
				if err := tx.Model(&current).Updates(map[string]any{
					"size": build.Size, "status": model.BuildJobFinished, "published_digest": build.PublishedDigest,
				}).Error; err != nil {
					return err
				}
			}
		}
		var existing model.Image
		err := tx.Unscoped().Where("image_pack_name = ?", build.ImagePackName).First(&existing).Error
		if err == nil {
			if existing.UserID != build.UserID || existing.ImageLink != build.ImageLink {
				return bizerr.Conflict.ResourceAlreadyExists.New("The build name is associated with another image.")
			}
			// A soft-deleted image proves publication happened and must not be resurrected.
			return nil
		}
		if !isMissing(err) {
			return err
		}
		taskType := model.JobTypeCustom
		if build.BuildSource == model.Snapshot {
			taskType = model.JobTypeJupyter
		}
		image := model.Image{UserID: build.UserID, ImageLink: build.ImageLink, ImagePackName: &build.ImagePackName,
			Description: build.Description, TaskType: taskType, ImageSource: model.ImageCreateType,
			Size: build.Size, Tags: build.Tags, Archs: build.Archs}
		return createImageRecord(tx, &image)
	})
}
