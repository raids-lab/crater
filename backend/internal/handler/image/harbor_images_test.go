package image

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

func TestAssociateHarborImageBuildsUsesTheDigestWithinTheRepository(t *testing.T) {
	project := imageregistry.ProjectImages{
		Registry: "harbor.example:443", Project: "user-alice",
		Images: []imageregistry.ProjectImage{
			{Repository: "team/demo", Digest: "sha256:old", Tags: []string{"renamed"}},
			{Repository: "team/demo", Digest: "sha256:new", Tags: []string{"release"}},
			{Repository: "another", Digest: "sha256:old", Tags: []string{"release"}},
			{Repository: "legacy", Digest: "sha256:legacy", Tags: []string{"release"}},
		},
	}
	digest := "sha256:old"
	active := &model.Kaniko{
		Model: gorm.Model{ID: 4}, ImageLink: "harbor.example:443/user-alice/team/demo:release",
		PublishedDigest: &digest, ImagePackName: "alice-build", BuildSource: model.Dockerfile,
	}
	images := associateHarborImageBuilds(project, []*model.Kaniko{
		active,
		{ImageLink: "harbor.example:443/user-alice/legacy:release"},
	})
	if images[0].Source != harborSourcePlatform || images[0].Build == nil || images[0].Build.ID != active.ID ||
		images[1].Source != "harbor" || images[2].Source != "harbor" || images[3].Source != "unknown" {
		t.Fatalf("unexpected attribution %+v", images)
	}
	active.DeletedAt.Valid = true
	image := associateHarborImageBuilds(project, []*model.Kaniko{active})[0]
	if image.Source != harborSourcePlatform || image.Build != nil {
		t.Fatalf("deleted record should preserve provenance only: %+v", image)
	}
}

func TestHarborImportTagsUsesNewestClassifiedImportInSameRepository(t *testing.T) {
	project := imageregistry.ProjectImages{
		Registry: "harbor.example:443", Project: "user-alice",
		Images: []imageregistry.ProjectImage{{Repository: "team/demo"}, {Repository: "other"}},
	}
	imports := []*model.Image{
		{ImageLink: "harbor.example:443/user-bob/team/demo:v3", Tags: datatypes.NewJSONType([]string{"Foreign"})},
		{ImageLink: "harbor.example:443/user-alice/team/demo:v3"},
		{ImageLink: "harbor.example:443/user-alice/team/demo@sha256:previous", Tags: datatypes.NewJSONType([]string{"vLLM", "CUDA"})},
		{ImageLink: "harbor.example:443/user-alice/team/demo:v1", Tags: datatypes.NewJSONType([]string{"Old"})},
		{ImageLink: "harbor.example:443/user-alice/team/demo-extra:v1", Tags: datatypes.NewJSONType([]string{"Different"})},
	}
	for _, record := range imports {
		record.ImageSource = model.ImageUploadType
	}
	imports = append([]*model.Image{{
		ImageLink: "harbor.example:443/user-alice/team/demo:built", ImageSource: model.ImageCreateType,
		Tags: datatypes.NewJSONType([]string{"Build"}),
	}}, imports...)
	tags := harborImportTags(project, imports)
	if len(tags) != 1 || !slices.Equal(tags["team/demo"], []string{"vLLM", "CUDA"}) {
		t.Fatalf("unexpected import suggestions: %+v", tags)
	}
}

func TestHarborRegistrationsFollowTagAliasesAndMatchDigestsExactly(t *testing.T) {
	const project = "harbor.example:443/user-alice"
	oldDigest := "sha256:" + strings.Repeat("a", 64)
	newDigest := "sha256:" + strings.Repeat("b", 64)
	versions := []HarborImage{
		{ProjectImage: imageregistry.ProjectImage{Repository: "team/demo", Digest: oldDigest}},
		{ProjectImage: imageregistry.ProjectImage{Repository: "team/demo", Digest: newDigest, Tags: []string{"latest", "v2"}}},
		{ProjectImage: imageregistry.ProjectImage{Repository: "other", Digest: newDigest, Tags: []string{"latest"}}},
	}
	attachHarborImageRegistrations(versions, project, []*model.Image{
		{Model: gorm.Model{ID: 1}, ImageLink: project + "/team/demo:latest"},
		{Model: gorm.Model{ID: 2}, ImageLink: project + "/team/demo@" + oldDigest},
		{Model: gorm.Model{ID: 3}, ImageLink: project + "/team/demo:v2"},
		{Model: gorm.Model{ID: 4}, ImageLink: project + "/team/demo:removed"},
	})
	for index, want := range [][]uint{{2}, {1, 3}, nil} {
		var got []uint
		for _, registration := range versions[index].Registrations {
			got = append(got, registration.ID)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("version %d registered IDs = %v, want %v", index, got, want)
		}
	}
}

type importRegistry struct {
	imageregistry.ImageRegistryInterface
}

func (importRegistry) GetHarborIP() string { return "https://harbor.example:8002" }

func (importRegistry) GetProjectImage(_ context.Context, _, repository, digest string) (imageregistry.ProjectImage, error) {
	return imageregistry.ProjectImage{
		Repository: repository, Digest: digest, Tags: []string{"v1", "latest"}, Architectures: []string{"linux/arm64"},
	}, nil
}

