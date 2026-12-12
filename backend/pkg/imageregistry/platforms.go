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
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"strings"
	"time"

	"github.com/google/go-containerregistry/pkg/name"
	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
	"github.com/google/go-containerregistry/pkg/v1/types"

	"github.com/raids-lab/crater/pkg/config"
)

var (
	ErrInvalidImageReference = errors.New("invalid or disallowed image registry reference")
	ErrRegistryUnauthorized  = errors.New("registry pull authorization required")
	ErrRegistryUnavailable   = errors.New("image registry unavailable")
	ErrImageNotFound         = errors.New("image reference not found")
	ErrNoSupportedPlatforms  = errors.New("image has no supported Linux platform")
	ErrAmbiguousPlatforms    = errors.New("cannot establish image platforms from registry metadata")
)

// ResolvedImage refers to the same bytes whose platform metadata was checked.
type ResolvedImage struct {
	ImageLink string
	Archs     []string
}

const (
	maxManifestVisits    = 64
	maxIndexDepth        = 4
	maxMetadataBytes     = 4 << 20
	maxMetadataRequests  = 96
	unknownPlatformValue = "unknown"
	resolveTimeout       = 15 * time.Second
)

// ResolvePlatforms reads only manifests and image configs. Pulls are anonymous,
// including for the configured Harbor: its management credentials are not a
// delegation of a user's pull permissions.
func ResolvePlatforms(ctx context.Context, image string) (ResolvedImage, error) {
	ref, err := name.ParseReference(image)
	if err != nil || strings.TrimSpace(image) != image || strings.HasSuffix(image, ":") {
		return ResolvedImage{}, ErrInvalidImageReference
	}
	// The SDK's weak validation permits short Docker Hub names, but also
	// permits path components a registry or reverse proxy could normalize.
	for _, component := range strings.Split(ref.Context().RepositoryStr(), "/") {
		if component == "" || component == "." || component == ".." {
			return ResolvedImage{}, ErrInvalidImageReference
		}
	}
	trustedRegistry := ""
	registry := config.GetConfig().Registry
	if registry.Enable && strings.EqualFold(registry.Harbor.Server, ref.Context().RegistryStr()) {
		trustedRegistry = ref.Context().RegistryStr()
	}
	return resolveReference(ctx, ref, newMetadataTransport(ref.Context().RegistryStr(), trustedRegistry))
}

type imageInspection struct {
	puller     *remote.Puller
	repository name.Repository
	manifests  map[v1.Hash]*remote.Descriptor
	configs    map[v1.Hash]imageConfig
	leaves     map[platformSet]v1.Hash
	uncertain  platformSet
	visits     int
}

type imageConfig struct {
	v1.Platform
	RootFS *v1.RootFS `json:"rootfs"`
	size   int64
}

// These are the two platform labels Crater can enforce on Linux nodes.
type platformSet uint8

const (
	amd64 platformSet = 1 << iota
	arm64
	allPlatforms = amd64 | arm64
)

func resolveReference(ctx context.Context, ref name.Reference, rt http.RoundTripper) (ResolvedImage, error) {
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()
	puller, err := remote.NewPuller(remote.WithTransport(rt), remote.WithRetryPredicate(func(error) bool { return false }))
	if err != nil {
		return ResolvedImage{}, err
	}
	root, err := puller.Get(ctx, ref)
	if err != nil {
		return ResolvedImage{}, classifyReadError(ctx, err, true)
	}
	s := imageInspection{
		puller: puller, repository: ref.Context(),
		manifests: map[v1.Hash]*remote.Descriptor{root.Digest: root},
		configs:   make(map[v1.Hash]imageConfig), leaves: make(map[platformSet]v1.Hash),
	}
	if err := s.inspect(ctx, root, nil, 0, 0); err != nil {
		return ResolvedImage{}, err
	}
	var archs []string
	if _, ok := s.leaves[amd64]; ok && s.uncertain&amd64 == 0 {
		archs = append(archs, "linux/amd64")
	}
	if _, ok := s.leaves[arm64]; ok && s.uncertain&arm64 == 0 {
		archs = append(archs, "linux/arm64")
	}
	if len(archs) == 0 {
		if s.uncertain != 0 {
			return ResolvedImage{}, ErrAmbiguousPlatforms
		}
		return ResolvedImage{}, ErrNoSupportedPlatforms
	}
	return ResolvedImage{ImageLink: ref.Context().Digest(root.Digest.String()).Name(), Archs: archs}, nil
}

