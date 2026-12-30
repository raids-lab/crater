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
// Version aliases are supplied only after Harbor confirms the selected digest.
func ImportImage(
	ctx context.Context, db *gorm.DB, reader client.Reader, namespace string, image *model.Image, aliases ...string,
) error {
	ctx, cancel := context.WithTimeout(ctx, buildSubmissionTimeout)
	defer cancel()
	if err := refreshBuildRecords(ctx, db, reader, namespace, image.ImageLink); err != nil {
		return err
	}
	// Legacy Jobs may predate reservation tracking. Do not hold a SQL transaction
	// during the API request; new admissions are rechecked under the target lock.
	if err := CheckImportJobs(ctx, reader, namespace, image.UserID, image.ImageLink); err != nil {
		return err
	}
	return WithTargetTransaction(ctx, db, image.ImageLink, func(tx *gorm.DB) error {
		if len(aliases) > 0 {
			if _, err := LockHarborOwner(tx, image.UserID); err != nil {
				return err
			}
		}
		var count int64
		if err := tx.Model(&model.Kaniko{}).Where("user_id = ? AND image_link = ?", image.UserID, image.ImageLink).
			Where("status NOT IN ?", []model.BuildStatus{model.BuildJobFinished, model.BuildJobFailed, model.BuildJobCanceled}).
			Count(&count).Error; err != nil {
			return err
		}
		if count > 0 {
			return importBuildConflict()
		}
		return createImageRecord(tx, image, aliases...)
	})
}

// LockHarborOwner serializes imports through different tags and deletes within a project.
func LockHarborOwner(tx *gorm.DB, ownerID uint) (model.User, error) {
	var owner model.User
	if err := tx.Select("id", "name").Clauses(clause.Locking{Strength: "UPDATE"}).First(&owner, ownerID).Error; err != nil {
		return owner, bizerr.Internal.DatabaseError.Wrap(err, "Unable to lock the Harbor project owner.")
	}
	return owner, nil
}

func importBuildConflict() error {
	return bizerr.Conflict.ResourceAlreadyExists.New(
		"An image build for this link is still being submitted or is in progress. Wait for it to finish before importing.",
	)
}
