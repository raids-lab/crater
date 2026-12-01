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
	"encoding/json"
	"testing"

	"github.com/raids-lab/crater/dao/model"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
)

func TestGetLabelAndAnnotationsClientInfo(t *testing.T) {
	token := util.JWTMessage{Username: "alice", AccountName: "default"}
	common := &CreateJobCommon{Name: "demo"}
	_, annotations, _ := getLabelAndAnnotations(
		CraterJobTypeJupyter,
		token,
		"base",
		common,
		nil,
		util.ClientInfo{Type: model.ClientTypeCLI, Version: "1.4.1"},
	)

	var info util.ClientInfo
	if err := json.Unmarshal([]byte(annotations[vcjobservice.AnnotationKeyClientInfo]), &info); err != nil {
		t.Fatalf("decode annotation: %v", err)
	}
	if info.Type != model.ClientTypeCLI || info.Version != "1.4.1" {
		t.Fatalf("annotation = %+v", info)
	}
}