// Root 404 answers whether the requested reference exists. Missing children,
// unverified digests or malformed metadata never authorize a legacy fallback.
func classifyReadError(ctx context.Context, err error, root bool) error {
	if errors.Is(ctx.Err(), context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, ErrInvalidImageReference) {
		return ErrInvalidImageReference
	}
	if errors.Is(err, ErrAmbiguousPlatforms) {
		return ErrAmbiguousPlatforms
	}
	if ctx.Err() != nil {
		return fmt.Errorf("%w: %w", ErrRegistryUnavailable, ctx.Err())
	}
	var response *transport.Error
	if errors.As(err, &response) {
		// Only denial of the root reference permits the legacy private-image fallback.
		switch response.StatusCode {
		case http.StatusUnauthorized, http.StatusForbidden:
			if root {
				return ErrRegistryUnauthorized
			}
		case http.StatusNotFound:
			if root {
				return ErrImageNotFound
			}
		case http.StatusTooManyRequests, http.StatusRequestTimeout:
			return ErrRegistryUnavailable
		default:
			if response.StatusCode >= http.StatusInternalServerError {
				return ErrRegistryUnavailable
			}
		}
	}
	if errors.Is(err, ErrRegistryUnavailable) {
		return ErrRegistryUnavailable
	}
	return ErrAmbiguousPlatforms
}

// Read both manifest shapes before asking the SDK for an image: asking for
// Image() on an index would select the backend host's platform.
type registryManifest struct {
	v1.Manifest
	Manifests []v1.Descriptor `json:"manifests"`
}

func (m *registryManifest) decode(doc *remote.Descriptor, edge *v1.Descriptor) error {
	if err := json.Unmarshal(doc.Manifest, m); err != nil || m.SchemaVersion != 2 {
		return ErrAmbiguousPlatforms
	}
	header, _, _ := mime.ParseMediaType(string(doc.MediaType))
	if m.MediaType == "" && header != "application/json" {
		m.MediaType = types.MediaType(header)
	}
	if m.MediaType == "" && edge != nil {
		m.MediaType = edge.MediaType
	}
	if (header != "" && header != "application/json" && header != string(m.MediaType)) ||
		(edge != nil && edge.MediaType != m.MediaType) {
		return ErrAmbiguousPlatforms
	}
	return nil
}

func (m *registryManifest) isArtifact(edge *v1.Descriptor) bool {
	if m.ArtifactType != "" || m.Subject != nil {
		return true
	}
	if edge == nil || edge.ArtifactType == "" {
		return false
	}
	// OCI descriptors can identify a runnable image by its config media type.
	return !m.MediaType.IsImage() || !m.Config.MediaType.IsConfig() || edge.ArtifactType != string(m.Config.MediaType)
}

func (s *imageInspection) inspect(ctx context.Context, doc *remote.Descriptor, edge *v1.Descriptor, scope platformSet, depth int) error {
	s.visits++
	if s.visits > maxManifestVisits || depth > maxIndexDepth {
		return ErrAmbiguousPlatforms
	}
	var manifest registryManifest
	if err := manifest.decode(doc, edge); err != nil {
		return err
	}
	if manifest.isArtifact(edge) {
		s.uncertain |= scope
		return nil
	}
	switch {
	case manifest.MediaType.IsIndex():
		return s.inspectIndex(ctx, &manifest, scope, depth)
	case manifest.MediaType.IsImage():
		return s.inspectImage(ctx, doc, &manifest, scope, depth)
	default:
		return ErrAmbiguousPlatforms
	}
}

