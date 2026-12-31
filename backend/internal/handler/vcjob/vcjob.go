package vcjob

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	k8serrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"
	scheduling "volcano.sh/apis/pkg/apis/scheduling/v1beta1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/handler"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
	"github.com/raids-lab/crater/pkg/aitaskctl"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/constants"
	"github.com/raids-lab/crater/pkg/crclient"
	"github.com/raids-lab/crater/pkg/extender"
	"github.com/raids-lab/crater/pkg/imageregistry"
	"github.com/raids-lab/crater/pkg/jobevents"
	"github.com/raids-lab/crater/pkg/monitor"
	"github.com/raids-lab/crater/pkg/packer"
	"github.com/raids-lab/crater/pkg/utils"
)

//nolint:gochecknoinits // This is the standard way to register a gin handler.
func init() {
	handler.Registers = append(handler.Registers, NewVolcanojobMgr)
}

type VolcanojobMgr struct {
	name           string
	client         client.Client
	config         *rest.Config
	kubeClient     kubernetes.Interface
	imagePacker    packer.ImagePackerInterface
	imageRegistry  imageregistry.ImageRegistryInterface
	serviceManager crclient.ServiceManagerInterface
	configService  *service.ConfigService
	queueQuotaSvc  *service.QueueQuotaService
	queueWarnings  *extender.QueueWarnings
	billingService *service.BillingService
	userBanService *service.UserBanService
}

func NewVolcanojobMgr(conf *handler.RegisterConfig) handler.Manager {
	return &VolcanojobMgr{
		name:           "vcjobs",
		client:         conf.Client,
		config:         conf.KubeConfig,
		kubeClient:     conf.KubeClient,
		imagePacker:    conf.ImagePacker,
		imageRegistry:  conf.ImageRegistry,
		serviceManager: conf.ServiceManager,
		configService:  conf.ConfigService,
		queueQuotaSvc:  conf.QueueQuotaService,
		queueWarnings:  conf.QueueWarnings,
		billingService: conf.BillingService,
		userBanService: conf.UserBanService,
	}
}

func (mgr *VolcanojobMgr) GetName() string { return mgr.name }

func (mgr *VolcanojobMgr) RegisterPublic(_ *gin.RouterGroup) {}

func (mgr *VolcanojobMgr) RegisterProtected(g *gin.RouterGroup) {
	g.GET("", mgr.GetSelfJobs)
	g.GET("facets", mgr.GetSelfJobFacets)
	g.GET("queue", mgr.GetAccountQueue)
	g.GET("all", mgr.GetAllJobsInDays)
	g.GET("all/facets", mgr.GetAllJobFacets)
	g.GET("all/active-counts", mgr.GetActiveJobCounts)
	g.GET("account", mgr.GetAccountJobsInDays)
	g.GET("account/facets", mgr.GetAccountJobFacets)
	g.GET("account/active-counts", mgr.GetAccountActiveJobCounts)
	g.GET("user/:username", mgr.GetUserJobsInDays)
	g.GET("user/:username/facets", mgr.GetUserJobFacets)
	g.GET("billing", mgr.GetSelfJobBilling)
	g.GET("billing/all", mgr.GetAllJobBillingInDays)
	g.GET("billing/user/:username", mgr.GetUserJobBillingInDays)
	g.DELETE(":name", mgr.DeleteJob)

	g.GET(":name/detail", mgr.GetJobDetail)
	g.GET(":name/billing", mgr.GetJobBillingDetail)
	g.GET(":name/yaml", mgr.GetJobYaml)
	g.GET(":name/pods", mgr.GetJobPods)
	g.GET(":name/template", mgr.GetJobTemplate)
	g.GET(":name/event", mgr.GetJobEvents)
	g.PUT(":name/alert", mgr.ToggleAlertState)

	// open ssh
	g.POST(":name/ssh", mgr.UserOpenSSH)
	g.GET(":name/exec", mgr.UserExec)

	// snapshot - 通用作业快照功能，适用于 Jupyter 和 Custom 类型作业
	g.POST(":name/snapshot", mgr.CreateSnapshot)

	// jupyter
	g.POST("jupyter", withAgentJobSubmission("jpt", mgr.CreateJupyterJob))
	g.GET(":name/token", mgr.GetJobToken)

	// webide
	g.POST("webide", withAgentJobSubmission("vsc", mgr.CreateWebIDEJob))
	g.GET(":name/secret", mgr.GetWebIDESecret)

	// training
	g.POST("training", withAgentJobSubmission("sg", mgr.CreateTrainingJob))

	// tensorflow
	g.POST("tensorflow", withAgentJobSubmission("tf", mgr.CreateTensorflowJob))

	// pytorch
	g.POST("pytorch", withAgentJobSubmission("pyt", mgr.CreatePytorchJob))
}

func (mgr *VolcanojobMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.GET("", mgr.GetAllJobsInDays)
	g.GET("facets", mgr.GetAllJobFacets)
	g.GET("queue", mgr.GetAdminQueue)
	g.GET("user/:username", mgr.GetUserJobsInDays)
	g.GET("user/:username/facets", mgr.GetUserJobFacets)
	g.GET("billing", mgr.GetAllJobBillingInDays)
	g.GET("billing/user/:username", mgr.GetUserJobBillingInDays)
	g.GET(":name/detail", mgr.AdminGetJobDetail)
	g.GET(":name/billing", mgr.GetJobBillingDetail)
	g.GET(":name/exec", mgr.AdminExec)
	// delete job
	g.DELETE(":name", mgr.AdminDeleteJob)
}

const (
	VolcanoSchedulerName = "volcano"

	AnnotationKeyUser                    = "crater.raids.io/user"          // 用户名，以小写字母开头
	AnnotationKeyTaskName                = "crater.raids.io/task-name"     // 任务名称（可能是中文）
	AnnotationKeyTaskTemplate            = "crater.raids.io/task-template" // 任务模板
	AnnotationKeyJupyter                 = "crater.raids.io/jupyter-token" // Jupyter token cache
	AnnotationKeyWebIDE                  = "crater.raids.io/webide-token"  // WebIDE token cache
	AnnotationKeyAlertEnabled            = "crater.raids.io/alert-enabled" // 是否开启告警
	AnnotationKeySSHEnabled              = "crater.raids.io/ssh-enabled"   // SSH 缓存，格式为 "ip:port"
	AnnotationKeyUserID                  = vcjobservice.AnnotationKeyUserID
	AnnotationKeyForwards                = "crater.raids.io/forwards"
	AnnotationKeyWaitingToleranceSeconds = vcjobservice.AnnotationKeyWaitingToleranceSeconds

	// VolumeData  = "crater-rw-workspace"
	VolumeCache = "crater-cache"
	JYCache     = "jycache"

	JupyterPort     = 8888
	TensorBoardPort = 6006
	SSHPort         = 22
)

