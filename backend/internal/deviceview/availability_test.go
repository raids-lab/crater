package deviceview

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/raids-lab/crater/internal/util"
	"k8s.io/client-go/kubernetes/fake"
)

func TestStartingOrAbsentObserversReturnInformationalViews(t *testing.T) {
	s := New(fake.NewSimpleClientset(), nil)
	v, err := s.View(util.JWTMessage{}, "")
	if err != nil || v.Nodes == nil || v.Sources["observer"].Status != "unavailable" {
		t.Fatalf("startup should return an informational view: %+v %v", v, err)
	}
	s.refresh(context.Background())
	v, err = s.View(util.JWTMessage{}, "")
	if err != nil || v.Nodes == nil || len(v.Nodes) != 0 || v.Sources["observer"].Status != "unavailable" {
		t.Fatalf("absent observers should return an informational view: %+v %v", v, err)
	}
}

func TestMissingOptionalFieldsRemainRenderable(t *testing.T) {
	var n Node
	if err := json.Unmarshal([]byte(`{"node":"node-a","sources":{"health":{"status":"unavailable"}},"devices":[{"id":"gpu-a","health":"unknown","presence":"present","unavailableMetrics":["DCGM_FI_DEV_XID_ERRORS"]}],"events":null,"bindings":null}`), &n); err != nil {
		t.Fatal(err)
	}
	n.CollectedAt = time.Now()
	assemble(&n, time.Now())
	if n.Summary.Devices != 1 || n.Summary.Unknown != 1 {
		t.Fatalf("missing data changed device/fault counts: %+v", n.Summary)
	}
	data, err := json.Marshal(n)
	if err != nil {
		t.Fatal(err)
	}
	var wire map[string]any
	if err := json.Unmarshal(data, &wire); err != nil {
		t.Fatal(err)
	}
	for _, field := range []string{"devices", "bindings", "events"} {
		if _, ok := wire[field].([]any); !ok {
			t.Fatalf("%s is not a JSON array: %s", field, data)
		}
	}
	d := wire["devices"].([]any)[0].(map[string]any)
	for _, field := range []string{"bindings", "conditions", "healthEvidence", "unavailableMetrics"} {
		if _, ok := d[field].([]any); !ok {
			t.Fatalf("%s is not a JSON array: %s", field, data)
		}
	}
}
