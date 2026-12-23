// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package config

import (
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"k8s.io/klog/v2"
)

const (
	// EnvDevPrefix marks optional backend development overrides honored only when GIN_MODE=debug.
	EnvDevPrefix = "CRATER_DEV_"
	// EnvDevCORSOrigins specifies comma-separated extra http(s) origins allowed in debug CORS mode.
	EnvDevCORSOrigins = "CRATER_DEV_CORS_ORIGINS"
	// EnvDevTensorboardIngressAuth overrides TensorBoard Ingress authentication only in debug mode.
	EnvDevTensorboardIngressAuth = "CRATER_DEV_TENSORBOARD_INGRESS_AUTH"

	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

func normalizeOrigin(raw string) (string, *url.URL, bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", nil, false
	}
	u, err := url.Parse(trimmed)
	if err != nil {
		return "", nil, false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != schemeHTTP && scheme != schemeHTTPS {
		return "", nil, false
	}
	if u.Host == "" || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return "", nil, false
	}
	return scheme + "://" + strings.ToLower(u.Host), u, true
}

// ParseDevCORSOrigins parses comma-separated http(s) origins without paths or queries.
func ParseDevCORSOrigins(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	seen := make(map[string]struct{})
	origins := make([]string, 0)
	for _, part := range strings.Split(raw, ",") {
		normalized, _, ok := normalizeOrigin(part)
		if !ok {
			continue
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		origins = append(origins, normalized)
	}
	return origins
}

func isLocalhostHostname(hostname string) bool {
	switch strings.ToLower(hostname) {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}

// IsAllowedDevOrigin returns true only in debug mode for localhost origins or configured CRATER_DEV_CORS_ORIGINS.
func IsAllowedDevOrigin(origin string) bool {
	if !IsDebugMode() {
		return false
	}
	normalized, parsed, ok := normalizeOrigin(origin)
	if !ok {
		return false
	}
	if isLocalhostHostname(parsed.Hostname()) {
		return true
	}
	for _, allowed := range ParseDevCORSOrigins(os.Getenv(EnvDevCORSOrigins)) {
		if normalized == allowed {
			return true
		}
	}
	return false
}

// AllowWebSocketOrigin allows cross-origin WebSocket upgrades in debug mode and enforces same-origin otherwise.
func AllowWebSocketOrigin(r *http.Request) bool {
	if IsDebugMode() {
		return true
	}
	if r == nil {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	return strings.EqualFold(u.Host, r.Host)
}

// ShouldUseSecureCookie enforces Secure cookies outside debug mode and on HTTPS requests.
func ShouldUseSecureCookie(r *http.Request) bool {
	if !IsDebugMode() {
		return true
	}
	if r == nil || r.TLS != nil {
		return true
	}
	return strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), schemeHTTPS)
}

// ResolveTensorboardIngressAuth applies CRATER_DEV_TENSORBOARD_INGRESS_AUTH only in debug mode.
func ResolveTensorboardIngressAuth(cfg *TensorboardConfig) (bool, error) {
	if !IsDebugMode() {
		if cfg == nil {
			return true, nil
		}
		return cfg.IsIngressAuthEnabled(), nil
	}
	value := strings.TrimSpace(os.Getenv(EnvDevTensorboardIngressAuth))
	if value == "" {
		return true, nil
	}
	return strconv.ParseBool(value)
}

// ConfiguredDevEnvKeys returns sorted non-empty CRATER_DEV_* environment variable names.
func ConfiguredDevEnvKeys() []string {
	seen := make(map[string]struct{})
	for _, entry := range os.Environ() {
		key, val, ok := strings.Cut(entry, "=")
		if !ok || !strings.HasPrefix(key, EnvDevPrefix) {
			continue
		}
		if strings.TrimSpace(val) == "" {
			continue
		}
		seen[key] = struct{}{}
	}
	keys := make([]string, 0, len(seen))
	for key := range seen {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

// LogDebugModeStatus logs active debug relaxations in debug mode or warns if CRATER_DEV_* is set outside debug mode.
func LogDebugModeStatus(component string, disableBackgroundWorkers bool) {
	if !IsDebugMode() {
		if keys := ConfiguredDevEnvKeys(); len(keys) > 0 {
			klog.Warningf("[%s] GIN_MODE=%s: ignoring development overrides (%s) outside debug mode",
				component, gin.Mode(), strings.Join(keys, ", "))
		}
		return
	}

	extraOrigins := ParseDevCORSOrigins(os.Getenv(EnvDevCORSOrigins))
	corsSummary := "localhost"
	if len(extraOrigins) > 0 {
		corsSummary = "localhost+" + strconv.Itoa(len(extraOrigins)) + "extra"
	}

	tbAuthSummary := "invalid"
	if tbAuth, err := ResolveTensorboardIngressAuth(nil); err == nil {
		tbAuthSummary = strconv.FormatBool(tbAuth)
	}

	klog.Infof(
		"[%s] [DEV MODE] GIN_MODE=debug active: cors=%s, wsOrigin=allow-all, insecureLocalCookie=true, "+
			"tensorboardIngressAuth=%s, disableBackgroundWorkers=%t",
		component, corsSummary, tbAuthSummary, disableBackgroundWorkers,
	)
}
