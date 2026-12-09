package reservation

import (
	"fmt"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
	core "k8s.io/api/core/v1"
)

// The healthy pool is not an inventory of all physical devices. Assigned cards
// can leave it after a fault; their assignments are reconciled separately.
func buildPool(in Input, v *View) (map[string]string, error) {
	v.Resources = map[string]bool{}
	for r := range in.Node.Status.Capacity {
		if observer.AcceleratorResource(string(r)) {
			v.Resources[string(r)] = true
		}
	}
	for r := range in.Node.Status.Allocatable {
		if observer.AcceleratorResource(string(r)) {
			v.Resources[string(r)] = true
		}
	}
	pool := append([]observer.Binding(nil), in.Pool...)
	observer.Resolve(pool, in.Devices)
	groups := map[string][]observer.Binding{}
	for _, b := range pool {
		if v.Resources[b.Resource] || len(b.DeviceIDs) > 0 {
			v.Resources[b.Resource] = true
			groups[b.Resource] = append(groups[b.Resource], b)
		}
	}
	raw := map[string]string{}
	for r := range v.Resources {
		bindings := groups[r]
		quantity := in.Node.Status.Allocatable[core.ResourceName(r)]
		count, integer := quantity.AsInt64()
		if !integer || count != int64(len(bindings)) {
			return nil, fmt.Errorf("%s pool disagrees with node allocatable", r)
		}
		for _, b := range bindings {
			if b.Resolution != "resolved" || len(b.DeviceIDs) != 1 || len(b.Selectors) != 1 {
				return nil, fmt.Errorf("%s contains an unresolved or non-single-card device", r)
			}
			id := b.DeviceIDs[0]
			if _, exists := v.Cards[id]; exists {
				return nil, fmt.Errorf("device %s appears more than once in the allocatable pool; sharing is unsupported", id)
			}
			v.Cards[id] = Card{r, b.Selectors[0], id}
			raw[r+"\x00"+b.Selectors[0]] = id
		}
	}
	return raw, nil
}

func resolveAssigned(resource, selector string, devices []observer.Device) string {
	b := []observer.Binding{{Resource: resource, Selectors: []string{selector}}}
	observer.Resolve(b, devices)
	if len(b[0].DeviceIDs) == 1 {
		return b[0].DeviceIDs[0]
	}
	return resource + "/" + selector // Raw identity is explicitly resource-scoped.
}
