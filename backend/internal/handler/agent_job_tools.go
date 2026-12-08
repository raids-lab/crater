package handler

import (
	"encoding/json"
	"errors"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/internal/service/jobtemplate"
	"github.com/raids-lab/crater/pkg/config"
)

func (mgr *AgentMgr) registerJobReadTools(g *gin.RouterGroup) {
	g.GET("/jobs/:name/detail", agentQuery(mgr, mgr.agentJobDetail))
	g.GET("/jobs/:name/pods", agentQuery(mgr, mgr.agentJobPods))
	g.GET("/job-by-pod", agentQuery(mgr, mgr.agentJobByPod))
	g.GET("/job-templates", agentQuery(mgr, agentListJobTemplates))
	g.GET("/job-templates/:id", agentQuery(mgr, agentJobTemplate))
	g.GET("/job-admission", agentQuery(mgr, mgr.agentJobAdmission))
	g.GET("/job-cost", agentQuery(mgr, mgr.agentJobCost))
}

func (mgr *AgentMgr) agentJobDetail(c *gin.Context, claims *service.AgentContextClaims, _ struct{}) (any, error) {
	return mgr.diagnostics.GetJobDetail(c.Request.Context(), claims, c.Param("name"))
}

type agentPodLookupOptions struct {
	PodName string `form:"podName" binding:"required,max=253"`
}

func (mgr *AgentMgr) agentJobByPod(c *gin.Context, claims *service.AgentContextClaims, options agentPodLookupOptions) (any, error) {
	if !agentResourceName(options.PodName) {
		return nil, bizerr.BadRequest.ParameterError.New("invalid Pod name")
	}
	return mgr.diagnostics.FindJobByPod(c.Request.Context(), claims, config.GetConfig().Namespaces.Job, options.PodName)
}

type agentPodListOptions struct {
	Pod   string      `form:"pod" binding:"max=253"`
	Phase v1.PodPhase `form:"phase" binding:"omitempty,oneof=Pending Running Succeeded Failed Unknown"`
}

func (mgr *AgentMgr) agentJobPods(c *gin.Context, claims *service.AgentContextClaims, options agentPodListOptions) (any, error) {
	if options.Pod != "" && !agentResourceName(options.Pod) {
		return nil, bizerr.BadRequest.ParameterError.New("invalid Pod name")
	}
	return mgr.diagnostics.ListJobPods(c.Request.Context(), claims, c.Param("name"), options.Pod, options.Phase)
}

type agentTemplateItem struct {
	ID        uint      `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	Mine      bool      `json:"mine"`
}

func agentListJobTemplates(c *gin.Context, claims *service.AgentContextClaims, page agentCatalogPage) (any, error) {
	rows, total, err := jobtemplate.List(c.Request.Context(), jobtemplate.ListOptions{
		Offset: (page.Page - 1) * page.PageSize, Limit: page.PageSize, Search: page.Search, UserID: claims.UserID,
	})
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read job templates failed")
	}
	items := make([]agentTemplateItem, 0, len(rows))
	for _, row := range rows {
		items = append(items, agentTemplateSummary(claims, row))
	}
	return agentCatalogResult(page, "Crater published job templates", items, int64(page.Page*page.PageSize) < total), nil
}

func agentTemplateSummary(claims *service.AgentContextClaims, row *model.Jobtemplate) agentTemplateItem {
	return agentTemplateItem{ID: row.ID, Name: row.Name, CreatedAt: row.CreatedAt, Mine: row.UserID == claims.UserID}
}

type agentTemplateTask struct {
	Replicas *int                  `json:"replicas,omitempty"`
	Resource agentTemplateResource `json:"resource"`
	Image    struct {
		ImageLink string `json:"imageLink"`
	} `json:"image"`
}

type agentTemplateResource struct {
	CPU    *float64 `json:"cpu,omitempty"`
	Memory *float64 `json:"memory,omitempty"`
	GPU    *struct {
		Count int    `json:"count"`
		Model string `json:"model,omitempty"`
	} `json:"gpu,omitempty"`
}

func agentJobTemplate(c *gin.Context, claims *service.AgentContextClaims, _ struct{}) (any, error) {
	id, err := agentPathID(c)
	if err != nil {
		return nil, err
	}
	j := query.Jobtemplate
	row, err := j.WithContext(c.Request.Context()).Where(j.ID.Eq(id)).First()
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, bizerr.NotFound.DataBaseNotFound.New("job template not found")
	}
	if err != nil {
		return nil, bizerr.Internal.DatabaseError.Wrap(err, "read job template failed")
	}
	var document struct {
		Type string `json:"type"`
		Data struct {
			Task   *agentTemplateTask  `json:"task"`
			Tasks  []agentTemplateTask `json:"tasks"`
			Master *agentTemplateTask  `json:"master"`
			Worker *agentTemplateTask  `json:"worker"`
			PS     *agentTemplateTask  `json:"ps"`
		} `json:"data"`
	}
	result := gin.H{"template": agentTemplateSummary(claims, row), "configurationStatus": "unknown"}
	const maxTemplateSize, maxTasks = 256 * 1024, 12
	if len(row.Template) <= maxTemplateSize && json.Unmarshal([]byte(row.Template), &document) == nil && document.Type != "" {
		tasks := make(map[string][]agentTemplateTask)
		for role, task := range map[string]*agentTemplateTask{
			"task": document.Data.Task, "master": document.Data.Master, "worker": document.Data.Worker, "ps": document.Data.PS,
		} {
			if task != nil {
				tasks[role] = []agentTemplateTask{*task}
			}
		}
		if len(document.Data.Tasks) > 0 {
			tasks["tasks"] = document.Data.Tasks[:min(len(document.Data.Tasks), maxTasks)]
			result["truncated"] = len(document.Data.Tasks) > maxTasks
		}
		for _, list := range tasks {
			for i := range list {
				list[i].Image.ImageLink = service.AgentImageReference(list[i].Image.ImageLink)
			}
		}
		result["jobType"], result["tasks"] = document.Type, tasks
		if len(tasks) > 0 {
			result["configurationStatus"] = service.AgentEvidenceAvailable
		}
	}
	return result, nil
}
