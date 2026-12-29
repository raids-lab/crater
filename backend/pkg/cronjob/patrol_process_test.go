//go:build linux || darwin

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
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/raids-lab/crater/dao/model"
)

// TestPatrolProcessWorker is invoked only as a subprocess by the process test.
// Its lock belongs to a separate OS process and PostgreSQL connection pool.
func TestPatrolProcessWorker(t *testing.T) {
	if os.Getenv("CRATER_PATROL_TEST_CHILD") != "1" {
		t.Skip("subprocess fixture")
	}
	schema := os.Getenv("CRATER_PATROL_TEST_SCHEMA")
	if !strings.HasPrefix(schema, "cleanup_") || os.Getenv("CRATER_TEST_POSTGRES_DSN") == "" {
		t.Fatal("isolated PostgreSQL schema required")
	}
	db := patrolSchemaDB(t, schema)
	err := runPatrol(t.Context(), db, "process-patrol", func(context.Context) (any, error) {
		fmt.Println("PATROL_PROCESS_ENTERED")
		scanner := bufio.NewScanner(os.Stdin)
		if !scanner.Scan() || scanner.Text() != "release" {
			return nil, errors.New("test coordinator closed input")
		}
		return nil, nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

//nolint:gocyclo // Follows a real worker process across stop, resume or kill, and retry.
func TestPatrolProcessPauseResumeAndCrash(t *testing.T) {
	for _, crash := range []bool{false, true} {
		t.Run(fmt.Sprint(crash), func(t *testing.T) {
			db := patrolTestDB(t)
			config := createPatrol(t, db, "process-patrol")
			var schema string
			if err := db.Raw("SELECT current_schema()").Scan(&schema).Error; err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
			defer cancel()
			executable, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			// #nosec G204 -- Re-executes the current test binary with fixed fixture arguments.
			cmd := exec.CommandContext(ctx, executable, "-test.run=^TestPatrolProcessWorker$", "-test.timeout=45s")
			cmd.Env = append(os.Environ(), "CRATER_PATROL_TEST_CHILD=1", "CRATER_PATROL_TEST_SCHEMA="+schema)
			input, err := cmd.StdinPipe()
			if err != nil {
				t.Fatal(err)
			}
			output, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			var stderr bytes.Buffer
			cmd.Stderr = &stderr
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			waited := false
			defer func() {
				cancel()
				_ = input.Close()
				if !waited {
					_ = cmd.Process.Kill()
					_ = cmd.Wait()
				}
				if t.Failed() {
					t.Logf("worker stderr: %s", stderr.String())
				}
			}()
			ready := make(chan struct{})
			go func() {
				scanner := bufio.NewScanner(output)
				for scanner.Scan() {
					if scanner.Text() == "PATROL_PROCESS_ENTERED" {
						close(ready)
						return
					}
				}
			}()
			waitPatrol(t, ready)
			if err := cmd.Process.Signal(syscall.SIGSTOP); err != nil {
				t.Fatal(err)
			}
			var status syscall.WaitStatus
			// Darwin classifies a SIGSTOP status as Continued. Without WCONTINUED,
			// Wait4 can return only a stop or termination event here.
			if pid, err := syscall.Wait4(cmd.Process.Pid, &status, syscall.WUNTRACED, nil); err != nil || pid != cmd.Process.Pid || status.Exited() || status.Signaled() {
				t.Fatalf("worker did not stop: %v, %v", status, err)
			}
			attempt := func() {
				t.Helper()
				err := runPatrol(t.Context(), db, config.Name, func(context.Context) (any, error) {
					t.Error("replacement entered while old process held the task")
					return nil, nil
				})
				if !errors.Is(err, errExecutionRunning) {
					t.Fatalf("paused process lost execution lock: %v", err)
				}
			}
			attempt()
			if crash {
				if err := cmd.Process.Kill(); err != nil {
					t.Fatal(err)
				}
			} else {
				if err := cmd.Process.Signal(syscall.SIGCONT); err != nil {
					t.Fatal(err)
				}
				attempt()
				if _, err := fmt.Fprintln(input, "release"); err != nil {
					t.Fatal(err)
				}
			}
			err = cmd.Wait()
			waited = true
			if crash && err == nil {
				t.Fatal("killed worker reported success")
			}
			if !crash && err != nil {
				t.Fatalf("worker failed: %v, %s", err, stderr.String())
			}
			// Killing the process releases its DB connection and guard, although the
			// persisted Running status remains. The next trigger must recover safely.
			deadline := time.Now().Add(5 * time.Second)
			for {
				err = runPatrol(t.Context(), db, config.Name, func(context.Context) (any, error) { return nil, nil })
				if !errors.Is(err, errExecutionRunning) || time.Now().After(deadline) {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if err != nil {
				t.Fatal(err)
			}
			var stored model.CronJobConfig
			if err := db.First(&stored, config.ID).Error; err != nil {
				t.Fatal(err)
			}
			if stored.Status != model.CronJobConfigStatusIdle {
				t.Fatalf("retry left status %s", stored.Status)
			}
			var records int64
			if err := db.Model(&model.CronJobRecord{}).Count(&records).Error; err != nil {
				t.Fatal(err)
			}
			expected := int64(2)
			if crash {
				expected = 1
			}
			if records != expected {
				t.Fatalf("record count %d, want %d", records, expected)
			}
		})
	}
}
