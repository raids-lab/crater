//go:build integration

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
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/bytedance/mockey"
	"github.com/gin-gonic/gin"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/registry"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"gorm.io/datatypes"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/component-helpers/scheduling/corev1/nodeaffinity"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/handler"
	imagehandler "github.com/raids-lab/crater/internal/handler/image"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

func TestImportAndCloneMovingTag(t *testing.T) {
	const registryHost = "registry.example"
	const tag = registryHost + "/lab/notebook:stable"
	fixture := newConfirmedCreateFixture(t, "", func(mgr *VolcanojobMgr) {
		mgr.resolveImage = imageregistry.ResolvePlatforms
	})
	// Keep pod generation and the registry client real. Do not create a cluster job.
	mockey.Mock((*VolcanojobMgr).submitJob).Return(nil).Build()
	backend := registry.New()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v2/lab/private/") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		backend.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	localHost := srv.Listener.Addr().String()
	mockey.Mock((*http.Transport).RoundTrip).When(func(_ *http.Transport, req *http.Request) bool {
		return req.URL.Host == registryHost
	}).To(func(_ *http.Transport, req *http.Request) (*http.Response, error) {
		local := req.Clone(req.Context())
		local.URL.Host, local.URL.Scheme, local.Host = localHost, "http", localHost
		response, err := srv.Client().Transport.RoundTrip(local)
		if err == nil {
			response.Request = req
		}
		return response, err
	}).Build()
	push := func(version, arch string) string {
		t.Helper()
		image, err := mutate.ConfigFile(empty.Image, &v1.ConfigFile{
			OS: "linux", Architecture: arch, RootFS: v1.RootFS{Type: "layers", DiffIDs: []v1.Hash{}},
		})
		if err != nil {
			t.Fatal(err)
		}
		ref, err := name.NewTag(localHost + "/lab/notebook:" + version)
		if err != nil {
			t.Fatal(err)
		}
		if err := remote.Write(ref, image); err != nil {
			t.Fatal(err)
		}
		digest, err := image.Digest()
		if err != nil {
			t.Fatal(err)
		}
		return registryHost + "/lab/notebook@" + digest.String()
	}
	amd := push("stable", "amd64")
	if err := fixture.db.AutoMigrate(&model.Image{}, &model.ImageUser{}, &model.ImageAccount{}, &model.Kaniko{}); err != nil {
		t.Fatal(err)
	}
	oldQ, oldImage := query.Q, query.Image
	query.Q = query.Use(fixture.db)
	query.Image = &query.Q.Image
	t.Cleanup(func() { query.Q, query.Image = oldQ, oldImage })
	images := gin.New()
	group := images.Group("/images", func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: fixture.userID, AccountID: 7})
	})
	imagehandler.NewImagePackMgr(&handler.RegisterConfig{}).RegisterProtected(group)
	requestImageWorkflow(t, images, http.MethodPost, "/images/image", gin.H{"imageLink": tag}, nil)
	var catalog resputil.Response[imagehandler.ListAvailableImageResponse]
	requestImageWorkflow(t, images, http.MethodGet, "/images/available", nil, &catalog)
	entries := catalog.Data.Images
	if len(entries) != 1 || entries[0].ImageLink != tag || !slices.Equal(entries[0].Archs, []string{"linux/amd64"}) {
		t.Fatalf("unexpected catalog entries: %+v", entries)
	}
	create := func(template, wantImage, arch string) string {
		t.Helper()
		var source struct {
			Data struct {
				Task struct{ Image ImageBaseInfo }
			}
		}
		if err := json.Unmarshal([]byte(template), &source); err != nil {
			t.Fatal(err)
		}
		var job resputil.Response[batch.Job]
		requestImageWorkflow(t, fixture.router, http.MethodPost, "/jobs/training", gin.H{
			"name": "tag-clone", "image": source.Data.Task.Image, "workingDir": "/workspace", "template": template,
		}, &job)
		return checkClonePod(t, &job.Data, template, wantImage, arch)
	}
	template := `{"type":"custom","version":"20261103","data":{"task":{"image":{"imageLink":"` + tag + `","archs":["linux/amd64"]}}}}`
	tagTemplate := create(template, amd, "amd64")
	digestTemplate := create(strings.Replace(template, tag, amd, 1), amd, "amd64")
	arm := push("stable", "arm64")
	create(tagTemplate, arm, "arm64")
	create(digestTemplate, amd, "amd64")

	// Simulate a legacy duplicate. New imports reject duplicate links.
	if err := fixture.db.Create(&model.Image{
		UserID: fixture.userID, ImageSource: model.ImageUploadType, ImageLink: tag,
		Archs: datatypes.NewJSONType([]string{"linux/arm64"}),
	}).Error; err != nil {
		t.Fatal(err)
	}
	requestImageWorkflow(t, images, http.MethodGet, "/images/available", nil, &catalog)
	entries = catalog.Data.Images
	if len(entries) != 2 || !slices.Equal(entries[0].Archs, []string{"linux/arm64"}) ||
		!slices.Equal(entries[1].Archs, []string{"linux/amd64"}) {
		t.Fatalf("expected conflicting registrations: %+v", entries)
	}
	noHint := strings.Replace(template, `["linux/amd64"]`, "[]", 1)
	create(noHint, arm, "arm64")

	const snapshot = registryHost + "/lab/notebook:snapshot"
	snapshotDigest := push("snapshot", "arm64")
	checkLegacySnapshot(t, fixture, images, snapshot, snapshotDigest, strings.Replace(noHint, tag, snapshot, 1))
	checkPrivateNotebook(t, fixture, images, noHint, tag)
}

