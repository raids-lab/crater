// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package handler

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/pkg/config"
)

const testLDAPNumberAttribute = "cn"
const testLDAPPerson = "First LDAP User"
const testLDAPNumber = "first ldap user"
const casTestState = "12345678123456781234567812345678"
const casTestService = "https://crater.example.org/auth/"
const casTestUser = "user"
const casTestLogin = `{"auth":"sso","ticket":"ST-1","state":"` + casTestState + `"}`
const casResponse = `<cas:serviceResponse xmlns:cas="http://www.yale.edu/tp/cas"><cas:authenticationSuccess><cas:user>%s</cas:user>%s</cas:authenticationSuccess></cas:serviceResponse>`

func TestCASLoginAndLDAPFallback(t *testing.T) {
	for _, version := range []string{"2.0", "3.0"} {
		t.Run(version, func(t *testing.T) {
			mgr, db := newFirstLoginHarness(t, false, false)
			requireAuthResponse(t, authRequest(t, mgr, "login", casTestLogin, ""), 403, bizerr.Forbidden.LoginMethodDisabled)
			cfg := config.GetConfig()
			cfg.UserFields = map[string]config.UserFieldConfig{"employeeNumber": {}, "nickname": {}}
			cfg.Auth.LDAP.AttributeMapping.EmployeeNumber = testLDAPNumberAttribute
			s := &cfg.Auth.SSO
			s.Enable = true
			s.CAS.Version = version
			s.CAS.ServiceURL = casTestService
			config.GetConfig().Auth.AccountMatching = config.MatchEmployeeNumber
			s.AttributeMapping = config.SSOAttributes{Username: casTestUser, DisplayName: "name", EmployeeNumber: "employeeNumber"}
			srv := casTestServer(t, version)
			defer srv.Close()
			mgr.client = srv.Client()
			s.CAS.ServerURL = srv.URL + "/cas"
			requireAuthResponse(t, authRequest(t, mgr, "login", casTestLogin, ""), 403, bizerr.Forbidden.SSORegistrationDisabled)
			s.Registration.Policy = "denylist"
			s.Registration.List = []string{testLDAPPerson}
			requireAuthResponse(t, authRequest(t, mgr, "login", casTestLogin, ""), 403, bizerr.Forbidden.SSORegistrationDenied)
			s.Registration.Policy = "allowlist"
			s.Registration.List = nil
			requireAuthResponse(t, authRequest(t, mgr, "login", casTestLogin, ""), 403, bizerr.Forbidden.SSORegistrationDenied)
			assertFirstLoginRowCounts(t, db, 0, 0)
			s.Registration.List = []string{testLDAPPerson}
			result := authRequest(t, mgr, "login", casTestLogin, "")
			requireAuthResponse(t, result, 200, 0)
			var login resputil.Response[LoginResp]
			if err := json.Unmarshal(result.Body.Bytes(), &login); err != nil {
				t.Fatal(err)
			}
			a := login.Data.User
			if a.Name != "u123456" || a.Nickname != "CAS Name" || ptr.Deref(a.EmployeeNumber, "") != testLDAPNumber || login.Data.RefreshToken == "" {
				t.Fatal("missing CAS profile or session")
			}
			ldap := firstSession(t, mgr)
			if ldap.User.ID != a.ID || ldap.User.Name != a.Name {
				t.Fatal("wrong account")
			}
			if ptr.Deref(ldap.User.UID, "") != "1001" || ptr.Deref(ldap.User.GID, "") != "1001" || ldap.User.Nickname != testLDAPPerson {
				t.Fatal("LDAP fallback changed account or filesystem IDs")
			}
			s.Registration.Policy = authTestDisabled
			requireAuthResponse(t, authRequest(t, mgr, "login", casTestLogin, ""), 200, 0)
			assertFirstLoginRowCounts(t, db, 1, 1)
			if err := db.Create(&model.User{Name: "duplicate", Space: "duplicate", EmployeeNumber: a.EmployeeNumber}).Error; err != nil {
				t.Fatal(err)
			}
			requireAuthResponse(t, authRequest(t, mgr, "login", casTestLogin, ""), 409, bizerr.Conflict.ResourceStatusError)
			requireAuthResponse(t, requestFirstLDAPLogin(t, mgr, firstLoginPassword), 409, bizerr.Conflict.ResourceStatusError)
		})
	}
}

