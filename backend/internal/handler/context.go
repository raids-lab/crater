package handler

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/exp/rand"
	"gorm.io/datatypes"
	v1 "k8s.io/api/core/v1"
	apiresource "k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/utils/ptr"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/alert"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/utils"
	"github.com/raids-lab/crater/pkg/vcqueue"
)

// 邮箱验证码缓存
type emailVerification struct {
	Code    string
	Email   string
	Expires time.Time
}

const emailVerificationTTL = 10 * time.Minute

var verifyCodeCache = struct {
	sync.Mutex
	Codes map[uint]emailVerification
}{Codes: make(map[uint]emailVerification)}

//nolint:gochecknoinits // This is the standard way to register a gin handler.
func init() {
	Registers = append(Registers, NewContextMgr)
}

type ContextMgr struct {
	name           string
	configService  *service.ConfigService
	queueQuotaSvc  *service.QueueQuotaService
	billingService *service.BillingService
}

func NewContextMgr(conf *RegisterConfig) Manager {
	return &ContextMgr{
		name:           "context",
		configService:  conf.ConfigService,
		queueQuotaSvc:  conf.QueueQuotaService,
		billingService: conf.BillingService,
	}
}

func (mgr *ContextMgr) GetName() string { return mgr.name }

func (mgr *ContextMgr) RegisterPublic(_ *gin.RouterGroup) {}

func (mgr *ContextMgr) RegisterProtected(g *gin.RouterGroup) {
	g.GET("quota", mgr.GetQuota)
	g.GET("job-permissions", mgr.UserGetJobPermissions)
	g.GET("job-resource-summary", mgr.GetJobResourceSummary)
	g.POST("resource-limit-check", mgr.CheckResourceLimit)
	g.GET("billing/summary", mgr.GetBillingSummary)
	g.PUT("attributes", mgr.UpdateUserAttributes)
	g.POST("email/code", mgr.SendUserVerificationCode)
	g.POST("email/update", mgr.UpdateUserEmail)
}

func (mgr *ContextMgr) RegisterAdmin(_ *gin.RouterGroup) {}

type (
	SendCodeReq struct {
		Email string `json:"email" binding:"required,email"`
	}
	CheckCodeReq struct {
		Email string `json:"email" binding:"required,email"`
		Code  string `json:"code" binding:"required,len=6"`
	}
	ResourceLimitCheckReq struct {
		RequestedResources map[string]string `json:"requestedResources"`
	}
	JobResourceSummaryUsageResp struct {
		Used    string  `json:"used"`
		Running string  `json:"running"`
		Pending string  `json:"pending"`
		Limit   *string `json:"limit,omitempty"`
	}
	JobResourceSummaryAcceleratorResp struct {
		Resource string  `json:"resource"`
		Used     string  `json:"used"`
		Running  string  `json:"running"`
		Pending  string  `json:"pending"`
		Limit    *string `json:"limit,omitempty"`
	}
	JobResourceSummaryResp struct {
		RunningJobs  int                                 `json:"runningJobs"`
		PendingJobs  int                                 `json:"pendingJobs"`
		CPU          JobResourceSummaryUsageResp         `json:"cpu"`
		Memory       JobResourceSummaryUsageResp         `json:"memory"`
		Accelerators []JobResourceSummaryAcceleratorResp `json:"accelerators"`
	}
)

// UserGetJobPermissions returns current eligibility for optional job container permissions.
//
// @Summary Get current user job container permissions
// @Tags Context
// @Produce json
// @Security Bearer
// @Success 200 {object} resputil.Response[service.UserJobPermissions]
// @Failure 401 {object} resputil.Response[any] "User not found"
// @Failure 500 {object} resputil.Response[any] "Unable to read permissions"
// @Router /v1/context/job-permissions [get]
func (mgr *ContextMgr) UserGetJobPermissions(c *gin.Context) {
	permissions, err := service.GetUserJobPermissions(c.Request.Context(), util.GetToken(c).UserID)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, permissions)
}

