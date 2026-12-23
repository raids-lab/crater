package handler

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/gin-gonic/gin"
	v1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/internal/service"
)

//nolint:gochecknoinits // This is the standard way to register a gin handler.
func init() {
	Registers = append(Registers, NewResourceMgr)
}

type ResourceMgr struct {
	name           string
	kubeClient     kubernetes.Interface
	billingService *service.BillingService
}

func NewResourceMgr(conf *RegisterConfig) Manager {
	return &ResourceMgr{
		name:           "resources",
		kubeClient:     conf.KubeClient,
		billingService: conf.BillingService,
	}
}

func (mgr *ResourceMgr) isBillingFeatureEnabled(c *gin.Context) bool {
	return mgr.billingService != nil && mgr.billingService.IsFeatureEnabled(c.Request.Context())
}

func (mgr *ResourceMgr) isBillingUserFacingEnabled(c *gin.Context) bool {
	return mgr.billingService != nil && mgr.billingService.IsUserFacingEnabled(c.Request.Context())
}

func (mgr *ResourceMgr) GetName() string { return mgr.name }

func (mgr *ResourceMgr) RegisterPublic(_ *gin.RouterGroup) {}

func (mgr *ResourceMgr) RegisterProtected(g *gin.RouterGroup) {
	g.GET("", mgr.ListResource)
	g.GET("/billing/prices", mgr.ListBillingPrices)
	g.GET("/:id/networks", mgr.GetGPUNetworks)
	g.GET(":id/vgpu", mgr.GetGPUVGPUResources)
}

func (mgr *ResourceMgr) RegisterAdmin(g *gin.RouterGroup) {
	g.POST("/sync", mgr.SyncResource)
	g.GET("/billing/prices", mgr.ListAdminBillingPrices)
	g.PUT("/:id", mgr.UpdateResource) // 注意这里改为新的方法名
	g.PUT("/:id/billing/unit-price", mgr.UpdateResourceUnitPrice)
	g.DELETE("/:id", mgr.DeleteResource)
	g.POST("/:id/networks", mgr.LinkGPUToRDMA)
	g.GET("/:id/networks", func(c *gin.Context) { mgr.getGPUNetworks(c, true) })
	g.DELETE("/:id/networks/:networkId", mgr.DeleteResourceLink)
	// VGPU management endpoints
	g.POST("/:id/vgpu", mgr.LinkGPUToVGPU)
	g.GET("/:id/vgpu", func(c *gin.Context) { mgr.getGPUVGPUResources(c, true) })
	g.PUT("/:id/vgpu/:vgpuId", mgr.UpdateGPUVGPULink)
	g.DELETE("/:id/vgpu/:vgpuId", mgr.DeleteGPUVGPULink)
}

type (
	ListResourceReq struct {
		// VendorDomain of the resource in parameter (optional)
		WithVendorDomain bool    `form:"withVendorDomain"`
		DomainPrefix     *string `form:"domainPrefix" binding:"omitempty,hostname_rfc1123"`
	}

	ResourceResp struct {
		ID              uint                      `json:"ID"`
		Name            string                    `json:"name"`
		VendorDomain    *string                   `json:"vendorDomain"`
		ResourceType    string                    `json:"resourceType"`
		Amount          int64                     `json:"amount"`
		AmountSingleMax int64                     `json:"amountSingleMax"`
		Format          string                    `json:"format"`
		Priority        int                       `json:"priority"`
		Label           string                    `json:"label"`
		Type            *model.CraterResourceType `json:"type"`
		Networks        []*model.Resource         `json:"networks"`
	}

	ResourceBillingPriceResp struct {
		ID        uint                      `json:"id"`
		Name      string                    `json:"name"`
		Label     string                    `json:"label"`
		Type      *model.CraterResourceType `json:"type,omitempty"`
		UnitPrice float64                   `json:"unitPrice" example:"2.50"`
	}
)

func buildResourceResp(modelResource *model.Resource) ResourceResp {
	if modelResource == nil {
		return ResourceResp{}
	}
	return ResourceResp{
		ID:              modelResource.ID,
		Name:            modelResource.ResourceName,
		VendorDomain:    modelResource.VendorDomain,
		ResourceType:    modelResource.ResourceType,
		Amount:          modelResource.Amount,
		AmountSingleMax: modelResource.AmountSingleMax,
		Format:          modelResource.Format,
		Priority:        modelResource.Priority,
		Label:           modelResource.Label,
		Type:            modelResource.Type,
		Networks:        modelResource.Networks,
	}
}

