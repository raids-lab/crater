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
	"errors"
	"fmt"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
)

// WithTargetTransaction serializes admission and publication, never external calls.
func WithTargetTransaction(ctx context.Context, db *gorm.DB, link string, fn func(*gorm.DB) error) error {
	ctx, cancel := context.WithTimeout(ctx, buildSubmissionTimeout)
	defer cancel()
	err := db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if tx.Name() == "postgres" {
			if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", "image-target:"+link).Error; err != nil {
				return err
			}
		}
		return fn(tx)
	})
	if err != nil {
		if _, ok := bizerr.FromError(err); !ok {
			return bizerr.Internal.DatabaseError.Wrap(err, "Failed to coordinate the image target.")
		}
	}
	return err
}

func imageAlreadyExists(link string) error {
	return bizerr.Conflict.ResourceAlreadyExists.New(fmt.Sprintf(
		"Image %q already exists in your images. Edit the existing entry to update its information.", link,
	))
}

func isMissing(err error) bool { return errors.Is(err, gorm.ErrRecordNotFound) }

// createImageRecord runs inside the caller's target transaction. Historical rows
// remain untouched; every new image writer must use the same transaction lock.
func createImageRecord(tx *gorm.DB, image *model.Image, aliases ...string) error {
	links := append([]string{image.ImageLink}, aliases...)
	var count int64
	if err := tx.Model(&model.Image{}).Where("user_id = ? AND image_link IN ?", image.UserID, links).Count(&count).Error; err != nil {
		return err
	}
	if count > 0 {
		return imageAlreadyExists(image.ImageLink)
	}
	return tx.Omit(clause.Associations).Create(image).Error
}
