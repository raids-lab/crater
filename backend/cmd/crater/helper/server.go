package helper

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"time"

	"k8s.io/klog/v2"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/healthz"
	"sigs.k8s.io/controller-runtime/pkg/manager"

	"github.com/raids-lab/crater/internal"
	"github.com/raids-lab/crater/internal/handler"
	"github.com/raids-lab/crater/pkg/config"
)

// ServerRunner 封装服务器运行逻辑
type ServerRunner struct {
	backendConfig *config.Config
	managerCancel context.CancelFunc
	managerDone   chan struct{}
	managerErr    error
}

// NewServerRunner 创建新的ServerRunner实例
func NewServerRunner(backendConfig *config.Config) *ServerRunner {
	return &ServerRunner{
		backendConfig: backendConfig,
	}
}

// SetupLogger 设置日志记录器
func (sr *ServerRunner) SetupLogger() {
	ctrl.SetLogger(klog.NewKlogr())
}

// StartManager 启动管理器
func (sr *ServerRunner) StartManager(ctx context.Context, mgr manager.Manager) error {
	klog.Info("starting manager")
	managerCtx, cancel := context.WithCancel(ctx)
	sr.managerCancel = cancel
	sr.managerDone = make(chan struct{})
	go func() {
		sr.managerErr = mgr.Start(managerCtx)
		close(sr.managerDone)
		cancel()
	}()

	if !mgr.GetCache().WaitForCacheSync(managerCtx) {
		stopErr := sr.stopManager()
		if ctx.Err() != nil {
			return errors.Join(ctx.Err(), stopErr)
		}
		return errors.Join(fmt.Errorf("manager cache failed to synchronize"), stopErr)
	}
	select {
	case <-sr.managerDone:
		if ctx.Err() != nil {
			return errors.Join(ctx.Err(), sr.managerErr)
		}
		return errors.Join(fmt.Errorf("manager stopped before HTTP startup"), sr.managerErr)
	default:
	}
	klog.Info("cache sync success")
	return nil
}

var (
	readHeaderTimeout  = 10 * time.Second // 设置读取头部的超时时间
	cancelTimeout      = 10 * time.Second // 设置取消操作的超时时间
	managerStopTimeout = 30 * time.Second
)

// StartServer 启动HTTP服务器
func (sr *ServerRunner) StartServer(ctx context.Context, registerConfig *handler.RegisterConfig) error {
	klog.Info("starting server")
	backend := internal.Register(registerConfig)

	// reference: https://gin-gonic.com/en/docs/examples/graceful-restart-or-stop
	srv := &http.Server{
		Addr:              sr.backendConfig.Port,
		Handler:           backend,
		ReadHeaderTimeout: readHeaderTimeout,
	}

	return sr.runHTTPServer(ctx, srv)
}

// runHTTPServer uses the same cancellation source as the manager. A manager
// failure must also close the API, rather than leave a healthy-looking process.
func (sr *ServerRunner) runHTTPServer(ctx context.Context, srv *http.Server) error {
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.ListenAndServe() }()
	var runErr error
	select {
	case <-ctx.Done():
	case <-sr.managerDone:
		if sr.managerErr == nil && ctx.Err() == nil {
			runErr = fmt.Errorf("manager stopped unexpectedly")
		}
	case err := <-serveErr:
		if !errors.Is(err, http.ErrServerClosed) {
			runErr = fmt.Errorf("serve HTTP: %w", err)
		}
	}
	if sr.managerCancel != nil {
		sr.managerCancel()
	}
	select {
	case <-sr.managerDone:
		if sr.managerErr != nil {
			// Preserve fail-fast exit after lease loss. Waiting for HTTP requests
			// here could keep the former leader alive while another takes over.
			return errors.Join(runErr, sr.managerErr, srv.Close())
		}
	default:
	}
	klog.Info("stopping HTTP server and background manager")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), cancelTimeout)
	defer cancel()
	shutdownErr := srv.Shutdown(shutdownCtx)
	return errors.Join(runErr, shutdownErr, sr.stopManager())
}

func (sr *ServerRunner) stopManager() error {
	if sr.managerDone == nil {
		return nil
	}
	sr.managerCancel()
	timer := time.NewTimer(managerStopTimeout)
	defer timer.Stop()
	select {
	case <-sr.managerDone:
		klog.Info("manager stopped")
		return sr.managerErr
	case <-timer.C:
		return fmt.Errorf("timed out waiting for manager shutdown")
	}
}

// SetupHealthChecks 设置健康检查
func (sr *ServerRunner) SetupHealthChecks(mgr manager.Manager) {
	if err := mgr.AddHealthzCheck("healthz", healthz.Ping); err != nil {
		klog.Error(err, "unable to set up health check")
		os.Exit(1)
	}
	if err := mgr.AddReadyzCheck("readyz", healthz.Ping); err != nil {
		klog.Error(err, "unable to set up ready check")
		os.Exit(1)
	}
}
