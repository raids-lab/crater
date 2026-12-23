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
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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

// BuildSubmissionService owns durable, cross-instance image target reservations.
type BuildSubmissionService struct {
	db       *gorm.DB
	writer   client.Client
	reader   client.Reader
	registry imageregistry.ImageRegistryInterface
}

type buildSubmissionPayload struct {
	UserName  string            `json:"userName"`
	Job       *batchv1.Job      `json:"job"`
	ConfigMap *corev1.ConfigMap `json:"configMap"`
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

// Submit persists the exact attempt before any external submission can start a build.
func (s *BuildSubmissionService) Submit(ctx context.Context, userID uint, userName, imageLink string,
	job *batchv1.Job, configMap *corev1.ConfigMap) error {
	ctx, cancel := context.WithTimeout(ctx, buildSubmissionTimeout)
	defer cancel()
	id := uuid.NewString()
	job = job.DeepCopy()
	configMap = configMap.DeepCopy()
	if job.Annotations == nil {
		job.Annotations = make(map[string]string)
	}
	if configMap != nil && configMap.Annotations == nil {
		configMap.Annotations = make(map[string]string)
	}
	job.Annotations[BuildSubmissionAnnotation] = id
	if configMap != nil {
		configMap.Annotations[BuildSubmissionAnnotation] = id
	}
	stored := buildSubmissionPayload{UserName: userName, Job: job, ConfigMap: configMap}
	if !stored.valid() {
		return bizerr.Internal.ServiceError.New("The image build configuration is missing.")
	}
	payload, err := json.Marshal(stored)
	if err != nil {
		return bizerr.Internal.ServiceError.Wrap(err, "Failed to prepare image build submission.")
	}
	row := model.ImageBuildSubmission{
		ID: id, ImageLink: imageLink, UserID: userID, Namespace: job.Namespace, JobName: job.Name,
		State: model.ImageBuildPrepared, Payload: datatypes.JSON(payload),
	}
	err = WithTargetTransaction(ctx, s.database(), imageLink, func(tx *gorm.DB) error {
		result := tx.Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "image_link"}}, DoNothing: true}).Create(&row)
		if result.Error != nil {
			return bizerr.Internal.DatabaseError.Wrap(result.Error, "Failed to reserve the image build target.")
		}
		if result.RowsAffected == 0 {
			return bizerr.Conflict.ResourceAlreadyExists.New(fmt.Sprintf(
				"An image build for %q is already being submitted. Wait for its status before retrying.", imageLink))
		}
		return CheckBuildRecords(ctx, tx, userID, imageLink)
	})
	if err != nil {
		return err
	}
	return s.execute(ctx, &row)
}

func (s *BuildSubmissionService) release(ctx context.Context, db *gorm.DB, row *model.ImageBuildSubmission) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), buildUnlockTimeout)
	defer cancel()
	if err := db.WithContext(ctx).Where("id = ? AND image_link = ?", row.ID, row.ImageLink).
		Delete(&model.ImageBuildSubmission{}).Error; err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "Failed to release the image build reservation.")
	}
	return nil
}

// Recover replays the same persisted attempt, never a new random Job name.
func (s *BuildSubmissionService) Recover(ctx context.Context) error {
	var rows []model.ImageBuildSubmission
	err := s.database().WithContext(ctx).Order("id").FindInBatches(&rows, buildRecoveryBatch, func(_ *gorm.DB, _ int) error {
		for i := range rows {
			row := &rows[i]
			if ctx.Err() != nil {
				return ctx.Err()
			}
			attemptCtx, cancel := context.WithTimeout(ctx, buildSubmissionTimeout)
			err := s.execute(attemptCtx, row)
			cancel()
			if err != nil {
				klog.Warningf("Recover image build submission %s: %v", row.ID, err)
			}
		}
		return nil
	}).Error
	if err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "Failed to recover image build submissions.")
	}
	return nil
}

// Start is registered with the manager so recovery also runs after process restarts.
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

func (s *BuildSubmissionService) execute(ctx context.Context, row *model.ImageBuildSubmission) error {
	return s.withSubmissionLock(ctx, row.ImageLink, func(db *gorm.DB) error {
		var current model.ImageBuildSubmission
		err := db.WithContext(ctx).Where("id = ?", row.ID).First(&current).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil
		}
		if err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "Failed to read the image build reservation.")
		}
		// A durable record, including a soft-deleted one, proves this attempt was submitted.
		var build model.Kaniko
		err = db.WithContext(ctx).Unscoped().Where("image_pack_name = ?", current.JobName).First(&build).Error
		if err == nil {
			if current.State != model.ImageBuildSubmitting || build.UserID != current.UserID || build.ImageLink != current.ImageLink {
				return errors.Join(bizerr.Conflict.ResourceAlreadyExists.New(
					"The generated build name is already used. Submit the build again."), s.rejectSubmission(ctx, db, &current))
			}
			return s.finishHandoff(ctx, db, &current)
		}
		if !errors.Is(err, gorm.ErrRecordNotFound) {
			return bizerr.Internal.DatabaseError.Wrap(err, "Failed to check the submitted image build.")
		}
		return s.applySubmission(ctx, db, &current)
	})
}

func (s *BuildSubmissionService) finishHandoff(ctx context.Context, db *gorm.DB, row *model.ImageBuildSubmission) error {
	job := &batchv1.Job{}
	err := s.reader.Get(ctx, types.NamespacedName{Namespace: row.Namespace, Name: row.JobName}, job)
	if apierrors.IsNotFound(err) {
		return s.release(ctx, db, row)
	}
	if err != nil {
		return bizerr.Internal.K8sServiceError.Wrap(err, "Failed to confirm the submitted image build.")
	}
	if job.Annotations[BuildSubmissionAnnotation] != row.ID {
		return bizerr.Conflict.ResourceAlreadyExists.New("The image build Job belongs to a different submission.")
	}
	var payload buildSubmissionPayload
	if err := json.Unmarshal(row.Payload, &payload); err != nil || !payload.valid() {
		return bizerr.Internal.ServiceError.Wrap(err, "The stored image build submission is invalid.")
	}
	if err := s.finishBuildConfiguration(ctx, payload.ConfigMap, job); err != nil {
		return err
	}
	return s.release(ctx, db, row)
}

func (p *buildSubmissionPayload) valid() bool {
	return p.Job != nil && (p.ConfigMap != nil || p.Job.Annotations["build-data/Source"] == string(model.Snapshot))
}
