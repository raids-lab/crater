package reconciler

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/raids-lab/crater/dao/model"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/pkg/crclient"
	"gorm.io/datatypes"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
)

func TestReleaseJobNodePorts(t *testing.T) {
	job := vcjobWithPhase(batch.Failed)
	service := func(name string, kind v1.ServiceType, owner types.UID) *v1.Service {
		return &v1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: job.Namespace, UID: types.UID(name),
			OwnerReferences: []metav1.OwnerReference{{APIVersion: batch.SchemeGroupVersion.String(), Kind: "Job", UID: owner}}},
			Spec: v1.ServiceSpec{Type: kind}}
	}
	pod := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod", Namespace: job.Namespace, UID: "pod-uid",
		OwnerReferences: []metav1.OwnerReference{{APIVersion: batch.SchemeGroupVersion.String(), Kind: "Job", UID: job.UID, Controller: ptr.To(true)}}}}
	podService := service("pod-service", v1.ServiceTypeNodePort, pod.UID)
	podService.OwnerReferences[0].APIVersion = v1.SchemeGroupVersion.String()
	podService.OwnerReferences[0].Kind = "Pod"
	r := reconcilerWith(pod, podService, service("owned", v1.ServiceTypeNodePort, job.UID),
		service("other", v1.ServiceTypeNodePort, "other-uid"), service("ingress", v1.ServiceTypeClusterIP, job.UID))
	ctx := context.Background()
	for i := 0; i < 2; i++ {
		if err := r.releaseJobNodePorts(ctx, job); err != nil {
			t.Fatal(err)
		}
	}
	var services v1.ServiceList
	if err := r.List(ctx, &services, client.InNamespace(job.Namespace)); err != nil {
		t.Fatal(err)
	}
	if len(services.Items) != 2 {
		t.Fatalf("remaining services: %v", services.Items)
	}
	for _, svc := range services.Items {
		if svc.Name == "owned" || svc.Name == "pod-service" {
			t.Fatal("owned NodePort was not deleted")
		}
	}
}

func nodePortForJob(name string, job *batch.Job) *v1.Service {
	return &v1.Service{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: job.Namespace, UID: types.UID(name),
		OwnerReferences: []metav1.OwnerReference{{APIVersion: batch.SchemeGroupVersion.String(), Kind: "Job", Name: job.Name, UID: job.UID}}},
		Spec: v1.ServiceSpec{Type: v1.ServiceTypeNodePort}}
}

func markManagedNodePortJob(job *batch.Job) {
	job.Labels = map[string]string{crclient.LabelKeyTaskUser: "alice", crclient.LabelKeyTaskType: "custom"}
	job.Annotations = map[string]string{vcjobservice.AnnotationKeyUserID: "1"}
}

func TestNodePortCleanupOnJobPhase(t *testing.T) {
	for _, tc := range []struct {
		phase    batch.JobPhase
		terminal bool
	}{
		{batch.Completed, true}, {batch.Failed, true}, {batch.Aborted, true}, {batch.Terminated, true},
		{batch.Pending, false}, {batch.Running, false}, {batch.Completing, false}, {batch.Terminating, false},
	} {
		t.Run(string(tc.phase), func(t *testing.T) {
			q := useJobProfileDB(t)
			job := newProfileJob(tc.phase, time.Now())
			markManagedNodePortJob(job)
			insertProfileJob(t, q, job, time.Time{})
			svc := nodePortForJob("port", job)
			r := newJobProfileReconciler(t, &profileCapture{}, job, svc)
			if _, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: client.ObjectKeyFromObject(job)}); err != nil {
				t.Fatal(err)
			}
			err := r.Get(t.Context(), client.ObjectKeyFromObject(svc), &v1.Service{})
			if tc.terminal && !apierrors.IsNotFound(err) {
				t.Fatalf("terminal service not deleted: %v", err)
			}
			if !tc.terminal && err != nil {
				t.Fatalf("nonterminal service missing: %v", err)
			}
		})
	}
}

