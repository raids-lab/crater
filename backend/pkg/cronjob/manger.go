package cronjob

import (
	"context"
	"sync"
	"time"

	"github.com/robfig/cron/v3"
	"k8s.io/client-go/kubernetes"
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
	// robfig entry ids are process-local, so they are tracked here by job name and never taken from the database
	entries map[string]cron.EntryID
	// scheduling is true only on the replica that won leader election and runs the scheduler
	scheduling bool
}

var _ manager.LeaderElectionRunnable = (*CronJobManager)(nil)

// NeedLeaderElection keeps the scheduler on the elected replica, so each job fires once per tick across replicas.
func (cm *CronJobManager) NeedLeaderElection() bool {
	return true
}

// Start runs the scheduler until the manager stops; losing leadership makes the manager exit the process.
func (cm *CronJobManager) Start(ctx context.Context) error {
	cm.SyncCronJob()
	<-ctx.Done()
	cm.StopCron()
	return nil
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
		cron:    cron.New(cron.WithLocation(time.Local)),
		entries: make(map[string]cron.EntryID),
	}
}

// GetScheduleState returns ok=false on a replica that does not run the scheduler, since it cannot see the leader's state.
func (cm *CronJobManager) GetScheduleState(name string) (state ScheduleState, ok bool) {
	cm.cronMutex.RLock()
	defer cm.cronMutex.RUnlock()

	if !cm.scheduling {
		return ScheduleState{}, false
	}
	id, found := cm.entries[name]
	if !found {
		return ScheduleState{}, true
	}
	entry := cm.cron.Entry(id)
	return ScheduleState{EntryID: id, Scheduled: entry.Valid(), NextRun: entry.Next}, true
}

// Timezone reports the offset cron specs are evaluated in; time.Local only ever names itself "Local".
func (cm *CronJobManager) Timezone() string {
	return "UTC" + time.Now().In(cm.cron.Location()).Format("-07:00")
}
