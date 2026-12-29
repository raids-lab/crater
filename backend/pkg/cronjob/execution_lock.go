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

package cronjob

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
)

const patrolLockNamespace = ":crater:patrol"

var errExecutionRunning = errors.New("cron job is already running")

// withExecutionLock keeps one connection and transaction until run has finished,
// including result persistence. Canceling the business context must not release
// the guard while an uncooperative callback is still running.
func withExecutionLock(ctx context.Context, db *gorm.DB, namespace string, id uint, run func() error) error {
	return db.WithContext(ctx).Connection(func(conn *gorm.DB) error {
		return conn.WithContext(context.WithoutCancel(ctx)).Transaction(func(tx *gorm.DB) error {
			var acquired bool
			err := tx.WithContext(ctx).Raw(
				"SELECT pg_try_advisory_xact_lock(hashtext(current_schema()::text || ?), CAST(? AS integer))",
				namespace, id).Scan(&acquired).Error
			if err != nil {
				return fmt.Errorf("acquire cron job execution lock: %w", err)
			}
			if !acquired {
				return errExecutionRunning
			}
			return run()
		})
	})
}
