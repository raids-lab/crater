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

func TestJobExecContractVersion(t *testing.T) {
	if APIVersion < 7 || MinSupportedCLIAPIVersion < 3 {
		t.Fatalf("job exec contract = %d, minimum CLI = %d, want >=7/>=3", APIVersion, MinSupportedCLIAPIVersion)
	}
}

func TestUserContainerPermissionContractVersion(t *testing.T) {
	if APIVersion < 6 || MinSupportedCLIAPIVersion < 3 {
		t.Fatalf("user container permission contract = %d, minimum CLI = %d, want >=6/>=3",
			APIVersion, MinSupportedCLIAPIVersion)
	}
}

func TestTensorboardLogDirContractVersion(t *testing.T) {
	if APIVersion < 5 || MinSupportedCLIAPIVersion < 3 {
		t.Fatalf("TensorBoard log directory contract = %d, minimum CLI = %d, want >=5/>=3",
			APIVersion, MinSupportedCLIAPIVersion)
	}
}

func TestAtomicJobApprovalContractVersion(t *testing.T) {
	if APIVersion < 8 || MinSupportedCLIAPIVersion < 8 {
		t.Fatalf("atomic job approval contract = %d, minimum CLI = %d, want >=8/>=8",
			APIVersion, MinSupportedCLIAPIVersion)
	}
}

func TestAdminJobExecContractVersion(t *testing.T) {
	if APIVersion < 10 || MinSupportedCLIAPIVersion < 8 {
		t.Fatalf("admin job exec contract = %d, minimum CLI = %d, want >=10/>=8", APIVersion, MinSupportedCLIAPIVersion)
	}
}

func TestImagePlatformContractVersion(t *testing.T) {
	if APIVersion != 15 || MinSupportedCLIAPIVersion != 14 {
		t.Fatalf("image platform contract = %d, minimum CLI = %d, want 15/14", APIVersion, MinSupportedCLIAPIVersion)
	}
}

func TestCASContractVersion(t *testing.T) {
	if APIVersion < 14 || MinSupportedCLIAPIVersion < 14 {
		t.Fatalf("CAS and employee number contract = %d, minimum CLI = %d, want >=14/>=14", APIVersion, MinSupportedCLIAPIVersion)
	}
}

func TestCPUModelContractRemainsAvailable(t *testing.T) {
	if APIVersion < 9 || MinSupportedCLIAPIVersion < 8 {
		t.Fatalf("CPU model contract = %d, minimum CLI = %d, want >=9/>=8", APIVersion, MinSupportedCLIAPIVersion)
	}
}

func TestUserFieldsContractVersion(t *testing.T) {
	if APIVersion < 12 {
		t.Fatal("user field configuration requires backend API v12 or newer")
	}
}
