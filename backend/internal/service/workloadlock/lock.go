package workloadlock

import (
	"context"
	"fmt"
	"sync"
	"time"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
)

type table struct {
	sync.Mutex
	entries map[string]*entry
}
type entry struct {
	refs  int
	token chan struct{}
}

const maxSessions = 4

var (
	accountLocks     table
	userLocks        table
	userAccountLocks table
	// Leave connections for the independent, durable pre-submit registrations.
	advisorySlots = make(chan struct{}, maxSessions)
)

func (t *table) acquire(ctx context.Context, key string) (func(), error) {
	t.Lock()
	if t.entries == nil {
		t.entries = make(map[string]*entry)
	}
	e := t.entries[key]
	if e == nil {
		e = &entry{token: make(chan struct{}, 1)}
		t.entries[key] = e
	}
	e.refs++
	t.Unlock()
	drop := func() {
		t.Lock()
		defer t.Unlock()
		e.refs--
		if e.refs == 0 {
			delete(t.entries, key)
		}
	}
	select {
	case <-ctx.Done():
		drop()
		return nil, ctx.Err()
	case e.token <- struct{}{}:
		return func() { <-e.token; drop() }, nil
	}
}

// With always takes account, user and membership in this order. Zero denotes
// the omitted dimension for an account-only or user-only deletion.
func With(ctx context.Context, aid, uid uint, fn func() error) error {
	type level struct {
		table *table
		key   string
	}
	var levels []level
	if aid != 0 {
		levels = append(levels, level{&accountLocks, fmt.Sprintf("account:%d", aid)})
	}
	if uid != 0 {
		levels = append(levels, level{&userLocks, fmt.Sprintf("user:%d", uid)})
	}
	if aid != 0 && uid != 0 {
		levels = append(levels, level{&userAccountLocks, fmt.Sprintf("user-account:%d:%d", uid, aid)})
	}
	var releases []func()
	defer func() {
		for i := len(releases) - 1; i >= 0; i-- {
			releases[i]()
		}
	}()
	for _, l := range levels {
		unlock, err := l.table.acquire(ctx, l.key)
		if err != nil {
			return err
		}
		releases = append(releases, unlock)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	db := query.Q.DB()
	if db == nil || db.Name() != "postgres" {
		return fn()
	}
	select {
	case advisorySlots <- struct{}{}:
		defer func() { <-advisorySlots }()
	case <-ctx.Done():
		return ctx.Err()
	}
	// A canceled HTTP request must not drop the fence before the callback returns.
	return db.WithContext(context.WithoutCancel(ctx)).Transaction(func(tx *gorm.DB) error {
		for _, l := range levels {
			if err := tx.WithContext(ctx).Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", l.key).Error; err != nil {
				return err
			}
		}
		return fn()
	})
}

func Member(ctx context.Context, aid, uid uint) error {
	if aid == 0 || uid == 0 {
		return bizerr.Forbidden.NoProjectAccess.New("A valid account membership is required")
	}
	db := query.Q.DB()
	if db == nil {
		return bizerr.Internal.DatabaseError.New("Membership verification is unavailable")
	}
	db = db.WithContext(ctx)
	var u model.User
	for _, err := range []error{
		db.Select("id").First(&model.Account{}, aid).Error,
		db.Select("id", "banned_timestamp").First(&u, uid).Error,
		db.Where("account_id = ? AND user_id = ?", aid, uid).First(&model.UserAccount{}).Error,
	} {
		if err != nil {
			return bizerr.Forbidden.NoProjectAccess.Wrap(err, "Could not verify active account membership")
		}
	}
	if u.BannedTimestamp != nil && u.BannedTimestamp.After(time.Now()) {
		return bizerr.Forbidden.UserBanned.New("This user is banned")
	}
	return nil
}
