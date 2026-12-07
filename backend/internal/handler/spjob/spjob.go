package spjob

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/gin-gonic/gin"
	"gopkg.in/yaml.v2"
	corev1 "k8s.io/api/core/v1"
	v1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/rest"
	"k8s.io/klog/v2"
	"k8s.io/utils/ptr"
	batch "volcano.sh/apis/pkg/apis/batch/v1alpha1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/handler"
	"github.com/raids-lab/crater/internal/handler/vcjob"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
	vcjobservice "github.com/raids-lab/crater/internal/service/vcjob"
	"github.com/raids-lab/crater/internal/util"
	recommenddljobapi "github.com/raids-lab/crater/pkg/apis/recommenddljob/v1"
	"github.com/raids-lab/crater/pkg/config"
	"github.com/raids-lab/crater/pkg/crclient"
	utils "github.com/raids-lab/crater/pkg/util"
	craterUtils "github.com/raids-lab/crater/pkg/utils"
)

//nolint:gochecknoinits // This is the standard way to register a gin handler.
func init() {
	if config.GetConfig().SchedulerPlugins.SEACS.Enable {
		handler.Registers = append(handler.Registers, NewSparseJobMgr)
	}
}

const (
	AnnotationKeyTaskName = "crater.raids.io/task-name"
)

var dlNamespace = config.GetConfig().Namespaces.Job
var jobStatusMap = map[corev1.PodPhase]batch.JobPhase{
	corev1.PodFailed:    batch.Failed,
	corev1.PodSucceeded: batch.Completed,
	corev1.PodRunning:   batch.Running,
	corev1.PodPending:   batch.Pending,
	corev1.PodUnknown:   batch.Pending,
}

type SparseJobMgr struct {
	name       string
	jobclient  *crclient.RecommendDLJobController
	kubeClient kubernetes.Interface
	kubeConfig *rest.Config
	banService *service.UserBanService
}

func NewSparseJobMgr(conf *handler.RegisterConfig) handler.Manager {
	return &SparseJobMgr{
		name:       "spjobs",
		jobclient:  &crclient.RecommendDLJobController{Client: conf.Client},
		kubeClient: conf.KubeClient,
		kubeConfig: conf.KubeConfig,
		banService: conf.UserBanService,
	}
}

func (mgr *SparseJobMgr) GetName() string { return mgr.name }

func (mgr *SparseJobMgr) RegisterPublic(_ *gin.RouterGroup) {}

func (mgr *SparseJobMgr) RegisterProtected(g *gin.RouterGroup) {
	g.GET("", mgr.List)
	g.GET("all", mgr.List)
	g.DELETE(":name", mgr.Delete)

	g.GET(":name/detail", mgr.GetByName)
	g.GET(":name/yaml", mgr.GetYaml)
	g.GET(":name/pods", mgr.GetJobPods)
	g.GET(":name/events", mgr.GetJobEvents) // 添加获取事件的路由

	g.POST("training", mgr.Create)

	g.POST("/analyze", mgr.AnalyzeResourceUsage)
}

func (mgr *SparseJobMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.GET("", mgr.List)
	g.GET(":name/detail", mgr.GetByName)
}

func (mgr *SparseJobMgr) rolePermit(token *util.JWTMessage, reqName string) bool {
	// TODO: 适配新的 Queue 机制，这先改成不报错的形式了
	if token.RolePlatform == model.RoleAdmin {
		return true
	}
	if token.Username != reqName {
		return false
	}
	return true
}

func clientInfoFromAnnotations(annotations map[string]string) *util.ClientInfo {
	return util.DecodeClientInfo([]byte(vcjobservice.ResolveClientInfo(annotations)))
}

func sparseJobPhase(phase recommenddljobapi.TrainingJobStatus) batch.JobPhase {
	switch phase {
	case recommenddljobapi.TrainingJobRunning:
		return batch.Running
	case recommenddljobapi.TrainingJobFinished:
		return batch.Completed
	case recommenddljobapi.TrainingJobFailed:
		return batch.Failed
	default:
		return batch.Pending
	}
}

