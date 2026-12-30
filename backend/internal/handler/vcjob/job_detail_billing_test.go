package vcjob

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
)

func TestJobDetailBillingVisibility(t *testing.T) {
	for _, tc := range []struct {
		name                string
		feature, active     bool
		wantUser, wantAdmin bool
	}{
		{name: "disabled"},
		{name: "inactive", feature: true, wantAdmin: true},
		{name: "active", feature: true, active: true, wantUser: true, wantAdmin: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := setupRegularJobListDB(t)
			if err := db.AutoMigrate(&model.SystemConfig{}); err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&[]model.SystemConfig{
				{Key: model.ConfigKeyEnableBillingFeature, Value: strconv.FormatBool(tc.feature)},
				{Key: model.ConfigKeyEnableBillingActive, Value: strconv.FormatBool(tc.active)},
			}).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&model.Job{
				JobName: "billed-job", BilledPointsTotal: 8_050_000,
				Attributes: datatypes.NewJSONType(&batch.Job{}),
			}).Error; err != nil {
				t.Fatal(err)
			}
			mgr := &VolcanojobMgr{billingService: service.NewBillingService(query.Use(db))}
			router := gin.New()
			router.Use(func(c *gin.Context) {
				util.SetJWTContext(c, util.JWTMessage{RolePlatform: model.RoleAdmin})
			})
			mgr.RegisterProtected(router.Group("/vcjobs"))
			mgr.RegisterAdmin(router.Group("/admin/vcjobs"))
			for route, visible := range map[string]bool{"/vcjobs": tc.wantUser, "/admin/vcjobs": tc.wantAdmin} {
				response := httptest.NewRecorder()
				router.ServeHTTP(response, httptest.NewRequest(http.MethodGet, route+"/billed-job/detail", http.NoBody))
				var envelope struct {
					Data map[string]any `json:"data"`
				}
				if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
					t.Fatal(err)
				}
				total, present := envelope.Data["billedPointsTotal"]
				if response.Code != http.StatusOK || present != visible || (visible && total != 8.05) {
					t.Errorf("%s: want billing visible=%v, got %s", route, visible, response.Body)
				}
			}
		})
	}
}
