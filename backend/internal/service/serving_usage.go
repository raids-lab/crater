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
		replicas := kthena.Replicas(obj)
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
	WorkloadReservation
	servingPodUsage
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
	groupsByUID := kthena.ServingPodGroups(groups.Items)
	reservations := make(map[string]*servingReservation, len(objects))
	reservation := func(namespace, fallback string, labels, annotations map[string]string) *servingReservation {
		id := labels[kthena.PodDeploymentLabel]
		if id == "" {
			id = fallback
		}
		user, account := labels[kthena.UserIDLabel], labels[kthena.AccountIDLabel]
		key := namespace + "/" + user + "/" + account + "/" + id
		if r := reservations[key]; r != nil {
			return r
		}
		userID, _ := strconv.ParseUint(user, 10, 64)
		accountID, _ := strconv.ParseUint(account, 10, 64)
		r := &servingReservation{WorkloadReservation: WorkloadReservation{
			ID: key, Kind: kthena.ServingKind, UserID: uint(userID), AccountID: uint(accountID),
			Queue: annotations[scheduling.QueueNameAnnotationKey],
		}}
		reservations[key] = r
		return r
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if kthena.PodConsumesResources(pod) {
			r := reservation(pod.Namespace, "pod/"+pod.Name, pod.Labels, pod.Annotations)
			r.add(pod)
		}
	}
	for i := range objects {
		obj := &objects[i]
		deployment, err := kthena.ReadDeployment(obj)
		if err != nil {
			return nil, err
		}
		annotations := obj.GetAnnotations()
		r := reservation(obj.GetNamespace(), "serving/"+obj.GetName(), obj.GetLabels(), annotations)
		r.Queue = annotations[scheduling.QueueNameAnnotationKey]
		r.Resources = ServingAdmittedResources(obj, deployment.GroupResources(), groupsByUID[obj.GetUID()])
	}

	result := make([]WorkloadReservation, 0, len(reservations))
	for _, r := range reservations {
		resources, allocated := r.resources(r.Resources)
		if len(resources) > 0 {
			r.Resources, r.Occupied = resources, true
			r.Running, r.Inqueue = len(allocated) > 0, len(allocated) == 0
			result = append(result, r.WorkloadReservation)
		}
	}
	return result, nil
}

// ServingAdmittedResources returns requested capacity already admitted by Volcano.
func ServingAdmittedResources(
	obj *unstructured.Unstructured, groupRequests corev1.ResourceList, groups []*scheduling.PodGroup,
) corev1.ResourceList {
	var admitted int64
	for _, group := range groups {
		if kthena.IsDesiredPodGroup(obj, group) && utils.IsPodGroupAdmitted(group.Status.Phase) {
			admitted++
		}
	}
	if admitted == 0 {
		return nil
	}
	return utils.MultiplyResources(groupRequests, admitted)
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
