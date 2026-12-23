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

	"github.com/raids-lab/crater/dao/query"
	imageservice "github.com/raids-lab/crater/internal/service/image"
)

func (mgr *ImagePackMgr) checkImageLinkConflict(ctx context.Context, userID uint, imageLink string) error {
	if err := imageservice.CheckBuildRecords(ctx, query.Q.DB(), userID, imageLink); err != nil {
		return err
	}
	if mgr.imagepackClient == nil {
		return nil
	}
	return imageservice.CheckBuildJobs(ctx, mgr.imagepackClient.Client, UserNameSpace, imageLink, "")
}
