package service

import (
	"context"
	"encoding/json"

	"gorm.io/gorm"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/config"
)

const profilePostgresDialect = "postgres"

// LockEmployeeNumber serializes account creation, linking and profile updates
// for the same normalized number. Call inside the transaction that writes it.
func LockEmployeeNumber(tx *gorm.DB, number string) error {
	if tx.Name() == profilePostgresDialect {
		return tx.Exec("SELECT pg_advisory_xact_lock(hashtextextended(?, 0))", number).Error
	}
	return nil
}

func EmployeeNumberTaken(tx *gorm.DB, number, exceptUsername string) (bool, error) {
	if err := LockEmployeeNumber(tx, number); err != nil {
		return false, err
	}
	users := tx.Model(&model.User{}).Where("employee_number = ?", number)
	if exceptUsername != "" {
		users = users.Where("name <> ?", exceptUsername)
	}
	var count int64
	err := users.Count(&count).Error
	return count != 0, err
}

// PatchUserProfile atomically merges submitted keys and preserves unrelated edits.
func PatchUserProfile(ctx context.Context, username string, patch, columns map[string]any) error {
	return updateUserProfile(ctx, username, patch, columns, false)
}

// PatchLDAPUserProfile preserves verified email and skips conflicting LDAP number changes.
func PatchLDAPUserProfile(ctx context.Context, username string, patch map[string]any) error {
	return updateUserProfile(ctx, username, patch, nil, true)
}

func updateUserProfile(ctx context.Context, username string, patch, columns map[string]any, login bool) error {
	db := query.User.WithContext(ctx).UnderlyingDB()
	number, _ := patch[config.MatchEmployeeNumber].(string)
	if number == "" || config.GetConfig().Auth.AccountMatching != config.MatchEmployeeNumber {
		return patchUserProfile(db, username, patch, columns, login)
	}
	return db.Transaction(func(tx *gorm.DB) error {
		taken, err := EmployeeNumberTaken(tx, number, username)
		if err != nil {
			return bizerr.Internal.DatabaseError.Wrap(err, "Employee number lookup failed.")
		}
		if taken {
			if !login {
				return bizerr.Conflict.ResourceAlreadyExists.New("This employee number is already assigned to another account.")
			}
			delete(patch, config.MatchEmployeeNumber)
			klog.Warningf("Skipping employee number sync for %q: another account already uses the number", username)
		}
		return patchUserProfile(tx, username, patch, columns, login)
	})
}

func patchUserProfile(db *gorm.DB, username string, patch, columns map[string]any, protectEmail bool) error {
	db = db.Model(&model.User{}).Where("name = ?", username)
	if columns == nil {
		columns = map[string]any{}
	}
	if number, ok := patch["employeeNumber"]; ok {
		delete(patch, "employeeNumber")
		if number == "" {
			number = nil
		}
		columns["employee_number"] = number
	}
	postgres := db.Name() == profilePostgresDialect
	base := any(gorm.Expr("COALESCE(NULLIF(attributes, 'null'), '{}')"))
	changed := false
	if nickname, ok := patch["nickname"]; ok {
		columns["nickname"] = nickname
		delete(patch, "nickname")
		base = nicknameExpression(postgres, nickname)
		changed = true
	}
	if email, ok := patch["email"]; ok && protectEmail {
		raw, err := json.Marshal(map[string]any{"email": email})
		if err != nil {
			return err
		}
		merged := mergeProfileExpression(postgres, base, string(raw))
		base = gorm.Expr("CASE WHEN last_email_verified_at IS NULL THEN ? ELSE ? END", merged, base)
		delete(patch, "email")
		changed = true
	}
	if len(patch) > 0 {
		raw, err := json.Marshal(patch)
		if err != nil {
			return err
		}
		base = mergeProfileExpression(postgres, base, string(raw))
		changed = true
	}
	if changed {
		columns["attributes"] = base
	}
	if len(columns) == 0 {
		return nil
	}
	result := db.Updates(columns)
	if result.Error != nil {
		return bizerr.Internal.DatabaseError.Wrap(result.Error, "Unable to update user profile")
	}
	if result.RowsAffected == 0 {
		return bizerr.NotFound.DataBaseNotFound.New("User not found")
	}
	return nil
}

func mergeProfileExpression(postgres bool, base any, raw string) any {
	if postgres {
		return gorm.Expr("COALESCE(NULLIF((?)::jsonb, 'null'::jsonb), '{}'::jsonb) || ?::jsonb", base, raw)
	}
	return gorm.Expr("json_patch(COALESCE(NULLIF(?, 'null'), '{}'), ?)", base, raw)
}

func nicknameExpression(postgres bool, nickname any) any {
	raw, _ := json.Marshal(nickname)
	if postgres {
		return gorm.Expr("CASE WHEN attributes IS NULL OR attributes::jsonb IN ('{}'::jsonb,'null'::jsonb) "+
			"THEN attributes ELSE attributes::jsonb || jsonb_build_object('nickname', ?::jsonb) END", string(raw))
	}
	return gorm.Expr("CASE WHEN attributes IS NULL OR attributes IN ('{}','null') THEN attributes "+
		"ELSE json_set(attributes, '$.nickname', json(?)) END", string(raw))
}
