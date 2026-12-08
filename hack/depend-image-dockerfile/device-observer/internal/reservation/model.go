// Package reservation reconciles external device use into ordinary single-card
// Pods. It consumes observation data; it does not change the device plugin pool.
package reservation

import (
	"context"
	"time"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
	core "k8s.io/api/core/v1"
)

const (
	BarrierKey         = "crater.raids.io/device-reservation"
	ManagedBy          = observer.ReservationManagedBy
	Component          = observer.ReservationComponent
	NodeLabel          = observer.ReservationNodeLabel
	ResourceAnnotation = "crater.raids.io/reservation-resource"
	APIsAnnotation     = "crater.raids.io/reservation-runtime-apis"
	RetryAnnotation    = "crater.raids.io/reservation-retry"
)

type Config struct {
	Node, Namespace, Image string
	ImagePullSecrets       []core.LocalObjectReference
	Interval, Settle       time.Duration
	Timeout                time.Duration
	LockPath, StatePath    string
}

type Kubernetes interface {
	Request(context.Context, string, string, string, any, any) error
}

type Input struct {
	Node        core.Node
	Pods        []core.Pod
	Devices     []observer.Device
	Pool        []observer.Binding
	Bindings    []observer.Binding
	External    []observer.Binding
	RuntimeAPIs []string
	Warnings    []string
	ObservedAt  time.Time
}

type Card struct {
	Resource string
	PluginID string
	ID       string
}

type View struct {
	Cards       map[string]Card
	Targets     map[string]bool
	Business    map[string]bool
	Owned       []core.Pod
	Held        map[string]string // device ID -> owned Pod name
	InFlight    []string
	Conflicts   []string
	Warnings    []string
	Signature   string
	Unavailable map[string]string // device ID -> resource; outside the healthy pool
	RetiredPods map[string]bool   // holders whose assigned card is no longer allocatable
	Resources   map[string]bool
}

type Status struct {
	Phase         string        `json:"phase"`
	Message       string        `json:"message,omitempty"`
	ObservedAt    time.Time     `json:"observedAt"`
	Barrier       bool          `json:"barrier"`
	Targets       []string      `json:"targetDeviceIds"`
	Held          []string      `json:"heldDeviceIds"`
	Conflicts     []string      `json:"conflictingDeviceIds"`
	Pods          int           `json:"pods"`
	Warnings      []string      `json:"warnings,omitempty"`
	Unavailable   []string      `json:"unavailableDeviceIds,omitempty"`
	Faults        []FaultStatus `json:"faults,omitempty"`
	Recovered     []FaultStatus `json:"recoveredFaults,omitempty"`
	RetryRequired bool          `json:"retryRequired,omitempty"`
}

type FaultStatus struct {
	DeviceID    string               `json:"deviceId"`
	Since       time.Time            `json:"since"`
	RecoveredAt time.Time            `json:"recoveredAt,omitzero"`
	Evidence    []observer.Condition `json:"evidence"`
	State       string               `json:"state"` // reservation/assignment state, separate from the fault evidence
}
