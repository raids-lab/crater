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
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/bytedance/mockey"
	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

func TestWorkloadPlatformsAcrossCreateHandlers(t *testing.T) {
	const tag = "registry.example/work:latest"
	const worker = "registry.example/worker:latest"
	const template = "{\"task\":{\"image\":\"registry.example/work:latest\"}}"
	digest := "@sha256:" + strings.Repeat("1", 64)
	fixture := newConfirmedCreateFixture(t, "", func(mgr *VolcanojobMgr) {
		mgr.resolveImage = func(_ context.Context, ref string) (imageregistry.ResolvedImage, error) {
			platforms := []string{"linux/amd64", "linux/arm64"}
			if ref == worker {
				platforms = []string{"linux/arm64"}
			}
			return imageregistry.ResolvedImage{ImageLink: strings.TrimSuffix(ref, ":latest") + digest, Archs: platforms}, nil
		}
	})
	mockey.Mock((*VolcanojobMgr).submitJob).Return(nil).Build()
	for _, route := range []string{"training", "jupyter", "webide", "pytorch", "tensorflow"} {
		t.Run(route, func(t *testing.T) {
			image := ImageBaseInfo{ImageLink: tag, Archs: []string{"linux/386"}}
			data := map[string]any{"name": "platforms", "workingDir": "/workspace", "image": image, "template": template,
				"selectors": []v1.NodeSelectorRequirement{{Key: v1.LabelHostname, Operator: v1.NodeSelectorOpIn, Values: []string{"chosen"}}}}
			expected := []string{tag}
			if route == "tensorflow" || route == "pytorch" {
				data["tasks"] = []TaskReq{{Name: "master", Replicas: 1, Image: image}, {Name: "worker", Replicas: 2, Image: ImageBaseInfo{ImageLink: worker}}}
				expected = append(expected, worker)
			}
			b, err := json.Marshal(data)
			if err != nil {
				t.Fatal(err)
			}
			req := httptest.NewRequest(http.MethodPost, "/jobs/"+route, bytes.NewReader(b))
			req.Header.Set("Content-Type", "application/json")
			resp := httptest.NewRecorder()
			fixture.router.ServeHTTP(resp, req)
			var result struct{ Data batch.Job }
			if resp.Code != http.StatusOK || json.Unmarshal(resp.Body.Bytes(), &result) != nil {
				t.Fatalf("create: %d %s", resp.Code, resp.Body.String())
			}
			if result.Data.Annotations[AnnotationKeyTaskTemplate] != template || len(result.Data.Spec.Tasks) != len(expected) {
				t.Fatalf("unexpected job: %#v", result.Data)
			}
			for i, task := range result.Data.Spec.Tasks {
				spec := task.Template.Spec
				if spec.Containers[0].Image != strings.TrimSuffix(expected[i], ":latest")+digest {
					t.Fatal(spec.Containers[0].Image)
				}
				check := func(os, arch, host string, want bool) {
					t.Helper()
					ok, err := nodeaffinity.GetRequiredNodeAffinity(&v1.Pod{Spec: spec}).Match(&v1.Node{ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{
						v1.LabelArchStable: arch, v1.LabelOSStable: os, v1.LabelHostname: host,
					}}})
					if err != nil || ok != want {
						t.Fatalf("task %s: %s/%s host=%s matched=%t err=%v", task.Name, os, arch, host, ok, err)
					}
				}
				check("linux", "amd64", "chosen", i == 0)
				check("linux", "arm64", "chosen", true)
				check("linux", "arm64", "elsewhere", false)
				check("linux", "s390x", "chosen", false)
				check("windows", "amd64", "chosen", false)
			}
		})
	}
}

