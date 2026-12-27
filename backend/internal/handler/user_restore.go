// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0
package handler

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	ldap "github.com/go-ldap/ldap/v3"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
)

// Scope stable identifiers to the directory; usernames, DNs and Unix IDs can be reassigned.
func directoryIdentity(cfg *config.Config, entry *ldap.Entry) string {
	for _, attribute := range []string{"entryUUID", "objectGUID", "objectSid"} {
		if value := entry.GetRawAttributeValue(attribute); len(value) > 0 {
			scope := cfg.Auth.LDAP.Server.DirectoryID + "\x00" + cfg.Auth.LDAP.Server.BaseDN + "\x00" + attribute
			return fmt.Sprintf("%x", sha256.Sum256([]byte(scope+"\x00"+string(value))))
		}
	}
	return ""
}

func lookupRecoveryIdentity(ctx context.Context, username string) (string, error) {
	cfg := config.GetConfig()
	if !cfg.Auth.LDAP.Enable {
		return "", bizerr.Conflict.ResourceStatusError.New("Enable the original LDAP directory before restoring this account.")
	}
	conn, err := ldap.DialURL(cfg.Auth.LDAP.Server.Address, ldap.DialWithDialer(&net.Dialer{Timeout: authenticationTimeout}))
	if err != nil {
		return "", ldapServiceError(err, "The LDAP directory cannot be reached.")
	}
	defer conn.Close()
	conn.SetTimeout(authenticationTimeout)
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := conn.Bind(cfg.Auth.LDAP.Server.BindDN, cfg.Auth.LDAP.Server.BindPassword); err != nil {
		return "", ldapServiceError(err, "The LDAP directory cannot be searched.")
	}
	filter := fmt.Sprintf("(%s=%s)", cfg.Auth.LDAP.AttributeMapping.Username, ldap.EscapeFilter(username))
	search := ldap.NewSearchRequest(cfg.Auth.LDAP.Server.BaseDN,
		ldap.ScopeWholeSubtree, ldap.NeverDerefAliases, 2, 0, false, filter,
		[]string{"entryUUID", "objectGUID", "objectSid"}, nil)
	result, err := conn.Search(search)
	if err != nil {
		return "", ldapServiceError(err, "The LDAP directory cannot be searched.")
	}
	if len(result.Entries) != 1 {
		return "", bizerr.Conflict.ResourceStatusError.New("A unique directory account must exist before restoration.")
	}
	return directoryIdentity(cfg, result.Entries[0]), nil
}

type RestoreUserReq struct {
	UserID           uint   `json:"userId" binding:"required"`
	Reason           string `json:"reason" binding:"required,max=2000"`
	IdentityVerified bool   `json:"identityVerified"`
	SpaceVerified    bool   `json:"spaceVerified"`
	ProjectsVerified bool   `json:"projectsVerified"`
}

// AdminRestoreUser restores the original row after administrator verification.
// @Summary 恢复已删除用户（需核验目录身份、空间归属和项目权限）
// @Tags User
// @Accept json
// @Produce json
// @Security Bearer
// @Param name path string true "username"
// @Param request body RestoreUserReq true "核验记录和原用户 ID"
// @Success 200 {object} resputil.Response[string]
// @Router /v1/admin/users/{name}/restore [post]
func (mgr *UserMgr) AdminRestoreUser(c *gin.Context) {
	operator := util.GetToken(c)
	if operator.RolePlatform != model.RoleAdmin {
		resputil.HandleError(c, bizerr.Forbidden.PermissionDenied.New("Administrator permission is required."))
		return
	}
	var req RestoreUserReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "Provide the original user ID and verification record."))
		return
	}
	req.Reason = strings.TrimSpace(req.Reason)
	if req.Reason == "" || !req.IdentityVerified || !req.SpaceVerified || !req.ProjectsVerified {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("Verify identity, space and project permissions, then record the evidence."))
		return
	}
	ctx := c.Request.Context()
	err := query.User.WithContext(ctx).UnderlyingDB().Session(&gorm.Session{NewDB: true}).Transaction(func(tx *gorm.DB) error {
		return restoreUserTransaction(ctx, tx, c.Param("name"), req, operator)
	})
	if err != nil {
		if _, ok := bizerr.FromError(err); !ok {
			err = bizerr.Internal.DatabaseError.Wrap(err, "Account restoration failed. No changes were saved.")
		}
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, "")
}

func restoreUserTransaction(ctx context.Context, tx *gorm.DB, name string, req RestoreUserReq, operator util.JWTMessage) error {
	var user model.User
	if err := tx.Unscoped().Clauses(clause.Locking{Strength: "UPDATE"}).
		Where("id = ? AND name = ?", req.UserID, name).First(&user).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return bizerr.NotFound.DataBaseNotFound.New("Original user not found.")
		}
		return err
	}
	if !user.DeletedAt.Valid {
		return bizerr.Conflict.ResourceStatusError.New("This account is not deleted.")
	}
	identity := user.LDAPIdentity
	if identity != "" || user.Password == nil {
		current, err := lookupRecoveryIdentity(ctx, user.Name)
		if err != nil {
			return err
		}
		if identity != "" && identity != current {
			return bizerr.Forbidden.DirectoryIdentityMismatch.New("Directory identity changed. Do not restore this account to another person.")
		}
		identity = current // Legacy rows require the administrator's recorded verification.
	}
	previousDeletedAt := user.DeletedAt.Time
	if err := tx.Unscoped().Model(&user).Updates(map[string]any{
		"deleted_at": nil, "ldap_identity": identity, "session_version": gorm.Expr("session_version + 1"),
	}).Error; err != nil {
		return err
	}
	details, err := json.Marshal(map[string]any{
		"userId": user.ID, "operatorId": operator.UserID, "space": user.Space, "ldapIdentity": identity,
		"previousDeletedAt": previousDeletedAt, "verification": req,
	})
	if err != nil {
		return err
	}
	return tx.Create(&model.OperationLog{
		Operator: operator.Username, OperatorRole: "admin", OperationType: "restore_user",
		Target: strconv.FormatUint(uint64(user.ID), 10), Details: datatypes.JSON(details),
		Status: "Success", Message: req.Reason,
	}).Error
}

func bindDirectoryIdentity(ctx context.Context, user *model.User, identity string) error {
	if user.LDAPIdentity != "" || identity == "" {
		return nil
	}
	u := query.User
	result, err := u.WithContext(ctx).Where(u.ID.Eq(user.ID), u.LDAPIdentity.Eq("")).Update(u.LDAPIdentity, identity)
	if err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "Directory identity could not be saved.")
	}
	if result.RowsAffected != 1 {
		return bizerr.Forbidden.DirectoryIdentityMismatch.New("Directory identity changed. Retry login.")
	}
	user.LDAPIdentity = identity
	return nil
}

func checkDeletedAccount(ctx context.Context, name string) error {
	u := query.User
	user, err := u.WithContext(ctx).Unscoped().Where(u.Name.Eq(name)).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return bizerr.Internal.DatabaseError.Wrap(err, "Account lookup is unavailable. Retry later.")
	}
	if user.DeletedAt.Valid {
		return bizerr.Forbidden.AccountDeleted.New("This platform account has been deleted. Contact the administrator to restore it.")
	}
	return nil
}
