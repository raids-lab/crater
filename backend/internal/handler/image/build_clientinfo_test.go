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

package image

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/imageregistry"
	"github.com/raids-lab/crater/pkg/packer"
)

type capturingImagePacker struct {
	packer.ImagePackerInterface
	dockerfile *packer.BuildKitReq
	envd       *packer.EnvdReq
}

func (p *capturingImagePacker) CreateFromDockerfile(_ context.Context, data *packer.BuildKitReq) error {
	p.dockerfile = data
	return nil
}

func (p *capturingImagePacker) CreateFromEnvd(_ context.Context, data *packer.EnvdReq) error {
	p.envd = data
	return nil
}

type noopImageRegistry struct {
	imageregistry.ImageRegistryInterface
}

func (noopImageRegistry) CheckOrCreateProjectForUser(context.Context, string) error { return nil }

func TestImageBuildHandlersCaptureClientInfo(t *testing.T) {
	for _, tc := range []struct {
		name    string
		path    string
		payload string
		check   func(t *testing.T, manager *ImagePackMgr)
	}{
		{
			name:    "pip apt",
			path:    "/api/v1/images/kaniko",
			payload: `{"image":"registry.example/base:1.0","name":"demo","tag":"v1"}`,
			check: func(t *testing.T, manager *ImagePackMgr) {
				requireBuildClientInfo(t, manager.imagePacker.(*capturingImagePacker).dockerfile.ClientInfo)
			},
		},
		{
			name:    "dockerfile",
			path:    "/api/v1/images/dockerfile",
			payload: `{"dockerfile":"FROM registry.example/base:1.0\n","name":"demo","tag":"v1"}`,
			check: func(t *testing.T, manager *ImagePackMgr) {
				requireBuildClientInfo(t, manager.imagePacker.(*capturingImagePacker).dockerfile.ClientInfo)
			},
		},
		{
			name:    "envd",
			path:    "/api/v1/images/envd",
			payload: `{"envd":"def build():\n    pass\n","name":"demo","tag":"v1","python":"3.10","buildSource":"EnvdRaw"}`,
			check: func(t *testing.T, manager *ImagePackMgr) {
				requireBuildClientInfo(t, manager.imagePacker.(*capturingImagePacker).envd.ClientInfo)
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			setupImageConflictTestDB(t)
			gin.SetMode(gin.TestMode)
			capture := &capturingImagePacker{}
			manager := &ImagePackMgr{imagePacker: capture, imageRegistry: noopImageRegistry{}}
			router := gin.New()
			router.Use(func(c *gin.Context) {
				util.SetJWTContext(c, util.JWTMessage{UserID: 1, Username: "alice"})
				c.Next()
			})
			manager.RegisterProtected(router.Group("/api/v1/images"))

			request := httptest.NewRequest(http.MethodPost, tc.path, strings.NewReader(tc.payload))
			request.Header.Set("Content-Type", "application/json")
			request.Header.Set("User-Agent", "crater-cli/1.2.3")
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, request)
			if recorder.Code != http.StatusOK {
				t.Fatalf("build status = %d: %s", recorder.Code, recorder.Body)
			}
			tc.check(t, manager)
		})
	}
}

func requireBuildClientInfo(t *testing.T, info util.ClientInfo) {
	t.Helper()
	if info.Type != model.ClientTypeCLI || info.Version != "1.2.3" {
		t.Fatalf("build client info = %+v, want CLI 1.2.3", info)
	}
}
