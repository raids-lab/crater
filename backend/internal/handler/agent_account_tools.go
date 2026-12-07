package handler

import (
	"context"
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/payload"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
)

func (mgr *AgentMgr) registerAccountTools(g *gin.RouterGroup) {
	g.GET("/current-account", agentQuery(mgr, agentCurrentAccount))
	g.GET("/my-accounts", agentQuery(mgr, agentListMyAccounts))
	g.GET("/admin-users", agentQuery(mgr, agentAdminUsers))
	g.GET("/admin-accounts", agentQuery(mgr, agentAdminAccounts))
	g.GET("/account-resource-usage", agentQuery(mgr, mgr.agentAccountUsage))
	g.GET("/billing-summary", agentQuery(mgr, mgr.agentBillingSummary))
	g.GET("/billing-history", agentQuery(mgr, mgr.agentBillingHistory))
	g.GET("/resource-prices", agentQuery(mgr, mgr.agentResourcePrices))
	g.GET("/platform-info", agentQuery(mgr, mgr.agentPlatformInfo))
	g.GET("/platform-policies", agentQuery(mgr, mgr.agentPlatformPolicies))
}

func agentActiveAccount(ctx context.Context, claims *service.AgentContextClaims) (*model.Account, *model.UserAccount, error) {
	if claims.AccountID == 0 {
		return nil, nil, bizerr.Forbidden.PermissionDenied.New("an active account is required")
	}
	a, ua := query.Account, query.UserAccount
	member, err := ua.WithContext(ctx).Where(ua.UserID.Eq(claims.UserID), ua.AccountID.Eq(claims.AccountID)).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, bizerr.Forbidden.PermissionDenied.New("active account membership is required")
	}
	if err != nil {
		return nil, nil, bizerr.Internal.DatabaseError.Wrap(err, "read account membership failed")
	}
	account, err := a.WithContext(ctx).Where(a.ID.Eq(claims.AccountID)).First()
	if err != nil {
		return nil, nil, bizerr.Internal.DatabaseError.Wrap(err, "read active account failed")
	}
	return account, member, nil
}

type agentAccountItem struct {
	ID        uint       `json:"id"`
	Name      string     `json:"name"`
	Nickname  string     `json:"nickname"`
	Role      model.Role `json:"role,omitempty"`
	ExpiredAt *time.Time `json:"expiredAt,omitempty"`
	Active    bool       `json:"active"`
}

func agentCurrentAccount(c *gin.Context, claims *service.AgentContextClaims, _ struct{}) (any, error) {
	account, member, err := agentActiveAccount(c.Request.Context(), claims)
	if err != nil {
		return nil, err
	}
	return agentAccountItem{ID: account.ID, Name: account.Name, Nickname: account.Nickname,
		Role: member.Role, ExpiredAt: account.ExpiredAt, Active: true}, nil
}

func agentListMyAccounts(c *gin.Context, claims *service.AgentContextClaims, page agentCatalogPage) (any, error) {
	a := query.Account
	db := listUserAccountMemberships(c.Request.Context(), claims.UserID)
	if page.Search != "" {
		db = db.Where(nameOrNicknameSearch(&a.Name, &a.Nickname, page.Search))
	}
	return agentAccountPage(db.UnderlyingDB(), claims, page, "user_accounts.role")
}

func agentAdminAccounts(c *gin.Context, claims *service.AgentContextClaims, page agentCatalogPage) (any, error) {
	if claims.IdentityScope != service.AgentIdentityAdmin {
		return nil, bizerr.Forbidden.PermissionDenied.New("administrator Agent identity is required")
	}
	a := query.Account
	db := a.WithContext(c.Request.Context())
	if page.Search != "" {
		db = db.Where(nameOrNicknameSearch(&a.Name, &a.Nickname, page.Search))
	}
	return agentAccountPage(db.UnderlyingDB(), claims, page, "0 AS role")
}

