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
	"database/sql"
	"database/sql/driver"
	"errors"
	"time"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/internal/bizerr"
)

const buildUnlockTimeout = 5 * time.Second

// Execution is serialized separately from the short admission transaction. The
// pinned PostgreSQL session lock is released automatically if the process dies.
func (s *BuildSubmissionService) withSubmissionLock(ctx context.Context, imageLink string, fn func(*gorm.DB) error) error {
	if s.database().Name() != "postgres" {
		// SQLite is used only for sequential offline lifecycle tests.
		return fn(s.database().WithContext(ctx))
	}
	identity := "image-build:" + imageLink
	err := s.database().WithContext(ctx).Connection(func(db *gorm.DB) (runErr error) {
		db = db.Session(&gorm.Session{})
		var locked bool
		if err := db.Raw("SELECT pg_try_advisory_lock(hashtextextended(?, 0))", identity).Scan(&locked).Error; err != nil {
			return bizerr.Internal.DatabaseError.Wrap(errors.Join(err, discardBuildConnection(db)), "Failed to lock the image submission.")
		}
		if !locked {
			return bizerr.Conflict.ResourceAlreadyExists.New("This image build submission is already being processed.")
		}
		defer func() {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), buildUnlockTimeout)
			defer cancel()
			var unlocked bool
			err := db.WithContext(cleanup).Raw("SELECT pg_advisory_unlock(hashtextextended(?, 0))", identity).Scan(&unlocked).Error
			if err != nil || !unlocked {
				if err == nil {
					err = bizerr.Internal.DatabaseError.New("Failed to release the image submission lock.")
				}
				runErr = errors.Join(runErr, err, discardBuildConnection(db))
			}
		}()
		return fn(db)
	})
	if _, ok := bizerr.FromError(err); err != nil && !ok {
		return bizerr.Internal.DatabaseError.Wrap(err, "Failed to process the image build submission.")
	}
	return err
}

func discardBuildConnection(db *gorm.DB) error {
	conn := db.Statement.ConnPool.(*sql.Conn)
	err := conn.Raw(func(any) error { return driver.ErrBadConn })
	if errors.Is(err, driver.ErrBadConn) || errors.Is(err, sql.ErrConnDone) {
		return nil
	}
	return err
}
