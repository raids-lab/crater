package reservation

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	core "k8s.io/api/core/v1"
)

type Controller struct {
	Config          Config
	API             Kubernetes
	signature       string
	quietSince      time.Time
	mu              sync.RWMutex
	status          Status
	state           controlState
	loaded          bool
	saved           string
	recoveryStarted map[string]time.Time
}

func (c *Controller) Status() Status {
	c.mu.RLock()
	defer c.mu.RUnlock()
	s := c.status
	s.Targets = append([]string{}, s.Targets...)
	s.Held = append([]string{}, s.Held...)
	s.Conflicts = append([]string{}, s.Conflicts...)
	s.Warnings = append([]string{}, s.Warnings...)
	s.Unavailable = append([]string{}, s.Unavailable...)
	s.Faults = cloneFaults(s.Faults)
	s.Recovered = cloneFaults(s.Recovered)
	return s
}

func (c *Controller) publish(s Status) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.status = s
}

// Step is serialized by Run. A scheduling barrier is only used while acquiring
// exact reservations. Missing observations and existing conflicts are reported
// without disabling normal scheduling.
func (c *Controller) Step(ctx context.Context, in Input, sampleErr error) (status Status) {
	status = Status{ObservedAt: in.ObservedAt, Phase: "degraded", Targets: []string{}, Held: []string{}, Conflicts: []string{}, Warnings: append([]string{}, in.Warnings...)}
	defer func() {
		status.Recovered = cloneFaults(c.state.Recovered)
		if status.Faults == nil {
			for _, id := range keys(c.state.Faults) {
				fault := c.state.Faults[id]
				fault.State = "unknown"
				status.Faults = append(status.Faults, fault)
			}
			status.Faults = cloneFaults(status.Faults)
		}
		if len(status.Conflicts) > 0 {
			status.Warnings = append(status.Warnings, "external use overlaps existing Kubernetes allocations; those cards are already accounted for")
		}
		sort.Strings(status.Warnings)
		status.Warnings = slices.Compact(status.Warnings)
		c.publish(status)
	}()
	if in.Node.Name != c.Config.Node || in.Node.UID == "" || in.Node.ResourceVersion == "" {
		status.Message = "node identity is unavailable"
		return
	}
	present, err := barrierPresent(in.Node, c.Config.Namespace)
	status.Barrier = present
	if err != nil {
		status.Message = err.Error()
		return
	}
	degrade := func(cause error) {
		clear(c.recoveryStarted)
		// Keep existing holders if authoritative allocation data is unavailable,
		// but do not turn incomplete information into a node-wide scheduling ban.
		err := setBarrier(ctx, c.API, in.Node, c.Config.Namespace, false)
		status.Phase, status.Message = "degraded", errors.Join(cause, err).Error()
		if err == nil {
			status.Barrier = false
		}
		c.signature = ""
	}
	protect := func() bool {
		if present {
			return true
		}
		if err := setBarrier(ctx, c.API, in.Node, c.Config.Namespace, true); err != nil {
			status.Message = err.Error()
			return false
		}
		status.Barrier, status.Phase = true, "settling"
		status.Message = "normal scheduling paused; waiting for node allocations to settle"
		c.signature = ""
		return false // Observe the write and a fresh allocation sample next cycle.
	}
	if err := c.loadState(in); err != nil {
		degrade(err)
		return
	}
	if sampleErr != nil {
		degrade(sampleErr)
		return
	}
	if err := c.reconcileFaults(in); err != nil {
		degrade(err)
		return
	}
	v, err := buildView(in, c.Config.Namespace)
	if err != nil {
		degrade(err)
		return
	}
	c.addFaultTargets(&v)
	defer func() { status.Faults = c.faultStatus(v) }()
	v.Signature += c.attemptKey(v, in)
	status.Unavailable = keys(v.Unavailable)
	status.Targets, status.Held = keys(v.Targets), keys(v.Held)
	status.Pods, status.Conflicts = len(v.Owned), v.Conflicts
	status.Warnings = v.Warnings
	if len(v.Resources) == 0 && len(v.Owned) == 0 {
		if err := setBarrier(ctx, c.API, in.Node, c.Config.Namespace, false); err != nil {
			status.Message = err.Error()
			return
		}
		status.Barrier, status.Phase = false, "not-applicable"
		status.Message = "no allocatable accelerator device-plugin resources"
		return
	}
	if c.signature != v.Signature {
		c.signature, c.quietSince = v.Signature, in.ObservedAt
	}
	settled := in.ObservedAt.Sub(c.quietSince) >= c.Config.Settle
	keep := map[string]bool{}
	covered := true
	for id := range v.Targets {
		if name := v.Held[id]; name != "" {
			keep[name] = true
		} else {
			covered = false
		}
	}
	var remove []core.Pod
	terminating := false
	for _, p := range v.Owned {
		if p.DeletionTimestamp != nil {
			terminating = true
			continue
		}
		if v.RetiredPods[p.Name] || terminated(p) || (covered && !keep[p.Name]) {
			remove = append(remove, p)
		}
	}
	needsWork := !covered || len(remove) > 0 || terminating
	if !covered || present {
		key := c.attemptKey(v, in)
		if c.state.Attempt == nil || (!covered && c.state.Attempt.Key != key) {
			adopt := c.state.Attempt == nil && present
			c.state.Attempt = &attempt{Key: key, StartedAt: in.ObservedAt}
			// Recover the deadline of an interrupted, pre-upgrade sweep.
			for _, p := range v.Owned {
				if adopt && !keep[p.Name] && !p.CreationTimestamp.IsZero() && p.CreationTimestamp.Time.Before(c.state.Attempt.StartedAt) {
					c.state.Attempt.StartedAt = p.CreationTimestamp.Time
				}
			}
		}
		if err := c.saveState(); err != nil {
			degrade(err)
			return
		}
		if c.state.Attempt.Failed || in.ObservedAt.Sub(c.state.Attempt.StartedAt) >= c.timeout() {
			c.abortAttempt(ctx, in, v, keep, &status)
			return
		}
	} else if c.state.Attempt != nil {
		c.state.Attempt = nil
		if err := c.saveState(); err != nil {
			degrade(err)
			return
		}
	}
	if !present && !needsWork {
		status.Phase = "ready"
		return
	}
	if !covered && !protect() {
		return
	}
	// Cleanup failed holders even if their old allocation remains in PodResources.
	// Ordinary Pods are never selected by this list.
	if len(remove) > 0 {
		status.Phase = "releasing"
		if err := deleteBatch(ctx, c.API, c.Config, in.Node, remove); err != nil {
			status.Phase, status.Message = "blocked", err.Error()
		}
		return
	}
	if terminating || (present && len(v.InFlight) > 0) {
		status.Phase = "waiting-for-allocation"
		status.Message = "waiting for bound Pods or device release: " + strings.Join(v.InFlight, ", ")
		return
	}
	if !settled && (!covered || present) {
		status.Phase, status.Message = "settling", "waiting for a stable node allocation sample"
		return
	}
	if covered {
		if err := setBarrier(ctx, c.API, in.Node, c.Config.Namespace, false); err != nil {
			status.Message = err.Error()
			return
		}
		status.Barrier, status.Phase = false, "ready"
		return
	}
	remaining := map[string]int{}
	for id, card := range v.Cards {
		if !v.Business[id] {
			remaining[card.Resource]++
		}
	}
	for _, p := range v.Owned {
		remaining[p.Annotations[ResourceAnnotation]]--
	}
	// A normal Pod may have passed scheduling before our taint became visible.
	// If it obtains a non-target card, cancel only surplus unallocated holders.
	// Keep the barrier and all confirmed reservations throughout reconciliation.
	assignedPods := map[string]bool{}
	for _, name := range v.Held {
		assignedPods[name] = true
	}
	var surplus []core.Pod
	for r, count := range remaining {
		for _, p := range v.Owned {
			if count >= 0 {
				break
			}
			if p.Annotations[ResourceAnnotation] == r && !assignedPods[p.Name] {
				surplus = append(surplus, p)
				count++
			}
		}
		if count < 0 {
			status.Message = "confirmed reservations exceed the current available pool"
			return
		}
	}
	if len(surplus) > 0 {
		status.Phase = "releasing"
		status.Message = "cancelling surplus unallocated reservations after an in-flight business allocation"
		if err := deleteBatch(ctx, c.API, c.Config, in.Node, surplus); err != nil {
			status.Phase, status.Message = "blocked", err.Error()
		}
		return
	}
	resources := []string{}
	for r, count := range remaining {
		if count < 0 {
			status.Message = "reservation Pod count exceeds the current available pool"
			return
		}
		for i := 0; i < count; i++ {
			resources = append(resources, r)
		}
	}
	sort.Strings(resources)
	if len(resources) == 0 {
		status.Phase, status.Message = "waiting-for-allocation", pendingMessage(v.Owned)
		return
	}
	status.Phase = "acquiring"
	status.Message = fmt.Sprintf("creating %d single-card reservations concurrently", len(resources))
	if err := createBatch(ctx, c.API, c.Config, in.Node, resources, in.RuntimeAPIs); err != nil {
		status.Phase, status.Message = "blocked", err.Error()
	}
	return
}

func keys[V any](values map[string]V) []string {
	out := make([]string, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}

func pendingMessage(pods []core.Pod) string {
	for _, p := range pods {
		for _, s := range p.Status.ContainerStatuses {
			if s.State.Waiting != nil {
				return p.Name + ": " + s.State.Waiting.Reason
			}
		}
	}
	return "waiting for exact device IDs from kubelet PodResources"
}
