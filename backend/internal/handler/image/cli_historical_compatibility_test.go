//go:build cli_compatibility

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

package image

import (
	"bytes"
	"fmt"
	"os"
	"slices"
	"testing"

	"github.com/raids-lab/crater/dao/model"
)

// TestOlderCLIDiagnosticsAgainstCurrentBackend checks the explicit version
// diagnostic for historical CLI binaries below the current backend minimum.
func TestOlderCLIDiagnosticsAgainstCurrentBackend(t *testing.T) {
	fixture := newReleasedCLIFixture(t)
	t.Cleanup(fixture.server.Close)
	for _, tc := range []struct {
		api    int
		binEnv string
	}{
		{api: 2, binEnv: "V2_CLI_BIN"},
		{api: 3, binEnv: "V3_CLI_BIN"},
	} {
		name := fmt.Sprintf("v%d", tc.api)
		t.Run(name, func(t *testing.T) {
			binary := releasedCompatibilityCLI{name, os.Getenv(tc.binEnv)}
			if binary.path == "" {
				t.Fatalf("%s must point to a binary from a historical repository revision", tc.binEnv)
			}
			fixture.traceMu.Lock()
			fixture.trace = nil
			fixture.traceMu.Unlock()

			assertReleasedCLIDiagnostic(t, binary, fixture.server.URL, tc.api, true)

			fixture.traceMu.Lock()
			trace := slices.Clone(fixture.trace)
			fixture.traceMu.Unlock()
			if !slices.Equal(trace, []string{"/api/cli/compatibility"}) {
				t.Fatalf("unexpected diagnostic requests: %v", trace)
			}
			t.Logf("diagnostic requests: %v", trace)
		})
	}
}

// TestV3CLILegacyTemplateList checks the historical template response and the
// business command's direct request path.
func TestV3CLILegacyTemplateList(t *testing.T) {
	v3 := releasedCompatibilityCLI{"v3", os.Getenv("V3_CLI_BIN")}
	if v3.path == "" {
		t.Fatal("V3_CLI_BIN must point to a binary from a historical repository revision")
	}
	fixture := newReleasedCLIFixture(t)
	t.Cleanup(fixture.server.Close)

	versionCommand := v3.command(t, "version", "--json")
	versionCommand.Env = releasedDiagnosticEnv(t, fixture.server.URL)
	versionOutput, err := versionCommand.Output()
	if err != nil {
		t.Fatalf("read V3 version: %v", err)
	}
	assertReleasedCLIVersion(t, v3.name, 3, versionOutput)

	for _, tc := range []struct {
		name string
		want int
	}{{"complete_array", 201}, {"empty_null", 0}} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.want == 0 {
				if err := fixture.db.Where("1 = 1").Delete(&model.Jobtemplate{}).Error; err != nil {
					t.Fatal(err)
				}
			}
			fixture.traceMu.Lock()
			fixture.trace = nil
			fixture.traceMu.Unlock()

			command := v3.command(t, "template", "ls", "--json", "--no-interactive")
			command.Env = releasedDiagnosticEnv(t, fixture.server.URL)
			var stderr bytes.Buffer
			command.Stderr = &stderr
			stdout, err := command.Output()
			fixture.traceMu.Lock()
			trace := slices.Clone(fixture.trace)
			fixture.traceMu.Unlock()
			if err != nil || stderr.Len() != 0 || !slices.Equal(trace, []string{"/api/v1/jobtemplate/list"}) {
				t.Fatalf("legacy template command: error=%v trace=%v stdout=%s stderr=%s", err, trace, stdout, stderr.String())
			}
			assertReleasedCLIJSON(t, stdout, "templates", tc.want, tc.want == 0)
			t.Logf("legacy template response: %s, rows=%d, requests=%v", tc.name, tc.want, trace)
		})
	}
}
