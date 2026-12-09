/*
Copyright 2026 The Crater Project Team, RAIDS-Lab

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package crclient

import (
	"context"
	"testing"

	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"
)

func TestNodePortOwner(t *testing.T) {
	scheme := runtime.NewScheme()
	if err := scheduling.AddToScheme(scheme); err != nil {
		t.Fatalf("add Volcano scheduling scheme: %v", err)
	}
	group := &scheduling.PodGroup{ObjectMeta: metav1.ObjectMeta{
		Name: "jpt-alice-1-0f3c", Namespace: "crater-workspace", UID: types.UID("pg-uid"),
	}}
	reader := fake.NewClientBuilder().WithScheme(scheme).WithObjects(group).Build()
	fallback := &metav1.OwnerReference{APIVersion: "batch.volcano.sh/v1alpha1", Kind: "Job", Name: "jpt-alice-1", UID: "job-uid"}
	podIn := func(groupName string) *v1.Pod {
		pod := &v1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "jpt-alice-1-default0-0", Namespace: "crater-workspace"}}
		if groupName != "" {
			pod.Annotations = map[string]string{scheduling.KubeGroupNameAnnotationKey: groupName}
		}
		return pod
	}

	t.Run("pod group becomes the owner", func(t *testing.T) {
		owner, err := NodePortOwner(context.Background(), reader, podIn(group.Name), fallback)
		if err != nil {
			t.Fatalf("NodePortOwner: %v", err)
		}
		want := metav1.OwnerReference{
			APIVersion: "scheduling.volcano.sh/v1beta1", Kind: "PodGroup", Name: group.Name, UID: group.UID,
		}
		if owner != want {
			t.Fatalf("owner = %+v, want %+v", owner, want)
		}
	})

	t.Run("pod without pod group keeps the fallback", func(t *testing.T) {
		owner, err := NodePortOwner(context.Background(), reader, podIn(""), fallback)
		if err != nil {
			t.Fatalf("NodePortOwner: %v", err)
		}
		if owner != *fallback {
			t.Fatalf("owner = %+v, want fallback %+v", owner, *fallback)
		}
	})

	t.Run("deleted pod group reports not found", func(t *testing.T) {
		_, err := NodePortOwner(context.Background(), reader, podIn("jpt-alice-1-gone"), fallback)
		if !apierrors.IsNotFound(err) {
			t.Fatalf("err = %v, want NotFound", err)
		}
	})
}

func TestIngressAnnotationsIncludesCustomAuthentication(t *testing.T) {
	annotations := ingressAnnotations("http", []IngressOptions{{
		Annotations: map[string]string{
			"nginx.ingress.kubernetes.io/auth-url":    "https://$host/api/tensorboard/auth",
			"nginx.ingress.kubernetes.io/auth-method": "GET",
		},
	}})

	if got := annotations[AnnotationKeyPortName]; got != "http" {
		t.Fatalf("port annotation = %q, want http", got)
	}
	if got := annotations["nginx.ingress.kubernetes.io/auth-url"]; got != "https://$host/api/tensorboard/auth" {
		t.Fatalf("auth-url annotation = %q", got)
	}
	if got := annotations["nginx.ingress.kubernetes.io/auth-method"]; got != "GET" {
		t.Fatalf("auth-method annotation = %q, want GET", got)
	}
	if got := annotations["nginx.ingress.kubernetes.io/ssl-redirect"]; got != "true" {
		t.Fatalf("default ssl-redirect annotation = %q, want true", got)
	}
}

func TestIngressAnnotationsAllowsExplicitOverrides(t *testing.T) {
	annotations := ingressAnnotations("http", []IngressOptions{{
		Annotations: map[string]string{
			"nginx.ingress.kubernetes.io/proxy-read-timeout": "600",
		},
	}})

	if got := annotations["nginx.ingress.kubernetes.io/proxy-read-timeout"]; got != "600" {
		t.Fatalf("proxy-read-timeout annotation = %q, want 600", got)
	}
}
