//go:build cgo

package deployment

import (
	"testing"

	"gorm.io/driver/sqlite"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/util"
)

func setupMountAuthTestDB(t *testing.T) (db *gorm.DB, datasetID uint) {
	t.Helper()
	var err error
	db, err = gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = raw.Close() })
	previous := *query.Q
	query.SetDefault(db)
	t.Cleanup(func() { *query.Q = previous })
	if err := db.AutoMigrate(&model.UserDataset{}, &model.AccountDataset{}, &model.Dataset{}, &model.UserAccount{}); err != nil {
		t.Fatal(err)
	}
	row := model.Dataset{Name: "example", URL: "public/Datasets/example"}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	for _, aid := range []uint{tenant.AccountID, 12} {
		if err := db.Create(&model.UserAccount{UserID: tenant.UserID, AccountID: aid}).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Create(&model.AccountDataset{DatasetID: row.ID, AccountID: 12}).Error; err != nil {
		t.Fatal(err)
	}
	return db, row.ID
}

func TestCurrentAccountDatasetAuthorization(t *testing.T) {
	db, rowID := setupMountAuthTestDB(t)
	mount := util.VolumeMount{Type: util.DataType, DatasetID: rowID, MountPath: "/data"}
	if _, err := resolveMount(t.Context(), tenant, mount); err == nil {
		t.Fatal("accepted grant from another account")
	}
	grant := model.AccountDataset{DatasetID: rowID, AccountID: tenant.AccountID}
	if err := db.Create(&grant).Error; err != nil {
		t.Fatal(err)
	}
	d := fixture(t, 0)
	in := validTemplate()
	in.VolumeMounts = []util.VolumeMount{mount}
	var err error
	d.Spec.Template, err = BuildTemplate(in, d.Labels)
	if err != nil {
		t.Fatal(err)
	}
	if err := authorizeMounts(t.Context(), tenant, &d.Spec.Template); err != nil {
		t.Fatal(err)
	}
	if err := db.Delete(&grant).Error; err != nil {
		t.Fatal(err)
	}
	m := newManager(t, d)
	if _, err := m.Apply(t.Context(), tenant, &Change{Op: Restart, Input: Input{Name: d.Name}}); err == nil {
		t.Fatal("restart used revoked grant")
	}
	if err := db.Create(&model.UserDataset{UserID: tenant.UserID, DatasetID: rowID}).Error; err != nil {
		t.Fatal(err)
	}
	if _, err := resolveMount(t.Context(), tenant, mount); err != nil {
		t.Fatal(err)
	}
}
