// Copyright 2026 The Crater Project Team, RAIDS-Lab

package tool

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	batchv1 "k8s.io/api/batch/v1"
	v1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes"
	kubefake "k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/util"
)

const testNamespace = "build-namespace"

type podCacheReads struct {
	client.Client
	getErr error
	gets   int
	lists  int
}

func (r *podCacheReads) Get(ctx context.Context, key client.ObjectKey, obj client.Object, opts ...client.GetOption) error {
	r.gets++
	if r.getErr != nil {
		return r.getErr
	}
	return r.Client.Get(ctx, key, obj, opts...)
}

func (r *podCacheReads) List(ctx context.Context, list client.ObjectList, opts ...client.ListOption) error {
	r.lists++
	return r.Client.List(ctx, list, opts...)
}

func buildPod(name string) *v1.Pod {
	job := &batchv1.Job{ObjectMeta: metav1.ObjectMeta{Name: "build", UID: "build-uid"}}
	return &v1.Pod{
		ObjectMeta: metav1.ObjectMeta{
			Name: name, Namespace: testNamespace,
			Labels:          map[string]string{"job-name": job.Name},
			OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(job, batchv1.SchemeGroupVersion.WithKind("Job"))},
		},
		Spec: v1.PodSpec{Containers: []v1.Container{{Name: "main"}}},
	}
}

func TestLocatePodRequestCounts(t *testing.T) {
	for _, tc := range []struct {
		name      string
		target    string
		duplicate bool
		getErr    error
		cacheList int
		liveCalls int
		want      error
	}{
		{name: "an exact cache hit", target: "build-first"},
		{name: "a single legacy Job Pod", target: "build", cacheList: 1},
		{name: "an ambiguous Job name", target: "build", duplicate: true, cacheList: 1, want: bizerr.BadRequest.ParameterError.New("")},
		{name: "a direct read outside the cache", target: "build-first", getErr: &cache.ErrResourceNotCached{}, liveCalls: 1},
		{name: "an unavailable cache and legacy Job name", target: "build", getErr: &cache.ErrCacheNotStarted{}, liveCalls: 2},
		{name: "Kubernetes forbidden does not fall back", target: "build-first",
			getErr: apierrors.NewForbidden(schema.GroupResource{Resource: "pods"}, "build-first", io.ErrClosedPipe),
			want:   bizerr.Internal.K8sServiceError.New("")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pod := buildPod("build-first")
			builder := fake.NewClientBuilder().WithObjects(pod)
			if tc.duplicate {
				builder.WithObjects(buildPod("build-next"))
			}
			reader := &podCacheReads{Client: builder.Build(), getErr: tc.getErr}
			live := kubefake.NewSimpleClientset(pod)
			got, err := locatePod(t.Context(), reader, live, testNamespace, tc.target)
			var gotBiz, wantBiz *bizerr.BizError
			if (tc.want == nil && err != nil) || (errors.As(tc.want, &wantBiz) &&
				(!errors.As(err, &gotBiz) || gotBiz.Code != wantBiz.Code)) {
				t.Fatalf("locatePod error = %v, want %v", err, tc.want)
			}
			if tc.want == nil && (got.Name != "build-first" || got.Namespace != testNamespace) {
				t.Fatalf("resolved Pod = %s/%s", got.Namespace, got.Name)
			}
			if reader.gets != 1 || reader.lists != tc.cacheList || len(live.Actions()) != tc.liveCalls {
				t.Fatalf("cache Gets/Lists = %d/%d, Kubernetes calls = %d", reader.gets, reader.lists, len(live.Actions()))
			}
		})
	}
}

