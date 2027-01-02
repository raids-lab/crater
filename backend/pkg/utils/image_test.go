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

package utils

import (
	"strings"
	"testing"
)

func TestSnapshotSourceImageName(t *testing.T) {
	t.Parallel()
	digest := "sha256:" + strings.Repeat("a", 64)
	for _, tt := range []struct{ image, repository, tag string }{
		{"harbor.example:5443/project/team/notebook:stable", "team/notebook", "stable"},
		{"harbor.example:5443/project/team/notebook:stable@" + digest, "team/notebook", "stable"},
		{"harbor.example:5443/project/team/notebook@" + digest, "team/notebook", ""},
		{"registry.example:5000/notebook@" + digest, "notebook", ""},
		{"notebook@" + digest, "notebook", ""},
	} {
		repository, tag, err := GetImageNameAndTag(tt.image)
		if err != nil || repository != tt.repository || tag != tt.tag {
			t.Errorf("GetImageNameAndTag(%q) = (%q, %q, %v), want (%q, %q, nil)",
				tt.image, repository, tag, err, tt.repository, tt.tag)
		}
	}
	if _, _, err := GetImageNameAndTag("harbor.example/project/notebook@sha256:bad"); err == nil {
		t.Error("accepted a malformed digest")
	}
	for _, suffix := range []string{"@" + digest, ":stable@" + digest} {
		host, project, repo, artifact, err := SplitImageLink("harbor.example:5443/project/team/notebook" + suffix)
		if err != nil || host != "harbor.example:5443" || project != "project" || repo != "team/notebook" || artifact != digest {
			t.Errorf("unexpected Harbor artifact: %s/%s/%s %s (%v)", host, project, repo, artifact, err)
		}
	}
}
