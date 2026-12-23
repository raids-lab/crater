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
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
)

// ImportImage coordinates the current owner's imports with durable build admission.
func ImportImage(ctx context.Context, db *gorm.DB, reader client.Reader, namespace string, image *model.Image) error {
	ctx, cancel := context.WithTimeout(ctx, buildSubmissionTimeout)
	defer cancel()
	// Legacy Jobs may predate reservation tracking. Do not hold a SQL transaction
	// during the API request; new admissions are rechecked under the target lock.
	if err := CheckImportJobs(ctx, reader, namespace, image.UserID, image.ImageLink); err != nil {
		return err
	}
	return WithTargetTransaction(ctx, db, image.ImageLink, func(tx *gorm.DB) error {
		var existing model.Image
		err := tx.Where("user_id = ? AND image_link = ?", image.UserID, image.ImageLink).First(&existing).Error
		if err == nil {
			return imageAlreadyExists(image.ImageLink)
		}
		if !isMissing(err) {
			return err
		}
		var count int64
		if err := tx.Model(&model.ImageBuildSubmission{}).
			Where("user_id = ? AND image_link = ?", image.UserID, image.ImageLink).Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return importBuildConflict()
		}
		if err := tx.Model(&model.Kaniko{}).Where("user_id = ? AND image_link = ?", image.UserID, image.ImageLink).
			Where("status NOT IN ?", []model.BuildStatus{model.BuildJobFinished, model.BuildJobFailed, model.BuildJobCanceled}).
			Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return importBuildConflict()
		}
		// Target only the active-link constraint. Other constraint failures remain errors.
		result := tx.Omit(clause.Associations).Clauses(clause.OnConflict{
			Columns:     []clause.Column{{Name: "user_id"}, {Name: "image_link"}},
			TargetWhere: clause.Where{Exprs: []clause.Expression{clause.Expr{SQL: "deleted_at IS NULL"}}},
			DoNothing:   true,
		}).Create(image)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 0 {
			return imageAlreadyExists(image.ImageLink)
		}
		return nil
	})
}

func importBuildConflict() error {
	return bizerr.Conflict.ResourceAlreadyExists.New(
		"An image build for this link is still being submitted or is in progress. Wait for it to finish before importing.",
	)
}