func TestMutableImageResolvedOncePerSubmission(t *testing.T) {
	const ref = "registry.example/app:latest"
	results := []imageregistry.ResolvedImage{
		{ImageLink: "registry.example/app@sha256:" + strings.Repeat("1", 64), Archs: []string{"linux/amd64"}},
		{ImageLink: "registry.example/app@sha256:" + strings.Repeat("2", 64), Archs: []string{"linux/arm64"}},
	}
	calls := 0
	mgr := VolcanojobMgr{resolveImage: func(_ context.Context, input string) (imageregistry.ResolvedImage, error) {
		if input != ref || calls >= len(results) {
			t.Fatalf("unexpected lookup %q", input)
		}
		r := results[calls]
		calls++
		return r, nil
	}}
	for _, res := range results {
		tasks := []TaskReq{
			{Image: ImageBaseInfo{ImageLink: ref}},
			{Image: ImageBaseInfo{ImageLink: "registry.example/app"}},
			{Image: ImageBaseInfo{ImageLink: ref}},
		}
		if err := mgr.resolveJobImages(t.Context(), util.JWTMessage{}, nil, taskImages(tasks)); err != nil {
			t.Fatal(err)
		}
		for _, task := range tasks {
			if task.Image.ImageLink != res.ImageLink || !slices.Equal(task.Image.schedulingArchs, []string{strings.TrimPrefix(res.Archs[0], "linux/")}) {
				t.Fatal(task.Image)
			}
		}
	}
}

func TestPlatformIntersection(t *testing.T) {
	constraints := []v1.NodeSelectorRequirement{
		{Key: v1.LabelArchStable, Operator: v1.NodeSelectorOpNotIn, Values: []string{"amd64"}},
		{Key: v1.LabelOSStable, Operator: v1.NodeSelectorOpIn, Values: []string{"linux"}},
	}
	got, err := intersectImagePlatforms("app", []string{"linux/amd64", "linux/arm64"}, constraints)
	if err != nil || !slices.Equal(got, []string{"arm64"}) {
		t.Fatalf("archs=%v err=%v", got, err)
	}
	if _, err := intersectImagePlatforms("app", []string{"linux/amd64"}, constraints); err == nil {
		t.Fatal("accepted disjoint architecture selector")
	}
}

func TestPrivateImageFallbackUsesVisibleHints(t *testing.T) {
	db := privateImageTestDB(t)
	const ref = "private.example/work:latest"
	token := util.JWTMessage{UserID: 7, AccountID: 11}
	denied := imageregistry.ErrRegistryUnauthorized
	lookups := 0
	mgr := VolcanojobMgr{resolveImage: func(context.Context, string) (imageregistry.ResolvedImage, error) {
		lookups++
		return imageregistry.ResolvedImage{}, denied
	}}
	known := model.Image{UserID: 8, ImageLink: ref, Archs: datatypes.NewJSONType([]string{"linux/arm64"})}
	if err := db.Create(&known).Error; err != nil {
		t.Fatal(err)
	}
	// An unknown registration in this user's catalog cannot disclose the other user's private architecture.
	if err := db.Create(&model.Image{UserID: token.UserID, ImageLink: ref}).Error; err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name       string
		hint, want []string
	}{
		{"implicit amd64", nil, []string{"amd64"}},
		{"explicit arm64", []string{"linux/arm64"}, []string{"arm64"}},
		{"invalid hint", []string{"not-an-architecture"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			image := ImageBaseInfo{ImageLink: ref, Archs: tc.hint}
			err := mgr.resolveJobImages(t.Context(), token, nil, []*ImageBaseInfo{&image})
			if (err == nil) != (tc.want != nil) || image.ImageLink != ref || !slices.Equal(image.schedulingArchs, tc.want) {
				t.Fatalf("image=%+v err=%v", image, err)
			}
		})
	}
	image := ImageBaseInfo{ImageLink: ref}
	for _, failure := range []error{imageregistry.ErrRegistryUnavailable, imageregistry.ErrImageNotFound, imageregistry.ErrNoSupportedPlatforms, imageregistry.ErrAmbiguousPlatforms, imageregistry.ErrInvalidImageReference} {
		denied = failure
		if err := mgr.resolveJobImages(t.Context(), token, nil, []*ImageBaseInfo{&image}); err == nil {
			t.Fatalf("allowed fallback for %v", failure)
		}
	}
	denied = imageregistry.ErrRegistryUnauthorized
	if err := db.Create(&model.ImageAccount{ImageID: known.ID, AccountID: token.AccountID}).Error; err != nil {
		t.Fatal(err)
	}
	// A denied lookup is shared, but each submitted spelling has its own catalog evidence.
	alias := ImageBaseInfo{ImageLink: "private.example/work"}
	lookups = 0
	if err := mgr.resolveJobImages(t.Context(), token, nil, []*ImageBaseInfo{&alias, &image}); err != nil || lookups != 1 ||
		!slices.Equal(alias.schedulingArchs, []string{"amd64"}) || !slices.Equal(image.schedulingArchs, []string{"arm64"}) {
		t.Fatalf("alias=%+v image=%+v lookups=%d err=%v", alias, image, lookups, err)
	}
	checkPrivateImageConflicts(t, db, &mgr, token, ref)
}

func privateImageTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := db.AutoMigrate(&model.Image{}, &model.ImageUser{}, &model.ImageAccount{}); err != nil {
		t.Fatal(err)
	}
	original := query.Q
	query.Q = query.Use(db)
	t.Cleanup(func() { query.Q = original })
	return db
}

func checkPrivateImageConflicts(t *testing.T, db *gorm.DB, mgr *VolcanojobMgr, token util.JWTMessage, ref string) {
	t.Helper()
	check := func(name string, hint, want []string, selectors ...v1.NodeSelectorRequirement) {
		t.Helper()
		input := ImageBaseInfo{ImageLink: ref, Archs: hint}
		err := mgr.resolveJobImages(t.Context(), token, selectors, []*ImageBaseInfo{&input})
		if (err != nil) != (want == nil) || input.ImageLink != ref || !slices.Equal(input.schedulingArchs, want) {
			t.Fatalf("%s: image=%+v want=%v err=%v", name, input, want, err)
		}
	}
	amd := []string{"amd64"}
	arm := []string{"arm64"}
	check("client overrides shared", amd, amd)
	check("shared hint conflicts with node", nil, nil, v1.NodeSelectorRequirement{
		Key: v1.LabelArchStable, Operator: v1.NodeSelectorOpIn, Values: amd,
	})
	register := func(archs ...string) {
		t.Helper()
		if err := db.Create(&model.Image{UserID: token.UserID, ImageLink: ref, Archs: datatypes.NewJSONType(archs)}).Error; err != nil {
			t.Fatal(err)
		}
	}
	register("linux/amd64")
	register("amd64", "linux/amd64")
	check("manual registration overrides shared", nil, amd)
	register("linux/arm64")
	check("conflicting private hints need a choice", nil, nil)
	check("explicit hint resolves conflicts", arm, arm)
	check("invalid hint still rejected", []string{"linux/386"}, nil)
	check("explicit hint conflicts with node", arm, nil, v1.NodeSelectorRequirement{
		Key: v1.LabelArchStable, Operator: v1.NodeSelectorOpIn, Values: amd,
	})
}

func TestPlatformAffinityPreservesRequiredTermsAndPreferences(t *testing.T) {
	zone := v1.NodeSelectorRequirement{Key: "zone", Operator: v1.NodeSelectorOpIn, Values: []string{"east"}}
	node := &v1.NodeAffinity{
		RequiredDuringSchedulingIgnoredDuringExecution: &v1.NodeSelector{NodeSelectorTerms: []v1.NodeSelectorTerm{
			{MatchExpressions: []v1.NodeSelectorRequirement{zone}}, {},
		}},
		PreferredDuringSchedulingIgnoredDuringExecution: []v1.PreferredSchedulingTerm{{
			Weight: 5, Preference: v1.NodeSelectorTerm{MatchExpressions: []v1.NodeSelectorRequirement{zone}},
		}},
	}
	base := &v1.Affinity{NodeAffinity: node}
	got := GenerateArchitectureNodeAffinity(ImageBaseInfo{schedulingArchs: []string{"amd64", "arm64"}}, base)
	terms := got.NodeAffinity.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms
	if len(terms) != 2 || len(terms[0].MatchExpressions) != 3 || len(terms[1].MatchExpressions) != 0 ||
		len(node.RequiredDuringSchedulingIgnoredDuringExecution.NodeSelectorTerms[0].MatchExpressions) != 1 ||
		len(got.NodeAffinity.PreferredDuringSchedulingIgnoredDuringExecution) != 1 {
		t.Fatalf("unexpected affinity: %#v", got.NodeAffinity)
	}
}
