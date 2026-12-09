package deviceview

import (
	"encoding/json"
	"time"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/util"
)

func (s *Service) View(token util.JWTMessage, node string) (*View, error) {
	s.mu.RLock()
	if s.view == nil {
		s.mu.RUnlock()
		return UnavailableView("Device discovery is starting"), nil
	}
	data, err := json.Marshal(s.view)
	s.mu.RUnlock()
	if err != nil {
		return nil, err
	}
	var v View
	if err := json.Unmarshal(data, &v); err != nil {
		return nil, err
	}
	nodes := v.Nodes[:0]
	for i := range v.Nodes {
		n := &v.Nodes[i]
		if node != "" && n.Node != node {
			continue
		}

		assemble(n, time.Now())
		if token.RolePlatform != model.RoleAdmin {
			for i := range n.Bindings {
				redactBinding(&n.Bindings[i], token)
			}
			n.Events = []Event{}
			for i := range n.Devices {
				d := &n.Devices[i]
				for j := range d.Evidence {
					d.Evidence[j].Labels = nil
				}
				for j := range d.Bindings {
					redactBinding(&d.Bindings[j], token)
				}
				for j := range d.Occupants {
					for k := range d.Occupants[j].Bindings {
						redactBinding(&d.Occupants[j].Bindings[k], token)
					}
				}
			}
		}
		nodes = append(nodes, *n)
	}
	v.Nodes = nodes
	finalizeView(&v)
	return &v, nil
}

func redactBinding(b *Binding, t util.JWTMessage) {
	if b.Job != nil && (b.Job.UserID == t.UserID || (b.Job.AccountID == t.AccountID && t.RoleAccount == model.RoleAdmin)) {
		return
	}
	// Occupancy remains visible while tenant and host identities stay private.
	*b = Binding{
		Source: b.Source, Kind: b.Kind, DeviceIDs: b.DeviceIDs, Resolution: b.Resolution,
		Layer: b.Layer, Scope: b.Scope, Crater: b.Crater, Redacted: true,
	}
}