func agentAccountPage(db *gorm.DB, claims *service.AgentContextClaims, page agentCatalogPage, roleColumn string) (any, error) {
	items := make([]agentAccountItem, 0, page.PageSize+1)
	err := db.Select("accounts.id, accounts.name, accounts.nickname, accounts.expired_at, " + roleColumn).
		Order("accounts.id DESC").Offset((page.Page - 1) * page.PageSize).Limit(page.PageSize + 1).Scan(&items).Error
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read accessible accounts failed")
	}
	hasMore := len(items) > page.PageSize
	items = items[:min(len(items), page.PageSize)]
	for i := range items {
		items[i].Active = items[i].ID == claims.AccountID
	}
	return agentCatalogResult(page, "Crater accounts", items, hasMore), nil
}

type agentUserItem struct {
	Name     string     `json:"name"`
	Nickname string     `json:"nickname"`
	Role     model.Role `json:"role"`
}

func agentAdminUsers(c *gin.Context, claims *service.AgentContextClaims, page agentCatalogPage) (any, error) {
	if claims.IdentityScope != service.AgentIdentityAdmin {
		return nil, bizerr.Forbidden.PermissionDenied.New("administrator Agent identity is required")
	}
	u := query.User
	db := u.WithContext(c.Request.Context())
	if page.Search != "" {
		db = db.Where(nameOrNicknameSearch(&u.Name, &u.Nickname, page.Search))
	}
	var items []agentUserItem
	if err := db.Select(u.Name, u.Nickname, u.Role).Order(u.ID.Desc()).
		Offset((page.Page - 1) * page.PageSize).Limit(page.PageSize + 1).Scan(&items); err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read administrator user list failed")
	}
	return agentCatalogResult(page, "Crater users", items[:min(len(items), page.PageSize)], len(items) > page.PageSize), nil
}

type agentAccountUsageOptions struct {
	Days int `form:"days,default=7" binding:"min=1,max=90"`
}

func (mgr *AgentMgr) agentAccountUsage(c *gin.Context, claims *service.AgentContextClaims, options agentAccountUsageOptions) (any, error) {
	ctx := c.Request.Context()
	account, member, err := agentActiveAccount(ctx, claims)
	if err != nil {
		return nil, err
	}
	if claims.IdentityScope != service.AgentIdentityAdmin && member.Role != model.RoleAdmin {
		return nil, bizerr.Forbidden.PermissionDenied.New("account-wide statistics require an account administrator")
	}
	if mgr.statistics == nil {
		return gin.H{"status": "unavailable"}, nil
	}
	end := service.StatisticsDay(time.Now())
	start := end.AddDate(0, 0, -options.Days)
	stats, err := mgr.statistics.GetResourceStatistics(ctx, &payload.StatisticsReq{
		StartTime: start, EndTime: end, Step: payload.StepDay, Scope: payload.ScopeAccount, TargetID: account.ID,
	}, false)
	if err != nil {
		return nil, err
	}
	return gin.H{"startTime": start, "endTimeExclusive": end, "totalUsage": stats.TotalUsage,
		"progress": stats.Progress, "source": "Crater daily account resource statistics"}, nil
}

func (mgr *AgentMgr) agentBillingSummary(c *gin.Context, claims *service.AgentContextClaims, _ struct{}) (any, error) {
	ctx := c.Request.Context()
	if mgr.billing == nil || !mgr.billing.IsUserFacingEnabled(ctx) {
		return gin.H{"status": "disabled"}, nil
	}
	if _, _, err := agentActiveAccount(ctx, claims); err != nil {
		return nil, err
	}
	summary, err := readContextBillingSummary(ctx, mgr.billing, claims.UserID, claims.AccountID)
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read billing summary failed")
	}
	var settledMicroPoints int64
	err = query.GetDB().WithContext(ctx).Unscoped().Model(&model.Job{}).
		Where("user_id = ? AND account_id = ? AND last_settled_at IS NOT NULL", claims.UserID, claims.AccountID).
		Select("COALESCE(SUM(billed_points_total), 0)").Scan(&settledMicroPoints).Error
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read settled billing total failed")
	}
	return gin.H{"status": service.AgentEvidenceAvailable, "billingActive": mgr.billing.IsActive(ctx), "balances": summary,
		"settledJobPoints": service.ToDisplayPoints(settledMicroPoints),
		"unit":             "Crater points", "source": "Crater billing summary and settled jobs"}, nil
}

type agentBillingItem struct {
	JobName       string     `json:"jobName"`
	SettledAt     *time.Time `json:"settledAt,omitempty"`
	SettledPoints float64    `json:"settledPoints"`
}

