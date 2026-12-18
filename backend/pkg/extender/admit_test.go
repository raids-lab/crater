//go:build cgo

package extender

import (
	"sync"
	"sync/atomic"
	"testing"

	. "github.com/bytedance/mockey"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/pkg/crclient"
)

func TestConcurrentFinalAdmission(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	raw.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = raw.Close() })
	if err := db.AutoMigrate(&model.Account{}, &model.User{}, &model.UserAccount{}); err != nil {
		t.Fatal(err)
	}
	for _, row := range []any{&model.Account{Model: gorm.Model{ID: 1}, Name: publicQueue}, &model.User{Model: gorm.Model{ID: testUserID}, Name: "test"},
		&model.UserAccount{UserID: testUserID, AccountID: 1}} {
		if err := db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	previous := *query.Q
	query.SetDefault(db)
	t.Cleanup(func() { *query.Q = previous })
	limit := &service.ResolvedQueueQuota{Enabled: true, Quota: map[string]string{"cpu": "1"}}
	mock := Mock((*service.QueueQuotaService).ResolveQueueQuota).Return(limit, nil).Build()
	defer mock.UnPatch()
	a, b := newVCJob(jobA, testNamespace, rl("cpu", "1")), newVCJob(jobB, testNamespace, rl("cpu", "1"))
	a.Labels = map[string]string{crclient.LalbeKeyTaskAccount: publicQueue}
	b.Labels = a.Labels
	k := fake.NewClientBuilder().WithScheme(volcanoScheme()).WithObjects(a, b).Build()
	s := Server{store: workload.Store{Reader: k, Writer: k, Namespace: testNamespace}, quotaService: &service.QueueQuotaService{}}
	var allowed atomic.Int32
	var wg sync.WaitGroup
	for _, view := range []*jobView{newJobView(a, nil), newJobView(b, nil)} {
		wg.Go(func() {
			if e := s.admit(t.Context(), view); e == nil {
				allowed.Add(1)
			} else {
				t.Log(e)
			}
		})
	}
	wg.Wait()
	items, err := s.store.List(t.Context())
	if err != nil || allowed.Load() != 1 || len(items) != 1 {
		t.Fatalf("allowed=%d items=%v err=%v", allowed.Load(), items, err)
	}
}
