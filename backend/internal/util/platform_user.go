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
func LoadPlatformUser(ctx context.Context, q *query.Query, userID uint, tokens ...JWTMessage) (*model.User, error) {
	u := q.User
	user, err := u.WithContext(ctx).Where(u.ID.Eq(userID)).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, bizerr.Auth.TokenInvalid.Wrap(err, "Account no longer exists. Sign in again.")
	}
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "Account lookup is unavailable. Retry later.")
	}
	if len(tokens) > 0 {
		if err := ValidateSessionVersion(user, tokens[0]); err != nil {
			return nil, err
		}
	}
	if err := ValidatePlatformUser(user); err != nil {
		return nil, err
	}
	return user, nil
}

// LoadPublicAccessMode reads the public project grant used by file access.
func LoadPublicAccessMode(ctx context.Context, db *query.Query, userID uint) (model.AccessMode, error) {
	members := db.UserAccount
	grant, err := members.WithContext(ctx).Select(members.AccessMode).
		Where(members.UserID.Eq(userID), members.AccountID.Eq(model.DefaultAccountID)).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return model.AccessModeNA, nil
	}
	if err != nil {
		return model.AccessModeNA, err
	}
	return grant.AccessMode, nil
}
