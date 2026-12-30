package handler

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/gin-gonic/gin"
	"gorm.io/datatypes"
	"gorm.io/gen/field"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/pagination"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/utils"
)

//nolint:gochecknoinits // This is the standard way to register a gin handler.
func init() {
	Registers = append(Registers, NewUserMgr)
}

type UserMgr struct {
	name           string
	billingService *service.BillingService
	userBanService *service.UserBanService
}

func NewUserMgr(conf *RegisterConfig) Manager {
	return &UserMgr{
		name:           "users",
		billingService: conf.BillingService,
		userBanService: conf.UserBanService,
	}
}

func (mgr *UserMgr) GetName() string { return mgr.name }

func (mgr *UserMgr) RegisterPublic(_ *gin.RouterGroup) {}

func (mgr *UserMgr) RegisterProtected(g *gin.RouterGroup) {
	g.GET("/ban", mgr.GetCurrentUserBanStatus)
	g.GET("/:name/ban", mgr.GetVisibleUserBanStatus)
	g.GET("/:name", mgr.GetUser) // 新增获取单个用户的接口
	g.GET("/email/verified", mgr.CheckIfEmailVerified)
}

func (mgr *UserMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.GET("", mgr.AdminListUsers)
	g.GET("/billing/summary", mgr.ListUserBillingSummary)
	g.GET("/baseinfo", mgr.ListUserBaseInfo)
	g.DELETE("/:name", mgr.DeleteUser)
	g.PUT("/:name/role", mgr.UpdateRole)
	g.PUT("/:name/attributes", mgr.AdminUpdateUserAttributes)
	g.POST("/:name/billing/extra-balance", mgr.AdjustUserExtraBalance)
	g.GET("/:name/billing/accounts", mgr.GetUserBillingAccounts)
	g.GET("/:name/ban", mgr.GetUserBanStatus)
	g.PUT("/:name/ban", mgr.UpdateUserBanStatus)
	g.Group("/approval").PUT("/:id", mgr.ApproveUser)
}

// AdminUpdateUserAttributesReq is a partial update; omitted fields are preserved.
type AdminUpdateUserAttributesReq struct {
	Nickname                 *string `json:"nickname,omitempty"`
	Email                    *string `json:"email,omitempty"`
	EmployeeNumber           *string `json:"employeeNumber,omitempty"`
	Identity                 *string `json:"identity,omitempty"`
	Teacher                  *string `json:"teacher,omitempty"`
	Group                    *string `json:"group,omitempty"`
	Phone                    *string `json:"phone,omitempty"`
	ContainerSysAdminEnabled *bool   `json:"containerSysAdminEnabled,omitempty"`
}

type UserResp struct {
	CreatedAt                time.Time                               `json:"createdAt"`
	LastLoginAt              *time.Time                              `json:"lastLoginAt"`
	ContainerSysAdminEnabled bool                                    `json:"containerSysAdminEnabled"`
	ID                       uint                                    `json:"id"`                        // 用户ID
	Name                     string                                  `json:"name"`                      // 用户名称
	Role                     model.Role                              `json:"role"`                      // 用户角色
	Status                   model.Status                            `json:"status"`                    // 用户状态
	ExtraBalance             float64                                 `json:"extraBalance"`              // 用户额外点数
	Attributes               datatypes.JSONType[model.UserAttribute] `json:"attributes"`                // 用户额外属性
	Banned                   bool                                    `json:"banned"`                    // 当前是否处于封禁状态
	PermanentBanned          bool                                    `json:"permanentBanned"`           // 是否永久封禁
	BannedTimestamp          *time.Time                              `json:"bannedTimestamp,omitempty"` // 用户封禁截止时间
	BanRestrictions          model.UserBanRestrictions               `json:"banRestrictions"`           // 当前生效的封禁限制，未封禁时为空
}

