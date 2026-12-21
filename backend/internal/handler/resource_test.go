package handler

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

func TestUpdateResourceType(t *testing.T) {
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
	if err := db.AutoMigrate(&model.Resource{}); err != nil {
		t.Fatal(err)
	}
	store := query.Use(db)
	originalResource := query.Resource
	query.Resource = &store.Resource
	t.Cleanup(func() { query.Resource = originalResource })

	const initialLabel = "gpu.shared"
	gpuType, vgpuType := model.ResourceTypeGPU, model.ResourceTypeVGPU
	router := gin.New()
	router.PUT("/v1/admin/resources/:id", (&ResourceMgr{}).UpdateResource)

	for i, tt := range []struct {
		name       string
		body       string
		wantType   *model.CraterResourceType
		wantLabel  string
		wantStatus int
	}{
		{"omitted type preserves GPU", `{"label":"Shared GPU"}`, &gpuType, "Shared GPU", http.StatusOK},
		{"explicit null clears GPU", `{"type":null}`, nil, initialLabel, http.StatusOK},
		{"string sets a new classification", `{"type":"vgpu"}`, &vgpuType, initialLabel, http.StatusOK},
		{"empty type is rejected", `{"type":""}`, &gpuType, initialLabel, http.StatusBadRequest},
		{"unknown type does not modify label", `{"label":"Unexpected","type":"other"}`, &gpuType, initialLabel, http.StatusBadRequest},
		{"numeric type is rejected", `{"type":1}`, &gpuType, initialLabel, http.StatusBadRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			entry := model.Resource{
				ResourceName: "test.example/gpu-" + strconv.Itoa(i),
				Label:        initialLabel,
				Type:         &gpuType,
			}
			if err := db.Create(&entry).Error; err != nil {
				t.Fatal(err)
			}
			path := "/v1/admin/resources/" + strconv.FormatUint(uint64(entry.ID), 10)
			w := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPut, path, strings.NewReader(tt.body))
			req.Header.Set("Content-Type", "application/json")
			router.ServeHTTP(w, req)
			if w.Code != tt.wantStatus {
				t.Fatalf("update status=%d, want=%d, body=%s", w.Code, tt.wantStatus, w.Body.String())
			}

			var updated model.Resource
			if err := db.First(&updated, entry.ID).Error; err != nil {
				t.Fatal(err)
			}
			if (updated.Type == nil) != (tt.wantType == nil) ||
				(tt.wantType != nil && *updated.Type != *tt.wantType) {
				t.Fatalf("updated type=%v, want %v", updated.Type, tt.wantType)
			}
			if updated.Label != tt.wantLabel {
				t.Fatalf("updated label=%q, want %q", updated.Label, tt.wantLabel)
			}
		})
	}
}

func TestSyncResourceRetiresAndRestoresGPUClassification(t *testing.T) {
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
	if err = db.AutoMigrate(&model.Resource{}); err != nil {
		t.Fatal(err)
	}
	nodeClient := fake.NewSimpleClientset()
	mgr := &ResourceMgr{kubeClient: nodeClient}
	store := query.Use(db)
	originalQuery, originalResource := query.Q, query.Resource
	query.Q, query.Resource = store, &store.Resource
	t.Cleanup(func() { query.Q, query.Resource = originalQuery, originalResource })

	gpuType := model.ResourceTypeGPU
	gpu := model.Resource{ResourceName: "vendor.example/retired", Type: &gpuType, Amount: 2}
	if err = db.Create(&gpu).Error; err != nil {
		t.Fatal(err)
	}
	sync := func() {
		t.Helper()
		w := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(w)
		c.Request = httptest.NewRequest(http.MethodPost, "/v1/admin/resources/sync", http.NoBody)
		mgr.SyncResource(c)
		if w.Code != http.StatusOK {
			t.Fatalf("sync status=%d, body=%s", w.Code, w.Body.String())
		}
	}
	sync()
	var retired model.Resource
	if err = db.Unscoped().First(&retired, gpu.ID).Error; err != nil {
		t.Fatal(err)
	}
	if !retired.DeletedAt.Valid || retired.Type == nil || *retired.Type != gpuType {
		t.Fatalf("sync lost retired GPU classification: %+v", retired)
	}

	_, err = nodeClient.CoreV1().Nodes().Create(t.Context(), &v1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "restored-node"},
		Status:     v1.NodeStatus{Allocatable: v1.ResourceList{v1.ResourceName(gpu.ResourceName): resource.MustParse("4")}},
	}, metav1.CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	sync()
	var active model.Resource
	if err = db.First(&active, gpu.ID).Error; err != nil {
		t.Fatal(err)
	}
	if active.Type == nil || *active.Type != gpuType || active.Amount != 4 {
		t.Fatalf("restored GPU lost identity or classification: %+v", active)
	}
}

