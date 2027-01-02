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
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/types"

	"github.com/raids-lab/crater/pkg/config"
)

type metadataFixture struct {
	bodies   map[string][]byte
	kinds    map[string]types.MediaType
	reads    map[string]int
	status   int
	failPath string
}

func newFixture() *metadataFixture {
	return &metadataFixture{bodies: map[string][]byte{}, kinds: map[string]types.MediaType{}, reads: map[string]int{}}
}

func (f *metadataFixture) put(t *testing.T, endpoint string, kind types.MediaType, data any) v1.Descriptor {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	digest, size, err := v1.SHA256(bytes.NewReader(raw))
	if err != nil {
		t.Fatal(err)
	}
	path := "/v2/demo/image/" + endpoint + "/" + digest.String()
	f.bodies[path], f.kinds[path] = raw, kind
	return v1.Descriptor{Digest: digest, Size: size, MediaType: kind}
}

func (f *metadataFixture) image(t *testing.T, arch string, kind types.MediaType) v1.Descriptor {
	t.Helper()
	configType := types.OCIConfigJSON
	if kind == types.DockerManifestSchema2 {
		configType = types.DockerConfigJSON
	}
	cfg := f.put(t, "blobs", configType, v1.ConfigFile{
		Architecture: arch, OS: "linux", RootFS: v1.RootFS{Type: "layers", DiffIDs: []v1.Hash{}},
	})
	return f.put(t, "manifests", kind, v1.Manifest{SchemaVersion: 2, MediaType: kind, Config: cfg, Layers: []v1.Descriptor{}})
}

func (f *metadataFixture) index(t *testing.T, children ...v1.Descriptor) v1.Descriptor {
	t.Helper()
	return f.put(t, "manifests", types.OCIImageIndex, v1.IndexManifest{SchemaVersion: 2, MediaType: types.OCIImageIndex, Manifests: children})
}

func (f *metadataFixture) tag(digest v1.Hash) {
	const prefix = "/v2/demo/image/manifests/"
	source := prefix + digest.String()
	f.bodies[prefix+"latest"], f.kinds[prefix+"latest"] = f.bodies[source], f.kinds[source]
}

func (f *metadataFixture) RoundTrip(req *http.Request) (*http.Response, error) {
	path := req.URL.Path
	f.reads[req.Method+" "+path]++
	raw, ok := f.bodies[path]
	status := http.StatusOK
	if path == "/v2/" {
		raw = []byte("{}")
	} else if f.status != 0 && (f.failPath == "" || strings.Contains(path, f.failPath)) {
		status = f.status
	} else if !ok {
		status = http.StatusNotFound
	}
	h := http.Header{}
	h.Set("Content-Type", string(f.kinds[path]))
	return &http.Response{StatusCode: status, ContentLength: int64(len(raw)), Body: io.NopCloser(bytes.NewReader(raw)), Header: h, Request: req}, nil
}

func (f *metadataFixture) resolve(t *testing.T, tag string) (ResolvedImage, error) {
	t.Helper()
	ref, err := name.ParseReference("example.test/demo/image" + tag)
	if err != nil {
		t.Fatal(err)
	}
	return resolveReference(context.Background(), ref, f)
}

func TestResolvePlatformIndex(t *testing.T) {
	f := newFixture()
	amd := f.image(t, "amd64", types.DockerManifestSchema2)
	arm := f.image(t, "arm64", types.OCIManifestSchema1)
	amd.Platform = &v1.Platform{OS: "linux", Architecture: "amd64"}
	arm.Platform = &v1.Platform{OS: "linux", Architecture: "arm64", Variant: "v8"}
	amd.ArtifactType = string(types.DockerConfigJSON)
	arm.ArtifactType = string(types.OCIConfigJSON)
	attestation := f.image(t, "unknown", types.OCIManifestSchema1)
	attestation.Platform = &v1.Platform{OS: "unknown", Architecture: "unknown"}
	attestation.Annotations = map[string]string{"vnd.docker.reference.type": "attestation-manifest"}
	root := f.index(t, arm, attestation, amd, arm)
	f.tag(root.Digest)
	resolved, err := f.resolve(t, ":latest")
	if err != nil || resolved.ImageLink != "example.test/demo/image@"+root.Digest.String() ||
		!reflect.DeepEqual(resolved.Archs, []string{"linux/amd64", "linux/arm64"}) {
		t.Fatalf("resolved %+v, error %v", resolved, err)
	}
	// One ping, one tagged index, two child manifests and two configs.
	// Duplicate descriptors, attestations and layers require no requests.
	if len(f.reads) != 6 {
		t.Fatalf("unexpected metadata requests: %v", f.reads)
	}
	for path, count := range f.reads {
		if !strings.HasPrefix(path, "GET ") || count != 1 {
			t.Fatalf("unexpected request %s count %d", path, count)
		}
	}
}

