package utils

import (
	"strings"
	"testing"
)

func TestSplitImageLink(t *testing.T) {
	const base = "harbor.example:443/user-alice/team/image"
	digest := "sha256:" + strings.Repeat("a", 64)
	for _, tc := range []struct {
		name      string
		suffix    string
		reference string
	}{
		{name: "tag", suffix: ":v1", reference: "v1"},
		{name: "digest", suffix: "@" + digest, reference: digest},
		{name: "invalid digest", suffix: "@sha256:short"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host, project, repository, reference, err := SplitImageLink(base + tc.suffix)
			if tc.reference == "" {
				if err == nil {
					t.Fatal("expected an invalid image reference error")
				}
				return
			}
			if err != nil || host != "harbor.example:443" || project != "user-alice" ||
				repository != "team/image" || reference != tc.reference {
				t.Fatalf("unexpected image reference parts: %q, %q, %q, %q (%v)", host, project, repository, reference, err)
			}
		})
	}
}