// GetQuota godoc
//
//	@Summary		Get the queue information
//	@Description	query the queue information by client-go
//	@Tags			Context
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[any]	"Volcano Queue Quota"
//	@Failure		400	{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500	{object}	resputil.Response[any]	"other errors"
//	@Router			/v1/context/queue [get]
func (mgr *ContextMgr) GetQuota(c *gin.Context) {
	token := util.GetToken(c)

	// Get jobs from database for current user and account
	j := query.Job
	jobs, err := j.WithContext(c).Where(
		j.UserID.Eq(token.UserID),
		j.AccountID.Eq(token.AccountID),
		j.Status.In(string(batch.Running), string(batch.Pending)),
	).Find()
	if err != nil {
		resputil.Error(c, "Failed to query jobs", resputil.NotSpecified)
		return
	}

	// Calculate allocated resources from running jobs
	allocated := v1.ResourceList{}
	for _, job := range jobs {
		for name, quantity := range job.Resources.Data() {
			if existing, exists := allocated[name]; exists {
				existing.Add(quantity)
				allocated[name] = existing
			} else {
				allocated[name] = quantity
			}
		}
	}

	resources := newAllocatedQuotaResources(allocated)

	// Get resource limits from database user
	ua := query.UserAccount
	userAccount, err := ua.WithContext(c).Where(ua.AccountID.Eq(token.AccountID), ua.UserID.Eq(token.UserID)).First()
	if err != nil {
		resputil.Error(c, "Failed to query user account", resputil.NotSpecified)
		return
	}
	capability := userAccount.Quota.Data().Capability
	applyQuotaResourceList(resources, capability, setQuotaCapability)

	resputil.Success(c, buildQuotaResp(resources))
}

// GetJobResourceSummary godoc
//
//	@Summary		获取当前资源占用汇总
//	@Description	按个人视角汇总运行中与排队中的作业资源占用，并返回队列内资源限制
//	@Tags			Context
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Success		200		{object}	resputil.Response[JobResourceSummaryResp]	"当前作业资源占用汇总"
//	@Failure		400		{object}	resputil.Response[any]					"请求参数错误"
//	@Failure		500		{object}	resputil.Response[any]					"服务器错误"
//	@Router			/v1/context/job-resource-summary [get]
func (mgr *ContextMgr) GetJobResourceSummary(c *gin.Context) {
	token := util.GetToken(c)
	scope := strings.TrimSpace(c.Query("scope"))
	if scope != "" && scope != "personal" {
		resputil.BadRequestError(c, fmt.Sprintf("invalid scope %q", scope))
		return
	}

	summary, err := mgr.queueQuotaSvc.GetUserResourceUsageSummary(
		c.Request.Context(),
		token.UserID,
		token.AccountID,
		vcqueue.ResolveJobQueueName(token),
	)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.ServiceError.Wrap(err, "Could not load personal resource usage"))
		return
	}

	accelerators := make([]JobResourceSummaryAcceleratorResp, 0, len(summary.Resources))
	for resourceName, item := range summary.Resources {
		if resourceName == string(v1.ResourceCPU) || resourceName == string(v1.ResourceMemory) {
			continue
		}
		if !strings.Contains(resourceName, "/") ||
			(!hasPositiveQuantity(item.Running) && !hasPositiveQuantity(item.Pending)) {
			continue
		}

		accelerator := JobResourceSummaryAcceleratorResp{
			Resource: resourceName,
			Used:     item.Used,
			Running:  defaultQuantityString(item.Running),
			Pending:  defaultQuantityString(item.Pending),
		}
		if item.HasLimit {
			accelerator.Limit = ptr.To(item.Limit)
		}
		accelerators = append(accelerators, accelerator)
	}

	sort.Slice(accelerators, func(i, j int) bool {
		return accelerators[i].Resource < accelerators[j].Resource
	})

	cpuItem := summary.Resources[string(v1.ResourceCPU)]
	memoryItem := summary.Resources[string(v1.ResourceMemory)]

	resputil.Success(c, JobResourceSummaryResp{
		RunningJobs:  summary.RunningJobs,
		PendingJobs:  summary.PendingJobs,
		CPU:          buildJobResourceSummaryUsage(&cpuItem),
		Memory:       buildJobResourceSummaryUsage(&memoryItem),
		Accelerators: accelerators,
	})
}

func buildJobResourceSummaryUsage(
	item *service.UserResourceUsageSummaryItem,
) JobResourceSummaryUsageResp {
	resp := JobResourceSummaryUsageResp{
		Used:    "0",
		Running: "0",
		Pending: "0",
	}
	if item.Used != "" {
		resp.Used = item.Used
	}
	if item.Running != "" {
		resp.Running = item.Running
	}
	if item.Pending != "" {
		resp.Pending = item.Pending
	}
	if item.HasLimit {
		resp.Limit = ptr.To(item.Limit)
	}
	return resp
}

