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

package version

import "testing"

func TestEvaluateCompatibility(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name       string
		cli        int
		minBackend int
		backend    int
		minCLI     int
		want       CompatibilityStatus
	}{
		{name: "compatible", cli: 2, minBackend: 1, backend: 2, minCLI: 1, want: CompatibilityCompatible},
		{name: "compatible with previous backend", cli: 2, minBackend: 1, backend: 1, minCLI: 1, want: CompatibilityCompatible},
		{name: "cli too old", cli: 1, minBackend: 1, backend: 2, minCLI: 2, want: CompatibilityCLITooOld},
		{name: "backend too old", cli: 2, minBackend: 2, backend: 1, minCLI: 1, want: CompatibilityBackendTooOld},
		{name: "explicit zero backend is pre-contract", cli: 1, minBackend: 1, backend: 0, minCLI: 0, want: CompatibilityBackendTooOld},
		{name: "both too old", cli: 1, minBackend: 2, backend: 1, minCLI: 2, want: CompatibilityBothTooOld},
		{name: "negative response is invalid", cli: 1, minBackend: 1, backend: -1, minCLI: 1, want: CompatibilityUnknown},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := evaluateCompatibility(test.cli, test.minBackend, test.backend, test.minCLI); got != test.want {
				t.Fatalf("evaluateCompatibility(%d, %d, %d, %d) = %q, want %q", test.cli, test.minBackend, test.backend, test.minCLI, got, test.want)
			}
		})
	}
}

func TestUserAgentUsesProductVersion(t *testing.T) {
	original := ProductVersion
	ProductVersion = "v0.4.0"
	t.Cleanup(func() { ProductVersion = original })

	if got := UserAgent(); got != "crater-cli/0.4.0" {
		t.Fatalf("UserAgent() = %q, want crater-cli/0.4.0", got)
	}
}

func TestCurrentBuildInfoUsesInjectedFields(t *testing.T) {
	originalProductVersion := ProductVersion
	originalCommitSHA := CommitSHA
	originalBuildType := BuildType
	originalBuildTime := BuildTime
	ProductVersion = "v1.2.3"
	CommitSHA = "0123456789abcdef"
	BuildType = "release"
	BuildTime = "2026-09-07T08:30:00Z"
	t.Cleanup(func() {
		ProductVersion = originalProductVersion
		CommitSHA = originalCommitSHA
		BuildType = originalBuildType
		BuildTime = originalBuildTime
	})

	info := CurrentBuildInfo()
	if info.ProductVersion != "1.2.3" {
		t.Fatalf("ProductVersion = %q, want 1.2.3", info.ProductVersion)
	}
	if info.CommitSHA != "0123456789abcdef" {
		t.Fatalf("CommitSHA = %q, want 0123456789abcdef", info.CommitSHA)
	}
	if info.BuildType != "release" {
		t.Fatalf("BuildType = %q, want release", info.BuildType)
	}
	if info.BuildTime != "2026-09-07T08:30:00Z" {
		t.Fatalf("BuildTime = %q, want 2026-09-07T08:30:00Z", info.BuildTime)
	}
	if info.APIVersion != APIVersion {
		t.Fatalf("APIVersion = %d, want %d", info.APIVersion, APIVersion)
	}
	if info.MinSupportedBackendAPIVersion != MinSupportedBackendAPIVersion {
		t.Fatalf(
			"MinSupportedBackendAPIVersion = %d, want %d",
			info.MinSupportedBackendAPIVersion,
			MinSupportedBackendAPIVersion,
		)
	}
	if info.GoVersion == "" || info.OS == "" || info.Arch == "" {
		t.Fatalf("runtime build fields must not be empty: %#v", info)
	}
}

func TestEffectiveBuildFieldsUseStableDefaults(t *testing.T) {
	originalCommitSHA := CommitSHA
	originalBuildType := BuildType
	originalBuildTime := BuildTime
	CommitSHA = unknownBuildValue
	BuildType = ""
	BuildTime = unknownBuildValue
	t.Cleanup(func() {
		CommitSHA = originalCommitSHA
		BuildType = originalBuildType
		BuildTime = originalBuildTime
	})

	if got := EffectiveBuildType(); got != defaultDevelopmentBuildType {
		t.Fatalf("EffectiveBuildType() = %q, want %q", got, defaultDevelopmentBuildType)
	}
	if got := EffectiveCommitSHA(); got == "" {
		t.Fatal("EffectiveCommitSHA() returned an empty value")
	}
	if got := EffectiveBuildTime(); got != unknownBuildValue {
		t.Fatalf("EffectiveBuildTime() = %q, want %q", got, unknownBuildValue)
	}
}

func TestShortCommitSHA(t *testing.T) {
	tests := []struct {
		name      string
		commitSHA string
		want      string
	}{
		{name: "full SHA", commitSHA: "0123456789abcdef", want: "0123456"},
		{name: "already short", commitSHA: "abc1234", want: "abc1234"},
		{name: "unknown", commitSHA: unknownBuildValue, want: unknownBuildValue},
		{name: "empty", commitSHA: "  ", want: unknownBuildValue},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ShortCommitSHA(tt.commitSHA); got != tt.want {
				t.Fatalf("ShortCommitSHA(%q) = %q, want %q", tt.commitSHA, got, tt.want)
			}
		})
	}
}

func TestFileContractCompatibility(t *testing.T) {
	if got := EvaluateCompatibility(MinSupportedBackendAPIVersion-1, 1); got != CompatibilityBackendTooOld {
		t.Fatalf("backend below required contract: got %s, want %s", got, CompatibilityBackendTooOld)
	}
	if got := EvaluateCompatibility(MinSupportedBackendAPIVersion, 1); got != CompatibilityCompatible {
		t.Fatalf("backend with required contract: got %s, want %s", got, CompatibilityCompatible)
	}
}

