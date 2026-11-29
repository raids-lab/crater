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

func TestAtomicJobApprovalContractVersion(t *testing.T) {
	if APIVersion < 8 || MinSupportedCLIAPIVersion != 8 {
		t.Fatalf("atomic job approval contract = %d, minimum CLI = %d, want >=8/8",
			APIVersion, MinSupportedCLIAPIVersion)
	}
}

func TestUserFieldsContractVersion(t *testing.T) {
	if APIVersion != 10 || MinSupportedCLIAPIVersion != 8 {
		t.Fatalf("user fields contract = %d, minimum CLI = %d, want 10/8", APIVersion, MinSupportedCLIAPIVersion)
	}
}
