// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package handler

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/pkg/config"
)

// LDAP falls back to the number after a username miss. CAS checks both identities.
func matchByEmployeeNumber() bool {
	return config.GetConfig().Auth.AccountMatching == config.MatchEmployeeNumber
}

func cleanEmployeeNumber(v string) string {
	v = strings.TrimSpace(v)
	if v == "-" || utf8.RuneCountInString(v) > 64 || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return ""
	}
	return config.NormalizeEmployeeNumber(v)
}

func identityConflict() error {
	return bizerr.Conflict.ResourceStatusError.New("Conflicting login identities. Ask an administrator to check the accounts.")
}

// CAS never authenticates by a generated platform username. In number mode,
// both identifiers must resolve to the same account before filling either gap.
func findCASAccount(ctx context.Context, raw, number string, byNumber bool) (*model.User, error) {
	db := query.Q.DB().WithContext(ctx)
	if !byNumber {
		var user model.User
		err := db.Where("cas_login_name = ?", raw).Take(&user).Error
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, nil
		}
		if err != nil {
			return nil, bizerr.Internal.DatabaseError.Wrap(err, "CAS account lookup failed.")
		}
		return &user, nil
	}

	var user *model.User
	err := db.Transaction(func(tx *gorm.DB) error {
		if err := service.LockEmployeeNumber(tx, number); err != nil {
			return err
		}
		var err error
		user, err = linkCASAccount(tx, raw, number)
		return err
	})
	if err != nil {
		if _, ok := bizerr.FromError(err); ok {
			return nil, err
		}
		if duplicateAccountKey(err) {
			return nil, identityConflict()
		}
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "CAS account lookup failed.")
	}
	return user, nil
}

// The caller holds the number lock. Lock the matching rows before checking
// for an existing link so another login cannot replace it concurrently.
func linkCASAccount(tx *gorm.DB, raw, number string) (*model.User, error) {
	var matches []model.User
	if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("cas_login_name = ? OR employee_number = ?", raw, number).
		Order("id").Limit(2).Find(&matches).Error; err != nil {
		return nil, err
	}
	if len(matches) == 0 {
		return nil, nil
	}
	user := &matches[0]
	if len(matches) > 1 || (user.CASLoginName != nil && *user.CASLoginName != raw) ||
		(user.EmployeeNumber != nil && *user.EmployeeNumber != number) {
		return nil, identityConflict()
	}
	if user.CASLoginName == nil {
		return user, tx.Model(user).Update("cas_login_name", raw).Error
	}
	if user.EmployeeNumber == nil {
		return user, tx.Model(user).Update("employee_number", number).Error
	}
	return user, nil
}

// Let the unique indexes arbitrate concurrent registrations, including names
// already reserved by a local or LDAP user. Only retry platform name collisions.
func insertPlatformUser(db *gorm.DB, user *model.User) error {
	if user.CASLoginName == nil {
		return db.Create(user).Error
	}

	const maxAttempts = 100
	base := user.Name
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		candidate := *user
		if attempt > 1 {
			suffix := strconv.Itoa(attempt)
			name := base[:min(len(base), maxPlatformUsernameLength-len(suffix))] + suffix
			candidate.Name, candidate.Space = name, name
			profile := candidate.Attributes.Data()
			profile.Name = name
			candidate.Attributes = datatypes.NewJSONType(profile)
			if profile.Nickname == "" {
				candidate.Nickname = name
			}
		}
		result := db.Clauses(clause.OnConflict{DoNothing: true}).Create(&candidate)
		if result.Error != nil {
			return result.Error
		}
		if result.RowsAffected == 1 {
			*user = candidate
			return nil
		}
		var count int64
		if err := db.Unscoped().Model(&model.User{}).Where("cas_login_name = ?", *user.CASLoginName).Count(&count).Error; err != nil {
			return err
		}
		if count != 0 {
			return identityConflict()
		}
	}
	return bizerr.Conflict.ResourceAlreadyExists.New("No available platform username for this CAS account.")
}

func findByEmployeeNumber(ctx context.Context, number string) (*model.User, error) {
	u := query.User
	users, err := u.WithContext(ctx).Where(u.EmployeeNumber.Eq(number)).Limit(2).Find()
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "Employee number lookup failed.")
	}
	switch len(users) {
	case 0:
		return nil, nil
	case 1:
		return users[0], nil
	default:
		return nil, identityConflict()
	}
}

func checkNewEmployeeNumber(ctx context.Context, tx *query.Query, number *string) error {
	if number == nil || !matchByEmployeeNumber() {
		return nil
	}
	taken, err := service.EmployeeNumberTaken(tx.DB().WithContext(ctx), *number, "")
	if err != nil {
		return err
	}
	if taken {
		return identityConflict()
	}
	return nil
}
