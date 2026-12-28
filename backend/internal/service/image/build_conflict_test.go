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
	"fmt"
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"

	"github.com/raids-lab/crater/dao/model"
)

func TestBuildConflictRecordStates(t *testing.T) {
	for _, status := range []model.BuildStatus{model.BuildJobInitial, model.BuildJobPending, model.BuildJobRunning, model.BuildJobFinished, model.BuildJobFailed, model.BuildJobCanceled} {
		t.Run(string(status), func(t *testing.T) {
			db := buildTestDB(t)
			row := model.Kaniko{UserID: 1, ImagePackName: "existing", ImageLink: "registry.example/alice/x:v1", NameSpace: "builds", Status: status}
			requireBuildNoError(t, db.Create(&row).Error)
			err := CheckBuildRecords(t.Context(), db, 1, row.ImageLink)
			if status == model.BuildJobFailed || status == model.BuildJobCanceled {
				requireBuildNoError(t, err)
			} else {
				requireTargetConflict(t, err)
			}
			requireBuildNoError(t, db.Delete(&row).Error)
			requireBuildNoError(t, CheckBuildRecords(t.Context(), db, 1, row.ImageLink))
		})
	}
}
func TestBuildConflictImportedOwnerScope(t *testing.T) {
	for _, owner := range []uint{1, 2} {
		for _, source := range []model.ImageSourceType{model.ImageUploadType, model.ImageCreateType} {
			t.Run(fmt.Sprintf("%d-%d", owner, source), func(t *testing.T) {
				db := buildTestDB(t)
				row := model.Image{UserID: owner, ImageLink: "registry.example/shared:v1", ImageSource: source, TaskType: model.JobTypeCustom}
				requireBuildNoError(t, db.Create(&row).Error)
				err := CheckBuildRecords(t.Context(), db, 1, row.ImageLink)
				if owner == 1 || source == model.ImageCreateType {
					requireTargetConflict(t, err)
				} else {
					requireBuildNoError(t, err)
				}
			})
		}
	}
}
func TestBuildConflictTerminatingAndRetryingJobs(t *testing.T) {
	kube := buildTestClient(t, &interceptor.Funcs{})
	job, _ := buildTestObjects("terminating", "registry.example/alice/terminating:v1")
	job.Finalizers = []string{"test.example/finalizer"}
	requireBuildNoError(t, kube.Create(t.Context(), job))
	job.Status.Failed = 1
	requireBuildNoError(t, kube.Status().Update(t.Context(), job))
	requireTargetConflict(t, CheckBuildJobs(t.Context(), kube, job.Namespace, job.Annotations[BuildLinkAnnotation], ""))
	requireBuildNoError(t, CheckBuildJobs(t.Context(), kube, job.Namespace, job.Annotations[BuildLinkAnnotation], job.Name))
	requireBuildNoError(t, kube.Delete(t.Context(), job))
	requireTargetConflict(t, CheckBuildJobs(t.Context(), kube, job.Namespace, job.Annotations[BuildLinkAnnotation], ""))
	terminal, _ := buildTestObjects("failed", "registry.example/alice/failed:v1")
	requireBuildNoError(t, kube.Create(t.Context(), terminal))
	terminal.Status.Conditions = []batchv1.JobCondition{{Type: batchv1.JobFailed, Status: corev1.ConditionTrue}}
	requireBuildNoError(t, kube.Status().Update(t.Context(), terminal))
	requireBuildNoError(t, CheckBuildJobs(t.Context(), kube, terminal.Namespace, terminal.Annotations[BuildLinkAnnotation], ""))
}
