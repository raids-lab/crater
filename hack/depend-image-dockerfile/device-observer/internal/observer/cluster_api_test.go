package observer

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestClusterRequestRotatesCredentialAndPreservesErrorStatus(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(path, []byte("first-test-credential"), 0600); err != nil {
		t.Fatal(err)
	}
	expected := "first-test-credential"
	requests := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.Header.Get("Authorization") != "Bearer "+expected {
			t.Error("credential was not refreshed")
		}
		if r.URL.Path == "/denied" {
			w.WriteHeader(http.StatusForbidden)
			fmt.Fprint(w, "private admission detail")
			return
		}
		fmt.Fprint(w, `{"ok":true}`)
	}))
	defer server.Close()
	c := &ClusterClient{client: server.Client(), base: server.URL, tokenPath: path}
	var value struct{ OK bool }
	if err := c.Request(context.Background(), "GET", "/ok", "", nil, &value); err != nil || !value.OK {
		t.Fatalf("read: %v", err)
	}
	expected = "rotated-test-credential"
	if err := os.WriteFile(path, []byte(expected), 0600); err != nil {
		t.Fatal(err)
	}
	err := c.Request(context.Background(), "POST", "/denied", "application/json", map[string]string{"name": "test"}, nil)
	var status *APIError
	if !errors.As(err, &status) || status.StatusCode != 403 || err.Error() != "Kubernetes POST /denied: HTTP 403" || requests != 2 {
		t.Fatalf("write error was retried or exposed response: %v", err)
	}
}
