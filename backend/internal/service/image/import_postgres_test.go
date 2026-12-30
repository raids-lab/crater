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
	"fmt"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"
	batchv1 "k8s.io/api/batch/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/raids-lab/crater/dao/model"
)

func targetRace(t *testing.T, actions ...func(context.Context) error) []error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	start := make(chan struct{})
	results := make([]error, len(actions))
	var wg sync.WaitGroup
	for i, action := range actions {
		wg.Add(1)
		go func(i int, action func(context.Context) error) { defer wg.Done(); <-start; results[i] = action(ctx) }(i, action)
	}
	close(start)
	wg.Wait()
	return results
}

func requireOneTargetWinner(t *testing.T, results []error) {
	t.Helper()
	winners := 0
	for _, err := range results {
		if err == nil {
			winners++
		} else {
			requireTargetConflict(t, err)
		}
	}
	if winners != 1 {
		t.Fatalf("want one successful operation, got %d: %v", winners, results)
	}
}

func TestImageTargetPostgresConcurrentHarborAliases(t *testing.T) {
	first, second := postgresBuildTestDBs(t)
	targetTestUsers(t, first)
	const tag = "harbor.example/user-alice/demo:v1"
	const alias = "harbor.example/user-alice/demo:latest"
	results := targetRace(t,
		func(ctx context.Context) error {
			return ImportImage(ctx, first, nil, "builds", targetImport(1, tag), alias)
		},
		func(ctx context.Context) error {
			return ImportImage(ctx, second, nil, "builds", targetImport(1, alias), tag)
		},
	)
	requireOneTargetWinner(t, results)
	var count int64
	requireBuildNoError(t, first.Model(&model.Image{}).Count(&count).Error)
	if count != 1 {
		t.Fatalf("concurrent Harbor imports registered %d records, want 1", count)
	}
}

func TestImageTargetPostgresConcurrentImports(t *testing.T) {
	for _, sameOwner := range []bool{true, false} {
		t.Run(fmt.Sprint(sameOwner), func(t *testing.T) {
			first, second := postgresBuildTestDBs(t)
			targetTestUsers(t, first)
			owner := uint(1)
			if !sameOwner {
				owner = 2
			}
			const link = "registry.example/shared/import:v1"
			results := targetRace(t,
				func(ctx context.Context) error { return ImportImage(ctx, first, nil, "builds", targetImport(1, link)) },
				func(ctx context.Context) error {
					return ImportImage(ctx, second, nil, "builds", targetImport(owner, link))
				},
			)
			expected := int64(2)
			if sameOwner {
				requireOneTargetWinner(t, results)
				expected = 1
			} else {
				for _, err := range results {
					requireBuildNoError(t, err)
				}
			}
			var count int64
			requireBuildNoError(t, first.Model(&model.Image{}).Count(&count).Error)
			if count != expected {
				t.Fatalf("active image count = %d, want %d", count, expected)
			}
		})
	}
}

func TestImageTargetPostgresImportAgainstBuild(t *testing.T) {
	first, second := postgresBuildTestDBs(t)
	targetTestUsers(t, first)
	kube := buildTestClient(t, &interceptor.Funcs{})
	service := NewBuildSubmissionService(second, kube, kube, &buildTestRegistry{})
	for attempt := 0; attempt < 6; attempt++ {
		link := fmt.Sprintf("registry.example/alice/race-%d:v1", attempt)
		job, cm := buildTestObjects(fmt.Sprintf("race-%d", attempt), link)
		results := targetRace(t,
			func(ctx context.Context) error { return ImportImage(ctx, first, nil, "builds", targetImport(1, link)) },
			func(ctx context.Context) error { return service.Submit(ctx, 1, "alice", link, job, cm) },
		)
		requireOneTargetWinner(t, results)
		var images, builds int64
		requireBuildNoError(t, first.Model(&model.Image{}).Where("image_link = ?", link).Count(&images).Error)
		requireBuildNoError(t, first.Model(&model.Kaniko{}).Where("image_link = ?", link).Count(&builds).Error)
		if images+builds != 1 {
			t.Fatal("build/import race left overlapping durable targets")
		}
	}
}

func TestImageTargetPostgresConcurrentPublication(t *testing.T) {
	for _, scenario := range []string{"two builds", "build replay", "build and import"} {
		t.Run(scenario, func(t *testing.T) {
			first, second := postgresBuildTestDBs(t)
			targetTestUsers(t, first)
			const link = "registry.example/alice/published:v1"
			build := model.Kaniko{UserID: 1, ImageLink: link, ImagePackName: "first", Status: model.BuildJobFinished}
			other := build
			if scenario == "two builds" {
				other.ImagePackName = "second"
			}
			secondWrite := func(ctx context.Context) error { return PublishBuild(ctx, second, &other) }
			if scenario == "build and import" {
				secondWrite = func(ctx context.Context) error { return ImportImage(ctx, second, nil, "builds", targetImport(1, link)) }
			}
			results := targetRace(t,
				func(ctx context.Context) error { return PublishBuild(ctx, first, &build) }, secondWrite,
			)
			if scenario == "build replay" {
				for _, err := range results {
					requireBuildNoError(t, err)
				}
			} else {
				requireOneTargetWinner(t, results)
			}
			var count int64
			requireBuildNoError(t, first.Model(&model.Image{}).Count(&count).Error)
			if count != 1 {
				t.Fatalf("publication race left %d images", count)
			}
		})
	}
}

func TestImageTargetPostgresLockRechecksAfterCommit(t *testing.T) {
	first, second := postgresBuildTestDBs(t)
	targetTestUsers(t, first)
	const link = "registry.example/alice/ordered:v1"
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	entered, release := make(chan struct{}), make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- WithTargetTransaction(ctx, first, link, func(tx *gorm.DB) error {
			if err := tx.Create(targetImport(1, link)).Error; err != nil {
				return err
			}
			close(entered)
			select {
			case <-release:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("first transaction did not acquire the target")
	}
	var once sync.Once
	defer func() { once.Do(func() { close(release) }); <-done }()
	kube := buildTestClient(t, &interceptor.Funcs{})
	service := NewBuildSubmissionService(second, kube, kube, &buildTestRegistry{})
	job, cm := buildTestObjects("ordered", link)
	blocked := make(chan error, 1)
	go func() { blocked <- service.Submit(ctx, 1, "alice", link, job, cm) }()
	once.Do(func() { close(release) })
	select {
	case err := <-blocked:
		requireTargetConflict(t, err)
	case <-ctx.Done():
		t.Fatal("admission did not finish")
	}
	var jobs batchv1.JobList
	requireBuildNoError(t, kube.List(ctx, &jobs))
	if len(jobs.Items) != 0 {
		t.Fatal("build ignored the committed import")
	}
}