func TestUserContainerPermissionContractCompatibility(t *testing.T) {
	if APIVersion < 6 || MinSupportedBackendAPIVersion < 8 {
		t.Fatalf("user container permission contract = %d, minimum backend = %d, want >=6/>=8",
			APIVersion, MinSupportedBackendAPIVersion)
	}
	for _, backendVersion := range []int{3, 4, 5} {
		if got := EvaluateCompatibility(backendVersion, 3); got != CompatibilityBackendTooOld {
			t.Fatalf("backend API %d with minimum CLI 3: got %s, want backend too old", backendVersion, got)
		}
	}
}

func TestTensorboardLogDirContractCompatibility(t *testing.T) {
	if APIVersion < 5 || MinSupportedBackendAPIVersion < 8 {
		t.Fatalf("TensorBoard log directory contract = %d, minimum backend = %d, want >=5/>=8",
			APIVersion, MinSupportedBackendAPIVersion)
	}
	for _, backendVersion := range []int{3, 4, 5} {
		if got := EvaluateCompatibility(backendVersion, 3); got != CompatibilityBackendTooOld {
			t.Fatalf("backend API %d with minimum CLI 3: got %s, want backend too old", backendVersion, got)
		}
	}
}

func TestJobExecContractCompatibility(t *testing.T) {
	if APIVersion < 7 || MinSupportedBackendAPIVersion < 7 {
		t.Fatalf("job exec requires contract 7: CLI=%d minimum=%d", APIVersion, MinSupportedBackendAPIVersion)
	}
	if got := EvaluateCompatibility(6, 3); got != CompatibilityBackendTooOld {
		t.Fatalf("backend API 6: got %s, want %s", got, CompatibilityBackendTooOld)
	}
	if got := EvaluateCompatibility(MinSupportedBackendAPIVersion, 3); got != CompatibilityCompatible {
		t.Fatalf("current required backend: got %s, want %s", got, CompatibilityCompatible)
	}
}

func TestAtomicJobApprovalContractCompatibility(t *testing.T) {
	if APIVersion < 8 || MinSupportedBackendAPIVersion < 8 {
		t.Fatalf("atomic job approval contract = %d, minimum backend = %d, want >=8/>=8",
			APIVersion, MinSupportedBackendAPIVersion)
	}
	if got := EvaluateCompatibility(7, 3); got != CompatibilityBackendTooOld {
		t.Fatalf("backend without approve-and-lock: got %s, want %s", got, CompatibilityBackendTooOld)
	}
	if got := evaluateCompatibility(7, 7, 8, 8); got != CompatibilityCLITooOld {
		t.Fatalf("CLI with split job approval: got %s, want %s", got, CompatibilityCLITooOld)
	}
	if got := EvaluateCompatibility(MinSupportedBackendAPIVersion, 8); got != CompatibilityCompatible {
		t.Fatalf("backend with approve-and-lock: got %s, want %s", got, CompatibilityCompatible)
	}
}

func TestUserFieldsContractCompatibility(t *testing.T) {
	for _, backendVersion := range []int{3, 4, 5, 6, 7, 8, 9, 10, 11} {
		if got := EvaluateCompatibility(backendVersion, 3); got != CompatibilityBackendTooOld {
			t.Fatalf("backend API %d: got %s, want backend too old", backendVersion, got)
		}
	}
	if got := EvaluateCompatibility(12, 8); got != CompatibilityBackendTooOld {
		t.Fatalf("backend API 12: got %s, want backend too old", got)
	}
}

func TestCASContractCompatibility(t *testing.T) {
	if APIVersion < 14 || MinSupportedBackendAPIVersion < 14 {
		t.Fatalf("CAS and employee number contract = %d, minimum backend = %d, want >=14/>=14", APIVersion, MinSupportedBackendAPIVersion)
	}
	if got := EvaluateCompatibility(13, 13); got != CompatibilityBackendTooOld {
		t.Fatalf("backend API 13: got %s, want backend too old", got)
	}
	if got := evaluateCompatibility(14, 14, 14, 14); got != CompatibilityCompatible {
		t.Fatalf("CLI and backend API 14: got %s, want compatible", got)
	}
	if got := evaluateCompatibility(13, 12, 14, 14); got != CompatibilityCLITooOld {
		t.Fatalf("CLI API 13 with backend API 14: got %s, want CLI too old", got)
	}
}

func TestApprovalOrderingContractV13(t *testing.T) {
	for _, client := range []struct{ api, minimumBackend int }{{8, 8}, {9, 8}, {10, 10}, {11, 11}, {12, 12}} {
		if got := evaluateCompatibility(client.api, client.minimumBackend, 13, 13); got != CompatibilityCLITooOld {
			t.Fatalf("CLI API %d with backend API 13: got %s, want CLI too old", client.api, got)
		}
	}
}

func TestHarborImageVersionCompatibility(t *testing.T) {
	if APIVersion != 15 || MinSupportedBackendAPIVersion != 15 {
		t.Fatalf("Harbor image contract = %d, minimum backend = %d, want 15/15", APIVersion, MinSupportedBackendAPIVersion)
	}
	if got := EvaluateCompatibility(14, 14); got != CompatibilityBackendTooOld {
		t.Fatalf("backend without Harbor version operations: got %s, want backend too old", got)
	}
	if got := EvaluateCompatibility(15, 14); got != CompatibilityCompatible {
		t.Fatalf("backend with Harbor version operations: got %s, want compatible", got)
	}
}
