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
	"encoding/json"
	"errors"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/reclaim"
)

func (s *BuildSubmissionService) applySubmission(ctx context.Context, db *gorm.DB, row *model.Kaniko) error {
	var payload buildSubmissionPayload
	if err := json.Unmarshal(row.Submission, &payload); err != nil || !payload.valid() {
		return bizerr.Internal.ServiceError.Wrap(err, "The stored image build submission is invalid.")
	}
	fresh := !payload.Started
	var reservation reclaim.Reservation
	if fresh {
		var err error
		reservation, err = s.prepareSubmission(ctx, db, row, &payload)
		if err != nil {
			return err
		}
	}
	job, err := s.ensureBuildJob(ctx, payload.Job, row.Status == model.BuildJobInitial)
	if apierrors.IsNotFound(err) && row.Status != model.BuildJobInitial {
		return db.WithContext(ctx).Model(&model.Kaniko{}).
			Where("id = ? AND status = ?", row.ID, row.Status).
			Updates(map[string]any{"status": model.BuildJobCanceled, "submission": nil}).Error
	}
	if err != nil {
		// A previous uncertain attempt is never released merely because a later retry
		// was rejected. Its original API request may still have reached Kubernetes.
		if fresh && (definiteBuildRejection(err) || buildNameCollision(err)) {
			reservation.Release()
			err = errors.Join(err, s.rejectSubmission(ctx, db, row))
		} else {
			reservation.CompleteSubmission(err)
		}
		return bizerr.Internal.K8sServiceError.Wrap(err, "Image build submission failed; check its status before retrying.")
	}
	reservation.CompleteSubmission(nil)
	if err := s.finishBuildConfiguration(ctx, payload.ConfigMap, job); err != nil {
		return err
	}
	if err := db.WithContext(ctx).Model(&model.Kaniko{}).
		Where("id = ? AND status = ?", row.ID, model.BuildJobInitial).
		Update("status", model.BuildJobPending).Error; err != nil {
		return err
	}
	return s.clearSubmission(ctx, db, row, false)
}

func (s *BuildSubmissionService) finishBuildConfiguration(ctx context.Context, desired *corev1.ConfigMap, job *batchv1.Job) error {
	if desired == nil {
		return nil
	}
	configMap, err := s.ensureBuildConfigMap(ctx, desired)
	if err == nil {
		original := configMap.DeepCopy()
		configMap.OwnerReferences = []metav1.OwnerReference{*metav1.NewControllerRef(job, batchv1.SchemeGroupVersion.WithKind("Job"))}
		err = s.writer.Patch(ctx, configMap, client.MergeFrom(original))
	}
	if err != nil {
		return bizerr.Internal.K8sServiceError.Wrap(err, "The image build was submitted, but its configuration cleanup could not be updated.")
	}
	return nil
}

func (s *BuildSubmissionService) ensureBuildConfigMap(ctx context.Context, desired *corev1.ConfigMap) (*corev1.ConfigMap, error) {
	current := &corev1.ConfigMap{}
	key := types.NamespacedName{Namespace: desired.Namespace, Name: desired.Name}
	err := s.reader.Get(ctx, key, current)
	if apierrors.IsNotFound(err) {
		current = desired.DeepCopy()
		err = s.writer.Create(ctx, current)
		if apierrors.IsAlreadyExists(err) {
			err = s.reader.Get(ctx, key, current)
		}
	}
	if err != nil {
		return nil, err
	}
	if current.Annotations[BuildSubmissionAnnotation] != desired.Annotations[BuildSubmissionAnnotation] {
		return nil, bizerr.Conflict.ResourceAlreadyExists.New("The image build configuration belongs to a different submission.")
	}
	return current, nil
}

func (s *BuildSubmissionService) ensureBuildJob(ctx context.Context, desired *batchv1.Job, allowCreate bool) (*batchv1.Job, error) {
	current := &batchv1.Job{}
	key := types.NamespacedName{Namespace: desired.Namespace, Name: desired.Name}
	err := s.reader.Get(ctx, key, current)
	if apierrors.IsNotFound(err) && allowCreate {
		current = desired.DeepCopy()
		err = s.writer.Create(ctx, current)
		if apierrors.IsAlreadyExists(err) {
			err = s.reader.Get(ctx, key, current)
		}
	}
	if err != nil {
		return nil, err
	}
	if current.Annotations[BuildSubmissionAnnotation] != desired.Annotations[BuildSubmissionAnnotation] ||
		current.Annotations[BuildLinkAnnotation] != desired.Annotations[BuildLinkAnnotation] {
		return nil, bizerr.Conflict.ResourceAlreadyExists.New("The image build Job belongs to a different submission.")
	}
	return current, nil
}