// ListResource godoc
//
//	@Summary		List cluster resources
//	@Description	Returns active resources ordered by descending priority.
//	@Description	withVendorDomain=true selects resources classified as GPU; domainPrefix is a reserved hostname-formatted parameter.
//	@Tags			Resource
//	@Produce		json
//	@Security		Bearer
//	@Param			withVendorDomain	query		bool								false	"Select GPU resources only"	default(false)
//	@Param			domainPrefix		query		string								false	"Reserved domain prefix; must be a valid hostname"
//	@Success		200					{object}	resputil.Response[[]ResourceResp]	"Resource metadata and allocatable quantities"
//	@Failure		400					{object}	resputil.Response[any]				"Invalid query parameters"
//	@Failure		401					{object}	resputil.Response[any]				"Authentication required"
//	@Failure		403					{object}	resputil.Response[any]				"Platform access denied"
//	@Failure		500					{object}	resputil.Response[any]				"Database operation failed"
//	@Router			/v1/resources [get]
func (mgr *ResourceMgr) ListResource(c *gin.Context) {
	var req ListResourceReq
	if err := c.ShouldBindQuery(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}

	r := query.Resource
	q := r.WithContext(c).Order(r.Priority.Desc())
	if req.WithVendorDomain {
		// default use nvidia.com
		q = q.Where(r.Type.Eq(string(model.ResourceTypeGPU)))
	}
	resources, err := q.Find()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to list resources: %v", err), resputil.NotSpecified)
		return
	}

	resp := make([]ResourceResp, 0, len(resources))
	for i := range resources {
		resp = append(resp, buildResourceResp(resources[i]))
	}
	resputil.Success(c, resp)
}

// ListBillingPrices godoc
//
//	@Summary		List effective resource billing prices
//	@Description	Returns resource unit prices in points per resource unit per hour.
//	@Description	Prices are zero unless billing is enabled and active.
//	@Tags			Resource
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[[]ResourceBillingPriceResp]	"Effective resource billing prices"
//	@Failure		401	{object}	resputil.Response[any]							"Authentication required"
//	@Failure		403	{object}	resputil.Response[any]							"Platform access denied"
//	@Failure		500	{object}	resputil.Response[any]							"Database operation failed"
//	@Router			/v1/resources/billing/prices [get]
func (mgr *ResourceMgr) ListBillingPrices(c *gin.Context) {
	mgr.listBillingPrices(c, mgr.isBillingUserFacingEnabled(c))
}

// ListAdminBillingPrices godoc
//
//	@Summary		List configured resource billing prices
//	@Description	Requires a platform administrator. Returns saved unit prices in points per resource unit per hour.
//	@Description	Saved prices are returned even when billing is disabled or inactive.
//	@Tags			Resource
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[[]ResourceBillingPriceResp]	"Configured resource billing prices"
//	@Failure		401	{object}	resputil.Response[any]							"Authentication required"
//	@Failure		403	{object}	resputil.Response[any]							"Platform administrator permission required"
//	@Failure		500	{object}	resputil.Response[any]							"Database operation failed"
//	@Router			/v1/admin/resources/billing/prices [get]
func (mgr *ResourceMgr) ListAdminBillingPrices(c *gin.Context) {
	mgr.listBillingPrices(c, true)
}

func (mgr *ResourceMgr) listBillingPrices(c *gin.Context, showConfiguredPrices bool) {
	r := query.Resource
	resources, err := r.WithContext(c).Order(r.Priority.Desc()).Find()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to list billing prices: %v", err), resputil.NotSpecified)
		return
	}

	resp := make([]ResourceBillingPriceResp, 0, len(resources))
	for i := range resources {
		resp = append(resp, resourceBillingPrice(resources[i], showConfiguredPrices))
	}
	resputil.Success(c, resp)
}

func resourceBillingPrice(row *model.Resource, enabled bool) ResourceBillingPriceResp {
	var unitPrice float64
	if enabled {
		unitPrice = float64(row.UnitPrice) / float64(service.BillingPointScale)
	}
	return ResourceBillingPriceResp{ID: row.ID, Name: row.ResourceName, Label: row.Label, Type: row.Type, UnitPrice: unitPrice}
}

type (
	quantity struct {
		Total resource.Quantity
		Max   resource.Quantity
	}
)

// collectResourceQuantities collects resource quantities from all nodes
func (mgr *ResourceMgr) collectResourceQuantities(nodes *v1.NodeList) map[string]quantity {
	resourceQuantities := make(map[string]quantity)

	for i := range nodes.Items {
		node := &nodes.Items[i]
		resources := node.Status.Allocatable
		for key, value := range resources {
			resourceName := key.String()
			if q, ok := resourceQuantities[resourceName]; ok {
				q.Total.Add(value)
				if value.Cmp(q.Max) > 0 {
					q.Max = value
				}
				resourceQuantities[resourceName] = q
			} else {
				resourceQuantities[resourceName] = quantity{
					Total: value,
					Max:   value,
				}
			}
		}
	}

	return resourceQuantities
}

// getAllResources retrieves all resources (including soft-deleted) from DB
func (mgr *ResourceMgr) getAllResources(c *gin.Context) ([]*model.Resource, error) {
	r := query.Resource
	return r.WithContext(c).Unscoped().Find()
}