func sparseJobResources(job *recommenddljobapi.RecommendDLJob) corev1.ResourceList {
	if job == nil || len(job.Spec.Template.Spec.Containers) == 0 {
		return nil
	}
	resources := job.Spec.Template.Spec.Containers[0].Resources
	if len(resources.Limits) > 0 {
		return resources.Limits
	}
	return resources.Requests
}

func buildSparseJobResp(
	job *recommenddljobapi.RecommendDLJob,
	pod *corev1.Pod,
	user *model.User,
	queue string,
) vcjob.JobResp {
	status := sparseJobPhase(job.Status.Phase)
	runningTimestamp := v1.Time{}
	completedTimestamp := v1.Time{}
	resources := sparseJobResources(job)
	nodes := []string{}
	if pod != nil {
		status = jobStatusMap[pod.Status.Phase]
		if len(pod.Spec.Containers) > 0 {
			resources = pod.Spec.Containers[0].Resources.Limits
		}
		if pod.Spec.NodeName != "" {
			nodes = []string{pod.Spec.NodeName}
		}
		for _, condition := range pod.Status.Conditions {
			if condition.Type == corev1.PodReady {
				runningTimestamp = condition.LastTransitionTime
			}
		}
		if (pod.Status.Phase == corev1.PodSucceeded || pod.Status.Phase == corev1.PodFailed) &&
			len(pod.Status.Conditions) > 0 {
			completedTimestamp = pod.Status.Conditions[len(pod.Status.Conditions)-1].LastTransitionTime
		}
	}

	name := job.Annotations[AnnotationKeyTaskName]
	if name == "" {
		name = job.Name
	}
	userInfo := model.UserInfo{}
	if user != nil {
		userInfo = model.UserInfo{Nickname: user.Nickname, Username: user.Name}
	}
	return vcjob.JobResp{
		Name:               name,
		JobName:            job.Name,
		Owner:              job.Spec.Username,
		UserInfo:           userInfo,
		JobType:            "training",
		ClientInfo:         clientInfoFromAnnotations(job.Annotations),
		Queue:              queue,
		Status:             string(status),
		CreationTimestamp:  job.CreationTimestamp,
		RunningTimestamp:   runningTimestamp,
		CompletedTimestamp: completedTimestamp,
		Nodes:              nodes,
		Resources:          resources,
	}
}

func (mgr *SparseJobMgr) getPods(ctx context.Context, name string) ([]*corev1.Pod, error) {
	return mgr.jobclient.GetRecommendDLJobPodList(ctx, name, dlNamespace)
}

type (
	CreateRecommendDLJobReq struct {
		vcjob.CreateCustomReq
		RunningType         recommenddljobapi.RunningType `json:"runningType"`
		Macs                int64                         `json:"macs"`
		Params              int64                         `json:"params"`
		BatchSize           int                           `json:"batchSize"`
		EmbeddingSizeTotal  int64                         `json:"embeddingSizeTotal"`
		EmbeddingDimTotal   int                           `json:"embeddingDimTotal"`
		EmbeddingTableCount int                           `json:"embeddingTableCount"`
		VocabularySize      []int                         `json:"vocabularySize"`
		EmbeddingDim        []int                         `json:"embeddingDim"`
		Replicas            int32                         `json:"replicas"`
		InputTensor         []int                         `json:"inputTensor"`
	}
)

