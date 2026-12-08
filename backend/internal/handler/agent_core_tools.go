package handler

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/apimachinery/pkg/util/validation"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/service/jobqueue"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/ceph"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

func agentQuery[Options any](
	mgr *AgentMgr, read func(*gin.Context, *service.AgentContextClaims, Options) (any, error),
) gin.HandlerFunc {
	return func(c *gin.Context) {
		claims, ok := mgr.getInternalAgentClaims(c)
		if !ok {
			return
		}
		var options Options
		if err := c.ShouldBindQuery(&options); err != nil {
			resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "invalid Agent query"))
			return
		}
		if name := c.Param("name"); name != "" && !agentResourceName(name) {
			resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("invalid resource name"))
			return
		}
		result, err := read(c, claims, options)
		if err != nil {
			resputil.HandleError(c, err)
			return
		}
		resputil.Success(c, result)
	}
}

func agentResourceName(name string) bool {
	return len(validation.IsDNS1123Subdomain(name)) == 0
}

func (mgr *AgentMgr) registerCoreTools(g *gin.RouterGroup) {
	g.GET("/gpu-utilization", agentQuery(mgr, mgr.agentGPUUtilization))
	g.GET("/jobs/:name/resource-metrics", agentQuery(mgr, mgr.agentJobMetrics))
	g.GET("/nodes/:name/network-metrics", agentQuery(mgr, mgr.agentNodeNetworkMetrics))
	g.GET("/jobs/:name/logs", agentQuery(mgr, mgr.agentJobLogs))
	g.GET("/account-queue", agentQuery(mgr, mgr.agentJobQueue))
	g.GET("/resource-quota", agentQuery(mgr, mgr.agentResourceQuota))
	g.GET("/nodes/:name/health", agentQuery(mgr, mgr.agentNodeHealth))
	g.GET("/models", agentQuery(mgr, agentListData(model.DataTypeModel)))
	g.GET("/datasets", agentQuery(mgr, agentListData(model.DataTypeDataset)))
	g.GET("/images", agentQuery(mgr, agentListImages))
	g.GET("/storage-quota", agentQuery(mgr, mgr.agentStorageQuota))
}

type agentGPUQuery struct {
	Nodes         []string `form:"node" binding:"required,min=1,max=8,dive,required,max=253"`
	Device        string   `form:"device" binding:"omitempty,max=16,numeric"`
	WindowSeconds int      `form:"windowSeconds,default=300" binding:"min=60,max=900"`
}

func (mgr *AgentMgr) agentGPUUtilization(c *gin.Context, claims *service.AgentContextClaims, options agentGPUQuery) (any, error) {
	slices.Sort(options.Nodes)
	nodes := slices.Compact(options.Nodes)
	for _, node := range nodes {
		if !agentResourceName(node) {
			return nil, bizerr.BadRequest.ParameterError.New("invalid node name")
		}
	}
	return mgr.diagnostics.GetGPUUtilization(c.Request.Context(), claims, mgr.agentMonitor,
		nodes, options.Device, time.Duration(options.WindowSeconds)*time.Second)
}

type agentJobMetricsQuery struct {
	Pod           string   `form:"pod" binding:"max=253"`
	WindowSeconds int      `form:"windowSeconds" binding:"min=0,max=14400"`
	FromStart     bool     `form:"fromStart"`
	Metrics       []string `form:"metric" binding:"max=4,unique,dive,required,max=24"`
}

func (mgr *AgentMgr) agentJobMetrics(c *gin.Context, claims *service.AgentContextClaims, options agentJobMetricsQuery) (any, error) {
	if options.Pod != "" && !agentResourceName(options.Pod) {
		return nil, bizerr.BadRequest.ParameterError.New("invalid pod name")
	}
	return mgr.diagnostics.GetResourceMetrics(c.Request.Context(), claims, mgr.agentMonitor,
		c.Param("name"), service.AgentJobMetricOptions{
			Pod: options.Pod, Window: time.Duration(options.WindowSeconds) * time.Second,
			FromStart: options.FromStart, Metrics: options.Metrics,
		})
}

type agentNodeNetworkQuery struct {
	WindowSeconds int `form:"windowSeconds,default=900" binding:"min=60,max=14400"`
}

func (mgr *AgentMgr) agentNodeNetworkMetrics(c *gin.Context, _ *service.AgentContextClaims, options agentNodeNetworkQuery) (any, error) {
	return mgr.platformRead.GetNodeNetworkMetrics(c.Request.Context(), mgr.agentMonitor,
		c.Param("name"), time.Duration(options.WindowSeconds)*time.Second)
}