// prepareBatchOperations prepares batch create, update, and delete operations
func (mgr *ResourceMgr) prepareBatchOperations(
	resourceQuantities map[string]quantity,
	allResources []*model.Resource,
) (resourcesToCreate, resourcesToUpdate []*model.Resource, resourcesToDelete []uint) {
	// Create a map of existing resources for quick lookup
	existingResourcesMap := make(map[string]*model.Resource)
	for i := range allResources {
		existingResourcesMap[allResources[i].ResourceName] = allResources[i]
	}

	// Process each resource from the cluster
	for resourceName, quantity := range resourceQuantities {
		q := quantity // Create a copy to get pointer
		if existingResource, exists := existingResourcesMap[resourceName]; exists {
			if mgr.needsResourceUpdate(existingResource, &q) {
				updatedResource := mgr.createUpdatedResource(existingResource, &q)
				resourcesToUpdate = append(resourcesToUpdate, updatedResource)
			}
		} else {
			newResource := mgr.createNewResource(resourceName, &q)
			resourcesToCreate = append(resourcesToCreate, newResource)
		}
	}

	// Find resources to delete (exist in DB but not in cluster)
	for _, resource := range allResources {
		if _, exists := resourceQuantities[resource.ResourceName]; !exists && !resource.DeletedAt.Valid {
			resourcesToDelete = append(resourcesToDelete, resource.ID)
		}
	}

	return resourcesToCreate, resourcesToUpdate, resourcesToDelete
}

// needsResourceUpdate checks if a resource needs to be updated
func (mgr *ResourceMgr) needsResourceUpdate(existingResource *model.Resource, q *quantity) bool {
	return existingResource.DeletedAt.Valid ||
		existingResource.Amount != q.Total.Value() ||
		existingResource.AmountSingleMax != q.Max.Value()
}

// createUpdatedResource creates an updated resource copy
func (mgr *ResourceMgr) createUpdatedResource(existingResource *model.Resource, q *quantity) *model.Resource {
	updatedResource := *existingResource
	updatedResource.Amount = q.Total.Value()
	updatedResource.AmountSingleMax = q.Max.Value()
	return &updatedResource
}

// createNewResource creates a new resource from resourceName and quantity
func (mgr *ResourceMgr) createNewResource(resourceName string, q *quantity) *model.Resource {
	split := strings.Split(resourceName, "/")
	var resourceType, label string
	vendorDomain := new(string)

	if len(split) == 2 {
		*vendorDomain = split[0]
		resourceType = split[1]
		label = resourceType
	} else {
		vendorDomain = nil
		resourceType = split[0]
		label = resourceType
	}

	return &model.Resource{
		ResourceName:    resourceName,
		VendorDomain:    vendorDomain,
		ResourceType:    resourceType,
		Amount:          q.Total.Value(),
		AmountSingleMax: q.Max.Value(),
		Format:          string(q.Max.Format),
		Label:           label,
	}
}

// executeBatchOperations executes batch create, update, and delete operations in a transaction
func (mgr *ResourceMgr) executeBatchOperations(
	c *gin.Context,
	resourcesToCreate []*model.Resource,
	resourcesToUpdate []*model.Resource,
	resourcesToDelete []uint,
) error {
	return query.Q.Transaction(func(tx *query.Query) error {
		txR := tx.Resource.WithContext(c)

		// Batch update resources
		for _, resource := range resourcesToUpdate {
			updates := map[string]any{
				"amount":            resource.Amount,
				"amount_single_max": resource.AmountSingleMax,
			}

			if resource.DeletedAt.Valid {
				updates["deleted_at"] = nil
			}

			_, updateErr := txR.Unscoped().Where(tx.Resource.ID.Eq(resource.ID)).Updates(updates)
			if updateErr != nil {
				return fmt.Errorf("failed to update resource %s: %w", resource.ResourceName, updateErr)
			}
		}

		// Batch create new resources
		if len(resourcesToCreate) > 0 {
			if createErr := txR.Create(resourcesToCreate...); createErr != nil {
				return fmt.Errorf("failed to create resources: %w", createErr)
			}
		}

		// Retain the classification of retired resources for historical statistics.
		if len(resourcesToDelete) > 0 {
			_, deleteErr := txR.Where(tx.Resource.ID.In(resourcesToDelete...)).Delete()
			if deleteErr != nil {
				return fmt.Errorf("failed to delete resources: %w", deleteErr)
			}
		}

		return nil
	})
}

