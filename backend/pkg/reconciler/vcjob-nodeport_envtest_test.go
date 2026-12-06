package reconciler

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	v1 "k8s.io/api/core/v1"
	apiext "k8s.io/apiextensions-apiserver/pkg/apis/apiextensions/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
)

type replaceBeforeDeleteClient struct {
	client.Client
	replacement *v1.Service
}

//nolint:gocyclo // The integration test exercises the complete controller lifecycle.
func TestNodePortServiceEventReconcilesTerminalJob(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to run the Kubernetes API integration test")
	}
	crd := func(group, plural, kind, version string) *apiext.CustomResourceDefinition {
		return &apiext.CustomResourceDefinition{ObjectMeta: metav1.ObjectMeta{Name: plural + "." + group},
			Spec: apiext.CustomResourceDefinitionSpec{Group: group, Scope: apiext.NamespaceScoped,
				Names: apiext.CustomResourceDefinitionNames{Plural: plural, Singular: strings.ToLower(kind), Kind: kind},
				Versions: []apiext.CustomResourceDefinitionVersion{{Name: version, Served: true, Storage: true,
					Schema: &apiext.CustomResourceValidation{OpenAPIV3Schema: &apiext.JSONSchemaProps{Type: "object", XPreserveUnknownFields: ptr.To(true)}}}}}}
	}
	env := &envtest.Environment{CRDs: []*apiext.CustomResourceDefinition{crd("batch.volcano.sh", "jobs", "Job", "v1alpha1"), crd("scheduling.volcano.sh", "podgroups", "PodGroup", "v1beta1")}}
	config, err := env.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Error(err)
		}
	})
	scheme := runtime.NewScheme()
	for _, add := range []func(*runtime.Scheme) error{v1.AddToScheme, batch.AddToScheme, scheduling.AddToScheme} {
		if err := add(scheme); err != nil {
			t.Fatal(err)
		}
	}
	cli, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	ns := &v1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: vcjobTestNamespace}}
	if err := cli.Create(ctx, ns); err != nil {
		t.Fatal(err)
	}
	job := newProfileJob(batch.Failed, time.Now())
	markManagedNodePortJob(job)
	job.UID = ""
	if err := cli.Create(ctx, job); err != nil {
		t.Fatal(err)
	}
	var storedJob batch.Job
	if err := cli.Get(ctx, client.ObjectKeyFromObject(job), &storedJob); err != nil {
		t.Fatal(err)
	}
	if storedJob.Status.State.Phase != batch.Failed {
		t.Fatalf("API server stored job phase %q", storedJob.Status.State.Phase)
	}
	q := useJobProfileDB(t)
	insertProfileJob(t, q, job, time.Time{})
	mgr, err := ctrl.NewManager(config, ctrl.Options{Scheme: scheme, Metrics: metricsserver.Options{BindAddress: "0"}, HealthProbeBindAddress: "0"})
	if err != nil {
		t.Fatal(err)
	}
	r := NewVcJobReconciler(mgr.GetClient(), scheme, &profileCapture{}, kubefake.NewSimpleClientset(), nil)
	if err := r.SetupWithManager(mgr); err != nil {
		t.Fatal(err)
	}
	managerCtx, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- mgr.Start(managerCtx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	// Persisting terminal status proves the initial reconciliation passed its
	// cleanup scan. No Service existed to create a pending Service event.
	deadline := time.Now().Add(20 * time.Second)
	for readProfileJob(t, q, job.Name).Status != batch.Failed {
		if time.Now().After(deadline) {
			t.Fatal("terminal status was not stored")
		}
		time.Sleep(50 * time.Millisecond)
	}
	svc := &v1.Service{ObjectMeta: metav1.ObjectMeta{Name: "late-port", Namespace: job.Namespace,
		OwnerReferences: []metav1.OwnerReference{{APIVersion: batch.SchemeGroupVersion.String(), Kind: "Job", Name: job.Name, UID: job.UID}}},
		Spec: v1.ServiceSpec{Type: v1.ServiceTypeNodePort, Ports: []v1.ServicePort{{Name: "ssh", Port: 22}}}}
	if err := cli.Create(ctx, svc); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(20 * time.Second)
	for {
		err = cli.Get(ctx, client.ObjectKeyFromObject(svc), &v1.Service{})
		if apierrors.IsNotFound(err) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if time.Now().After(deadline) {
			t.Fatal("late NodePort service event did not trigger cleanup")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func (c *replaceBeforeDeleteClient) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	if svc, ok := obj.(*v1.Service); ok && c.replacement != nil {
		if err := c.Client.Delete(ctx, svc); err != nil {
			return err
		}
		if err := c.Create(ctx, c.replacement); err != nil {
			return err
		}
		c.replacement = nil
	}
	return c.Client.Delete(ctx, obj, opts...)
}

//nolint:gocyclo // The integration test covers allocation, release, and concurrent reuse.
func TestNodePortReleaseWithAPIServer(t *testing.T) {
	if os.Getenv("KUBEBUILDER_ASSETS") == "" {
		t.Skip("set KUBEBUILDER_ASSETS to run the Kubernetes API integration test")
	}
	env := &envtest.Environment{}
	config, err := env.Start()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := env.Stop(); err != nil {
			t.Error(err)
		}
	})
	scheme := runtime.NewScheme()
	if err := v1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	cli, err := client.New(config, client.Options{Scheme: scheme})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	ns := &v1.Namespace{ObjectMeta: metav1.ObjectMeta{GenerateName: "nodeport-test-"}}
	if err := cli.Create(ctx, ns); err != nil {
		t.Fatal(err)
	}
	job := &batch.Job{ObjectMeta: metav1.ObjectMeta{Name: "job", Namespace: ns.Name, UID: "test-job-uid"}}
	owner := metav1.OwnerReference{APIVersion: batch.SchemeGroupVersion.String(), Kind: "Job", Name: job.Name, UID: job.UID}
	makeService := func(name string, port int32, refs []metav1.OwnerReference) *v1.Service {
		return &v1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: ns.Name, OwnerReferences: refs},
			Spec: v1.ServiceSpec{Type: v1.ServiceTypeNodePort, Ports: []v1.ServicePort{{Name: "ssh", Port: 22, TargetPort: intstr.FromInt(22), NodePort: port}}}}
	}
	service := makeService("original", 0, []metav1.OwnerReference{owner})
	if err := cli.Create(ctx, service); err != nil {
		t.Fatal(err)
	}
	port := service.Spec.Ports[0].NodePort
	if port == 0 {
		t.Fatal("API server did not allocate a NodePort")
	}
	conflict := makeService("conflict", port, nil)
	if err := cli.Create(ctx, conflict); err == nil {
		t.Fatal("allocated NodePort was not reserved")
	}
	other := makeService("other", 0, nil)
	if err := cli.Create(ctx, other); err != nil {
		t.Fatal(err)
	}
	r := &VcJobReconciler{Client: cli}
	if err := r.releaseJobNodePorts(ctx, job); err != nil {
		t.Fatal(err)
	}
	if err := cli.Get(ctx, types.NamespacedName{Namespace: ns.Name, Name: service.Name}, &v1.Service{}); !apierrors.IsNotFound(err) {
		t.Fatalf("original service should be deleted, got: %v", err)
	}
	if err := cli.Get(ctx, types.NamespacedName{Namespace: ns.Name, Name: other.Name}, &v1.Service{}); err != nil {
		t.Fatalf("unrelated service: %v", err)
	}
	replacement := makeService("replacement", port, nil)
	if err := cli.Create(ctx, replacement); err != nil {
		t.Fatalf("released NodePort %d could not be reused: %v", port, err)
	}

	raced := makeService("raced", 0, []metav1.OwnerReference{owner})
	if err := cli.Create(ctx, raced); err != nil {
		t.Fatal(err)
	}
	newOwner := owner
	newOwner.UID = "recreated-job-uid"
	newService := makeService("raced", 0, []metav1.OwnerReference{newOwner})
	r.Client = &replaceBeforeDeleteClient{Client: cli, replacement: newService}
	if err := r.releaseJobNodePorts(ctx, job); err == nil {
		t.Fatal("expected UID precondition to reject replacement deletion")
	}
	current := &v1.Service{}
	if err := cli.Get(ctx, client.ObjectKeyFromObject(newService), current); err != nil {
		t.Fatal(err)
	}
	if current.UID != newService.UID || current.UID == raced.UID {
		t.Fatalf("replacement was not preserved: old=%s, current=%s", raced.UID, current.UID)
	}
	if err := cli.Delete(ctx, replacement); err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, name := range []string{"concurrent-a", "concurrent-b"} {
		go func() { <-start; results <- cli.Create(ctx, makeService(name, port, nil)) }()
	}
	close(start)
	successes := 0
	for range 2 {
		if err := <-results; err == nil {
			successes++
		} else if !apierrors.IsInvalid(err) {
			t.Fatalf("unexpected allocation error: %v", err)
		}
	}
	if successes != 1 {
		t.Fatalf("concurrent allocations succeeded %d times, want 1", successes)
	}
}
