package inference

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"reflect"

	domain "github.com/raids-lab/crater/internal/serving"

	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
)

const kthenaRequestHashAnnotation = "crater.raids.io/request-hash"

func kthenaRequestHash(req *domain.DeploymentSpec) (string, error) {
	// Only user-selected fields determine whether a retry is the same submission.
	if err := req.Validate(); err != nil {
		return "", err
	}
	profile := req.Topology.Roles[0].Entry
	intent := struct {
		Name, CPU, Memory, GPU, GPUModel string
		ModelID                          uint
	}{
		req.Name, profile.CPU, profile.Memory, profile.GPU, profile.GPUModel, req.PlatformModelID,
	}
	raw, err := json.Marshal(intent)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:]), nil
}

func (mgr *Service) reconcileKthenaNetworking(ctx context.Context, serving *unstructured.Unstructured) error {
	if !serving.GetDeletionTimestamp().IsZero() {
		return bizerr.Conflict.ResourceStatusError.New("deployment is being deleted")
	}
	deployment, err := kthena.ReadDeployment(serving)
	if err != nil {
		return err
	}
	req := &domain.DeploymentSpec{
		BackendType: deployment.Engine,
		Layout:      deployment.Layout,
		Port:        deployment.Port,
		ServedModel: deployment.ServedModel,
	}
	for _, desired := range kthena.BuildNetworking(serving, req) {
		current := &unstructured.Unstructured{}
		current.SetGroupVersionKind(desired.GroupVersionKind())
		err := mgr.client.Get(ctx, client.ObjectKeyFromObject(desired), current)
		if apierrors.IsNotFound(err) {
			if err := mgr.client.Create(ctx, desired); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if !kthena.OwnedBy(current, serving) {
			return bizerr.Conflict.ResourceAlreadyExists.New("routing resource is owned by another deployment")
		}
		base := current.DeepCopy()
		if err := kthena.RepairNetworking(current, desired); err != nil {
			return err
		}
		if !reflect.DeepEqual(base.Object["spec"], current.Object["spec"]) {
			if err := mgr.client.Patch(ctx, current, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{})); err != nil {
				return err
			}
		}
	}
	return nil
}
