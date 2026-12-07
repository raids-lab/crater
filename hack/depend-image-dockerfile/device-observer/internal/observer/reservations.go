package observer

import "strings"

const (
	ReservationManagedBy = "crater-device-observer"
	ReservationComponent = "device-reservation"
	ReservationNodeLabel = "crater.raids.io/reservation-node-uid"
)

// SplitReservations keeps derived allocations available for diagnostics without
// presenting them as additional real workloads to existing snapshot consumers.
func SplitReservations(s *Snapshot, pods []PodMetadata, namespace string) {
	owned, podUIDs, containers := map[string]bool{}, map[string]bool{}, map[string]bool{}
	for _, p := range pods {
		m := p.Metadata
		if namespace == "" || m.Namespace != namespace || p.Spec.NodeName != s.Node ||
			m.Labels["app.kubernetes.io/managed-by"] != ReservationManagedBy || m.Labels["app.kubernetes.io/component"] != ReservationComponent {
			continue
		}
		validOwner := false
		for _, o := range m.OwnerReferences {
			if o.APIVersion == "v1" && o.Kind == "Node" && o.Name == s.Node && o.UID != "" && m.Labels[ReservationNodeLabel] == o.UID {
				validOwner = true
			}
		}
		if !validOwner {
			continue
		}
		owned[m.Namespace+"/"+m.Name], podUIDs[m.UID] = true, true
		for _, statuses := range [][]ContainerMetadata{p.Status.ContainerStatuses, p.Status.InitContainerStatuses} {
			for _, c := range statuses {
				if _, id, ok := strings.Cut(c.ContainerID, "://"); ok && id != "" {
					containers[id] = true
				}
			}
		}
	}
	bindings := make([]Binding, 0, len(s.Bindings))
	for _, b := range s.Bindings {
		if owned[b.Namespace+"/"+b.Pod] || (b.PodUID != "" && podUIDs[b.PodUID]) || (b.ContainerID != "" && containers[b.ContainerID]) {
			s.Reservations = append(s.Reservations, b)
		} else {
			bindings = append(bindings, b)
		}
	}
	s.Bindings = bindings
}
