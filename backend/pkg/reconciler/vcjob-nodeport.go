package reconciler

import (
	"context"
	"fmt"

	v1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/pkg/crclient"
)

const (
	jobOwnerKind = "Job"
	podOwnerKind = "Pod"
)

// nodePortJobRequests ensures a Service created after terminal reconciliation
// triggers another pass. Legacy Services can still be mapped through owners.
func (r *VcJobReconciler) nodePortJobRequests(ctx context.Context, object client.Object) []ctrl.Request {
	svc, ok := object.(*v1.Service)
	if !ok || svc.Spec.Type != v1.ServiceTypeNodePort {
		return nil
	}
	name := svc.Annotations[crclient.AnnotationKeyNodePortJobName]
	if name == "" {
		for _, owner := range svc.OwnerReferences {
			if owner.APIVersion == batch.SchemeGroupVersion.String() && owner.Kind == jobOwnerKind {
				name = owner.Name
				break
			}
			if owner.APIVersion == "v1" && owner.Kind == podOwnerKind {
				var pod v1.Pod
				if err := r.Get(ctx, types.NamespacedName{Namespace: svc.Namespace, Name: owner.Name}, &pod); err != nil || pod.UID != owner.UID {
					continue
				}
				if ref := metav1.GetControllerOf(&pod); ref != nil && ref.APIVersion == batch.SchemeGroupVersion.String() && ref.Kind == jobOwnerKind {
					name = ref.Name
					break
				}
			}
		}
	}
	if name == "" {
		return nil
	}
	return []ctrl.Request{{NamespacedName: types.NamespacedName{Namespace: svc.Namespace, Name: name}}}
}

// releaseJobNodePorts releases ports without deleting the Job or its pods.
// Match the owner UID, not labels or name, so a recreated Job is never affected.
func (r *VcJobReconciler) releaseJobNodePorts(ctx context.Context, job *batch.Job) error {
	var pods v1.PodList
	if err := r.List(ctx, &pods, client.InNamespace(job.Namespace)); err != nil {
		return fmt.Errorf("list pods for job %s: %w", job.Name, err)
	}
	podUIDs := make(map[types.UID]bool)
	for i := range pods.Items {
		if metav1.IsControlledBy(&pods.Items[i], job) {
			podUIDs[pods.Items[i].UID] = true
		}
	}
	var services v1.ServiceList
	if err := r.List(ctx, &services, client.InNamespace(job.Namespace)); err != nil {
		return fmt.Errorf("list services for job %s: %w", job.Name, err)
	}
	for i := range services.Items {
		svc := &services.Items[i]
		if svc.Spec.Type != v1.ServiceTypeNodePort {
			continue
		}
		if !nodePortOwnedByJob(svc, job, podUIDs) {
			continue
		}
		uid := svc.UID
		options := &client.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &uid}}
		if err := r.Delete(ctx, svc, options); err != nil && !k8serrors.IsNotFound(err) {
			return fmt.Errorf("delete NodePort service %s: %w", svc.Name, err)
		}
	}
	return nil
}

func nodePortOwnedByJob(svc *v1.Service, job *batch.Job, podUIDs map[types.UID]bool) bool {
	if job.UID != "" && svc.Annotations[crclient.AnnotationKeyNodePortJobName] == job.Name &&
		svc.Annotations[crclient.AnnotationKeyNodePortJobUID] == string(job.UID) {
		return true
	}
	for _, owner := range svc.OwnerReferences {
		if owner.APIVersion == batch.SchemeGroupVersion.String() && owner.Kind == jobOwnerKind &&
			owner.UID == job.UID && job.UID != "" {
			return true
		}
		if owner.APIVersion == "v1" && owner.Kind == podOwnerKind && owner.UID != "" && podUIDs[owner.UID] {
			return true
		}
	}
	return false
}