func TestClearedResourceTypesHideJobAssociations(t *testing.T) {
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
	if err := db.AutoMigrate(&model.Resource{}, &model.ResourceNetwork{}, &model.ResourceVGPU{}); err != nil {
		t.Fatal(err)
	}
	store := query.Use(db)
	originalResource, originalNetwork, originalVGPU := query.Resource, query.ResourceNetwork, query.ResourceVGPU
	query.Resource, query.ResourceNetwork, query.ResourceVGPU = &store.Resource, &store.ResourceNetwork, &store.ResourceVGPU
	t.Cleanup(func() {
		query.Resource, query.ResourceNetwork, query.ResourceVGPU = originalResource, originalNetwork, originalVGPU
	})

	gpuType, rdmaType, vgpuType := model.ResourceTypeGPU, model.ResourceTypeRDMA, model.ResourceTypeVGPU
	gpu := model.Resource{ResourceName: "test.example/gpu", Type: &gpuType}
	rdma := model.Resource{ResourceName: "test.example/rdma", Type: &rdmaType}
	vgpu := model.Resource{ResourceName: "test.example/vgpu", Type: &vgpuType}
	for _, entry := range []*model.Resource{&gpu, &rdma, &vgpu} {
		if err := db.Create(entry).Error; err != nil {
			t.Fatal(err)
		}
	}

	mgr := &ResourceMgr{}
	router := gin.New()
	mgr.RegisterProtected(router.Group("/v1/resources"))
	mgr.RegisterAdmin(router.Group("/v1/admin/resources"))
	admin := "/v1/admin/resources/"
	public := "/v1/resources/"
	gpuID := strconv.FormatUint(uint64(gpu.ID), 10)
	rdmaID := strconv.FormatUint(uint64(rdma.ID), 10)
	vgpuID := strconv.FormatUint(uint64(vgpu.ID), 10)

	request := func(method, path, body string) []byte {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(w, req)
		if w.Code != http.StatusOK {
			t.Fatalf("%s %s: status=%d, body=%s", method, path, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	linkIDs := func(path string, want int) []uint {
		t.Helper()
		var resp struct {
			Data []struct{ ID uint } `json:"data"`
		}
		if err := json.Unmarshal(request(http.MethodGet, path, ""), &resp); err != nil {
			t.Fatal(err)
		}
		if len(resp.Data) != want {
			t.Fatalf("%s: got %d associations, want %d", path, len(resp.Data), want)
		}
		ids := make([]uint, 0, len(resp.Data))
		for _, record := range resp.Data {
			ids = append(ids, record.ID)
		}
		return ids
	}

	request(http.MethodPost, admin+gpuID+"/networks", `{"rdmaId":`+rdmaID+`}`)
	request(http.MethodPost, admin+gpuID+"/vgpu", `{"vgpuResourceId":`+vgpuID+`}`)
	linkIDs(public+gpuID+"/networks", 1)
	linkIDs(public+gpuID+"/vgpu", 1)

	request(http.MethodPut, admin+rdmaID, `{"type":null}`)
	request(http.MethodPut, admin+vgpuID, `{"type":null}`)
	linkIDs(public+gpuID+"/networks", 0)
	linkIDs(public+gpuID+"/vgpu", 0)
	linkIDs(admin+gpuID+"/networks", 1)
	vgpuLinkID := linkIDs(admin+gpuID+"/vgpu", 1)[0]

	request(http.MethodDelete, admin+gpuID+"/networks/"+rdmaID, "")
	request(http.MethodDelete, admin+gpuID+"/vgpu/"+strconv.FormatUint(uint64(vgpuLinkID), 10), "")
	linkIDs(admin+gpuID+"/networks", 0)
	linkIDs(admin+gpuID+"/vgpu", 0)
}

func TestGetGPUVGPUResourcesExcludesRetiredVGPUAfterSync(t *testing.T) {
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
	if err = db.AutoMigrate(&model.Resource{}, &model.ResourceVGPU{}); err != nil {
		t.Fatal(err)
	}

	gpuType := model.ResourceTypeGPU
	gpu := model.Resource{ResourceName: "nvidia.com/gpu", Type: &gpuType, Amount: 4}
	vgpuType := model.ResourceTypeVGPU
	vgpu := model.Resource{ResourceName: "nvidia.com/vgpu-retired", Type: &vgpuType, Amount: 2}
	if err = db.Create(&gpu).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Create(&vgpu).Error; err != nil {
		t.Fatal(err)
	}
	if err = db.Create(&model.ResourceVGPU{GPUResourceID: gpu.ID, VGPUResourceID: vgpu.ID}).Error; err != nil {
		t.Fatal(err)
	}

	// Keep the physical GPU on the node while removing the retired vGPU.
	nodeClient := fake.NewSimpleClientset(&v1.Node{
		ObjectMeta: metav1.ObjectMeta{Name: "gpu-node"},
		Status: v1.NodeStatus{Allocatable: v1.ResourceList{
			v1.ResourceName(gpu.ResourceName): resource.MustParse("4"),
		}},
	})
	mgr := &ResourceMgr{kubeClient: nodeClient}
	store := query.Use(db)
	originalQuery, originalResource, originalVGPU := query.Q, query.Resource, query.ResourceVGPU
	query.Q, query.Resource, query.ResourceVGPU = store, &store.Resource, &store.ResourceVGPU
	t.Cleanup(func() {
		query.Q, query.Resource, query.ResourceVGPU = originalQuery, originalResource, originalVGPU
	})

	syncRec := httptest.NewRecorder()
	syncCtx, _ := gin.CreateTestContext(syncRec)
	syncCtx.Request = httptest.NewRequest(http.MethodPost, "/v1/admin/resources/sync", http.NoBody)
	mgr.SyncResource(syncCtx)
	if syncRec.Code != http.StatusOK {
		t.Fatalf("sync status=%d, body=%s", syncRec.Code, syncRec.Body.String())
	}

	getRec := httptest.NewRecorder()
	getCtx, _ := gin.CreateTestContext(getRec)
	getCtx.Params = gin.Params{{Key: "id", Value: strconv.FormatUint(uint64(gpu.ID), 10)}}
	getCtx.Request = httptest.NewRequest(http.MethodGet, "/v1/admin/resources/"+strconv.FormatUint(uint64(gpu.ID), 10)+"/vgpu", http.NoBody)
	mgr.GetGPUVGPUResources(getCtx)
	if getRec.Code != http.StatusOK {
		t.Fatalf("get vgpu status=%d, body=%s", getRec.Code, getRec.Body.String())
	}

	var resp struct {
		Data []model.ResourceVGPU `json:"data"`
	}
	if err = json.Unmarshal(getRec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("unmarshal response: %v (body=%s)", err, getRec.Body.String())
	}
	if len(resp.Data) != 0 {
		t.Fatalf("expected 0 active vgpu links after retiring vgpu, got %+v", resp.Data)
	}
}
