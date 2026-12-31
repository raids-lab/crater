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
	"bytes"
	"encoding/json"
	"reflect"
	"strconv"
	"strings"
)

// Match JavaScript property access: unknown keys, including case aliases, cannot
// populate known fields. Project a copy so saved template metadata stays intact.
func unmarshalExactJSON(raw []byte, dst any) error {
	projected, err := projectJSONFields(raw, reflect.TypeOf(dst).Elem(), "")
	if err != nil {
		return err
	}
	return json.Unmarshal(projected, dst)
}

func projectJSONFields(raw json.RawMessage, typ reflect.Type, path string) (json.RawMessage, error) {
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	// Optional form fields may be omitted, but the web schemas are not nullable.
	// The envelope's untyped data map is checked after migration/normalization.
	if path != "" && typ.Kind() != reflect.Map && bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, invalid("field_null", path)
	}
	// Report form field names and units instead of encoding/json's Go types.
	role, field, resourceField := strings.Cut(path, ".resource.")
	if resourceField && (role == "task" || role == "ps" || role == "worker") && (field == "cpu" || field == "memory") {
		var value int64
		if err := json.Unmarshal(raw, &value); err != nil || value < 0 {
			return nil, invalid(field+"_integer", path, string(raw))
		}
	}
	switch typ.Kind() {
	case reflect.Struct:
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw, &fields); err != nil {
			return nil, err
		}
		if fields == nil {
			return raw, nil
		}
		projected := make(map[string]json.RawMessage)
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if value, exists := fields[name]; exists {
				childPath := name
				if path != "" {
					childPath = path + "." + name
				}
				value, err := projectJSONFields(value, field.Type, childPath)
				if err != nil {
					return nil, err
				}
				projected[name] = value
			}
		}
		return json.Marshal(projected)
	case reflect.Slice:
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return nil, err
		}
		for i, item := range items {
			value, err := projectJSONFields(item, typ.Elem(), path+"["+strconv.Itoa(i)+"]")
			if err != nil {
				return nil, err
			}
			items[i] = value
		}
		return json.Marshal(items)
	default:
		return raw, nil
	}
}
