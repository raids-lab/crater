package service

import (
	"context"
	"strconv"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/pkg/utils"
)

func (s *QueueQuotaService) SetServingClient(c client.Reader, namespace string) {
	s.servingClient, s.servingNamespace = c, namespace
}

func (s *QueueQuotaService) servingSubmissionCount(ctx context.Context, userID, accountID uint) (int64, error) {
	if s.servingClient == nil {
		return 0, nil
	}
	objects, err := kthena.ListDeployments(ctx, s.servingClient, s.servingNamespace, client.MatchingLabels{
		kthena.UserIDLabel:    strconv.FormatUint(uint64(userID), 10),
		kthena.AccountIDLabel: strconv.FormatUint(uint64(accountID), 10),
		kthena.ManagedByLabel: kthena.ManagedByValue,
	})
	if err != nil && !kthena.APIAbsent(err) {
		return 0, err
	}
	var count int64
	for i := range objects {
		obj := &objects[i]
		replicas, _, _ := unstructured.NestedInt64(obj.Object, "spec", "replicas")
		if obj.GetDeletionTimestamp().IsZero() &&
			(replicas > 0 || obj.GetAnnotations()[kthena.QueuedReplicasAnnotation] != "") {
			count++
		}
	}
	return count, nil
}

type servingPodUsage struct {
	active, terminating corev1.ResourceList
}

type servingReservation struct {
	queue             string
	userID, accountID uint
	resources         corev1.ResourceList
}

// Reserve max(admitted desired, active Pods) plus terminating Pods, which cannot serve
// as replacements for new replicas.
// Pods survive asynchronous scale-down and owner deletion; their allocation must
// remain visible to admission until Kubernetes has actually released it.
func (s *QueueQuotaService) servingUsage(ctx context.Context, userID, accountID uint) ([]WorkloadReservation, error) {
	if s.servingClient == nil {
		return nil, nil
	}
	labels := client.MatchingLabels{
		kthena.UserIDLabel:    strconv.FormatUint(uint64(userID), 10),
		kthena.AccountIDLabel: strconv.FormatUint(uint64(accountID), 10),
		kthena.ManagedByLabel: kthena.ManagedByValue,
	}
	objects, err := kthena.ListDeployments(ctx, s.servingClient, s.servingNamespace, labels)
	if err != nil && !kthena.APIAbsent(err) {
		return nil, err
	}
	pods := &corev1.PodList{}
	if err := s.servingClient.List(ctx, pods, client.InNamespace(s.servingNamespace), labels); err != nil {
		return nil, err
	}
	groups := &scheduling.PodGroupList{}
	if err := s.servingClient.List(ctx, groups, client.InNamespace(s.servingNamespace)); err != nil {
		return nil, err
	}
	return BuildServingQuotaReservations(objects, pods, groups)
}

// BuildServingQuotaReservations merges admitted serving groups and allocated Pods without double counting.
func BuildServingQuotaReservations(objects []unstructured.Unstructured, pods *corev1.PodList,
	groups *scheduling.PodGroupList) ([]WorkloadReservation, error) {
	reservations, live := liveServingReservations(pods)
	for i := range objects {
		obj := &objects[i]
		d, err := kthena.ReadDeployment(obj)
		if err != nil {
			return nil, err
		}
		desired := ServingAdmittedResources(obj, d.GroupResources(), groups.Items)
		key := servingReservationKey(obj.GetNamespace(), obj.GetLabels(), "serving/"+obj.GetName())
		userID, _ := strconv.ParseUint(obj.GetLabels()[kthena.UserIDLabel], 10, 64)
		accountID, _ := strconv.ParseUint(obj.GetLabels()[kthena.AccountIDLabel], 10, 64)
		reservations[key] = &servingReservation{
			queue:  obj.GetAnnotations()[scheduling.QueueNameAnnotationKey],
			userID: uint(userID), accountID: uint(accountID),
			resources: desired,
		}
	}
	return mergeServingReservations(reservations, live), nil
}

