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

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
)

// Set replaces a known form field. Values must have the same shape as the web
// form. This catches misspelled paths and types before submission, including
// when they occur inside a whole-object override.
func (t *Template) Set(path string, value any) error {
	parts := strings.Split(path, ".")
	for _, part := range parts {
		if part == "" {
			return invalid("path", path)
		}
	}
	partial := map[string]any{}
	current := partial
	for _, part := range parts[:len(parts)-1] {
		child := map[string]any{}
		current[part] = child
		current = child
	}
	current[parts[len(parts)-1]] = value
	raw, err := json.Marshal(partial)
	if err != nil {
		return err
	}
	// Round-trip to a plain JSON object also catches null nested inside arrays.
	var plain map[string]any
	if err := json.Unmarshal(raw, &plain); err != nil {
		return err
	}
	if err := exactOverrideFields(plain, reflect.TypeOf(Form{}), ""); err != nil {
		return err
	}
	if err := t.checkOverride(plain, ""); err != nil {
		return err
	}
	var form Form
	// Unknown override fields were rejected above; use the same field validation
	// as imported forms, including resource units and integer errors.
	if err := unmarshalExactJSON(raw, &form); err != nil {
		return invalid("override", path, err)
	}
	for _, env := range form.Envs {
		if env.Name == "TENSORBOARD_LOGDIR" {
			return invalid("reserved_env")
		}
	}
	// Mutation follows successful validation; unknown template fields remain intact.
	current = t.Data
	for _, part := range parts[:len(parts)-1] {
		child, ok := current[part].(map[string]any)
		if !ok {
			child = map[string]any{}
			current[part] = child
		}
		current = child
	}
	node := plain
	for _, part := range parts[:len(parts)-1] {
		node = node[part].(map[string]any)
	}
	current[parts[len(parts)-1]] = node[parts[len(parts)-1]]
	// Supplying node restrictions opts in to using them. An explicit enable
	// value in the same object, or a later override, remains authoritative.
	if path == "nodeSelector" {
		selector := current["nodeSelector"].(map[string]any)
		if _, explicit := selector["enable"]; !explicit {
			selector["enable"] = true
		}
	} else if path == "nodeSelector.nodes" && len(form.NodeSelector.Nodes) > 0 {
		current["enable"] = true
	}
	return nil
}

func (t *Template) checkOverride(v any, path string) error {
	if v == nil {
		return invalid("null", path)
	}
	if obj, ok := v.(map[string]any); ok {
		for _, key := range sortedKeys(obj) {
			value := obj[key]
			child := key
			if path != "" {
				child = path + "." + key
			}
			if path == "" {
				switch key {
				case "task":
					if len(t.TaskKeys()) != 1 {
						return invalid("distributed", t.Type)
					}
				case "ps", "worker":
					if len(t.TaskKeys()) != 2 {
						return invalid("single", t.Type)
					}
				case "cpuPinningEnabled":
					if t.Type != "custom" && t.Type != "jupyter" {
						return invalid("pinning")
					}
				}
			}
			if path == "task" {
				if key == "taskName" || key == "replicas" || key == "ports" {
					return invalid("unused", child, t.Type)
				}
				if t.Type != "custom" && (key == "command" || key == "shell" || key == "workingDir") {
					return invalid("unused", child, t.Type)
				}
			}
			if (path == "ps" || path == "worker") && key == "shell" {
				return invalid("distributed_unused", child)
			}
			if err := t.checkOverride(value, child); err != nil {
				return err
			}
		}
	} else if arr, ok := v.([]any); ok {
		for _, value := range arr {
			if err := t.checkOverride(value, path); err != nil {
				return err
			}
		}
	}
	return nil
}

func (t *Template) SetJSON(expression string) error {
	path, raw, ok := strings.Cut(expression, "=")
	if !ok {
		return invalid("assignment")
	}
	var value any
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return invalid("override_json", path, err)
	}
	return t.Set(path, value)
}

// encoding/json matches field names case-insensitively; overrides must not, or
// a misspelled key could coexist with the real field and silently lose its value.
func exactOverrideFields(value any, typ reflect.Type, path string) error {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	switch v := value.(type) {
	case map[string]any:
		if typ.Kind() != reflect.Struct {
			return invalid("no_object", path)
		}
		fields := map[string]reflect.Type{}
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			fields[strings.Split(field.Tag.Get("json"), ",")[0]] = field.Type
		}
		for _, key := range sortedKeys(v) {
			field, ok := fields[key]
			child := key
			if path != "" {
				child = path + "." + key
			}
			if !ok {
				return invalid("unknown", child)
			}
			if err := exactOverrideFields(v[key], field, child); err != nil {
				return err
			}
		}
	case []any:
		if typ.Kind() != reflect.Slice {
			return invalid("no_array", path)
		}
		for _, item := range v {
			if err := exactOverrideFields(item, typ.Elem(), path); err != nil {
				return err
			}
		}
	}
	return nil
}

func sortedKeys(obj map[string]any) []string {
	keys := make([]string, 0, len(obj))
	for key := range obj {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
