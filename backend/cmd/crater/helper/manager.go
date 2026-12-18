package helper

import (
	"context"
	"fmt"

	"k8s.io/apimachinery/pkg/runtime"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/dynamic"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/rest"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	metricsserver "sigs.k8s.io/controller-runtime/pkg/metrics/server"
	schedulerpluginsv1alpha1 "sigs.k8s.io/scheduler-plugins/apis/scheduling/v1alpha1"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/internal/handler"
	"github.com/raids-lab/crater/internal/reclaim"
	"github.com/raids-lab/crater/internal/service/deployment"
	"github.com/raids-lab/crater/internal/service/workload"
	"github.com/raids-lab/crater/pkg/aitaskctl"
	aisystemv1alpha1 "github.com/raids-lab/crater/pkg/apis/aijob/v1alpha1"
	recommenddljob "github.com/raids-lab/crater/pkg/apis/recommenddljob/v1"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/extender"
	"github.com/raids-lab/crater/pkg/imageregistry"
	"github.com/raids-lab/crater/pkg/indexer"
	"github.com/raids-lab/crater/pkg/packer"
	"github.com/raids-lab/crater/pkg/reconciler"
	"github.com/raids-lab/crater/pkg/util"
)

// ManagerSetup 封装manager相关的设置逻辑
type ManagerSetup struct {
	kubeConfig    *rest.Config
	backendConfig *config.Config
}

// NewManagerSetup 创建新的ManagerSetup实例
func NewManagerSetup(cfg *rest.Config, backendConfig *config.Config) *ManagerSetup {
	return &ManagerSetup{
		kubeConfig:    cfg,
		backendConfig: backendConfig,
	}
}

func (ms *ManagerSetup) managerOptions() ctrl.Options {
	scheme := runtime.NewScheme()

	utilruntime.Must(clientgoscheme.AddToScheme(scheme))
	utilruntime.Must(schedulerpluginsv1alpha1.AddToScheme(scheme))

	return ctrl.Options{
		Scheme: scheme,
		Metrics: metricsserver.Options{
			BindAddress: "0",
		},
		HealthProbeBindAddress: "0",
		LeaderElection:         ms.backendConfig.EnableLeaderElection && !ms.backendConfig.DisableBackgroundWorkers,
		LeaderElectionID:       "0566f233.crater.raids-lab.github.io",
	}
}

// CreateCRDManager 创建CRD管理器
func (ms *ManagerSetup) CreateCRDManager() (manager.Manager, error) {
	mgr, err := ctrl.NewManager(ms.kubeConfig, ms.managerOptions())
	if err != nil {
		return nil, fmt.Errorf("unable to create manager: %w", err)
	}

	return mgr, nil
}

// SetupCustomCRDAddon 设置自定义CRD附加组件
func (ms *ManagerSetup) SetupCustomCRDAddon(
	mgr manager.Manager,
	registerConfig *handler.RegisterConfig,
	stopCh context.Context,
) error {
	reclaim.Configure(ms.backendConfig)
	dynamicClient, err := dynamic.NewForConfig(ms.kubeConfig)
	if err != nil {
		return fmt.Errorf("create data reclaim client: %w", err)
	}
	registerConfig.DataReclaim = reclaim.NewService(registerConfig.KubeClient, dynamicClient)
	if reclaim.Enabled() && !ms.backendConfig.DisableBackgroundWorkers {
		if err := mgr.Add(registerConfig.DataReclaim); err != nil {
			return fmt.Errorf("register data reclaim worker: %w", err)
		}
	}
	// Setup AIJob
	if err := ms.setupEMIASJob(mgr, registerConfig, stopCh); err != nil {
		return err
	}

	// Setup SPJob
	if err := ms.setupSEACSJob(mgr); err != nil {
		return err
	}

	// Setup ImagePacker
	if err := ms.setupImagePacker(mgr, registerConfig); err != nil {
		return err
	}

	// Setup Volcano
	if err := ms.setupVolcano(mgr, registerConfig); err != nil {
		return err
	}

	// Setup Indexeres
	if err := indexer.SetupIndexers(mgr); err != nil {
		return err
	}

	return nil
}

// setupEMIASJob 设置AIJob相关组件
func (ms *ManagerSetup) setupEMIASJob(mgr manager.Manager, registerConfig *handler.RegisterConfig, stopCh context.Context) error {
	var taskCtrl aitaskctl.TaskControllerInterface
	if ms.backendConfig.SchedulerPlugins.EMIAS.Enable {
		utilruntime.Must(aisystemv1alpha1.AddToScheme(mgr.GetScheme()))

		// 1. init task controller
		jobStatusChan := make(chan util.JobStatusChan)

		taskCtrl = aitaskctl.NewTaskController(
			registerConfig.ServiceManager,
			mgr.GetClient(),
			registerConfig.KubeClient,
			jobStatusChan,
		)
		err := taskCtrl.Init()
		if err != nil {
			return fmt.Errorf("unable to set up task controller: %w", err)
		}
		if ms.backendConfig.DisableBackgroundWorkers {
			registerConfig.AITaskCtrl = taskCtrl
			return nil
		}

		// 2. init job controller
		jobReconciler := reconciler.NewAIJobReconciler(
			mgr.GetClient(),
			mgr.GetScheme(),
			jobStatusChan,
		)
		err = jobReconciler.SetupWithManager(mgr)
		if err != nil {
			return fmt.Errorf("unable to set up job controller: %w", err)
		}

		// 3. profiler config
		if ms.backendConfig.SchedulerPlugins.EMIAS.EnableProfiling {
			aijobProfiler := aitaskctl.NewProfiler(mgr, registerConfig.PrometheusClient, ms.backendConfig.SchedulerPlugins.EMIAS.ProfilingTimeout)
			taskCtrl.SetProfiler(aijobProfiler)
			aijobProfiler.Start(stopCh)
		}

		err = taskCtrl.Start(stopCh)
		if err != nil {
			return fmt.Errorf("unable to start task controller: %w", err)
		}
	}
	registerConfig.AITaskCtrl = taskCtrl
	return nil
}