// Create godoc
//
// @Summary Create a SEACS job
// @Description SYS_ADMIN is disabled by default. sysAdminEnabled requires current administrator authorization.
// @Tags SparseJob
// @Accept json
// @Produce json
// @Security Bearer
// @Param job body CreateRecommendDLJobReq true "Job creation request"
// @Success 200 {object} resputil.Response[any] "Success"
// @Failure 400 {object} resputil.Response[any] "Invalid request"
// @Failure 403 {object} resputil.Response[any] "SYS_ADMIN is not authorized"
// @Failure 500 {object} resputil.Response[any] "Service error"
// @Router /v1/spjobs/training [post]
func (mgr *SparseJobMgr) Create(c *gin.Context) {
	req := &CreateRecommendDLJobReq{}
	if err := c.ShouldBindJSON(req); err != nil {
		resputil.Error(c, fmt.Sprintf("bind request body failed, err:%v", err), resputil.NotSpecified)
		return
	}

	token := util.GetToken(c)
	if !handler.RequireUserBanCapability(c, mgr.banService, service.UserBanCapabilityJobSubmission) {
		return
	}

	if err := util.CheckStorageQuota(token.Username, req.VolumeMounts, mgr.kubeClient, mgr.kubeConfig); err != nil {
		resputil.HandleError(c, err)
		return
	}

	volumes, volumeMounts, err := vcjob.GenerateVolumeMounts(c, req.VolumeMounts, token)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}

	// Generate job name with type prefix (RFC 1035 compliant)
	jobName := craterUtils.GenerateJobName("sp", token.Username)

	annotations := map[string]string{
		AnnotationKeyTaskName: req.Name,
	}
	vcjobservice.ApplyClientInfoAnnotations(
		annotations,
		util.ParseClientInfo(c.Request.UserAgent()),
	)

	imagePullSecrets := []corev1.LocalObjectReference{}
	if config.GetConfig().Secrets.ImagePullSecretName != "" {
		imagePullSecrets = append(imagePullSecrets, corev1.LocalObjectReference{
			Name: config.GetConfig().Secrets.ImagePullSecretName,
		})
	}

	job := &recommenddljobapi.RecommendDLJob{
		ObjectMeta: v1.ObjectMeta{
			Name:        jobName,
			Namespace:   dlNamespace,
			Annotations: annotations,
		},
		Spec: recommenddljobapi.RecommendDLJobSpec{
			Replicas:    req.Replicas,
			RunningType: req.RunningType,
			Template: corev1.PodTemplateSpec{
				Spec: corev1.PodSpec{
					Volumes:          volumes,
					ImagePullSecrets: imagePullSecrets,
					Containers: []corev1.Container{
						{
							Name:  "sparse-recdl",
							Image: req.Image.ImageLink,
							Resources: corev1.ResourceRequirements{
								Limits: req.Resource,
							},
							WorkingDir: req.WorkingDir,

							Env:          req.Envs,
							VolumeMounts: volumeMounts,
						},
					},
					EnableServiceLinks: ptr.To(false),
				},
			},
			Username:            token.Username,
			Macs:                req.Macs,
			Params:              req.Params,
			BatchSize:           req.BatchSize,
			VocabularySize:      req.VocabularySize,
			EmbeddingDim:        req.EmbeddingDim,
			EmbeddingSizeTotal:  req.EmbeddingSizeTotal,
			EmbeddingDimTotal:   req.EmbeddingDimTotal,
			EmbeddingTableCount: req.EmbeddingTableCount,
			InputTensor:         req.InputTensor,
		},
	}
	if err := service.ApplyUserJobCapabilities(c.Request.Context(), token.UserID, req.SysAdminEnabled, &job.Spec.Template.Spec); err != nil {
		resputil.HandleError(c, err)
		return
	}
	if req.Command != nil {
		job.Spec.Template.Spec.Containers[0].Command = []string{"sh", "-c", *req.Command}
	}

	if err := mgr.jobclient.CreateRecommendDLJob(c, job); err != nil {
		resputil.Error(c, fmt.Sprintf("create recommenddljob failed, err:%v", err), resputil.NotSpecified)
		return
	}

	resputil.Success(c, job.Name)
}

