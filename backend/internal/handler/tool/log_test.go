// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package tool

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	apps "k8s.io/api/apps/v1"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

func logRequest(t *testing.T, handler http.HandlerFunc, query string) (*APIServerMgr, *gin.Context, *httptest.ResponseRecorder) {
	t.Helper()
	ns := config.GetConfig().Namespaces.Job
	deployment := &apps.Deployment{ObjectMeta: metav1.ObjectMeta{
		Namespace: ns, Name: "service", UID: "d",
		Labels: map[string]string{workload.ManagedBy: workload.Managed, workload.User: "12", workload.Account: "5"},
	}}
	rs := &apps.ReplicaSet{ObjectMeta: metav1.ObjectMeta{
		Namespace: ns, Name: "rs", UID: "r",
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(deployment, apps.SchemeGroupVersion.WithKind("Deployment"))},
	}}
	pod := &v1.Pod{ObjectMeta: metav1.ObjectMeta{
		Namespace: ns, Name: "actual", UID: "p", Labels: map[string]string{"job-name": "alias"},
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(rs, apps.SchemeGroupVersion.WithKind("ReplicaSet"))},
	}}
	upstream := httptest.NewServer(handler)
	t.Cleanup(upstream.Close)
	kube, err := kubernetes.NewForConfig(&rest.Config{Host: upstream.URL})
	if err != nil {
		t.Fatal(err)
	}
	mgr := &APIServerMgr{reader: fake.NewClientBuilder().WithObjects(deployment, rs, pod).Build(), kubeClient: kube}
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodGet, "/?"+query, http.NoBody)
	c.Params = gin.Params{{Key: "namespace", Value: ns}, {Key: "name", Value: "alias"}, {Key: "container", Value: "main"}}
	util.SetJWTContext(c, util.JWTMessage{UserID: 12, AccountID: 5})
	return mgr, c, rec
}

type logWriter struct {
	gin.ResponseWriter
	frames, flushes int
	fail            bool
}

func (w *logWriter) WriteString(s string) (int, error) {
	w.frames++
	if w.fail {
		return 0, io.ErrClosedPipe
	}
	return w.ResponseWriter.WriteString(s)
}

func (w *logWriter) Flush() { w.flushes++ }

func TestWriteLogFrames(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	w := &logWriter{ResponseWriter: c.Writer}
	writeLogFrames(w, strings.NewReader(strings.Repeat("x\n", 130)))
	if w.flushes != 3 || w.frames != 130 {
		t.Fatalf("flushes %d, frames %d", w.flushes, w.frames)
	}
	w.fail = true
	writeLogFrames(w, strings.NewReader("a\nb\n"))
	if w.frames != 131 || w.flushes != 3 {
		t.Fatal("continued writing after a broken connection")
	}
}

func TestWriteLogFramesPartialLine(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	w := &logWriter{ResponseWriter: c.Writer}
	r, pipe := io.Pipe()
	go func() {
		_, _ = pipe.Write([]byte("one\npartial"))
		_ = pipe.CloseWithError(io.ErrUnexpectedEOF)
	}()
	writeLogFrames(w, r)
	if w.flushes != 1 || rec.Body.String() != "b25lCg==\n" {
		t.Fatalf("partial line blocked flush or corrupted protocol: %d %q", w.flushes, rec.Body.String())
	}
}

func TestWriteLogFramesOversizedLine(t *testing.T) {
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	line := strings.Repeat("a", maxLogFrameBytes-1) + "测\n"
	writeLogFrames(c.Writer, strings.NewReader(line))
	var got strings.Builder
	for _, frame := range strings.Fields(rec.Body.String()) {
		data, err := base64.StdEncoding.DecodeString(frame)
		if err != nil || !utf8.Valid(data) || len(data) > maxLogFrameBytes {
			t.Fatalf("invalid frame of size %d: %v", len(data), err)
		}
		got.Write(data)
	}
	if got.String() != line {
		t.Fatal("lost log bytes at a frame boundary")
	}
}

func TestStreamPodLogProtocol(t *testing.T) {
	for _, tail := range []string{"", "500"} {
		query := "follow=false&timestamps=true"
		if tail != "" {
			query += "&tailLines=" + tail
		}
		mgr, c, rec := logRequest(t, func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			if !strings.HasSuffix(r.URL.Path, "/pods/actual/log") || q.Get("container") != "main" ||
				q.Get("follow") != "true" || q.Get("timestamps") != "true" ||
				q.Get("tailLines") != tail || q.Has("tailLines") != (tail != "") {
				t.Errorf("unexpected log request %s", r.URL)
			}
			_, _ = w.Write([]byte("first\n尾行"))
		}, query)
		mgr.StreamPodContainerLog(c)
		want := base64.StdEncoding.EncodeToString([]byte("first\n")) + "\n" + base64.StdEncoding.EncodeToString([]byte("尾行")) + "\n"
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/octet-stream" ||
			rec.Header().Get("X-Accel-Buffering") != "no" || rec.Body.String() != want {
			t.Fatalf("response %d %v %q", rec.Code, rec.Header(), rec.Body.String())
		}
	}
}

func TestStreamPodLogOpenError(t *testing.T) {
	mgr, c, rec := logRequest(t, func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "container unavailable", http.StatusBadRequest)
	}, "")
	mgr.StreamPodContainerLog(c)
	if rec.Code < http.StatusBadRequest || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/json") ||
		rec.Header().Get("X-Accel-Buffering") != "" || !strings.Contains(rec.Body.String(), "Could not read container logs") {
		t.Fatalf("expected JSON error, got %d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
}

func TestStreamPodLogCancellation(t *testing.T) {
	for _, sendHeaders := range []bool{false, true} {
		opened, release, done := make(chan struct{}), make(chan struct{}), make(chan struct{})
		mgr, c, _ := logRequest(t, func(w http.ResponseWriter, r *http.Request) {
			if sendHeaders {
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
			}
			close(opened)
			select {
			case <-release:
			case <-r.Context().Done():
			}
		}, "")
		ctx, cancel := context.WithCancel(t.Context())
		c.Request = c.Request.WithContext(ctx)
		go func() {
			defer close(done)
			mgr.StreamPodContainerLog(c)
		}()
		select {
		case <-opened:
		case <-time.After(3 * time.Second):
			t.Error("upstream did not open")
		}
		cancel()
		select {
		case <-done:
		case <-time.After(time.Second):
			t.Errorf("cancel did not stop Kubernetes request (headers sent: %v)", sendHeaders)
		}
		close(release)
		<-done
	}
}