// SyncResource godoc
//
//	@Summary		Synchronize cluster resource quantities
//	@Description	Requires a platform administrator. Sums node allocatable resources and records the largest per-node quantities.
//	@Description	Creates new resource records, restores returning resources, and soft-deletes resources absent from the cluster.
//	@Description	Existing labels, classifications, and billing unit prices are preserved.
//	@Tags			Resource
//	@Produce		json
//	@Security		Bearer
//	@Success		200	{object}	resputil.Response[any]	"Resources synchronized; data is null"
//	@Failure		401	{object}	resputil.Response[any]	"Authentication required"
//	@Failure		403	{object}	resputil.Response[any]	"Platform administrator permission required"
//	@Failure		500	{object}	resputil.Response[any]	"Failed to list nodes or synchronize resources"
//	@Router			/v1/admin/resources/sync [post]
func (mgr *ResourceMgr) SyncResource(c *gin.Context) {
	nodes, err := mgr.kubeClient.CoreV1().Nodes().List(c, metav1.ListOptions{})
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to list nodes: %v", err), resputil.NotSpecified)
		return
	}

	// Collect resource quantities from nodes
	resourceQuantities := mgr.collectResourceQuantities(nodes)

	// Get all resources from DB
	allResources, err := mgr.getAllResources(c)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to list all resources: %v", err), resputil.NotSpecified)
		return
	}

	// Prepare batch operations
	resourcesToCreate, resourcesToUpdate, resourcesToDelete := mgr.prepareBatchOperations(
		resourceQuantities, allResources)

	// Execute all operations in a transaction
	err = mgr.executeBatchOperations(c, resourcesToCreate, resourcesToUpdate, resourcesToDelete)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to sync resources: %v", err), resputil.NotSpecified)
		return
	}

	resputil.Success(c, nil)
}

type (
	UpdateResourceReq struct {
		Label *string `json:"label" binding:"omitempty"`
		// Omit to retain the current classification, or pass null to clear it.
		Type json.RawMessage `json:"type" swaggertype:"string" enums:"gpu,rdma,vgpu" extensions:"x-nullable"`
	}
	ResourcePathReq struct {
		ID uint `uri:"id" binding:"required"`
	}

	UpdateResourceUnitPriceReq struct {
		UnitPrice service.BillingAmountInput `json:"unitPrice" swaggertype:"number" minimum:"0" example:"2.50"`
	}
)

// UpdateResource godoc
//
//	@Summary		Update resource metadata
//	@Description	Requires a platform administrator. Updates the supplied label or classification; at least one field is required.
//	@Tags			Resource
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id			path		uint					true	"Resource ID"
//	@Param			resource	body		UpdateResourceReq		true	"Resource metadata to update"
//	@Success		200			{object}	resputil.Response[any]	"Resource updated; data is null"
//	@Failure		400			{object}	resputil.Response[any]	"Invalid resource ID or no metadata fields supplied"
//	@Failure		401			{object}	resputil.Response[any]	"Authentication required"
//	@Failure		403			{object}	resputil.Response[any]	"Platform administrator permission required"
//	@Failure		500			{object}	resputil.Response[any]	"Database operation failed"
//	@Router			/v1/admin/resources/{id} [put]
func (mgr *ResourceMgr) UpdateResource(c *gin.Context) {
	var req UpdateResourceReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}

	var param ResourcePathReq
	if err := c.ShouldBindUri(&param); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}

	r := query.Resource
	updates := make(map[string]any)

	if req.Label != nil {
		updates["label"] = *req.Label
	}

	if req.Type != nil {
		var resourceType *model.CraterResourceType
		if err := json.Unmarshal(req.Type, &resourceType); err != nil {
			resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.Wrap(err, "type must be a string or null"))
			return
		}
		if resourceType != nil {
			switch *resourceType {
			case model.ResourceTypeGPU, model.ResourceTypeRDMA, model.ResourceTypeVGPU:
			default:
				resputil.HandleError(c, bizerr.BadRequest.InvalidRequest.New("type must be gpu, rdma, vgpu or null"))
				return
			}
		}
		updates["type"] = resourceType
	}

	if len(updates) == 0 {
		resputil.BadRequestError(c, "no fields to update")
		return
	}

	_, err := r.WithContext(c).Where(r.ID.Eq(param.ID)).Updates(updates)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to update resource: %v", err), resputil.NotSpecified)
		return
	}
	resputil.Success(c, nil)
}

// UpdateResourceUnitPrice godoc
//
//	@Summary		Update a resource billing unit price
//	@Description	Requires a platform administrator and the billing feature to be enabled.
//	@Description	Accepts a nonnegative price in points per resource unit per hour with at most two decimal places.
//	@Description	When billing is active, running jobs are settled at the previous prices before the new price is saved.
//	@Tags			Resource
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id		path		uint						true	"Resource ID"
//	@Param			price	body		UpdateResourceUnitPriceReq	true	"Resource unit price"
//	@Success		200		{object}	resputil.Response[any]		"Unit price saved; data is null"
//	@Failure		400		{object}	resputil.Response[any]		"Invalid resource ID or unit price"
//	@Failure		401		{object}	resputil.Response[any]		"Authentication required"
//	@Failure		403		{object}	resputil.Response[any]		"Platform administrator permission required"
//	@Failure		500		{object}	resputil.Response[any]		"Billing is disabled or the unit price could not be saved"
//	@Router			/v1/admin/resources/{id}/billing/unit-price [put]
func (mgr *ResourceMgr) UpdateResourceUnitPrice(c *gin.Context) {
	if mgr.billingService == nil || !mgr.isBillingFeatureEnabled(c) {
		resputil.Error(c, "billing feature is disabled", resputil.BusinessLogicError)
		return
	}

	var param ResourcePathReq
	if err := c.ShouldBindUri(&param); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}

	var req UpdateResourceUnitPriceReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}
	unitPrice := req.UnitPrice.MicroPoints()
	if unitPrice < 0 {
		resputil.BadRequestError(c, "unitPrice must be >= 0")
		return
	}

	if err := mgr.billingService.UpdateResourceUnitPrice(c.Request.Context(), param.ID, unitPrice); err != nil {
		resputil.Error(c, fmt.Sprintf("failed to update resource unit price: %v", err), resputil.NotSpecified)
		return
	}
	resputil.Success(c, nil)
}

