// Copyright 2026 The Crater Project Team, RAIDS-Lab

package tool

import (
	"context"
	"errors"
	"strings"

	"github.com/gin-gonic/gin"
	batchv1 "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/validation"
	"k8s.io/client-go/kubernetes"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
)

func readAuthorizedPod(
	c *gin.Context, reader client.Reader, kube kubernetes.Interface, namespace, name string, terminal bool,
) (*v1.Pod, error) {
	ctx := c.Request.Context()
	pod, err := locatePod(ctx, reader, kube, namespace, name)
	if err != nil {
		return nil, err
	}
	if err := service.AuthorizePod(ctx, query.Q, reader, pod, util.GetToken(c), terminal); err != nil {
		return nil, err
	}
	return pod, nil
}

func locatePod(ctx context.Context, reader client.Reader, kube kubernetes.Interface, namespace, name string) (*v1.Pod, error) {
	if len(validation.IsDNS1123Label(namespace)) != 0 || len(validation.IsDNS1123Subdomain(name)) != 0 {
		return nil, bizerr.BadRequest.ParameterError.New("Provide a valid namespace and Pod name")
	}
	var cached v1.Pod
	err := reader.Get(ctx, client.ObjectKey{Namespace: namespace, Name: name}, &cached)
	if err == nil {
		return &cached, nil
	}
	useAPI := podOutsideCache(err)
	if useAPI {
		var pod *v1.Pod
		pod, err = kube.CoreV1().Pods(namespace).Get(ctx, name, metav1.GetOptions{})
		if err == nil {
			return pod, nil
		}
	}
	if !apierrors.IsNotFound(err) {
		return nil, service.PodReadError(err)
	}

	// Older callers sometimes send the name of a native Job instead of its Pod.
	return locateLegacyJobPod(ctx, reader, kube, namespace, name, useAPI)
}

func locateLegacyJobPod(
	ctx context.Context, reader client.Reader, kube kubernetes.Interface, namespace, name string, useAPI bool,
) (*v1.Pod, error) {
	selector := labels.Set{"job-name": name}
	var pods v1.PodList
	var err error
	if useAPI {
		var listed *v1.PodList
		listed, err = kube.CoreV1().Pods(namespace).List(ctx, metav1.ListOptions{LabelSelector: selector.String()})
		if err == nil {
			pods = *listed
		}
	} else {
		err = reader.List(ctx, &pods, client.InNamespace(namespace), client.MatchingLabels(selector))
	}
	if err != nil {
		return nil, service.PodReadError(err)
	}
	var match *v1.Pod
	for i := range pods.Items {
		pod := &pods.Items[i]
		owner := metav1.GetControllerOfNoCopy(pod)
		if owner == nil || owner.Kind != "Job" || owner.APIVersion != batchv1.SchemeGroupVersion.String() ||
			owner.Name != name || pod.Namespace != namespace {
			continue
		}
		if match != nil {
			return nil, bizerr.BadRequest.ParameterError.New("This job has multiple Pods. Specify a Pod name")
		}
		match = pod
	}
	if match == nil {
		return nil, bizerr.NotFound.K8sResourceNotFound.New("Pod not found. It may still be starting or have been removed")
	}
	return match, nil
}

func podOutsideCache(err error) bool {
	var notStarted *cache.ErrCacheNotStarted
	var notCached *cache.ErrResourceNotCached
	return errors.As(err, &notStarted) || errors.As(err, &notCached) ||
		strings.HasSuffix(err.Error(), "because of unknown namespace for the cache")
}

func podHasContainer(pod *v1.Pod, name string) bool {
	for _, containers := range [][]v1.Container{pod.Spec.InitContainers, pod.Spec.Containers} {
		for i := range containers {
			if containers[i].Name == name {
				return true
			}
		}
	}
	for i := range pod.Spec.EphemeralContainers {
		if pod.Spec.EphemeralContainers[i].Name == name {
			return true
		}
	}
	return false
}