func definiteBuildRejection(err error) bool {
	return apierrors.IsInvalid(err) || apierrors.IsForbidden(err) || apierrors.IsUnauthorized(err) ||
		apierrors.IsBadRequest(err) || apierrors.IsMethodNotSupported(err)
}

func buildNameCollision(err error) bool {
	business, ok := bizerr.FromError(err)
	return ok && business.Code == bizerr.Conflict.ResourceAlreadyExists
}

// A rejected attempt cannot own a Job; remove only its own configuration.
func (s *BuildSubmissionService) rejectSubmission(ctx context.Context, db *gorm.DB, row *model.Kaniko) error {
	s.removeBuildConfiguration(ctx, row)
	return s.clearSubmission(ctx, db, row, true)
}

func (s *BuildSubmissionService) removeBuildConfiguration(ctx context.Context, row *model.Kaniko) {
	cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), buildUnlockTimeout)
	defer cancel()
	cm := &corev1.ConfigMap{}
	err := s.reader.Get(cleanup, types.NamespacedName{Namespace: row.NameSpace, Name: row.ImagePackName}, cm)
	if err == nil && cm.Annotations[BuildSubmissionAnnotation] == row.ImagePackName {
		err = s.writer.Delete(cleanup, cm, &client.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &cm.UID}})
	}
	if err != nil && !apierrors.IsNotFound(err) {
		klog.Warningf("Clean up image build configuration %s: %v", row.ImagePackName, err)
	}
}

func (s *BuildSubmissionService) prepareSubmission(
	ctx context.Context, db *gorm.DB, row *model.Kaniko, payload *buildSubmissionPayload,
) (reclaim.Reservation, error) {
	var reservation reclaim.Reservation
	if err := CheckBuildJobs(ctx, s.reader, row.NameSpace, row.ImageLink, row.ImagePackName); err != nil {
		return reservation, errors.Join(err, s.clearSubmission(ctx, db, row, true))
	}
	if err := s.prepareHarborProject(ctx, db, payload.UserName); err != nil {
		return reservation, errors.Join(
			bizerr.Internal.ThirdPartyApiError.Wrap(err, "Failed to prepare Harbor project."), s.clearSubmission(ctx, db, row, true))
	}
	if payload.ConfigMap != nil {
		if _, err := s.ensureBuildConfigMap(ctx, payload.ConfigMap); err != nil {
			if definiteBuildRejection(err) || buildNameCollision(err) {
				err = errors.Join(err, s.rejectSubmission(ctx, db, row))
			}
			return reservation, bizerr.Internal.K8sServiceError.Wrap(err, "Failed to prepare the image build configuration.")
		}
	}

	var err error
	reservation, err = reclaim.BeginImageBuildJobWithDB(ctx, db, payload.Job)
	if err != nil {
		return reservation, errors.Join(err, s.rejectSubmission(ctx, db, row))
	}
	reservation.BindSubmission(payload.Job)
	payload.Started = true
	encoded, err := json.Marshal(payload)
	if err == nil {
		err = db.WithContext(ctx).Model(&model.Kaniko{}).Where("id = ?", row.ID).
			Update("submission", datatypes.JSON(encoded)).Error
	}
	if err != nil {
		// A canceled database response can still have committed the submission marker.
		reservation.CompleteSubmission(err)
		return reservation, bizerr.Internal.DatabaseError.Wrap(err, "Failed to record the image build submission.")
	}
	return reservation, nil
}

func (s *BuildSubmissionService) prepareHarborProject(ctx context.Context, db *gorm.DB, userName string) error {
	if scoped, ok := s.registry.(interface {
		CheckOrCreateProjectForUserWithDB(context.Context, *gorm.DB, string) error
	}); ok {
		return scoped.CheckOrCreateProjectForUserWithDB(ctx, db, userName)
	}
	return s.registry.CheckOrCreateProjectForUser(ctx, userName)
}
