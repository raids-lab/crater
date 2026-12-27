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
	"strconv"
	"time"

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
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

const (
	buildSubmissionTimeout = 30 * time.Second
	buildRecoveryInterval  = 15 * time.Second
	buildRecoveryBatch     = 100
)

// BuildSubmissionService submits and recovers the existing Kaniko build record.
type BuildSubmissionService struct {
	db       *gorm.DB
	writer   client.Client
	reader   client.Reader
	registry imageregistry.ImageRegistryInterface
}

type buildSubmissionPayload struct {
	UserName        string            `json:"userName"`
	Job             *batchv1.Job      `json:"job"`
	ConfigMap       *corev1.ConfigMap `json:"configMap"`
	Started         bool              `json:"started"`
	CancelRequested bool              `json:"cancelRequested,omitempty"`
}

func NewBuildSubmissionService(db *gorm.DB, writer client.Client, reader client.Reader,
	registry imageregistry.ImageRegistryInterface) *BuildSubmissionService {
	return &BuildSubmissionService{db: db, writer: writer, reader: reader, registry: registry}
}

func (s *BuildSubmissionService) database() *gorm.DB {
	if s.db != nil {
		return s.db
	}
	return query.Q.DB()
}

// Submit commits the visible build record before making external requests.
func (s *BuildSubmissionService) Submit(ctx context.Context, userID uint, userName, imageLink string,
	job *batchv1.Job, configMap *corev1.ConfigMap) error {
	ctx, cancel := context.WithTimeout(ctx, buildSubmissionTimeout)
	defer cancel()
	if job == nil {
		return bizerr.Internal.ServiceError.New("The image build Job is missing.")
	}
	job = job.DeepCopy()
	configMap = configMap.DeepCopy()
	if job.Annotations == nil {
		job.Annotations = make(map[string]string)
	}
	job.Annotations[BuildSubmissionAnnotation] = job.Name
	if configMap != nil {
		if configMap.Annotations == nil {
			configMap.Annotations = make(map[string]string)
		}
		configMap.Annotations[BuildSubmissionAnnotation] = job.Name
	}
	stored := buildSubmissionPayload{UserName: userName, Job: job, ConfigMap: configMap}
	if !stored.valid() {
		return bizerr.Internal.ServiceError.New("The image build configuration is missing.")
	}
	payload, err := json.Marshal(stored)
	if err != nil {
		return err
	}
	row := BuildRecordFromJob(job)
	row.UserID, row.ImageLink, row.Submission = userID, imageLink, payload
	if err := refreshBuildRecords(ctx, s.database(), s.reader, job.Namespace, imageLink); err != nil {
		return err
	}
	err = WithTargetTransaction(ctx, s.database(), imageLink, func(tx *gorm.DB) error {
		var count int64
		if err := tx.Unscoped().Model(&model.Kaniko{}).Where("image_pack_name = ?", job.Name).Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return bizerr.Conflict.ResourceAlreadyExists.New("The generated build name is already used. Submit the build again.")
		}
		if err := CheckBuildRecords(ctx, tx, userID, imageLink); err != nil {
			return err
		}
		return tx.Create(&row).Error
	})
	if err != nil {
		return err
	}
	return s.execute(ctx, &row)
}

func (s *BuildSubmissionService) clearSubmission(ctx context.Context, db *gorm.DB, row *model.Kaniko, failed bool) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), buildUnlockTimeout)
	defer cancel()
	updates := map[string]any{"submission": nil}
	q := db.WithContext(ctx).Model(&model.Kaniko{}).Where("id = ?", row.ID)
	if failed {
		updates["status"] = model.BuildJobFailed
		q = q.Where("status = ?", model.BuildJobInitial)
	}
	return q.Updates(updates).Error
}

// Recover scans only attempts whose external outcome or configuration is unfinished.
func (s *BuildSubmissionService) Recover(ctx context.Context) error {
	var rows []model.Kaniko
	pending := s.database().WithContext(ctx).Where("submission IS NOT NULL").Order("id")
	return pending.FindInBatches(&rows, buildRecoveryBatch, func(_ *gorm.DB, _ int) error {
		for i := range rows {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			attempt, cancel := context.WithTimeout(ctx, buildSubmissionTimeout)
			err := s.execute(attempt, &rows[i])
			cancel()
			if err != nil {
				klog.Warningf("Recover image build %s: %v", rows[i].ImagePackName, err)
			}
		}
		return nil
	}).Error
}

