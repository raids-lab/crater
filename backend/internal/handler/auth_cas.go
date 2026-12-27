// Copyright 2026 The Crater Project Team, RAIDS-Lab
// SPDX-License-Identifier: Apache-2.0

package handler

import (
	"context"
	"encoding/xml"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/pkg/config"
)

const AuthMethodSSO AuthMethod = "sso"

type CASLoginInfo struct {
	Alias      string `json:"alias"`
	LoginURL   string `json:"loginURL"`
	ServiceURL string `json:"serviceURL"`
}

var casState = regexp.MustCompile(`^[a-f0-9]{32}$`)

func normalizeCASName(raw string) (string, error) {
	name := strings.NewReplacer("_", "-", ".", "-").Replace(strings.ToLower(raw))
	if name != "" && name[0] >= '0' && name[0] <= '9' {
		name = "u" + name
	}
	if err := validatePlatformUsername(name); err != nil {
		return "", err
	}
	return name, nil
}

func invalidCASIdentity() error {
	return bizerr.Internal.IdentityMappingFailed.New("CAS identity attributes are missing, ambiguous or invalid.")
}

// Only the server controls the CAS endpoint and service. The nonce is part of
// the service URL, so a ticket for another browser flow cannot be substituted.
func (mgr *AuthMgr) validateCASTicket(ctx context.Context, s *config.SSOConfig, login *LoginReq) (map[string][]string, error) {
	if !casState.MatchString(login.State) || login.Ticket == "" || len(login.Ticket) > 4096 {
		return nil, bizerr.BadRequest.InvalidRequest.New("Missing or invalid CAS login parameters.")
	}
	path := "/p3/serviceValidate"
	if s.CAS.Version == "2.0" {
		path = "/serviceValidate"
	}
	params := url.Values{"service": {s.CAS.ServiceURL + "?state=" + login.State}, "ticket": {login.Ticket}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.CAS.ServerURL+path+"?"+params.Encode(), http.NoBody)
	unavailable := bizerr.Internal.ThirdPartyApiError.New("Unable to validate the CAS ticket. Retry or contact an administrator.")
	if err != nil {
		return nil, unavailable
	}
	client := *mgr.client
	client.Timeout = authenticationTimeout
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := client.Do(req)
	if err != nil {
		return nil, unavailable
	}
	defer resp.Body.Close()
	const limit = 1 << 20
	if resp.StatusCode != http.StatusOK {
		return nil, unavailable
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(data) > limit {
		return nil, unavailable
	}
	return parseCAS(data)
}

type casField struct {
	XMLName xml.Name
	Value   string `xml:",chardata"`
}
type casSuccess struct {
	Users      []string   `xml:"user"`
	Fields     []casField `xml:",any"`
	Attributes struct {
		Fields []casField `xml:",any"`
	} `xml:"attributes"`
}

func parseCAS(data []byte) (map[string][]string, error) {
	var response struct {
		XMLName xml.Name     `xml:"http://www.yale.edu/tp/cas serviceResponse"`
		Success []casSuccess `xml:"http://www.yale.edu/tp/cas authenticationSuccess"`
		Failure []struct{}   `xml:"authenticationFailure"`
	}
	if xml.Unmarshal(data, &response) != nil || len(response.Success) != 1 || len(response.Failure) > 0 {
		return nil, bizerr.Auth.InvalidCredentials.New("CAS rejected the ticket or returned an invalid response. Sign in again.")
	}
	ok := response.Success[0]
	if len(ok.Users) != 1 || strings.TrimSpace(ok.Users[0]) == "" {
		return nil, invalidCASIdentity()
	}
	attrs := map[string][]string{"user": {strings.TrimSpace(ok.Users[0])}}
	// CAS 2 deployments may place extension fields directly under authenticationSuccess.
	for _, f := range append(ok.Fields, ok.Attributes.Fields...) {
		key := f.XMLName.Local
		attrs[key] = append(attrs[key], strings.TrimSpace(f.Value))
	}
	return attrs, nil
}

func casProfile(m *config.SSOAttributes, values map[string][]string) (model.UserAttribute, error) {
	var a model.UserAttribute
	var nickname *string
	for _, mapping := range []struct {
		key    string
		target **string
	}{
		{m.EmployeeNumber, &a.EmployeeNumber}, {m.DisplayName, &nickname}, {m.Email, &a.Email},
		{m.Phone, &a.Phone}, {m.Teacher, &a.Teacher}, {m.Group, &a.Group}, {m.Identity, &a.Identity},
	} {
		if mapping.key == "" {
			continue
		}
		vs := values[mapping.key]
		if len(vs) > 1 {
			return a, invalidCASIdentity()
		}
		if len(vs) == 1 {
			*mapping.target = ptr.To(vs[0])
		}
	}
	a.Nickname = ptr.Deref(nickname, "")
	if a.EmployeeNumber != nil && cleanEmployeeNumber(*a.EmployeeNumber) == "" {
		a.EmployeeNumber = nil
	}
	return a, nil
}

func casRegistrationError(s *config.SSOConfig) error {
	switch s.Registration.Policy {
	case "allowlist", "denylist":
		return bizerr.Forbidden.SSORegistrationDenied.New("This account does not have access to the platform.")
	default:
		return bizerr.Forbidden.SSORegistrationDisabled.New("No matching account was found and automatic registration is disabled.")
	}
}

func (mgr *AuthMgr) resolveCASUser(ctx context.Context, s *config.SSOConfig,
	values map[string][]string, a *model.UserAttribute,
) (*model.User, error) {
	byNumber := matchByEmployeeNumber()
	key := ptr.Deref(a.EmployeeNumber, "")
	if byNumber {
		if key == "" {
			return nil, invalidCASIdentity()
		}
		user, err := findByEmployeeNumber(ctx, key)
		if user != nil || err != nil {
			return user, err
		}
	}
	if byNumber && !s.AllowsRegistration(key) {
		return nil, casRegistrationError(s)
	}
	return mgr.resolveCASName(ctx, s, values[s.AttributeMapping.Username], a)
}

func (mgr *AuthMgr) resolveCASName(ctx context.Context, s *config.SSOConfig, names []string, a *model.UserAttribute) (*model.User, error) {
	byNumber := matchByEmployeeNumber()

	if len(names) != 1 {
		return nil, invalidCASIdentity()
	}
	raw := names[0]
	name, err := normalizeCASName(raw)
	if err != nil {
		return nil, err
	}
	u := query.User
	user, err := u.WithContext(ctx).Where(u.Name.Eq(name)).First()
	if err == nil {
		if byNumber || ptr.Deref(user.CASLoginName, user.Name) != raw {
			return nil, identityConflict()
		}
		return user, nil
	}
	if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "Account lookup failed.")
	}
	var original *string
	if !byNumber && raw != name {
		original = &raw
	}
	if !byNumber && !s.AllowsRegistration(raw) {
		return nil, casRegistrationError(s)
	}
	profile := *a
	profile.Name = name
	profile.UID, profile.GID = ptr.To("1001"), ptr.To("1001")
	return mgr.persistNewUser(ctx, name, nil, &profile, original)
}

func (mgr *AuthMgr) loginCAS(c *gin.Context, login *LoginReq) {
	s := &config.GetConfig().Auth.SSO
	if !s.Enable {
		resputil.HandleError(c, bizerr.Forbidden.LoginMethodDisabled.New("CAS login is disabled."))
		return
	}
	ctx := c.Request.Context()
	values, err := mgr.validateCASTicket(ctx, s, login)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	profile, err := casProfile(&s.AttributeMapping, values)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	user, err := mgr.resolveCASUser(ctx, s, values, &profile)
	if err != nil {
		mgr.handleLoginError(c, err)
		return
	}
	mgr.finishLogin(c, user, &profile, AuthMethodSSO)
}
