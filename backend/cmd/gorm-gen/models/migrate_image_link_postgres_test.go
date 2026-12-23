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
	"strings"
	"testing"
)

func TestImageLinkMigrationPostgres(t *testing.T) {
	db, _ := openMigrationPostgresDB(t)
	if err := db.Exec("CREATE TABLE images (image_link varchar(128) NOT NULL)").Error; err != nil {
		t.Fatal(err)
	}
	const insert = "INSERT INTO images (image_link) VALUES (?)"
	const old = "team/notebook:v1"
	if err := db.Exec(insert, old).Error; err != nil {
		t.Fatal(err)
	}
	digest := "registry.example/team/" + strings.Repeat("a", 64) + "@sha256:" + strings.Repeat("b", 64)
	if err := db.Exec(insert, digest).Error; err == nil {
		t.Fatal("expected the legacy column to reject a long digest")
	}
	m := imageLinkLengthMigration()
	if err := m.Migrate(db); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{digest, strings.Repeat("a", 512)} {
		if err := db.Exec(insert, link).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := m.Rollback(db); err != nil {
		t.Fatal(err)
	}
	for _, link := range []string{old, digest} {
		var got string
		if err := db.Raw("SELECT image_link FROM images WHERE image_link = ?", link).Row().Scan(&got); err != nil || got != link {
			t.Fatalf("lost %q after migration and rollback: %v", link, err)
		}
	}
	if err := db.Exec("ALTER TABLE images ALTER COLUMN image_link TYPE text").Error; err != nil {
		t.Fatal(err)
	}
	if err := m.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := db.Exec(insert, strings.Repeat("x", 513)).Error; err != nil {
		t.Fatalf("migration narrowed an existing text column: %v", err)
	}
}
