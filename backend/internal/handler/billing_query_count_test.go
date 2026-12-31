package handler

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/service"
)

func TestAccountBillingMemberConfigQueryCount(t *testing.T) {
	for _, members := range []int{1, 200} {
		t.Run(fmt.Sprint(members), func(t *testing.T) {
			db := newBillingHandlerTestDB(t, fmt.Sprintf("billing_member_query_count_%d", members))
			createBillingSystemConfigs(t, db, 60)
			amount := int64(10_000_000)
			account := model.Account{Name: "billing-account", Nickname: "Billing", Space: "billing-account", BillingIssueAmount: &amount}
			if err := db.Create(&account).Error; err != nil {
				t.Fatal(err)
			}
			for i := range members {
				user := model.User{Name: fmt.Sprintf("member-%d", i), Space: fmt.Sprintf("member-%d", i), ExtraBalance: 3_000_000}
				if err := db.Create(&user).Error; err != nil {
					t.Fatal(err)
				}
				if err := db.Create(&model.UserAccount{UserID: user.ID, AccountID: account.ID, PeriodFreeBalance: 2_000_000}).Error; err != nil {
					t.Fatal(err)
				}
			}
			configQueries := 0
			if err := db.Callback().Query().Before("gorm:query").Register("count_billing_configs", func(tx *gorm.DB) {
				if tx.Statement.Table == "system_configs" {
					configQueries++
				}
			}); err != nil {
				t.Fatal(err)
			}
			mgr := &AccountMgr{billingService: service.NewBillingService(query.Use(db))}
			c, _ := gin.CreateTestContext(httptest.NewRecorder())
			c.Request = httptest.NewRequest(http.MethodGet, "/", http.NoBody)
			rows, err := mgr.getBillingMembersInAccount(c, account.ID, nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(rows) != members {
				t.Fatalf("rows=%d, want %d", len(rows), members)
			}
			// One feature-gate query and one issue-configuration snapshot per request.
			if configQueries != 2 {
				t.Fatalf("members=%d config queries=%d, want 2", members, configQueries)
			}
			for _, row := range rows {
				if row.TotalAvailable != 5 || row.EffectiveIssueAmount != 10 || row.ExtraBalance != 3 {
					t.Fatalf("summary=%+v", row)
				}
			}
		})
	}
}
