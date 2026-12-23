//go:build cgo

package reclaim

import (
	"errors"
	"testing"
	"time"

	. "github.com/bytedance/mockey"
	"gorm.io/gorm"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

func setupDeploymentReclaimDB(t *testing.T) (db *gorm.DB, datasetID uint) {
	t.Helper()
	db = reclaimTestDatabase(t)
	settings.Load().Storage.PVC.ReadWriteMany = "main"
	row := model.Dataset{Name: "mounted", URL: mountRoot, Type: model.DataTypeModel}
	if err := db.Create(&row).Error; err != nil {
		t.Fatal(err)
	}
	mock := Mock(query.GetDB).Return(db).Build()
	t.Cleanup(func() { mock.UnPatch() })
	return db, row.ID
}

func readReclaimUses(t *testing.T, db *gorm.DB, datasetID uint) []model.DataReclaimReference {
	t.Helper()
	var data model.Dataset
	if err := db.First(&data, datasetID).Error; err != nil {
		t.Fatal(err)
	}
	return data.ReclaimInfo.Data().Uses
}

func assertAmbiguousSubmissionRetained(t *testing.T, r *Reservation, name string, read func() []model.DataReclaimReference) {
	t.Helper()
	gr := schema.GroupResource{Group: "apps", Resource: "deployments"}
	for _, failure := range []error{
		apierrors.NewConflict(gr, name, gorm.ErrInvalidTransaction),
		apierrors.NewAlreadyExists(gr, name),
		errors.New("disconnect"),
	} {
		r.CompleteSubmission(failure)
		if len(read()) != 1 {
			t.Fatal("ambiguous registration was released")
		}
	}
}

func TestDeploymentRegistrationLifecycle(t *testing.T) {
	db, rowID := setupDeploymentReclaimDB(t)
	read := func() []model.DataReclaimReference { return readReclaimUses(t, db, rowID) }
	d := registeredDeployment()
	ctx := t.Context()

	r, err := BeginDeployment(ctx, d, testInstance, "41")
	if err != nil {
		t.Fatal(err)
	}
	r.BindSubmission(d)
	use := read()[0]
	if use.InstanceID != testInstance || use.SubmitDeadline.Sub(use.CreatedAt) != 30*time.Second ||
		use.BaseResourceVersion != "41" || use.ID != d.Annotations[registrationAnnotation] {
		t.Fatalf("bad registration %+v", use)
	}
	bounded, cancel, err := r.SubmissionContext(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer cancel()
	if _, ok := bounded.Deadline(); !ok {
		t.Fatal("no submission deadline")
	}

	assertAmbiguousSubmissionRetained(t, &r, d.Name, read)

	if err := SyncDeploymentUses(ctx, d, nil); err != nil {
		t.Fatal(err)
	}
	if !read()[0].Confirmed {
		t.Fatal("matching registration not confirmed")
	}
	d.Spec.Template.Spec.Volumes = nil
	if err := SyncDeploymentUses(ctx, d, []string{mountRoot}); err != nil || len(read()) != 1 {
		t.Fatalf("live mount released or sync failed: err=%v count=%d", err, len(read()))
	}
	if err := SyncDeploymentUses(ctx, d, nil); err != nil || len(read()) != 0 {
		t.Fatalf("stale mount retained or sync failed: err=%v count=%d", err, len(read()))
	}
	if _, _, err := r.SubmissionContext(ctx); err == nil {
		t.Fatal("lost registration allowed submission")
	}
}