func TestResolvePlatformChoices(t *testing.T) {
	tests := []struct {
		name  string
		build func(*testing.T, *metadataFixture) (root, expected v1.Descriptor)
		err   error
	}{
		{"single Docker manifest", func(t *testing.T, f *metadataFixture) (v1.Descriptor, v1.Descriptor) {
			d := f.image(t, "amd64", types.DockerManifestSchema2)
			return d, d
		}, nil},
		{"unqualified nested selection cannot certify root", func(t *testing.T, f *metadataFixture) (v1.Descriptor, v1.Descriptor) {
			leaf := f.image(t, "amd64", types.OCIManifestSchema1)
			return f.index(t, f.index(t, leaf)), v1.Descriptor{}
		}, ErrAmbiguousPlatforms},
		{"two unqualified leaves", func(t *testing.T, f *metadataFixture) (v1.Descriptor, v1.Descriptor) {
			return f.index(t, f.image(t, "amd64", types.OCIManifestSchema1), f.image(t, "arm64", types.OCIManifestSchema1)), v1.Descriptor{}
		}, ErrAmbiguousPlatforms},
		{"descriptor disagrees with config", func(t *testing.T, f *metadataFixture) (v1.Descriptor, v1.Descriptor) {
			leaf := f.image(t, "arm64", types.OCIManifestSchema1)
			leaf.Platform = &v1.Platform{OS: "linux", Architecture: "amd64"}
			return f.index(t, leaf), v1.Descriptor{}
		}, ErrAmbiguousPlatforms},
		{"CPU variant exceeds node label", func(t *testing.T, f *metadataFixture) (v1.Descriptor, v1.Descriptor) {
			leaf := f.image(t, "amd64", types.OCIManifestSchema1)
			leaf.Platform = &v1.Platform{OS: "linux", Architecture: "amd64", Variant: "v3"}
			return f.index(t, leaf), v1.Descriptor{}
		}, ErrAmbiguousPlatforms},
		{"unsupported Linux architecture", func(t *testing.T, f *metadataFixture) (v1.Descriptor, v1.Descriptor) {
			return f.image(t, "s390x", types.OCIManifestSchema1), v1.Descriptor{}
		}, ErrNoSupportedPlatforms},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := newFixture()
			root, expected := tt.build(t, f)
			f.tag(root.Digest)
			r, err := f.resolve(t, ":latest")
			if !errors.Is(err, tt.err) {
				t.Fatalf("got %v, want %v", err, tt.err)
			}
			if tt.err != nil {
				return
			}
			if r.ImageLink != "example.test/demo/image@"+expected.Digest.String() || !reflect.DeepEqual(r.Archs, []string{"linux/amd64"}) {
				t.Fatalf("unexpected result %+v", r)
			}
			r, err = f.resolve(t, "@"+root.Digest.String())
			if err != nil || !strings.HasSuffix(r.ImageLink, root.Digest.String()) {
				t.Fatalf("explicit digest: %+v, %v", r, err)
			}
		})
	}
}

func TestIndexDescriptorArtifactTypeMismatch(t *testing.T) {
	for _, artifactType := range []string{string(types.OCIConfigJSON), "application/vnd.in-toto+json"} {
		f := newFixture()
		leaf := f.image(t, "amd64", types.DockerManifestSchema2)
		leaf.Platform = &v1.Platform{OS: "linux", Architecture: "amd64"}
		leaf.ArtifactType = artifactType
		f.tag(f.index(t, leaf).Digest)
		if _, err := f.resolve(t, ":latest"); !errors.Is(err, ErrAmbiguousPlatforms) {
			t.Errorf("descriptor artifactType %q: got %v", artifactType, err)
		}
	}
}

