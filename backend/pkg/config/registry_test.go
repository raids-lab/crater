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

package config

import (
	"strings"
	"testing"

	"sigs.k8s.io/yaml"
)

func TestInternalRegistryConfig(t *testing.T) {
	var cfg Config
	if err := yaml.Unmarshal([]byte("registry:\n  internalRegistries: [registry.lab, 'mirror.lab:5000']"), &cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Registry.InternalRegistries) != 2 || cfg.Registry.InternalRegistries[1] != "mirror.lab:5000" {
		t.Fatal("internal registry configuration was not decoded")
	}
	for _, host := range []string{"Registry.lab", "registry.lab:5000", "10.0.0.2:443", "[fd00::1]:5000"} {
		if !validRegistryHost(host) {
			t.Errorf("rejected %q", host)
		}
	}
	for _, host := range []string{"", "*.lab", "https://registry.lab", "user@registry.lab", "registry.lab/path", "registry.lab:", "registry.lab:0", "registry.lab:65536", "registry.lab:abc", "registry.lab:80:90"} {
		cfg.Registry.InternalRegistries = []string{host}
		if errs := cfg.validateRegistry(); len(errs) != 1 || !strings.Contains(errs[0], "registry.internalRegistries[0]") {
			t.Errorf("accepted %q", host)
		}
	}
}
