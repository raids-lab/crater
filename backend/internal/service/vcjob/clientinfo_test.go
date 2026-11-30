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

	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
)

func TestResolveClientInfo(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		annotations map[string]string
		wantType    model.ClientType
		wantVersion string
	}{
		{
			name:     "missing annotations are unknown",
			wantType: model.ClientTypeUnknown,
		},
		{
			name: "cli with version",
			annotations: map[string]string{
				AnnotationKeyClientType:    string(model.ClientTypeCLI),
				AnnotationKeyClientVersion: "1.4.1",
			},
			wantType:    model.ClientTypeCLI,
			wantVersion: "1.4.1",
		},
		{
			name: "cli without version",
			annotations: map[string]string{
				AnnotationKeyClientType: string(model.ClientTypeCLI),
			},
			wantType: model.ClientTypeCLI,
		},
		{
			name: "web ignores stray version",
			annotations: map[string]string{
				AnnotationKeyClientType:    string(model.ClientTypeWeb),
				AnnotationKeyClientVersion: "1.4.1",
			},
			wantType: model.ClientTypeWeb,
		},
		{
			name: "invalid type becomes unknown",
			annotations: map[string]string{
				AnnotationKeyClientType: "frontend",
			},
			wantType: model.ClientTypeUnknown,
		},
		{
			name: "invalid version is dropped",
			annotations: map[string]string{
				AnnotationKeyClientType:    string(model.ClientTypeCLI),
				AnnotationKeyClientVersion: "../etc/passwd",
			},
			wantType: model.ClientTypeCLI,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			gotType, gotVersion := ResolveClientInfo(test.annotations)
			if gotType != test.wantType {
				t.Fatalf("type = %q, want %q", gotType, test.wantType)
			}
			version := ""
			if gotVersion != nil {
				version = *gotVersion
			}
			if version != test.wantVersion {
				t.Fatalf("version = %q, want %q", version, test.wantVersion)
			}
		})
	}
}

func TestApplyClientInfoToRecord(t *testing.T) {
	t.Parallel()

	job := &batch.Job{ObjectMeta: metav1.ObjectMeta{Annotations: map[string]string{
		AnnotationKeyClientType:    string(model.ClientTypeCLI),
		AnnotationKeyClientVersion: "1.4.1",
	}}}
	record := &model.Job{ClientType: model.ClientTypeUnknown}
	ApplyClientInfoToRecord(record, job)
	if record.ClientType != model.ClientTypeCLI {
		t.Fatalf("type = %q, want cli", record.ClientType)
	}
	if record.ClientVersion == nil || *record.ClientVersion != "1.4.1" {
		t.Fatalf("version = %v, want 1.4.1", record.ClientVersion)
	}

	ApplyClientInfoToRecord(record, nil)
	if record.ClientType != model.ClientTypeUnknown || record.ClientVersion != nil {
		t.Fatalf("nil job = %q/%v, want unknown/nil", record.ClientType, record.ClientVersion)
	}

	ApplyClientInfoToRecord(nil, job)
}
