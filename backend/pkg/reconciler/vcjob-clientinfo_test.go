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

package reconciler

import (
	"testing"
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
)

func TestCreateOrUpdateJobRecordClientInfo(t *testing.T) {
	q := useJobProfileDB(t)
	oldDeletedAt := gorm.DeletedAt{Time: time.Now().Add(-time.Hour), Valid: true}
	old := &model.Job{
		Name:       "old-name",
		JobName:    "same-name",
		UserID:     1,
		AccountID:  1,
		JobType:    model.JobTypeCustom,
		Status:     batch.Completed,
		ClientInfo: datatypes.JSON(`{"type":"cli","version":"old"}`),
		Model:      gorm.Model{DeletedAt: oldDeletedAt},
	}
	if err := q.Job.WithContext(t.Context()).Create(old); err != nil {
		t.Fatalf("create old record: %v", err)
	}

	record := &model.Job{
		Name:       "new-name",
		JobName:    "same-name",
		UserID:     1,
		AccountID:  1,
		JobType:    model.JobTypeJupyter,
		Status:     batch.Pending,
		ClientInfo: datatypes.JSON(`{"type":"web","os":"Linux","browser":"Chrome"}`),
	}
	if err := (&VcJobReconciler{}).createOrUpdateJobRecord(t.Context(), record); err != nil {
		t.Fatalf("upsert record: %v", err)
	}

	got, err := q.Job.WithContext(t.Context()).
		Where(q.Job.JobName.Eq("same-name")).First()
	if err != nil {
		t.Fatalf("read upserted record: %v", err)
	}
	if got.Name != "new-name" || got.Status != batch.Pending {
		t.Fatalf("upserted name/status = %q/%q, want new-name/%q", got.Name, got.Status, batch.Pending)
	}
	if string(got.ClientInfo) != `{"type":"web","os":"Linux","browser":"Chrome"}` {
		t.Fatalf("client_info = %s, want new web value", got.ClientInfo)
	}
	if got.DeletedAt.Valid {
		t.Fatalf("deleted_at = %v, want NULL after upsert", got.DeletedAt)
	}
}
