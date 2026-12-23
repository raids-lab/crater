package workload

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/util/retry"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service/workloadlock"
	"github.com/raids-lab/crater/pkg/config"
)

const (
	ManagedBy      = "crater.raids.io/managed-by"
	Managed        = "custom-service"
	Instance       = "crater.raids.io/service-instance"
	User           = "crater.raids.io/user-id"
	Account        = "crater.raids.io/account-id"
	Queue          = "crater.raids.io/queue"
	Name           = "crater.raids.io/service-name"
	LedgerName     = "crater-workload-reservations"
	Pending        = "pending"
	Unknown        = "unknown"
	Cooldown       = "cooldown"
	CooldownPeriod = 65 * time.Second
	Lease          = 30 * time.Second
	ledgerData     = "reservations.json"
)

type Reservation struct {
	Key           string          `json:"workloadKey"`
	AccountID     uint            `json:"accountID"`
	UserID        uint            `json:"userID"`
	Queue         string          `json:"queue"`
	Op            string          `json:"opType"`
	Generation    int64           `json:"targetGeneration"`
	Resources     v1.ResourceList `json:"resources"`
	State         string          `json:"state"`
	LeaseUntil    time.Time       `json:"leaseUntil"`
	CooldownUntil time.Time       `json:"scaleDownCooldownUntil"`
	BaseRV        string          `json:"baseResourceVersion,omitempty"`
	RequestID     string          `json:"requestId,omitempty"`
}

type Store struct {
	Reader    client.Reader
	Writer    client.Writer
	Namespace string
}

func ID(raw string) uint {
	n, err := strconv.ParseUint(raw, 10, 64)
	if err != nil {
		return 0
	}
	return uint(n)
}

func DeploymentKey(d *apps.Deployment) string {
	return "deployment/" + d.Namespace + "/" + d.Name + "/" + d.Labels[Instance]
}

func (s Store) read(ctx context.Context) (*v1.ConfigMap, map[string]Reservation, error) {
	cm := &v1.ConfigMap{}
	items := make(map[string]Reservation)
	key := client.ObjectKey{Namespace: s.Namespace, Name: LedgerName}
	err := s.Reader.Get(ctx, key, cm)
	if apierrors.IsNotFound(err) {
		cm.ObjectMeta = metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace, Labels: map[string]string{ManagedBy: Managed}}
		cm.Data = make(map[string]string)
		return cm, items, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if cm.Labels[ManagedBy] != Managed {
		return nil, nil, bizerr.Internal.ServiceError.New("reservation ConfigMap has an unexpected owner")
	}
	if err := json.Unmarshal([]byte(cm.Data[ledgerData]), &items); err != nil || items == nil {
		return nil, nil, bizerr.Internal.ServiceError.New("invalid workload reservations")
	}
	for k := range items {
		v := items[k]
		if k != v.Key || v.UserID == 0 || v.AccountID == 0 || len(strings.Split(k, "/")) != 4 {
			return nil, nil, bizerr.Internal.ServiceError.New("invalid workload reservation identity")
		}
	}
	return cm, items, nil
}

func (s Store) List(ctx context.Context) (map[string]Reservation, error) {
	_, items, err := s.read(ctx)
	return items, err
}

// Mutations on different owners race on one ConfigMap. Always re-read its
// resourceVersion and merge just the locked instance on a CAS conflict.
func (s Store) Change(ctx context.Context, key string, fn func(*Reservation) *Reservation) error {
	return retry.OnError(retry.DefaultRetry, func(err error) bool {
		return apierrors.IsConflict(err) || apierrors.IsAlreadyExists(err)
	}, func() error {
		cm, items, err := s.read(ctx)
		if err != nil {
			return err
		}
		prev, exists := items[key]
		if next := fn(&prev); next != nil {
			items[key] = *next
		} else if exists {
			delete(items, key)
		} else {
			return nil
		}
		data, err := json.Marshal(items)
		if err != nil {
			return err
		}
		cm.Data[ledgerData] = string(data)
		if cm.ResourceVersion == "" {
			return s.Writer.Create(ctx, cm)
		}
		return s.Writer.Update(ctx, cm)
	})
}

func (s Store) Put(ctx context.Context, item *Reservation) error {
	return s.Change(ctx, item.Key, func(old *Reservation) *Reservation {
		if old.CooldownUntil.After(item.CooldownUntil) {
			item.CooldownUntil = old.CooldownUntil
		}
		return item
	})
}

func GuardDelete(ctx context.Context, r client.Reader, aid, uid uint, fn func() error) error {
	return workloadlock.With(ctx, aid, uid, func() error {
		ns := config.GetConfig().Namespaces.Job
		var list apps.DeploymentList
		selector := client.MatchingLabels{ManagedBy: Managed}
		if aid != 0 {
			selector[Account] = fmt.Sprint(aid)
		}
		if uid != 0 {
			selector[User] = fmt.Sprint(uid)
		}
		if err := r.List(ctx, &list, client.InNamespace(ns), selector); err != nil {
			return readError(err)
		}
		if len(list.Items) != 0 {
			return dependencyError()
		}
		entries, err := (Store{Reader: r, Namespace: ns}).List(ctx)
		if err != nil {
			return readError(err)
		}
		for key := range entries {
			e := entries[key]
			if strings.HasPrefix(e.Key, "deployment/") && (aid == 0 || aid == e.AccountID) && (uid == 0 || uid == e.UserID) {
				return dependencyError()
			}
		}
		return fn()
	})
}

func readError(err error) error {
	return bizerr.Internal.K8sServiceError.Wrap(err, "Could not verify online service usage")
}

func dependencyError() error {
	return bizerr.Conflict.DependencyConflict.New("Delete dependent online services and wait for their reservations to settle")
}