func TestNativeLeavesOutrank32BitFallbacks(t *testing.T) {
	f := newFixture()
	amd := f.image(t, "amd64", types.OCIManifestSchema1)
	amd.Platform = &v1.Platform{OS: "linux", Architecture: "amd64"}
	arm := f.image(t, "arm64", types.OCIManifestSchema1)
	arm.Platform = &v1.Platform{OS: "linux", Architecture: "arm64", Variant: "v8"}
	i386 := f.image(t, "386", types.OCIManifestSchema1)
	i386.Platform = &v1.Platform{OS: "linux", Architecture: "386"}
	armv7 := f.image(t, "arm", types.OCIManifestSchema1)
	armv7.Platform = &v1.Platform{OS: "linux", Architecture: "arm", Variant: "v7"}
	for _, children := range [][]v1.Descriptor{{i386, armv7, amd, arm}, {arm, amd, armv7, i386}} {
		root := f.index(t, children...)
		f.tag(root.Digest)
		got, err := f.resolve(t, ":latest")
		if err != nil || !strings.HasSuffix(got.ImageLink, "@"+root.Digest.String()) ||
			!reflect.DeepEqual(got.Archs, []string{"linux/amd64", "linux/arm64"}) {
			t.Fatalf("native leaves: %+v, %v", got, err)
		}
	}
	f.tag(f.index(t, i386, armv7).Digest)
	if _, err := f.resolve(t, ":latest"); !errors.Is(err, ErrNoSupportedPlatforms) {
		t.Fatalf("32-bit fallbacks alone: %v", err)
	}
}

func TestRegistryReadErrors(t *testing.T) {
	for status, want := range map[int]error{401: ErrRegistryUnauthorized, 403: ErrRegistryUnauthorized, 404: ErrImageNotFound, 429: ErrRegistryUnavailable, 503: ErrRegistryUnavailable} {
		f := newFixture()
		f.status = status
		if _, err := f.resolve(t, ":latest"); !errors.Is(err, want) {
			t.Errorf("status %d: got %v, want %v", status, err, want)
		}
	}
}

func TestPartialInspectionCannotFallBack(t *testing.T) {
	for status, want := range map[int]error{
		401: ErrAmbiguousPlatforms, 403: ErrAmbiguousPlatforms, 404: ErrAmbiguousPlatforms,
		408: ErrRegistryUnavailable, 429: ErrRegistryUnavailable, 503: ErrRegistryUnavailable,
	} {
		for _, path := range []string{"/blobs/", "/manifests/sha256:"} {
			f := newFixture()
			leaf := f.image(t, "amd64", types.OCIManifestSchema1)
			leaf.Platform = &v1.Platform{OS: "linux", Architecture: "amd64"}
			f.tag(f.index(t, leaf).Digest)
			f.status, f.failPath = status, path
			if _, err := f.resolve(t, ":latest"); !errors.Is(err, want) {
				t.Errorf("partial read %s status %d: got %v, want %v", path, status, err, want)
			}
		}
	}
}

func TestUnqualifiedDescriptorStopsInspection(t *testing.T) {
	f := newFixture()
	leaf := f.image(t, "amd64", types.OCIManifestSchema1)
	f.tag(f.index(t, leaf).Digest)
	if _, err := f.resolve(t, ":latest"); !errors.Is(err, ErrAmbiguousPlatforms) {
		t.Fatal(err)
	}
	// Only the registry ping and root index are needed once both platforms are ruled out.
	if len(f.reads) != 2 {
		t.Fatalf("unnecessary metadata requests: %v", f.reads)
	}
}

