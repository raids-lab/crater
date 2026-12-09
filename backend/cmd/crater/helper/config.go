package helper

import (
	"fmt"
	"os"

	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
	"k8s.io/client-go/kubernetes"
	ctrl "sigs.k8s.io/controller-runtime"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/deviceview"
	"github.com/raids-lab/crater/internal/handler"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/crclient"
	"github.com/raids-lab/crater/pkg/cronjob"
	"github.com/raids-lab/crater/pkg/monitor"
)

// ConfigInitializer 封装配置初始化逻辑
type ConfigInitializer struct {
	backendConfig *config.Config
}

// NewConfigInitializer 创建新的ConfigInitializer实例
func NewConfigInitializer() *ConfigInitializer {
	return &ConfigInitializer{
		backendConfig: config.GetConfig(),
	}
}

// GetBackendConfig 获取后端配置
func (ci *ConfigInitializer) GetBackendConfig() *config.Config {
	return ci.backendConfig
}

// LoadDebugEnvironment 加载调试环境变量
func (ci *ConfigInitializer) LoadDebugEnvironment() error {
	if !gin.IsDebugging() {
		return nil
	}

	err := godotenv.Load(".debug.env")
	if err != nil {
		return err
	}

	be := os.Getenv("CRATER_BE_PORT")
	if be == "" {
		return fmt.Errorf("CRATER_BE_PORT is not set in .debug.env")
	}

	if be[0] == ':' {
		ci.backendConfig.Port = be
	} else {
		ci.backendConfig.Port = ":" + be
	}

	if ex := os.Getenv("CRATER_SCHED_EX_PORT"); ex != "" {
		if ex[0] == ':' {
			ci.backendConfig.SchedulerExtenderPort = ex
		} else {
			ci.backendConfig.SchedulerExtenderPort = ":" + ex
		}
	}

	return nil
}

// InitializeRegisterConfig 初始化注册配置
func (ci *ConfigInitializer) InitializeRegisterConfig() (*handler.RegisterConfig, error) {
	registerConfig := &handler.RegisterConfig{}

	// get k8s config
	cfg := ctrl.GetConfigOrDie()
	registerConfig.KubeConfig = cfg

	// kube clientset
	clientset, err := kubernetes.NewForConfig(cfg)
	if err != nil {
		return nil, err
	}
	registerConfig.KubeClient = clientset

	// init db
	query.SetDefault(query.GetDB())

	// init prometheus client
	prometheusClient := monitor.NewPrometheusClient(ci.backendConfig.PrometheusAPI)
	registerConfig.PrometheusClient = prometheusClient

	return registerConfig, nil
}

// SetupManagerDependencies 设置管理器依赖项
func (ci *ConfigInitializer) SetupManagerDependencies(registerConfig *handler.RegisterConfig, mgr ctrl.Manager) error {
	registerConfig.Client = mgr.GetClient()
	if os.Getenv("CRATER_DEVICE_OBSERVER_ENABLED") == "true" {
		registerConfig.DeviceService = deviceview.New(registerConfig.KubeClient, query.GetDB())
		if err := mgr.Add(registerConfig.DeviceService); err != nil {
			return err
		}
	}

	registerConfig.ConfigService = service.NewConfigService(query.Q)
	registerConfig.AgentConfigService = service.NewAgentConfigService(query.GetDB(), registerConfig.ConfigService)
	registerConfig.AgentConversationService = service.NewAgentConversationService(query.GetDB())
	registerConfig.BillingService = service.NewBillingService(query.Q)
	registerConfig.StatisticsService = service.NewStatisticsService(query.Q)
	registerConfig.QueueQuotaService = service.NewQueueQuotaService(query.Q, registerConfig.ConfigService)
	registerConfig.UserBanService = service.NewUserBanService(query.Q)

	registerConfig.GpuAnalysisService = service.NewGpuAnalysisService(
		query.Q,
		registerConfig.KubeConfig,
		registerConfig.KubeClient,
		registerConfig.PrometheusClient.(*monitor.PrometheusClient),
		registerConfig.ConfigService,
	)

	registerConfig.CronJobManager = cronjob.NewCronJobManager(
		registerConfig.Client,
		registerConfig.KubeClient,
		registerConfig.PrometheusClient,
		registerConfig.GpuAnalysisService,
		registerConfig.BillingService,
		registerConfig.StatisticsService,
	)

	registerConfig.ConfigService.SetCronJobManager(registerConfig.CronJobManager)
	registerConfig.BillingService.SetCronJobManager(registerConfig.CronJobManager)

	if !ci.backendConfig.DisableBackgroundWorkers {
		if err := mgr.Add(registerConfig.CronJobManager); err != nil {
			return fmt.Errorf("unable to add cron job scheduler: %w", err)
		}
	}

	// 初始化 ServiceManager
	registerConfig.ServiceManager = crclient.NewServiceManager(mgr.GetClient(), registerConfig.KubeClient)
	return nil
}
