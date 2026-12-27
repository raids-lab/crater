//go:build agent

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

package main

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

func TestAgentRunActionMigrationAndRollback(t *testing.T) {
	for _, fresh := range []bool{false, true} {
		t.Run(map[bool]string{false: "upgrade", true: "fresh"}[fresh], func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			if fresh {
				err = db.AutoMigrate(&model.AgentRun{})
			} else {
				err = db.Exec(`CREATE TABLE agent_runs (id text primary key, status text)`).Error
			}
			if err != nil {
				t.Fatal(err)
			}
			migration := agentRunActionMigration()
			for attempt := 0; attempt < 2; attempt++ {
				if err := migration.Migrate(db); err != nil {
					t.Fatal(err)
				}
			}
			for _, field := range []string{"TriggerToolCallID", "AccountID", "Context"} {
				if !db.Migrator().HasColumn(&model.AgentRun{}, field) {
					t.Fatalf("missing %s", field)
				}
			}
			for attempt := 0; attempt < 2; attempt++ {
				if err := migration.Rollback(db); err != nil {
					t.Fatal(err)
				}
			}
			for _, field := range []string{"TriggerToolCallID", "AccountID", "Context"} {
				if db.Migrator().HasColumn(&model.AgentRun{}, field) {
					t.Fatalf("rollback retained %s", field)
				}
			}
		})
	}
}