func TestIndependentIndexBranches(t *testing.T) {
	for _, reverse := range []bool{false, true} {
		f := newFixture()
		amd := f.image(t, "amd64", types.OCIManifestSchema1)
		amd.Platform = &v1.Platform{OS: "linux", Architecture: "amd64", Variant: "v3"}
		arm := f.image(t, "arm64", types.OCIManifestSchema1)
		arm.Platform = &v1.Platform{OS: "linux", Architecture: "arm64", Variant: "v8"}
		genericAMD := amd
		genericAMD.Platform = &v1.Platform{OS: "linux", Architecture: "amd64"}
		edges := []v1.Descriptor{genericAMD, amd, arm}
		if reverse {
			edges[0], edges[1] = edges[1], edges[0]
		}
		root := f.index(t, edges...)
		f.tag(root.Digest)
		for _, ref := range []string{":latest", "@" + root.Digest.String()} {
			got, err := f.resolve(t, ref)
			if err != nil || !reflect.DeepEqual(got.Archs, []string{"linux/arm64"}) || !strings.HasSuffix(got.ImageLink, "@"+root.Digest.String()) {
				t.Fatalf("order %t, ref %s: %+v, %v", reverse, ref, got, err)
			}
		}
	}
}

func TestRegistryAddressPolicy(t *testing.T) {
	for addr, allowed := range map[string]bool{
		"8.8.8.8": true, "2606:4700:4700::1111": true, "127.0.0.1": false, "10.0.0.1": false,
		"169.254.2.3": false, "100.64.0.1": false, "fc00::1": false, "::ffff:192.168.1.1": false, "2002:abcd::1": false,
	} {
		if got := publicRegistryAddress(netip.MustParseAddr(addr)); got != allowed {
			t.Errorf("%s allowed %v, want %v", addr, got, allowed)
		}
	}
}

func TestInvalidRegistryReferences(t *testing.T) {
	for _, input := range []string{"", " image", "example.test/demo:", "example.test/a/../b:tag", "example.test/a//b:tag"} {
		if _, err := ResolvePlatforms(context.Background(), input); !errors.Is(err, ErrInvalidImageReference) {
			t.Errorf("%q: %v", input, err)
		}
	}
}

func TestConflictingManifestsForSameArchitecture(t *testing.T) {
	f := newFixture()
	one := f.image(t, "amd64", types.DockerManifestSchema2)
	two := f.image(t, "amd64", types.OCIManifestSchema1)
	one.Platform = &v1.Platform{OS: "linux", Architecture: "amd64"}
	two.Platform = one.Platform
	f.tag(f.index(t, one, two).Digest)
	if _, err := f.resolve(t, ":latest"); !errors.Is(err, ErrAmbiguousPlatforms) {
		t.Fatalf("two distinct amd64 identities: %v", err)
	}
}

func TestManifestDigestIntegrity(t *testing.T) {
	f := newFixture()
	image := f.image(t, "amd64", types.OCIManifestSchema1)
	path := "/v2/demo/image/manifests/" + image.Digest.String()
	f.bodies[path] = append(f.bodies[path], ' ')
	if _, err := f.resolve(t, "@"+image.Digest.String()); !errors.Is(err, ErrAmbiguousPlatforms) {
		t.Fatalf("digest mismatch: %v", err)
	}
}

func TestImageLayerIsNotDownloaded(t *testing.T) {
	f := newFixture()
	layerHash, size, err := v1.SHA256(strings.NewReader("fixture layer"))
	if err != nil {
		t.Fatal(err)
	}
	descriptor := f.put(t, "blobs", types.OCIConfigJSON, v1.ConfigFile{
		OS: "linux", Architecture: "amd64", RootFS: v1.RootFS{Type: "layers", DiffIDs: []v1.Hash{layerHash}},
	})
	image := f.put(t, "manifests", types.OCIManifestSchema1, v1.Manifest{
		SchemaVersion: 2, MediaType: types.OCIManifestSchema1, Config: descriptor,
		Layers: []v1.Descriptor{{MediaType: types.OCIUncompressedLayer, Digest: layerHash, Size: size}},
	})
	f.tag(image.Digest)
	if _, err := f.resolve(t, ":latest"); err != nil {
		t.Fatal(err)
	}
	if len(f.reads) != 3 || f.reads["GET /v2/demo/image/blobs/"+layerHash.String()] != 0 {
		t.Fatalf("wanted only ping, manifest and config; got %v", f.reads)
	}
	for _, layer := range []map[string]any{
		{"mediaType": types.OCIUncompressedLayer, "size": size},
		{"mediaType": types.OCIUncompressedLayer, "digest": layerHash, "size": -1},
	} {
		invalid := f.put(t, "manifests", types.OCIManifestSchema1, map[string]any{
			"schemaVersion": 2, "mediaType": types.OCIManifestSchema1, "config": descriptor, "layers": []map[string]any{layer},
		})
		f.tag(invalid.Digest)
		if _, err := f.resolve(t, ":latest"); !errors.Is(err, ErrAmbiguousPlatforms) {
			t.Errorf("invalid layer descriptor %v: %v", layer, err)
		}
	}
}

