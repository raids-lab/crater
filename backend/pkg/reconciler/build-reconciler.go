/*
Copyright 2023.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package reconciler

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/go-logr/logr"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	batchv1 "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/log"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	imageservice "github.com/raids-lab/crater/internal/service/image"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

// VcJobReconciler reconciles a AIJob object
type BuildKitReconciler struct {
	client.Client
	Scheme           *runtime.Scheme
	log              logr.Logger
	imageRegistry    imageregistry.ImageRegistryInterface
	resolvePlatforms func(context.Context, string) (imageregistry.ResolvedImage, error)
}

// NewVcJobReconciler returns a new reconcile.Reconciler
func NewBuildKitReconciler(crClient client.Client, scheme *runtime.Scheme,
	imageRegistry imageregistry.ImageRegistryInterface) *BuildKitReconciler {
	return &BuildKitReconciler{
		Client:           crClient,
		Scheme:           scheme,
		log:              ctrl.Log.WithName("BuildKit-reconciler"),
		imageRegistry:    imageRegistry,
		resolvePlatforms: imageregistry.ResolvePlatforms,
	}
}

// SetupWithManager sets up the controller with the Manager.
func (r *BuildKitReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		Named("buildkit-reconciler").
		For(&batchv1.Job{}).
		Owns(&v1.Pod{}).
		WithOptions(controller.Options{}).
		Complete(r)
}

var (
	ImageSpace = config.GetConfig().Namespaces.Job
)

//nolint:lll // kubebuilder rbac declares
//+kubebuilder:rbac:groups=hsy.hsy.crd;"",resources=imagepacks;pods;secrets;persistentvolumeclaims,verbs=get;list;watch;create;update;patch;delete
//+kubebuilder:rbac:groups=hsy.hsy.crd,resources=imagepacks/status,verbs=get;update;patch
//+kubebuilder:rbac:groups=hsy.hsy.crd,resources=imagepacks/finalizers,verbs=update

// Reconcile is part of the main kubernetes reconciliation loop which aims to
// move the current state of the cluster closer to the desired state.
// TODO(user): Modify the Reconcile function to compare the state specified by
// the AIJob object against the actual cluster state, and then
// perform operations to make the cluster state reflect the state specified by
// the user.
//
// For more details, check Reconcile and its Result here:
// - https://pkg.go.dev/sigs.k8s.io/controller-runtime@v0.13.0/pkg/reconcile

// Reconcile 主要用于同步 ImagePack 的状态到数据库中
func (r *BuildKitReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	k := query.Kaniko

	// TODO(user): your logic here
	if req.Namespace != ImageSpace {
		return ctrl.Result{}, nil
	}

	var job batchv1.Job

	// 1. if job not found in k8s, maybe deleted by user or automatically deleted by k8s
	if err := r.Get(ctx, req.NamespacedName, &job); err != nil {
		if k8serrors.IsNotFound(err) {
			return r.handleJobNotFound(ctx, req.Name)
		} else {
			logger.Error(err, "unable to fetch job, maybe k8s api server is down")
			return ctrl.Result{Requeue: true}, err
		}
	}

	// 2. Check if this is an image-create job, ignore other jobs
	if job.Labels == nil || job.Labels["app"] != "image-create" {
		logger.V(1).Info("Ignoring job without app=image-create label", "job", job.Name)
		return ctrl.Result{}, nil
	}

	// 3. fetch kaniko record from database
	kaniko, err := k.WithContext(ctx).Preload(k.User).Where(k.ImagePackName.Eq(job.Name)).First()
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			// 4. if kaniko record not found, then create a new one.
			return r.handleRecordNotFound(ctx, &job)
		}
		// 5. if fetch failed, it may be caused by database connection error.
		logger.Error(err, "unable to fetch kaniko record in database")
		return ctrl.Result{Requeue: true}, err
	}

	// Cancellation is durable even while foreground deletion is still pending.
	if kaniko.Status == model.BuildJobCanceled {
		return ctrl.Result{}, nil
	}
	// 6. get the job status from k8s job
	oldStatus := kaniko.Status
	jobStatus := r.getJobBuildStatus(ctx, &job)

	// 7. if buildkit job finished
	if jobStatus == model.BuildJobFinished && kaniko.Status != model.BuildJobFinished {
		var size int64
		size, err = r.imageRegistry.GetImageSize(ctx, kaniko.ImageLink)
		if err != nil {
			logger.Error(err, "get image size failed")
			return ctrl.Result{Requeue: true}, err
		}
		// 8. Save the same metadata to the build record and the image catalog.
		if err = r.updateBuildMetadata(ctx, kaniko, size); err != nil {
			logger.Error(err, "update build metadata failed")
			return ctrl.Result{Requeue: true}, err
		}
		// 9. create image record
		if err = r.createImageRecord(ctx, kaniko); err != nil {
			logger.Error(err, "create image record failed")
			return ctrl.Result{Requeue: true}, err
		}
	}

	if err = r.updateKanikoStatus(ctx, kaniko, jobStatus); err != nil {
		logger.Error(err, "kaniko record status updated failed")
		return ctrl.Result{Requeue: true}, err
	}
	logger.Info(fmt.Sprintf("buildkit pod: %s , now stage: %s, new stage: %s", job.Name, oldStatus, jobStatus))

	return ctrl.Result{}, nil
}

func (r *BuildKitReconciler) handleJobNotFound(ctx context.Context, jobName string) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	logger.Info("Job not found in k8s, maybe deleted by user or automatically deleted by k8s: " + jobName)

	k := query.Kaniko
	kaniko, err := k.WithContext(ctx).Where(k.ImagePackName.Eq(jobName)).First()
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			logger.Info("kaniko record not found in database, maybe already deleted: " + jobName)
			return ctrl.Result{}, nil
		}
		// if fetch failed, it may be caused by database connection error
		logger.Error(err, "unable to fetch kaniko record in database")
		return ctrl.Result{Requeue: true}, err
	}

	// A synchronous placeholder may exist before its Kubernetes Job is created.
	if kaniko.Status == model.BuildJobInitial && len(kaniko.Submission) > 0 {
		return ctrl.Result{RequeueAfter: 5 * time.Second}, nil
	}
	// 如果数据库记录中，任务已经处于终止态，则无需更新状态
	if kaniko.Status == model.BuildJobFinished ||
		kaniko.Status == model.BuildJobFailed ||
		kaniko.Status == model.BuildJobCanceled {
		logger.Info("kaniko already in terminal state: " + string(kaniko.Status))
		return ctrl.Result{}, nil
	}

	// Job 被删除但数据库状态还未终止，更新为 Canceled 状态
	if err = r.updateKanikoStatus(ctx, kaniko, model.BuildJobCanceled); err != nil {
		logger.Error(err, "failed to update kaniko status to canceled")
		return ctrl.Result{Requeue: true}, err
	}

	logger.Info("updated kaniko status to canceled: " + jobName)
	return ctrl.Result{}, nil
}

func (r *BuildKitReconciler) handleRecordNotFound(ctx context.Context, job *batchv1.Job) (ctrl.Result, error) {
	logger := log.FromContext(ctx)
	k := query.Kaniko
	kanikoRecord := imageservice.BuildRecordFromJob(job)
	userID := kanikoRecord.UserID
	u := query.User
	_, err := u.WithContext(ctx).Where(u.ID.Eq(userID)).First()
	if err != nil {
		klog.Errorf("get user failed, userID: %d, err: %v", userID, err)
		return ctrl.Result{}, err
	}
	if err := k.WithContext(ctx).Create(&kanikoRecord); err != nil {
		klog.Errorf("create imagepack record failed, params: %+v, %+v", kanikoRecord, err)
		return ctrl.Result{Requeue: true}, err
	} else {
		logger.Info("successfully created kaniko record")
	}
	return ctrl.Result{}, nil
}

func (r *BuildKitReconciler) updateKanikoStatus(ctx context.Context, kaniko *model.Kaniko, status model.BuildStatus) error {
	k := query.Kaniko
	result, err := k.WithContext(ctx).
		Where(k.ImagePackName.Eq(kaniko.ImagePackName)).
		Where(k.Status.Eq(string(kaniko.Status))).
		Update(k.Status, status)
	if err == nil && result.RowsAffected == 0 {
		return fmt.Errorf("image build state changed during reconciliation")
	}
	return err
}

func (r *BuildKitReconciler) updateBuildMetadata(ctx context.Context, kaniko *model.Kaniko, size int64) error {
	k := query.Kaniko
	kaniko.Size = size
	updates := map[string]any{"size": size}
	if kaniko.BuildSource == model.Snapshot {
		// A failed anonymous probe must not turn a successful snapshot into
		// a failed build. Retain the node hint (if any) and recheck at submit.
		result, err := r.resolvePlatforms(ctx, kaniko.ImageLink)
		if err != nil {
			log.FromContext(ctx).Info("Snapshot platforms could not be verified", "build", kaniko.ImagePackName, "error", err)
		} else if len(result.Archs) > 0 {
			kaniko.Archs = datatypes.NewJSONType(result.Archs)
			updates["archs"] = kaniko.Archs
		}
	}
	_, err := k.WithContext(ctx).Where(k.ImagePackName.Eq(kaniko.ImagePackName)).Updates(updates)
	return err
}

func (r *BuildKitReconciler) createImageRecord(ctx context.Context, kaniko *model.Kaniko) error {
	return imageservice.PublishBuild(ctx, query.Q.DB(), kaniko)
}

func (r *BuildKitReconciler) getJobBuildStatus(ctx context.Context, job *batchv1.Job) model.BuildStatus {
	for _, condition := range job.Status.Conditions {
		if condition.Type == batchv1.JobFailed && condition.Status == v1.ConditionTrue {
			return model.BuildJobFailed
		}
		if condition.Type == batchv1.JobComplete && condition.Status == v1.ConditionTrue {
			return model.BuildJobFinished
		}
	}
	if job.Status.Succeeded > 0 {
		return model.BuildJobFinished
	}

	// If job is terminating, return canceled status
	if job.DeletionTimestamp != nil {
		return model.BuildJobCanceled
	}

	// If job is active, check pod status to determine if it's running or pending
	if job.Status.Active > 0 {
		podList := &v1.PodList{}
		labelSelector := client.MatchingLabels{
			"job-name": job.Name,
		}
		err := r.List(ctx, podList, client.InNamespace(job.Namespace), labelSelector)
		if err != nil {
			r.log.Error(err, "Failed to list pods for job", "job", job.Name)
			return model.BuildJobPending
		}

		// If any pod is running, the job is running
		for i := range podList.Items {
			if podList.Items[i].Status.Phase == v1.PodRunning {
				return model.BuildJobRunning
			}
		}

		// All pods are pending, so job is pending
		return model.BuildJobPending
	}

	return model.BuildJobPending
}
