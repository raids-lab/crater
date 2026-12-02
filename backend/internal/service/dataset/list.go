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

package dataset

import (
	"context"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/pagination"
	"github.com/raids-lab/crater/internal/util"
)

// ListOptions contains the already validated filters for an accessible dataset query.
// Scope must be a permission-scoped *gorm.DB over the Dataset model. It keeps the
// access filtering as a database subquery instead of materializing every accessible
// ID into a potentially large IN list.
type ListOptions struct {
	Scope  *gorm.DB
	Offset int
	Limit  int
	Search string
	Owner  string
	Sort   string
	Type   model.DataType
	UserID uint
	// A historical array needs all visible duplicates in update order so its
	// response can retain the first position while returning the lowest ID.
	LegacyOrder bool
}

// ScopeForList retains duplicates only for a complete list in historical order.
// Pages count canonical resources, and explicit filters and sorts act on them.
func ScopeForList(scope *gorm.DB, limit int, legacyOrder bool) *gorm.DB {
	if limit < 0 && legacyOrder {
		return scope
	}
	return CanonicalListScope(scope)
}

// List reads permission-scoped resources. Display filters and pagination use
// canonical rows. Legacy ordering passes the visible duplicates to the response.
// Sort expressions are selected by the handler's whitelist and always include ID
// as a tie-breaker so adjacent pages remain stable when timestamps are equal.
func List(ctx context.Context, options *ListOptions) ([]*model.Dataset, int64, error) {
	if options == nil || options.Scope == nil {
		return nil, 0, bizerr.Internal.ServiceError.New("dataset list requires a permission scope")
	}

	datasetsQuery := ScopeForList(options.Scope.WithContext(ctx), options.Limit, options.LegacyOrder)

	if options.Type != "" {
		datasetsQuery = datasetsQuery.Where("type = ?", options.Type)
	}

	if options.Search != "" {
		pattern := util.ContainsPattern(options.Search)
		datasetsQuery = datasetsQuery.Where(
			"(LOWER(name) LIKE ? ESCAPE '\\' OR LOWER(describe) LIKE ? ESCAPE '\\')",
			pattern,
			pattern,
		)
	}

	switch options.Owner {
	case "mine":
		datasetsQuery = datasetsQuery.Where("user_id = ?", options.UserID)
	case "others":
		datasetsQuery = datasetsQuery.Where("user_id <> ?", options.UserID)
	}

	switch options.Sort {
	case "createdAt":
		datasetsQuery = datasetsQuery.Order("created_at ASC, id ASC")
	case "updatedAt":
		datasetsQuery = datasetsQuery.Order("updated_at ASC, id ASC")
	case "mountCount":
		datasetsQuery = datasetsQuery.Order("mount_count ASC, id ASC")
	case "-updatedAt":
		datasetsQuery = datasetsQuery.Order("updated_at DESC, id DESC")
	case "-mountCount":
		datasetsQuery = datasetsQuery.Order("mount_count DESC, id DESC")
	default:
		datasetsQuery = datasetsQuery.Order("created_at DESC, id DESC")
	}

	var total int64
	items := make([]*model.Dataset, 0)
	err := pagination.WithListSnapshot(datasetsQuery, options.Limit >= 0, func(db *gorm.DB) error {
		if options.Limit >= 0 {
			if err := db.Count(&total).Error; err != nil {
				return err
			}
		}
		return db.Preload("User").Offset(options.Offset).Limit(options.Limit).Find(&items).Error
	})
	if err != nil {
		return nil, 0, err
	}
	return items, total, nil
}
