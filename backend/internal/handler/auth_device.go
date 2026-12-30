// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package handler

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/util"
)

const (
	deviceCodeLength    = 8
	deviceStartRate     = 5
	deviceStartBurst    = 30
	deviceDecisionRate  = 10
	deviceDecisionBurst = 40
	devicePollRate      = 500
	devicePollBurst     = 1000
)
const deviceTTL = 5 * time.Minute
const deviceAlphabet = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"

type DeviceChallenge struct {
	DeviceCode string `json:"deviceCode"`
	UserCode   string `json:"userCode"`
	ExpiresIn  int    `json:"expiresIn"`
}
type DeviceDecision struct {
	UserCode string `json:"userCode" binding:"required"`
	Approve  *bool  `json:"approve" binding:"required"`
}
type DevicePoll struct {
	DeviceCode string `json:"deviceCode" binding:"required,len=64"`
}
type DevicePending struct {
	Pending bool `json:"pending"`
}

func deviceDigest(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func allowDeviceRequest(c *gin.Context, limiter *rate.Limiter) bool {
	c.Header("Cache-Control", "no-store")
	if limiter.Allow() {
		return true
	}
	resputil.HandleError(c, bizerr.RateLimit.TooManyRequests.New("Too many device requests. Try again later."))
	return false
}

func deviceUnavailable(c *gin.Context) {
	resputil.HandleError(c, bizerr.Internal.DatabaseError.New("Device authorization storage is unavailable."))
}
func deviceExpired(c *gin.Context) {
	resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("Invalid, expired or already used device code. Start a new login."))
}

// StartDeviceLogin issues an independent secret and a short confirmation code.
// @Summary Request a five-minute CLI login code
// @Tags Auth
// @Success 200 {object} resputil.Response[DeviceChallenge]
// @Router /auth/device/start [post]
func (mgr *AuthMgr) StartDeviceLogin(c *gin.Context) {
	if !allowDeviceRequest(c, mgr.deviceStart) {
		return
	}
	db := query.Q.DB().WithContext(c.Request.Context())
	now := time.Now()
	if err := db.Where("expires_at <= ?", now).Delete(&model.DeviceLogin{}).Error; err != nil {
		deviceUnavailable(c)
		return
	}
	var secret [32]byte
	var short [5]byte
	_, _ = rand.Read(secret[:])
	_, _ = rand.Read(short[:])
	code := base32.NewEncoding(deviceAlphabet).EncodeToString(short[:])
	challenge := DeviceChallenge{DeviceCode: hex.EncodeToString(secret[:]), UserCode: code[:4] + "-" + code[4:],
		ExpiresIn: int(deviceTTL.Seconds())}
	row := model.DeviceLogin{DeviceHash: deviceDigest(challenge.DeviceCode), CodeHash: deviceDigest(code), ExpiresAt: now.Add(deviceTTL)}
	if err := db.Create(&row).Error; err != nil {
		deviceUnavailable(c)
		return
	}
	resputil.Success(c, challenge)
}

// DecideDeviceLogin records a single explicit decision by an authenticated browser.
// @Summary Approve or decline a CLI login
// @Tags Auth
// @Security Bearer
// @Param body body DeviceDecision true "Code and decision"
// @Success 200 {object} resputil.Response[string]
// @Router /v1/auth/device/decision [post]
func (mgr *AuthMgr) DecideDeviceLogin(c *gin.Context) {
	if !allowDeviceRequest(c, mgr.deviceDecision) {
		return
	}
	var in DeviceDecision
	if c.ShouldBindJSON(&in) != nil {
		deviceExpired(c)
		return
	}
	code := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(in.UserCode), "-", ""))
	if len(code) != deviceCodeLength {
		deviceExpired(c)
		return
	}
	uid := util.GetToken(c).UserID
	if uid == 0 {
		deviceExpired(c)
		return
	}
	result := query.Q.DB().WithContext(c.Request.Context()).Model(&model.DeviceLogin{}).
		Where("code_hash = ? AND expires_at > ? AND user_id = 0 AND denied = ?", deviceDigest(code), time.Now(), false).
		Updates(map[string]any{"user_id": uid, "denied": !*in.Approve})
	if result.Error != nil {
		deviceUnavailable(c)
		return
	}
	if result.RowsAffected != 1 {
		deviceExpired(c)
		return
	}
	resputil.Success(c, "")
}

// PollDeviceLogin exchanges the secret for a fresh session only once.
// @Summary Poll for CLI approval and redeem the device secret
// @Tags Auth
// @Param body body DevicePoll true "Device secret"
// @Success 200 {object} resputil.Response[LoginResp] "Login credentials when approved"
// @Success 202 {object} resputil.Response[DevicePending] "Awaiting approval"
// @Router /auth/device/poll [post]
func (mgr *AuthMgr) PollDeviceLogin(c *gin.Context) {
	if !allowDeviceRequest(c, mgr.devicePoll) {
		return
	}
	var in DevicePoll
	if c.ShouldBindJSON(&in) != nil {
		deviceExpired(c)
		return
	}
	ctx := c.Request.Context()
	db := query.Q.DB().WithContext(ctx)
	var row model.DeviceLogin
	err := db.Where("device_hash = ? AND expires_at > ?", deviceDigest(in.DeviceCode), time.Now()).Take(&row).Error
	switch {
	case errors.Is(err, gorm.ErrRecordNotFound):
		deviceExpired(c)
		return
	case err != nil:
		deviceUnavailable(c)
		return
	case row.UserID == 0:
		c.JSON(http.StatusAccepted, resputil.Response[DevicePending]{Data: DevicePending{Pending: true}})
		return
	}
	// A conditional delete arbitrates concurrent polls across replicas.
	result := db.Where("device_hash = ? AND expires_at > ?", row.DeviceHash, time.Now()).Delete(&model.DeviceLogin{})
	if result.Error != nil {
		deviceUnavailable(c)
		return
	}
	if result.RowsAffected != 1 {
		deviceExpired(c)
		return
	}
	if row.Denied {
		resputil.HandleError(c, bizerr.Forbidden.PermissionDenied.New("Browser login declined."))
		return
	}
	user, err := mgr.loadSessionUser(ctx, row.UserID)
	if err != nil {
		mgr.handleLoginError(c, err)
		return
	}
	mgr.respondLogin(c, user, 0, true)
}