func defaultQuantityString(value string) string {
	if value == "" {
		return "0"
	}
	return value
}

func hasPositiveQuantity(value string) bool {
	if value == "" {
		return false
	}
	quantity, err := apiresource.ParseQuantity(value)
	if err != nil {
		return false
	}
	return quantity.MilliValue() > 0
}

type (
	UserInfoResp struct {
		ID        uint                                    `json:"id"`
		Name      string                                  `json:"name"`
		Attribute datatypes.JSONType[model.UserAttribute] `json:"attributes"`
	}
)

type BillingSummaryResp struct {
	PeriodFreeBalance          float64    `json:"periodFreeBalance"`
	ExtraBalance               float64    `json:"extraBalance"`
	TotalAvailable             float64    `json:"totalAvailable"`
	LastIssuedAt               *time.Time `json:"lastIssuedAt"`
	NextIssueAt                *time.Time `json:"nextIssueAt"`
	EffectiveIssueAmount       float64    `json:"effectiveIssueAmount"`
	EffectiveIssuePeriodMinute int        `json:"effectiveIssuePeriodMinutes"`
}

func (mgr *ContextMgr) GetBillingSummary(c *gin.Context) {
	token := util.GetToken(c)
	resp, err := readContextBillingSummary(c.Request.Context(), mgr.billingService, token.UserID, token.AccountID)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, resp)
}

func readContextBillingSummary(ctx context.Context, billing *service.BillingService, userID, accountID uint) (BillingSummaryResp, error) {
	resp := BillingSummaryResp{}
	if billing == nil || !billing.IsUserFacingEnabled(ctx) {
		return resp, nil
	}

	u := query.User
	a := query.Account
	uaQuery := query.UserAccount

	user, err := u.WithContext(ctx).
		Where(u.ID.Eq(userID), u.DeletedAt.IsNull()).
		First()
	if err != nil {
		return resp, bizerr.Internal.DatabaseError.Wrap(err, "failed to load user")
	}
	account, err := a.WithContext(ctx).
		Where(a.ID.Eq(accountID), a.DeletedAt.IsNull()).
		First()
	if err != nil {
		return resp, bizerr.Internal.DatabaseError.Wrap(err, "failed to load account")
	}
	ua, err := uaQuery.WithContext(ctx).
		Where(
			uaQuery.UserID.Eq(userID),
			uaQuery.AccountID.Eq(accountID),
			uaQuery.DeletedAt.IsNull(),
		).
		First()
	if err != nil {
		return resp, bizerr.Internal.DatabaseError.Wrap(err, "failed to load user-account relation")
	}

	issueAmount, periodMinutes := billing.ResolveEffectiveIssueConfigForUserAccount(
		ctx,
		ua,
		account,
	)
	nextIssueAt := billing.ComputeNextIssueAt(account.BillingLastIssuedAt, periodMinutes, time.Now())

	resp = BillingSummaryResp{
		PeriodFreeBalance:          service.ToDisplayPoints(ua.PeriodFreeBalance),
		ExtraBalance:               service.ToDisplayPoints(user.ExtraBalance),
		TotalAvailable:             service.ToDisplayPoints(ua.PeriodFreeBalance + user.ExtraBalance),
		LastIssuedAt:               account.BillingLastIssuedAt,
		NextIssueAt:                nextIssueAt,
		EffectiveIssueAmount:       service.ToDisplayPoints(issueAmount),
		EffectiveIssuePeriodMinute: periodMinutes,
	}
	return resp, nil
}

type UserAvatarUpdateReq struct {
	Avatar *string `json:"avatar,omitempty"`
}

// UpdateUserAttributes godoc
//
//	@Summary		Update user attributes
//	@Description	Update the attributes of the current user
//	@Tags			Context
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			attributes	body		UserAvatarUpdateReq		true	"User attributes"
//	@Success		200			{object}	resputil.Response[any]	"User attributes updated"
//	@Failure		400			{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500			{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/context/attributes [put]
func (mgr *ContextMgr) UpdateUserAttributes(c *gin.Context) {
	token := util.GetToken(c)
	var patch map[string]any
	if err := c.ShouldBindJSON(&patch); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("Invalid request body"))
		return
	}
	for key, value := range patch {
		if key != "avatar" {
			resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("Only avatar can be changed here; email requires verification"))
			return
		}
		if value != nil {
			if _, ok := value.(string); !ok {
				resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("Invalid avatar"))
				return
			}
		}
	}
	user, err := query.User.WithContext(c).Where(query.User.ID.Eq(token.UserID)).First()
	if err != nil {
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.New("User not found"))
		return
	}
	if err := service.PatchUserProfile(c, user.Name, patch, nil); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, "User attributes updated successfully")
}