func TestCASUsernameAndConflicts(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, false, false)
	var s config.SSOConfig
	s.AttributeMapping.Username = casTestUser
	s.Registration.Policy = "open"
	resolve := func(raw string) (*model.User, error) {
		return mgr.resolveCASUser(t.Context(), &s, map[string][]string{"user": {raw}}, &model.UserAttribute{})
	}
	for _, tc := range []struct{ raw, want string }{
		{"Liu.Zhou", "liu-zhou"}, {"Liu_Zhou", "liu-zhou2"}, {"liu-zhou", "liu-zhou3"}, {"Liu_Zhou", "liu-zhou2"},
	} {
		user, err := resolve(tc.raw)
		if err != nil || user.Name != tc.want {
			t.Fatalf("CAS login for %q: expected %q, got %v, %v", tc.raw, tc.want, user, err)
		}
	}
	for _, raw := range []string{"", "-name", strings.Repeat("x", 21)} {
		if _, err := resolve(raw); err == nil {
			t.Errorf("unexpected success for %q", raw)
		}
	}
	config.GetConfig().Auth.AccountMatching = config.MatchEmployeeNumber
	if _, err := resolve("missing"); err == nil {
		t.Fatal("missing number accepted")
	}
	assertFirstLoginRowCounts(t, db, 3, 3)
}

func TestCASInvalidResponses(t *testing.T) {
	for _, data := range []string{"", "<serviceResponse/>", fmt.Sprintf(casResponse, "", ""), fmt.Sprintf(casResponse, "a", "<cas:user>b</cas:user>"),
		`<cas:serviceResponse xmlns:cas="http://www.yale.edu/tp/cas"><cas:authenticationFailure code="INVALID_TICKET"/></cas:serviceResponse>`} {
		if _, err := parseCAS([]byte(data)); err == nil {
			t.Fatal("invalid response accepted")
		}
	}
	if _, err := casProfile(&config.SSOAttributes{EmployeeNumber: "id"}, map[string][]string{"id": {"a", "b"}}); err == nil {
		t.Fatal("accepted ambiguous employee number")
	}
}

func casTestServer(t *testing.T, version string) *httptest.Server {
	t.Helper()
	return httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		path := "/cas/serviceValidate"
		body := "<cas:name>CAS Name</cas:name><cas:employeeNumber>First LDAP User</cas:employeeNumber>"
		if version == "3.0" {
			path = "/cas/p3/serviceValidate"
			body = "<cas:attributes>" + body + "</cas:attributes>"
		}
		if r.URL.Path != path || r.URL.Query().Get("service") != casTestService+"?state="+casTestState || r.URL.Query().Get("ticket") != "ST-1" {
			t.Error("unexpected CAS request")
		}
		fmt.Fprintf(w, casResponse, "123456", body)
	}))
}

func TestUsernameMatchingAllowsSharedProfileNumber(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, false, false)
	cfg := config.GetConfig()
	cfg.Auth.LDAP.AttributeMapping.EmployeeNumber = testLDAPNumberAttribute
	cfg.UserFields = map[string]config.UserFieldConfig{config.MatchEmployeeNumber: {}}
	s := &cfg.Auth.SSO
	s.AttributeMapping.Username = casTestUser
	s.Registration.Policy = "open"
	resolve := func(name string) (*model.User, error) {
		return mgr.resolveCASUser(t.Context(), s, map[string][]string{casTestUser: {name}},
			&model.UserAttribute{EmployeeNumber: ptr.To(testLDAPPerson)})
	}
	first, err := resolve("cas-first")
	if err != nil {
		t.Fatal(err)
	}
	ldap := firstSession(t, mgr)
	if ldap.User.ID == first.ID || ptr.Deref(ldap.User.EmployeeNumber, "") != testLDAPNumber {
		t.Fatal("LDAP must sync the number without matching it")
	}
	second, err := resolve("cas-second")
	if err != nil || second.ID == first.ID || second.ID == ldap.User.ID {
		t.Fatalf("CAS must only match by username: %v", err)
	}
	assertFirstLoginRowCounts(t, db, 3, 3)
}

func TestLDAPFirstCASMatchesByNumberOnly(t *testing.T) {
	mgr, db := newFirstLoginHarness(t, false, false)
	cfg := config.GetConfig()
	cfg.Auth.AccountMatching = config.MatchEmployeeNumber
	cfg.Auth.LDAP.AttributeMapping.EmployeeNumber = testLDAPNumberAttribute
	cfg.UserFields = map[string]config.UserFieldConfig{config.MatchEmployeeNumber: {}}
	ldap := firstSession(t, mgr)
	s := &cfg.Auth.SSO
	s.AttributeMapping.Username = casTestUser
	s.Registration.Policy = authTestDisabled
	resolve := func(name, number string) (*model.User, error) {
		return mgr.resolveCASUser(t.Context(), s, map[string][]string{casTestUser: {name}},
			&model.UserAttribute{EmployeeNumber: ptr.To(number)})
	}
	if user, err := resolve("different", testLDAPPerson); err != nil || user.ID != ldap.User.ID {
		t.Fatalf("CAS must reuse the LDAP account: %v", err)
	}
	if _, err := resolve(ldap.User.Name, "different"); err == nil {
		t.Fatal("CAS must not fall back to a matching username")
	}
	assertFirstLoginRowCounts(t, db, 1, 1)
}