type agentJobLogsQuery struct {
	Pod          string `form:"pod" binding:"max=253"`
	Container    string `form:"container" binding:"max=63"`
	TailLines    int64  `form:"tailLines,default=50" binding:"min=1,max=200"`
	SinceSeconds int64  `form:"sinceSeconds" binding:"min=0,max=86400"`
	Previous     bool   `form:"previous"`
	Keyword      string `form:"keyword" binding:"max=96"`
	Since        string `form:"since" binding:"max=40"`
	Until        string `form:"until" binding:"max=40"`
}

//nolint:gocritic // The typed read dispatcher binds a query value once before passing it to the service.
func (mgr *AgentMgr) agentJobLogs(c *gin.Context, claims *service.AgentContextClaims, options agentJobLogsQuery) (any, error) {
	if options.Pod != "" && !agentResourceName(options.Pod) {
		return nil, bizerr.BadRequest.ParameterError.New("invalid pod name")
	}
	since, until, err := parseAgentLogWindow(options.Since, options.Until, options.SinceSeconds)
	if err != nil {
		return nil, err
	}
	return mgr.diagnostics.GetLogs(c.Request.Context(), claims, c.Param("name"), &service.AgentJobLogOptions{
		Pod: options.Pod, Container: options.Container, TailLines: options.TailLines, SinceSeconds: options.SinceSeconds,
		Previous: options.Previous, Keyword: options.Keyword, Since: since, Until: until,
	})
}

func parseAgentLogWindow(start, end string, sinceSeconds int64) (since, until *time.Time, err error) {
	invalid := bizerr.BadRequest.ParameterError.New("use either sinceSeconds or an RFC3339 log window of at most 24 hours")
	if start == "" {
		if end != "" {
			return nil, nil, invalid
		}
		return nil, nil, nil
	}
	startTime, parseErr := time.Parse(time.RFC3339, start)
	if sinceSeconds != 0 || parseErr != nil {
		return nil, nil, invalid
	}
	since = &startTime
	if end != "" {
		endTime, parseErr := time.Parse(time.RFC3339, end)
		const maxLogWindow = 24 * time.Hour
		if parseErr != nil || !endTime.After(startTime) || endTime.Sub(startTime) > maxLogWindow {
			return nil, nil, invalid
		}
		until = &endTime
	}
	return since, until, nil
}

type agentQueueQuery struct {
	Page    int    `form:"page,default=1" binding:"min=1,max=1000"`
	Limit   int    `form:"limit,default=0" binding:"min=0,max=20"`
	Mine    bool   `form:"mine,default=false"`
	JobName string `form:"jobName" binding:"max=253"`
}

func (mgr *AgentMgr) agentJobQueue(c *gin.Context, claims *service.AgentContextClaims, options agentQueueQuery) (any, error) {
	if options.JobName != "" && !agentResourceName(options.JobName) {
		return nil, bizerr.BadRequest.ParameterError.New("invalid job name")
	}
	return jobqueue.ReadAgentSnapshot(c.Request.Context(), mgr.queueDB, mgr.queueWarnings, claims.AccountID, claims.UserID,
		jobqueue.AgentQueueOptions{Page: options.Page, Limit: options.Limit, Mine: options.Mine, JobName: options.JobName})
}

func (mgr *AgentMgr) agentNodeHealth(c *gin.Context, claims *service.AgentContextClaims, _ struct{}) (any, error) {
	return mgr.platformRead.GetNodeHealth(c.Request.Context(), claims.IdentityScope, c.Param("name"))
}

type agentQuotaResource struct {
	Used      string  `json:"used"`
	Running   string  `json:"running"`
	Pending   string  `json:"pending"`
	Limit     *string `json:"limit,omitempty"`
	Remaining *string `json:"remaining,omitempty"`
}