func TestLogHandlersUseTheSameResolvedPod(t *testing.T) {
	gin.SetMode(gin.TestMode)
	type request struct{ path, follow, previous, tail, timestamps string }
	requests := make(chan request, 2)
	kube := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		values := r.URL.Query()
		requests <- request{r.URL.Path, values.Get("follow"), values.Get("previous"), values.Get("tailLines"), values.Get("timestamps")}
		_, _ = io.WriteString(w, "first\nlast")
	}))
	defer kube.Close()
	clientset, err := kubernetes.NewForConfig(&rest.Config{Host: kube.URL})
	if err != nil {
		t.Fatal(err)
	}
	reader := &podCacheReads{Client: fake.NewClientBuilder().WithObjects(buildPod("build-first")).Build()}
	mgr := &APIServerMgr{client: reader, kubeClient: clientset}
	router := gin.New()
	group := router.Group("/namespaces", func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 1, RolePlatform: model.RoleAdmin})
	})
	mgr.RegisterProtected(group)
	prefix := "/namespaces/" + testNamespace + "/pods/build-first/containers/main/log"
	plain, stream := httptest.NewRecorder(), httptest.NewRecorder()
	router.ServeHTTP(plain, httptest.NewRequest(http.MethodGet, prefix+"?previous=true&timestamps=true&tailLines=2", http.NoBody))
	router.ServeHTTP(stream, httptest.NewRequest(http.MethodGet, prefix+"/stream?previous=true&timestamps=true&tailLines=2", http.NoBody))
	var body struct{ Data []byte }
	if plain.Code != http.StatusOK || json.Unmarshal(plain.Body.Bytes(), &body) != nil || string(body.Data) != "first\nlast" {
		t.Fatalf("plain response = %d %s", plain.Code, plain.Body.String())
	}
	wantStream := base64.StdEncoding.EncodeToString([]byte("first\n")) + "\n" + base64.StdEncoding.EncodeToString([]byte("last")) + "\n"
	if stream.Code != http.StatusOK || stream.Body.String() != wantStream {
		t.Fatalf("stream response = %d %q", stream.Code, stream.Body.String())
	}
	for _, follow := range []string{"", "true"} {
		got := <-requests
		want := request{"/api/v1/namespaces/" + testNamespace + "/pods/build-first/log", follow, "true", "2", "true"}
		if got != want {
			t.Fatalf("Kubernetes log request = %+v, want %+v", got, want)
		}
	}
	if reader.gets != 2 || reader.lists != 0 {
		t.Fatalf("two log requests read cache Gets/Lists = %d/%d", reader.gets, reader.lists)
	}
}

type failedFrameWriter struct {
	writes  int
	flushes int
}

func (w *failedFrameWriter) WriteString(string) (int, error) {
	w.writes++
	return 0, io.ErrClosedPipe
}

func (w *failedFrameWriter) Flush() { w.flushes++ }

func TestLogFrameWriterStopsOnWriteFailureOrCancellation(t *testing.T) {
	writer := &failedFrameWriter{}
	err := writeLogFrames(t.Context(), strings.NewReader("first\nsecond"), writer)
	if !errors.Is(err, io.ErrClosedPipe) || writer.writes != 1 || writer.flushes != 0 {
		t.Fatalf("write failure returned %v after %d writes and %d flushes", err, writer.writes, writer.flushes)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	writer = &failedFrameWriter{}
	if err := writeLogFrames(ctx, strings.NewReader("first"), writer); !errors.Is(err, context.Canceled) || writer.writes != 0 {
		t.Fatalf("cancellation returned %v after %d writes", err, writer.writes)
	}
}

func TestPodContainerStatusesKeepOnlyObservedContainers(t *testing.T) {
	pod := buildPod("builder")
	pod.Spec.NodeName = "node"
	pod.Spec.InitContainers = []v1.Container{{Name: "init"}, {Name: "not-observed"}}
	pod.Status.InitContainerStatuses = []v1.ContainerStatus{{Name: "init", RestartCount: 1}}
	pod.Status.ContainerStatuses = []v1.ContainerStatus{{Name: ""}}
	status := podContainerStatuses(pod)
	if len(status) != 1 || status[0].Name != "init" || !status[0].IsInitContainer ||
		status[0].RestartCount != 1 || status[0].Node != "node" || status[0].State.Running != nil {
		t.Fatalf("status = %+v", status)
	}
}
