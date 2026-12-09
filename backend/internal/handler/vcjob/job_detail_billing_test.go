package vcjob

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/service"
)

func TestJobDetailBillingVisibility(t *testing.T) {
	for _, active := range []bool{false, true} {
		t.Run(strconv.FormatBool(active), func(t *testing.T) {
			db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
			if err != nil {
				t.Fatal(err)
			}
			pool, err := db.DB()
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = pool.Close() })
			if err := db.AutoMigrate(&model.SystemConfig{}); err != nil {
				t.Fatal(err)
			}
			if err := db.Create(&[]model.SystemConfig{
				{Key: model.ConfigKeyEnableBillingFeature, Value: "true"},
				{Key: model.ConfigKeyEnableBillingActive, Value: strconv.FormatBool(active)},
			}).Error; err != nil {
				t.Fatal(err)
			}
			response := httptest.NewRecorder()
			c, _ := gin.CreateTestContext(response)
			c.Request = httptest.NewRequest(http.MethodGet, "/", http.NoBody)
			writeJobDetail(c, &model.Job{
				JobName: "billed-job", BilledPointsTotal: 8_050_000,
				Attributes: datatypes.NewJSONType(&batch.Job{}),
			}, service.NewBillingService(query.Use(db)))
			var envelope struct {
				Data map[string]any `json:"data"`
			}
			if err := json.Unmarshal(response.Body.Bytes(), &envelope); err != nil {
				t.Fatal(err)
			}
			total, present := envelope.Data["billedPointsTotal"]
			if present != active {
				t.Fatalf("active=%v billing field present=%v", active, present)
			}
			if active && total != 8.05 {
				t.Fatalf("total=%v, want 8.05", total)
			}
		})
	}
}