func (mgr *SparseJobMgr) List(c *gin.Context) {
	token := util.GetToken(c)

	jobList, err := mgr.jobclient.ListRecommendDLJob(c, dlNamespace)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("list recommenddljob failed, err:%v", err), resputil.NotSpecified)
		return
	}
	var jobs []vcjob.JobResp
	for _, spjob := range jobList {
		if !mgr.rolePermit(&token, spjob.Spec.Username) {
			continue
		}
		pods, podErr := mgr.getPods(c, spjob.Name)
		if podErr != nil {
			klog.Infof("get pods for spjob %q failed, using job status: %v", spjob.Name, podErr)
		}
		var pod *corev1.Pod
		if len(pods) > 0 {
			pod = pods[0]
		}

		u := query.User
		user, err := u.WithContext(c).Where(u.Name.Eq(spjob.Spec.Username)).First()
		if err != nil {
			resputil.Error(c, fmt.Sprintf("get user failed, err:%v", err), resputil.NotSpecified)
			return
		}

		jobs = append(jobs, buildSparseJobResp(spjob, pod, user, token.AccountName))
	}

	sort.Slice(jobs, func(i, j int) bool {
		return jobs[i].CreationTimestamp.After(jobs[j].CreationTimestamp.Time)
	})

	resputil.Success(c, jobs)
}

type (
	GetRecommendDLJobReq struct {
		Name string `uri:"name" binding:"required"`
	}

	PodDetail struct {
		Name      string              `json:"name"`
		Namespace string              `json:"namespace"`
		NodeName  *string             `json:"nodename"`
		IP        string              `json:"ip"`
		Port      string              `json:"port"`
		Resource  corev1.ResourceList `json:"resource"`
		Phase     corev1.PodPhase     `json:"phase"`
	}
)

func (mgr *SparseJobMgr) GetByName(c *gin.Context) {
	token := util.GetToken(c)
	req := &GetRecommendDLJobReq{}
	if err := c.ShouldBindUri(req); err != nil {
		resputil.Error(c, fmt.Sprintf("bind request query failed, err:%v", err), resputil.NotSpecified)
		return
	}
	job, err := mgr.jobclient.GetRecommendDLJob(c, req.Name, dlNamespace)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("get recommenddljob failed, err:%v", err), resputil.NotSpecified)
		return
	}
	if !mgr.rolePermit(&token, job.Spec.Username) {
		resputil.HandleError(c, bizerr.Forbidden.PermissionDenied.New(
			"you do not have permission to view this job",
		))
		return
	}

	pods, podErr := mgr.getPods(c, job.Name)
	if podErr != nil {
		klog.Infof("get pods for spjob %q failed, using job status: %v", job.Name, podErr)
	}
	var pod *corev1.Pod
	if len(pods) > 0 {
		pod = pods[0]
	}

	u := query.User
	user, err := u.WithContext(c).Where(u.Name.Eq(job.Spec.Username)).First()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("get user failed, err:%v", err), resputil.NotSpecified)
		return
	}

	base := buildSparseJobResp(job, pod, user, token.AccountName)
	ret := vcjob.JobDetailResp{
		Name:               base.Name,
		JobName:            base.JobName,
		Username:           base.Owner,
		UserInfo:           base.UserInfo,
		Namespace:          dlNamespace,
		ClientInfo:         base.ClientInfo,
		Queue:              base.Queue,
		Resources:          base.Resources,
		Status:             batch.JobPhase(base.Status),
		CreationTimestamp:  base.CreationTimestamp,
		RunningTimestamp:   base.RunningTimestamp,
		CompletedTimestamp: base.CompletedTimestamp,
	}

	resputil.Success(c, ret)
}

type GetRecommendDLJobPodListReq struct {
	Name string `form:"name" binding:"required"`
}

