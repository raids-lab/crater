// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package handler

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/resputil"
)

func TestDeviceLogin(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, false, false)
	if err := db.AutoMigrate(&model.DeviceLogin{}); err != nil {
		t.Fatal(err)
	}
	session := firstSession(t, mgr)
	poll := func(secret string) *httptest.ResponseRecorder {
		return authRequest(t, mgr, "device/poll", fmt.Sprintf(`{"deviceCode":%q}`, secret), "")
	}
	decide := func(code, token string, approve bool) *httptest.ResponseRecorder {
		return authRequest(t, mgr, "device/decision", fmt.Sprintf(`{"userCode":%q,"approve":%t}`, code, approve), token)
	}
	challenge := startDeviceTest(t, mgr)
	requireAuthResponse(t, poll(challenge.DeviceCode), 202, 0)
	if decide(challenge.UserCode, "", true).Code < 400 || poll(challenge.UserCode).Code < 400 {
		t.Fatal("unauthenticated approval or short code redemption")
	}
	requireAuthResponse(t, decide(strings.ToLower(challenge.UserCode), session.AccessToken, true), 200, 0)
	if decide(challenge.UserCode, session.AccessToken, false).Code != 400 {
		t.Fatal("second decision accepted")
	}
	result := poll(challenge.DeviceCode)
	requireAuthResponse(t, result, 200, 0)
	var data resputil.Response[LoginResp]
	if err := json.Unmarshal(result.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if data.Data.User.Name != session.User.Name || data.Data.RefreshToken == "" || data.Data.AccessToken == "" {
		t.Fatal("wrong CLI session")
	}
	if poll(challenge.DeviceCode).Code != 400 {
		t.Fatal("repeat redemption")
	}
	challenge = startDeviceTest(t, mgr)
	requireAuthResponse(t, decide(challenge.UserCode, session.AccessToken, false), 200, 0)
	if poll(challenge.DeviceCode).Code != 403 {
		t.Fatal("denial ignored")
	}
	challenge = startDeviceTest(t, mgr)
	if err := db.Model(&model.DeviceLogin{}).Where("device_hash = ?", deviceDigest(challenge.DeviceCode)).Update("expires_at", time.Now().Add(-time.Minute)).Error; err != nil {
		t.Fatal(err)
	}
	if decide(challenge.UserCode, session.AccessToken, true).Code != 400 || poll(challenge.DeviceCode).Code != 400 {
		t.Fatal("expired code accepted")
	}
}

func startDeviceTest(t *testing.T, mgr *AuthMgr) DeviceChallenge {
	t.Helper()
	result := authRequest(t, mgr, "device/start", "", "")
	requireAuthResponse(t, result, 200, 0)
	var data resputil.Response[DeviceChallenge]
	if err := json.Unmarshal(result.Body.Bytes(), &data); err != nil {
		t.Fatal(err)
	}
	if len(data.Data.UserCode) != 9 || len(data.Data.DeviceCode) != 64 || data.Data.ExpiresIn != 300 {
		t.Fatal("invalid challenge")
	}
	return data.Data
}
