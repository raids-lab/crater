package monitor

import (
	"context"
	"fmt"
	"time"
)

// QueryPodProfileByUID uses historical kube-state-metrics to resolve a Pod that may no longer exist.
func (p *PrometheusClient) QueryPodProfileByUID(
	ctx context.Context, namespace, podUID string, from, to time.Time,
) (string, *ProfileData, error) {
	window := to.Sub(from).Milliseconds()
	if namespace == "" || podUID == "" || from.IsZero() || window <= 0 {
		return "", nil, nil
	}
	// Older usage records contain a UID but no Pod name. Multiple scrape targets
	// can report the same identity, so collapse their copies.
	query := fmt.Sprintf("max by (pod) (last_over_time(kube_pod_info{namespace=%q,uid=%q}[%dms]))", namespace, podUID, window)
	vector, err := p.queryVectorAt(ctx, query, to)
	if err != nil {
		return "", nil, err
	}
	if len(vector) == 0 {
		return "", nil, nil
	}
	if len(vector) != 1 || vector[0].Metric["pod"] == "" {
		return "", nil, fmt.Errorf("historical Pod UID did not resolve to one Pod name")
	}
	podName := string(vector[0].Metric["pod"])
	profile, err := p.QueryProfileDataContext(ctx, namespace, []string{podName}, from, to)
	return podName, profile, err
}