type UserDetailResp struct {
	ID             uint         `json:"id"`                  // 用户ID
	Name           string       `json:"name"`                // 用户名称
	Nickname       string       `json:"nickname"`            // 用户昵称
	Role           model.Role   `json:"role"`                // 用户角色
	Status         model.Status `json:"status"`              // 用户状态
	Banned         bool         `json:"banned"`              // 当前是否处于封禁状态
	CreatedAt      *time.Time   `json:"createdAt,omitempty"` // 创建时间
	Email          *string      `json:"email,omitempty"`
	EmployeeNumber *string      `json:"employeeNumber,omitempty"`
	Identity       *string      `json:"identity,omitempty"`
	Phone          *string      `json:"phone,omitempty"`
	ExpiredAt      *string      `json:"expiredAt,omitempty"`
	LastLoginAt    *time.Time   `json:"lastLoginAt,omitempty"`
	Teacher        *string      `json:"teacher,omitempty"` // 导师
	Group          *string      `json:"group,omitempty"`   // 课题组
	Avatar         *string      `json:"avatar"`            // 头像
	ExtraBalance   float64      `json:"extraBalance"`      // 用户额外点数
}

type UserBillingAccountResp struct {
	AccountID                   uint       `json:"accountId"`
	AccountName                 string     `json:"accountName"`
	AccountNickname             string     `json:"accountNickname"`
	PeriodFreeBalance           float64    `json:"periodFreeBalance"`
	ExtraBalance                float64    `json:"extraBalance"`
	TotalAvailable              float64    `json:"totalAvailable"`
	LastIssuedAt                *time.Time `json:"lastIssuedAt"`
	NextIssueAt                 *time.Time `json:"nextIssueAt"`
	EffectiveIssueAmount        float64    `json:"effectiveIssueAmount"`
	EffectiveIssuePeriodMinutes int        `json:"effectiveIssuePeriodMinutes"`
}

type UserBillingSummaryResp struct {
	UserID           uint    `json:"userId"`
	Username         string  `json:"username"`
	ExtraBalance     float64 `json:"extraBalance"`
	PeriodFreeTotal  float64 `json:"periodFreeTotal"`
	TotalIssueAmount float64 `json:"totalIssueAmount"`
	TotalAvailable   float64 `json:"totalAvailable"`
}

func (mgr *UserMgr) isBillingFeatureEnabled(c *gin.Context) bool {
	return mgr.billingService != nil && mgr.billingService.IsFeatureEnabled(c.Request.Context())
}

type UpdateRoleReq struct {
	Role model.Role `json:"role" binding:"required"`
}

type UserNameReq struct {
	Name string `uri:"name" binding:"required"`
}

type UserBaseInfoResp struct {
	Name     string `json:"name"`     // 用户名称
	Nickname string `json:"nickname"` // 用户昵称
	Space    string `json:"space"`
}

type AdjustUserExtraBalanceReq struct {
	Delta  service.BillingAmountInput `json:"delta" binding:"required"`
	Reason string                     `json:"reason"`
}

type AdjustUserExtraBalanceResp struct {
	UserID        uint    `json:"userId"`
	Username      string  `json:"username"`
	BeforeBalance float64 `json:"beforeBalance"`
	Delta         float64 `json:"delta"`
	AfterBalance  float64 `json:"afterBalance"`
}

// DeleteUser godoc
//
//	@Summary		删除用户
//	@Description	删除用户
//	@Tags			User
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		string						true	"username"
//	@Success		200		{object}	resputil.Response[string]	"删除成功"
//	@Failure		400		{object}	resputil.Response[any]		"请求参数错误"
//	@Failure		500		{object}	resputil.Response[any]		"其他错误"
//	@Router			/v1/admin/users/{name} [delete]
func (mgr *UserMgr) DeleteUser(c *gin.Context) {
	name := c.Param("name")
	u := query.User
	_, err := u.WithContext(c).Where(u.Name.Eq(name)).Delete()

	if err != nil {
		resputil.Error(c, fmt.Sprintf("delete user failed, detail: %v", err), resputil.NotSpecified)
		return
	}
	// TODO: delete resource
	klog.Infof("delete user success, username: %s", name)
	resputil.Success(c, "")
}

const (
	adminUserDefaultSort    = "-createdAt"
	adminUserMaxFilterValue = 3
)

type adminUserPageQuery struct {
	Page     int    `form:"page,default=1" binding:"min=1"`
	PageSize int    `form:"page_size,default=10" binding:"min=1,max=200"`
	Search   string `form:"search"`
	Sort     string `form:"sort"`

	roles    []uint8
	statuses []uint8
	banned   []bool
}

var adminUserSortFields = map[string]string{
	"id":        "id",
	"name":      "name",
	"role":      "role",
	"status":    "status",
	"createdAt": "created_at",
	"updatedAt": "updated_at",
}

