package observer

import (
	"encoding/json"
	"testing"
)

func TestReservationBindingsAreKeptSeparateFromRealOccupants(t *testing.T) {
	var p PodMetadata
	err := json.Unmarshal([]byte(`{"metadata":{"name":"holder","namespace":"observer","uid":"pod-uid","labels":{"app.kubernetes.io/managed-by":"crater-device-observer","app.kubernetes.io/component":"device-reservation","crater.raids.io/reservation-node-uid":"node-uid"},"ownerReferences":[{"apiVersion":"v1","kind":"Node","name":"node-a","uid":"node-uid"}]},"spec":{"nodeName":"node-a"},"status":{"containerStatuses":[{"containerID":"docker://holder-container"}]}}`), &p)
	if err != nil {
		t.Fatal(err)
	}
	s := Snapshot{Node: "node-a", Bindings: []Binding{
		{Source: "kubelet", Namespace: "observer", Pod: "holder"},
		{Source: "docker", ContainerID: "holder-container"},
		{Source: "process", PodUID: "pod-uid"},
		{Source: "docker", ContainerID: "actual-user"},
		{Source: "kubelet", Namespace: "jobs", Pod: "actual-job"},
	}}
	SplitReservations(&s, []PodMetadata{p}, "observer")
	if len(s.Reservations) != 3 || len(s.Bindings) != 2 || s.Bindings[0].ContainerID != "actual-user" {
		t.Fatalf("partition: %+v", s)
	}
	// Matching labels alone, or matching names in another namespace, never hide a workload.
	p.Metadata.OwnerReferences = nil
	s.Bindings = []Binding{{Source: "kubelet", Namespace: "observer", Pod: "holder"}}
	SplitReservations(&s, []PodMetadata{p}, "observer")
	if len(s.Bindings) != 1 {
		t.Fatal("unverified labels hid a real workload")
	}
}
