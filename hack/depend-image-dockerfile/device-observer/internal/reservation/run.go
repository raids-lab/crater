package reservation

import (
	"context"
	"log"
	"os"
	"syscall"
	"time"
)

// Run uses the existing host state directory to keep two overlapping observer
// processes from reconciling the same node. Closing the FD releases ownership.
func (c *Controller) Run(ctx context.Context, sampler *Sampler) {
	file, err := os.OpenFile(c.Config.LockPath, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		c.publish(Status{Phase: "blocked", Message: err.Error(), ObservedAt: time.Now().UTC()})
		return
	}
	defer file.Close()
	ticker := time.NewTicker(c.Config.Interval)
	defer ticker.Stop()
	locked := false
	previous := ""
	for {
		if !locked {
			err = syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
			locked = err == nil
			if !locked {
				c.publish(Status{Phase: "waiting-for-owner", Message: err.Error(), ObservedAt: time.Now().UTC()})
			}
		}
		if locked {
			iteration, cancel := context.WithTimeout(ctx, 15*time.Second)
			in, err := sampler.Sample(iteration)
			status := c.Step(iteration, in, err)
			cancel()
			if value := status.Phase + ": " + status.Message; value != previous {
				log.Printf("device reservation %s", value)
				previous = value
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