func bindAdminUserPageQuery(c *gin.Context) (adminUserPageQuery, error) {
	var request adminUserPageQuery
	if err := pagination.PrepareBoundPageQuery(
		c.ShouldBindQuery(&request), "invalid user list query", &request.Search,
		request.Page, request.PageSize, &request.Sort, adminUserDefaultSort, adminUserSortFields,
	); err != nil {
		return adminUserPageQuery{}, err
	}
	var err error
	request.roles, err = parseAdminUserIntFilters(c, "role")
	if err != nil {
		return adminUserPageQuery{}, err
	}
	request.statuses, err = parseAdminUserIntFilters(c, "status")
	if err != nil {
		return adminUserPageQuery{}, err
	}
	request.banned, err = parseAdminUserBannedFilters(c)
	if err != nil {
		return adminUserPageQuery{}, err
	}
	unfiltered := request.Search == "" && len(request.roles) == 0 && len(request.statuses) == 0 && len(request.banned) == 0
	if !pagination.Requested(c.Request.URL.Query()) && c.Query("sort") == "" && unfiltered {
		request.Sort = "-id" // The original complete user list used descending ID.
	}
	return request, nil
}

func parseAdminUserIntFilters(c *gin.Context, key string) ([]uint8, error) {
	values := c.QueryArray(key)
	result := make([]uint8, 0, len(values))
	for _, value := range values {
		parsed, err := strconv.ParseUint(value, 10, 8)
		if err != nil || parsed < 1 || parsed > adminUserMaxFilterValue {
			return nil, bizerr.BadRequest.ParameterError.New(fmt.Sprintf("invalid %s filter %q", key, value))
		}
		result = append(result, uint8(parsed))
	}
	return result, nil
}

func parseAdminUserBannedFilters(c *gin.Context) ([]bool, error) {
	values := c.QueryArray("banned")
	result := make([]bool, 0, 2)
	for _, value := range values {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return nil, bizerr.BadRequest.ParameterError.New(fmt.Sprintf("invalid banned filter %q", value))
		}
		if !slices.Contains(result, parsed) {
			result = append(result, parsed)
		}
	}
	return result, nil
}

// AdminListUsers returns administrator-visible users using the shared page protocol.
//
//	@Summary	管理员获取用户分页
//	@Description	按统一分页协议获取用户列表，搜索、筛选、排序和分页在数据库中执行
//	@Description	Supplying page or page_size returns a page; omitting both preserves the complete legacy array on the same route.
//	@Tags		User
//	@Produce	json
//	@Security	Bearer
//	@Param		page	query	int	false	"Page number"
//	@Param		page_size	query	int	false	"Page size, 1-200"
//	@Param		search	query	string	false	"Search username or nickname"
//	@Param		role	query	int	false	"Filter by role; repeatable"
//	@Param		status	query	int	false	"Filter by status; repeatable"
//	@Param		banned	query	bool	false	"Filter by current ban status; repeatable"
//	@Param		sort	query	string	false	"Sort fields"
//	@Success	200	{object}	resputil.Response[resputil.Page[UserResp]]
//	@Router		/v1/admin/users [get]
func (mgr *UserMgr) AdminListUsers(c *gin.Context) {
	request, err := bindAdminUserPageQuery(c)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}

	u := query.User
	db := u.WithContext(c.Request.Context()).Select(
		u.ID, u.Name, u.Nickname, u.EmployeeNumber, u.Role, u.Status, u.ExtraBalance, u.Attributes, u.CreatedAt, u.LastLoginAt,
		u.ContainerSysAdminEnabled, u.BannedTimestamp, u.BanRestrictions,
	)
	if request.Search != "" {
		db = db.Where(adminUserSearch(&u.Name, &u.Nickname, request.Search, db.UnderlyingDB().Name() == "sqlite"))
	}
	if len(request.roles) > 0 {
		db = db.Where(u.Role.In(request.roles...))
	}
	if len(request.statuses) > 0 {
		db = db.Where(u.Status.In(request.statuses...))
	}
	if len(request.banned) == 1 {
		now := utils.GetLocalTime()
		if request.banned[0] {
			db = db.Where(u.BannedTimestamp.Gt(now))
		} else {
			db = db.Where(field.Or(u.BannedTimestamp.IsNull(), u.BannedTimestamp.Lte(now)))
		}
	}
	offset, limit := pagination.Bounds(c.Request.URL.Query(), request.Page, request.PageSize)
	db = db.Order(pagination.SortFields(request.Sort, adminUserSortFields, "id DESC")...)
	users, total, err := pagination.FindPage(db, offset, limit)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "list users failed"))
		return
	}

	billingEnabled := len(users) > 0 && mgr.isBillingFeatureEnabled(c)
	items := make([]UserResp, 0, len(users))
	for _, user := range users {
		items = append(items, buildUserResponse(user, billingEnabled))
	}
	if limit < 0 {
		resputil.Success(c, items)
		return
	}
	resputil.Success(c, resputil.NewPage(items, total, request.Page, request.PageSize))
}

