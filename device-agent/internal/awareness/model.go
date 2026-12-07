package awareness

import "time"

type Source struct {
	Status      string    `json:"status"`
	CollectedAt time.Time `json:"collectedAt"`
	Error       string    `json:"error,omitempty"`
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
}

type Device struct {
	DevicePaths []string `json:"devicePaths,omitempty"`
	ID          string   `json:"id"`
	Vendor      string   `json:"vendor"`
	Index       string   `json:"index"`
	Model       string   `json:"model"`
	PCIAddress  string   `json:"pciAddress,omitempty"`
	DevicePath  string   `json:"devicePath,omitempty"`
	Health      string   `json:"health"`
	Evidence    []Metric `json:"healthEvidence"`
}

type Metric struct {
	Name       string            `json:"name"`
	Value      float64           `json:"value"`
	Labels     map[string]string `json:"labels,omitempty"`
	SampleTime *time.Time        `json:"sampleTime,omitempty"`
}

type Binding struct {
	Source      string   `json:"source"`
	Kind        string   `json:"kind"`
	Namespace   string   `json:"namespace,omitempty"`
	Pod         string   `json:"pod,omitempty"`
	Container   string   `json:"container"`
	ContainerID string   `json:"containerId,omitempty"`
	Resource    string   `json:"resource,omitempty"`
	Selectors   []string `json:"selectors"`
	DeviceIDs   []string `json:"deviceIds"`
	Resolution  string   `json:"resolution"`
	Detail      string   `json:"detail,omitempty"`
}
