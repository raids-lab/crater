package inference

import (
	"context"
	"strconv"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/util"
)

// CallableDeployment is the only deployment information visible to shared callers.
type CallableDeployment struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	ServedModel string `json:"servedModel"`
	Phase       string `json:"phase"`
	Endpoint    string `json:"endpoint"`
}

var publicAccountLabel = strconv.FormatUint(uint64(model.DefaultAccountID), 10)

func (s *Service) ListShared(ctx context.Context, token util.JWTMessage) ([]CallableDeployment, error) {
	result := []CallableDeployment{}
	if token.AccountID != model.DefaultAccountID {
		return result, nil
	}
	labels := client.MatchingLabels{kthena.AccountIDLabel: publicAccountLabel, kthena.SharedCallLabel: kthena.SharedCallValue}
	items, err := s.listObjects(ctx, labels)
	if err != nil {
		return nil, err
	}
	// The sharing grant lives on the root only; children retain deployment ownership labels.
	rows, err := s.summarizeDeployments(ctx, items, client.MatchingLabels{kthena.AccountIDLabel: publicAccountLabel})
	if err != nil {
		return nil, err
	}
	for i := range rows {
		row := &rows[i]
		item := CallableDeployment{ID: row.ID, Name: row.Name, ServedModel: row.ServedModel, Phase: row.Phase}
		if row.Phase == kthenaPhaseReady {
			item.Endpoint = row.Access.ProxyBaseURL
		}
		result = append(result, item)
	}
	return result, nil
}

// SetShared is called by the platform administrator route.
func (s *Service) SetShared(ctx context.Context, obj *unstructured.Unstructured, shared bool) error {
	return s.updateDeployment(ctx, obj, func(current *unstructured.Unstructured) (bool, error) {
		labels := current.GetLabels()
		if labels[kthena.AccountIDLabel] != publicAccountLabel {
			return false, bizerr.BadRequest.ParameterError.New("only public account deployments can be shared")
		}
		if (labels[kthena.SharedCallLabel] == kthena.SharedCallValue) == shared {
			return false, nil
		}
		if shared {
			labels[kthena.SharedCallLabel] = kthena.SharedCallValue
		} else {
			delete(labels, kthena.SharedCallLabel)
		}
		current.SetLabels(labels)
		return true, nil
	})
}

func (s *Service) lookupCallable(ctx context.Context, id string, token util.JWTMessage) (*unstructured.Unstructured, error) {
	obj, err := s.Lookup(ctx, id, nil)
	if err != nil {
		return nil, err
	}
	labels := obj.GetLabels()
	owner := labels[kthena.AccountIDLabel] == strconv.FormatUint(uint64(token.AccountID), 10) &&
		labels[kthena.UserIDLabel] == strconv.FormatUint(uint64(token.UserID), 10)
	shared := token.AccountID == model.DefaultAccountID &&
		labels[kthena.AccountIDLabel] == publicAccountLabel && labels[kthena.SharedCallLabel] == kthena.SharedCallValue
	if !owner && !shared {
		return nil, bizerr.NotFound.K8sResourceNotFound.New("inference service not found")
	}
	return obj, nil
}
