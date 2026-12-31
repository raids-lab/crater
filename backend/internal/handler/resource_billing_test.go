// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package handler

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	kresource "k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/middleware"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
)

func TestResourceBillingPricesSeparateConfiguredAndEffectivePrices(t *testing.T) {
	for _, tt := range []struct {
		name           string
		featureEnabled bool
		active         bool
		wantUserPrice  float64
	}{
		{name: "inactive", featureEnabled: true},
		{name: "active", featureEnabled: true, active: true, wantUserPrice: 2.5},
		{name: "disabled"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db := newBillingHandlerTestDB(t, "resource_billing_prices_"+tt.name)
			if err := db.AutoMigrate(&model.Resource{}); err != nil {
				t.Fatal(err)
			}
			configs := []model.SystemConfig{
				{Key: model.ConfigKeyEnableBillingFeature, Value: strconv.FormatBool(tt.featureEnabled)},
				{Key: model.ConfigKeyEnableBillingActive, Value: strconv.FormatBool(tt.active)},
			}
			if err := db.Create(&configs).Error; err != nil {
				t.Fatal(err)
			}
			resource := model.Resource{ResourceName: "cpu", Label: "CPU", UnitPrice: service.BillingPointScale / 1000}
			if err := db.Create(&resource).Error; err != nil {
				t.Fatal(err)
			}
			mgr := &ResourceMgr{billingService: service.NewBillingService(query.Use(db))}
			router := gin.New()
			mgr.RegisterProtected(router.Group("/v1/resources"))
			admin := router.Group("/v1/admin/resources", func(c *gin.Context) {
				util.SetJWTContext(c, util.JWTMessage{UserID: 1, RolePlatform: model.RoleAdmin})
			}, middleware.AuthAdmin())
			mgr.RegisterAdmin(admin)

			assertResourceBillingPrice(t, router, "/v1/admin/resources/billing/prices", resource.ID, 0.001)
			if tt.active {
				assertResourceBillingPrice(t, router, "/v1/resources/billing/prices", resource.ID, 0.001)
			}
			if err := db.Model(&resource).Update("unit_price", service.BillingPointScale*5/2).Error; err != nil {
				t.Fatal(err)
			}
			assertResourceBillingPrice(t, router, "/v1/admin/resources/billing/prices", resource.ID, 2.5)
			assertResourceBillingPrice(t, router, "/v1/resources/billing/prices", resource.ID, tt.wantUserPrice)

			if tt.active {
				if err := db.Model(&model.SystemConfig{}).
					Where("key = ?", model.ConfigKeyEnableBillingActive).Update("value", "false").Error; err != nil {
					t.Fatal(err)
				}
				assertResourceBillingPrice(t, router, "/v1/admin/resources/billing/prices", resource.ID, 2.5)
				assertResourceBillingPrice(t, router, "/v1/resources/billing/prices", resource.ID, 0)
			}
		})
	}
}