type (
	JobActionReq struct {
		JobName string `uri:"name" binding:"required"`
	}

	JupyterTokenResp struct {
		BaseURL   string `json:"baseURL"`
		Token     string `json:"token"`
		PodName   string `json:"podName"`
		Namespace string `json:"namespace"`
		FullURL   string `json:"fullURL"`
	}
)

type ForwardType = vcjobservice.ForwardType

const (
	IngressType  = vcjobservice.IngressType
	NodePortType = vcjobservice.NodePortType
)

type Forward = vcjobservice.Forward

func (mgr *VolcanojobMgr) checkBillingBeforeCreate(c *gin.Context, userID, accountID uint) error {
	if mgr.billingService == nil {
		return nil
	}
	return mgr.billingService.OnJobCreateCheck(c.Request.Context(), userID, accountID)
}

func (mgr *VolcanojobMgr) preCheckCreateJob(
	c *gin.Context,
	token util.JWTMessage,
	requireInteractiveLimit bool,
) bool {
	if !handler.RequireUserBanCapability(c, mgr.userBanService, service.UserBanCapabilityJobSubmission) {
		return false
	}
	if err := mgr.checkBillingBeforeCreate(c, token.UserID, token.AccountID); err != nil {
		recordAgentJobError(c, "billing_blocked")
		resputil.Error(c, err.Error(), resputil.BusinessLogicError)
		return false
	}
	if requireInteractiveLimit {
		if err := aitaskctl.CheckInteractiveLimitBeforeCreate(c, token.UserID, token.AccountID); err != nil {
			resputil.Error(c, err.Error(), resputil.ServiceError)
			return false
		}
	}
	exceededResources, err := aitaskctl.CheckResourcesBeforeCreateJob(c, token.UserID, token.AccountID)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.ServiceError)
		return false
	}
	if len(exceededResources) > 0 {
		recordAgentJobError(c, "quota_exceeded")
		resputil.Error(c, fmt.Sprintf("%v", exceededResources), resputil.NotSpecified)
		return false
	}
	return true
}

type (
	DatasetMount struct {
		DatasetID uint   `json:"datasetID"`
		MountPath string `json:"mountPath"`
	}

	CreateJobCommon struct {
		Name          string                       `json:"name" binding:"required"`
		VolumeMounts  []util.VolumeMount           `json:"volumeMounts,omitempty"`
		DatasetMounts []DatasetMount               `json:"datasetMounts,omitempty"`
		Envs          []v1.EnvVar                  `json:"envs,omitempty"`
		Selectors     []v1.NodeSelectorRequirement `json:"selectors,omitempty"`
		Template      string                       `json:"template"`
		AlertEnabled  bool                         `json:"alertEnabled"`
		// SysAdminEnabled is opt-in for this creation only and requires administrator authorization.
		SysAdminEnabled   bool      `json:"sysAdminEnabled"`
		CpuPinningEnabled bool      `json:"cpuPinningEnabled"`
		Forwards          []Forward `json:"forwards,omitempty"`
	}
)

// resolveWaitingTolerance returns the platform default stamped onto every submitted job; the extender
// reads it back to decide when a waiting job has timed out.
func (mgr *VolcanojobMgr) resolveWaitingTolerance(ctx context.Context) (*int64, error) {
	if mgr.configService == nil {
		return nil, fmt.Errorf("config service is not initialized")
	}

	cfg, err := mgr.configService.GetSchedulerExtenderConfig(ctx)
	if err != nil {
		return nil, err
	}
	return &cfg.JobWaitingToleranceSeconds, nil
}

// DeleteJob godoc
//
//	@Summary		Delete the job
//	@Description	Delete the job by client-go
//	@Tags			VolcanoJob
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		string					true	"Job Name"
//	@Success		200		{object}	resputil.Response[any]	"Success"
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/vcjobs/{name} [delete]
func (mgr *VolcanojobMgr) DeleteJob(c *gin.Context) {
	mgr.deleteJob(c, false)
}

func getDeleteJobOperatorDisplayName(name, nickname string) string {
	if nickname != "" {
		return nickname
	}
	if name != "" {
		return name
	}
	return "-"
}

func buildDeleteJobOperationDetails(job *model.Job) map[string]any {
	if job == nil {
		return map[string]any{}
	}

	return map[string]any{
		"jobName":        job.JobName,
		"jobDisplayName": job.Name,
		"owner":          getDeleteJobOperatorDisplayName(job.User.Name, job.User.Nickname),
		"account":        getDeleteJobOperatorDisplayName(job.Account.Name, job.Account.Nickname),
		"jobType":        string(job.JobType),
		"previousStatus": string(job.Status),
	}
}

type deleteJobPlan struct {
	shouldDeleteRecord bool
	shouldDeleteJob    bool
	clusterJob         *batch.Job
}

func buildDeleteJobSuccessDetails(
	job *model.Job,
	shouldDeleteRecord bool,
	shouldDeleteJob bool,
) map[string]any {
	details := buildDeleteJobOperationDetails(job)
	details["deletedRecord"] = shouldDeleteRecord
	details["deletedClusterJob"] = shouldDeleteJob
	return details
}

func buildDeleteJobOperationRecorder(
	c *gin.Context,
	enabled bool,
	jobName string,
) func(status, message string, job *model.Job, details map[string]any) {
	return func(status, message string, job *model.Job, details map[string]any) {
		if !enabled {
			return
		}

		logDetails := details
		if len(logDetails) == 0 {
			logDetails = buildDeleteJobOperationDetails(job)
		}
		if len(logDetails) == 0 {
			logDetails = map[string]any{}
		}

		logDetails["jobName"] = jobName
		handler.RecordOperationLog(
			c,
			constants.OpTypeDeleteJob,
			jobName,
			status,
			message,
			logDetails,
		)
	}
}

func (mgr *VolcanojobMgr) getDeleteJobRecord(c *gin.Context, jobName string) (*model.Job, error) {
	token := util.GetToken(c)
	return getJob(c.Request.Context(), jobName, &token)
}

func (mgr *VolcanojobMgr) buildDeleteJobPlan(c *gin.Context, jobRecord *model.Job) (*deleteJobPlan, error) {
	clusterJob := &batch.Job{}
	namespace := config.GetConfig().Namespaces.Job
	if err := mgr.client.Get(c, client.ObjectKey{Name: jobRecord.JobName, Namespace: namespace}, clusterJob); err != nil {
		if k8serrors.IsNotFound(err) {
			return &deleteJobPlan{
				shouldDeleteRecord: jobRecord.Status != model.Prequeue,
				shouldDeleteJob:    false,
				clusterJob:         nil,
			}, nil
		}

		return nil, err
	}

	phase := clusterJob.Status.State.Phase
	shouldDeleteRecord := phase == batch.Failed ||
		phase == batch.Completed ||
		phase == batch.Aborted ||
		phase == batch.Terminated

	return &deleteJobPlan{
		shouldDeleteRecord: shouldDeleteRecord,
		shouldDeleteJob:    true,
		clusterJob:         clusterJob,
	}, nil
}

