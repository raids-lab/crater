package cronjob

import (
	"context"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"k8s.io/client-go/kubernetes"
	"k8s.io/klog/v2"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	"github.com/raids-lab/crater/pkg/cleaner"
	"github.com/raids-lab/crater/pkg/monitor"
	"github.com/raids-lab/crater/pkg/patrol"
)

type CronJobManager struct {
	Client         client.Client
	KubeClient     kubernetes.Interface
	PromClient     monitor.PrometheusInterface
	cleanerClients *cleaner.Clients
	patrolClients  *patrol.Clients
	cron           *cron.Cron
	cronMutex      sync.RWMutex
	configGate     chan struct{}
	applied        map[string]configSignature
	// robfig entry ids are process-local, so they are tracked here by job name and never taken from the database
	entries    map[string]cron.EntryID
	runContext context.Context
	runCancel  context.CancelFunc
	// scheduling is true only on the replica that won leader election and runs the scheduler
	scheduling bool
}

var _ manager.LeaderElectionRunnable = (*CronJobManager)(nil)

// NeedLeaderElection allows only the elected replica to dispatch scheduled jobs.
func (cm *CronJobManager) NeedLeaderElection() bool {
	return true
}

// Start runs the scheduler until the manager stops; losing leadership makes the manager exit the process.
func (cm *CronJobManager) Start(ctx context.Context) error {
	if ctx.Err() != nil {
		cm.StopCron()
		return nil
	}
	cm.cronMutex.Lock()
	cm.runCancel()
	cm.runContext, cm.runCancel = context.WithCancel(ctx)
	cm.cronMutex.Unlock()
	klog.Info("starting cron scheduler")
	cm.SyncCronJob()
	ticker := time.NewTicker(configSyncInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			klog.Info("stopping cron scheduler")
			cm.StopCron()
			return nil
		case <-ticker.C:
			if err := cm.reconcileCron(ctx); err != nil && ctx.Err() == nil {
				klog.ErrorS(err, "Could not synchronize cron configurations")
			}
		}
	}
}

// ScheduleState describes what this process's scheduler actually holds for a job.
type ScheduleState struct {
	EntryID   cron.EntryID
	Scheduled bool
	NextRun   time.Time
}

func NewCronJobManager(
	cli client.Client,
	kubeClient kubernetes.Interface,
	promClient monitor.PrometheusInterface,
	gpuAnalysisService patrol.GpuAnalysisServiceInterface,
	billingService patrol.BillingServiceInterface,
	statisticsService patrol.StatisticsServiceInterface,
) *CronJobManager {
	runContext, runCancel := context.WithCancel(context.Background())
	return &CronJobManager{
		Client:     cli,
		KubeClient: kubeClient,
		PromClient: promClient,
		cleanerClients: &cleaner.Clients{
			Client:     cli,
			KubeClient: kubeClient,
			PromClient: promClient,
		},
		patrolClients: &patrol.Clients{
			Client:             cli,
			KubeClient:         kubeClient,
			PromClient:         promClient,
			GpuAnalysisService: gpuAnalysisService,
			BillingService:     billingService,
			StatisticsService:  statisticsService,
		},
		cron:       cron.New(cron.WithLocation(time.Local)),
		entries:    make(map[string]cron.EntryID),
		applied:    make(map[string]configSignature),
		configGate: make(chan struct{}, 1),
		runContext: runContext,
		runCancel:  runCancel,
	}
}

func (cm *CronJobManager) executionContext() context.Context {
	cm.cronMutex.RLock()
	defer cm.cronMutex.RUnlock()
	return cm.runContext
}

// ScheduleStates reads every job from a single scheduler snapshot, because each Entries call copies the whole table.
// It returns ok=false on a replica that does not run the scheduler, since that replica cannot see the leader's state.
func (cm *CronJobManager) ScheduleStates() (states map[string]ScheduleState, ok bool) {
	cm.cronMutex.RLock()
	defer cm.cronMutex.RUnlock()

	if !cm.scheduling {
		return nil, false
	}
	snapshot := cm.cron.Entries()
	nextRuns := make(map[cron.EntryID]time.Time, len(snapshot))
	for i := range snapshot {
		nextRuns[snapshot[i].ID] = snapshot[i].Next
	}
	states = make(map[string]ScheduleState, len(cm.entries))
	for name, id := range cm.entries {
		next, found := nextRuns[id]
		states[name] = ScheduleState{EntryID: id, Scheduled: found, NextRun: next}
	}
	return states, true
}

// Timezone reports the offset cron specs are evaluated in; time.Local only ever names itself "Local".
func (cm *CronJobManager) Timezone() string {
	return "UTC" + time.Now().In(cm.cron.Location()).Format("-07:00")
}
