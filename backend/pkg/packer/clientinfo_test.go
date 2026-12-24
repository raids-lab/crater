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

package packer

import (
	"testing"

	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/util"
)

func TestClientInfoAnnotation(t *testing.T) {
	tests := []struct {
		name string
		info util.ClientInfo
		want string
	}{
		{
			name: "cli",
			info: util.ClientInfo{Type: model.ClientTypeCLI, Version: "1.2.3"},
			want: `{"type":"cli","version":"1.2.3"}`,
		},
		{
			name: "web",
			info: util.ClientInfo{Type: model.ClientTypeWeb, OS: "Linux", Browser: "Firefox"},
			want: `{"type":"web","os":"Linux","browser":"Firefox"}`,
		},
		{
			name: "unknown",
			info: util.ClientInfo{},
			want: `{"type":"unknown"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := clientInfoAnnotation(tt.info); got != tt.want {
				t.Fatalf("clientInfoAnnotation() = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestDockerfileJobIncludesClientInfo(t *testing.T) {
	job := dockerfileJob(&BuildKitReq{
		JobName:     "build-job",
		Namespace:   "jobs",
		Dockerfile:  ptr.To("FROM registry.example/base:1.0"),
		Description: ptr.To("demo"),
		ImageLink:   "registry.example/user/demo:v1",
		BuildSource: model.Dockerfile,
		ClientInfo:  util.ClientInfo{Type: model.ClientTypeCLI, Version: "1.2.3"},
	}, nil, nil)
	if got := job.Annotations[AnnotationKeyClientInfo]; got != `{"type":"cli","version":"1.2.3"}` {
		t.Fatalf("client info annotation = %q", got)
	}
}