func (mgr *SparseJobMgr) GetPodsByName(c *gin.Context, name string) []*corev1.Pod {
	var err error
	var podList []*corev1.Pod
	if podList, err = mgr.jobclient.GetRecommendDLJobPodList(c, name, dlNamespace); err != nil {
		resputil.Error(c, fmt.Sprintf("get recommenddljob pods failed, err:%v", err), resputil.NotSpecified)
		return nil
	}
	return podList
}

func (mgr *SparseJobMgr) GetJobPods(c *gin.Context) {
	req := &GetRecommendDLJobReq{}
	if err := c.ShouldBindUri(req); err != nil {
		resputil.Error(c, fmt.Sprintf("bind request query failed, err:%v", err), resputil.NotSpecified)
		return
	}
	var job *recommenddljobapi.RecommendDLJob
	var err error
	if job, err = mgr.jobclient.GetRecommendDLJob(c, req.Name, dlNamespace); err != nil {
		resputil.Error(c, fmt.Sprintf("get recommenddljob failed, err:%v", err), resputil.NotSpecified)
		return
	}

	var pods []*corev1.Pod
	PodDetails := []PodDetail{}

	if pods = mgr.GetPodsByName(c, job.Name); pods == nil {
		resputil.Error(c, "get recommenddljob failed, err: nil pods", resputil.NotSpecified)
		return
	}

	for _, pod := range pods {
		// assume one pod running one container

		resources := craterUtils.CalculateRequsetsByContainers(pod.Spec.Containers)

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

func (mgr *SparseJobMgr) GetYaml(c *gin.Context) {
	var req GetRecommendDLJobReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, err.Error())
		return
	}

	var job *recommenddljobapi.RecommendDLJob
	var err error
	if job, err = mgr.jobclient.GetRecommendDLJob(c, req.Name, dlNamespace); err != nil {
		resputil.Error(c, fmt.Sprintf("get recommenddljob failed, err:%v", err), resputil.NotSpecified)
		return
	}

	// prune useless field
	job.ManagedFields = nil

	// utilize json omitempty tag to further prune
	jsonData, err := json.Marshal(job)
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

	JobYaml, err := yaml.Marshal(prunedJob)
	if err != nil {
		resputil.Error(c, err.Error(), resputil.NotSpecified)
		return
	}
	resputil.Success(c, string(JobYaml))
}

type DeleteRecommendDLJobReq struct {
	Name string `uri:"name" binding:"required"`
}

func (mgr *SparseJobMgr) Delete(c *gin.Context) {
	req := &DeleteRecommendDLJobReq{}
	if err := c.ShouldBindUri(req); err != nil {
		resputil.Error(c, fmt.Sprintf("bind request body failed, err:%v", err), resputil.NotSpecified)
		return
	}
	var err error
	if _, err = mgr.jobclient.GetRecommendDLJob(c, req.Name, dlNamespace); err != nil {
		resputil.Error(c, fmt.Sprintf("delete recommenddljob failed, err:%v", err), resputil.NotSpecified)
		return
	}

	if err := mgr.jobclient.DeleteRecommendDLJob(c, req.Name, dlNamespace); err != nil {
		resputil.Error(c, fmt.Sprintf("delete recommenddljob failed, err:%v", err), resputil.NotSpecified)
		return
	}
	resputil.Success(c, nil)
}

