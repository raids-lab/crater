package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/raids-lab/crater/hack/depend-image-dockerfile/device-observer/internal/reservation"
	core "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/util/validation"
)

type reservationFlags struct {
	enabled          *bool
	image            *string
	interval, settle *time.Duration
	timeout          *time.Duration
}

func registerReservationFlags() reservationFlags {
	return reservationFlags{
		enabled:  flag.Bool("reservations", false, "reserve externally occupied cards with single-card Pods in POD_NAMESPACE"),
		image:    flag.String("reservation-image", "registry.aliyuncs.com/google_containers/pause:3.10", "cached image for single-card reservation Pods"),
		interval: flag.Duration("reservation-interval", 2*time.Second, "independent external-occupancy sampling interval"),
		settle:   flag.Duration("reservation-settle", 5*time.Second, "stable allocation observation window while normal scheduling is paused"),
		timeout:  flag.Duration("reservation-timeout", 2*time.Minute, "maximum acquisition/release attempt before cleaning surplus Pods and resuming scheduling"),
	}
}

func (f reservationFlags) start(ctx context.Context, sampler reservation.Sampler, statePath string, mux *http.ServeMux) error {
	if !*f.enabled {
		return nil
	}
	namespace := os.Getenv("POD_NAMESPACE")
	if len(validation.IsDNS1123Label(namespace)) != 0 {
		return fmt.Errorf("reservations require a valid POD_NAMESPACE")
	}
	if *f.interval <= 0 || *f.settle < *f.interval || *f.timeout <= *f.settle || *f.image == "" {
		return fmt.Errorf("reservations require an image, a positive interval, settle >= interval, and timeout > settle")
	}
	var secrets []core.LocalObjectReference
	if value := os.Getenv("RESERVATION_IMAGE_PULL_SECRETS"); value != "" {
		if err := json.Unmarshal([]byte(value), &secrets); err != nil {
			return fmt.Errorf("reservation image pull secrets: %w", err)
		}
	}
	sampler.Config.Namespace, sampler.Config.Image = namespace, *f.image
	sampler.Config.Interval, sampler.Config.Settle = *f.interval, *f.settle
	sampler.Config.Timeout = *f.timeout
	sampler.Config.ImagePullSecrets = secrets
	sampler.Config.LockPath = filepath.Join(filepath.Dir(statePath), "reservation.lock")
	sampler.Config.StatePath = filepath.Join(filepath.Dir(statePath), "reservations.json")
	controller := &reservation.Controller{Config: sampler.Config, API: sampler.API}
	mux.HandleFunc("GET /v1/reservations", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(controller.Status())
	})
	go controller.Run(ctx, &sampler)
	return nil
}