func (s *BuildSubmissionService) Start(ctx context.Context) error {
	ticker := time.NewTicker(buildRecoveryInterval)
	defer ticker.Stop()
	for {
		if err := s.Recover(ctx); err != nil && ctx.Err() == nil {
			klog.Warningf("Image build recovery: %v", err)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}
func (*BuildSubmissionService) NeedLeaderElection() bool { return true }

func (s *BuildSubmissionService) execute(ctx context.Context, row *model.Kaniko) error {
	return s.withSubmissionLock(ctx, row.ImageLink, func(db *gorm.DB) error {
		var current model.Kaniko
		err := db.Unscoped().WithContext(ctx).Where("id = ?", row.ID).First(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		if current.DeletedAt.Valid || terminalBuild(current.Status) {
			return s.clearSubmission(ctx, db, &current, false)
		}
		if len(current.Submission) == 0 {
			return nil
		}
		var payload buildSubmissionPayload
		if err := json.Unmarshal(current.Submission, &payload); err != nil {
			return err
		}
		if payload.CancelRequested {
			return s.cancelBuildLocked(ctx, db, &current)
		}
		return s.applySubmission(ctx, db, &current)
	})
}

func terminalBuild(status model.BuildStatus) bool {
	return status == model.BuildJobFinished || status == model.BuildJobFailed || status == model.BuildJobCanceled
}

// Cancel serializes against submission and recovery. Foreground deletion keeps
// terminating Jobs visible to admission until their dependants have stopped.
func (s *BuildSubmissionService) Cancel(ctx context.Context, name, namespace string) error {
	var row model.Kaniko
	if err := s.database().WithContext(ctx).Where("image_pack_name = ? AND name_space = ?", name, namespace).First(&row).Error; err != nil {
		return err
	}
	return s.withSubmissionLock(ctx, row.ImageLink, func(db *gorm.DB) error {
		if err := db.WithContext(ctx).First(&row, row.ID).Error; err != nil {
			return err
		}
		return s.cancelBuildLocked(ctx, db, &row)
	})
}

func (s *BuildSubmissionService) cancelBuildLocked(ctx context.Context, db *gorm.DB, row *model.Kaniko) error {
	if terminalBuild(row.Status) {
		return nil
	}
	job := &batchv1.Job{}
	lookupErr := s.reader.Get(ctx, types.NamespacedName{Namespace: row.NameSpace, Name: row.ImagePackName}, job)
	if err := validateBuildCancellation(row, job, lookupErr); err != nil {
		return err
	}
	var payload buildSubmissionPayload
	if len(row.Submission) > 0 {
		if err := json.Unmarshal(row.Submission, &payload); err != nil {
			return err
		}
	}
	// Persist the intent before deletion so a crash cannot make recovery recreate the Job.
	payload.CancelRequested = true
	encoded, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	if err := db.WithContext(ctx).Model(&model.Kaniko{}).
		Where("id = ?", row.ID).Update("submission", datatypes.JSON(encoded)).Error; err != nil {
		return err
	}
	if lookupErr == nil {
		policy := metav1.DeletePropagationForeground
		options := &client.DeleteOptions{PropagationPolicy: &policy, Preconditions: &metav1.Preconditions{UID: &job.UID}}
		if err := s.writer.Delete(ctx, job, options); err != nil && !apierrors.IsNotFound(err) {
			return err
		}
	}
	if err := db.WithContext(ctx).Model(&model.Kaniko{}).Where("id = ?", row.ID).
		Where("status NOT IN ?", []model.BuildStatus{model.BuildJobFinished, model.BuildJobFailed, model.BuildJobCanceled}).
		Updates(map[string]any{"status": model.BuildJobCanceled, "submission": nil}).Error; err != nil {
		return err
	}
	if apierrors.IsNotFound(lookupErr) {
		s.removeBuildConfiguration(ctx, row)
	}
	return nil
}

func validateBuildCancellation(row *model.Kaniko, job *batchv1.Job, lookupErr error) error {
	if apierrors.IsNotFound(lookupErr) {
		if row.Status == model.BuildJobInitial && len(row.Submission) > 0 {
			var payload buildSubmissionPayload
			if err := json.Unmarshal(row.Submission, &payload); err != nil {
				return err
			}
			if payload.Started && !payload.CancelRequested {
				return bizerr.Conflict.ResourceStatusError.New(
					"The submission outcome is not confirmed. Retry cancellation after its status is confirmed.")
			}
		}
		return nil
	}
	if lookupErr != nil {
		return lookupErr
	}
	if err := validateBuildOwnership(row, job); err != nil {
		return err
	}
	for _, condition := range job.Status.Conditions {
		if condition.Type == batchv1.JobComplete && condition.Status == corev1.ConditionTrue {
			return bizerr.Conflict.ResourceStatusError.New("The image build has already completed.")
		}
	}
	return nil
}

func validateBuildOwnership(row *model.Kaniko, job *batchv1.Job) error {
	if job.Annotations[BuildLinkAnnotation] != row.ImageLink ||
		job.Annotations[BuildUserAnnotation] != strconv.FormatUint(uint64(row.UserID), 10) {
		return bizerr.Conflict.ResourceStatusError.New("The Job does not belong to this image build.")
	}
	if len(row.Submission) > 0 {
		var payload buildSubmissionPayload
		if err := json.Unmarshal(row.Submission, &payload); err != nil {
			return err
		}
		if payload.Job != nil && job.Annotations[BuildSubmissionAnnotation] != payload.Job.Annotations[BuildSubmissionAnnotation] {
			return bizerr.Conflict.ResourceStatusError.New("The Job belongs to another submission.")
		}
	}
	return nil
}

func (p *buildSubmissionPayload) valid() bool {
	return p.Job != nil && (p.ConfigMap != nil || p.Job.Annotations["build-data/Source"] == string(model.Snapshot))
}
