// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package tool

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/httpstream"
	"k8s.io/apimachinery/pkg/util/httpstream/spdy"
	protocol "k8s.io/apimachinery/pkg/util/remotecommand"
	"k8s.io/apimachinery/pkg/util/wait"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/tools/remotecommand"
)

func terminalEndpoint(t *testing.T, exec http.Handler) (string, *atomic.Int32) {
	t.Helper()
	api := httptest.NewServer(exec)
	t.Cleanup(api.Close)
	cfg := &rest.Config{Host: api.URL}
	mgr := WebsocketMgr{config: cfg, kubeClient: kubernetes.NewForConfigOrDie(cfg)}
	var returned atomic.Int32
	router := gin.New()
	router.Use(func(c *gin.Context) {
		c.Next()
		returned.Add(1)
	})
	mgr.RegisterProtected(router.Group(""))
	server := httptest.NewServer(router)
	t.Cleanup(server.Close)
	return "ws" + strings.TrimPrefix(server.URL, "http") + "/namespaces/ns/pods/pod/containers/main/terminal", &returned
}

func dialTerminal(t *testing.T, url string) *websocket.Conn {
	t.Helper()
	ws, resp, err := websocket.DefaultDialer.DialContext(t.Context(), url, nil)
	if resp != nil {
		_ = resp.Body.Close()
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	if err := ws.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	return ws
}

type execStreams map[string]httpstream.Stream

// Keep the connection alive until the client closes it, even after stdin EOF.
func terminalExec(t *testing.T, run func(execStreams)) (http.HandlerFunc, *atomic.Int32) {
	t.Helper()
	var closed atomic.Int32
	return func(w http.ResponseWriter, r *http.Request) {
		if _, err := httpstream.Handshake(r, w, []string{protocol.StreamProtocolV4Name}); err != nil {
			t.Error(err)
			return
		}
		const streamCount = 4 // error, stdin, stdout, resize
		incoming := make(chan httpstream.Stream, streamCount)
		conn := spdy.NewResponseUpgrader().UpgradeResponse(w, r, func(s httpstream.Stream, _ <-chan struct{}) error {
			incoming <- s
			return nil
		})
		if conn == nil {
			t.Error("SPDY upgrade failed")
			return
		}
		stop := context.AfterFunc(t.Context(), func() { _ = conn.Close() })
		defer stop()
		defer conn.Close()
		streams := make(execStreams)
		for range streamCount {
			select {
			case s := <-incoming:
				streams[s.Headers().Get(v1.StreamType)] = s
			case <-conn.CloseChan():
				return
			}
		}
		run(streams)
		<-conn.CloseChan()
		closed.Add(1)
	}, &closed
}

func TestPodContainerTerminalDisconnect(t *testing.T) {
	exec, closed := terminalExec(t, func(streams execStreams) {
		if _, err := io.WriteString(streams[v1.StreamTypeStdout], "ready"); err != nil {
			t.Error(err)
		}
		// Simulate a command that ignores EOF and never closes stdout.
		_, _ = io.Copy(io.Discard, streams[v1.StreamTypeStdin])
	})
	url, returned := terminalEndpoint(t, exec)
	baseline := runtime.NumGoroutine()
	const sessions = 24
	for range sessions {
		ws := dialTerminal(t, url)
		if _, data, err := ws.ReadMessage(); err != nil || string(data) != "ready" {
			t.Fatalf("initial output = %q, err = %v", data, err)
		}
		_ = ws.Close()
	}
	err := wait.PollUntilContextTimeout(t.Context(), 10*time.Millisecond, time.Second, true, func(context.Context) (bool, error) {
		return closed.Load() == sessions && returned.Load() == sessions, nil
	})
	t.Logf("SPDY connections remaining: %d, returned handlers: %d, goroutine delta: %d", sessions-closed.Load(), returned.Load(), runtime.NumGoroutine()-baseline)
	if err != nil {
		t.Fatalf("after %d disconnects: %d SPDY connections closed, %d handlers returned", sessions, closed.Load(), returned.Load())
	}
}

func TestPodContainerTerminalExit(t *testing.T) {
	exec, _ := terminalExec(t, func(streams execStreams) {
		var size remotecommand.TerminalSize
		if err := json.NewDecoder(streams[v1.StreamTypeResize]).Decode(&size); err != nil || size.Width != 100 || size.Height != 40 {
			t.Errorf("size = %+v, err = %v", size, err)
		}
		input := make([]byte, len("exit\r"))
		if _, err := io.ReadFull(streams[v1.StreamTypeStdin], input); err != nil || string(input) != "exit\r" {
			t.Errorf("input = %q, err = %v", input, err)
		}
		_ = streams[v1.StreamTypeStdout].Close()
		_ = streams[v1.StreamTypeError].Close()
	})
	url, _ := terminalEndpoint(t, exec)
	ws := dialTerminal(t, url)
	if err := ws.WriteJSON(TerminalMessage{Op: "resize", Cols: 100, Rows: 40}); err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteJSON(TerminalMessage{Op: "stdin", Data: "exit\r"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := ws.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseNormalClosure) {
		t.Fatalf("expected normal close after shell exit, got %v", err)
	}
}

func TestPodContainerTerminalExecFailure(t *testing.T) {
	url, _ := terminalEndpoint(t, http.NotFoundHandler())
	ws := dialTerminal(t, url)
	if _, _, err := ws.ReadMessage(); !websocket.IsCloseError(err, websocket.CloseInternalServerErr) {
		t.Fatalf("expected WebSocket error close, got %v", err)
	}
}

func TestTerminalWriteFailureCancelsResize(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var upgrader websocket.Upgrader
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		_ = ws.Close()
	}))
	defer server.Close()
	ws := dialTerminal(t, "ws"+strings.TrimPrefix(server.URL, "http"))
	_ = ws.Close() // Force a write error without a concurrent WebSocket read.

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	stream := streamHandler{ws: ws, cancel: cancel, doneChan: ctx.Done()}
	next := make(chan *remotecommand.TerminalSize, 1)
	go func() { next <- stream.Next() }()
	if n, err := stream.Write([]byte("output")); n != 0 || err == nil {
		t.Fatalf("write on closed WebSocket = %d, %v", n, err)
	}
	select {
	case size := <-next:
		if size != nil {
			t.Fatalf("unexpected size after write error: %v", size)
		}
	case <-time.After(time.Second):
		t.Fatal("resize queue did not stop after write error")
	}
}
