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
	"encoding/json"
	"strconv"

	"gorm.io/datatypes"
	batchv1 "k8s.io/api/batch/v1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/util"
)

// BuildRecordFromJob converts Job annotations for both submission and legacy reconciliation.
func BuildRecordFromJob(job *batchv1.Job) model.Kaniko {
	a := job.Annotations
	userID, _ := strconv.ParseUint(a[BuildUserAnnotation], 10, 64)
	description, script := a["build-data/Description"], a["build-data/Script"]
	var tags, archs []string
	_ = json.Unmarshal([]byte(a["build-data/Tags"]), &tags)
	_ = json.Unmarshal([]byte(a["build-data/Archs"]), &archs)
	var info datatypes.JSON
	if decoded := util.DecodeClientInfo([]byte(a["build-data/ClientInfo"])); decoded != nil {
		info = util.EncodeClientInfo(*decoded)
	}
	return model.Kaniko{UserID: uint(userID), ImagePackName: job.Name, ImageLink: a[BuildLinkAnnotation],
		NameSpace: job.Namespace, Status: model.BuildJobInitial, Description: &description, Dockerfile: &script,
		BuildSource: model.BuildSource(a["build-data/Source"]), ClientInfo: info,
		Tags: datatypes.NewJSONType(tags), Template: a["build-data/Template"], Archs: datatypes.NewJSONType(archs)}
}
