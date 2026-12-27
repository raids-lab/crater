// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package handler

import (
	"context"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/config"
)

const matchingPostgresDialect = "postgres"

// CAS uses this key exclusively. LDAP checks it only after a username miss.
func matchByEmployeeNumber() bool {
	return config.GetConfig().Auth.AccountMatching == config.MatchEmployeeNumber
}

func cleanEmployeeNumber(v string) string {
	v = strings.TrimSpace(v)
	if v == "-" || utf8.RuneCountInString(v) > 64 || strings.IndexFunc(v, unicode.IsControl) >= 0 {
		return ""
	}
	return v
}

func identityConflict() error {
	return bizerr.Conflict.ResourceStatusError.New("Conflicting login identities. Ask an administrator to check the accounts.")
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

// LDAP synchronization permits duplicates. Serialize first-time registration
// by number across replicas and check again in the account creation transaction.
func checkNewEmployeeNumber(ctx context.Context, tx *query.Query, number *string) error {
	if number == nil || !matchByEmployeeNumber() {
		return nil
	}
	db := tx.DB().WithContext(ctx)
	if db.Name() == matchingPostgresDialect {
		if err := db.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", *number).Error; err != nil {
			return err
		}
	}
	u := tx.User
	count, err := u.WithContext(ctx).Where(u.EmployeeNumber.Eq(*number)).Count()
	if err != nil {
		return err
	}
	if count != 0 {
		return identityConflict()
	}
	return nil
}
