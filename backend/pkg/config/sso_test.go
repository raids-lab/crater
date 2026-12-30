package config

import "testing"

func TestSSOModes(t *testing.T) {
	for mask := 0; mask < 8; mask++ {
		var c Config
		if err := readConfig("../../etc/example-config.yaml", &c); err != nil {
			t.Fatal(err)
		}
		c.Auth.Normal.AllowLogin = mask&1 != 0
		c.Auth.Normal.AllowRegister = false
		c.Auth.LDAP.Enable = mask&2 != 0
		c.Auth.SSO = SSOConfig{Enable: mask&4 != 0}
		s := &c.Auth.SSO
		s.CAS.ServerURL = "https://cas.example.org/cas/"
		s.CAS.ServiceURL = "https://crater.example.org/auth/"
		if err := c.ValidateConfig(); (err == nil) != (mask != 0) {
			t.Errorf("mask %d: %v", mask, err)
		}
		if s.Enable && (c.Auth.AccountMatching != "" || s.AttributeMapping.Username != "user" || s.CAS.Version != "3.0" || s.AllowsRegistration("new")) {
			t.Error("unsafe defaults")
		}
	}
}
func TestSSOPolicy(t *testing.T) {
	var s SSOConfig
	s.Registration.List = []string{"001"}
	for policy, want := range map[string][2]bool{"open": {true, true}, "disabled": {}, "allowlist": {true, false}, "denylist": {false, true}, "invalid": {}} {
		s.Registration.Policy = policy
		if s.AllowsRegistration("001") != want[0] || s.AllowsRegistration("1") != want[1] {
			t.Error(policy)
		}
	}
}

func TestSSOValidation(t *testing.T) {
	var cfg Config
	s := &cfg.Auth.SSO
	s.Enable = true
	cfg.Auth.AccountMatching = MatchEmployeeNumber
	s.CAS.ServerURL = "https://sso.example.org"
	s.CAS.ServiceURL = "https://crater.example.org/auth/"
	if len(cfg.validateAccountMatching()) == 0 {
		t.Fatal("employee match without a mapping")
	}
	s.AttributeMapping.EmployeeNumber = "number"
	if len(cfg.validateSSO()) == 0 {
		t.Fatal("disabled field mapping accepted")
	}
	cfg.UserFields = map[string]UserFieldConfig{MatchEmployeeNumber: {}}
	if len(cfg.validateSSO()) != 0 || !cfg.UserFieldPresentation()[MatchEmployeeNumber].SSOManaged {
		t.Fatal("invalid number field setup")
	}
	for _, v := range []string{"", "https://example.org/?state=x", "https://test@example.org", "http://sso.example.org", "//example.org"} {
		s.CAS.ServerURL = v
		if len(cfg.validateSSO()) == 0 {
			t.Errorf("invalid endpoint %q", v)
		}
	}
}

func TestAccountMatching(t *testing.T) {
	var cfg Config
	cfg.Auth.AccountMatching = "unknown"
	if len(cfg.validateAccountMatching()) == 0 {
		t.Fatal("unknown rule accepted with SSO off")
	}
	cfg.Auth.AccountMatching = MatchEmployeeNumber
	cfg.UserFields = map[string]UserFieldConfig{MatchEmployeeNumber: {}}
	cfg.Auth.LDAP.Enable = true
	if len(cfg.validateAccountMatching()) == 0 {
		t.Fatal("missing LDAP mapping")
	}
	cfg.Auth.LDAP.AttributeMapping.EmployeeNumber = "personID"
	if problems := cfg.validateAccountMatching(); len(problems) != 0 {
		t.Fatal(problems)
	}
}