// setupSEACSJob 设置SPJob相关组件
func (ms *ManagerSetup) setupSEACSJob(mgr manager.Manager) error {
	if ms.backendConfig.SchedulerPlugins.SEACS.Enable {
		utilruntime.Must(recommenddljob.AddToScheme(mgr.GetScheme()))
	}
	return nil
}

// setupImagePacker 设置ImagePacker相关组件
func (ms *ManagerSetup) setupImagePacker(mgr manager.Manager, registerConfig *handler.RegisterConfig) error {
	imageRegistry := imageregistry.NewImageRegistry()
	registerConfig.ImagePacker = packer.GetImagePackerMgr(mgr.GetClient())
	registerConfig.ImageRegistry = imageRegistry
	if ms.backendConfig.DisableBackgroundWorkers {
		return nil
	}
	buildkitReconciler := reconciler.NewBuildKitReconciler(
		mgr.GetClient(),
		mgr.GetScheme(),
		imageRegistry,
	)
	err := buildkitReconciler.SetupWithManager(mgr)
	if err != nil {
		return fmt.Errorf("unable to set up buildkit controller: %w", err)
	}
	// Setup model download reconciler
	modelDownloadReconciler := reconciler.NewModelDownloadReconciler(
		mgr.GetClient(),
		registerConfig.KubeClient,
		mgr.GetScheme(),
	)
	err = modelDownloadReconciler.SetupWithManager(mgr)
	if err != nil {
		return fmt.Errorf("unable to set up model download controller: %w", err)
	}

	return nil
}

func (ms *ManagerSetup) setupWorkloadStore(mgr manager.Manager, registerConfig *handler.RegisterConfig) workload.Store {
	store := workload.Store{Reader: mgr.GetAPIReader(), Writer: mgr.GetClient(), Namespace: ms.backendConfig.Namespaces.Job}
	registerConfig.QueueQuotaService.ExtraUsageProvider = store.ExtraUsage
	return store
}

func (ms *ManagerSetup) setupDeployments(mgr manager.Manager, store workload.Store) error {
	dep := &reconciler.DeploymentReconciler{
		Store:    store,
		Recorder: mgr.GetEventRecorderFor("custom-service"),
	}
	if err := dep.SetupWithManager(mgr); err != nil {
		return fmt.Errorf("register deployment reconciler: %w", err)
	}
	if err := mgr.Add(&deployment.Reservations{Store: store}); err != nil {
		return fmt.Errorf("register reservation worker: %w", err)
	}
	return nil
}

// setupVolcano 设置Volcano相关组件
func (ms *ManagerSetup) setupVolcano(mgr manager.Manager, registerConfig *handler.RegisterConfig) error {
	utilruntime.Must(scheduling.AddToScheme(mgr.GetScheme()))
	utilruntime.Must(batch.AddToScheme(mgr.GetScheme()))

	store := ms.setupWorkloadStore(mgr, registerConfig)
	queueWarnings := extender.NewQueueWarnings(registerConfig.KubeClient, ms.backendConfig.Namespaces.Job)
	if err := mgr.Add(queueWarnings); err != nil {
		return fmt.Errorf("unable to add queue warnings informer: %w", err)
	}
	registerConfig.QueueWarnings = queueWarnings
	if ms.backendConfig.DisableBackgroundWorkers {
		return nil
	}

	if err := ms.setupDeployments(mgr, store); err != nil {
		return err
	}
	vcjobReconciler := reconciler.NewVcJobReconciler(
		mgr.GetClient(),
		mgr.GetScheme(),
		registerConfig.PrometheusClient,
		registerConfig.KubeClient,
		registerConfig.BillingService,
	)
	if err := vcjobReconciler.SetupWithManager(mgr); err != nil {
		return fmt.Errorf("unable to set up vcjob controller: %w", err)
	}

	// No port means the endpoint stays off: answering volcano requires a matching configmap change.
	if ms.backendConfig.SchedulerExtenderPort != "" {
		extenderServer := extender.New(
			mgr.GetClient(),
			mgr.GetEventRecorderFor(extender.EventSource),
			registerConfig.QueueQuotaService,
			registerConfig.ConfigService,
			ms.backendConfig.SchedulerExtenderPort,
			store,
		)
		if err := mgr.Add(extenderServer); err != nil {
			return fmt.Errorf("unable to add volcano extender endpoint: %w", err)
		}
	}
	return nil
}