func (mgr *AgentMgr) agentBillingHistory(c *gin.Context, claims *service.AgentContextClaims, page agentCatalogPage) (any, error) {
	ctx := c.Request.Context()
	if mgr.billing == nil || !mgr.billing.IsUserFacingEnabled(ctx) {
		return gin.H{"status": "disabled"}, nil
	}
	if _, _, err := agentActiveAccount(ctx, claims); err != nil {
		return nil, err
	}
	var rows []model.Job
	base := query.GetDB().WithContext(ctx).Unscoped().Model(&model.Job{}).
		Where("user_id = ? AND account_id = ? AND last_settled_at IS NOT NULL", claims.UserID, claims.AccountID)
	if page.Search != "" {
		base = base.Where("LOWER(job_name) LIKE ?", util.ContainsPattern(page.Search))
	}
	err := base.Select("job_name", "billed_points_total", "last_settled_at").Order("last_settled_at DESC, id DESC").
		Offset((page.Page - 1) * page.PageSize).Limit(page.PageSize + 1).Find(&rows).Error
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read settled job charges failed")
	}
	items := make([]agentBillingItem, 0, min(len(rows), page.PageSize))
	for i := range rows[:min(len(rows), page.PageSize)] {
		items = append(items, agentBillingItem{JobName: rows[i].JobName, SettledAt: rows[i].LastSettledAt,
			SettledPoints: service.ToDisplayPoints(rows[i].BilledPointsTotal)})
	}
	return agentCatalogResult(page, "Crater settled charges per job in points", items, len(rows) > page.PageSize), nil
}

func (mgr *AgentMgr) agentResourcePrices(c *gin.Context, _ *service.AgentContextClaims, page agentCatalogPage) (any, error) {
	ctx := c.Request.Context()
	if mgr.billing == nil || !mgr.billing.IsUserFacingEnabled(ctx) {
		return gin.H{"status": "disabled"}, nil
	}
	var rows []model.Resource
	base := query.GetDB().WithContext(ctx).Model(&model.Resource{})
	if page.Search != "" {
		pattern := util.ContainsPattern(page.Search)
		base = base.Where("(LOWER(resource_name) LIKE ? OR LOWER(label) LIKE ?)", pattern, pattern)
	}
	err := base.Select("id", "resource_name", "label", "unit_price").Order("priority DESC, id ASC").
		Offset((page.Page - 1) * page.PageSize).Limit(page.PageSize + 1).Find(&rows).Error
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read resource unit prices failed")
	}
	items := make([]ResourceBillingPriceResp, 0, min(len(rows), page.PageSize))
	for i := range rows[:min(len(rows), page.PageSize)] {
		items = append(items, resourceBillingPrice(&rows[i], true))
	}
	result := agentCatalogResult(page, "Crater resource prices", items, len(rows) > page.PageSize)
	result["unit"] = "points per Kubernetes quantity unit per hour (memory quantity in bytes)"
	result["billingActive"] = mgr.billing.IsActive(ctx)
	return result, nil
}

func (mgr *AgentMgr) agentPlatformInfo(c *gin.Context, claims *service.AgentContextClaims, _ struct{}) (any, error) {
	ctx := c.Request.Context()
	version := GetVersionInfo()
	access := mgr.resolveToolAccess(ctx, claims)
	features := gin.H{
		"agent": mgr.available, "accountStatisticsAccessible": access.AccountStatistics,
		"billing": access.Billing, "tensorboard": access.Tensorboard,
		"monitoringConfigured": access.Monitoring, "storageQuota": access.Storage, "fileMetadata": access.FileMetadata,
	}
	if access.Billing {
		features["billingActive"] = mgr.billing.IsActive(ctx)
	}
	if mgr.executionPolicy != nil && claims.IdentityScope == service.AgentIdentityAdmin {
		features["gpuAnalysis"] = mgr.executionPolicy.IsGpuAnalysisEnabled(ctx)
	}
	return gin.H{"appVersion": version.AppVersion, "buildType": version.BuildType,
		"commitSHA": version.CommitSHA, "buildTime": version.BuildTime, "features": features,
		"capabilityScope": "current authenticated identity and active account",
		"source":          "running Crater backend and SystemConfig"}, nil
}
