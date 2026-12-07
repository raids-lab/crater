package reclaim

import (
	"context"
	"fmt"
	"time"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/dynamic/dynamicinformer"
	"k8s.io/client-go/tools/cache"
	"k8s.io/client-go/util/workqueue"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/internal/kthena"
)

var modelServingResource = kthena.ServingGVK.GroupVersion().WithResource("modelservings")

func BeginModelServing(ctx context.Context, obj *unstructured.Unstructured, claim, subpath string) (Reservation, error) {
	if storageKey() == "" || !configuredSharedClaim(claim) {
		return Reservation{}, nil
	}
	return BeginUse(ctx, Reference{Kind: kthena.ServingKind, Namespace: obj.GetNamespace(), Name: obj.GetName()}, subpath)
}
func servingStorageReleased(obj *unstructured.Unstructured) bool {
	replicas, found, err := unstructured.NestedInt64(obj.Object, "spec", "replicas")
	return obj.GetDeletionTimestamp() != nil ||
		(err == nil && found && replicas == 0 && obj.GetAnnotations()[kthena.QueuedReplicasAnnotation] == "")
}
func (result *snapshot) scanModelServings(ctx context.Context, s *Service, managed map[string]claimProjection) error {
	selector := labels.Set{kthena.ManagedByLabel: kthena.ManagedByValue}.AsSelector().String()
	opts := metav1.ListOptions{LabelSelector: selector}
	objects, err := s.dynamic.Resource(modelServingResource).List(ctx, opts)
	if err != nil && !apierrors.IsNotFound(err) {
		return fmt.Errorf("list ModelServings: %w", err)
	}
	if err == nil {
		for i := range objects.Items {
			obj := &objects.Items[i]
			if !kthena.IsNative(obj) || servingStorageReleased(obj) {
				continue
			}
			ref := Reference{Kind: kthena.ServingKind, Namespace: obj.GetNamespace(), Name: obj.GetName()}
			d, err := kthena.ReadDeployment(obj)
			if err != nil {
				result.paths.add("")
				result.indexFor(ref).add("")
				continue
			}
			for j := range d.Roles {
				role := &d.Roles[j]
				result.addFor(ref, &role.Entry, ref.Namespace, managed)
				if role.NodesPerInstance > 1 {
					result.addFor(ref, &role.Worker, ref.Namespace, managed)
				}
			}
		}
	}
	pods, err := s.kube.CoreV1().Pods(metav1.NamespaceAll).List(ctx, opts)
	if err != nil {
		return err
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if workloadPodStopped(pod) {
			continue
		}
		ref := Reference{Kind: kthena.ServingKind, Namespace: pod.Namespace, Name: pod.Labels[kthena.ServingNameLabel]}
		result.addFor(ref, &pod.Spec, pod.Namespace, managed)
	}
	return nil
}

// Start watching when the optional CRD appears, including after a backend restart.
func (s *Service) watchModelServings(ctx context.Context, queue workqueue.TypedRateLimitingInterface[Reference]) {
	err := wait.PollUntilContextCancel(ctx, time.Minute, true, func(ctx context.Context) (bool, error) {
		_, err := s.dynamic.Resource(modelServingResource).List(ctx, metav1.ListOptions{Limit: 1})
		if err != nil && !apierrors.IsNotFound(err) {
			klog.Warningf("discover ModelServing reclaim watch: %v", err)
		}
		return err == nil, nil
	})
	if err != nil {
		return
	}
	factory := dynamicinformer.NewFilteredDynamicSharedInformerFactory(s.dynamic, 0, metav1.NamespaceAll, func(o *metav1.ListOptions) {
		o.LabelSelector = labels.Set{kthena.ManagedByLabel: kthena.ManagedByValue}.AsSelector().String()
	})
	enqueue := func(raw any) {
		if deleted, ok := raw.(cache.DeletedFinalStateUnknown); ok {
			raw = deleted.Obj
		}
		if obj, ok := raw.(*unstructured.Unstructured); ok {
			queue.Add(Reference{Kind: kthena.ServingKind, Namespace: obj.GetNamespace(), Name: obj.GetName()})
		}
	}
	_, err = factory.ForResource(modelServingResource).
		Informer().
		AddEventHandler(cache.ResourceEventHandlerFuncs{AddFunc: enqueue, UpdateFunc: func(_, obj any) { enqueue(obj) }, DeleteFunc: enqueue})
	if err != nil {
		klog.Warningf("watch ModelServings for reclaim: %v", err)
		return
	}
	factory.Start(ctx.Done())
}
