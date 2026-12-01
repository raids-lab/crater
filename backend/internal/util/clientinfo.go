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

package util

import (
	"encoding/json"
	"regexp"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/mileusna/useragent"

	"github.com/raids-lab/crater/dao/model"
)

const (
	clientUserAgentPrefix = "crater-cli/"
	clientInfoKey         = "crater-client-info"
	maxUserAgentLength    = 512
)

var clientVersionPattern = regexp.MustCompile(`^[0-9A-Za-z][0-9A-Za-z._+-]{0,63}$`)

// ClientInfo is the display-only metadata inferred from the request User-Agent.
// It is deliberately not an authentication or audit identity.
type ClientInfo struct {
	Type    model.ClientType `json:"type"`
	Version string           `json:"version,omitempty"`
	OS      string           `json:"os,omitempty"`
	Browser string           `json:"browser,omitempty"`
}

// ParseClientInfo derives client metadata from a User-Agent string. A CLI is
// recognized by its exact product prefix; a browser is recognized with a
// best-effort UA parser. Everything else is unknown.
func ParseClientInfo(raw string) ClientInfo {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxUserAgentLength {
		return ClientInfo{Type: model.ClientTypeUnknown}
	}

	if version, ok := clientVersionFromUserAgent(raw); ok {
		return ClientInfo{Type: model.ClientTypeCLI, Version: version}
	}

	ua := useragent.Parse(raw)
	if ua.Bot || ua.Name == "" || ua.Name == useragent.Mozilla {
		return ClientInfo{Type: model.ClientTypeUnknown}
	}

	browser := normalizeBrowser(ua.Name)
	if browser == "" {
		return ClientInfo{Type: model.ClientTypeUnknown}
	}
	return ClientInfo{
		Type:    model.ClientTypeWeb,
		OS:      normalizeOS(ua.OS),
		Browser: browser,
	}
}

func clientVersionFromUserAgent(userAgent string) (string, bool) {
	if len(userAgent) < len(clientUserAgentPrefix) ||
		!strings.EqualFold(userAgent[:len(clientUserAgentPrefix)], clientUserAgentPrefix) {
		return "", false
	}
	version := userAgent[len(clientUserAgentPrefix):]
	if index := strings.IndexAny(version, " \t;"); index >= 0 {
		version = version[:index]
	}
	return NormalizeClientVersion(version), true
}

func normalizeBrowser(name string) string {
	switch name {
	case useragent.Chrome, useragent.HeadlessChrome:
		return "Chrome"
	case useragent.Edge:
		return "Edge"
	case useragent.Firefox:
		return "Firefox"
	case useragent.Safari, useragent.MobileSafari:
		return "Safari"
	case useragent.Opera, useragent.OperaMini, useragent.OperaTouch:
		return "Opera"
	case useragent.Vivaldi:
		return "Vivaldi"
	case useragent.SamsungBrowser:
		return "Samsung Internet"
	case useragent.InternetExplorer, useragent.Msie:
		return "Internet Explorer"
	default:
		return ""
	}
}

func normalizeOS(name string) string {
	switch name {
	case useragent.Windows, useragent.WindowsNT, useragent.WindowsPhone, useragent.WindowsPhoneOS:
		return "Windows"
	case useragent.MacOS:
		return "macOS"
	case useragent.IOS:
		return "iOS"
	case useragent.Android:
		return "Android"
	case useragent.Linux:
		return "Linux"
	case useragent.ChromeOS, useragent.CrOS:
		return "ChromeOS"
	case useragent.FreeBSD:
		return "FreeBSD"
	case useragent.Harmony:
		return "HarmonyOS"
	default:
		return "Unknown"
	}
}

// NormalizeClientVersion keeps only short, token-like version strings.
func NormalizeClientVersion(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || !clientVersionPattern.MatchString(raw) {
		return ""
	}
	return raw
}

// DecodeClientInfo decodes the persisted JSON metadata. Empty or malformed
// values are treated as unknown.
func DecodeClientInfo(raw []byte) *ClientInfo {
	if len(raw) == 0 {
		return nil
	}
	var info ClientInfo
	if err := json.Unmarshal(raw, &info); err != nil {
		return nil
	}
	info = NormalizeClientInfo(info)
	return &info
}

// NormalizeClientInfo clamps metadata to the supported shape.
func NormalizeClientInfo(info ClientInfo) ClientInfo {
	info.Type = normalizeClientType(info.Type)
	switch info.Type {
	case model.ClientTypeCLI:
		info.Version = NormalizeClientVersion(info.Version)
		info.OS = ""
		info.Browser = ""
	case model.ClientTypeWeb:
		info.Version = ""
		info.OS = strings.TrimSpace(info.OS)
		info.Browser = strings.TrimSpace(info.Browser)
	default:
		info = ClientInfo{Type: model.ClientTypeUnknown}
	}
	return info
}

// SetClientInfo stores normalized metadata in the gin request context.
func SetClientInfo(c *gin.Context, info ClientInfo) {
	if c == nil {
		return
	}
	c.Set(clientInfoKey, NormalizeClientInfo(info))
}

// GetClientInfo returns the parsed metadata, or unknown when unavailable.
func GetClientInfo(c *gin.Context) ClientInfo {
	if c == nil {
		return ClientInfo{Type: model.ClientTypeUnknown}
	}
	value, ok := c.Get(clientInfoKey)
	if !ok {
		return ClientInfo{Type: model.ClientTypeUnknown}
	}
	info, ok := value.(ClientInfo)
	if !ok {
		return ClientInfo{Type: model.ClientTypeUnknown}
	}
	return NormalizeClientInfo(info)
}

func normalizeClientType(raw model.ClientType) model.ClientType {
	switch model.ClientType(strings.ToLower(strings.TrimSpace(string(raw)))) {
	case model.ClientTypeCLI:
		return model.ClientTypeCLI
	case model.ClientTypeWeb:
		return model.ClientTypeWeb
	default:
		return model.ClientTypeUnknown
	}
}
