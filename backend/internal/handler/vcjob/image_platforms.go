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
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/go-containerregistry/pkg/name"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	imageservice "github.com/raids-lab/crater/internal/service/image"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

func taskImages(tasks []TaskReq) []*ImageBaseInfo {
	images := make([]*ImageBaseInfo, len(tasks))
	for i := range tasks {
		images[i] = &tasks[i].Image
	}
	return images
}

// Resolve a tag once per job, even if different roles use the same mutable tag.
// Only the in-memory Pod inputs are changed. The submitted template retains the original reference.
func (mgr *VolcanojobMgr) resolveJobImages(
	ctx context.Context, token util.JWTMessage, selectors []v1.NodeSelectorRequirement, images []*ImageBaseInfo,
) error {
	cache := make(map[string]imageregistry.ResolvedImage)
	privateHints := make(map[string][]string)
	for _, image := range images {
		ref := image.ImageLink
		key := ref
		if len(images) > 1 {
			// Use the registry client's identity, including its default tag and namespace.
			if parsed, err := name.ParseReference(ref); err == nil {
				key = parsed.Name()
			}
		}
		result, ok := cache[key]
		if !ok {
			var err error
			result, err = mgr.resolveImage(ctx, ref)
			switch {
			case errors.Is(err, imageregistry.ErrRegistryUnauthorized):
				result = imageregistry.ResolvedImage{}
			case errors.Is(err, imageregistry.ErrRegistryUnavailable):
				return bizerr.BadGateway.BadGateway.Wrap(err, fmt.Sprintf("cannot verify job image %q", ref))
			case err != nil:
				return bizerr.BadRequest.ParameterError.Wrap(err, fmt.Sprintf("cannot verify job image %q: %v", ref, err))
			case result.ImageLink == "" || len(result.Archs) == 0:
				return bizerr.Internal.ServiceError.New(fmt.Sprintf("incomplete registry platform result for %q", ref))
			}
			cache[key] = result
		}

		platforms := result.Archs
		if result.ImageLink == "" {
			// Kubelet may have pull credentials unavailable to Crater. Never pin
			// a digest we could not read or treat a catalog hint as verified.
			platforms = image.Archs
			if len(platforms) == 0 {
				var err error
				if platforms, ok = privateHints[ref]; !ok {
					platforms, err = privateImagePlatforms(ctx, token, ref)
					if err != nil {
						return err
					}
					privateHints[ref] = platforms
				}
			}
			klog.FromContext(ctx).Info("Using unverified private image platforms", "image", ref, "platforms", platforms)
		} else {
			image.ImageLink = result.ImageLink
		}
		archs, err := intersectImagePlatforms(ref, platforms, selectors)
		if err != nil {
			return err
		}
		image.schedulingArchs = archs
	}
	return nil
}

// For clients without a hint, prefer the user's own registrations over shared
// ones. An empty row carries no evidence. Never guess between conflicting rows.
func privateImagePlatforms(ctx context.Context, token util.JWTMessage, ref string) ([]string, error) {
	db, _ := imageservice.VisibleQuery(ctx, query.Q, token.UserID, token.AccountID, false, "")
	var rows []model.Image
	if err := db.Select("images.user_id", "images.archs").Where("images.image_link = ?", ref).Find(&rows).Error; err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "check visible image registrations")
	}
	for _, own := range []bool{true, false} {
		var hint []string
		for i := range rows {
			row := &rows[i]
			if (row.UserID == token.UserID) != own || len(row.Archs.Data()) == 0 {
				continue
			}
			archs, err := intersectImagePlatforms(ref, row.Archs.Data(), nil)
			if err != nil {
				return nil, err
			}
			slices.Sort(archs)
			if hint != nil && !slices.Equal(hint, archs) {
				return nil, bizerr.BadRequest.ParameterError.New(fmt.Sprintf(
					"conflicting registrations for private image %q: specify the image architecture", ref))
			}
			hint = archs
		}
		if hint != nil {
			return hint, nil
		}
	}
	// Preserve the legacy default for unregistered links and old snapshots.
	return []string{"linux/amd64"}, nil
}

func intersectImagePlatforms(ref string, platforms []string, selectors []v1.NodeSelectorRequirement) ([]string, error) {
	var constraints []v1.NodeSelectorRequirement
	for _, expr := range selectors {
		if expr.Key == v1.LabelArchStable || expr.Key == v1.LabelOSStable {
			constraints = append(constraints, expr)
		}
	}
	var matcher *nodeaffinity.NodeSelector
	if len(constraints) > 0 {
		var err error
		matcher, err = nodeaffinity.NewNodeSelector(&v1.NodeSelector{
			NodeSelectorTerms: []v1.NodeSelectorTerm{{MatchExpressions: constraints}},
		})
		if err != nil {
			return nil, bizerr.BadRequest.ParameterError.Wrap(err, fmt.Sprintf("image %q has an invalid node selector: %v", ref, err))
		}
	}
	var archs []string
	for _, platform := range platforms {
		arch := strings.TrimPrefix(platform, "linux/")
		switch arch {
		case "amd64", "arm64":
		default:
			return nil, bizerr.BadRequest.ParameterError.New(fmt.Sprintf("image %q has unsupported platform %q", ref, platform))
		}
		if matcher != nil && !matcher.Match(&v1.Node{ObjectMeta: metav1.ObjectMeta{
			Labels: map[string]string{v1.LabelOSStable: "linux", v1.LabelArchStable: arch},
		}}) {
			continue
		}
		if !slices.Contains(archs, arch) {
			archs = append(archs, arch)
		}
	}
	if len(archs) == 0 {
		return nil, bizerr.BadRequest.ParameterError.New(fmt.Sprintf("node selectors do not allow any platform %v of image %q", platforms, ref))
	}
	return archs, nil
}
