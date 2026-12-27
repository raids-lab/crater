package cmd

import (
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/mattn/go-isatty"
	qrcode "github.com/skip2/go-qrcode"

	"github.com/raids-lab/crater/cli/internal/api"
	"github.com/raids-lab/crater/cli/internal/i18n"
)

func validDevicePlatform(platform string) bool {
	u, err := url.Parse(platform)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(platform, "?#") || strings.Trim(u.Path, "/") != "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost")
}

func printDevicePrompt(w io.Writer, platform, userCode string) {
	page := strings.TrimRight(platform, "/") + "/auth/device?code=" + url.QueryEscape(userCode)
	fmt.Fprintln(w, i18n.T("device_prompt", page, userCode))
	if qr, err := qrcode.New(page, qrcode.Medium); err == nil {
		blocks := qr.ToSmallString(false)
		// Keep the quiet zone white even on terminals with light backgrounds.
		if f, ok := w.(*os.File); ok && isatty.IsTerminal(f.Fd()) && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb" {
			for line := range strings.Lines(blocks) {
				fmt.Fprintf(w, "\x1b[97;40m%s\x1b[0m\n", strings.TrimSuffix(line, "\n"))
			}
			return
		}
		fmt.Fprint(w, blocks)
	}
}

func browserLogin(ctx context.Context, w io.Writer, platform string) (*api.LoginResp, error) {
	client := api.NewClient(platform)
	challenge, err := client.StartDeviceLogin(ctx)
	if err != nil {
		return nil, err
	}
	printDevicePrompt(w, platform, challenge.UserCode)
	ctx, cancel := context.WithTimeout(ctx, time.Duration(min(challenge.ExpiresIn, 300))*time.Second)
	defer cancel()
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, &api.NetworkError{Cause: ctx.Err()}
		case <-ticker.C:
			login, err := client.PollDeviceLogin(ctx, challenge.DeviceCode)
			if err != nil || login != nil {
				return login, err
			}
		}
	}
}
