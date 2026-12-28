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

package imageregistry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/raids-lab/crater/pkg/config"
)

// Apply the address check to the actual socket destination, after DNS
// resolution. This covers registry requests, token realms and blob redirects.
var specialIPv4 = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"), netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"), netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"), netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"), netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
}

var (
	globalIPv6  = netip.MustParsePrefix("2000::/3")
	specialIPv6 = []netip.Prefix{
		netip.MustParsePrefix("2001::/23"), netip.MustParsePrefix("2001:db8::/32"),
		netip.MustParsePrefix("2002::/16"), netip.MustParsePrefix("3fff::/20"),
	}
	publicRegistryTransport   = registryHTTPTransport(publicRegistryAddress)
	harborRegistryTransport   = registryHTTPTransport(nil)
	internalRegistryTransport = registryHTTPTransport(internalRegistryAddress)
)

func publicRegistryAddress(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.Zone() != "" {
		return false
	}
	reserved := specialIPv4
	if ip.Is6() {
		if !globalIPv6.Contains(ip) {
			return false
		}
		reserved = specialIPv6
	}
	for _, prefix := range reserved {
		if prefix.Contains(ip) {
			return false
		}
	}
	return true
}

func internalRegistryAddress(ip netip.Addr) bool {
	return publicRegistryAddress(ip) || (ip.Zone() == "" && ip.Unmap().IsPrivate())
}

func registryHTTPTransport(allowed func(netip.Addr) bool) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	// A user-controlled destination must not be resolved by an unchecked
	// forwarding proxy. Harbor can itself be the configured image proxy.
	t.Proxy = nil
	t.MaxResponseHeaderBytes = 64 << 10
	dialer := &net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}
	if allowed != nil {
		dialer.ControlContext = func(_ context.Context, _, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			ip, parseErr := netip.ParseAddr(host)
			if err != nil || parseErr != nil || !allowed(ip) {
				return ErrInvalidImageReference
			}
			return nil
		}
	}
	t.DialContext = dialer.DialContext
	return t
}

type metadataTransport struct {
	registry          string
	registryTransport *http.Transport
	requests          atomic.Int32
	bytes             atomic.Int64
}

func newMetadataTransport(registry string, cfg *config.Config) *metadataTransport {
	t := &metadataTransport{registry: registry, registryTransport: publicRegistryTransport}
	if cfg.Registry.Enable && strings.EqualFold(registry, cfg.Registry.Harbor.Server) {
		t.registryTransport = harborRegistryTransport
		return t
	}
	for _, host := range cfg.Registry.InternalRegistries {
		if strings.EqualFold(registry, host) {
			t.registryTransport = internalRegistryTransport
			break
		}
	}
	return t
}

func (t *metadataTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Scheme != "https" || r.URL.User != nil || r.URL.Hostname() == "" {
		return nil, ErrInvalidImageReference
	}
	if t.requests.Add(1) > maxMetadataRequests {
		return nil, ErrAmbiguousPlatforms
	}
	base := publicRegistryTransport
	// A redirect or token realm cannot borrow another registry's exception.
	if strings.EqualFold(r.URL.Host, t.registry) {
		base = t.registryTransport
	} else if r.Header.Get("Authorization") != "" {
		r = r.Clone(r.Context())
		r.Header.Del("Authorization")
	}
	resp, err := base.RoundTrip(r)
	if err != nil {
		if errors.Is(err, ErrInvalidImageReference) {
			return nil, ErrInvalidImageReference
		}
		return nil, fmt.Errorf("%w: %w", ErrRegistryUnavailable, err)
	}
	if resp.ContentLength > maxMetadataBytes {
		resp.Body.Close()
		return nil, ErrAmbiguousPlatforms
	}
	resp.Body = &metadataBody{ReadCloser: resp.Body, transport: t}
	return resp, nil
}

type metadataBody struct {
	io.ReadCloser
	transport *metadataTransport
	size      int
}

func (b *metadataBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	b.size += n
	total := b.transport.bytes.Add(int64(n))
	if b.size > maxMetadataBytes || total > 24<<20 {
		return 0, ErrAmbiguousPlatforms
	}
	return n, err
}
