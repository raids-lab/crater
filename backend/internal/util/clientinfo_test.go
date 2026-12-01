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
	"strings"
	"testing"

	"github.com/raids-lab/crater/dao/model"
)

func TestParseClientInfo(t *testing.T) {
	tests := []struct {
		name string
		ua   string
		want ClientInfo
	}{
		{
			name: "cli",
			ua:   "crater-cli/1.4.1",
			want: ClientInfo{Type: model.ClientTypeCLI, Version: "1.4.1"},
		},
		{
			name: "cli with suffix",
			ua:   "crater-cli/1.4.1 (linux; amd64)",
			want: ClientInfo{Type: model.ClientTypeCLI, Version: "1.4.1"},
		},
		{
			name: "chrome windows",
			ua: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
				"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36",
			want: ClientInfo{Type: model.ClientTypeWeb, OS: "Windows", Browser: "Chrome"},
		},
		{
			name: "firefox macos",
			ua: "Mozilla/5.0 (Macintosh; Intel Mac OS X 10.15; rv:133.0) " +
				"Gecko/20100101 Firefox/133.0",
			want: ClientInfo{Type: model.ClientTypeWeb, OS: "macOS", Browser: "Firefox"},
		},
		{
			name: "safari iphone",
			ua: "Mozilla/5.0 (iPhone; CPU iPhone OS 17_6 like Mac OS X) " +
				"AppleWebKit/605.1.15 (KHTML, like Gecko) Version/17.6 " +
				"Mobile/15E148 Safari/604.1",
			want: ClientInfo{Type: model.ClientTypeWeb, OS: "iOS", Browser: "Safari"},
		},
		{
			name: "edge windows",
			ua: "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 " +
				"(KHTML, like Gecko) Chrome/131.0.0.0 Safari/537.36 Edg/131.0.0.0",
			want: ClientInfo{Type: model.ClientTypeWeb, OS: "Windows", Browser: "Edge"},
		},
		{
			name: "curl",
			ua:   "curl/8.7.1",
			want: ClientInfo{Type: model.ClientTypeUnknown},
		},
		{
			name: "python requests",
			ua:   "python-requests/2.32.3",
			want: ClientInfo{Type: model.ClientTypeUnknown},
		},
		{
			name: "bot",
			ua:   "Mozilla/5.0 (compatible; Googlebot/2.1; +http://www.google.com/bot.html)",
			want: ClientInfo{Type: model.ClientTypeUnknown},
		},
		{
			name: "empty",
			ua:   "   ",
			want: ClientInfo{Type: model.ClientTypeUnknown},
		},
		{
			name: "too long",
			ua:   strings.Repeat("Mozilla/5.0 ", 100),
			want: ClientInfo{Type: model.ClientTypeUnknown},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ParseClientInfo(tt.ua); got != tt.want {
				t.Fatalf("ParseClientInfo() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestDecodeClientInfo(t *testing.T) {
	info := DecodeClientInfo([]byte(`{"type":"web","os":"Windows","browser":"Chrome"}`))
	if info == nil || info.Type != model.ClientTypeWeb ||
		info.OS != "Windows" || info.Browser != "Chrome" {
		t.Fatalf("decoded info = %+v", info)
	}
	if got := DecodeClientInfo(nil); got != nil {
		t.Fatalf("empty info = %+v, want nil", got)
	}
	if got := DecodeClientInfo([]byte(`{"type":"web"`)); got != nil {
		t.Fatalf("malformed info = %+v, want nil", got)
	}
}

func TestNormalizeClientInfo(t *testing.T) {
	if got := NormalizeClientInfo(ClientInfo{
		Type:    model.ClientTypeCLI,
		Version: "1.4.1",
		OS:      "Windows",
		Browser: "Chrome",
	}); got != (ClientInfo{Type: model.ClientTypeCLI, Version: "1.4.1"}) {
		t.Fatalf("CLI normalization = %+v", got)
	}

	if got := NormalizeClientInfo(ClientInfo{
		Type:    model.ClientTypeWeb,
		Version: "1.4.1",
		OS:      "Windows",
		Browser: "Chrome",
	}); got != (ClientInfo{Type: model.ClientTypeWeb, OS: "Windows", Browser: "Chrome"}) {
		t.Fatalf("Web normalization = %+v", got)
	}
}
