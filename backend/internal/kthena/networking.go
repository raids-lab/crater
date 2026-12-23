package kthena

import (
	"fmt"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
)

// RepairNetworking owns the model binding, the managed selector keys and the default
// backend membership. Other rules, weights, selector keys and rollout fields belong to their writers.
func RepairNetworking(current, desired *unstructured.Unstructured) error {
	spec, _, err := unstructured.NestedMap(desired.Object, "spec")
	if err != nil {
		return err
	}
	if desired.GroupVersionKind() == ServerGVK {
		return mergeOwned(current.Object, spec, []string{"spec"})
	}
	if err := unstructured.SetNestedField(current.Object, spec["modelName"], "spec", "modelName"); err != nil {
		return err
	}
	rules, _, err := unstructured.NestedSlice(current.Object, "spec", "rules")
	if err != nil {
		return err
	}
	desiredRules, _, err := unstructured.NestedSlice(desired.Object, "spec", "rules")
	if err != nil || len(desiredRules) != 1 {
		return fmt.Errorf("invalid generated default route")
	}
	for _, item := range rules {
		rule, ok := item.(map[string]any)
		if !ok || rule["name"] != "default" {
			continue
		}
		targets, _, err := unstructured.NestedSlice(rule, "targetModels")
		if err != nil {
			return err
		}
		for _, item := range targets {
			if target, ok := item.(map[string]any); ok && target["modelServerName"] == desired.GetName() {
				return nil
			}
		}
		expected, _, err := unstructured.NestedSlice(desiredRules[0].(map[string]any), "targetModels")
		if err != nil {
			return err
		}
		rule["targetModels"] = append(targets, expected[0])
		return unstructured.SetNestedSlice(current.Object, rules, "spec", "rules")
	}
	return unstructured.SetNestedSlice(current.Object, append(rules, desiredRules[0]), "spec", "rules")
}

func mergeOwned(obj, desired map[string]any, fields []string) error {
	for key, value := range desired {
		path := append(append([]string{}, fields...), key)
		if nested, ok := value.(map[string]any); ok {
			if err := mergeOwned(obj, nested, path); err != nil {
				return err
			}
		} else if err := unstructured.SetNestedField(obj, value, path...); err != nil {
			return err
		}
	}
	return nil
}