func (mgr *VolcanojobMgr) applyDeleteJobPlan(c *gin.Context, record *model.Job, plan *deleteJobPlan) error {
	j := query.Job
	if plan.shouldDeleteRecord {
		if err := mgr.settleJobBeforeDelete(c, record, plan.clusterJob); err != nil {
			return err
		}
		completedAt := resolveDeleteSettlementTime(record, plan.clusterJob)
		return query.Q.Transaction(func(tx *query.Query) error {
			j := tx.Job
			withoutCompletion := j.WithContext(c).Where(j.CompletedTimestamp.IsNull()).Or(j.CompletedTimestamp.Eq(time.Time{}))
			if _, err := j.WithContext(c).Where(j.JobName.Eq(record.JobName), withoutCompletion).
				UpdateSimple(j.CompletedTimestamp.Value(completedAt)); err != nil {
				return err
			}
			_, err := j.WithContext(c).Where(j.JobName.Eq(record.JobName)).Delete()
			return err
		})
	}

	completedAt := time.Now()
	if mgr.billingService != nil {
		finalJob := *record
		finalJob.Status = model.Deleted
		finalJob.CompletedTimestamp = completedAt
		if err := mgr.billingService.OnJobFinishedSettlement(c.Request.Context(), &finalJob); err != nil {
			return err
		}
	}

	_, err := j.WithContext(c).Where(j.JobName.Eq(record.JobName)).Updates(model.Job{
		Status:             model.Deleted,
		CompletedTimestamp: completedAt,
	})
	return err
}

func (mgr *VolcanojobMgr) deleteClusterJob(c *gin.Context, plan *deleteJobPlan) error {
	if !plan.shouldDeleteJob || plan.clusterJob == nil {
		return nil
	}

	return mgr.client.Delete(c, plan.clusterJob)
}

