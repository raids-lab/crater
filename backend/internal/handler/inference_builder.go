package handler

import (
	"context"
	"path"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

const (
	kthenaTolerationEffectKey = "effect"
	kthenaSelectorKey         = "key"
	kthenaSelectorOperatorKey = "operator"
)

func (mgr *KthenaMgr) resolveServingModel(ctx context.Context, req *CreateKthenaReq, token util.JWTMessage) error {
	req.Name = strings.TrimSpace(req.Name)
	if errs := validation.IsDNS1123Label(req.Name); len(errs) > 0 {
		return bizerr.BadRequest.ParameterError.New("name must be a valid Kubernetes name with lowercase letters, digits, or hyphens")
	}
	dataset, err := mgr.loadAccessibleModelDataset(ctx, req.PlatformModelID, token)
	if err != nil {
		return err
	}
	req.ModelSubPath = strings.TrimLeft(dataset.URL, "/")
	if req.ModelSubPath == "" || req.ModelSubPath == "." || path.Clean(req.ModelSubPath) != req.ModelSubPath ||
		strings.HasPrefix(req.ModelSubPath, "..") || strings.Contains(req.ModelSubPath, "://") {
		return bizerr.BadRequest.ParameterError.New("platform model storage path is invalid")
	}
	req.ModelPVC = strings.TrimSpace(config.GetConfig().Storage.PVC.ReadWriteMany)
	if req.ModelPVC == "" {
		return bizerr.Conflict.ResourceStatusError.New("platform model storage is not configured")
	}
	req.ModelURI = datasetToKthenaModelURI(dataset)
	req.ServedModel = dataset.Name
	req.CacheURI = datasetModelCacheURI()
	return nil
}

func inferenceMetadata(req *CreateKthenaReq, token util.JWTMessage, namespace string) *unstructured.Unstructured {
	labels := map[string]string{
		inferenceServiceLabelManagedBy: inferenceServiceManagedByValue,
		inferenceServiceLabelUserID:    strconv.FormatUint(uint64(token.UserID), 10),
		inferenceServiceLabelAccountID: strconv.FormatUint(uint64(token.AccountID), 10),
	}
	annotations := map[string]string{
		inferenceServiceAnnotationUsername: token.Username,
		inferenceServiceAnnotationAccount:  token.AccountName,
		inferenceServiceAnnotationSource:   req.ModelSource,
	}
	if req.PlatformModelID > 0 {
		annotations[inferenceServiceAnnotationModelID] = strconv.FormatUint(uint64(req.PlatformModelID), 10)
	}

	obj := &unstructured.Unstructured{}
	obj.SetName(req.Name)
	obj.SetNamespace(namespace)
	obj.SetLabels(labels)
	obj.SetAnnotations(annotations)
	return obj
}

func buildWorkerAffinity(selectors []corev1.NodeSelectorRequirement) map[string]any {
	if len(selectors) == 0 {
		return nil
	}
	expressions := make([]any, 0, len(selectors))
	for _, selector := range selectors {
		values := make([]any, 0, len(selector.Values))
		for _, value := range selector.Values {
			values = append(values, value)
		}
		expressions = append(expressions, map[string]any{
			kthenaSelectorKey:         selector.Key,
			kthenaSelectorOperatorKey: string(selector.Operator),
			"values":                  values,
		})
	}
	return map[string]any{
		"nodeAffinity": map[string]any{
			"requiredDuringSchedulingIgnoredDuringExecution": map[string]any{
				"nodeSelectorTerms": []any{
					map[string]any{
						"matchExpressions": expressions,
					},
				},
			},
		},
	}
}
