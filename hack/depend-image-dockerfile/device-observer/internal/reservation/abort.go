package reservation

import (
	"context"
	"errors"
	"fmt"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/observer"
	core "k8s.io/api/core/v1"
)

// Stop a failed sweep rather than repeatedly banning the node. Preserve only
// exact, still-needed reservations, remove surplus/unknown holders, and make
// the uncovered targets explicit. A changed retry annotation starts a new try.
func (c *Controller) abortAttempt(ctx context.Context, in Input, v View, keep map[string]bool, s *Status) {
	c.state.Attempt.Failed = true
	s.Phase, s.RetryRequired = "reservation-failed", true
	s.Message = fmt.Sprintf("reservation did not converge within %s; review remaining targets and change Node annotation %s to retry", c.timeout(), RetryAnnotation)
	var errs []error
	if err := c.saveState(); err != nil {
		errs = append(errs, err)
	} else {
		var surplus []core.Pod
		for _, p := range v.Owned {
			if !keep[p.Name] && p.DeletionTimestamp == nil {
				surplus = append(surplus, p)
			}
		}
		if err := deleteBatch(ctx, c.API, c.Config, in.Node, surplus); err != nil {
			errs = append(errs, err)
		}
	}
	if err := setBarrier(ctx, c.API, in.Node, c.Config.Namespace, false); err != nil {
		errs = append(errs, err)
	} else {
		s.Barrier = false
	}
	if err := errors.Join(errs...); err != nil {
		s.Message += ": " + err.Error()
	}
}

func cloneFaults(faults []FaultStatus) []FaultStatus {
	out := append([]FaultStatus(nil), faults...)
	for i := range out {
		out[i].Evidence = append([]observer.Condition(nil), out[i].Evidence...)
		for j := range out[i].Evidence {
			if out[i].Evidence[j].Value != nil {
				value := *out[i].Evidence[j].Value
				out[i].Evidence[j].Value = &value
			}
		}
	}
	return out
}
