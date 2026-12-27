//go:build agent

package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/service"
)

func TestAgentImageRoutesShareSafeProjection(t *testing.T) {
	db := newExecutionTestDB(t, &model.User{}, &model.Account{}, &model.Image{}, &model.ImageAccount{}, &model.ImageUser{})
	const ownerID, otherID, accountID = 21, 22, 2
	const normal = "registry.example.invalid/training/pytorch:stable"
	const dummyCredential = "dummy-fixture-value"
	privateURL := url.URL{Scheme: "https", Host: "registry.example.invalid",
		Path: "/training/private", User: url.UserPassword("fixture", dummyCredential)}
	tags := slices.Repeat([]string{"tag"}, maxAgentImageTags+1)
	archs := slices.Repeat([]string{"amd64"}, maxAgentImageArchitectures+1)
	createdAt := time.Date(2026, time.January, 1, 0, 0, 0, 0, time.UTC)
	for _, entry := range []struct {
		id, owner uint
		image     string
	}{
		{id: 101, owner: ownerID, image: privateURL.String()},
		{id: 100, owner: ownerID, image: normal},
		{id: 102, owner: otherID, image: "registry.example.invalid/unshared:stable"},
	} {
		row := model.Image{
			Model: gorm.Model{ID: entry.id, CreatedAt: createdAt}, UserID: entry.owner,
			ImageLink: entry.image, ImageSource: model.ImageUploadType, TaskType: model.JobTypeJupyter,
			Tags: datatypes.NewJSONType(tags), Archs: datatypes.NewJSONType(archs),
		}
		if err := db.Create(&row).Error; err != nil {
			t.Fatal(err)
		}
	}

	mgr := &AgentMgr{internalToken: strings.Repeat("i", 32), contextSigningKey: strings.Repeat("s", 32)}
	router := gin.New()
	routes := router.Group("/api/agent")
	routes.GET("/images", agentQuery(mgr, agentListImages))
	mgr.registerAssetTools(routes)
	signed, err := service.SignAgentContext(ownerID, accountID, service.AgentIdentityUser, mgr.contextSigningKey)
	if err != nil {
		t.Fatal(err)
	}
	request := func(t *testing.T, path string, wantStatus int, out any) {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/agent"+path, http.NoBody)
		req.Header.Set("Authorization", "Bearer "+mgr.internalToken)
		req.Header.Set("X-Crater-Agent-Context", signed)
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		if resp.Code != wantStatus {
			t.Fatalf("status = %d, want %d for %s", resp.Code, wantStatus, path)
		}
		if strings.Contains(resp.Body.String(), dummyCredential) {
			t.Fatal("image response contained the fixture credential")
		}
		if out != nil {
			wire := struct {
				Data any `json:"data"`
			}{Data: out}
			if err := json.Unmarshal(resp.Body.Bytes(), &wire); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, tc := range []struct {
		name      string
		id        uint
		page      string
		wantImage string
		hasMore   bool
	}{
		{name: "filters credentials", id: 101, page: "1", hasMore: true},
		{name: "retains valid reference", id: 100, page: "2", wantImage: normal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var list struct {
				Items   []agentImageItem `json:"items"`
				HasMore bool             `json:"hasMore"`
			}
			request(t, "/images?pageSize=1&page="+tc.page, http.StatusOK, &list)
			if len(list.Items) != 1 || list.Items[0].ID != tc.id || list.HasMore != tc.hasMore {
				t.Fatalf("unexpected authorized page %s, item count = %d, hasMore = %t", tc.page, len(list.Items), list.HasMore)
			}
			var detail agentImageItem
			request(t, "/images/"+strconv.FormatUint(uint64(tc.id), 10), http.StatusOK, &detail)
			checkAgentImageProjections(t, &detail, &list.Items[0], tc.wantImage)
		})
	}
	request(t, "/images/102", http.StatusNotFound, nil)
}

func checkAgentImageProjections(t *testing.T, detail, list *agentImageItem, want string) {
	t.Helper()
	if detail.ImageLink != want || !reflect.DeepEqual(detail, list) {
		t.Fatalf("list/detail do not share the expected image projection for ID %d", detail.ID)
	}
	if len(detail.Tags) != maxAgentImageTags || len(detail.Archs) != maxAgentImageArchitectures {
		t.Fatalf("tag and architecture counts = %d, %d, want %d, %d",
			len(detail.Tags), len(detail.Archs), maxAgentImageTags, maxAgentImageArchitectures)
	}
}
