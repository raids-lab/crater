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

//go:build postgres

package image

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"gorm.io/gorm/logger"
	batchv1 "k8s.io/api/batch/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

func postgresBuildTestDBs(t *testing.T) (*gorm.DB, *gorm.DB) {
	t.Helper()
	dsn := os.Getenv("CRATER_TEST_POSTGRES_DSN")
	if dsn == "" {
		t.Skip("CRATER_TEST_POSTGRES_DSN is required")
	}
	admin, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	namespace := "image_build_" + uuid.NewString()[:8]
	if err := admin.Exec("CREATE SCHEMA ?", clause.Table{Name: namespace}).Error; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := admin.Exec("DROP SCHEMA ? CASCADE", clause.Table{Name: namespace}).Error; err != nil {
			t.Error(err)
		}
		conn, _ := admin.DB()
		_ = conn.Close()
	})
	open := func() *gorm.DB {
		cfg, err := pgx.ParseConfig(dsn)
		if err != nil {
			t.Fatal(err)
		}
		cfg.RuntimeParams["search_path"] = namespace
		sqlDB := stdlib.OpenDB(*cfg)
		sqlDB.SetMaxOpenConns(5)
		db, err := gorm.Open(postgres.New(postgres.Config{Conn: sqlDB}), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	first, second := open(), open()
	prepareBuildTestDB(t, first)
	sqlDB, _ := second.DB()
	t.Cleanup(func() { _ = sqlDB.Close() })
	return first, second
}

type buildPinnedRegistry struct {
	imageregistry.ImageRegistryInterface
}

func (*buildPinnedRegistry) CheckOrCreateProjectForUser(context.Context, string) error {
	return bizerr.Internal.ServiceError.New("The submission did not pass its pinned database connection.")
}

func (*buildPinnedRegistry) CheckOrCreateProjectForUserWithDB(ctx context.Context, db *gorm.DB, _ string) error {
	return db.WithContext(ctx).Exec("SELECT 1").Error
}

func TestImageBuildPostgresReusesPinnedConnection(t *testing.T) {
	db, _ := postgresBuildTestDBs(t)
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	kube := buildTestClient(t, &interceptor.Funcs{})
	service := NewBuildSubmissionService(db, kube, kube, &buildPinnedRegistry{})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	job, cm := buildTestObjects("single-connection", "registry.example/alice/image:v1")
	if err := service.Submit(ctx, 1, "alice", job.Annotations[BuildLinkAnnotation], job, cm); err != nil {
		t.Fatal(err)
	}
	requireBuildReservations(t, db, 1)
}

func TestImageBuildPostgresConcurrentSubmissions(t *testing.T) {
	first, second := postgresBuildTestDBs(t)
	kube := buildTestClient(t, &interceptor.Funcs{})
	registry := &buildTestRegistry{entered: make(chan struct{}), proceed: make(chan struct{})}
	a := NewBuildSubmissionService(first, kube, kube, registry)
	b := NewBuildSubmissionService(second, kube, kube, registry)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	link := "registry.example/alice/shared:v1"
	job, cm := buildTestObjects("dockerfile-attempt", link)
	result := make(chan error, 1)
	done := make(chan struct{})
	go func() { defer close(done); result <- a.Submit(ctx, 1, "alice", link, job, cm) }()
	var release sync.Once
	defer func() { release.Do(func() { close(registry.proceed) }); <-done }()
	select {
	case <-registry.entered:
	case <-ctx.Done():
		t.Fatal("first submission did not reach Harbor")
	}
	duplicate, duplicateCM := buildTestObjects("envd-attempt", link)
	err := b.Submit(ctx, 1, "alice", link, duplicate, duplicateCM)
	business, ok := bizerr.FromError(err)
	if !ok || business.Code != bizerr.Conflict.ResourceAlreadyExists {
		t.Fatalf("expected 40901, got %v", err)
	}
	// A distinct target must progress while the first target is deliberately blocked.
	independent, independentCM := buildTestObjects("independent-attempt", link+"-other")
	if err := b.Submit(ctx, 1, "alice", link+"-other", independent, independentCM); err != nil {
		t.Fatal(err)
	}
	// Another recovery worker cannot execute the first attempt while its session lock is held.
	if err := b.Recover(ctx); err != nil {
		t.Fatal(err)
	}
	release.Do(func() { close(registry.proceed) })
	if err := <-result; err != nil {
		t.Fatal(err)
	}
	var jobs batchv1.JobList
	if err := kube.List(ctx, &jobs); err != nil {
		t.Fatal(err)
	}
	matches := 0
	for _, job := range jobs.Items {
		if job.Annotations[BuildLinkAnnotation] == link {
			matches++
		}
	}
	if len(jobs.Items) != 2 || matches != 1 {
		t.Fatalf("jobs=%d, shared target jobs=%d", len(jobs.Items), matches)
	}
	requireBuildReservations(t, first, 2)
}

func TestImageBuildPostgresReservationRollback(t *testing.T) {
	first, second := postgresBuildTestDBs(t)
	kube := buildTestClient(t, &interceptor.Funcs{})
	service := NewBuildSubmissionService(first, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("first-attempt", "registry.example/alice/image:v1")
	// Fail after inserting the reservation; the transaction must not leave its unique key occupied.
	if err := first.Migrator().DropTable("images"); err != nil {
		t.Fatal(err)
	}
	err := service.Submit(context.Background(), 1, "alice", job.Annotations[BuildLinkAnnotation], job, cm)
	if err == nil {
		t.Fatal("expected a failed conflict query")
	}
	requireBuildReservations(t, second, 0)
}
