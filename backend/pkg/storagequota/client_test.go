package storagequota

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestAuthenticate(t *testing.T) {
	t.Parallel()

	token := DeriveInternalToken("secret")
	if !Authenticate("secret", token) {
		t.Fatal("expected derived token to authenticate")
	}
	if Authenticate("secret", token+"x") {
		t.Fatal("expected invalid token to be rejected")
	}
	if !AuthenticateToken(token, " "+token+" ") {
		t.Fatal("expected direct internal token to authenticate")
	}
	if AuthenticateToken(token, "") {
		t.Fatal("expected empty direct token to be rejected")
	}
}

func TestClientUsesConfiguredInternalToken(t *testing.T) {
	const token = "storage-internal-test-token"
	t.Setenv(InternalTokenEnv, token)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(InternalTokenHeader) != token {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(Capabilities{FileMetadata: true})
	}))
	defer server.Close()

	capabilities, err := NewClient(server.URL, "test-login-signing-key").GetCapabilities(context.Background())
	if err != nil || !capabilities.FileMetadata {
		t.Fatalf("GetCapabilities() = %+v, %v", capabilities, err)
	}
}

func TestClientGetUsageAndSetQuota(t *testing.T) {
	t.Parallel()

	const secret = "test-secret"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !Authenticate(secret, r.Header.Get(InternalTokenHeader)) {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/internal/storage/usage":
			if got := r.URL.Query().Get("path"); got != "users/alice" {
				t.Errorf("unexpected usage path %q", got)
			}
			_ = json.NewEncoder(w).Encode(Usage{Path: "users/alice", Bytes: 42})
		case r.Method == http.MethodPut && r.URL.Path == "/internal/storage/quota":
			var request Quota
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("decode quota request: %v", err)
			}
			_ = json.NewEncoder(w).Encode(request)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewClient(server.URL, secret)
	usage, err := client.GetUsage(context.Background(), "users/alice")
	if err != nil || usage.Bytes != 42 {
		t.Fatalf("GetUsage() = %+v, %v", usage, err)
	}
	quota, err := client.SetQuota(context.Background(), "users/alice", 1024)
	if err != nil || quota.MaxBytes != 1024 {
		t.Fatalf("SetQuota() = %+v, %v", quota, err)
	}
}

func TestReclaimReportsBusyLock(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "storage executor is busy", http.StatusLocked)
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-secret")
	if err := client.Reclaim(context.Background(), 73, "test-batch"); !errors.Is(err, ErrReclaimBusy) {
		t.Fatalf("Reclaim() = %v, want ErrReclaimBusy", err)
	}
}

func TestReclaimFailureReasonReportsHTTPStatusWithoutResponseBody(t *testing.T) {
	t.Parallel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "internal proxy response", http.StatusNotFound)
	}))
	defer server.Close()

	client := NewClient(server.URL, "test-secret")
	err := client.Reclaim(context.Background(), 73, "test-batch")
	if got := ReclaimFailureReason(err); err == nil || got != "Storage service returned HTTP 404." {
		t.Fatalf("ReclaimFailureReason(%v) = %q", err, got)
	}
}

func TestNormalizeProvider(t *testing.T) {
	t.Parallel()

	tests := map[string]string{
		"":               ProviderAuto,
		"AUTO":           ProviderAuto,
		"storage-server": ProviderStorageServer,
		"storageServer":  ProviderStorageServer,
		"toolbox":        ProviderToolbox,
		"disabled":       ProviderDisabled,
		"invalid":        ProviderDisabled,
	}
	for input, want := range tests {
		if got := NormalizeProvider(input); got != want {
			t.Errorf("NormalizeProvider(%q) = %q, want %q", input, got, want)
		}
	}
}