type failFirstDeleteClient struct {
	client.Client
	calls int
}

var errNodePortDelete = errors.New("injected NodePort deletion failure")

func (c *failFirstDeleteClient) Delete(ctx context.Context, obj client.Object, opts ...client.DeleteOption) error {
	if _, ok := obj.(*v1.Service); ok {
		c.calls++
		if c.calls == 1 {
			return errNodePortDelete
		}
	}
	return c.Client.Delete(ctx, obj, opts...)
}

func TestNodePortCleanupRetry(t *testing.T) {
	q := useJobProfileDB(t)
	job := newProfileJob(batch.Failed, time.Now())
	markManagedNodePortJob(job)
	insertProfileJob(t, q, job, time.Time{})
	order := &model.ApprovalOrder{Name: job.Name, Type: model.ApprovalOrderTypeJob, Status: model.ApprovalOrderStatusPending}
	if err := q.ApprovalOrder.WithContext(t.Context()).Create(order); err != nil {
		t.Fatal(err)
	}
	svc := nodePortForJob("port", job)
	r := newJobProfileReconciler(t, &profileCapture{}, job, svc)
	wrapped := &failFirstDeleteClient{Client: r.Client}
	r.Client = wrapped
	req := ctrl.Request{NamespacedName: client.ObjectKeyFromObject(job)}
	if _, err := r.Reconcile(t.Context(), req); !errors.Is(err, errNodePortDelete) {
		t.Fatalf("first reconcile error: %v", err)
	}
	if err := r.Get(t.Context(), client.ObjectKeyFromObject(svc), &v1.Service{}); err != nil {
		t.Fatal(err)
	}
	if status := readProfileJob(t, q, job.Name).Status; status != batch.Failed {
		t.Fatalf("status after cleanup failure = %s", status)
	}
	updated, err := q.ApprovalOrder.WithContext(t.Context()).Where(q.ApprovalOrder.ID.Eq(order.ID)).First()
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != model.ApprovalOrderStatusCancelled {
		t.Fatalf("approval status after cleanup failure = %s", updated.Status)
	}
	if _, err := r.Reconcile(t.Context(), req); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(t.Context(), client.ObjectKeyFromObject(svc), &v1.Service{}); !apierrors.IsNotFound(err) {
		t.Fatalf("retry did not delete service: %v", err)
	}
}

func TestNodePortCleanupScope(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(*batch.Job, *model.Job)
	}{
		{"different namespace", func(j *batch.Job, _ *model.Job) { j.Namespace = "other" }},
		{"external job without labels", func(j *batch.Job, _ *model.Job) { j.Labels = nil; j.Annotations = nil }},
		{"different user", func(_ *batch.Job, r *model.Job) { r.UserID = 2 }},
		{"different type", func(_ *batch.Job, r *model.Job) { r.JobType = model.JobTypeJupyter }},
		{"different stored UID", func(j *batch.Job, r *model.Job) {
			stored := j.DeepCopy()
			stored.UID = "old-uid"
			r.Attributes = datatypes.NewJSONType(stored)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			job := newProfileJob(batch.Failed, time.Now())
			markManagedNodePortJob(job)
			record := &model.Job{JobName: job.Name, UserID: 1, JobType: model.JobTypeCustom}
			tc.mutate(job, record)
			svc := nodePortForJob("keep", job)
			r := reconcilerWith(svc)
			if err := r.cleanupTerminalJobNodePorts(t.Context(), job, record); err != nil {
				t.Fatal(err)
			}
			if err := r.Get(t.Context(), client.ObjectKeyFromObject(svc), &v1.Service{}); err != nil {
				t.Fatalf("unrelated service removed: %v", err)
			}
		})
	}
}