func (mgr *VolcanojobMgr) deleteJob(c *gin.Context, recordAdminOperation bool) {
	var req JobActionReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	recordDeleteJobOperation := buildDeleteJobOperationRecorder(
		c,
		recordAdminOperation,
		req.JobName,
	)

	jobRecord, err := mgr.getDeleteJobRecord(c, req.JobName)
	if err != nil {
		recordDeleteJobOperation(constants.OpStatusFailed, err.Error(), nil, nil)
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	plan, err := mgr.buildDeleteJobPlan(c, jobRecord)
	if err != nil {
		recordDeleteJobOperation(constants.OpStatusFailed, err.Error(), jobRecord, nil)
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	if err := mgr.applyDeleteJobPlan(c, jobRecord, plan); err != nil {
		recordDeleteJobOperation(constants.OpStatusFailed, err.Error(), jobRecord, nil)
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	if err := mgr.deleteClusterJob(c, plan); err != nil {
		recordDeleteJobOperation(constants.OpStatusFailed, err.Error(), jobRecord, nil)
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	recordDeleteJobOperation(
		constants.OpStatusSuccess,
		"",
		jobRecord,
		buildDeleteJobSuccessDetails(jobRecord, plan.shouldDeleteRecord, plan.shouldDeleteJob),
	)

	resputil.Success(c, nil)
}

func (mgr *VolcanojobMgr) settleJobBeforeDelete(c *gin.Context, record *model.Job, job *batch.Job) error {
	if mgr.billingService == nil || record == nil {
		return nil
	}

	finalJob := *record
	finalJob.CompletedTimestamp = resolveDeleteSettlementTime(record, job)
	return mgr.billingService.OnJobFinishedSettlement(c.Request.Context(), &finalJob)
}

func resolveDeleteSettlementTime(record *model.Job, job *batch.Job) time.Time {
	if record != nil && !record.CompletedTimestamp.IsZero() {
		return record.CompletedTimestamp
	}
	if job != nil && !job.Status.State.LastTransitionTime.IsZero() {
		return job.Status.State.LastTransitionTime.Time
	}
	return time.Now()
}

// AdminDeleteJob godoc
//
//	@Summary		Admin delete the job
//	@Description	管理员删除用户作业
//	@Tags			VolcanoJob
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		string					true	"Job Name"
//	@Success		200		{object}	resputil.Response[any]	"Success"
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/admin/vcjobs/{name} [delete]
func (mgr *VolcanojobMgr) AdminDeleteJob(c *gin.Context) {
	mgr.deleteJob(c, true)
}

func (mgr *VolcanojobMgr) getPodLog(c *gin.Context, namespace, podName string) (*bytes.Buffer, error) {
	logOptions := &v1.PodLogOptions{}
	logReq := mgr.kubeClient.CoreV1().Pods(namespace).GetLogs(podName, logOptions)
	logs, err := logReq.Stream(c)
	if err != nil {
		return nil, err
	}
	defer logs.Close()
	buf := new(bytes.Buffer)
	_, err = buf.ReadFrom(logs)
	if err != nil {
		return nil, err
	}
	return buf, nil
}

type GetJobLogResp struct {
	Logs map[string]string `json:"logs"`
}

type (
	JobResp struct {
		Name                    string           `json:"name"`
		JobName                 string           `json:"jobName"`
		Owner                   string           `json:"owner"`
		UserInfo                model.UserInfo   `json:"userInfo"`
		JobType                 string           `json:"jobType"`
		ClientInfo              *util.ClientInfo `json:"clientInfo"`
		WaitingToleranceSeconds *int64           `json:"waitingToleranceSeconds,omitempty"`
		Queue                   string           `json:"queue"`
		AccountName             string           `json:"accountName"`
		Status                  string           `json:"status"`
		PodGroupPhase           string           `json:"podGroupPhase,omitempty"`
		CreationTimestamp       metav1.Time      `json:"createdAt"`
		RunningTimestamp        metav1.Time      `json:"startedAt"`
		CompletedTimestamp      metav1.Time      `json:"completedAt"`
		Nodes                   []string         `json:"nodes"`
		Resources               v1.ResourceList  `json:"resources"`
		Locked                  bool             `json:"locked"`
		PermanentLocked         bool             `json:"permanentLocked"`
		LockedTimestamp         metav1.Time      `json:"lockedTimestamp"`
		BilledPointsTotal       float64          `json:"billedPointsTotal"`
	}

	JobBillingResp struct {
		JobName           string  `json:"jobName"`
		Name              string  `json:"name"`
		BilledPointsTotal float64 `json:"billedPointsTotal"`
	}
)

// GetSelfJobs godoc
//
//	@Summary		Get the jobs of the user
//	@Description	Get the jobs of the user by client-go
//	@Tags			VolcanoJob
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			page		query	int	false	"Page number"
//	@Param			page_size	query	int	false	"Page size, 1-200"
//	@Param			sort		query	string	false	"Sort up to 3 fields including phase and id, prefix - for descending, unknown phases last"
//	@Param			search		query	string	false	"Search jobs"
//	@Param			days		query	int	false	"Number of days to look back, -1 for all"
//	@Param			job_type	query	[]string	false	"Job types" collectionFormat(multi)
//	@Param			status		query	[]string	false	"Job statuses" collectionFormat(multi)
//	@Param		phase	query	[]string	false	"UI phases AND status, repeat or comma-separate up to 20 values. Init encodes empty. Pending includes legacy Prequeue" Enums(Init,Pending,Inqueue,Starting,Running,Restarting,Completing,Completed,Aborting,Aborted,Terminating,Terminated,Failed,Deleted,Freed) collectionFormat(multi)
//	@Param			node		query	string	false	"Node name"
//	@Success		200	{object}	resputil.Response[resputil.Page[JobResp]]	"Volcano Job List"
//	@Failure		400	{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500	{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/vcjobs [get]
//
//nolint:lll // Swag requires full parameter enum annotations on one line.
func (mgr *VolcanojobMgr) GetSelfJobs(c *gin.Context) {
	mgr.listJobs(c, -1, selfJobScope(c))
}

// GetAllJobsInDays godoc
//
//	@Summary		Get all of the jobs
//	@Description	List jobs submitted within the requested time range.
//	@Tags			VolcanoJob
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			days	query	int	false	"Number of days to look back, -1 for all"	default(7)
//	@Param			include_active	query	bool	false	"Also include running and waiting jobs submitted before the time range"
//	@Param			page		query	int	false	"Page number"
//	@Param			page_size	query	int	false	"Page size, 1-200"
//	@Param			sort		query	string	false	"Sort up to 3 fields including phase and id, prefix - for descending, unknown phases last"
//	@Param			search		query	string	false	"Search jobs"
//	@Param			job_type	query	[]string	false	"Job types" collectionFormat(multi)
//	@Param			status		query	[]string	false	"Job statuses" collectionFormat(multi)
//	@Param		phase	query	[]string	false	"UI phases AND status, repeat or comma-separate up to 20 values. Init encodes empty. Pending includes legacy Prequeue" Enums(Init,Pending,Inqueue,Starting,Running,Restarting,Completing,Completed,Aborting,Aborted,Terminating,Terminated,Failed,Deleted,Freed) collectionFormat(multi)
//	@Param			node		query	string	false	"Node name"
//	@Success		200		{object}	resputil.Response[resputil.Page[JobResp]]	"admin get Volcano Job List"
//	@Failure		400		{object}	resputil.Response[any]	"admin Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/vcjobs/all [get]
//
//nolint:lll // Swag requires full parameter enum annotations on one line.
func (mgr *VolcanojobMgr) GetAllJobsInDays(c *gin.Context) {
	mgr.listJobs(c, allJobsDefaultDays, jobListScope{})
}

// GetAccountJobsInDays godoc
//
//	@Summary		Get jobs in the active account
//	@Description	List jobs submitted within the requested time range in the active account.
//	@Tags			VolcanoJob
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			days	query	int	false	"Number of days to look back, -1 for all"	default(7)
//	@Param			include_active	query	bool	false	"Also include running and waiting jobs submitted before the time range"
//	@Param			page		query	int	false	"Page number"
//	@Param			page_size	query	int	false	"Page size, 1-200"
//	@Param			sort		query	string	false	"Sort up to 3 fields including phase and id, prefix - for descending, unknown phases last"
//	@Param			search		query	string	false	"Search jobs"
//	@Param			job_type	query	[]string	false	"Job types" collectionFormat(multi)
//	@Param			status		query	[]string	false	"Job statuses" collectionFormat(multi)
//	@Param		phase	query	[]string	false	"UI phases AND status, repeat or comma-separate up to 20 values. Init encodes empty. Pending includes legacy Prequeue" Enums(Init,Pending,Inqueue,Starting,Running,Restarting,Completing,Completed,Aborting,Aborted,Terminating,Terminated,Failed,Deleted,Freed) collectionFormat(multi)
//	@Param			node		query	string	false	"Node name"
//	@Success		200		{object}	resputil.Response[resputil.Page[JobResp]]	"account Volcano Job List"
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/vcjobs/account [get]
//
//nolint:lll // Swag requires full parameter enum annotations on one line.
func (mgr *VolcanojobMgr) GetAccountJobsInDays(c *gin.Context) {
	mgr.listJobs(c, allJobsDefaultDays, accountJobScope(c))
}

func (mgr *VolcanojobMgr) listJobs(c *gin.Context, defaultDays int, scope jobListScope) {
	request, err := bindJobListQuery(c, true)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	jobs, total, err := findJobs(c.Request.Context(), scope, &request, defaultDays)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "list jobs failed"))
		return
	}
	resputil.Success(c, resputil.NewPage(
		convertJobResp(jobs),
		total,
		request.Page,
		request.PageSize,
	))
}

// GetSelfJobFacets godoc
//
//	@Summary	Get job facets for the current user
//	@Description	Each facet ignores its own filter. Other filters, including the other status dimension, and scopes apply.
//	@Tags		VolcanoJob
//	@Produce	json
//	@Security	Bearer
//	@Param		days	query	int	false	"Number of days to look back, -1 for all"
//	@Param		search	query	string	false	"Search jobs"
//	@Param		job_type	query	[]string	false	"Job types" collectionFormat(multi)
//	@Param		status	query	[]string	false	"Job statuses" collectionFormat(multi)
//	@Param		phase	query	[]string	false	"UI phases AND status, repeat or comma-separate up to 20 values. Init encodes empty. Pending includes legacy Prequeue" Enums(Init,Pending,Inqueue,Starting,Running,Restarting,Completing,Completed,Aborting,Aborted,Terminating,Terminated,Failed,Deleted,Freed) collectionFormat(multi)
//	@Param		node	query	string	false	"Node name"
//	@Success	200	{object}	resputil.Response[resputil.FacetResponse]
//	@Router		/v1/vcjobs/facets [get]
//
//nolint:lll // Swag requires full parameter enum annotations on one line.
func (mgr *VolcanojobMgr) GetSelfJobFacets(c *gin.Context) {
	mgr.listJobFacets(c, -1, selfJobScope(c), false)
}

// GetAllJobFacets godoc
//
//	@Summary	Get all visible job facets
//	@Description	Each facet ignores its own filter. Other filters, including the other status dimension, and scopes apply.
//	@Tags		VolcanoJob
//	@Produce	json
//	@Security	Bearer
//	@Param		days	query	int	false	"Number of days to look back, -1 for all"
//	@Param		include_active	query	bool	false	"Also include running and waiting jobs submitted before the time range"
//	@Param		summary	query	string	false	"Return submitter counts across all statuses in place of running-only owner and GPU counts" Enums(submissions)
//	@Param		search	query	string	false	"Search jobs"
//	@Param		job_type	query	[]string	false	"Job types" collectionFormat(multi)
//	@Param		status	query	[]string	false	"Job statuses" collectionFormat(multi)
//	@Param		phase	query	[]string	false	"UI phases AND status, repeat or comma-separate up to 20 values. Init encodes empty. Pending includes legacy Prequeue" Enums(Init,Pending,Inqueue,Starting,Running,Restarting,Completing,Completed,Aborting,Aborted,Terminating,Terminated,Failed,Deleted,Freed) collectionFormat(multi)
//	@Param		node	query	string	false	"Node name"
//	@Success	200	{object}	resputil.Response[resputil.FacetResponse]
//	@Router		/v1/vcjobs/all/facets [get]
//
//nolint:lll // Swag requires full parameter enum annotations on one line.
func (mgr *VolcanojobMgr) GetAllJobFacets(c *gin.Context) {
	mgr.listJobFacets(c, allJobsDefaultDays, jobListScope{}, true)
}

// GetAccountJobFacets godoc
//
//	@Summary	Get job facets in the active account
//	@Description	Each facet ignores its own filter. Other filters, including the other status dimension, and scopes apply.
//	@Tags		VolcanoJob
//	@Produce	json
//	@Security	Bearer
//	@Param		days	query	int	false	"Number of days to look back, -1 for all"
//	@Param		include_active	query	bool	false	"Also include running and waiting jobs submitted before the time range"
//	@Param		summary	query	string	false	"Return submitter counts across all statuses in place of running-only owner and GPU counts" Enums(submissions)
//	@Param		search	query	string	false	"Search jobs"
//	@Param		job_type	query	[]string	false	"Job types" collectionFormat(multi)
//	@Param		status	query	[]string	false	"Job statuses" collectionFormat(multi)
//	@Param		phase	query	[]string	false	"UI phases AND status, repeat or comma-separate up to 20 values. Init encodes empty. Pending includes legacy Prequeue" Enums(Init,Pending,Inqueue,Starting,Running,Restarting,Completing,Completed,Aborting,Aborted,Terminating,Terminated,Failed,Deleted,Freed) collectionFormat(multi)
//	@Param		node	query	string	false	"Node name"
//	@Success	200	{object}	resputil.Response[resputil.FacetResponse]
//	@Router		/v1/vcjobs/account/facets [get]
//
//nolint:lll // Swag requires full parameter enum annotations on one line.
func (mgr *VolcanojobMgr) GetAccountJobFacets(c *gin.Context) {
	mgr.listJobFacets(c, allJobsDefaultDays, accountJobScope(c), true)
}

// GetActiveJobCounts godoc
//
//	@Summary	Count current running jobs, waiting jobs, and distinct submitters of running jobs
//	@Tags		VolcanoJob
//	@Produce	json
//	@Security	Bearer
//	@Success	200	{object}	resputil.Response[ActiveJobCounts]
//	@Router		/v1/vcjobs/all/active-counts [get]
func (mgr *VolcanojobMgr) GetActiveJobCounts(c *gin.Context) {
	serveActiveJobCounts(c, jobListScope{})
}

// GetAccountActiveJobCounts godoc
//
//	@Summary	Count current running jobs, waiting jobs, and distinct submitters of running jobs in the active account
//	@Tags		VolcanoJob
//	@Produce	json
//	@Security	Bearer
//	@Success	200	{object}	resputil.Response[ActiveJobCounts]
//	@Router		/v1/vcjobs/account/active-counts [get]
func (mgr *VolcanojobMgr) GetAccountActiveJobCounts(c *gin.Context) {
	serveActiveJobCounts(c, accountJobScope(c))
}

func serveActiveJobCounts(c *gin.Context, scope jobListScope) {
	counts, err := countActiveJobs(c, scope)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "count active jobs failed"))
		return
	}
	resputil.Success(c, counts)
}