func (mgr *AgentMgr) agentResourceQuota(c *gin.Context, claims *service.AgentContextClaims, _ struct{}) (any, error) {
	if claims.AccountID == 0 {
		return nil, bizerr.Forbidden.PermissionDenied.New("an active account is required")
	}
	ctx := c.Request.Context()
	var account model.Account
	if err := query.GetDB().WithContext(ctx).Select("id", "name").First(&account, claims.AccountID).Error; err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read active account failed")
	}
	queue := vcqueue.ResolveJobQueueName(util.JWTMessage{UserID: claims.UserID, AccountID: claims.AccountID, AccountName: account.Name})
	summary, resolved, err := mgr.queueQuota.GetUserResourceUsageWithQuota(ctx, claims.UserID, claims.AccountID, queue)
	if err != nil {
		return nil, bizerr.Internal.ServiceError.Wrap(err, "read applicable queue quota failed")
	}
	resources := make(map[string]agentQuotaResource, len(summary.Resources))
	for name, row := range summary.Resources {
		result := agentQuotaResource{Used: row.Used, Running: row.Running, Pending: row.Pending}
		if row.HasLimit {
			limit, used := resource.MustParse(row.Limit), resource.MustParse(row.Used)
			limit.Sub(used)
			if limit.Sign() < 0 {
				limit = resource.Quantity{}
			}
			remaining := limit.String()
			result.Limit, result.Remaining = &row.Limit, &remaining
		}
		resources[name] = result
	}
	return gin.H{"queue": resolved.Name, "enabled": resolved.Enabled, "resources": resources,
		"runningJobs": summary.RunningJobs, "queuedJobs": summary.PendingJobs,
		"observedAt": time.Now(), "source": "Crater queue quota and recorded job requests"}, nil
}

type agentStorageQuery struct {
	Scope string `form:"scope,default=user" binding:"oneof=user account"`
}

func (mgr *AgentMgr) agentStorageQuota(c *gin.Context, claims *service.AgentContextClaims, options agentStorageQuery) (any, error) {
	ctx := c.Request.Context()
	storagePath, err := agentStoragePath(ctx, claims, options.Scope)
	if err != nil {
		return nil, err
	}
	out := gin.H{"scope": options.Scope, "unit": "bytes", "source": "CephFS directory quota and usage",
		"observedAt": time.Now(), "quotaStatus": "unavailable", "usageStatus": "unavailable"}
	if storagePath == "" {
		out["quotaStatus"] = "not_configured"
		return out, nil
	}
	namespace, prefixes := ceph.StorageQuotaRookNamespace(), storagePrefixes()
	if size, err := ceph.GetCephDirectorySizeContext(
		ctx, mgr.agentKubeClient, mgr.agentKubeConfig, namespace, storagePath, prefixes,
	); err == nil {
		out["usageBytes"], out["usageStatus"] = size, "available"
	}
	if quota, err := ceph.GetCephDirectoryQuotaContext(
		ctx, mgr.agentKubeClient, mgr.agentKubeConfig, namespace, storagePath, prefixes,
	); err == nil {
		if quota < 0 {
			out["quotaStatus"] = "not_configured"
		} else {
			out["quotaBytes"], out["quotaStatus"] = quota, "available"
		}
	}
	if ctx.Err() != nil {
		return nil, bizerr.ServiceError.ServiceUnavailable.New("storage evidence request did not finish")
	}
	return out, nil
}

func agentStoragePath(ctx context.Context, claims *service.AgentContextClaims, scope string) (string, error) {
	u, a, ua := query.User, query.Account, query.UserAccount
	switch scope {
	case userStorageScope:
		user, err := u.WithContext(ctx).Select(u.Space).Where(u.ID.Eq(claims.UserID)).First()
		if err != nil {
			return "", bizerr.Internal.DatabaseError.Wrap(err, "read user storage scope failed")
		}
		if user.Space != "" {
			return "/user/" + user.Space, nil
		}
	case "account":
		if claims.AccountID == 0 || claims.AccountID == model.DefaultAccountID {
			return "", bizerr.Forbidden.PermissionDenied.New("account storage access is not allowed")
		}
		member, err := ua.WithContext(ctx).Select(ua.AccessMode).Where(ua.UserID.Eq(claims.UserID), ua.AccountID.Eq(claims.AccountID)).First()
		if errors.Is(err, gorm.ErrRecordNotFound) ||
			(err == nil && member.AccessMode != model.AccessModeRO && member.AccessMode != model.AccessModeRW) {
			return "", bizerr.Forbidden.PermissionDenied.New("account storage access is not allowed")
		}
		if err != nil {
			return "", bizerr.Internal.DatabaseError.Wrap(err, "read account storage membership failed")
		}
		account, err := a.WithContext(ctx).Select(a.Space).Where(a.ID.Eq(claims.AccountID)).First()
		if err != nil {
			return "", bizerr.Internal.DatabaseError.Wrap(err, "read account storage scope failed")
		}
		if account.Space != "" {
			return "/account/" + account.Space, nil
		}
	}
	return "", nil
}
