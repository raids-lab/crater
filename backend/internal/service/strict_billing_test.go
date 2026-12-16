//go:build cgo

package service

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

func TestStrictBillingAndExtraUsage(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	svc := NewBillingService(query.Use(db))
	check := func(active, failure bool) {
		t.Helper()
		got, err := svc.IsBillingActiveStrict(t.Context())
		if got != active || (err != nil) != failure {
			t.Fatalf("active=%t, err=%v", got, err)
		}
	}
	check(false, true)
	if err := db.AutoMigrate(&model.SystemConfig{}); err != nil {
		t.Fatal(err)
	}
	check(false, false)
	row := model.SystemConfig{Key: model.ConfigKeyEnableBillingActive, Value: "invalid"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	check(false, true)
	if err := db.Model(&row).Where("key = ?", row.Key).Update("value", "true").Error; err != nil {
		t.Fatal(err)
	}
	check(true, false)
	const gpu = "example.com/gpu"
	usage := buildUserResourceUsageSummary(nil, nil, v1.ResourceList{gpu: resource.MustParse("2")}, v1.ResourceList{gpu: resource.MustParse("1")})
	q := usage.Resources[gpu]
	if q.Used != "3" || q.Running != "2" || q.Pending != "1" {
		t.Fatalf("bad usage %+v", q)
	}
}