func (s *imageInspection) inspectIndex(ctx context.Context, m *registryManifest, scope platformSet, depth int) error {
	if m.Manifests == nil || m.Layers != nil || len(m.Manifests) > maxManifestVisits {
		return ErrAmbiguousPlatforms
	}
	if depth > 0 {
		// Runtimes do not all traverse nested indexes the same way. A nested
		// route cannot establish support, and can shadow its parent's hint or
		// a child's platform on a runtime which traverses the index.
		s.uncertain |= scope
	}
	for i := range m.Manifests {
		if err := s.inspectChild(ctx, &m.Manifests[i], depth+1); err != nil {
			return err
		}
	}
	return nil
}

func (s *imageInspection) inspectImage(
	ctx context.Context, doc *remote.Descriptor, m *registryManifest, scope platformSet, depth int,
) error {
	if m.Manifests != nil || m.Layers == nil {
		return ErrAmbiguousPlatforms
	}
	if !m.Config.MediaType.IsConfig() {
		s.uncertain |= scope
		return nil
	}
	for i := range m.Layers {
		layer := &m.Layers[i]
		if layer.Digest.Hex == "" || layer.Size < 0 {
			return ErrAmbiguousPlatforms
		}
		if !layer.MediaType.IsLayer() {
			s.uncertain |= scope
			return nil
		}
	}
	platform, err := s.imagePlatform(ctx, doc, m.MediaType, &m.Config, len(m.Layers))
	if err != nil {
		return err
	}
	s.recordLeaf(&platform, doc.Digest, scope, depth)
	return nil
}

func (s *imageInspection) recordLeaf(platform *v1.Platform, digest v1.Hash, scope platformSet, depth int) {
	arch, baseline := platformMatch(platform)
	if !baseline || depth != 0 && arch != scope || depth > 1 {
		s.uncertain |= arch | scope
		return
	}
	if arch != 0 {
		if previous, found := s.leaves[arch]; found && previous != digest {
			s.uncertain |= arch
		}
		s.leaves[arch] = digest
	}
}

// An explicit native leaf outranks these standard 32-bit fallbacks in
// containerd. A fallback alone cannot establish support for a 64-bit node.
func is32BitFallback(p *v1.Platform) bool {
	if p == nil || p.OS != "linux" {
		return false
	}
	switch p.Architecture {
	case "386":
		return p.Variant == ""
	case "arm":
		return p.Variant == "v5" || p.Variant == "v6" || p.Variant == "v7"
	}
	return false
}

func skipDescriptor(edge *v1.Descriptor, depth int) bool {
	hint := edge.Platform
	if depth == 1 && edge.MediaType.IsImage() && is32BitFallback(hint) {
		return true
	}
	return hint != nil && hint.OS == unknownPlatformValue && hint.Architecture == unknownPlatformValue &&
		edge.Annotations["vnd.docker.reference.type"] == "attestation-manifest"
}

func (s *imageInspection) inspectChild(ctx context.Context, edge *v1.Descriptor, depth int) error {
	if skipDescriptor(edge, depth) {
		return nil
	}
	scope, baseline := platformMatch(edge.Platform)
	if !baseline || depth > 1 {
		s.uncertain |= scope
	}
	// Later leaves cannot restore a platform already ruled out by an ambiguous descriptor.
	if s.uncertain == allPlatforms {
		return ErrAmbiguousPlatforms
	}
	if !edge.MediaType.IsIndex() && scope == 0 {
		// A fully qualified, unrelated leaf cannot match a supported node.
		return nil
	}
	if !edge.MediaType.IsIndex() && !edge.MediaType.IsImage() {
		return ErrAmbiguousPlatforms
	}
	doc, err := s.childManifest(ctx, edge, depth)
	if err != nil {
		return err
	}
	return s.inspect(ctx, doc, edge, scope, depth)
}

