package deviceview

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/raids-lab/crater/internal/util"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/client-go/kubernetes/fake"
)

type observerTransport func(*http.Request) (*http.Response, error)

func (f observerTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestObserverHoldersExposeOnlyTheirAllocatedDevice(t *testing.T) {
	s := &Service{http: &http.Client{Transport: observerTransport(func(_ *http.Request) (*http.Response, error) {
		body := `{"node":"node-a","collectedAt":"2026-12-09T00:00:00Z","sources":{},
			"devices":[{"id":"held"},{"id":"access-only"}],
			"reservations":[{"source":"kubelet","pod":"private-holder","deviceIds":["held"]},
				{"source":"process","pod":"private-holder","deviceIds":["access-only"]}]}`
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})}}
	pod := &corev1.Pod{
		Spec:   corev1.PodSpec{NodeName: "node-a"},
		Status: corev1.PodStatus{PodIP: "192.0.2.1", Conditions: []corev1.PodCondition{{Type: corev1.PodReady, Status: corev1.ConditionTrue}}},
	}
	node, err := s.read(context.Background(), pod)
	if err != nil {
		t.Fatal(err)
	}
	if !node.Devices[0].Reserved || node.Devices[1].Reserved || len(node.Bindings) != 0 {
		t.Fatal("only an actual holder allocation should mark a device reserved")
	}
	wire, err := json.Marshal(node)
	if err != nil || strings.Contains(string(wire), "private-holder") {
		t.Fatalf("unexpected view encoding: %v", err)
	}
}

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
