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

package pagination

import (
	"database/sql"

	"gorm.io/gorm"
)

// WithListSnapshot gives all statements in one explicit page a common read view.
func WithListSnapshot(db *gorm.DB, paginated bool, read func(*gorm.DB) error) error {
	if !paginated {
		return read(db)
	}
	return db.Transaction(read, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
}

type pageQuery[T, Q any] interface {
	Session(*gorm.Session) Q
	ReplaceDB(*gorm.DB)
	UnderlyingDB() *gorm.DB
	Find() ([]*T, error)
	FindByPage(int, int) ([]*T, int64, error)
}

// FindPage preserves the generated DAO's filters, preloads, and short-page count
// optimization. A negative limit requests the complete legacy list without COUNT.
func FindPage[T any, Q pageQuery[T, Q]](scoped Q, offset, limit int) (rows []*T, total int64, err error) {
	if limit < 0 {
		rows, err := scoped.Find()
		return rows, 0, err
	}
	err = WithListSnapshot(scoped.UnderlyingDB(), true, func(tx *gorm.DB) error {
		// Rebind a private DAO copy so other users of the query keep their connection.
		reader := scoped.Session(&gorm.Session{})
		reader.ReplaceDB(tx)
		var readErr error
		rows, total, readErr = reader.FindByPage(offset, limit)
		return readErr
	})
	return rows, total, err
}
