// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package config

import (
	"crypto/tls"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/gin-gonic/gin"
	"k8s.io/utils/ptr"
)

func saveAndSetGinMode(t *testing.T, mode string) {
	t.Helper()
	original := gin.Mode()
	t.Cleanup(func() { gin.SetMode(original) })
	gin.SetMode(mode)
}

func TestIsAllowedDevOrigin(t *testing.T) {
	tests := []struct {
		name         string
		mode         string
		extraOrigins string
		origin       string
		want         bool
	}{
		{name: "release rejects localhost", mode: gin.ReleaseMode, origin: "http://localhost:5180", want: false},
		{
			name: "release ignores custom env", mode: gin.ReleaseMode,
			extraOrigins: "http://192.168.1.20:5180", origin: "http://192.168.1.20:5180", want: false,
		},
		{name: "debug allows localhost http", mode: gin.DebugMode, origin: "http://localhost:5180", want: true},
		{name: "debug allows 127.0.0.1 https", mode: gin.DebugMode, origin: "https://127.0.0.1:8443", want: true},
		{name: "debug allows ipv6 loopback", mode: gin.DebugMode, origin: "http://[::1]:5180", want: true},
		{name: "debug rejects non-local without override", mode: gin.DebugMode, origin: "https://crater.example", want: false},
		{
			name: "debug allows configured extra origin", mode: gin.DebugMode,
			extraOrigins: " http://192.168.1.20:5180 , https://dev.local ", origin: "http://192.168.1.20:5180", want: true,
		},
		{name: "debug rejects origin with path", mode: gin.DebugMode, origin: "http://localhost:5180/api", want: false},
		{name: "debug rejects origin with query", mode: gin.DebugMode, origin: "http://localhost:5180?a=1", want: false},
		{name: "debug rejects non-http scheme", mode: gin.DebugMode, origin: "ftp://localhost:5180", want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveAndSetGinMode(t, tt.mode)
			t.Setenv(EnvDevCORSOrigins, tt.extraOrigins)
			if got := IsAllowedDevOrigin(tt.origin); got != tt.want {
				t.Fatalf("IsAllowedDevOrigin(%q) = %v, want %v", tt.origin, got, tt.want)
			}
		})
	}
}

func TestAllowWebSocketOrigin(t *testing.T) {
	t.Run("debug allows cross-origin", func(t *testing.T) {
		saveAndSetGinMode(t, gin.DebugMode)
		req := httptest.NewRequest(http.MethodGet, "http://localhost:8088/ws", http.NoBody)
		req.Header.Set("Origin", "http://localhost:5180")
		if !AllowWebSocketOrigin(req) {
			t.Fatal("expected debug mode to allow cross-origin WebSocket")
		}
	})

	t.Run("release enforces same origin and allows empty origin", func(t *testing.T) {
		saveAndSetGinMode(t, gin.ReleaseMode)
		noOriginReq := httptest.NewRequest(http.MethodGet, "http://crater.example/ws", http.NoBody)
		if !AllowWebSocketOrigin(noOriginReq) {
			t.Fatal("expected CLI request without Origin header to be allowed")
		}

		sameOriginReq := httptest.NewRequest(http.MethodGet, "https://crater.example/ws", http.NoBody)
		sameOriginReq.Header.Set("Origin", "https://crater.example")
		if !AllowWebSocketOrigin(sameOriginReq) {
			t.Fatal("expected same-origin WebSocket request to be allowed")
		}

		crossOriginReq := httptest.NewRequest(http.MethodGet, "https://crater.example/ws", http.NoBody)
		crossOriginReq.Header.Set("Origin", "https://evil.example")
		if AllowWebSocketOrigin(crossOriginReq) {
			t.Fatal("expected cross-origin WebSocket request to be rejected in release mode")
		}
	})
}

func TestShouldUseSecureCookie(t *testing.T) {
	tests := []struct {
		name string
		mode string
		tls  bool
		xfp  string
		want bool
	}{
		{name: "release always secure on plain http", mode: gin.ReleaseMode, want: true},
		{name: "debug plain http allows insecure cookie", mode: gin.DebugMode, want: false},
		{name: "debug tls uses secure cookie", mode: gin.DebugMode, tls: true, want: true},
		{name: "debug forwarded https uses secure cookie", mode: gin.DebugMode, xfp: "https", want: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveAndSetGinMode(t, tt.mode)
			req := httptest.NewRequest(http.MethodPost, "http://localhost:8088/api/v1/tensorboard/tb/access", http.NoBody)
			if tt.tls {
				req.TLS = &tls.ConnectionState{}
			}
			if tt.xfp != "" {
				req.Header.Set("X-Forwarded-Proto", tt.xfp)
			}
			if got := ShouldUseSecureCookie(req); got != tt.want {
				t.Fatalf("ShouldUseSecureCookie() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestResolveTensorboardIngressAuth(t *testing.T) {
	tests := []struct {
		name       string
		mode       string
		env        string
		configured *bool
		want       bool
		wantErr    bool
	}{
		{name: "release respects false config", mode: gin.ReleaseMode, configured: ptr.To(false), want: false},
		{name: "release ignores env override", mode: gin.ReleaseMode, env: "false", configured: ptr.To(true), want: true},
		{name: "debug defaults to true", mode: gin.DebugMode, configured: ptr.To(false), want: true},
		{name: "debug honors explicit false", mode: gin.DebugMode, env: "false", configured: ptr.To(true), want: false},
		{name: "debug rejects invalid bool", mode: gin.DebugMode, env: "invalid", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			saveAndSetGinMode(t, tt.mode)
			t.Setenv(EnvDevTensorboardIngressAuth, tt.env)
			got, err := ResolveTensorboardIngressAuth(&TensorboardConfig{IngressAuthEnabled: tt.configured})
			if (err != nil) != tt.wantErr {
				t.Fatalf("ResolveTensorboardIngressAuth() err = %v, wantErr %v", err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Fatalf("ResolveTensorboardIngressAuth() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestConfiguredDevEnvKeys(t *testing.T) {
	t.Setenv(EnvDevTensorboardIngressAuth, "false")
	t.Setenv(EnvDevCORSOrigins, "http://127.0.0.1:5180")
	t.Setenv("CRATER_DEV_EMPTY", "   ")

	keys := ConfiguredDevEnvKeys()
	if !slices.Contains(keys, EnvDevTensorboardIngressAuth) || !slices.Contains(keys, EnvDevCORSOrigins) {
		t.Fatalf("expected configured dev keys, got %v", keys)
	}
	if slices.Contains(keys, "CRATER_DEV_EMPTY") {
		t.Fatalf("did not expect empty dev key in %v", keys)
	}
}
