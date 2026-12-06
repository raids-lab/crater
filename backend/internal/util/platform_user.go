package util

import (
	"context"
	"errors"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
)

// LoadPlatformUser checks the current database status and role for API and storage requests.
func LoadPlatformUser(ctx context.Context, q *query.Query, userID uint) (*model.User, error) {
	u := q.User
	user, err := u.WithContext(ctx).Where(u.ID.Eq(userID)).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, bizerr.Auth.TokenInvalid.Wrap(err, "Account no longer exists. Sign in again.")
	}
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "Account lookup is unavailable. Retry later.")
	}
	if err := ValidatePlatformUser(user); err != nil {
		return nil, err
	}
	return user, nil
}