func TestNodePortCleanupLegacyRecordUID(t *testing.T) {
	job := newProfileJob(batch.Failed, time.Now())
	record := &model.Job{JobName: job.Name, Attributes: datatypes.NewJSONType(job.DeepCopy())}
	svc := nodePortForJob("port", job)
	r := reconcilerWith(svc)
	if err := r.cleanupTerminalJobNodePorts(t.Context(), job, record); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(t.Context(), client.ObjectKeyFromObject(svc), &v1.Service{}); !apierrors.IsNotFound(err) {
		t.Fatalf("legacy job with matching UID should be cleaned: %v", err)
	}
}

func TestNodePortJobGetFailureRetries(t *testing.T) {
	lookupErr := errors.New("transient API failure")
	r := &VcJobReconciler{Client: failingGetClient{err: lookupErr}}
	_, err := r.Reconcile(t.Context(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "job", Namespace: "work"}})
	if !errors.Is(err, lookupErr) {
		t.Fatalf("expected retryable lookup error, got %v", err)
	}
}

func TestNodePortCleanupPreservesRecreatedJob(t *testing.T) {
	oldJob := vcjobWithPhase(batch.Failed)
	newJob := oldJob.DeepCopy()
	newJob.UID = "new-job-uid"
	oldSvc := nodePortForJob("old-port", oldJob)
	newSvc := nodePortForJob("new-port", newJob)
	r := reconcilerWith(oldSvc, newSvc)
	if err := r.releaseJobNodePorts(t.Context(), oldJob); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(t.Context(), client.ObjectKeyFromObject(oldSvc), &v1.Service{}); !apierrors.IsNotFound(err) {
		t.Fatalf("old service remains: %v", err)
	}
	if err := r.Get(t.Context(), client.ObjectKeyFromObject(newSvc), &v1.Service{}); err != nil {
		t.Fatalf("new job service removed: %v", err)
	}
}

// Job identity remains available after a Pod disappears, without relying on GC.
func TestNodePortCleanupWithMissingPod(t *testing.T) {
	job := vcjobWithPhase(batch.Failed)
	svc := &v1.Service{ObjectMeta: metav1.ObjectMeta{Name: "orphan", Namespace: job.Namespace, UID: "orphan-uid",
		Annotations:     map[string]string{crclient.AnnotationKeyNodePortJobName: job.Name, crclient.AnnotationKeyNodePortJobUID: string(job.UID)},
		OwnerReferences: []metav1.OwnerReference{{APIVersion: v1.SchemeGroupVersion.String(), Kind: "Pod", Name: "gone-pod", UID: "gone-pod-uid"}}},
		Spec: v1.ServiceSpec{Type: v1.ServiceTypeNodePort}}
	r := reconcilerWith(svc)
	if err := r.releaseJobNodePorts(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(t.Context(), client.ObjectKeyFromObject(svc), &v1.Service{}); !apierrors.IsNotFound(err) {
		t.Fatalf("annotated service for missing pod should be deleted: %v", err)
	}
}

// A service created after the terminal scan requires another reconciliation.
func TestNodePortCreatedAfterTerminalScan(t *testing.T) {
	job := vcjobWithPhase(batch.Failed)
	r := reconcilerWith()
	if err := r.releaseJobNodePorts(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	svc := nodePortForJob("late-port", job)
	if err := r.Create(t.Context(), svc); err != nil {
		t.Fatal(err)
	}
	requests := r.nodePortJobRequests(t.Context(), svc)
	if len(requests) != 1 || requests[0].NamespacedName != client.ObjectKeyFromObject(job) {
		t.Fatalf("late service did not enqueue job: %v", requests)
	}
	if err := r.Get(t.Context(), client.ObjectKeyFromObject(svc), &v1.Service{}); err != nil {
		t.Fatal(err)
	}
	if err := r.releaseJobNodePorts(t.Context(), job); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(t.Context(), client.ObjectKeyFromObject(svc), &v1.Service{}); !apierrors.IsNotFound(err) {
		t.Fatalf("subsequent reconciliation did not remove late service: %v", err)
	}
}
