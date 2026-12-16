package reclaim

import (
	"context"
	"fmt"
	"path"
	"strings"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/dynamic"
	"k8s.io/client-go/kubernetes"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

type snapshot struct {
	paths  pathIndex
	mounts map[Reference]*pathIndex
}

const (
	volcanoJobKind      = "VolcanoJob"
	volcanoJobNameLabel = "volcano.sh/job-name"
)

var volcanoJobResource = batch.SchemeGroupVersion.WithResource("jobs")

type volumeAddress struct {
	filesystem string
	root       string
}

type claimProjection struct {
	storageRoot string
	claimRoot   string
}

func (projection claimProjection) project(raw string) (string, bool) {
	relative, err := StoragePath(raw)
	if err != nil {
		relative = ""
	}
	return projection.projectRelative(relative)
}

func (projection claimProjection) projectRelative(relative string) (string, bool) {
	absolute := path.Join(projection.claimRoot, relative)
	if absolute == "." {
		absolute = ""
	}
	if !overlaps(absolute, projection.storageRoot) {
		return "", false
	}
	if projection.storageRoot == "" {
		return absolute, true
	}
	if prefix := projection.storageRoot + "/"; strings.HasPrefix(absolute, prefix) {
		return strings.TrimPrefix(absolute, prefix), true
	}
	return "", true
}

func address(volume *v1.PersistentVolume) volumeAddress {
	if csi := volume.Spec.CSI; csi != nil {
		if cluster, filesystem := csi.VolumeAttributes["clusterID"], csi.VolumeAttributes["fsName"]; cluster != "" && filesystem != "" {
			root := csi.VolumeAttributes["rootPath"]
			if root == "" {
				root = csi.VolumeAttributes["subvolumePath"]
			}
			if cleaned, err := StoragePath(root); err == nil && root != "" {
				return volumeAddress{csi.Driver + ":" + cluster + ":" + filesystem, cleaned}
			}
		}
	}
	if nfs := volume.Spec.NFS; nfs != nil && nfs.Server != "" {
		if root, err := StoragePath(nfs.Path); err == nil {
			return volumeAddress{"nfs:" + nfs.Server, root}
		}
	}
	return volumeAddress{}
}

func claimKey(namespace, name string) string { return namespace + "/" + name }

func (service *Service) sharedClaims(ctx context.Context) (map[string]claimProjection, error) {
	cfg := config.GetConfig()
	volumes, err := service.kube.CoreV1().PersistentVolumes().List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	claims, err := service.kube.CoreV1().PersistentVolumeClaims("").List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, err
	}
	addresses := make(map[string]volumeAddress)
	for idx := range volumes.Items {
		volume := &volumes.Items[idx]
		addresses[volume.Name] = address(volume)
	}
	rootKey := claimKey(cfg.Namespaces.Job, cfg.Storage.PVC.ReadWriteMany)
	var root volumeAddress
	for i := range claims.Items {
		claim := &claims.Items[i]
		if claimKey(claim.Namespace, claim.Name) == rootKey {
			root = addresses[claim.Spec.VolumeName]
			break
		}
	}
	if root.filesystem == "" {
		return nil, fmt.Errorf("cannot identify the backing filesystem of %s", rootKey)
	}
	managed := make(map[string]claimProjection)
	for i := range claims.Items {
		claim := &claims.Items[i]
		candidate := addresses[claim.Spec.VolumeName]
		if candidate.filesystem == root.filesystem && overlaps(candidate.root, root.root) {
			managed[claimKey(claim.Namespace, claim.Name)] = claimProjection{storageRoot: root.root, claimRoot: candidate.root}
		}
	}
	if readOnly := cfg.Storage.PVC.ReadOnlyMany; readOnly != nil && *readOnly != "" {
		projection, exists := managed[claimKey(cfg.Namespaces.Job, *readOnly)]
		if !exists || projection.claimRoot != projection.storageRoot {
			return nil, fmt.Errorf("read-only claim does not resolve to the shared storage root")
		}
	}
	return managed, nil
}