func TestHarborImportChecksActiveBuildAndVersionAliases(t *testing.T) {
	db := setupImageConflictTestDB(t)
	seedUploadTestUsers(t, db)
	mgr := &ImagePackMgr{imageRegistry: importRegistry{}}
	const base = "harbor.example:8002/user-alice/team/demo"
	target := &HarborVersionTarget{Repository: "team/demo", Digest: "sha256:" + strings.Repeat("a", 64)}
	build := model.Kaniko{UserID: 1, ImagePackName: "building", ImageLink: base + ":v1", Status: model.BuildJobRunning}
	if err := db.Create(&build).Error; err != nil {
		t.Fatal(err)
	}
	register := func(link string, want int) {
		t.Helper()
		req := &UploadImageRequest{ImageLink: link, HarborVersion: target}
		res := postUploadImageForTest(t, mgr, 1, "alice", req)
		if res.Code != want {
			t.Fatalf("import %s: got %d, want %d: %s", link, res.Code, want, res.Body)
		}
	}
	register(build.ImageLink, http.StatusConflict)
	if err := db.Model(&build).Update("status", model.BuildJobFailed).Error; err != nil {
		t.Fatal(err)
	}
	register(build.ImageLink, http.StatusOK)
	register(base+":latest", http.StatusConflict)
	register(base+"@"+target.Digest, http.StatusConflict)
	var records []model.Image
	if err := db.Find(&records).Error; err != nil || len(records) != 1 || records[0].ImageLink != build.ImageLink ||
		!slices.Equal(records[0].Archs.Data(), []string{"linux/arm64"}) {
		t.Fatalf("unexpected Harbor registrations: %+v, error: %v", records, err)
	}
}

func TestHarborImportMetadataUsesVerifiedArchitectures(t *testing.T) {
	architectures := []string{"linux/amd64", "linux/arm64"}
	record := &model.Image{TaskType: model.JobTypeJupyter, Archs: datatypes.NewJSONType([]string{"linux/386"})}
	if err := setHarborImportMetadata(record, architectures); err != nil ||
		record.TaskType != model.JobTypeJupyter || !slices.Equal(record.Archs.Data(), architectures) {
		t.Fatalf("Harbor import = %+v, error = %v", record, err)
	}
	manual := &model.Image{Archs: datatypes.NewJSONType([]string{"linux/arm64"})}
	if err := setHarborImportMetadata(manual, nil); err != nil || manual.TaskType != model.JobTypeCustom ||
		!slices.Equal(manual.Archs.Data(), []string{"linux/arm64"}) {
		t.Fatalf("Harbor import with manual architecture = %+v, error = %v", manual, err)
	}
	if err := setHarborImportMetadata(&model.Image{}, nil); err == nil {
		t.Fatal("import without a known or selected architecture succeeded")
	}
	if err := setHarborImportMetadata(&model.Image{TaskType: "all"}, architectures); err == nil {
		t.Fatal("import with an invalid task type succeeded")
	}
}

func TestUserDeleteHarborImageIsScopedAndRequiresAnExplicitAction(t *testing.T) {
	harborDeletionDB(t)
	registry := &harborDeletionRecorder{}
	mgr := &ImagePackMgr{imageRegistry: registry}
	router := gin.New()
	router.DELETE("/harbor/images", func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 1, Username: "alice"})
		mgr.UserDeleteHarborImage(c)
	})
	digest := "sha256:" + strings.Repeat("b", 64)
	deleteRequest := func(payload string) *httptest.ResponseRecorder {
		t.Helper()
		response := httptest.NewRecorder()
		router.ServeHTTP(response, httptest.NewRequest(http.MethodDelete, "/harbor/images", strings.NewReader(payload)))
		return response
	}
	for _, payload := range []string{
		fmt.Sprintf(`{"repository":"a/b","digest":%q,"action":"tag","tag":""}`, digest),
		fmt.Sprintf(`{"repository":"../user-bob/model","digest":%q,"action":"version"}`, digest),
		`{"repository":"a/b","digest":"latest","action":"version"}`,
		fmt.Sprintf(`{"repository":"a/b","digest":%q}`, digest),
	} {
		if response := deleteRequest(payload); response.Code != http.StatusBadRequest || registry.calls != 0 {
			t.Fatalf("unexpected outcome %d, calls %d: %s", response.Code, registry.calls, response.Body)
		}
	}
	registry.err = context.DeadlineExceeded
	response := deleteRequest(fmt.Sprintf(`{"project":"user-bob","repository":"a/b","digest":%q,"action":"tag","tag":"prod"}`, digest))
	if response.Code != http.StatusInternalServerError || registry.calls != 1 ||
		registry.args != [4]string{"alice", "a/b", digest, "prod"} {
		t.Fatalf("unexpected outcome %d, request %+v: %s", response.Code, registry.args, response.Body)
	}
}

type harborDeletionRecorder struct {
	imageregistry.ImageRegistryInterface
	calls     int
	args      [4]string
	err       error
	existing  map[string]bool
	lookupErr error
}

func (r *harborDeletionRecorder) DeleteProjectImage(_ context.Context, username, repository, digest, tag string) error {
	r.calls++
	r.args = [4]string{username, repository, digest, tag}
	return r.err
}

func (r *harborDeletionRecorder) GetHarborIP() string { return "https://harbor.example" }

func (r *harborDeletionRecorder) ProjectImageExists(_ context.Context, _, _, reference string) (bool, error) {
	return r.existing[reference], r.lookupErr
}
