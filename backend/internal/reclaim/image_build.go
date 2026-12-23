package reclaim

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"gorm.io/gorm"
	batchv1 "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/selection"
	"k8s.io/apimachinery/pkg/types"
	batchinformer "k8s.io/client-go/informers/batch/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/util"
)

const (
	imageBuildJobKind          = "ImageBuildJob"
	imageBuildJobSelector      = "app=image-create"
	imageBuildSourceAnnotation = "build-data/Source"
	nativeJobNameLabel         = "job-name"
	imageBuildPodLookupSize    = 100

	// ImageBuildPodLabel identifies Dockerfile build Pods even after their Job is gone.
	ImageBuildPodLabel = "crater.raids-lab.github.io/dockerfile-build"
)

func isDockerfileBuild(job *batchv1.Job) bool {
	return job.Labels["app"] == "image-create" && job.Annotations[imageBuildSourceAnnotation] == string(model.Dockerfile)
}

func imageBuildFinished(job *batchv1.Job) bool {
	return slices.ContainsFunc(job.Status.Conditions, func(condition batchv1.JobCondition) bool {
		return condition.Status == v1.ConditionTrue && (condition.Type == batchv1.JobComplete || condition.Type == batchv1.JobFailed)
	})
}

func imageBuildPodOwner(pod *v1.Pod) *metav1.OwnerReference {
	owner := metav1.GetControllerOfNoCopy(pod)
	if owner != nil && owner.Kind == "Job" && owner.APIVersion == batchv1.SchemeGroupVersion.String() {
		return owner
	}
	return nil
}

// BeginImageBuildJob registers final shared mounts before Kubernetes can start a Dockerfile build.
func BeginImageBuildJob(ctx context.Context, job *batchv1.Job) (Reservation, error) {
	return BeginImageBuildJobWithDB(ctx, nil, job)
}

// BeginImageBuildJobWithDB keeps submission recovery on its pinned database connection.
func BeginImageBuildJobWithDB(ctx context.Context, db *gorm.DB, job *batchv1.Job) (Reservation, error) {
	if !Protecting() || !isDockerfileBuild(job) {
		return Reservation{}, nil
	}
	paths := podPaths(&job.Spec.Template.Spec, configuredSharedClaim)
	paths = slices.DeleteFunc(paths, func(raw string) bool {
		// Private build contexts need not pass the stricter reclaim directory rules.
		clean, err := util.NormalizeResourcePath(raw)
		if err != nil || inManagedTree(clean) || clean == "public" {
			return false
		}
		subPath, logical := strings.CutPrefix(clean, "public/")
		return !logical || !inManagedTree(PublicPath(subPath))
	})
	return BeginUseWithDB(ctx, db, Reference{Kind: imageBuildJobKind, Namespace: job.Namespace, Name: job.Name}, paths...)
}

func (result *snapshot) scanImageBuilds(
	ctx context.Context, client kubernetes.Interface, namespace string, managed map[string]claimProjection,
) error {
	jobs, err := client.BatchV1().Jobs(namespace).List(ctx, metav1.ListOptions{LabelSelector: imageBuildJobSelector})
	if err != nil {
		return fmt.Errorf("list Dockerfile build Jobs: %w", err)
	}
	legacy := make(map[types.UID]struct{})
	var legacyNames []string
	for i := range jobs.Items {
		job := &jobs.Items[i]
		if !isDockerfileBuild(job) {
			continue
		}
		if !imageBuildFinished(job) {
			ref := Reference{Kind: imageBuildJobKind, Namespace: job.Namespace, Name: job.Name}
			result.addFor(ref, &job.Spec.Template.Spec, job.Namespace, managed)
		}
		if _, marked := job.Spec.Template.Labels[ImageBuildPodLabel]; !marked {
			legacy[job.UID] = struct{}{}
			legacyNames = append(legacyNames, job.Name)
		}
	}
	if err := result.scanImageBuildPods(ctx, client, namespace, ImageBuildPodLabel, nil, managed); err != nil {
		return err
	}
	for names := range slices.Chunk(legacyNames, imageBuildPodLookupSize) {
		requirement, err := labels.NewRequirement(nativeJobNameLabel, selection.In, names)
		if err != nil {
			return err
		}
		if err := result.scanImageBuildPods(ctx, client, namespace, requirement.String(), legacy, managed); err != nil {
			return err
		}
	}
	return nil
}

func (result *snapshot) scanImageBuildPods(
	ctx context.Context, client kubernetes.Interface, namespace, selector string,
	legacy map[types.UID]struct{}, managed map[string]claimProjection,
) error {
	pods, err := client.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector})
	if err != nil {
		return fmt.Errorf("list Dockerfile build Pods: %w", err)
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		owner := imageBuildPodOwner(pod)
		if owner == nil || workloadPodStopped(pod) {
			continue
		}
		_, known := legacy[owner.UID]
		_, marked := pod.Labels[ImageBuildPodLabel]
		if known || marked {
			ref := Reference{Kind: imageBuildJobKind, Namespace: pod.Namespace, Name: owner.Name}
			result.addFor(ref, &pod.Spec, pod.Namespace, managed)
		}
	}
	return nil
}

func (service *Service) watchImageBuilds(ctx context.Context, queue workqueue.TypedRateLimitingInterface[Reference]) {
	informer := batchinformer.NewFilteredJobInformer(service.kube, settings.Load().Namespaces.Job, 0, cache.Indexers{},
		func(options *metav1.ListOptions) { options.LabelSelector = imageBuildJobSelector })
	enqueue := func(raw any) {
		if wrapped, ok := raw.(cache.DeletedFinalStateUnknown); ok {
			raw = wrapped.Obj
		}
		if job, ok := raw.(*batchv1.Job); ok && isDockerfileBuild(job) {
			queue.Add(Reference{Kind: imageBuildJobKind, Namespace: job.Namespace, Name: job.Name})
		}
	}
	_, err := informer.AddEventHandler(cache.ResourceEventHandlerFuncs{
		AddFunc:    enqueue,
		UpdateFunc: func(_, current any) { enqueue(current) },
		DeleteFunc: enqueue,
	})
	if err != nil {
		klog.Warningf("Idle data reclaim Dockerfile build watch: %v", err)
		return
	}
	informer.RunWithContext(ctx)
}
