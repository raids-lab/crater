package service

import (
	"context"
	"fmt"
	"sync"

	"gorm.io/driver/postgres"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/query"
)

const postgresDialect = "postgres"

var localAdmissionLocks [256]sync.Mutex

// Admission transactions wait for Kubernetes writes while the callbacks use the application pool.
var admissionPool = sync.OnceValues(func() (*gorm.DB, error) {
	return newAdmissionPool(query.GetDB())
})

func newAdmissionPool(main *gorm.DB) (*gorm.DB, error) {
	db, err := gorm.Open(postgres.Open(main.Dialector.(*postgres.Dialector).DSN), &gorm.Config{DisableAutomaticPing: true})
	if err != nil {
		return nil, err
	}
	mainPool, err := main.DB()
	if err != nil {
		return nil, err
	}
	pool, err := db.DB()
	if err != nil {
		return nil, err
	}
	pool.SetMaxOpenConns(mainPool.Stats().MaxOpenConnections)
	return db, nil
}

// WithWorkloadAdmission serializes quota observation and reservation for both
// training jobs and serving deployments across API and controller replicas.
// The dedicated transaction holds only the advisory lock; reservation writes
// complete before it releases the lock and are visible to the next observer.
func WithWorkloadAdmission(ctx context.Context, userID, accountID uint, fn func() error) error {
	db := query.GetDB()
	if db.Name() != postgresDialect {
		lock := &localAdmissionLocks[(userID*31+accountID)%uint(len(localAdmissionLocks))]
		lock.Lock()
		defer lock.Unlock()
		return fn()
	}
	locks, err := admissionPool()
	if err != nil {
		return err
	}
	return withAdmissionLock(ctx, locks, userID, accountID, fn)
}

func withAdmissionLock(ctx context.Context, db *gorm.DB, userID, accountID uint, fn func() error) error {
	return db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		scope := fmt.Sprintf("crater-admission:%d:%d", accountID, userID)
		if err := tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", scope).Error; err != nil {
			return err
		}
		return fn()
	})
}
