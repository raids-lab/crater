package deviceview

import "time"

// These types describe the observer's wire protocol, independent of its implementation.
const (
	layerHost       = 2
	layerContainer  = 3
	layerKubernetes = 4

	occupancyOccupied = "occupied"
	sourceKubernetes  = "kubernetes"
	sourceDocker      = "docker"
	sourcePodman      = "podman"
	sourceProcess     = "process"
	scopeHost         = "host"
	statusUnavailable = "unavailable"
)

type Source struct {
	Status      string    `json:"status"`
	CollectedAt time.Time `json:"collectedAt"`
	Error       string    `json:"error,omitempty"`
	Message     string    `json:"message,omitempty"`
	Records     int       `json:"records"`
	Containers  *int      `json:"containers,omitempty"`
}

type Metric struct {
	Name   string            `json:"name"`
	Value  float64           `json:"value"`
	Labels map[string]string `json:"labels,omitempty"`
}

type Condition struct {
	Code     string   `json:"code"`
	Severity string   `json:"severity"`
	Kind     string   `json:"evidenceKind"`
	Detail   string   `json:"detail"`
	Metric   string   `json:"metric,omitempty"`
	Value    *float64 `json:"value,omitempty"`
}

type Binding struct {
	Source        string   `json:"source"`
	Kind          string   `json:"kind"`
	Namespace     string   `json:"namespace,omitempty"`
	Pod           string   `json:"pod,omitempty"`
	PodUID        string   `json:"podUID,omitempty"`
	Container     string   `json:"container,omitempty"`
	ContainerID   string   `json:"containerId,omitempty"`
	Resource      string   `json:"resource,omitempty"`
	Selectors     []string `json:"selectors,omitempty"`
	DeviceIDs     []string `json:"deviceIds"`
	Resolution    string   `json:"resolution"`
	Detail        string   `json:"detail,omitempty"`
	PID           int      `json:"pid,omitempty"`
	ProcessName   string   `json:"processName,omitempty"`
	UID           string   `json:"uid,omitempty"`
	EffectiveUID  string   `json:"effectiveUID,omitempty"`
	RunAs         string   `json:"runAs,omitempty"`
	LoginUID      string   `json:"loginUID,omitempty"`
	LoginUser     string   `json:"loginUser,omitempty"`
	Scope         string   `json:"scope,omitempty"`
	Owner         string   `json:"owner,omitempty"`
	OwnerEvidence string   `json:"ownerEvidence,omitempty"`
	Layer         int      `json:"layer"`
	Crater        bool     `json:"crater"`
	Workload      string   `json:"workload,omitempty"`
	Job           *Job     `json:"job,omitempty"`
	Redacted      bool     `json:"redacted,omitempty"`
}

type Job struct {
	ID          uint   `json:"id"`
	Name        string `json:"name"`
	JobName     string `json:"jobName"`
	UserID      uint   `json:"userID"`
	UserName    string `json:"userName"`
	AccountID   uint   `json:"accountID"`
	AccountName string `json:"accountName"`
	Queue       string `json:"queue"`
	Status      string `json:"status"`
	Type        string `json:"type"`
}

type Event struct {
	Sequence      uint64    `json:"sequence"`
	ObservedAt    time.Time `json:"observedAt"`
	DeviceID      string    `json:"deviceId,omitempty"`
	Code          string    `json:"code"`
	Severity      string    `json:"severity"`
	Detail        string    `json:"detail"`
	Metric        string    `json:"metric,omitempty"`
	Value         *float64  `json:"value,omitempty"`
	PreviousValue *float64  `json:"previousValue,omitempty"`
}

type Occupant struct {
	Kind     string    `json:"kind"`
	Bindings []Binding `json:"bindings"`
}

type Device struct {
	PCIVendorID        string      `json:"pciVendorId,omitempty"`
	PCIDeviceID        string      `json:"pciDeviceId,omitempty"`
	InventoryStatus    string      `json:"inventoryStatus"`
	Occupancy          string      `json:"occupancy"`
	Occupants          []Occupant  `json:"occupants"`
	Aliases            []string    `json:"aliases,omitempty"`
	Driver             string      `json:"driver,omitempty"`
	IdentitySource     string      `json:"identitySource,omitempty"`
	UnavailableMetrics []string    `json:"unavailableMetrics,omitempty"`
	ID                 string      `json:"id"`
	Vendor             string      `json:"vendor"`
	Index              string      `json:"index"`
	Model              string      `json:"model"`
	PCIAddress         string      `json:"pciAddress,omitempty"`
	DevicePath         string      `json:"devicePath,omitempty"`
	Health             string      `json:"health"`
	Presence           string      `json:"presence"`
	Observation        string      `json:"observation"`
	FirstSeen          time.Time   `json:"firstSeen"`
	LastSeen           time.Time   `json:"lastSeen"`
	Evidence           []Metric    `json:"healthEvidence"`
	Conditions         []Condition `json:"conditions"`
	Bindings           []Binding   `json:"bindings"`
	Overlap            bool        `json:"overlap"`
	Reserved           bool        `json:"reserved,omitempty"` // A holder Pod has a kubelet allocation on this device.
}

type Node struct {
	Node        string            `json:"node"`
	CollectedAt time.Time         `json:"collectedAt"`
	Sources     map[string]Source `json:"sources"`
	Devices     []Device          `json:"devices"`
	Bindings    []Binding         `json:"bindings"`
	Events      []Event           `json:"events"`
	Stale       bool              `json:"stale"`
	Summary     Counts            `json:"summary"`
}

type Counts struct {
	Unmatched    int `json:"unmatched"`
	Unclassified int `json:"unclassified"`
	Occupied     int `json:"occupied"`
	Free         int `json:"free"`
	Devices      int `json:"devices"`
	Kubernetes   int `json:"kubernetes"`
	Crater       int `json:"crater"`
	Docker       int `json:"docker"`
	Podman       int `json:"podman"`
	Host         int `json:"host"`
	Overlap      int `json:"overlap"`
	Unknown      int `json:"unknown"`
}

type View struct {
	CollectedAt time.Time         `json:"collectedAt"`
	Nodes       []Node            `json:"nodes"`
	Summary     Counts            `json:"summary"`
	Sources     map[string]Source `json:"sources"`
}
