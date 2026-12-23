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

package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/raids-lab/crater/pkg/config"
)

func newCORSTestRouter() *gin.Engine {
	r := gin.New()
	r.Use(DebugCORS())
	r.GET("/ping", func(c *gin.Context) {
		c.Status(http.StatusOK)
	})
	return r
}

func TestDebugCORS(t *testing.T) {
	tests := []struct {
		name           string
		mode           string
		extraOrigins   string
		method         string
		origin         string
		wantStatus     int
		wantAllowOrig  string
		wantAllowCreds string
	}{
		{
			name:           "debug preflight allows localhost",
			mode:           gin.DebugMode,
			method:         http.MethodOptions,
			origin:         "http://localhost:5180",
			wantStatus:     http.StatusNoContent,
			wantAllowOrig:  "http://localhost:5180",
			wantAllowCreds: "true",
		},
		{
			name:           "debug get allows 127.0.0.1",
			mode:           gin.DebugMode,
			method:         http.MethodGet,
			origin:         "http://127.0.0.1:5180",
			wantStatus:     http.StatusOK,
			wantAllowOrig:  "http://127.0.0.1:5180",
			wantAllowCreds: "true",
		},
		{
			name:       "debug rejects arbitrary remote origin",
			mode:       gin.DebugMode,
			method:     http.MethodGet,
			origin:     "https://evil.example",
			wantStatus: http.StatusOK,
		},
		{
			name:           "debug allows custom override origin",
			mode:           gin.DebugMode,
			extraOrigins:   "http://192.168.1.10:5180",
			method:         http.MethodOptions,
			origin:         "http://192.168.1.10:5180",
			wantStatus:     http.StatusNoContent,
			wantAllowOrig:  "http://192.168.1.10:5180",
			wantAllowCreds: "true",
		},
		{
			name:         "release ignores localhost and custom override",
			mode:         gin.ReleaseMode,
			extraOrigins: "http://localhost:5180",
			method:       http.MethodGet,
			origin:       "http://localhost:5180",
			wantStatus:   http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			originalMode := gin.Mode()
			t.Cleanup(func() { gin.SetMode(originalMode) })
			gin.SetMode(tt.mode)
			t.Setenv(config.EnvDevCORSOrigins, tt.extraOrigins)

			req := httptest.NewRequest(tt.method, "/ping", http.NoBody)
			if tt.origin != "" {
				req.Header.Set("Origin", tt.origin)
			}
			rec := httptest.NewRecorder()
			newCORSTestRouter().ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Fatalf("status = %d, want %d", rec.Code, tt.wantStatus)
			}
			if got := rec.Header().Get("Access-Control-Allow-Origin"); got != tt.wantAllowOrig {
				t.Fatalf("Access-Control-Allow-Origin = %q, want %q", got, tt.wantAllowOrig)
			}
			if got := rec.Header().Get("Access-Control-Allow-Credentials"); got != tt.wantAllowCreds {
				t.Fatalf("Access-Control-Allow-Credentials = %q, want %q", got, tt.wantAllowCreds)
			}
		})
	}
}
