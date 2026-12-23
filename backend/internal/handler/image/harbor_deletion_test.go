package image

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	harborerrors "github.com/mittwald/goharbor-client/v5/apiv2/pkg/errors"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/testpostgres"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/imageregistry"
)

func harborDeletionDB(t *testing.T) *gorm.DB {
	t.Helper()
	models := []any{&model.User{}, &model.Kaniko{}, &model.Image{}, &model.ImageUser{}, &model.ImageAccount{}}
	var db *gorm.DB
	if os.Getenv("CRATER_TEST_POSTGRES_DSN") != "" {
		db = testpostgres.Open(t, models...)
	} else {
		db = sqliteHarborDeletionDB(t, models)
	}
	if err := db.Create(&model.User{Model: gorm.Model{ID: 1}, Name: "alice"}).Error; err != nil {
		t.Fatal(err)
	}
	oldQ, oldK := query.Q, query.Kaniko
	query.Q = query.Use(db)
	query.Kaniko = &query.Q.Kaniko
	t.Cleanup(func() { query.Q, query.Kaniko = oldQ, oldK })
	return db
}

func sqliteHarborDeletionDB(t *testing.T, models []any) *gorm.DB {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{IgnoreRelationshipsWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = pool.Close() })
	if err := db.AutoMigrate(models...); err != nil {
		t.Fatal(err)
	}
	return db
}

func TestHarborVersionDeletionReconcilesRegistrationsAndShares(t *testing.T) {
	db := harborDeletionDB(t)
	base := "harbor.example/user-alice/team/demo"
	digest := "sha256:" + strings.Repeat("a", 64)
	records := []model.Image{
		{UserID: 1, ImageLink: base + ":deleted"},
		{UserID: 2, ImageLink: base + "@" + digest},
		{UserID: 1, ImageLink: base + ":moved"},
		{UserID: 1, ImageLink: base + "-unrelated:deleted"},
		{UserID: 2, ImageLink: "external.example/team/demo:deleted"},
	}
	if err := db.Create(&records).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ImageUser{ImageID: records[0].ID, UserID: 2}).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Create(&model.ImageAccount{ImageID: records[1].ID, AccountID: 3}).Error; err != nil {
		t.Fatal(err)
	}
	registry := &harborDeletionRecorder{existing: map[string]bool{"moved": true}}
	mgr := &ImagePackMgr{imageRegistry: registry}
	router := gin.New()
	router.DELETE("/images", func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 1})
		mgr.UserDeleteHarborImage(c)
	})
	remove := func(action, tag string, status int) {
		t.Helper()
		payload := fmt.Sprintf(`{"repository":"team/demo","digest":%q,"action":%q,"tag":%q}`, digest, action, tag)
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, httptest.NewRequest(http.MethodDelete, "/images", strings.NewReader(payload)))
		if resp.Code != status {
			t.Fatalf("delete %s %s returned %d: %s", action, tag, resp.Code, resp.Body)
		}
	}
	assertLinks := func(want []model.Image) {
		t.Helper()
		var got []string
		if err := db.Model(&model.Image{}).Order("id").Pluck("image_link", &got).Error; err != nil {
			t.Fatal(err)
		}
		wanted := make([]string, len(want))
		for i := range want {
			wanted[i] = want[i].ImageLink
		}
		if !slices.Equal(got, wanted) {
			t.Fatalf("catalog: got %v, want %v", got, wanted)
		}
	}
	registry.err = context.DeadlineExceeded
	remove("version", "", http.StatusInternalServerError)
	assertLinks(records)
	registry.err = nil
	remove("tag", "deleted", http.StatusOK)
	assertLinks(records[1:])
	registry.lookupErr = context.DeadlineExceeded
	remove("version", "", http.StatusInternalServerError)
	assertLinks(records[1:])
	registry.err, registry.lookupErr = &harborerrors.ErrNotFound{}, nil
	remove("tag", "moved", http.StatusConflict)
	assertLinks(records[1:])
	remove("version", "", http.StatusOK)
	assertLinks(records[2:])
	for _, table := range []any{&model.ImageUser{}, &model.ImageAccount{}} {
		var count int64
		if err := db.Model(table).Count(&count).Error; err != nil || count != 0 {
			t.Fatalf("share table %T has %d rows: %v", table, count, err)
		}
	}
}

func TestUnavailablePersonalHarborImagesAreOmittedFromJobChoices(t *testing.T) {
	mgr := &ImagePackMgr{imageRegistry: &harborDeletionRecorder{existing: map[string]bool{"v1": true}}}
	available := &ImageInfo{ImageLink: "harbor.example/user-alice/demo:v1"}
	unavailable := &ImageInfo{ImageLink: "harbor.example/user-alice/demo:removed"}
	external := &ImageInfo{ImageLink: "external.example/user-alice/demo:removed"}
	if got := mgr.availableHarborImages(t.Context(), []*ImageInfo{unavailable, available, external}); !slices.Equal(got, []*ImageInfo{available, external}) {
		t.Fatalf("unexpected job choices: %+v", got)
	}
}

type harborQuotaRecorder struct {
	imageregistry.ImageRegistryInterface
	total int64
	err   error
}

func (r harborQuotaRecorder) GetProjectDetail(context.Context, string) (imageregistry.PorjetcDetail, error) {
	return imageregistry.PorjetcDetail{TotalSize: r.total, UsedSize: 2 * GBit, ProjectName: "user-alice"}, r.err
}

func TestHarborQuotaPreservesNumericContractAndReportsUnlimited(t *testing.T) {
	for _, tc := range []struct {
		total     int64
		unlimited bool
		err       error
	}{{-1, true, nil}, {0, false, nil}, {40 * GBit, false, nil}, {0, false, context.DeadlineExceeded}} {
		mgr := &ImagePackMgr{imageRegistry: harborQuotaRecorder{total: tc.total, err: tc.err}}
		router := gin.New()
		router.GET("/quota", func(c *gin.Context) {
			util.SetJWTContext(c, util.JWTMessage{Username: "alice"})
			mgr.UserGetProjectDetail(c)
		})
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, httptest.NewRequest(http.MethodGet, "/quota", http.NoBody))
		if tc.err != nil {
			if resp.Code != http.StatusInternalServerError {
				t.Fatalf("failed quota request returned %d: %s", resp.Code, resp.Body)
			}
			continue
		}
		var quota resputil.Response[GetProjectDetailResponse]
		if err := json.Unmarshal(resp.Body.Bytes(), &quota); err != nil || resp.Code != http.StatusOK ||
			quota.Data.Quota != float64(tc.total)/float64(GBit) || quota.Data.Unlimited != tc.unlimited || quota.Data.Used != 2 {
			t.Fatalf("quota %d returned %d: %s (%v)", tc.total, resp.Code, resp.Body, err)
		}
	}
}