type (
	AnalyzeRecommendDLJobReq struct {
		Replicas            int32                  `json:"replicas"`
		RunningType         string                 `json:"runningType"`
		DataSets            []string               `json:"datasets"`
		RelationShips       []string               `json:"relationShips"`
		Template            corev1.PodTemplateSpec `json:"template"`
		Username            string                 `json:"username"`
		Macs                int64                  `json:"macs"`
		Params              int64                  `json:"params"`
		BatchSize           int                    `json:"batchSize"`
		EmbeddingSizeTotal  int64                  `json:"embeddingSizeTotal"`
		EmbeddingDimTotal   int                    `json:"embeddingDimTotal"`
		EmbeddingTableCount int                    `json:"embeddingTableCount"`
		VocabularySize      []int                  `json:"vocabularySize"`
		EmbeddingDim        []int                  `json:"embeddingDim"`
		InputTensor         []int                  `json:"inputTensor"`
	}
	ResourceAnalyzeResult struct {
		GPUUtilAvg     float32 `json:"gpuUtilAvg"`
		GPUMemoryMax   float32 `json:"gpuMemoryMaxGB"`
		SMActiveAvg    float32 `json:"smActiveAvg"`
		SMOccupancyAvg float32 `json:"smOccupancyAvg"`
		FP32ActiveAvg  float32 `json:"fp32ActiveAvg"`
		DramActiveAvg  float32 `json:"dramActiveAvg"`
	}
	ResourceAnalyzeResponse    map[string]ResourceAnalyzeResult
	ResourceAnalyzeWebhookData struct {
		GPUUtilAvg     float32 `json:"gpu_util_avg"`
		GPUMemoryMax   float32 `json:"mem_usage"`
		SMActiveAvg    float32 `json:"sm_active_avg,omitempty"`
		SMOccupancyAvg float32 `json:"sm_occupied_avg,omitempty"`
		FP32ActiveAvg  float32 `json:"fp32_active_avg,omitempty"`
		DramActiveAvg  float32 `json:"dram_active_avg,omitempty"`
	}
	ResourceAnalyzeWebhookResponse struct {
		Code int                                   `json:"code"`
		Data map[string]ResourceAnalyzeWebhookData `json:"data"`
		Msg  string                                `json:"msg"`
	}
)

func (mgr *SparseJobMgr) AnalyzeResourceUsage(c *gin.Context) {
	req := &AnalyzeRecommendDLJobReq{}
	if err := c.ShouldBindJSON(req); err != nil {
		resputil.Error(c, fmt.Sprintf("bind request body failed, err:%v", err), resputil.NotSpecified)
		return
	}
	if len(req.VocabularySize) != 0 {
		req.EmbeddingSizeTotal = 0
		for _, size := range req.VocabularySize {
			req.EmbeddingSizeTotal += int64(size)
		}
		req.EmbeddingTableCount = len(req.VocabularySize)
	}
	if len(req.EmbeddingDim) != 0 {
		req.EmbeddingDimTotal = 0
		for _, dim := range req.EmbeddingDim {
			req.EmbeddingDimTotal += dim
		}
	}
	if len(req.RelationShips) != 0 {
		req.EmbeddingSizeTotal = 0
		req.EmbeddingDimTotal = 0
		req.EmbeddingTableCount = 0
	}
	analyzeResp := &ResourceAnalyzeWebhookResponse{}
	if err := utils.PostJSON(c, config.GetConfig().SchedulerPlugins.SEACS.PredictionServiceAddress, "/api/v1/task/analyze/end2end",
		map[string]any{
			"embedding_table_count": req.EmbeddingTableCount,
			"embedding_dim_total":   req.EmbeddingDimTotal,
			"embedding_size_total":  req.EmbeddingSizeTotal / 1e4,
			"batch_size":            req.BatchSize,
			"params":                req.Params / 1e3,
			"macs":                  req.Macs / 1e6,
		}, nil, analyzeResp); err != nil {
		resputil.Error(c, fmt.Sprintf("request resource analyze failed, err:%v", err), resputil.NotSpecified)
		return
	}
	p100Mem := analyzeResp.Data["V100"].GPUMemoryMax
	//nolint:mnd // TODO: refactor
	if p100Mem > 16 {
		p100Mem = 16.01
	}
	resputil.Success(c, ResourceAnalyzeResponse{
		"p100": ResourceAnalyzeResult{
			GPUUtilAvg:   analyzeResp.Data["P100"].GPUUtilAvg,
			GPUMemoryMax: p100Mem,
		},
		"v100": ResourceAnalyzeResult{
			GPUUtilAvg:     analyzeResp.Data["V100"].GPUUtilAvg,
			GPUMemoryMax:   analyzeResp.Data["V100"].GPUMemoryMax,
			SMActiveAvg:    analyzeResp.Data["V100"].SMActiveAvg,
			SMOccupancyAvg: analyzeResp.Data["V100"].SMOccupancyAvg,
			DramActiveAvg:  analyzeResp.Data["V100"].DramActiveAvg,
			FP32ActiveAvg:  analyzeResp.Data["V100"].FP32ActiveAvg,
		},
	})
}