func servingReservationKey(namespace string, labels map[string]string, fallback string) string {
	key := labels[kthena.PodDeploymentLabel]
	if key == "" {
		key = fallback
	}
	return namespace + "/" + labels[kthena.UserIDLabel] + "/" + labels[kthena.AccountIDLabel] + "/" + key
}

func liveServingReservations(pods *corev1.PodList) (reservations map[string]*servingReservation, live map[string]*servingPodUsage) {
	reservations = map[string]*servingReservation{}
	live = map[string]*servingPodUsage{}
	for i := range pods.Items {
		p := &pods.Items[i]
		if !kthena.PodConsumesResources(p) {
			continue
		}
		key := servingReservationKey(p.Namespace, p.Labels, "pod/"+p.Name)
		if live[key] == nil {
			live[key] = &servingPodUsage{active: corev1.ResourceList{}, terminating: corev1.ResourceList{}}
		}
		live[key].add(p)
		userID, _ := strconv.ParseUint(p.Labels[kthena.UserIDLabel], 10, 64)
		accountID, _ := strconv.ParseUint(p.Labels[kthena.AccountIDLabel], 10, 64)
		reservations[key] = &servingReservation{queue: p.Annotations[scheduling.QueueNameAnnotationKey],
			userID: uint(userID), accountID: uint(accountID)}
	}
	return reservations, live
}

func mergeServingReservations(
	reservations map[string]*servingReservation,
	live map[string]*servingPodUsage,
) []WorkloadReservation {
	jobs := make([]WorkloadReservation, 0, len(reservations))
	for key, reservation := range reservations {
		pods := live[key]
		if pods == nil {
			pods = &servingPodUsage{}
		}
		resources, allocation := pods.resources(reservation.resources)
		if len(resources) == 0 {
			continue
		}
		allocated := len(allocation) > 0
		jobs = append(jobs, WorkloadReservation{
			ID: key, Kind: kthena.ServingKind, UserID: reservation.userID, AccountID: reservation.accountID,
			Queue: reservation.queue, Occupied: true, Running: allocated, Inqueue: !allocated, Resources: resources,
		})
	}
	return jobs
}

// ServingAdmittedResources returns requested capacity already admitted by Volcano.
func ServingAdmittedResources(
	obj *unstructured.Unstructured, groupRequests corev1.ResourceList, groups []scheduling.PodGroup,
) corev1.ResourceList {
	result := corev1.ResourceList{}
	for i := range groups {
		group := &groups[i]
		if kthena.IsDesiredPodGroup(obj, group) && utils.IsPodGroupAdmitted(group.Status.Phase) {
			result = utils.SumResources(result, groupRequests)
		}
	}
	return result
}

// ServingResources returns quota occupancy and actual node allocation for a deployment.
func ServingResources(admitted corev1.ResourceList, pods []*corev1.Pod) (quota, allocated corev1.ResourceList) {
	usage := servingPodUsage{active: corev1.ResourceList{}, terminating: corev1.ResourceList{}}
	for _, pod := range pods {
		if kthena.PodConsumesResources(pod) {
			usage.add(pod)
		}
	}
	return usage.resources(admitted)
}

func (p *servingPodUsage) add(pod *corev1.Pod) {
	if pod.DeletionTimestamp.IsZero() {
		p.active = utils.SumResources(p.active, kthena.PodRequests(&pod.Spec))
	} else {
		p.terminating = utils.SumResources(p.terminating, kthena.PodRequests(&pod.Spec))
	}
}

func (p *servingPodUsage) resources(admitted corev1.ResourceList) (quota, allocated corev1.ResourceList) {
	quota = corev1.ResourceList{}
	for k, q := range admitted {
		quota[k] = q
	}
	for k, q := range p.active {
		if value := quota[k]; q.Cmp(value) > 0 {
			quota[k] = q
		}
	}
	return utils.SumResources(quota, p.terminating), utils.SumResources(p.active, p.terminating)
}