func TestResourceBillingPriceUpdateAndSyncThroughAdminRoutes(t *testing.T) {
	db := newBillingHandlerTestDB(t, "resource_price_put_and_sync")
	if err := db.AutoMigrate(&model.Resource{}); err != nil {
		t.Fatal(err)
	}
	configs := []model.SystemConfig{
		{Key: model.ConfigKeyEnableBillingFeature, Value: "true"},
		{Key: model.ConfigKeyEnableBillingActive, Value: "false"},
	}
	if err := db.Create(&configs).Error; err != nil {
		t.Fatal(err)
	}
	cpu := model.Resource{ResourceName: "cpu", Label: "CPU", UnitPrice: service.BillingPointScale}
	if err := db.Create(&cpu).Error; err != nil {
		t.Fatal(err)
	}
	mgr := &ResourceMgr{
		billingService: service.NewBillingService(query.Use(db)),
		kubeClient: fake.NewSimpleClientset(&v1.Node{
			ObjectMeta: metav1.ObjectMeta{Name: "billing-test-node"},
			Status:     v1.NodeStatus{Allocatable: v1.ResourceList{v1.ResourceCPU: kresource.MustParse("8")}},
		}),
	}
	router := gin.New()
	mgr.RegisterProtected(router.Group("/v1/resources"))
	admin := router.Group("/v1/admin/resources", func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 1, RolePlatform: model.RoleAdmin})
	}, middleware.AuthAdmin())
	mgr.RegisterAdmin(admin)
	pricePath := fmt.Sprintf("/v1/admin/resources/%d/billing/unit-price", cpu.ID)
	for _, body := range []string{`{}`, `{"unitPrice":null}`, `{"unitPrice":-1}`} {
		recorder := httptest.NewRecorder()
		request := httptest.NewRequest(http.MethodPut, pricePath, bytes.NewBufferString(body))
		request.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(recorder, request)
		if recorder.Code != http.StatusBadRequest {
			t.Fatalf("PUT %s returned %d: %s", body, recorder.Code, recorder.Body.String())
		}
		assertResourceBillingPrice(t, router, "/v1/admin/resources/billing/prices", cpu.ID, 1)
	}
	requestResourceBillingWrite(t, router, http.MethodPut, pricePath, `{"unitPrice":2.50}`)
	assertResourceBillingPrice(t, router, "/v1/admin/resources/billing/prices", cpu.ID, 2.5)
	assertResourceBillingPrice(t, router, "/v1/resources/billing/prices", cpu.ID, 0)
	var saved model.Resource
	if err := db.First(&saved, cpu.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.UnitPrice != service.BillingPointScale*5/2 {
		t.Fatalf("stored price = %d", saved.UnitPrice)
	}
	for _, active := range []bool{true, false} {
		if err := db.Model(&model.SystemConfig{}).Where("key = ?", model.ConfigKeyEnableBillingActive).
			Update("value", strconv.FormatBool(active)).Error; err != nil {
			t.Fatal(err)
		}
		userPrice := 0.0
		if active {
			userPrice = 2.5
		}
		assertResourceBillingPrice(t, router, "/v1/admin/resources/billing/prices", cpu.ID, 2.5)
		assertResourceBillingPrice(t, router, "/v1/resources/billing/prices", cpu.ID, userPrice)
	}
	requestResourceBillingWrite(t, router, http.MethodPost, "/v1/admin/resources/sync", "")
	assertResourceBillingPrice(t, router, "/v1/admin/resources/billing/prices", cpu.ID, 2.5)
	if err := db.First(&saved, cpu.ID).Error; err != nil {
		t.Fatal(err)
	}
	if saved.Amount != 8 {
		t.Fatalf("synced CPU amount = %d, want 8", saved.Amount)
	}
	requestResourceBillingWrite(t, router, http.MethodPut, pricePath, `{"unitPrice":0}`)
	assertResourceBillingPrice(t, router, "/v1/admin/resources/billing/prices", cpu.ID, 0)
}

func requestResourceBillingWrite(t *testing.T, router http.Handler, method, path, body string) {
	t.Helper()
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	request.Header.Set("Content-Type", "application/json")
	router.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("%s %s returned %d: %s", method, path, recorder.Code, recorder.Body.String())
	}
	var response resputil.Response[any]
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Code != resputil.OK {
		t.Fatalf("%s %s failed: %+v", method, path, response)
	}
}

func TestAdminResourceBillingPricesRequireAdminRole(t *testing.T) {
	router := gin.New()
	mgr := &ResourceMgr{}
	admin := router.Group("/v1/admin/resources", func(c *gin.Context) {
		util.SetJWTContext(c, util.JWTMessage{UserID: 2, RolePlatform: model.RoleUser})
	}, middleware.AuthAdmin())
	mgr.RegisterAdmin(admin)
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/v1/admin/resources/billing/prices", http.NoBody))
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("non-admin GET returned HTTP %d: %s", recorder.Code, recorder.Body.String())
	}
}

func assertResourceBillingPrice(t *testing.T, router http.Handler, path string, resourceID uint, want float64) {
	t.Helper()
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, path, http.NoBody))
	if recorder.Code != http.StatusOK {
		t.Fatalf("GET %s returned HTTP %d: %s", path, recorder.Code, recorder.Body.String())
	}
	var response resputil.Response[[]ResourceBillingPriceResp]
	if err := json.Unmarshal(recorder.Body.Bytes(), &response); err != nil {
		t.Fatal(err)
	}
	if response.Code != resputil.OK || len(response.Data) != 1 {
		t.Fatalf("GET %s returned unexpected response: %+v", path, response)
	}
	price := response.Data[0]
	if price.ID != resourceID || price.Name != "cpu" || price.Label != "CPU" || price.UnitPrice != want {
		t.Fatalf("GET %s returned %+v, want resource %d with price %v", path, price, resourceID, want)
	}
}
