package reconciler

import (
	"fmt"
	"strings"
	"testing"
)

func TestBuildKitPublishedDigestRequiresAnExactCompletedPush(t *testing.T) {
	t.Parallel()
	image := "harbor.example:443/user-alice/team/demo:v1"
	digest := "sha256:" + strings.Repeat("a", 64)
	movedDigest := "sha256:" + strings.Repeat("b", 64)
	line := fmt.Sprintf("#8 pushing manifest for %s@%s", image, digest)
	completed := line + " 0.2s done"
	for _, tc := range []struct{ name, logs, expected string }{
		{"completed exporter status", line + "\n" + completed + "\n#8 DONE 4.2s", digest},
		{"instant exporter status", line + " done\r\n", digest},
		{"unfinished push", line, ""},
		{"another tag", strings.ReplaceAll(completed, ":v1", ":v2"), ""},
		{"command output prefixed by elapsed time", strings.ReplaceAll(completed, "#8 ", "#8 0.423 "), ""},
		{"multiple targets for one tag", completed + "\n" + strings.ReplaceAll(completed, digest, movedDigest), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := buildKitPublishedDigest(tc.logs, image); got != tc.expected {
				t.Fatalf("digest = %q, want %q", got, tc.expected)
			}
		})
	}
}
