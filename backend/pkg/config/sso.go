package config

import (
	"net/url"
	"slices"
	"strings"
)

type SSOConfig struct {
	Enable   bool   `json:"enable"`
	Provider string `json:"provider"`
	Alias    string `json:"alias"`
	CAS      struct {
		ServerURL  string `json:"serverURL"`
		ServiceURL string `json:"serviceURL"`
		Version    string `json:"version"`
	} `json:"cas"`
	AttributeMapping SSOAttributes `json:"attributeMapping"`
	Registration     struct {
		Policy string   `json:"policy"`
		List   []string `json:"list"`
	} `json:"registration"`
}

type SSOAttributes struct {
	Username       string `json:"username"`
	DisplayName    string `json:"displayName"`
	EmployeeNumber string `json:"employeeNumber"`
	Email          string `json:"email"`
	Identity       string `json:"identity"`
	Teacher        string `json:"teacher"`
	Group          string `json:"group"`
	Phone          string `json:"phone"`
}

func (m *SSOAttributes) profiles() map[string]string {
	return map[string]string{"nickname": m.DisplayName, "employeeNumber": m.EmployeeNumber, "email": m.Email,
		"identity": m.Identity, "teacher": m.Teacher, "group": m.Group, "phone": m.Phone}
}

func (s *SSOConfig) AllowsRegistration(key string) bool {
	return s.allowsRegistration(key, func(v string) string { return v })
}

func (s *SSOConfig) AllowsEmployeeNumberRegistration(number string) bool {
	return s.allowsRegistration(number, NormalizeEmployeeNumber)
}

func (s *SSOConfig) allowsRegistration(key string, normalize func(string) string) bool {
	switch s.Registration.Policy {
	case "open":
		return true
	case "allowlist", "denylist":
		key = normalize(key)
		listed := slices.ContainsFunc(s.Registration.List, func(entry string) bool { return normalize(entry) == key })
		return listed == (s.Registration.Policy == "allowlist")
	default:
		return false
	}
}

func (c *Config) validateSSO() []string {
	var problems []string
	s := &c.Auth.SSO
	if !s.Enable {
		return nil
	}
	s.defaults()
	if s.Provider != "cas" || !slices.Contains([]string{"2.0", "3.0"}, s.CAS.Version) {
		problems = append(problems, "auth.sso supports CAS 2.0 or 3.0")
	}
	for k, v := range map[string]string{"serverURL": s.CAS.ServerURL, "serviceURL": s.CAS.ServiceURL} {
		if !validCASURL(v) {
			problems = append(problems, "auth.sso.cas."+k+" must be an HTTPS URL without credentials, query or fragment")
		}
	}

	for key, attr := range s.AttributeMapping.profiles() {
		if key != "nickname" && attr != "" && !c.UserFieldEnabled(key) {
			problems = append(problems, "auth.sso.attributeMapping."+key+" requires userFields."+key+" to be enabled")
		}
	}
	return append(problems, s.validateRegistration()...)
}

func validCASURL(v string) bool {
	u, err := url.Parse(v)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(v, "?#") {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1")
}

func (s *SSOConfig) defaults() {
	if s.Provider == "" {
		s.Provider = "cas"
	}
	if s.CAS.Version == "" {
		s.CAS.Version = "3.0"
	}
	if s.AttributeMapping.Username == "" {
		s.AttributeMapping.Username = "user"
	}
	if s.Registration.Policy == "" {
		s.Registration.Policy = "disabled"
	}
	s.CAS.ServerURL = strings.TrimRight(s.CAS.ServerURL, "/")
}
func (s *SSOConfig) validateRegistration() []string {
	var problems []string
	if !slices.Contains([]string{"disabled", "open", "allowlist", "denylist"}, s.Registration.Policy) {
		problems = append(problems, "invalid auth.sso.registration.policy")
	}
	for _, key := range s.Registration.List {
		if key == "" || strings.TrimSpace(key) != key {
			problems = append(problems, "auth.sso.registration.list requires nonempty identifiers without surrounding spaces")
		}
	}
	return problems
}