// DeleteResource godoc
//
//	@Summary		Delete a resource
//	@Description	Requires a platform administrator. Soft-deletes the resource record identified by id.
//	@Tags			Resource
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		uint					true	"Resource ID"
//	@Success		200	{object}	resputil.Response[any]	"Resource deleted; data is null"
//	@Failure		400	{object}	resputil.Response[any]	"Invalid resource ID"
//	@Failure		401	{object}	resputil.Response[any]	"Authentication required"
//	@Failure		403	{object}	resputil.Response[any]	"Platform administrator permission required"
//	@Failure		500	{object}	resputil.Response[any]	"Database operation failed"
//	@Router			/v1/admin/resources/{id} [delete]
func (mgr *ResourceMgr) DeleteResource(c *gin.Context) {
	var param ResourcePathReq
	if err := c.ShouldBindUri(&param); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}

	r := query.Resource
	_, err := r.WithContext(c).Where(r.ID.Eq(param.ID)).Delete()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to delete resource: %v", err), resputil.NotSpecified)
		return
	}
	resputil.Success(c, nil)
}

type GetGPUNetworksReq struct {
	GPUID uint `uri:"gpuId" binding:"required"`
}

// GetGPUNetworks godoc
//
//	@Summary		List RDMA resources linked to a GPU resource
//	@Description	Returns RDMA resource records linked to the GPU resource. The admin route requires a platform administrator.
//	@Description	Returns an empty list for an invalid or unavailable GPU, or when no network links can be loaded.
//	@Tags			Resource
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		uint								true	"GPU resource ID"
//	@Success		200	{object}	resputil.Response[[]model.Resource]	"Linked RDMA resources"
//	@Failure		401	{object}	resputil.Response[any]				"Authentication required"
//	@Failure		403	{object}	resputil.Response[any]				"Platform access denied"
//	@Failure		500	{object}	resputil.Response[any]				"Failed to load linked RDMA resource records"
//	@Router			/v1/resources/{id}/networks [get]
//	@Router			/v1/admin/resources/{id}/networks [get]
func (mgr *ResourceMgr) GetGPUNetworks(c *gin.Context) {
	mgr.getGPUNetworks(c, false)
}

func (mgr *ResourceMgr) getGPUNetworks(c *gin.Context, includeUnclassified bool) {
	var req ResourcePathReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.Success(c, []model.Resource{})
		return
	}

	// 验证 GPU 资源存在并且类型是 GPU
	r := query.Resource
	gpuResource, err := r.WithContext(c).Where(r.ID.Eq(req.ID)).First()
	if err != nil {
		resputil.Success(c, []model.Resource{})
		return
	}

	if gpuResource.Type == nil || *gpuResource.Type != model.ResourceTypeGPU {
		resputil.Success(c, []model.Resource{})
		return
	}

	// 获取与该 GPU 关联的所有 RDMA 资源
	rn := query.ResourceNetwork
	networkLinks, err := rn.WithContext(c).Where(rn.ResourceID.Eq(req.ID)).Find()
	if err != nil {
		resputil.Success(c, []model.Resource{})
		return
	}

	if len(networkLinks) == 0 {
		resputil.Success(c, []model.Resource{})
		return
	}

	// 提取 RDMA IDs
	var rdmaIDs []uint
	for _, link := range networkLinks {
		rdmaIDs = append(rdmaIDs, link.NetworkID)
	}

	// 通过 IDs 获取 RDMA 资源详情
	networks := r.WithContext(c).Where(r.ID.In(rdmaIDs...))
	if !includeUnclassified {
		networks = networks.Where(r.Type.Eq(string(model.ResourceTypeRDMA)))
	}
	rdmaResources, err := networks.Find()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to retrieve RDMA resources: %v", err), resputil.NotSpecified)
		return
	}

	resputil.Success(c, rdmaResources)
}

type LinkResourceReq struct {
	RDMAID uint `json:"rdmaId" binding:"required"`
}

