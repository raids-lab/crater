package crclient

import (
	"testing"

	v1 "k8s.io/api/core/v1"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/hostclaim"
)

func TestJobAndDeploymentShareHostClaims(t *testing.T) {
	ctx := t.Context()
	k := fake.NewClientBuilder().Build()
	cfg := &config.Config{}
	cfg.Namespaces.Job = "jobs"
	m := &serviceManagerImpl{client: k, reader: k, config: cfg}
	store := hostclaim.Store{Reader: k, Writer: k, Namespace: "jobs"}
	wanted := map[string]hostclaim.Claim{"demo.example.test": {DeploymentKey: "deployment/jobs/demo/instance", PortName: "web"}}
	ticket, err := store.Reserve(ctx, wanted, nil)
	if err != nil {
		t.Fatal(err)
	}
	create := func() error {
		_, err := m.CreateNamedIngress(ctx, nil, nil, &v1.ServicePort{Name: "web", Port: 80}, "example.test", "user", "demo")
		return err
	}
	if b, ok := bizerr.FromError(create()); !ok || b.Code != bizerr.Conflict.IngressHostConflict {
		t.Fatal("job bypassed pending service claim")
	}
	if err := ticket.Finish(ctx, false, ""); err != nil {
		t.Fatal(err)
	}
	if err := create(); err != nil {
		t.Fatal(err)
	}
	if err := store.Change(ctx, func(entries map[string]hostclaim.Claim) error {
		if len(entries) != 0 {
			t.Fatal("job lock should have been released after creation")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, err = store.Reserve(ctx, wanted, nil)
	if b, ok := bizerr.FromError(err); !ok || b.Code != bizerr.Conflict.IngressHostConflict {
		t.Fatal("service bypassed live job ingress")
	}
}
