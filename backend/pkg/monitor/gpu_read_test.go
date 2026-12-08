package monitor

import (
	"math"
	"testing"
	"time"

	prom "github.com/prometheus/common/model"
)

func TestGPUReadingsMergePodReassignmentsByDevice(t *testing.T) {
	older, latest := prom.Time(1_000), prom.Time(2_000)
	stream := func(device, pod string, at prom.Time, value prom.SampleValue) *prom.SampleStream {
		return &prom.SampleStream{
			Metric: prom.Metric{"Hostname": "node-a", "gpu": prom.LabelValue(device), "modelName": "A100",
				"namespace": "workspace", "pod": prom.LabelValue(pod)},
			Values: []prom.SamplePair{{Timestamp: at, Value: value}},
		}
	}
	newPod := stream("0", "new-worker", latest, 18)
	newPod.Values = append(newPod.Values, prom.SamplePair{Timestamp: latest + 100, Value: prom.SampleValue(math.NaN())})
	data := [2]prom.Matrix{
		{newPod, stream("0", "old-worker", older, 90), stream("1", "other-worker", latest, 0)},
		{stream("0", "old-worker", older, 4_096)},
	}
	rows := mergeGPUReadings(data)
	if len(rows) != 2 {
		t.Fatalf("expected two distinct devices: %+v", rows)
	}
	row := rows[0]
	if row.Device != "0" || row.Pod != "new-worker" || *row.UtilPercent != 18 ||
		*row.MemoryUsedMiB != 4_096 || !row.MemorySampledAt.Equal(older.Time()) ||
		!row.UtilSampledAt.Equal(latest.Time()) || !row.AssociationSampledAt.Equal(latest.Time()) {
		t.Fatalf("incorrect metric and workload timestamps: %+v", row)
	}
	data[1] = append(data[1], stream("0", "old-worker", latest, 4_096))
	row = mergeGPUReadings(data)[0]
	if row.Pod != "" || row.Namespace != "" || !row.AssociationSampledAt.Equal(time.Unix(2, 0)) {
		t.Fatalf("conflicting simultaneous Pod labels produced an association: %+v", row)
	}
}
