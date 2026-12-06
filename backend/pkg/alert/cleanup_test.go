package alert

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/config"
)

type cleanupMail struct {
	bodies []string
	err    error
}

func (m *cleanupMail) SendMessageTo(_ context.Context, _ *model.UserAttribute, _, body string) error {
	if m.err != nil {
		return m.err
	}
	m.bodies = append(m.bodies, body)
	return nil
}

//nolint:gocyclo // The fixture checks actual delivery and deduplication through the same mail history.
func TestCleanupReminderDeliveryAndPausedMessage(t *testing.T) {
	t.Setenv("CRATER_DEBUG_CONFIG_PATH", "../../etc/example-config.yaml")
	previousMode := gin.Mode()
	gin.SetMode(gin.DebugMode)
	t.Cleanup(func() { gin.SetMode(previousMode) })
	cfg := config.GetConfig()
	previousFields := cfg.UserFields
	t.Cleanup(func() { cfg.UserFields = previousFields })
	cfg.UserFields = map[string]config.UserFieldConfig{"email": {}}

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{IgnoreRelationshipsWhenMigrating: true})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	pool.SetMaxOpenConns(1)
	t.Cleanup(func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := db.AutoMigrate(&model.Alert{}, &model.Job{}); err != nil {
		t.Fatal(err)
	}
	// Only the recipient attributes and common GORM fields are read by the preloaded user.
	// Migrating both full models in SQLite would create two globally named "status" indexes.
	type recipient struct {
		gorm.Model
		Attributes datatypes.JSONType[model.UserAttribute]
	}
	if err := db.Table("users").AutoMigrate(&recipient{}); err != nil {
		t.Fatal(err)
	}
	if query.Q.Available() {
		previous := query.Q.DB()
		t.Cleanup(func() { query.SetDefault(previous) })
	}
	query.SetDefault(db)

	for _, spec := range []struct {
		name  string
		email *string
	}{
		{"recipient", ptr.To("recipient@example.test")},
		{"no-recipient", nil},
		{"delivery-failed", ptr.To("failure@example.test")},
	} {
		user := recipient{Attributes: datatypes.NewJSONType(model.UserAttribute{Email: spec.email})}
		if err := db.Table("users").Create(&user).Error; err != nil {
			t.Fatal(err)
		}
		if err := db.Create(&model.Job{JobName: spec.name, UserID: user.ID}).Error; err != nil {
			t.Fatal(err)
		}
	}
	mail := &cleanupMail{}
	manager := &alertMgr{handler: mail}
	ctx := t.Context()
	first, err := manager.RemindLowUsageJob(ctx, "recipient", true)
	if err != nil || first != DeliverySent || len(mail.bodies) != 1 {
		t.Fatalf("first message = %q, error = %v, total sent=%d", first, err, len(mail.bodies))
	}
	body := mail.bodies[0]
	if !strings.Contains(body, "当前没有已安排的自动清理") || strings.Contains(body, "系统将于") {
		t.Fatalf("paused policy reminder implies a scheduled deletion: %s", body)
	}
	repeated, err := manager.RemindLowUsageJob(ctx, "recipient", true)
	if err != nil || repeated != DeliveryDeduplicated || len(mail.bodies) != 1 {
		t.Fatalf("repeat = %q, error = %v, total sent=%d", repeated, err, len(mail.bodies))
	}
	missing, err := manager.RemindLowUsageJob(ctx, "no-recipient", true)
	if err != nil || missing != DeliveryNoEmail || len(mail.bodies) != 1 {
		t.Fatalf("missing email = %q, error = %v, total sent=%d", missing, err, len(mail.bodies))
	}
	mail.err = errors.New("test SMTP failure")
	failed, err := manager.RemindLowUsageJob(ctx, "delivery-failed", false)
	if err == nil || failed == DeliverySent {
		t.Fatalf("SMTP failure returned %q, error = %v", failed, err)
	}
	var records []model.Alert
	if err := db.Find(&records).Error; err != nil || len(records) != 1 || records[0].SendCount != 1 {
		t.Fatalf("delivery records = %+v, error = %v", records, err)
	}
}
