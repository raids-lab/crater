package reservation

import (
	"encoding/json"
	"fmt"
	"log"
	"os"
	"slices"
	"time"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
)

type attempt struct {
	Key       string    `json:"key"`
	StartedAt time.Time `json:"startedAt"`
	Failed    bool      `json:"failed"`
}

type controlState struct {
	Version   int                    `json:"version"`
	Node      string                 `json:"node"`
	NodeUID   string                 `json:"nodeUID"`
	Faults    map[string]FaultStatus `json:"faults"`
	Recovered []FaultStatus          `json:"recoveredFaults,omitempty"`
	Attempt   *attempt               `json:"attempt,omitempty"`
}

func (c *Controller) loadState(in Input) error {
	if c.loaded {
		if c.state.NodeUID != string(in.Node.UID) {
			return fmt.Errorf("node UID changed while controlling reservations")
		}
		return nil
	}
	c.state = controlState{Version: 1, Node: in.Node.Name, NodeUID: string(in.Node.UID), Faults: map[string]FaultStatus{}}
	if c.Config.StatePath != "" {
		data, err := os.ReadFile(c.Config.StatePath)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if err == nil {
			var candidate controlState
			if err := json.Unmarshal(data, &candidate); err != nil {
				return fmt.Errorf("decode reservation state: %w", err)
			}
			if candidate.Version != 1 || candidate.Node != in.Node.Name || candidate.NodeUID != string(in.Node.UID) || candidate.Faults == nil {
				return fmt.Errorf("reservation state belongs to another node or version")
			}
			c.state = candidate
		}
	}
	c.loaded = true
	c.recoveryStarted = map[string]time.Time{}
	return nil
}

// Persist before changing Kubernetes resources. Identical states do not cause
// disk writes on every sampling iteration.
func (c *Controller) saveState() error {
	data, err := json.Marshal(c.state)
	if err != nil {
		return err
	}
	if string(data) == c.saved {
		return nil
	}
	if c.Config.StatePath != "" {
		if err := observer.WriteState(c.Config.StatePath, c.state, 0600); err != nil {
			return err
		}
	}
	c.saved = string(data)
	return nil
}

const recoveryWindow = time.Minute
const recoveryHistoryLimit = 128

func (c *Controller) reconcileFaults(in Input) error {
	for _, d := range in.Devices {
		prior, exists := c.state.Faults[d.ID]
		evidence := observer.QuarantineEvidence(d, in.ObservedAt)
		if len(evidence) > 0 {
			delete(c.recoveryStarted, d.ID)
			if !exists {
				prior = FaultStatus{DeviceID: d.ID, Since: in.ObservedAt, Evidence: evidence}
				log.Printf("device fault detected: node=%s device=%s metric=%s", in.Node.Name, d.ID, evidence[0].Metric)
			} else {
				// Recovery must clear every confirmed condition, even when later
				// scrapes stop exporting some of the original metrics.
				for _, item := range evidence {
					found := false
					for _, old := range prior.Evidence {
						if old.Metric == item.Metric {
							found = true
						}
					}
					if !found {
						prior.Evidence = append(prior.Evidence, item)
					}
				}
			}
			c.state.Faults[d.ID] = prior
		} else if exists {
			c.trackRecovery(in, d, prior)
		}
	}
	return c.saveState()
}

func (c *Controller) trackRecovery(in Input, d observer.Device, fault FaultStatus) {
	at := observer.RecoveryEvidenceAt(d, fault.Evidence, fault.Since, in.ObservedAt)
	if at.IsZero() {
		delete(c.recoveryStarted, d.ID)
		return
	}
	start := c.recoveryStarted[d.ID]
	if start.IsZero() || at.Before(start) {
		c.recoveryStarted[d.ID] = at
		return
	}
	if at.Sub(start) < recoveryWindow {
		return
	}
	delete(c.recoveryStarted, d.ID)
	delete(c.state.Faults, d.ID)
	fault.State, fault.RecoveredAt = "recovered", in.ObservedAt
	if len(c.state.Recovered) >= recoveryHistoryLimit {
		c.state.Recovered = slices.Delete(c.state.Recovered, 0, len(c.state.Recovered)-recoveryHistoryLimit+1)
	}
	c.state.Recovered = append(c.state.Recovered, fault)
	log.Printf("device fault recovered: node=%s device=%s since=%s", in.Node.Name, d.ID, fault.Since.Format(time.RFC3339))
}

func (c *Controller) addFaultTargets(v *View) {
	for id := range c.state.Faults {
		if _, healthy := v.Cards[id]; healthy && !v.Business[id] {
			v.Targets[id] = true
		}
	}
}

func (c *Controller) faultStatus(v View) []FaultStatus {
	var out []FaultStatus
	for _, id := range keys(c.state.Faults) {
		f := c.state.Faults[id]
		switch {
		case v.Business[id] && v.Unavailable[id] != "":
			f.State = "allocated-unavailable"
		case v.Business[id]:
			f.State = "allocated"
		case v.Held[id] != "":
			f.State = "reserved"
		default:
			f.State = "unprotected"
			if _, available := v.Cards[id]; !available {
				f.State = "not-allocatable"
			}
		}
		out = append(out, f)
	}
	return cloneFaults(out)
}

func (c *Controller) attemptKey(v View, in Input) string {
	data, _ := json.Marshal([]any{v.Targets, v.Cards, in.Node.Annotations[RetryAnnotation]})
	return string(data)
}

func (c *Controller) timeout() time.Duration {
	if c.Config.Timeout == 0 {
		return 2 * time.Minute
	}
	return c.Config.Timeout
}
