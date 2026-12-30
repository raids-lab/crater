package cmd

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/raids-lab/crater/cli/internal/api"
)

func TestBrowserLogin(t *testing.T) {
	secret := strings.Repeat("f", 64)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case api.DeviceStartPath:
			fmt.Fprintf(w, `{"code":0,"data":{"userCode":"ABCD-2345","deviceCode":"%s","expiresIn":300}}`, secret)
		case api.DevicePollPath:
			fmt.Fprint(w, `{"code":0,"data":{"user":{"name":"remote"},"accessToken":"access","refreshToken":"refresh"}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer fixture.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	var output bytes.Buffer
	login, err := browserLogin(ctx, &output, fixture.URL)
	if err != nil || login.User.Name != "remote" {
		t.Fatalf("browser login failed: %v", err)
	}
	prompt := output.String()
	for _, v := range []string{"\n" + fixture.URL + "/auth/device?code=ABCD-2345\n", "█"} {
		if !strings.Contains(prompt, v) {
			t.Errorf("missing prompt component %q", v)
		}
	}
	if strings.Count(prompt, "ABCD-2345") != 2 {
		t.Error("expected the code in the link and separately for confirmation")
	}
	if strings.Contains(prompt, secret) || strings.Contains(prompt, "refresh") {
		t.Error("secret displayed in prompt")
	}
}

func TestBrowserLoginFlags(t *testing.T) {
	input := loginInput{platformURL: "https://test.example.org", mode: authModeBrowser}
	if issues := collectLoginUsageIssues(input, true); len(issues) != 0 {
		t.Fatal(issues)
	}
	input.password = "not-accepted"
	if len(collectLoginUsageIssues(input, false)) == 0 {
		t.Error("browser mode accepted a password")
	}
	for _, invalid := range []string{"http://example.org", "https://name:pass@example.org", "https://test.example.org/api", "https://example.org?a=b"} {
		if validDevicePlatform(invalid) {
			t.Error(invalid)
		}
	}
}