// GetUserJobFacets godoc
//
//	@Summary	Get job facets for a user
//	@Description	Each facet ignores its own filter. Other filters, including the other status dimension, and scopes apply.
//	@Tags		VolcanoJob
//	@Produce	json
//	@Security	Bearer
//	@Param		username	path	string	true	"Username"
//	@Param		days	query	int	false	"Number of days to look back, -1 for all"
//	@Param		search	query	string	false	"Search jobs"
//	@Param		job_type	query	[]string	false	"Job types" collectionFormat(multi)
//	@Param		status	query	[]string	false	"Job statuses" collectionFormat(multi)
//	@Param		phase	query	[]string	false	"UI phases AND status, repeat or comma-separate up to 20 values. Init encodes empty. Pending includes legacy Prequeue" Enums(Init,Pending,Inqueue,Starting,Running,Restarting,Completing,Completed,Aborting,Aborted,Terminating,Terminated,Failed,Deleted,Freed) collectionFormat(multi)
//	@Param		node	query	string	false	"Node name"
//	@Success	200	{object}	resputil.Response[resputil.FacetResponse]
//	@Router		/v1/vcjobs/user/{username}/facets [get]
//
//nolint:lll // Swag requires full parameter enum annotations on one line.
func (mgr *VolcanojobMgr) GetUserJobFacets(c *gin.Context) {
	scope, ok := resolveJobUserScope(c)
	if !ok {
		return
	}
	mgr.listJobFacets(c, userJobsDefaultDays, scope, false)
}

func (mgr *VolcanojobMgr) listJobFacets(
	c *gin.Context,
	defaultDays int,
	scope jobListScope,
	includeOverview bool,
) {
	request, err := bindJobListQuery(c, false)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	facets, err := findJobFacets(c.Request.Context(), scope, &request, defaultDays, includeOverview)
	if err != nil {
		resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "list job facets failed"))
		return
	}
	resputil.Success(c, resputil.FacetResponse{Facets: facets})
}

func resolveJobUserScope(c *gin.Context) (jobListScope, bool) {
	username := c.Param("username")
	if username == "" {
		resputil.HandleError(c, bizerr.BadRequest.MissingParameter.New("username is required"))
		return jobListScope{}, false
	}
	u := query.User
	targetUser, err := u.WithContext(c.Request.Context()).Where(u.Name.Eq(username)).First()
	if err != nil {
		resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.Wrap(err, "user not found"))
		return jobListScope{}, false
	}
	return jobListScope{UserID: &targetUser.ID}, true
}

