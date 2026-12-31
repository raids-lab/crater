// Copyright 2026 The Crater Project Team, RAIDS-Lab
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package cronjob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/robfig/cron/v3"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
)

const (
	configSyncInterval = 5 * time.Second
	configReadTimeout  = 3 * time.Second
)

type configSignature struct {
	ID         uint
	Type       model.CronJobType
	Spec       string
	Parameters string
	Paused     bool
}

func signature(config *model.CronJobConfig) (configSignature, error) {
	raw := config.Config
	if len(raw) == 0 {
		raw = []byte("null")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		return configSignature{}, err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		if err == nil {
			return configSignature{}, errors.New("multiple JSON values")
		}
		return configSignature{}, fmt.Errorf("invalid trailing JSON: %w", err)
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return configSignature{}, err
	}
	return configSignature{
		ID: config.ID, Type: config.Type, Spec: config.Spec,
		Parameters: string(canonical), Paused: config.IsSuspended(),
	}, nil
}

type entryUpdate struct {
	config    *model.CronJobConfig
	signature configSignature
	schedule  cron.Schedule
	callback  cron.FuncJob
	err       error
}

func (cm *CronJobManager) lockConfig(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case cm.configGate <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (cm *CronJobManager) unlockConfig() { <-cm.configGate }

// reconcileCron serializes DB snapshots with this replica's configuration writes.
// cronMutex is held only while inspecting or applying local scheduler state.
func (cm *CronJobManager) reconcileCron(ctx context.Context) error {
	if err := cm.lockConfig(ctx); err != nil {
		return err
	}
	defer cm.unlockConfig()
	readCtx, cancel := context.WithTimeout(ctx, configReadTimeout)
	defer cancel()
	var configs []*model.CronJobConfig
	if err := query.Q.DB().WithContext(readCtx).Find(&configs).Error; err != nil {
		return err
	}
	return cm.applyConfigs(ctx, configs, true)
}

func (cm *CronJobManager) prepareEntryUpdates(configs []*model.CronJobConfig) (updates []entryUpdate, seen map[string]bool) {
	updates = make([]entryUpdate, 0, len(configs))
	seen = make(map[string]bool, len(configs))
	for _, config := range configs {
		seen[config.Name] = true
		sig, err := signature(config)
		cm.cronMutex.RLock()
		previous, known := cm.applied[config.Name]
		cm.cronMutex.RUnlock()
		if err == nil && known && previous == sig {
			continue
		}
		update := entryUpdate{config: config, signature: sig, err: err}
		if err == nil && !sig.Paused {
			update.schedule, update.callback, update.err = cm.buildConfiguredEntry(config)
		}
		updates = append(updates, update)
	}
	return updates, seen
}

func (cm *CronJobManager) applyConfigs(ctx context.Context, configs []*model.CronJobConfig, complete bool) error {
	cm.cronMutex.RLock()
	active := cm.scheduling
	cm.cronMutex.RUnlock()
	if !active {
		return nil
	}
	updates, seen := cm.prepareEntryUpdates(configs)
	cm.cronMutex.Lock()
	defer cm.cronMutex.Unlock()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !cm.scheduling {
		return nil
	}
	if complete {
		for name := range cm.entries {
			if !seen[name] {
				cm.removeEntry(name)
				delete(cm.applied, name)
			}
		}
		for name := range cm.applied {
			if !seen[name] {
				delete(cm.applied, name)
			}
		}
	}
	var failures []error
	for _, update := range updates {
		name := update.config.Name
		if update.err != nil {
			cm.removeEntry(name)
			delete(cm.applied, name)
			failures = append(failures, fmt.Errorf("invalid cron job %s: %w", name, update.err))
			continue
		}
		if update.signature.Paused {
			cm.removeEntry(name)
		} else {
			cm.replaceEntry(name, update.schedule, update.callback)
		}
		cm.applied[name] = update.signature
		klog.InfoS("Applied cron configuration", "job", name, "paused", update.signature.Paused)
	}
	return errors.Join(failures...)
}
