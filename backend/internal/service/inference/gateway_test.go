package inference

import (
	"context"
	"errors"
	"net"
	"net/url"

	"github.com/raids-lab/crater/internal/kthena"

	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
)

func TestKthenaProxyForwardsBeforeUpstreamCompletes(t *testing.T) {
	reader, writer := io.Pipe()
	release := make(chan struct{})
	defer close(release)
	defer reader.Close()
	go func() {
		defer writer.Close()
		_, _ = io.WriteString(writer, "data: first\n\n")
		<-release
		_, _ = io.WriteString(writer, "data: second\n\n")
	}()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := forwardKthenaResponse(w, &http.Response{StatusCode: http.StatusOK,
			Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: reader}); err != nil && !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("stream: %v", err)
		}
	}))
	defer server.Close()
	client := &http.Client{Timeout: time.Second}
	request, err := http.NewRequestWithContext(t.Context(), http.MethodGet, server.URL, http.NoBody)
	if err != nil {
		t.Fatal(err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if got := response.Header.Get("Content-Type"); got != "text/event-stream" {
		t.Fatalf("content type = %s", got)
	}
	first := make([]byte, len("data: first\n\n"))
	if _, err := io.ReadFull(response.Body, first); err != nil {
		t.Fatal(err)
	}
	if string(first) != "data: first\n\n" {
		t.Fatalf("first event = %q", first)
	}
	// The second event is still blocked, so this proves incremental delivery.
	_ = reader.Close()
}

func TestKthenaRouterPreservesStatusAndDoesNotForwardCallerCredentials(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-Request-ID") == "" {
			t.Error("unexpected inference request headers")
		}
		if r.URL.Path != "/v1/chat/completions" {
			t.Errorf("unexpected router path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/problem+json")
		w.WriteHeader(http.StatusTooManyRequests)
		_, _ = io.WriteString(w, `{"error":"busy"}`)
	}))
	defer server.Close()
	g := newGateway()
	target, _ := url.Parse(server.URL)
	g.client.Transport = &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, target.Host)
	}}
	var completed RequestUsage
	g.finish = func(u *RequestUsage) { completed = *u }
	recorder := httptest.NewRecorder()
	err := g.forward(
		t.Context(),
		&RequestUsage{DeploymentID: "demo-id", RouteID: "crater-demo-id"},
		"demo",
		strings.NewReader("{}"),
		"application/json",
		recorder,
	)
	if err != nil || !completed.Completed || completed.RequestID != recorder.Header().Get("X-Request-ID") {
		t.Fatalf("completion %+v, error %v", completed, err)
	}
	if recorder.Code != http.StatusTooManyRequests || recorder.Header().Get("Content-Type") != "application/problem+json" ||
		recorder.Body.String() != `{"error":"busy"}` {
		t.Fatalf("proxy response = %d %s", recorder.Code, recorder.Body.String())
	}
}

func TestKthenaResourceAssociationRequiresExactOwnership(t *testing.T) {
	booster := &unstructured.Unstructured{}
	booster.SetGroupVersionKind(kthena.ServingGVK)
	booster.SetName("alice-qwen")
	booster.SetNamespace("jobs")
	booster.SetUID(types.UID("alice-uid"))
	object := &unstructured.Unstructured{}
	object.SetNamespace("jobs")
	for _, name := range []string{"other-qwen-route", "alice-qwen-other", "qwen"} {
		object.SetName(name)
		if kthena.OwnedBy(object, booster) {
			t.Fatalf("unowned resource %q matched", name)
		}
	}
	object.SetOwnerReferences([]metav1.OwnerReference{{APIVersion: kthena.ServingGVK.GroupVersion().String(),
		Kind: kthena.ServingKind,
		Name: booster.GetName(),
		UID:  booster.GetUID()}})
	if !kthena.OwnedBy(object, booster) {
		t.Fatal("exact owner did not match")
	}
	object.SetNamespace("other")
	if kthena.OwnedBy(object, booster) {
		t.Fatal("cross-namespace resource matched")
	}
}

func TestKthenaProxyModelIsBoundToAuthorizedDeployment(t *testing.T) {
	for _, body := range []string{`{"messages":[]}`, `{"model":"alice-route"}`} {
		raw, err := bindServingModel([]byte(body), "alice-route", "crater-alice-deployment-id")
		if err != nil {
			t.Fatal(err)
		}
		var payload map[string]any
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		if payload["model"] != "crater-alice-deployment-id" {
			t.Fatalf("model = %v", payload["model"])
		}
	}
	for _, body := range []string{`null`, `{"model":"bob-private-route"}`} {
		if _, err := bindServingModel([]byte(body), "alice-route", "crater-alice-deployment-id"); err == nil {
			t.Fatalf("accepted %s", body)
		}
	}
}

func TestServingGatewayCancellationAndLimits(t *testing.T) {
	started, stopped := make(chan struct{}), make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: first"+string([]byte{10, 10}))
		w.(http.Flusher).Flush()
		close(started)
		<-r.Context().Done()
		close(stopped)
	}))
	defer upstream.Close()
	g := newGateway()
	g.slots = make(chan struct{}, 1)
	target, _ := url.Parse(upstream.URL)
	g.client.Transport = &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, target.Host)
	}}
	events := make(chan RequestUsage, 3)
	g.finish = func(u *RequestUsage) { events <- *u }
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	call := func(ctx context.Context, body string) error {
		return g.forward(
			ctx,
			&RequestUsage{DeploymentID: "deployment", RouteID: "route"},
			"model",
			strings.NewReader(body),
			"text/event-stream",
			httptest.NewRecorder(),
		)
	}
	done := make(chan error, 1)
	go func() { done <- call(ctx, "{}") }()
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream did not start")
	}
	if err := call(t.Context(), "{}"); err == nil {
		t.Fatal("second request exceeded concurrency limit")
	}
	if event := <-events; event.Status != http.StatusTooManyRequests {
		t.Fatalf("busy status=%d", event.Status)
	}
	cancel()
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream did not observe cancellation")
	}
	<-done
	if event := <-events; event.Completed || event.RequestID == "" {
		t.Fatalf("unexpected canceled event: %+v", event)
	}
	if err := call(t.Context(), strings.Repeat(" ", maxRequestBytes+1)); err == nil {
		t.Fatal("oversized body accepted")
	}
	if event := <-events; event.Status != http.StatusRequestEntityTooLarge {
		t.Errorf("size status=%d", event.Status)
	}
}