func convertJobBillingResp(jobs []*model.Job) []JobBillingResp {
	jobList := make([]JobBillingResp, len(jobs))
	for i := range jobs {
		jobList[i] = JobBillingResp{
			JobName:           jobs[i].JobName,
			Name:              jobs[i].Name,
			BilledPointsTotal: service.ToDisplayPoints(jobs[i].BilledPointsTotal),
		}
	}
	return jobList
}

func (mgr *VolcanojobMgr) GetSelfJobBilling(c *gin.Context) {
	if mgr.billingService == nil || !mgr.billingService.IsUserFacingEnabled(c.Request.Context()) {
		resputil.Success(c, []JobBillingResp{})
		return
	}
	token := util.GetToken(c)
	j := query.Job
	jobs, err := j.WithContext(c).
		Where(j.UserID.Eq(token.UserID), j.AccountID.Eq(token.AccountID)).
		Find()
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}
	resputil.Success(c, convertJobBillingResp(jobs))
}

func (mgr *VolcanojobMgr) GetAllJobBillingInDays(c *gin.Context) {
	type QueryParams struct {
		Days int `form:"days"`
	}

	var req QueryParams
	if err := c.ShouldBindQuery(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	days := 7
	if req.Days > 0 {
		days = req.Days
	}

	j := query.Job
	q := j.WithContext(c)
	if req.Days != -1 {
		now := time.Now()
		lookbackPeriod := now.AddDate(0, 0, -days)
		q = q.Where(j.CreatedAt.Gte(lookbackPeriod))
	}
	jobs, err := q.Find()
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}
	resputil.Success(c, convertJobBillingResp(jobs))
}

func (mgr *VolcanojobMgr) GetUserJobBillingInDays(c *gin.Context) {
	username := c.Param("username")
	if username == "" {
		resputil.BadRequestError(c, "username is required")
		return
	}

	type QueryParams struct {
		Days int `form:"days"`
	}

	var req QueryParams
	if err := c.ShouldBindQuery(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	days := 30
	if req.Days > 0 {
		days = req.Days
	}

	u := query.User
	targetUser, err := u.WithContext(c).Where(u.Name.Eq(username)).First()
	if err != nil {
		resputil.Error(c, "User not found", resputil.NotSpecified)
		return
	}

	j := query.Job
	q := j.WithContext(c).Where(j.UserID.Eq(targetUser.ID))
	if req.Days != -1 {
		now := time.Now()
		lookbackPeriod := now.AddDate(0, 0, -days)
		q = q.Where(j.CreatedAt.Gte(lookbackPeriod))
	}
	jobs, err := q.Find()
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}
	resputil.Success(c, convertJobBillingResp(jobs))
}

// GetUserJobsInDays godoc
//
//	@Summary		Get jobs of a specific user within days
//	@Description	Get job list of a specific user within specified days. Both users and administrators can call this API.
//	@Tags			VolcanoJob
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			username	path		string					true	"Username"
//	@Param			days		query		int						false	"Number of days to look back, default is 30, -1 for all"	default(30)
//	@Param			page		query		int					false	"Page number"
//	@Param			page_size	query		int					false	"Page size, 1-200"
//	@Param			sort		query		string				false	"Sort up to 3 fields including phase and id, prefix - for descending, unknown phases last"
//	@Param			search		query		string				false	"Search jobs"
//	@Param			job_type	query		[]string			false	"Job types" collectionFormat(multi)
//	@Param			status		query		[]string			false	"Job statuses" collectionFormat(multi)
//	@Param		phase	query	[]string	false	"UI phases AND status, repeat or comma-separate up to 20 values. Init encodes empty. Pending includes legacy Prequeue" Enums(Init,Pending,Inqueue,Starting,Running,Restarting,Completing,Completed,Aborting,Aborted,Terminating,Terminated,Failed,Deleted,Freed) collectionFormat(multi)
//	@Param			node		query		string				false	"Node name"
//	@Success		200			{object}	resputil.Response[resputil.Page[JobResp]]	"User's Job List"
//	@Failure		400			{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		403			{object}	resputil.Response[any]	"Forbidden - insufficient permissions"
//	@Failure		404			{object}	resputil.Response[any]	"User not found"
//	@Failure		500			{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/vcjobs/user/{username} [get]
//
//nolint:lll // Swag requires full parameter enum annotations on one line.
func (mgr *VolcanojobMgr) GetUserJobsInDays(c *gin.Context) {
	scope, ok := resolveJobUserScope(c)
	if !ok {
		return
	}
	mgr.listJobs(c, userJobsDefaultDays, scope)
}

func convertJobResp(jobs []*model.Job) []JobResp {
	jobList := make([]JobResp, len(jobs))
	for i := range jobs {
		job := jobs[i]
		jobList[i] = JobResp{
			Name:    job.Name,
			JobName: job.JobName,
			Owner:   job.User.Nickname,
			UserInfo: model.UserInfo{
				Username: job.User.Name,
				Nickname: job.User.Nickname,
			},
			JobType:                 string(job.JobType),
			ClientInfo:              util.DecodeClientInfo(job.ClientInfo),
			WaitingToleranceSeconds: job.WaitingToleranceSeconds,
			Queue:                   job.Account.Nickname, // 向后兼容，保持展示账号昵称
			AccountName:             job.Account.Name,
			Status:                  string(job.Status),
			PodGroupPhase:           string(job.PodGroupPhase),
			CreationTimestamp:       metav1.NewTime(job.CreationTimestamp),
			RunningTimestamp:        metav1.NewTime(job.RunningTimestamp),
			CompletedTimestamp:      metav1.NewTime(job.CompletedTimestamp),
			Nodes:                   job.Nodes.Data(),
			Resources:               job.Resources.Data(),
			Locked:                  job.LockedTimestamp.After(utils.GetLocalTime()),
			PermanentLocked:         utils.IsPermanentTime(job.LockedTimestamp),
			LockedTimestamp:         metav1.NewTime(job.LockedTimestamp),
			BilledPointsTotal:       service.ToDisplayPoints(job.BilledPointsTotal),
		}
	}
	return jobList
}

