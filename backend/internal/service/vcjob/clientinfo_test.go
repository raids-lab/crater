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

package vcjob

import (
	"testing"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/util"
)

func TestApplyAndResolveClientInfo(t *testing.T) {
	tests := []struct {
		name string
		info util.ClientInfo
		want string
	}{
		{
			name: "cli",
			info: util.ClientInfo{Type: model.ClientTypeCLI, Version: "1.4.1"},
			want: `{"type":"cli","version":"1.4.1"}`,
		},
		{
			name: "web",
			info: util.ClientInfo{
				Type:    model.ClientTypeWeb,
				OS:      "Windows",
				Browser: "Chrome",
			},
			want: `{"type":"web","os":"Windows","browser":"Chrome"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			annotations := map[string]string{}
			ApplyClientInfoAnnotations(annotations, tt.info)
			if got := annotations[AnnotationKeyClientInfo]; got != tt.want {
				t.Fatalf("annotation = %s, want %s", got, tt.want)
			}
			if got := string(ResolveClientInfo(annotations)); got != tt.want {
				t.Fatalf("resolved = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestResolveClientInfoRejectsMalformedAnnotation(t *testing.T) {
	if got := ResolveClientInfo(map[string]string{
		AnnotationKeyClientInfo: `{"type":"web"`,
	}); got != nil {
		t.Fatalf("malformed annotation = %s, want nil", got)
	}
}
