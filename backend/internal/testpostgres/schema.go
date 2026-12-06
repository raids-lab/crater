// Package testpostgres provides isolated schemas on the backend's opt-in test database.
package testpostgres

import (
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
)

// Open creates a schema on CRATER_TEST_POSTGRES_DSN and removes it after the test.
func Open(t *testing.T, models ...any) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("CRATER_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("CRATER_TEST_POSTGRES_DSN is required for the PostgreSQL cleanup regression")
	}
	parent, err := gorm.Open(postgres.Open(dsn), &gorm.Config{})
	if err != nil {
		t.Fatalf("connect to the test database: %v", err)
	}
	parentPool, err := parent.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := parentPool.Close(); err != nil {
			t.Error(err)
		}
	})
	schema := "cleanup_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	// The identifier is constructed from a UUID and contains only ASCII letters, digits and underscore.
	if err := parent.Exec("CREATE SCHEMA " + schema).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := parent.Exec("DROP SCHEMA " + schema + " CASCADE").Error; err != nil {
			t.Error(err)
		}
	})
	conf, err := pgx.ParseConfig(dsn)
	if err != nil {
		t.Fatal(err)
	}
	conf.RuntimeParams["search_path"] = schema
	pool := stdlib.OpenDB(*conf)
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	})
	db, err := gorm.Open(postgres.New(postgres.Config{Conn: pool}), &gorm.Config{IgnoreRelationshipsWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	return db
}