type (
	JobDetailResp struct {
		BilledPointsTotal       *float64                      `json:"billedPointsTotal,omitempty"`
		Name                    string                        `json:"name"`
		Namespace               string                        `json:"namespace"`
		Username                string                        `json:"username"`
		Nickname                string                        `json:"nickname"`
		UserInfo                model.UserInfo                `json:"userInfo"`
		JobName                 string                        `json:"jobName"`
		JobType                 model.JobType                 `json:"jobType"`
		ClientInfo              *util.ClientInfo              `json:"clientInfo"`
		WaitingToleranceSeconds *int64                        `json:"waitingToleranceSeconds,omitempty"`
		Queue                   string                        `json:"queue"`
		Resources               v1.ResourceList               `json:"resources"`
		Status                  batch.JobPhase                `json:"status"`
		PodGroupPhase           scheduling.PodGroupPhase      `json:"podGroupPhase,omitempty"`
		ProfileData             *monitor.ProfileData          `json:"profileData"`
		ScheduleData            *model.ScheduleData           `json:"scheduleData"`
		Events                  []v1.Event                    `json:"events"`
		TerminatedStates        []v1.ContainerStateTerminated `json:"terminatedStates"`
		CreationTimestamp       metav1.Time                   `json:"createdAt"`
		RunningTimestamp        metav1.Time                   `json:"startedAt"`
		CompletedTimestamp      metav1.Time                   `json:"completedAt"`
		Locked                  bool                          `json:"locked"`
		PermanentLocked         bool                          `json:"permanentLocked"`
		LockedTimestamp         metav1.Time                   `json:"lockedTimestamp"`
	}

	// SSHPortData 定义 SSH 端口信息的结构体
	SSHPortData struct {
		IP       string `json:"IP"`
		NodePort int32  `json:"nodePort"`
		Username string `json:"username"`
	}

	// SSHInfo 定义 SSH 信息的结构体
	SSHInfo struct {
		IP   string `json:"ip"`
		Port string `json:"port"`
	}

	// SSHResp 定义返回的 SSH 信息的结构体
	SSHResp struct {
		Open bool        `json:"open"` // SSH 是否开启
		Data SSHPortData `json:"data"` // SSH 端口信息
	}

	PodDetail struct {
		Name      string          `json:"name"`
		Namespace string          `json:"namespace"`
		NodeName  *string         `json:"nodename"`
		IP        string          `json:"ip"`
		Port      string          `json:"port"`
		Resource  v1.ResourceList `json:"resource"`
		Phase     v1.PodPhase     `json:"phase"`
	}
)

// GetJobDetail godoc
//
//	@Summary		获取作业详情
//	@Description	按作业名称查询作业详情和锁定状态
//	@Tags			VolcanoJob
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		string					true	"Job Name"
//	@Success		200		{object}	resputil.Response[JobDetailResp]	"作业详情（含 locked、permanentLocked 和 lockedTimestamp）"
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/vcjobs/{name}/detail [get]
func (mgr *VolcanojobMgr) GetJobDetail(c *gin.Context) {
	var req JobActionReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	token := util.GetToken(c)

	// find from db
	job, err := getJob(c.Request.Context(), req.JobName, &token)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}
	showBilling := mgr.billingService != nil && mgr.billingService.IsUserFacingEnabled(c.Request.Context())
	writeJobDetail(c, job, showBilling)
}

// AdminGetJobDetail godoc
//
//	@Summary		获取作业详情（管理员）
//	@Description	按作业名称查询作业详情和锁定状态
//	@Tags			VolcanoJob
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		string					true	"Job Name"
//	@Success		200		{object}	resputil.Response[JobDetailResp]	"作业详情（含 locked、permanentLocked 和 lockedTimestamp）"
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		404		{object}	resputil.Response[any]	"Job not found"
//	@Failure		500		{object}	resputil.Response[any]	"Database error"
//	@Router			/v1/admin/vcjobs/{name}/detail [get]
func (mgr *VolcanojobMgr) AdminGetJobDetail(c *gin.Context) {
	var req JobActionReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.Wrap(err, "job name is required"))
		return
	}

	token := util.GetToken(c)
	job, err := getJob(c.Request.Context(), req.JobName, &token)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			resputil.HandleError(c, bizerr.NotFound.DataBaseNotFound.New("job not found"))
		} else {
			resputil.HandleError(c, bizerr.Internal.DatabaseError.Wrap(err, "failed to load job details"))
		}
		return
	}
	showBilling := mgr.billingService != nil && mgr.billingService.IsFeatureEnabled(c.Request.Context())
	writeJobDetail(c, job, showBilling)
}

func writeJobDetail(c *gin.Context, job *model.Job, showBilling bool) {
	var profileData *monitor.ProfileData
	if job.ProfileData != nil {
		profileData = job.ProfileData.Data()
	}

	var scheduleData *model.ScheduleData
	if job.ScheduleData != nil {
		scheduleData = job.ScheduleData.Data()
	}

	events := getStoredJobEvents(job)

	var terminatedStates []v1.ContainerStateTerminated
	if job.TerminatedStates != nil {
		terminatedStates = job.TerminatedStates.Data()
	}
	jobDetail := JobDetailResp{
		Name:      job.Name,
		Namespace: job.Attributes.Data().Namespace,
		Username:  job.User.Name,
		Nickname:  job.User.Nickname,
		UserInfo: model.UserInfo{
			Username: job.User.Name,
			Nickname: job.User.Nickname,
		},
		JobName:                 job.JobName,
		JobType:                 job.JobType,
		ClientInfo:              util.DecodeClientInfo(job.ClientInfo),
		WaitingToleranceSeconds: job.WaitingToleranceSeconds,
		Queue:                   job.Account.Nickname,
		Status:                  job.Status,
		PodGroupPhase:           job.PodGroupPhase,
		Resources:               job.Resources.Data(),
		ProfileData:             profileData,
		ScheduleData:            scheduleData,
		Events:                  events,
		TerminatedStates:        terminatedStates,
		CreationTimestamp:       metav1.NewTime(job.CreationTimestamp),
		RunningTimestamp:        metav1.NewTime(job.RunningTimestamp),
		CompletedTimestamp:      metav1.NewTime(job.CompletedTimestamp),
		Locked:                  job.LockedTimestamp.After(utils.GetLocalTime()),
		PermanentLocked:         utils.IsPermanentTime(job.LockedTimestamp),
		LockedTimestamp:         metav1.NewTime(job.LockedTimestamp),
	}
	if showBilling {
		total := service.ToDisplayPoints(job.BilledPointsTotal)
		jobDetail.BilledPointsTotal = &total
	}

	resputil.Success(c, jobDetail)
}

func (mgr *VolcanojobMgr) GetJobBillingDetail(c *gin.Context) {
	if mgr.billingService == nil || !mgr.billingService.IsUserFacingEnabled(c.Request.Context()) {
		resputil.Success(c, JobBillingResp{})
		return
	}
	var req JobActionReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	token := util.GetToken(c)
	job, err := getJob(c.Request.Context(), req.JobName, &token)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	resputil.Success(c, JobBillingResp{
		JobName:           job.JobName,
		Name:              job.Name,
		BilledPointsTotal: service.ToDisplayPoints(job.BilledPointsTotal),
	})
}