// LinkGPUToRDMA godoc
//
//	@Summary		Link a GPU resource to an RDMA resource
//	@Description	Requires a platform administrator. Links the GPU identified by id to the RDMA resource identified by rdmaId.
//	@Tags			Resource
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id			path		uint					true	"GPU resource ID"
//	@Param			linkRequest	body		LinkResourceReq			true	"RDMA resource to link"
//	@Success		200			{object}	resputil.Response[any]	"Resource link created; data is null"
//	@Failure		400			{object}	resputil.Response[any]	"Invalid input or resource classification"
//	@Failure		401			{object}	resputil.Response[any]	"Authentication required"
//	@Failure		403			{object}	resputil.Response[any]	"Platform administrator permission required"
//	@Failure		500			{object}	resputil.Response[any]	"Failed to load resources or create the link"
//	@Router			/v1/admin/resources/{id}/networks [post]
func (mgr *ResourceMgr) LinkGPUToRDMA(c *gin.Context) {
	var pathReq ResourcePathReq
	if err := c.ShouldBindUri(&pathReq); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}
	var req LinkResourceReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}

	// 验证 GPU 资源存在并且类型是 GPU
	r := query.Resource
	gpuResource, err := r.WithContext(c).Where(r.ID.Eq(pathReq.ID)).First()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to find GPU resource: %v", err), resputil.NotSpecified)
		return
	}

	if gpuResource.Type == nil || *gpuResource.Type != model.ResourceTypeGPU {
		resputil.BadRequestError(c, "specified resource is not a GPU")
		return
	}

	// 验证 RDMA 资源存在并且类型是 RDMA
	rdmaResource, err := r.WithContext(c).Where(r.ID.Eq(req.RDMAID)).First()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to find RDMA resource: %v", err), resputil.NotSpecified)
		return
	}

	if rdmaResource.Type == nil || *rdmaResource.Type != model.ResourceTypeRDMA {
		resputil.BadRequestError(c, "specified resource is not an RDMA")
		return
	}

	// 创建关联关系
	rn := query.ResourceNetwork
	network := &model.ResourceNetwork{
		ResourceID: gpuResource.ID,
		NetworkID:  rdmaResource.ID,
	}

	err = rn.WithContext(c).Create(network)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to create resource network relationship: %v", err), resputil.NotSpecified)
		return
	}

	resputil.Success(c, nil)
}

type DeleteResourceLinkReq struct {
	ID        uint `uri:"id" binding:"required"`
	NetworkID uint `uri:"networkId" binding:"required"`
}

// DeleteResourceLink godoc
//
//	@Summary		Delete a GPU-RDMA resource link
//	@Description	Requires a platform administrator. Removes the link from GPU id to RDMA resource networkId.
//	@Tags			Resource
//	@Produce		json
//	@Security		Bearer
//	@Param			id			path		uint					true	"GPU resource ID"
//	@Param			networkId	path		uint					true	"RDMA resource ID"
//	@Success		200			{object}	resputil.Response[any]	"Resource link deleted; data is null"
//	@Failure		400			{object}	resputil.Response[any]	"Invalid resource IDs or GPU classification"
//	@Failure		401			{object}	resputil.Response[any]	"Authentication required"
//	@Failure		403			{object}	resputil.Response[any]	"Platform administrator permission required"
//	@Failure		500			{object}	resputil.Response[any]	"Failed to load the GPU or delete the link"
//	@Router			/v1/admin/resources/{id}/networks/{networkId} [delete]
func (mgr *ResourceMgr) DeleteResourceLink(c *gin.Context) {
	var req DeleteResourceLinkReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}

	// 验证 GPU 资源存在并且类型是 GPU
	r := query.Resource
	gpuResource, err := r.WithContext(c).Where(r.ID.Eq(req.ID)).First()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to find GPU resource: %v", err), resputil.NotSpecified)
		return
	}

	if gpuResource.Type == nil || *gpuResource.Type != model.ResourceTypeGPU {
		resputil.BadRequestError(c, "specified resource is not a GPU")
		return
	}

	rn := query.ResourceNetwork
	_, err = rn.WithContext(c).Where(rn.ResourceID.Eq(req.ID), rn.NetworkID.Eq(req.NetworkID)).Delete()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to delete resource network relationship: %v", err), resputil.NotSpecified)
		return
	}

	resputil.Success(c, nil)
}

// VGPU management APIs

type LinkGPUToVGPUReq struct {
	VGPUResourceID uint    `json:"vgpuResourceId" binding:"required"`
	Min            *int    `json:"min,omitempty" binding:"omitempty"`
	Max            *int    `json:"max,omitempty" binding:"omitempty"`
	Description    *string `json:"description,omitempty"`
}