// adminUserSearch uses explicit Unicode case folding for displayed nicknames.
func adminUserSearch(name, nickname *field.String, search string, sqlite bool) field.Expr {
	// Bind the LIKE escape character so PostgreSQL treats it the same in either string literal mode.
	nameMatches := field.NewUnsafeFieldRaw(`LOWER(?) LIKE ? ESCAPE ?`, name.RawExpr(), util.ContainsPattern(search), `\`)
	nicknameSQL := `? COLLATE "C" ~ ?`
	if sqlite {
		nicknameSQL = `? GLOB ?`
	}
	nicknameMatches := field.NewUnsafeFieldRaw(nicknameSQL, nickname.RawExpr(), nicknameSearchPattern(search, sqlite))
	return field.Or(nameMatches, nicknameMatches)
}

// nicknameSearchPattern expands each rune to its Unicode simple case-fold class.
// PostgreSQL regex and SQLite glob use these classes without locale-dependent case conversion.
func nicknameSearchPattern(search string, glob bool) string {
	var pattern strings.Builder
	if glob {
		pattern.WriteByte('*')
	}
	for _, r := range search {
		folded := unicode.SimpleFold(r)
		switch {
		case folded != r:
			pattern.WriteByte('[')
			pattern.WriteRune(r)
			for ; folded != r; folded = unicode.SimpleFold(folded) {
				pattern.WriteRune(folded)
			}
			pattern.WriteByte(']')
		case !glob:
			pattern.WriteString(regexp.QuoteMeta(string(r)))
		case strings.ContainsRune("*?[", r):
			pattern.WriteByte('[')
			pattern.WriteRune(r)
			pattern.WriteByte(']')
		default:
			pattern.WriteRune(r)
		}
	}
	if glob {
		pattern.WriteByte('*')
	}
	return pattern.String()
}

func buildUserResponse(user *model.User, billingEnabled bool) UserResp {
	attributes := user.Attributes.Data()
	attributes.Nickname = user.Nickname
	if config.GetConfig().UserFieldEnabled(config.MatchEmployeeNumber) {
		attributes.EmployeeNumber = user.EmployeeNumber
	}
	banned := service.IsUserBanned(user.BannedTimestamp)
	extraBalance := 0.0
	if billingEnabled {
		extraBalance = service.ToDisplayPoints(user.ExtraBalance)
	}
	return UserResp{
		ContainerSysAdminEnabled: user.ContainerSysAdminEnabled,
		ID:                       user.ID,
		Name:                     user.Name,
		Role:                     user.Role,
		Status:                   user.Status,
		ExtraBalance:             extraBalance,
		Attributes:               datatypes.NewJSONType(attributes),
		CreatedAt:                user.CreatedAt,
		LastLoginAt:              user.LastLoginAt,
		Banned:                   banned,
		PermanentBanned:          service.IsUserPermanentlyBanned(user.BannedTimestamp),
		BannedTimestamp:          user.BannedTimestamp,
		BanRestrictions:          service.EffectiveUserBanRestrictions(banned, user.BanRestrictions.Data()),
	}
}

func (mgr *UserMgr) ListUserBillingSummary(c *gin.Context) {
	if !mgr.isBillingFeatureEnabled(c) {
		resputil.Success(c, []UserBillingSummaryResp{})
		return
	}

	u := query.User
	ua := query.UserAccount
	a := query.Account

	users, err := u.WithContext(c).
		Where(u.DeletedAt.IsNull()).
		Order(u.ID.Desc()).
		Select(u.ID, u.Name, u.ExtraBalance).
		Find()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("list user billing summary failed, detail: %v", err), resputil.NotSpecified)
		return
	}

	userAccounts, err := ua.WithContext(c).
		Where(ua.DeletedAt.IsNull()).
		Select(ua.UserID, ua.AccountID, ua.BillingIssueAmountOverride, ua.PeriodFreeBalance).
		Find()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("list user billing summary failed, detail: %v", err), resputil.NotSpecified)
		return
	}

	accountIDs := make([]uint, 0, len(userAccounts))
	for i := range userAccounts {
		accountIDs = append(accountIDs, userAccounts[i].AccountID)
	}

	accountsByID := make(map[uint]*model.Account, len(accountIDs))
	if len(accountIDs) > 0 {
		accounts, err := a.WithContext(c).
			Where(a.ID.In(accountIDs...), a.DeletedAt.IsNull()).
			Find()
		if err != nil {
			resputil.Error(c, fmt.Sprintf("list user billing summary failed, detail: %v", err), resputil.NotSpecified)
			return
		}
		for i := range accounts {
			account := accounts[i]
			accountsByID[account.ID] = account
		}
	}

	periodFreeByUserID := make(map[uint]int64, len(userAccounts))
	totalIssueByUserID := make(map[uint]int64, len(userAccounts))
	for i := range userAccounts {
		userAccount := userAccounts[i]
		periodFreeByUserID[userAccount.UserID] += userAccount.PeriodFreeBalance
		if account := accountsByID[userAccount.AccountID]; account != nil {
			issueAmount, _ := mgr.billingService.ResolveEffectiveIssueConfigForUserAccount(
				c.Request.Context(),
				userAccount,
				account,
			)
			totalIssueByUserID[userAccount.UserID] += issueAmount
		}
	}

	resp := make([]UserBillingSummaryResp, 0, len(users))
	for i := range users {
		user := users[i]
		periodFreeTotal := periodFreeByUserID[user.ID]
		resp = append(resp, UserBillingSummaryResp{
			UserID:           user.ID,
			Username:         user.Name,
			ExtraBalance:     service.ToDisplayPoints(user.ExtraBalance),
			PeriodFreeTotal:  service.ToDisplayPoints(periodFreeTotal),
			TotalIssueAmount: service.ToDisplayPoints(totalIssueByUserID[user.ID]),
			TotalAvailable:   service.ToDisplayPoints(user.ExtraBalance + periodFreeTotal),
		})
	}
	resputil.Success(c, resp)
}

// ListUserBaseInfo godoc
//
//	@Summary		列出用户基本信息
//	@Description	列出用户信息，姓名，昵称，用户空间
//	@Tags			User
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[any]	"成功获取用户信息"
//	@Failure		400	{object}	resputil.Response[any]	"请求参数错误"
//	@Failure		500	{object}	resputil.Response[any]	"其他错误"
//	@Router			/v1/admin/users/baseinfo [get]
func (mgr *UserMgr) ListUserBaseInfo(c *gin.Context) {
	var users []UserBaseInfoResp
	u := query.User
	err := u.WithContext(c).
		Select(u.Name, u.Space, u.Nickname).
		Scan(&users)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("list users failed, detail: %v", err), resputil.NotSpecified)
		return
	}
	klog.Infof("list users success, count: %d", len(users))
	resputil.Success(c, users)
}

// GetUser godoc
//
//	@Summary		获取单个用户信息
//	@Description	获取指定用户的详细信息
//	@Tags			User
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		string								true	"username"
//	@Success		200		{object}	resputil.Response[UserDetailResp]	"成功获取用户信息"
//	@Failure		400		{object}	resputil.Response[any]				"请求参数错误"
//	@Failure		500		{object}	resputil.Response[any]				"其他错误"
//	@Router			/v1/users/{name} [get]
func (mgr *UserMgr) GetUser(c *gin.Context) {
	name := c.Param("name")
	token := util.GetToken(c)
	u := query.User
	user, err := u.WithContext(c).
		Where(u.Name.Eq(name)).
		First()

	if err != nil {
		resputil.Error(c, fmt.Sprintf("get user failed, detail: %v", err), resputil.NotSpecified)
		return
	}

	// 创建用户详情响应对象
	userResp := UserDetailResp{
		ID:           user.ID,
		Name:         user.Name,
		Nickname:     visibleUserNickname(c, user.ID, user.Name, user.Nickname),
		Role:         user.Role,
		Status:       user.Status,
		Banned:       service.IsUserBanned(user.BannedTimestamp),
		CreatedAt:    nil,
		ExtraBalance: service.ToDisplayPoints(user.ExtraBalance),
	}
	if !mgr.isBillingFeatureEnabled(c) || !canViewUserExtraBalance(token, user) {
		userResp.ExtraBalance = 0
	}

	// 从 Attributes 中获取需要的字段
	data := user.Attributes.Data()
	cfg := config.GetConfig()
	privileged := token.RolePlatform == model.RoleAdmin || token.UserID == user.ID
	if cfg.UserFieldVisible(config.MatchEmployeeNumber, privileged) {
		userResp.EmployeeNumber = user.EmployeeNumber
	}
	if cfg.UserFieldVisible("teacher", privileged) {
		userResp.Teacher = data.Teacher
	}
	if cfg.UserFieldVisible("group", privileged) {
		userResp.Group = data.Group
	}
	if cfg.UserFieldVisible("identity", privileged) {
		userResp.Identity = data.Identity
	}
	if cfg.UserFieldVisible("email", privileged) {
		userResp.Email = data.Email
	}
	if cfg.UserFieldVisible("phone", privileged) {
		userResp.Phone = data.Phone
	}
	if cfg.UserFieldVisible("expiredAt", privileged) {
		userResp.ExpiredAt = data.ExpiredAt
	}
	if cfg.UserFieldVisible("createdAt", privileged) {
		userResp.CreatedAt = &user.CreatedAt
	}
	if cfg.UserFieldVisible("lastLoginAt", privileged) {
		userResp.LastLoginAt = user.LastLoginAt
	}
	userResp.Avatar = data.Avatar

	klog.Infof("get user success, username: %s", name)
	resputil.Success(c, userResp)
}

func canViewUserExtraBalance(token util.JWTMessage, user *model.User) bool {
	if user == nil {
		return false
	}
	return token.RolePlatform == model.RoleAdmin || token.UserID == user.ID
}

// UpdateRole godoc
//
//	@Summary		更新角色
//	@Description	更新角色
//	@Tags			User
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		UserNameReq					true	"username"
//	@Param			data	body		UpdateRoleReq				true	"role"
//	@Success		200		{object}	resputil.Response[string]	"更新角色成功"
//	@Failure		400		{object}	resputil.Response[any]		"请求参数错误"
//	@Failure		500		{object}	resputil.Response[any]		"其他错误"
//	@Router			/v1/admin/users/{name}/role [put]
func (mgr *UserMgr) UpdateRole(c *gin.Context) {
	var req UpdateRoleReq
	var nameReq UserNameReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.Error(c, fmt.Sprintf("validate update parameters failed, detail: %v", err), resputil.NotSpecified)
		return
	}
	if err := c.ShouldBindUri(&nameReq); err != nil {
		resputil.Error(c, fmt.Sprintf("validate update parameters failed, detail: %v", err), resputil.NotSpecified)
		return
	}
	name := nameReq.Name
	if req.Role < 1 || req.Role > 3 {
		resputil.Error(c, fmt.Sprintf("role value exceeds the allowed range 1-3,detail: Role is %s,out of range", req.Role),
			resputil.NotSpecified)
		return
	}
	u := query.User
	_, err := u.WithContext(c).Where(u.Name.Eq(name)).Update(u.Role, req.Role)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("update user role failed, detail: %v", err), resputil.NotSpecified)
		return
	}

	klog.Infof("update user role success, user: %s, role: %v", name, req.Role)

	resputil.Success(c, "")
}

// CheckIfEmailVerified godoc
//
//	@Summary		检查邮箱是否已验证
//	@Description	检查邮箱是否已验证
//	@Tags			User
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[any]	"成功获取用户信息"
//	@Failure		400	{object}	resputil.Response[any]	"请求参数错误"
//	@Failure		500	{object}	resputil.Response[any]	"其他错误"
//	@Router			/v1/users/email/verified [get]
func (mgr *UserMgr) CheckIfEmailVerified(c *gin.Context) {
	type Resp struct {
		Verified            bool       `json:"verified"`
		LastEmailVerifiedAt *time.Time `json:"lastEmailVerifiedAt"`
	}

	token := util.GetToken(c)
	u := query.User
	user, err := u.WithContext(c).Where(u.ID.Eq(token.UserID)).First()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("get user failed, detail: %v", err), resputil.NotSpecified)
		return
	}

	// 检查邮箱过去半年是否验证过
	verified, last := utils.CheckEmailVerified(user.LastEmailVerifiedAt)
	resputil.Success(c, Resp{
		Verified:            verified,
		LastEmailVerifiedAt: last,
	})
}

func validateAdminProfilePatch(req, columns map[string]any) error {
	fields := config.GetConfig().UserFieldPresentation()
	for key, value := range req {
		presentation, ok := fields[key]
		if !ok || !presentation.Editable {
			return bizerr.BadRequest.InvalidRequest.New("Field is not enabled or editable: " + key)
		}
		if value != nil {
			if _, ok := value.(string); !ok {
				return bizerr.BadRequest.InvalidRequest.New("Expected string: " + key)
			}
		}
		if key == config.MatchEmployeeNumber {
			number, _ := value.(string)
			normalized := cleanEmployeeNumber(number)
			if strings.TrimSpace(number) != "" && normalized == "" {
				return bizerr.BadRequest.InvalidRequest.New("Invalid employee number")
			}
			req[key] = normalized
		}
		if key == "nickname" && value == nil {
			req[key] = ""
		}
		if key == "email" {
			columns["last_email_verified_at"] = nil
		}
	}
	return nil
}

// AdminUpdateUserAttributes godoc
//
// @Summary Admin update user attributes
// @Description Update user attributes and optionally grant or revoke SYS_ADMIN for subsequently created job containers.
// @Tags User
// @Accept json
// @Produce json
// @Security Bearer
// @Param name path string true "username"
// @Param attributes body AdminUpdateUserAttributesReq true "User attributes and optional container permission"
// @Success 200 {object} resputil.Response[string] "User attributes updated"
// @Failure 400 {object} resputil.Response[any] "Invalid request"
// @Failure 403 {object} resputil.Response[any] "Administrator permission required"
// @Failure 404 {object} resputil.Response[any] "User not found"
// @Failure 409 {object} resputil.Response[any] "Employee number already in use"
// @Failure 500 {object} resputil.Response[any] "Database unavailable"
// @Router /v1/admin/users/{name}/attributes [put]
func (mgr *UserMgr) AdminUpdateUserAttributes(c *gin.Context) {
	token := util.GetToken(c)
	if token.RolePlatform != model.RoleAdmin {
		resputil.HandleError(c, bizerr.Forbidden.PermissionDenied.New("Administrator permission is required"))
		return
	}
	var nameReq UserNameReq
	var req map[string]any
	if err := c.ShouldBindUri(&nameReq); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("A username is required"))
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("Invalid user attributes"))
		return
	}
	columns := map[string]any{}
	if value, ok := req["containerSysAdminEnabled"]; ok {
		enabled, valid := value.(bool)
		if !valid {
			resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("Invalid container permission"))
			return
		}
		columns["container_sys_admin_enabled"] = enabled
		delete(req, "containerSysAdminEnabled")
	}
	if err := validateAdminProfilePatch(req, columns); err != nil {
		resputil.HandleError(c, err)
		return
	}
	if err := service.PatchUserProfile(c.Request.Context(), nameReq.Name, req, columns); err != nil {
		resputil.HandleError(c, err)
		return
	}
	resputil.Success(c, "User attributes updated successfully")
}

// AdjustUserExtraBalance godoc
//
//	@Summary		调整用户额外点数
//	@Description	管理员按增量调整用户 extraBalance（可正可负），使用行锁避免并发覆盖
//	@Tags			User
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		string									true	"username"
//	@Param			body	body		AdjustUserExtraBalanceReq				true	"增量与原因"
//	@Success		200		{object}	resputil.Response[AdjustUserExtraBalanceResp]	"调整成功"
//	@Failure		400		{object}	resputil.Response[any]					"请求参数错误"
//	@Failure		500		{object}	resputil.Response[any]					"其他错误"
//	@Router			/v1/admin/users/{name}/billing/extra-balance [post]
func (mgr *UserMgr) AdjustUserExtraBalance(c *gin.Context) {
	var (
		nameReq UserNameReq
		req     AdjustUserExtraBalanceReq
		resp    AdjustUserExtraBalanceResp
	)
	if err := c.ShouldBindUri(&nameReq); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("invalid uri params: %v", err))
		return
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("invalid request body: %v", err))
		return
	}

	err := query.GetDB().WithContext(c).Transaction(func(tx *gorm.DB) error {
		txQuery := query.Use(tx)
		u := txQuery.User
		user, err := u.WithContext(c).
			Clauses(clause.Locking{Strength: "UPDATE"}).
			Where(u.Name.Eq(nameReq.Name), u.DeletedAt.IsNull()).
			First()
		if err != nil {
			return err
		}

		before := user.ExtraBalance
		delta := req.Delta.MicroPoints()
		after := before + delta
		if after < 0 {
			return fmt.Errorf("extraBalance would be negative: before=%d delta=%d", before, delta)
		}
		if _, err := u.WithContext(c).
			Where(u.ID.Eq(user.ID), u.DeletedAt.IsNull()).
			Update(u.ExtraBalance, after); err != nil {
			return err
		}
		resp = AdjustUserExtraBalanceResp{
			UserID:        user.ID,
			Username:      user.Name,
			BeforeBalance: service.ToDisplayPoints(before),
			Delta:         service.ToDisplayPoints(delta),
			AfterBalance:  service.ToDisplayPoints(after),
		}
		return nil
	})
	if err != nil {
		resputil.Error(c, fmt.Sprintf("adjust user extra balance failed: %v", err), resputil.NotSpecified)
		return
	}

	klog.Infof(
		"adjust user extra balance success, user=%s delta=%.2f before=%.2f after=%.2f reason=%s",
		resp.Username,
		resp.Delta,
		resp.BeforeBalance,
		resp.AfterBalance,
		req.Reason,
	)
	resputil.Success(c, resp)
}

func (mgr *UserMgr) GetUserBillingAccounts(c *gin.Context) {
	if !mgr.isBillingFeatureEnabled(c) {
		resputil.Success(c, []UserBillingAccountResp{})
		return
	}
	var nameReq UserNameReq
	if err := c.ShouldBindUri(&nameReq); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("invalid uri params: %v", err))
		return
	}

	u := query.User
	user, err := u.WithContext(c).
		Where(u.Name.Eq(nameReq.Name), u.DeletedAt.IsNull()).
		First()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to load user: %v", err), resputil.NotSpecified)
		return
	}

	ua := query.UserAccount
	a := query.Account
	userAccounts, err := ua.WithContext(c).
		Where(ua.UserID.Eq(user.ID), ua.DeletedAt.IsNull()).
		Order(ua.AccountID).
		Find()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to query user billing accounts: %v", err), resputil.NotSpecified)
		return
	}

	accountIDs := make([]uint, 0, len(userAccounts))
	for i := range userAccounts {
		accountIDs = append(accountIDs, userAccounts[i].AccountID)
	}

	accountsByID := make(map[uint]*model.Account, len(accountIDs))
	if len(accountIDs) > 0 {
		accounts, err := a.WithContext(c).
			Where(a.ID.In(accountIDs...), a.DeletedAt.IsNull()).
			Find()
		if err != nil {
			resputil.Error(c, fmt.Sprintf("failed to query user billing accounts: %v", err), resputil.NotSpecified)
			return
		}
		for i := range accounts {
			accountsByID[accounts[i].ID] = accounts[i]
		}
	}

	resp := make([]UserBillingAccountResp, 0, len(userAccounts))
	for i := range userAccounts {
		row := userAccounts[i]
		account := accountsByID[row.AccountID]
		if account == nil {
			continue
		}
		issueAmount, issuePeriod := mgr.billingService.ResolveEffectiveIssueConfigForUserAccount(
			c.Request.Context(),
			row,
			account,
		)
		nextIssueAt := mgr.billingService.ComputeNextIssueAt(account.BillingLastIssuedAt, issuePeriod, time.Now())
		resp = append(resp, UserBillingAccountResp{
			AccountID:                   account.ID,
			AccountName:                 account.Name,
			AccountNickname:             account.Nickname,
			PeriodFreeBalance:           service.ToDisplayPoints(row.PeriodFreeBalance),
			ExtraBalance:                service.ToDisplayPoints(user.ExtraBalance),
			TotalAvailable:              service.ToDisplayPoints(row.PeriodFreeBalance + user.ExtraBalance),
			LastIssuedAt:                account.BillingLastIssuedAt,
			NextIssueAt:                 nextIssueAt,
			EffectiveIssueAmount:        service.ToDisplayPoints(issueAmount),
			EffectiveIssuePeriodMinutes: issuePeriod,
		})
	}

	resputil.Success(c, resp)
}