// SendUserVerificationCode godoc
//
//	@Summary		Send User Verification Code for email
//	@Description	generate random code and save, send it to the user's email
//	@Tags			Context
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[any]	"Successfully send email verification code to user"
//	@Failure		400	{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500	{object}	resputil.Response[any]	"other errors"
//	@Router			/v1/context/email/code [post]
func (mgr *ContextMgr) SendUserVerificationCode(c *gin.Context) {
	if !config.GetConfig().UserFieldEnabled("email") {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("Email is disabled"))
		return
	}
	token := util.GetToken(c)
	u := query.User
	user, err := u.WithContext(c).Where(u.ID.Eq(token.UserID)).First()
	if err != nil {
		resputil.Error(c, "User not found", resputil.NotSpecified)
		return
	}
	var req SendCodeReq
	if err = c.ShouldBind(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	receiver := user.Attributes.Data()
	receiver.Email = &req.Email
	verifyCode := fmt.Sprintf("%06d", getRandomCode())
	verifyCodeCache.Lock()
	verifyCodeCache.Codes[token.UserID] = emailVerification{Code: verifyCode, Email: req.Email, Expires: time.Now().Add(emailVerificationTTL)}
	verifyCodeCache.Unlock()

	alertMgr := alert.GetAlertMgr()

	if err = alertMgr.SendVerificationCode(c, verifyCode, &receiver); err != nil {
		fmt.Println("Send Alarm Email failed:", err)
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}
	resputil.Success(c, "Successfully send email verification code to user")
}

func getRandomCode() int {
	RANGE := 1000000
	return rand.Intn(RANGE)
}

// UpdateUserEmail godoc
//
//	@Summary		Update after judging Verification Code for email
//	@Description	judge code and update email for user
//	@Tags			Context
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[any]	"User email updated successfully"
//	@Failure		400	{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500	{object}	resputil.Response[any]	"other errors"
//	@Router			/v1/context/email/update [post]
func (mgr *ContextMgr) UpdateUserEmail(c *gin.Context) {
	if !config.GetConfig().UserFieldEnabled("email") {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("Email is disabled"))
		return
	}
	token := util.GetToken(c)
	u := query.User
	user, err := u.WithContext(c).Where(u.ID.Eq(token.UserID)).First()
	if err != nil {
		resputil.Error(c, "User not found", resputil.NotSpecified)
		return
	}

	var req CheckCodeReq
	if err := c.ShouldBind(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	verifyCodeCache.Lock()
	verification, exists := verifyCodeCache.Codes[token.UserID]
	valid := exists && req.Code != "" && req.Code == verification.Code && req.Email == verification.Email &&
		time.Now().Before(verification.Expires)
	if valid {
		delete(verifyCodeCache.Codes, token.UserID)
	}
	verifyCodeCache.Unlock()
	if !valid {
		resputil.Error(c, "Wrong verification Code", resputil.NotSpecified)
		return
	}

	if err := service.PatchUserProfile(c, user.Name, map[string]any{"email": req.Email},
		map[string]any{"last_email_verified_at": utils.GetLocalTime()}); err != nil {
		resputil.HandleError(c, err)
		return
	}

	resputil.Success(c, "User email updated successfully")
}

// CheckResourceLimit godoc
//
//	@Summary		检查用户资源使用是否超限
//	@Description	根据队列内资源限制配置，检查当前用户运行中作业资源加上本次请求资源是否超限
//	@Tags			Context
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			body	body		ResourceLimitCheckReq							false	"本次请求的资源"
//	@Success		200		{object}	resputil.Response[service.ResourceLimitCheckResult]	"检查结果"
//	@Failure		500		{object}	resputil.Response[any]							"服务器错误"
//	@Router			/v1/context/resource-limit-check [post]
func (mgr *ContextMgr) CheckResourceLimit(c *gin.Context) {
	token := util.GetToken(c)

	var req ResourceLimitCheckReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	result, err := mgr.queueQuotaSvc.CheckUserResourceLimit(
		c.Request.Context(),
		token.UserID,
		token.AccountID,
		vcqueue.ResolveJobQueueName(token),
		req.RequestedResources,
	)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.ServiceError)
		return
	}

	resputil.Success(c, result)
}