// LinkGPUToVGPU godoc
//
//	@Summary		Link a GPU resource to a VGPU resource
//	@Description	Requires a platform administrator. Creates a link to the specified VGPU resource and returns the link record.
//	@Description	The GPU-VGPU resource pair must be unique. If min and max are both supplied, min must not exceed max.
//	@Tags			Resource
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id			path		uint									true	"GPU resource ID"
//	@Param			vgpuRequest	body		LinkGPUToVGPUReq						true	"VGPU resource and optional range and description"
//	@Success		200			{object}	resputil.Response[model.ResourceVGPU]	"Created GPU-VGPU link"
//	@Failure		400			{object}	resputil.Response[any]					"Invalid input, range, resource classification, or duplicate link"
//	@Failure		401			{object}	resputil.Response[any]					"Authentication required"
//	@Failure		403			{object}	resputil.Response[any]					"Platform administrator permission required"
//	@Failure		500			{object}	resputil.Response[any]					"Failed to load resources or create the link"
//	@Router			/v1/admin/resources/{id}/vgpu [post]
func (mgr *ResourceMgr) LinkGPUToVGPU(c *gin.Context) {
	var pathReq ResourcePathReq
	if err := c.ShouldBindUri(&pathReq); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}

	var req LinkGPUToVGPUReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}

	// Validate range
	if req.Min != nil && req.Max != nil {
		if *req.Min > *req.Max {
			resputil.BadRequestError(c, "min cannot be greater than max")
			return
		}
	}

	// Verify GPU resource exists and is of type GPU
	r := query.Resource
	gpuResource, err := r.WithContext(c).Where(r.ID.Eq(pathReq.ID)).First()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to find GPU resource: %v", err), resputil.NotSpecified)
		return
	}

	if gpuResource.Type == nil || *gpuResource.Type != model.ResourceTypeGPU {
		resputil.BadRequestError(c, "specified resource is not a GPU")
		return
	}

	// Verify VGPU resource exists
	vgpuResource, err := r.WithContext(c).Where(r.ID.Eq(req.VGPUResourceID)).First()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to find VGPU resource: %v", err), resputil.NotSpecified)
		return
	}
	if vgpuResource.Type == nil || *vgpuResource.Type != model.ResourceTypeVGPU {
		resputil.BadRequestError(c, "specified resource is not a VGPU resource")
		return
	}

	// Check if relationship already exists
	rv := query.ResourceVGPU
	existing, _ := rv.WithContext(c).Where(rv.GPUResourceID.Eq(pathReq.ID), rv.VGPUResourceID.Eq(req.VGPUResourceID)).First()
	if existing != nil {
		resputil.BadRequestError(c, "relationship already exists between these resources")
		return
	}

	// Create VGPU relationship
	vgpuLink := &model.ResourceVGPU{
		GPUResourceID:  gpuResource.ID,
		VGPUResourceID: req.VGPUResourceID,
		Min:            req.Min,
		Max:            req.Max,
		Description:    req.Description,
	}

	err = rv.WithContext(c).Create(vgpuLink)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to create GPU-VGPU relationship: %v", err), resputil.NotSpecified)
		return
	}

	resputil.Success(c, vgpuLink)
}

// GetGPUVGPUResources godoc
//
//	@Summary		List VGPU links for a GPU resource
//	@Description	Returns active GPU-VGPU link records with their VGPU resource details, excluding retired VGPU resources.
//	@Description	Returns an empty list for an invalid, unavailable, or non-GPU resource.
//	@Description	The admin route requires a platform administrator.
//	@Tags			Resource
//	@Produce		json
//	@Security		Bearer
//	@Param			id	path		uint									true	"GPU resource ID"
//	@Success		200	{object}	resputil.Response[[]model.ResourceVGPU]	"Active GPU-VGPU links"
//	@Failure		401	{object}	resputil.Response[any]					"Authentication required"
//	@Failure		403	{object}	resputil.Response[any]					"Platform access denied"
//	@Failure		500	{object}	resputil.Response[any]					"Failed to load GPU-VGPU links"
//	@Router			/v1/resources/{id}/vgpu [get]
//	@Router			/v1/admin/resources/{id}/vgpu [get]
func (mgr *ResourceMgr) GetGPUVGPUResources(c *gin.Context) {
	mgr.getGPUVGPUResources(c, false)
}

func (mgr *ResourceMgr) getGPUVGPUResources(c *gin.Context, includeUnclassified bool) {
	var req ResourcePathReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.Success(c, []model.ResourceVGPU{})
		return
	}

	// Verify GPU resource exists and is of type GPU
	r := query.Resource
	gpuResource, err := r.WithContext(c).Where(r.ID.Eq(req.ID)).First()
	if err != nil {
		resputil.Success(c, []model.ResourceVGPU{})
		return
	}

	if gpuResource.Type == nil || *gpuResource.Type != model.ResourceTypeGPU {
		resputil.Success(c, []model.ResourceVGPU{})
		return
	}

	// Get all active VGPU links for this GPU, excluding retired/soft-deleted VGPU resources.
	rv := query.ResourceVGPU
	vgpuLinks, err := rv.WithContext(c).
		Preload(rv.VGPUResource).
		Where(rv.GPUResourceID.Eq(req.ID)).
		Find()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to retrieve VGPU resources: %v", err), resputil.NotSpecified)
		return
	}

	activeLinks := make([]*model.ResourceVGPU, 0, len(vgpuLinks))
	for _, link := range vgpuLinks {
		vgpu := link.VGPUResource
		if vgpu.ID == 0 || (!includeUnclassified && (vgpu.Type == nil || *vgpu.Type != model.ResourceTypeVGPU)) {
			continue
		}
		activeLinks = append(activeLinks, link)
	}

	resputil.Success(c, activeLinks)
}

type UpdateGPUVGPULinkReq struct {
	VGPUResourceID uint    `json:"vgpuResourceId,omitempty"`
	Min            *int    `json:"min,omitempty"`
	Max            *int    `json:"max,omitempty"`
	Description    *string `json:"description,omitempty"`
}