func checkLegacySnapshot(t *testing.T, fixture *confirmedCreateFixture, images http.Handler, link, digest, template string) {
	t.Helper()
	name := "old-notebook-snapshot"
	if err := fixture.db.Create(&model.Image{
		UserID: fixture.userID, ImagePackName: &name, ImageSource: model.ImageCreateType,
		TaskType: model.JobTypeJupyter, ImageLink: link,
	}).Error; err != nil {
		t.Fatal(err)
	}
	var catalog resputil.Response[imagehandler.ListAvailableImageResponse]
	requestImageWorkflow(t, images, http.MethodGet, "/images/available", nil, &catalog)
	for _, item := range catalog.Data.Images {
		if item.ImageLink != link {
			continue
		}
		if len(item.Archs) != 0 {
			t.Fatalf("unexpected hints for legacy snapshot: %v", item.Archs)
		}
		var job resputil.Response[batch.Job]
		requestImageWorkflow(t, fixture.router, http.MethodPost, "/jobs/jupyter", gin.H{
			"name": "legacy-notebook", "image": ImageBaseInfo{ImageLink: link, Archs: item.Archs},
			"workingDir": "/workspace", "template": template,
		}, &job)
		checkClonePod(t, &job.Data, template, digest, "arm64")
		return
	}
	t.Fatal("missing legacy snapshot in available images")
}

func checkPrivateNotebook(t *testing.T, fixture *confirmedCreateFixture, images http.Handler, noHint, tag string) {
	t.Helper()
	// Import an auth-only image, manually set the architecture, then submit
	// with an older client that omitted the hint. Keep the actual pull secret.
	const private = "registry.example/lab/private:stable"
	requestImageWorkflow(t, images, http.MethodPost, "/images/image", gin.H{"imageLink": private}, nil)
	var row model.Image
	if err := fixture.db.Where("image_link = ?", private).First(&row).Error; err != nil {
		t.Fatal(err)
	}
	requestImageWorkflow(t, images, http.MethodPost, "/images/arch", gin.H{"id": row.ID, "archs": []string{"linux/arm64"}}, nil)
	cfg := config.GetConfig()
	oldSecret := cfg.Secrets.ImagePullSecretName
	cfg.Secrets.ImagePullSecretName = "lab-registry"
	t.Cleanup(func() { cfg.Secrets.ImagePullSecretName = oldSecret })
	privateTemplate := strings.Replace(noHint, tag, private, 1)
	var job resputil.Response[batch.Job]
	requestImageWorkflow(t, fixture.router, http.MethodPost, "/jobs/jupyter", gin.H{
		"name": "private-notebook", "image": ImageBaseInfo{ImageLink: private}, "workingDir": "/workspace", "template": privateTemplate,
	}, &job)
	checkClonePod(t, &job.Data, privateTemplate, private, "arm64")
	secrets := job.Data.Spec.Tasks[0].Template.Spec.ImagePullSecrets
	if len(secrets) != 1 || secrets[0].Name != "lab-registry" {
		t.Fatalf("missing pull secret: %+v", secrets)
	}
}

func checkClonePod(t *testing.T, job *batch.Job, template, wantImage, arch string) string {
	t.Helper()
	if len(job.Spec.Tasks) != 1 || len(job.Spec.Tasks[0].Template.Spec.Containers) != 1 {
		t.Fatalf("unexpected tasks in created job: %+v", job.Spec.Tasks)
	}
	spec := job.Spec.Tasks[0].Template.Spec
	if spec.Containers[0].Image != wantImage {
		t.Fatalf("pod image %q, want %q", spec.Containers[0].Image, wantImage)
	}
	for _, cpu := range []string{"amd64", "arm64"} {
		matched, err := nodeaffinity.GetRequiredNodeAffinity(&corev1.Pod{Spec: spec}).Match(&corev1.Node{
			ObjectMeta: metav1.ObjectMeta{Labels: map[string]string{corev1.LabelOSStable: "linux", corev1.LabelArchStable: cpu}},
		})
		if err != nil || matched != (cpu == arch) {
			t.Fatalf("on %s matched=%t err=%v", cpu, matched, err)
		}
	}
	saved := job.Annotations[AnnotationKeyTaskTemplate]
	if saved != template {
		t.Fatalf("saved template changed: %s", saved)
	}
	return saved
}

func requestImageWorkflow(t *testing.T, router http.Handler, method, path string, body any, out any) {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
	}
	if out != nil {
		if err := json.Unmarshal(w.Body.Bytes(), out); err != nil {
			t.Fatal(err)
		}
	}
}
