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

package jobtemplate

import "fmt"

// Error carries stable reasons and arguments; cmd localizes them for the user.
type Error struct {
	Code string
	Args []any
}

func (e *Error) Error() string { return fmt.Sprintf(errorMessages[e.Code], e.Args...) }

func invalid(code string, args ...any) *Error { return &Error{Code: code, Args: args} }

var errorMessages = map[string]string{
	"reserved_env":              "Set tensorboardLogDir instead of explicitly overriding the TENSORBOARD_LOGDIR environment variable",
	"rdma_roles":                "Both distributed roles must use the same RDMA enabled state and, when enabled, the same model",
	"role":                      "%s must be %q",
	"resource_collision":        "%s resource %q conflicts with another requested resource",
	"resource_name":             "%s must contain a nonempty resource name without surrounding whitespace",
	"field_null":                "%s cannot be null; omit optional fields or provide a valid value",
	"env":                       "envs[%d] name and value must not be empty",
	"logdir":                    "tensorboardLogDir must be empty or an absolute path",
	"task_identity":             "%s.taskName and positive replicas are required by the web form",
	"ports":                     "%s.ports requires nonempty names and ports in 1–65535",
	"json":                      "invalid template JSON: %v",
	"type":                      "unsupported template type %q",
	"type_mismatch":             "template type %q does not match %q",
	"data_object":               "template data must be an object",
	"version":                   "unsupported template version %q for %s (current %s)",
	"object":                    "%s must be an object",
	"interactive_gpu_resources": "%s with GPUs requires more than 2 CPU cores or more than 4 GiB of memory; increase either resource",
	"cpu_integer":               "%s must be a non-negative integer number of CPU cores (current value: %s; for example: 4)",
	"memory_integer":            "%s must be a non-negative integer in GiB without a unit suffix (current value: %s; for example: 8)",
	"resources":                 "cpu, memory (GiB) and gpu.count must be non-negative integers; cpu and memory are required",
	"gpu_model":                 "gpu.model is required when gpu.count > 0",
	"gpu_resource":              "gpu.model must be an extended resource name",
	"network":                   "network.model is required when enabled",
	"vgpu":                      "invalid vGPU resource",
	"data":                      "invalid template data: %v",
	"name":                      "jobName must contain 1–40 characters",
	"node_mode":                 "nodeSelector.mode must be include or exclude",
	"node_empty":                "nodeSelector.nodes must not be empty when enabled",
	"username":                  "current username is required for the default TensorBoard log directory",
	"required":                  "%s is required",
	"task_resource":             "%s.resource: %v",
	"task":                      "task is required",
	"path":                      "invalid override path %q",
	"override":                  "invalid override %s: %v",
	"null":                      "override %s cannot be null; use false, an empty string or []",
	"distributed":               "use ps or worker overrides for %s",
	"single":                    "use task overrides for %s",
	"pinning":                   "cpuPinningEnabled is only supported by custom and jupyter forms",
	"unused":                    "%s is not used by %s",
	"distributed_unused":        "%s is not used by distributed job forms",
	"assignment":                "override must use PATH=JSON",
	"override_json":             "invalid JSON for override %s: %v",
	"no_object":                 "%s does not accept an object",
	"unknown":                   "unknown override field %s",
	"no_array":                  "%s does not accept an array",
}
