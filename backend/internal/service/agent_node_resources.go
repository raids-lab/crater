package service

import (
	"context"
	"time"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/fields"
	"k8s.io/client-go/kubernetes"
	podresource "k8s.io/component-helpers/resource"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/utils"
)

type agentNodeResources struct {
	nodes      []v1.Node
	requested  map[string]v1.ResourceList
	workloads  map[string]int
	observedAt time.Time
}

func loadAgentNodeResources(ctx context.Context, kube kubernetes.Interface, name string) (*agentNodeResources, error) {
	if kube == nil {
		return nil, bizerr.ServiceError.ServiceUnavailable.New("Kubernetes node data is unavailable")
	}
	snapshot := &agentNodeResources{
		requested: make(map[string]v1.ResourceList), workloads: make(map[string]int), observedAt: time.Now(),
	}
	options := metav1.ListOptions{}
	if name != "" {
		node, err := kube.CoreV1().Nodes().Get(ctx, name, metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			return nil, bizerr.NotFound.K8sResourceNotFound.New("node not found")
		}
		if err != nil {
			return nil, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "failed to read Kubernetes node")
		}
		snapshot.nodes = []v1.Node{*node}
		options.FieldSelector = fields.OneTermEqualSelector("spec.nodeName", name).String()
	} else {
		nodes, err := kube.CoreV1().Nodes().List(ctx, options)
		if err != nil {
			return nil, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "failed to read Kubernetes nodes")
		}
		snapshot.nodes = nodes.Items
	}
	pods, err := kube.CoreV1().Pods("").List(ctx, options)
	if err != nil {
		return nil, bizerr.ServiceError.ServiceUnavailable.Wrap(err, "failed to read Kubernetes pod requests")
	}
	for index := range pods.Items {
		pod := &pods.Items[index]
		if pod.Spec.NodeName == "" || pod.Status.Phase == v1.PodSucceeded || pod.Status.Phase == v1.PodFailed {
			continue
		}
		snapshot.requested[pod.Spec.NodeName] = utils.SumResources(
			snapshot.requested[pod.Spec.NodeName], podresource.PodRequests(pod, podresource.PodResourcesOptions{}),
		)
		snapshot.workloads[pod.Spec.NodeName]++
	}
	return snapshot, nil
}

func (snapshot *agentNodeResources) nodeCapacity(node *v1.Node) AgentNodeCapacity {
	requested := snapshot.requested[node.Name]
	return AgentNodeCapacity{
		Name: node.Name, Role: agentNodeRole(node), Architecture: node.Status.NodeInfo.Architecture,
		Ready: agentNodeReady(node), Schedulable: !node.Spec.Unschedulable,
		Capacity: agentResourceStrings(node.Status.Capacity), Allocatable: agentResourceStrings(node.Status.Allocatable),
		Requested:          agentResourceStrings(requested),
		EstimatedAvailable: agentResourceStrings(nonNegativeResources(utils.SubtractResource(node.Status.Allocatable, requested))),
		Accelerators:       agentAcceleratorStrings(node.Status.Capacity),
		Workloads:          snapshot.workloads[node.Name], ObservedAt: snapshot.observedAt,
	}
}
