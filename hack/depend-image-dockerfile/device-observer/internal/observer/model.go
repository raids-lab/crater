package observer

import "time"

type Source struct {
	Status      string    `json:"status"`
	CollectedAt time.Time `json:"collectedAt"`
	Error       string    `json:"error,omitempty"`
	Message     string    `json:"message,omitempty"`
	Records     int       `json:"records"`
	Containers  *int      `json:"containers,omitempty"`
}

type Snapshot struct {
	SchemaVersion string            `json:"schemaVersion"`
	Node          string            `json:"node"`
	CollectedAt   time.Time         `json:"collectedAt"`
	Sources       map[string]Source `json:"sources"`
	Devices       []Device          `json:"devices"`
	Bindings      []Binding         `json:"bindings"`
	Reservations  []Binding         `json:"reservations,omitempty"`
	Events        []Event           `json:"events"`
}

type Device struct {
	IdentitySource     string      `json:"identitySource,omitempty"`
	Aliases            []string    `json:"aliases,omitempty"`
	Driver             string      `json:"driver,omitempty"`
	PCIVendorID        string      `json:"pciVendorId,omitempty"`
	PCIDeviceID        string      `json:"pciDeviceId,omitempty"`
	HealthObservedAt   *time.Time  `json:"healthObservedAt,omitempty"`
	UnavailableMetrics []string    `json:"unavailableMetrics,omitempty"`
	DevicePaths        []string    `json:"devicePaths,omitempty"`
	ID                 string      `json:"id"`
	Vendor             string      `json:"vendor"`
	Index              string      `json:"index"`
	Model              string      `json:"model"`
	PCIAddress         string      `json:"pciAddress,omitempty"`
	DevicePath         string      `json:"devicePath,omitempty"`
	Health             string      `json:"health"`
	Evidence           []Metric    `json:"healthEvidence"`
	FirstSeen          time.Time   `json:"firstSeen"`
	LastSeen           time.Time   `json:"lastSeen"`
	Observation        string      `json:"observation"`
	Presence           string      `json:"presence"`
	Conditions         []Condition `json:"conditions"`
}

type Condition struct {
	Code     string   `json:"code"`
	Severity string   `json:"severity"`
	Kind     string   `json:"evidenceKind"`
	Detail   string   `json:"detail"`
	Metric   string   `json:"metric,omitempty"`
	Value    *float64 `json:"value,omitempty"`
}

// ObservedAt is when the observer saw a change, not a hardware event timestamp.
type Event struct {
	Sequence      uint64            `json:"sequence"`
	ObservedAt    time.Time         `json:"observedAt"`
	DeviceID      string            `json:"deviceId,omitempty"`
	Code          string            `json:"code"`
	Severity      string            `json:"severity"`
	Detail        string            `json:"detail"`
	Metric        string            `json:"metric,omitempty"`
	PreviousValue *float64          `json:"previousValue,omitempty"`
	Value         *float64          `json:"value,omitempty"`
	Labels        map[string]string `json:"labels,omitempty"`
	SampleTime    *time.Time        `json:"sampleTime,omitempty"`
	Bindings      []Binding         `json:"bindings,omitempty"`
}

type Metric struct {
	Name       string            `json:"name"`
	Value      float64           `json:"value"`
	Labels     map[string]string `json:"labels,omitempty"`
	SampleTime *time.Time        `json:"sampleTime,omitempty"`
}

type Binding struct {
	Kubernetes    *KubernetesWorkload `json:"kubernetes,omitempty"`
	PID           int                 `json:"pid,omitempty"`
	ProcessName   string              `json:"processName,omitempty"`
	UID           string              `json:"uid,omitempty"`
	EffectiveUID  string              `json:"effectiveUID,omitempty"`
	RunAs         string              `json:"runAs,omitempty"`
	LoginUID      string              `json:"loginUID,omitempty"`
	LoginUser     string              `json:"loginUser,omitempty"`
	Scope         string              `json:"scope,omitempty"`
	PodUID        string              `json:"podUID,omitempty"`
	Owner         string              `json:"owner,omitempty"`
	OwnerEvidence string              `json:"ownerEvidence,omitempty"`
	Source        string              `json:"source"`
	Kind          string              `json:"kind"`
	Namespace     string              `json:"namespace,omitempty"`
	Pod           string              `json:"pod,omitempty"`
	Container     string              `json:"container"`
	ContainerID   string              `json:"containerId,omitempty"`
	Resource      string              `json:"resource,omitempty"`
	Selectors     []string            `json:"selectors"`
	DeviceIDs     []string            `json:"deviceIds"`
	Resolution    string              `json:"resolution"`
	Detail        string              `json:"detail,omitempty"`
}
