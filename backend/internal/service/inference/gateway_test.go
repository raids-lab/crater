package inference

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"

	"github.com/raids-lab/crater/internal/kthena"
	"github.com/raids-lab/crater/internal/resputil"
)

func TestServingGatewayTimesOutWhileReadingBody(t *testing.T) {
	g := newGateway()
	g.readTimeout = 150 * time.Millisecond
	server, finished := serveGatewayTest(t, g)
	conn := dialGatewayTest(t, server)
	_, err := io.WriteString(conn, "POST / HTTP/1.1\r\nHost: localhost\r\nContent-Length: 20\r\n\r\n{")
	if err != nil {
		t.Fatal(err)
	}
	response, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusRequestTimeout {
		t.Fatalf("response = %d, want 408", response.StatusCode)
	}
	checkGatewayTestCompletion(t, g, finished, http.StatusRequestTimeout, false)
}

func TestServingGatewayTimesOutWhileWritingResponse(t *testing.T) {
	upstreamClosed := make(chan struct{})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(upstreamClosed)
		w.Header().Set("Content-Type", "text/event-stream")
		data := []byte(strings.Repeat("x", 32*1024))
		for range 256 {
			if _, err := w.Write(data); err != nil {
				return
			}
		}
		<-r.Context().Done()
	}))
	t.Cleanup(upstream.Close)
	g := newGateway()
	g.writeTimeout = 150 * time.Millisecond
	target, _ := url.Parse(upstream.URL)
	g.client.Transport = &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{}).DialContext(ctx, network, target.Host)
	}}
	server, finished := serveGatewayTest(t, g)
	conn := dialGatewayTest(t, server)
	if err := conn.SetReadBuffer(4096); err != nil {
		t.Fatal(err)
	}
	if _, err := fmt.Fprint(conn, "POST / HTTP/1.1\r\nHost: localhost\r\nContent-Length: 2\r\n\r\n{}"); err != nil {
		t.Fatal(err)
	}
	checkGatewayTestCompletion(t, g, finished, http.StatusOK, false)
	select {
	case <-upstreamClosed:
	case <-time.After(3 * time.Second):
		t.Fatal("upstream kept writing after downstream timeout")
	}
}

type gatewayTestListener struct{ net.Listener }

func (l gatewayTestListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if err := conn.(*net.TCPConn).SetWriteBuffer(4096); err != nil {
		_ = conn.Close()
		return nil, err
	}
	return conn, nil
}

func serveGatewayTest(t *testing.T, g *Gateway) (server *httptest.Server, usages <-chan RequestUsage) {
	t.Helper()
	g.slots = make(chan struct{}, 1)
	finished := make(chan RequestUsage, 1)
	g.finish = func(usage *RequestUsage) { finished <- *usage }
	router := gin.New()
	router.POST("/", func(c *gin.Context) {
		if err := g.forward(c.Request.Context(), &RequestUsage{RouteID: "test"}, "test", c.Request.Body, "", c.Writer); err != nil {
			resputil.HandleError(c, err)
		}
	})
	server = httptest.NewUnstartedServer(router)
	server.Listener = gatewayTestListener{server.Listener}
	server.Start()
	t.Cleanup(server.Close)
	return server, finished
}

func dialGatewayTest(t *testing.T, server *httptest.Server) *net.TCPConn {
	t.Helper()
	dialer := net.Dialer{Timeout: time.Second}
	conn, err := dialer.DialContext(t.Context(), "tcp", server.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if err := conn.SetDeadline(time.Now().Add(3 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return conn.(*net.TCPConn)
}

func checkGatewayTestCompletion(t *testing.T, g *Gateway, finished <-chan RequestUsage, status int, completed bool) {
	t.Helper()
	select {
	case usage := <-finished:
		if usage.Status != status || usage.Completed != completed || len(g.slots) != 0 {
			t.Fatalf("usage %+v, slots held %d", usage, len(g.slots))
		}
	case <-time.After(3 * time.Second):
		t.Fatal("gateway did not release its slot")
	}
}

func TestKthenaProxyForwardsBeforeUpstreamCompletes(t *testing.T) {
	reader, writer := io.Pipe()
	release := make(chan struct{})
	defer reader.Close()
	const writeTimeout = 100 * time.Millisecond
	go func() {
		defer writer.Close()
		_, _ = io.WriteString(writer, "data: first\n\n")
		select {
		case <-release:
		case <-t.Context().Done():
			return
		}
		_, _ = io.WriteString(writer, "data: second\n\n")
	}()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if err := forwardKthenaResponse(t.Context(), w, &http.Response{StatusCode: http.StatusOK,
			Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: reader}, writeTimeout); err != nil && !errors.Is(err, io.ErrClosedPipe) {
			t.Errorf("stream: %v", err)
		}
	}))
	t.Cleanup(server.Close)
	client := &http.Client{Timeout: 3 * time.Second}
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
	// A quiet interval longer than the downstream write timeout must not stall a healthy stream.
	time.Sleep(2 * writeTimeout)
	close(release)
	second, err := io.ReadAll(response.Body)
	if err != nil || string(second) != "data: second\n\n" {
		t.Fatalf("second event = %q, error %v", second, err)
	}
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
		select {
		case <-stopped:
			_, _ = io.WriteString(w, "data: [DONE]\n\n")
			return
		default:
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		_, _ = io.WriteString(w, "data: first\n\n")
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
	// The one available slot must be usable immediately after a client disconnects.
	if err := call(t.Context(), "{}"); err != nil {
		t.Fatal(err)
	}
	checkGatewayTestCompletion(t, g, events, http.StatusOK, true)
	if err := call(t.Context(), strings.Repeat(" ", maxRequestBytes+1)); err == nil {
		t.Fatal("oversized body accepted")
	}
	if event := <-events; event.Status != http.StatusRequestEntityTooLarge {
		t.Errorf("size status=%d", event.Status)
	}
}
