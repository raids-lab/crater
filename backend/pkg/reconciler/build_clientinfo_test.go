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

package reconciler

import (
	"testing"

	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	imageservice "github.com/raids-lab/crater/internal/service/image"
	"github.com/raids-lab/crater/pkg/packer"
)

func TestResolveBuildClientInfo(t *testing.T) {
	tests := []struct {
		name        string
		annotations map[string]string
		want        string
	}{
		{
			name: "cli",
			annotations: map[string]string{
				packer.AnnotationKeyClientInfo: `{"type":"cli","version":"1.2.3"}`,
			},
			want: `{"type":"cli","version":"1.2.3"}`,
		},
		{
			name: "web",
			annotations: map[string]string{
				packer.AnnotationKeyClientInfo: `{"type":"web","os":"Windows","browser":"Chrome"}`,
			},
			want: `{"type":"web","os":"Windows","browser":"Chrome"}`,
		},
		{
			name:        "missing",
			annotations: map[string]string{},
			want:        "",
		},
		{
			name: "malformed",
			annotations: map[string]string{
				packer.AnnotationKeyClientInfo: `{"type":"web"`,
			},
			want: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := string(imageservice.BuildRecordFromJob(&batchv1.Job{ObjectMeta: metav1.ObjectMeta{Annotations: tt.annotations}}).ClientInfo); got != tt.want {
				t.Fatalf("BuildRecordFromJob().ClientInfo = %q, want %q", got, tt.want)
			}
		})
	}
}