func TestNestedConflictingHints(t *testing.T) {
	f := newFixture()
	amd := f.image(t, "amd64", types.OCIManifestSchema1)
	arm := f.image(t, "arm64", types.OCIManifestSchema1)
	amd.Platform = &v1.Platform{OS: "linux", Architecture: "amd64"}
	arm.Platform = &v1.Platform{OS: "linux", Architecture: "arm64"}
	nested := f.index(t, amd)
	nested.Platform = arm.Platform
	f.tag(f.index(t, nested, arm).Digest)
	if _, err := f.resolve(t, ":latest"); !errors.Is(err, ErrAmbiguousPlatforms) {
		t.Fatalf("nested parent arm64/child amd64 plus healthy ARM: %v", err)
	}
}

func TestInternalRegistryPolicy(t *testing.T) {
	cfg := &config.Config{}
	cfg.Registry.Harbor.Server = "harbor.lab"
	cfg.Registry.InternalRegistries = []string{"one.lab", "two.lab:5000"}
	for host, want := range map[string]*http.Transport{
		"one.lab": internalRegistryTransport, "TWO.lab:5000": internalRegistryTransport,
		"one.lab:443": publicRegistryTransport, "two.lab": publicRegistryTransport,
		"two.lab:5001": publicRegistryTransport, "sub.one.lab": publicRegistryTransport,
		"one.lab.example": publicRegistryTransport, "harbor.lab": publicRegistryTransport,
	} {
		if newMetadataTransport(host, cfg).registryTransport != want {
			t.Errorf("unexpected policy for %s", host)
		}
	}
	cfg.Registry.Enable = true
	if newMetadataTransport("harbor.lab", cfg).registryTransport != harborRegistryTransport ||
		newMetadataTransport("one.lab", cfg).registryTransport != internalRegistryTransport {
		t.Fatal("enabled Harbor should coexist with additional registries")
	}
	for addr, want := range map[string]bool{
		"10.1.2.3": true, "172.16.1.1": true, "::ffff:192.168.0.1": true, "fd00::1": true,
		"127.0.0.1": false, "::1": false, "169.254.169.254": false, "fe80::1": false, "0.0.0.0": false,
	} {
		if internalRegistryAddress(netip.MustParseAddr(addr)) != want {
			t.Errorf("unexpected internal registry policy for %s", addr)
		}
	}
}

func TestInternalRegistryHTTPS(t *testing.T) {
	f := newFixture()
	f.tag(f.image(t, "arm64", types.OCIManifestSchema1).Digest)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp, _ := f.RoundTrip(r)
		defer resp.Body.Close()
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer srv.Close()
	host := srv.Listener.Addr().String()
	cfg := &config.Config{}
	cfg.Registry.InternalRegistries = []string{host, "other.lab"}
	// A token endpoint or redirect cannot use another registry's exception.
	for _, target := range []string{srv.URL, "http://other.lab"} {
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, target, http.NoBody)
		if err != nil {
			t.Fatal(err)
		}
		if resp, err := newMetadataTransport("other.lab", cfg).RoundTrip(req); !errors.Is(err, ErrInvalidImageReference) {
			if resp != nil {
				resp.Body.Close()
			}
			t.Fatalf("unexpected result for %s: %v", target, err)
		}
	}
	ref, err := name.ParseReference(host + "/demo/image:latest")
	if err != nil {
		t.Fatal(err)
	}
	rt := newMetadataTransport(host, cfg)
	if rt.registryTransport != internalRegistryTransport {
		t.Fatal("registry not selected")
	}
	// Trust only the test server certificate and allow its loopback socket in this fixture.
	rt.registryTransport = srv.Client().Transport.(*http.Transport)
	got, err := resolveReference(t.Context(), ref, rt)
	if err != nil || !reflect.DeepEqual(got.Archs, []string{"linux/arm64"}) {
		t.Fatalf("resolved %+v, error %v", got, err)
	}
}
