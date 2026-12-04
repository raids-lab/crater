package crclient

import (
	"context"
	"testing"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestNodePortAnnotationsPreserveJobIdentity(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := v1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	job := metav1.OwnerReference{APIVersion: "batch.volcano.sh/v1alpha1", Kind: "Job", Name: "job", UID: "job-uid", Controller: ptr.To(true)}
	pod := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "pod", Namespace: "work", UID: "pod-uid", OwnerReferences: []metav1.OwnerReference{job}}}
	s := &serviceManagerImpl{client: fake.NewClientBuilder().WithScheme(scheme).WithObjects(pod).Build()}
	for _, owners := range [][]metav1.OwnerReference{{job}, {{APIVersion: "v1", Kind: "Pod", Name: pod.Name, UID: pod.UID}}} {
		annotations, err := s.nodePortAnnotations(context.Background(), pod.Namespace, owners, "ssh")
		if err != nil {
			t.Fatal(err)
		}
		if annotations[AnnotationKeyNodePortJobName] != job.Name || annotations[AnnotationKeyNodePortJobUID] != string(job.UID) {
			t.Fatalf("incorrect annotations: %v", annotations)
		}
	}
	_, err := s.nodePortAnnotations(context.Background(), pod.Namespace, []metav1.OwnerReference{{APIVersion: "v1", Kind: "Pod", Name: pod.Name, UID: "old-uid"}}, "ssh")
	if err == nil {
		t.Fatal("accepted a replaced Pod")
	}
}