// GetJobEvents godoc
//
//	@Summary		获取稀疏推荐作业的事件
//	@Description	获取稀疏推荐作业关联的事件信息
//	@Tags			SpJob
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			name	path		string					true	"Job Name"
//	@Success		200		{object}	resputil.Response[any]	"事件列表"
//	@Failure		400		{object}	resputil.Response[any]	"请求参数错误"
//	@Failure		500		{object}	resputil.Response[any]	"其他错误"
//	@Router			/v1/spjobs/{name}/events [get]
func (mgr *SparseJobMgr) GetJobEvents(c *gin.Context) {
	req := &GetRecommendDLJobReq{}
	if err := c.ShouldBindUri(req); err != nil {
		resputil.Error(c, fmt.Sprintf("bind request query failed, err:%v", err), resputil.NotSpecified)
		return
	}

	var job *recommenddljobapi.RecommendDLJob
	var err error
	if job, err = mgr.jobclient.GetRecommendDLJob(c, req.Name, dlNamespace); err != nil {
		resputil.Error(c, fmt.Sprintf("get recommenddljob failed, err:%v", err), resputil.NotSpecified)
		return
	}

	jobName := job.Name
	namespace := job.Namespace

	if jobName == "" {
		// 作业还在排队中，模拟一个事件，说明作业正在排队
		event := &corev1.Event{
			ObjectMeta: v1.ObjectMeta{
				Name:      req.Name,
				Namespace: namespace,
			},
			Reason:        "Queueing",
			Type:          "Warning",
			LastTimestamp: v1.Time{Time: job.CreationTimestamp.Time},
			Message:       fmt.Sprintf("Job %s is queueing", req.Name),
		}
		resputil.Success(c, []corev1.Event{*event})
		return
	}

	// 获取任务相关事件
	kubeClient := mgr.kubeClient
	jobEvents, err := kubeClient.CoreV1().Events(namespace).List(c, v1.ListOptions{
		FieldSelector: fmt.Sprintf("involvedObject.name=%s", jobName),
		TypeMeta:      v1.TypeMeta{Kind: "RecommendDLJob", APIVersion: "kube-gpu-sparse.kube-gpu-sparse.io/v1"},
	})
	if err != nil {
		resputil.Error(c, fmt.Sprintf("list events failed, err:%v", err), resputil.NotSpecified)
		return
	}
	events := jobEvents.Items

	// 获取Pod相关事件
	pods := mgr.GetPodsByName(c, jobName)
	if len(pods) > 0 {
		for _, pod := range pods {
			podEvents, err := kubeClient.CoreV1().Events(namespace).List(c, v1.ListOptions{
				FieldSelector: fmt.Sprintf("involvedObject.name=%s", pod.Name),
				TypeMeta:      v1.TypeMeta{Kind: "Pod"},
			})
			if err != nil {
				continue
			}
			// 如果存在Pod事件，则不返回Job事件
			if len(podEvents.Items) > 0 && len(events) > 0 {
				events = []corev1.Event{}
			}
			events = append(events, podEvents.Items...)
		}
	}

	// 按时间排序
	sort.Slice(events, func(i, j int) bool {
		return events[i].LastTimestamp.After(events[j].LastTimestamp.Time)
	})

	resputil.Success(c, events)
}