func (s *imageInspection) childManifest(ctx context.Context, edge *v1.Descriptor, depth int) (*remote.Descriptor, error) {
	if edge.Size <= 0 || edge.Size > maxMetadataBytes || edge.Digest.Hex == "" || depth > maxIndexDepth {
		return nil, ErrAmbiguousPlatforms
	}
	doc := s.manifests[edge.Digest]
	if doc == nil {
		var err error
		doc, err = s.puller.Get(ctx, s.repository.Digest(edge.Digest.String()))
		if err != nil {
			return nil, classifyReadError(ctx, err, false)
		}
		s.manifests[edge.Digest] = doc
	}
	if int64(len(doc.Manifest)) != edge.Size {
		return nil, ErrAmbiguousPlatforms
	}
	return doc, nil
}

func (s *imageInspection) imagePlatform(
	ctx context.Context, doc *remote.Descriptor, kind types.MediaType, cfg *v1.Descriptor, layerCount int,
) (v1.Platform, error) {
	if cfg.Size <= 0 || cfg.Size > maxMetadataBytes || cfg.Digest.Hex == "" {
		return v1.Platform{}, ErrAmbiguousPlatforms
	}
	decoded, ok := s.configs[cfg.Digest]
	if !ok {
		// Missing or parameterized HTTP Content-Type need not hide a valid OCI
		// mediaType. We have already checked this is a single image manifest.
		imageDoc := *doc
		imageDoc.MediaType = kind
		image, err := imageDoc.Image()
		if err != nil {
			return v1.Platform{}, ErrAmbiguousPlatforms
		}
		raw, err := image.RawConfigFile()
		if err != nil {
			return v1.Platform{}, classifyReadError(ctx, err, false)
		}
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return v1.Platform{}, ErrAmbiguousPlatforms
		}
		decoded.size = int64(len(raw))
		s.configs[cfg.Digest] = decoded
	}
	if decoded.size != cfg.Size || decoded.RootFS == nil || decoded.RootFS.Type != "layers" ||
		decoded.RootFS.DiffIDs == nil || len(decoded.RootFS.DiffIDs) != layerCount {
		return v1.Platform{}, ErrAmbiguousPlatforms
	}
	return decoded.Platform, nil
}

// Return the nodes that may match the declaration and whether this is a
// baseline image for all such nodes. An absent or unknown platform can shadow
// any platform, whereas e.g. an amd64/v3 descriptor only affects amd64.
func platformMatch(p *v1.Platform) (platformSet, bool) {
	if p == nil || p.OS == "" || p.Architecture == "" || p.OS == unknownPlatformValue || p.Architecture == unknownPlatformValue {
		return allPlatforms, false
	}
	if !strings.EqualFold(p.OS, "linux") {
		return 0, true
	}
	return linuxArchitecture(p)
}

func linuxArchitecture(p *v1.Platform) (platformSet, bool) {
	generic := p.OS == "linux" && p.OSVersion == "" && len(p.OSFeatures) == 0 && len(p.Features) == 0
	switch strings.ToLower(p.Architecture) {
	case "amd64":
		return amd64, generic && p.Architecture == "amd64" && (p.Variant == "" || p.Variant == "v1")
	case "arm64":
		return arm64, generic && p.Architecture == "arm64" && (p.Variant == "" || p.Variant == "v8")
	case "386", "i386", "x86", "x86_64", "x86-64":
		return amd64, false
	case "arm", "armhf", "armel", "aarch64":
		return arm64, false
	case "s390x", "riscv64", "ppc64le", "ppc64", "mips64", "mips64le", "loong64":
		return 0, true
	default:
		return allPlatforms, false
	}
}