// GetJobPods godoc
//
//	@Summary		获取任务的Pod列表
//	@Description	获取任务的Pod列表
//	@Tags			VolcanoJob
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		string					true	"Job Name"
//	@Success		200		{object}	resputil.Response[any]	"Pod列表"
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/vcjobs/{name}/pods [get]
func (mgr *VolcanojobMgr) GetJobPods(c *gin.Context) {
	var req JobActionReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	token := util.GetToken(c)

	// find from db
	job, err := getJob(c.Request.Context(), req.JobName, &token)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	// every pod has label crater.raids.io/base-url: tf-liyilong-1314c
	// get pods with label selector
	vcjob := job.Attributes.Data()
	var podList = &v1.PodList{}
	if value, ok := vcjob.Labels[crclient.LabelKeyBaseURL]; !ok {
		resputil.Error(c, "label not found", resputil.NotSpecified)
		return
	} else {
		labels := client.MatchingLabels{crclient.LabelKeyBaseURL: value}
		err = mgr.client.List(c, podList, client.InNamespace(vcjob.Namespace), labels)
		if err != nil {
			resputil.Error(c, err.Error(), resputil.NotSpecified)
			return
		}
	}

	PodDetails := []PodDetail{}
	for i := range podList.Items {
		pod := &podList.Items[i]

		// resource
		resources := utils.CalculateRequsetsByContainers(pod.Spec.Containers)

		portStr := ""
		for _, port := range pod.Spec.Containers[0].Ports {
			portStr += fmt.Sprintf("%s:%d,", port.Name, port.ContainerPort)
		}
		if portStr != "" {
			portStr = portStr[:len(portStr)-1]
		}
		podDetail := PodDetail{
			Name:      pod.Name,
			Namespace: pod.Namespace,
			NodeName:  ptr.To(pod.Spec.NodeName),
			IP:        pod.Status.PodIP,
			Port:      portStr,
			Resource:  resources,
			Phase:     pod.Status.Phase,
		}
		PodDetails = append(PodDetails, podDetail)
	}

	resputil.Success(c, PodDetails)
}

// GetJobYaml godoc
//
//	@Summary		获取vcjob Yaml详情
//	@Description	调用k8s get crd
//	@Tags			vcjob-jupyter
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		string					true	"Job Name"
//	@Success		200		{object}	resputil.Response[any]	"任务yaml"
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/vcjobs/{name}/yaml [get]
func (mgr *VolcanojobMgr) GetJobYaml(c *gin.Context) {
	var req JobActionReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	token := util.GetToken(c)
	// find from db
	job, err := getJob(c.Request.Context(), req.JobName, &token)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}
	vcjob := job.Attributes.Data()

	// prune useless field
	vcjob.ManagedFields = nil

	// utilize json omitempty tag to further prune
	jsonData, err := json.Marshal(vcjob)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	var prunedJob map[string]any
	err = json.Unmarshal(jsonData, &prunedJob)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	// remove status field
	delete(prunedJob, "status")

	JobYaml, err := marshalYAMLWithIndent(prunedJob, 2)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}
	resputil.Success(c, string(JobYaml))
}

// GetJobTemplate godoc
//
//	@Summary		获取任务的 template
//	@Description	获取任务的 template
//	@Tags			VolcanoJob
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		string					true	"Job Name"
//	@Success		200		{object}	resputil.Response[any]	"Success"
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/vcjobs/{name}/template [get]
func (mgr *VolcanojobMgr) GetJobTemplate(c *gin.Context) {
	var req JobActionReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}
	token := util.GetToken(c)
	job, err := getJob(c.Request.Context(), req.JobName, &token)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}
	resputil.Success(c, job.Template)
}

// GetJobEvents godoc
//
//	@Summary		获取任务的事件
//	@Description	获取任务的事件
//	@Tags			VolcanoJob
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		string					true	"Job Name"
//	@Success		200		{object}	resputil.Response[any]	"Success"
//	@Failure		400		{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500		{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/vcjobs/{name}/event [get]
func (mgr *VolcanojobMgr) GetJobEvents(c *gin.Context) {
	var req JobActionReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	token := util.GetToken(c)
	// find from db
	job, err := getJob(c.Request.Context(), req.JobName, &token)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}
	vcjob := job.Attributes.Data()
	storedEvents := getStoredJobEvents(job)
	fallbackToStoredEvents := func(err error) {
		if len(storedEvents) > 0 {
			resputil.Success(c, storedEvents)
			return
		}
		resputil.HandleError(c, err)
	}

	if vcjob == nil {
		fallbackToStoredEvents(bizerr.Internal.K8sServiceError.New("job specification is unavailable"))
		return
	}
	evidence := jobevents.Collect(c, mgr.kubeClient, vcjob, 0)
	if len(evidence.Errors) > 0 {
		fallbackToStoredEvents(bizerr.Internal.K8sServiceError.Wrap(evidence.Errors[0], "failed to read job events"))
		return
	}
	events := evidence.JobEvents
	if len(evidence.PodEvents) > 0 {
		events = evidence.PodEvents
	}

	if len(events) == 0 && len(storedEvents) > 0 {
		resputil.Success(c, storedEvents)
		return
	}
	resputil.Success(c, events)
}

func getStoredJobEvents(job *model.Job) []v1.Event {
	if job.Events == nil {
		return nil
	}
	return job.Events.Data()
}

// ToggleAlertState godoc
//
//	@Summary		set AlertEnabled of the job to the opposite value
//	@Description	set AlertEnabled of the job to the opposite value
//	@Tags			VolcanoJob
//	@Accept			json
//	@Produce		json
//	@Success		200	{object}	resputil.Response[any]	"Success"
//	@Failure		400	{object}	resputil.Response[any]	"Request parameter error"
//	@Failure		500	{object}	resputil.Response[any]	"Other errors"
//	@Router			/v1/vcjobs/{name}/alert [put]
func (mgr *VolcanojobMgr) ToggleAlertState(c *gin.Context) {
	var req JobActionReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	token := util.GetToken(c)
	job, err := getJob(c.Request.Context(), req.JobName, &token)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	if !config.GetConfig().UserFieldEnabled("email") {
		resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("Email is disabled"))
		return
	}
	preStatus := job.AlertEnabled
	j := query.Job
	if _, err := j.WithContext(c).Where(j.JobName.Eq(req.JobName)).Update(j.AlertEnabled, !preStatus); err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}
	message := fmt.Sprintf("Set %s AlertEnabled to %t", req.JobName, !preStatus)
	resputil.Success(c, message)
}