func (service *Service) scan(ctx context.Context) (*snapshot, error) {
	managed, err := service.sharedClaims(ctx)
	if err != nil {
		return nil, err
	}
	result := &snapshot{mounts: make(map[Reference]*pathIndex)}
	ns := config.GetConfig().Namespaces.Job
	if err := result.scanDeployments(ctx, service.kube, ns, managed); err != nil {
		return nil, err
	}
	if err := result.scanDeploymentPods(ctx, service.kube, ns, managed); err != nil {
		return nil, err
	}
	if err := result.scanVolcanoJobs(ctx, service.dynamic, managed); err != nil {
		return nil, err
	}
	if err := result.scanVolcanoPods(ctx, service.kube, managed); err != nil {
		return nil, err
	}
	if err := result.scanImageBuilds(ctx, service.kube, config.GetConfig().Namespaces.Job, managed); err != nil {
		return nil, err
	}
	return result, nil
}

func (result *snapshot) indexFor(ref Reference) *pathIndex {
	if result.mounts[ref] == nil {
		if result.mounts == nil {
			result.mounts = make(map[Reference]*pathIndex)
		}
		result.mounts[ref] = &pathIndex{}
	}
	return result.mounts[ref]
}

func (result *snapshot) addFor(
	ref Reference, spec *v1.PodSpec, namespace string, managed map[string]claimProjection,
) {
	for _, relative := range mapPodPaths(spec, func(claim, subPath string) (string, bool) {
		projection, exists := managed[claimKey(namespace, claim)]
		if !exists {
			return "", false
		}
		if ref.Kind == imageBuildJobKind {
			// Build contexts can include paths outside the managed repository tree.
			relative, _ := util.NormalizeResourcePath(subPath)
			return projection.projectRelative(relative)
		}
		return projection.project(subPath)
	}) {
		result.paths.add(relative)
		result.indexFor(ref).add(relative)
	}
}

func (result *snapshot) scanVolcanoJobs(ctx context.Context, client dynamic.Interface, managed map[string]claimProjection) error {
	items, err := client.Resource(volcanoJobResource).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("list Volcano Jobs: %w", err)
	}
	for _, item := range items.Items {
		if volcanoJobFinished(&item) {
			continue
		}
		ref := Reference{Kind: volcanoJobKind, Namespace: item.GetNamespace(), Name: item.GetName()}
		var job batch.Job
		if err := runtime.DefaultUnstructuredConverter.FromUnstructured(item.Object, &job); err != nil || len(job.Spec.Tasks) == 0 {
			// 无法解析尚未结束的作业时保守保护整卷，避免漏掉挂载。
			result.paths.add("")
			result.indexFor(ref).add("")
			continue
		}
		for i := range job.Spec.Tasks {
			task := &job.Spec.Tasks[i]
			if len(task.Template.Spec.Containers) == 0 {
				result.paths.add("")
				result.indexFor(ref).add("")
				continue
			}
			result.addFor(ref, &task.Template.Spec, ref.Namespace, managed)
		}
	}
	return nil
}

// A terminating Pod can still use storage after its Volcano Job reaches a terminal phase or disappears.
func (result *snapshot) scanVolcanoPods(ctx context.Context, client kubernetes.Interface, managed map[string]claimProjection) error {
	pods, err := client.CoreV1().Pods(metav1.NamespaceAll).List(ctx, metav1.ListOptions{LabelSelector: volcanoJobNameLabel})
	if err != nil {
		return fmt.Errorf("list Volcano workload Pods: %w", err)
	}
	for i := range pods.Items {
		pod := &pods.Items[i]
		if workloadPodStopped(pod) {
			continue
		}
		for j := range pod.OwnerReferences {
			ref := volcanoPodOwner(pod.Namespace, &pod.OwnerReferences[j])
			if ref.Kind == volcanoJobKind {
				result.addFor(ref, &pod.Spec, pod.Namespace, managed)
				break
			}
		}
	}
	return nil
}

func workloadPodStopped(pod *v1.Pod) bool {
	return pod.DeletionTimestamp == nil && (pod.Status.Phase == v1.PodSucceeded || pod.Status.Phase == v1.PodFailed)
}

func volcanoJobFinished(obj *unstructured.Unstructured) bool {
	phase, _, _ := unstructured.NestedString(obj.Object, "status", "state", "phase")
	return phase == string(batch.Completed) || phase == string(batch.Failed) ||
		phase == string(batch.Terminated) || phase == string(batch.Aborted)
}
