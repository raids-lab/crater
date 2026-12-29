package config

import (
	"fmt"
	"strings"
)

const MatchEmployeeNumber = "employeeNumber"

// NormalizeEmployeeNumber lowercases ASCII letters without changing other characters or leading zeros.
func NormalizeEmployeeNumber(number string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'A' && r <= 'Z' {
			return r + ('a' - 'A')
		}
		return r
	}, number)
}

// UserFieldConfig enables a profile field. Disclosure to other users is opt-in.
type UserFieldConfig struct {
	ShowToAll bool              `json:"showToAll"`
	Labels    map[string]string `json:"labels,omitempty"`
}

type UserFieldPresentation struct {
	UserFieldConfig
	Editable    bool `json:"editable"`
	SSOManaged  bool `json:"ssoManaged,omitempty"`
	LDAPManaged bool `json:"ldapManaged"`
}

func UserFieldDefaults() map[string]UserFieldPresentation {
	return map[string]UserFieldPresentation{
		"employeeNumber": {Editable: true}, "nickname": {Editable: true}, "email": {Editable: true}, "identity": {Editable: true},
		"teacher": {Editable: true}, "group": {Editable: true}, "phone": {Editable: true},
		"expiredAt": {}, "createdAt": {}, "lastLoginAt": {},
	}
}

// LDAPProfileMappings excludes login identity and filesystem identifiers.
func (c *Config) LDAPProfileMappings() map[string]string {
	m := c.Auth.LDAP.AttributeMapping
	return map[string]string{"employeeNumber": m.EmployeeNumber, "email": m.Email, "identity": m.Identity, "teacher": m.Teacher,
		"group": m.Group, "phone": m.Phone, "expiredAt": m.ExpiredAt}
}

func (c *Config) UserFieldEnabled(key string) bool { _, ok := c.UserFields[key]; return ok }
func (c *Config) UserFieldVisible(key string, privileged bool) bool {
	f, ok := c.UserFields[key]
	return ok && (privileged || f.ShowToAll)
}

func (c *Config) UserFieldPresentation() map[string]UserFieldPresentation {
	fields := make(map[string]UserFieldPresentation)
	defaults := UserFieldDefaults()
	mappings := c.LDAPProfileMappings()
	sso := c.Auth.SSO.AttributeMapping.profiles()
	for key, override := range c.UserFields {
		field, ok := defaults[key]
		if !ok {
			continue
		}
		field.UserFieldConfig = override
		field.LDAPManaged = c.Auth.LDAP.Enable && mappings[key] != ""
		if key == "nickname" {
			field.LDAPManaged = c.Auth.LDAP.Enable && c.Auth.LDAP.AttributeMapping.DisplayName != ""
		}
		field.SSOManaged = c.Auth.SSO.Enable && sso[key] != ""
		fields[key] = field
	}
	return fields
}

// validateAccountMatching keeps opt-in identity matching independent of profile synchronization.
func (c *Config) validateAccountMatching() []string {
	switch c.Auth.AccountMatching {
	case "":
		return nil
	case MatchEmployeeNumber:
		var problems []string
		if !c.UserFieldEnabled(MatchEmployeeNumber) {
			problems = append(problems, "auth.accountMatching employeeNumber requires userFields.employeeNumber")
		}
		if c.Auth.LDAP.Enable && c.Auth.LDAP.AttributeMapping.EmployeeNumber == "" {
			problems = append(problems, "auth.accountMatching employeeNumber requires auth.ldap.attributeMapping.employeeNumber")
		}
		if c.Auth.SSO.Enable && c.Auth.SSO.AttributeMapping.EmployeeNumber == "" {
			problems = append(problems, "auth.accountMatching employeeNumber requires auth.sso.attributeMapping.employeeNumber")
		}
		return problems
	default:
		return []string{"auth.accountMatching must be empty or employeeNumber"}
	}
}

func (c *Config) validateUserFields() []string {
	var problems []string
	defaults := UserFieldDefaults()
	for key := range c.UserFields {
		if _, ok := defaults[key]; !ok {
			problems = append(problems, fmt.Sprintf("userFields.%s is not a supported user field", key))
		}
	}
	if !c.Auth.LDAP.Enable {
		return problems
	}
	for key, mapping := range c.LDAPProfileMappings() {
		if mapping != "" && !c.UserFieldEnabled(key) {
			problems = append(problems, fmt.Sprintf("auth.ldap.attributeMapping.%s requires userFields.%s to be enabled", key, key))
		}
	}
	return problems
}
