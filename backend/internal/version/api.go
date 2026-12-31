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

const (
	// APIVersion identifies the current backend API contract used by the CLI.
	// v8 adds the atomic approval and lock operation for job orders.
	// v9 adds the optional node CPU model.
	// v10 adds administrator scope and acknowledgement to job exec.
	// v11 consolidates optionally paginated database lists with legacy complete reads.
	// v12 adds user field configuration and configurable profile visibility.
	// v13 orders approval lists by descending creation time, then descending ID.
	// v14 adds CAS login metadata, employee numbers and CLI device authorization.
	// v15 adds Harbor version listing, deletion, version-scoped imports and record-only removal.
	APIVersion = 15

	// MinSupportedCLIAPIVersion is the oldest CLI API contract the backend supports.
	// LDAP employee number matching can resolve a different Crater username.
	// CLI v14 saves the returned username instead of the login input.
	MinSupportedCLIAPIVersion = 14
)
