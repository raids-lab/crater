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
	"errors"
	"fmt"

	"gorm.io/gorm"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/packer"
)

// checkImageLinkConflict checks whether a target image link is already occupied by
// an active/finished build, an existing image record, or an in-flight Kubernetes
// image-create Job (closing the asynchronous window before reconciler persistence).
func (mgr *ImagePackMgr) checkImageLinkConflict(ctx context.Context, imageLink string) error {
	k := query.Kaniko
	existingBuild, err := k.WithContext(ctx).
		Where(
			k.ImageLink.Eq(imageLink),
			k.Status.NotIn(string(model.BuildJobFailed), string(model.BuildJobCanceled)),
		).
		Order(k.ID.Desc()).
		First()
	if err == nil {
		if existingBuild.Status == model.BuildJobFinished {
			return bizerr.Conflict.ResourceAlreadyExists.New(fmt.Sprintf(
				"Image %q already exists. Use a different image name or tag, or delete the existing image build first.",
				imageLink,
			))
		}
		return bizerr.Conflict.ResourceAlreadyExists.New(fmt.Sprintf(
			"An image build for %q is already in progress. Use a different image name or tag.",
			imageLink,
		))
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return bizerr.Internal.DatabaseError.Wrap(err, "Failed to check existing image builds.")
	}

	im := query.Image
	_, err = im.WithContext(ctx).
		Where(im.ImageLink.Eq(imageLink)).
		First()
	if err == nil {
		return bizerr.Conflict.ResourceAlreadyExists.New(fmt.Sprintf(
			"Image %q already exists. Use a different image name or tag, or delete the existing image first.",
			imageLink,
		))
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return bizerr.Internal.DatabaseError.Wrap(err, "Failed to check existing images.")
	}

	return mgr.checkActiveBuildJobConflict(ctx, imageLink)
}

func (mgr *ImagePackMgr) checkActiveBuildJobConflict(ctx context.Context, imageLink string) error {
	if mgr.imagepackClient == nil || mgr.imagepackClient.Client == nil {
		return nil
	}

	var jobList batchv1.JobList
	if err := mgr.imagepackClient.List(
		ctx,
		&jobList,
		client.InNamespace(UserNameSpace),
		client.MatchingLabels{"app": "image-create"},
	); err != nil {
		return bizerr.Internal.K8sServiceError.Wrap(err, "Failed to check active image build jobs.")
	}

	for i := range jobList.Items {
		job := &jobList.Items[i]
		if !isActiveBuildJob(job) {
			continue
		}
		if job.Annotations[packer.AnnotationKeyImageLink] == imageLink {
			return bizerr.Conflict.ResourceAlreadyExists.New(fmt.Sprintf(
				"An image build for %q is already in progress. Use a different image name or tag.",
				imageLink,
			))
		}
	}

	return nil
}

func isActiveBuildJob(job *batchv1.Job) bool {
	if job == nil || job.DeletionTimestamp != nil {
		return false
	}
	if job.Status.Succeeded > 0 || job.Status.Failed > 0 {
		return false
	}
	for _, cond := range job.Status.Conditions {
		if cond.Status != corev1.ConditionTrue {
			continue
		}
		if cond.Type == batchv1.JobComplete || cond.Type == batchv1.JobFailed {
			return false
		}
	}
	return true
}