type VGPUPathReq struct {
	ID     uint `uri:"id" binding:"required"`
	VGPUId uint `uri:"vgpuId" binding:"required"`
}

// UpdateGPUVGPULink godoc
//
//	@Summary		Update a GPU-VGPU resource link
//	@Description	Requires a platform administrator. Updates the link record vgpuId belonging to GPU resource id.
//	@Description	Accepts a replacement VGPU resource, min, max, or description; at least one field must update the link.
//	@Description	If min and max are both supplied, min must not exceed max.
//	@Tags			Resource
//	@Accept			json
//	@Produce		json
//	@Security		Bearer
//	@Param			id			path		uint					true	"GPU resource ID"
//	@Param			vgpuId		path		uint					true	"GPU-VGPU link record ID"
//	@Param			vgpuRequest	body		UpdateGPUVGPULinkReq	true	"GPU-VGPU link fields to update"
//	@Success		200			{object}	resputil.Response[any]	"GPU-VGPU link updated; data is null"
//	@Failure		400			{object}	resputil.Response[any]	"Invalid input, range, VGPU classification, or no fields to update"
//	@Failure		401			{object}	resputil.Response[any]	"Authentication required"
//	@Failure		403			{object}	resputil.Response[any]	"Platform administrator permission required"
//	@Failure		500			{object}	resputil.Response[any]	"Failed to load the VGPU resource or update the link"
//	@Router			/v1/admin/resources/{id}/vgpu/{vgpuId} [put]
func (mgr *ResourceMgr) UpdateGPUVGPULink(c *gin.Context) {
	var pathReq VGPUPathReq
	if err := c.ShouldBindUri(&pathReq); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}

	var req UpdateGPUVGPULinkReq
	if err := c.ShouldBindJSON(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}

	// Validate range
	if req.Min != nil && req.Max != nil {
		if *req.Min > *req.Max {
			resputil.BadRequestError(c, "min cannot be greater than max")
			return
		}
	}

	rv := query.ResourceVGPU
	updates := make(map[string]any)

	if req.VGPUResourceID != 0 {
		// Verify the new VGPU resource exists
		r := query.Resource
		vgpuResource, err := r.WithContext(c).Where(r.ID.Eq(req.VGPUResourceID)).First()
		if err != nil {
			resputil.Error(c, fmt.Sprintf("failed to find VGPU resource: %v", err), resputil.NotSpecified)
			return
		}
		if vgpuResource.Type == nil || *vgpuResource.Type != model.ResourceTypeVGPU {
			resputil.BadRequestError(c, "specified resource is not a VGPU resource")
			return
		}
		updates["vgpu_resource_id"] = req.VGPUResourceID
	}
	if req.Min != nil {
		updates["min"] = *req.Min
	}
	if req.Max != nil {
		updates["max"] = *req.Max
	}
	if req.Description != nil {
		updates["description"] = *req.Description
	}

	if len(updates) == 0 {
		resputil.BadRequestError(c, "no fields to update")
		return
	}

	_, err := rv.WithContext(c).Where(rv.ID.Eq(pathReq.VGPUId), rv.GPUResourceID.Eq(pathReq.ID)).Updates(updates)
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to update GPU-VGPU relationship: %v", err), resputil.NotSpecified)
		return
	}

	resputil.Success(c, nil)
}

// DeleteGPUVGPULink godoc
//
//	@Summary		Delete a GPU-VGPU resource link
//	@Description	Requires a platform administrator. Deletes link record vgpuId belonging to GPU resource id.
//	@Tags			Resource
//	@Produce		json
//	@Security		Bearer
//	@Param			id		path		uint					true	"GPU resource ID"
//	@Param			vgpuId	path		uint					true	"GPU-VGPU link record ID"
//	@Success		200		{object}	resputil.Response[any]	"GPU-VGPU link deleted; data is null"
//	@Failure		400		{object}	resputil.Response[any]	"Invalid GPU resource ID or VGPU link ID"
//	@Failure		401		{object}	resputil.Response[any]	"Authentication required"
//	@Failure		403		{object}	resputil.Response[any]	"Platform administrator permission required"
//	@Failure		500		{object}	resputil.Response[any]	"Database operation failed"
//	@Router			/v1/admin/resources/{id}/vgpu/{vgpuId} [delete]
func (mgr *ResourceMgr) DeleteGPUVGPULink(c *gin.Context) {
	var req VGPUPathReq
	if err := c.ShouldBindUri(&req); err != nil {
		resputil.BadRequestError(c, fmt.Sprintf("failed to bind request: %v", err))
		return
	}

	rv := query.ResourceVGPU
	_, err := rv.WithContext(c).Where(rv.ID.Eq(req.VGPUId), rv.GPUResourceID.Eq(req.ID)).Delete()
	if err != nil {
		resputil.Error(c, fmt.Sprintf("failed to delete GPU-VGPU relationship: %v", err), resputil.NotSpecified)
		return
	}

	resputil.Success(c, nil)
}
