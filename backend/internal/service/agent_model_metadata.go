package service

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"regexp"
	"strings"
)

var publicAgentModelName = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9._:/-]{0,127}$")

const agentBackupModelSource = "backup"

// AgentModelMetadata holds the public properties of the selected model route.
type AgentModelMetadata struct {
	Name        string   `json:"name,omitempty"`
	Source      string   `json:"source"`
	Degraded    bool     `json:"degraded"`
	Reason      string   `json:"reason,omitempty"`
	Modalities  []string `json:"modalities"`
	ToolSupport string   `json:"toolSupport"`
}

func (cfg *EffectiveLLMConfig) PublicMetadata() AgentModelMetadata {
	info := AgentModelMetadata{
		Source: string(cfg.Source), Modalities: []string{"text"}, ToolSupport: "unverified",
	}
	if cfg.UsingBackup {
		info.Source, info.Degraded, info.Reason = agentBackupModelSource, true, "personal_config_incomplete"
	}
	name := strings.TrimSpace(cfg.ModelName)
	lower := strings.ToLower(name)
	if publicAgentModelName.MatchString(name) && !strings.Contains(name, "://") &&
		!strings.ContainsAny(name, "\r\n") && !strings.HasPrefix(lower, "sk-") &&
		!strings.HasPrefix(lower, "ghp_") && (cfg.APIKey == "" || !strings.Contains(name, cfg.APIKey)) {
		info.Name = name
	}
	return info
}

// ModelRouteBinding identifies the selected route without disclosing its origin
// or credentials. A subsequent model request may use the route only if it still matches.
func (cfg *EffectiveLLMConfig) ModelRouteBinding(signingKey string) string {
	route := struct {
		Origin string
		Name   string
		Source LLMConfigSource
		Backup bool
	}{cfg.BaseURL, cfg.ModelName, cfg.Source, cfg.UsingBackup}
	data, _ := json.Marshal(route)
	digest := hmac.New(sha256.New, []byte(signingKey))
	_, _ = digest.Write(data)
	return base64.RawURLEncoding.EncodeToString(digest.Sum(nil))
}
