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
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/util/retry"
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
	return mgr.ensureKthenaNetworking(ctx, serving, req)
}

func (mgr *Service) ensureKthenaNetworking(ctx context.Context, serving *unstructured.Unstructured, req *domain.DeploymentSpec) error {
	reader := mgr.apiReader
	if reader == nil {
		reader = mgr.client
	}
	for _, desired := range kthena.BuildNetworking(serving, req) {
		err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			current := &unstructured.Unstructured{}
			current.SetGroupVersionKind(desired.GroupVersionKind())
			key := client.ObjectKeyFromObject(desired)
			err := reader.Get(ctx, key, current)
			if apierrors.IsNotFound(err) {
				if err = mgr.client.Create(ctx, desired.DeepCopy()); !apierrors.IsAlreadyExists(err) {
					return err
				}
				// Creation and reconciliation can both observe a missing child.
				err = reader.Get(ctx, key, current)
			}
			if err != nil {
				return err
			}
			if !kthena.OwnedBy(current, serving) {
				return apierrors.NewAlreadyExists(schema.GroupResource{Group: desired.GroupVersionKind().Group, Resource: desired.GetKind()}, key.Name)
			}
			base := current.DeepCopy()
			if err := kthena.RepairNetworking(current, desired); err != nil {
				return err
			}
			if reflect.DeepEqual(base.Object["spec"], current.Object["spec"]) {
				return nil
			}
			return mgr.client.Patch(ctx, current, client.MergeFromWithOptions(base, client.MergeFromWithOptimisticLock{}))
		})
		if err != nil {
			return err
		}
	}
	return nil
}
