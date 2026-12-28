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
	"context"

	"gorm.io/gorm"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
)

// refreshBuildRecords makes retry decisions independent of informer delivery.
// Missing Jobs do not resolve an Initial record with an uncertain submission.
func refreshBuildRecords(ctx context.Context, db *gorm.DB, reader client.Reader, namespace, link string) error {
	if reader == nil {
		return nil
	}
	var rows []model.Kaniko
	if err := db.WithContext(ctx).Where("image_link = ? AND name_space = ?", link, namespace).
		Where("status IN ?", []model.BuildStatus{model.BuildJobInitial, model.BuildJobPending, model.BuildJobRunning}).
		Find(&rows).Error; err != nil {
		return err
	}
	for index := range rows {
		row := &rows[index]
		job := &batchv1.Job{}
		err := reader.Get(ctx, types.NamespacedName{Namespace: namespace, Name: row.ImagePackName}, job)
		var status model.BuildStatus
		if apierrors.IsNotFound(err) {
			if len(row.Submission) > 0 {
				continue
			}
			status = model.BuildJobCanceled
		} else if err != nil {
			return err
		} else {
			for _, condition := range job.Status.Conditions {
				if condition.Type == batchv1.JobFailed && condition.Status == corev1.ConditionTrue {
					status = model.BuildJobFailed
				}
			}
		}
		if status == "" {
			continue
		}
		if err := db.WithContext(ctx).Model(&model.Kaniko{}).Where("id = ? AND status = ?", row.ID, row.Status).
			Updates(map[string]any{"status": status, "submission": nil}).Error; err != nil {
			return err
		}
	}
	return nil
}
