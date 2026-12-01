package api

import (
	"cmp"
	"encoding/json"
	"fmt"
	"net/url"
	"slices"
	"time"
)

// ModelDownloadClient handles model and dataset download task APIs.
type ModelDownloadClient interface {
	CreateDownload(req CreateModelDownloadReq) (*ModelDownloadResp, string, error)
	ListDownloadPage(opts ModelDownloadListOptions) (ModelDownloadPage, error)
	ListAdminDownloadPage(opts ModelDownloadListOptions) (ModelDownloadPage, error)
	ListAdminDownloadCandidates(category string) ([]ModelDownloadResp, error)
	GetDownload(id uint) (*ModelDownloadResp, error)
	GetDownloadLogs(id uint) (string, error)
	RetryDownload(id uint) (*ModelDownloadResp, error)
	PauseDownload(id uint) (*ModelDownloadResp, error)
	ResumeDownload(id uint) (*ModelDownloadResp, error)
	DeleteDownload(id uint) (string, error)
}

// NewModelDownloadClient returns the default model download client.
func NewModelDownloadClient(baseURL, token string) ModelDownloadClient {
	return NewClient(baseURL).SetToken(token)
}

// CreateModelDownloadReq is the request body for creating a model or dataset download task.
type CreateModelDownloadReq struct {
	Name     string `json:"name"`
	Revision string `json:"revision,omitempty"`
	Source   string `json:"source,omitempty"`
	Category string `json:"category"`
	Token    string `json:"token,omitempty"`
}

// ModelDownloadResp mirrors the platform model download task summary.
type ModelDownloadResp struct {
	ID              uint       `json:"id"`
	Name            string     `json:"name"`
	Source          string     `json:"source"`
	Category        string     `json:"category"`
	Revision        string     `json:"revision"`
	Path            string     `json:"path"`
	SizeBytes       int64      `json:"sizeBytes"`
	DownloadedBytes int64      `json:"downloadedBytes"`
	DownloadSpeed   string     `json:"downloadSpeed"`
	Status          string     `json:"status"`
	Message         string     `json:"message"`
	JobName         string     `json:"jobName"`
	CreatorID       uint       `json:"creatorId"`
	ReferenceCount  int        `json:"referenceCount"`
	RequesterCount  int        `json:"requesterCount"`
	Requesters      []UserInfo `json:"requesters"`
	Relation        string     `json:"relation"`
	CreatedAt       time.Time  `json:"createdAt"`
	UpdatedAt       time.Time  `json:"updatedAt"`
	SourceUpdatedAt *time.Time `json:"sourceUpdatedAt"`
	UserInfo        UserInfo   `json:"userInfo"`
	CanManage       bool       `json:"canManage"`
	CanDelete       bool       `json:"canDelete"`
	CanViewLogs     bool       `json:"canViewLogs"`
	SourceURL       string     `json:"sourceUrl"`
	DisplayName     string     `json:"displayName"`
	License         string     `json:"license"`
	Task            string     `json:"task"`
	Library         string     `json:"library"`
	ModelType       string     `json:"modelType"`
	ParameterCount  int64      `json:"parameterCount"`
	SourceCreatedAt *time.Time `json:"sourceCreatedAt"`
}

// ModelDownloadListOptions contains server-side pagination and filters for
// model and dataset download tasks.
type ModelDownloadListOptions struct {
	ListOptions
	Category    string
	Status      string
	Search      string
	SkipSummary bool
}

// ModelDownloadPage is one page of download tasks and the backend's
// category-scoped status summary.
type ModelDownloadPage struct {
	Page[ModelDownloadResp]
	Summary map[string]int64 `json:"summary"`
}

// CreateDownload submits a model or dataset download task.
func (c *Client) CreateDownload(req CreateModelDownloadReq) (*ModelDownloadResp, string, error) {
	var result Response[ModelDownloadResp]

	resp, err := c.httpClient.R().
		SetBody(&req).
		SetSuccessResult(&result).
		SetErrorResult(&result).
		Post(ModelDownloadCreatePath)
	if err != nil {
		return nil, "", &NetworkError{Cause: err}
	}

	status := resp.GetStatusCode()
	if !resp.IsSuccessState() {
		return nil, "", &RequestError{
			HTTPStatus: status,
			CraterCode: result.Code,
			Msg:        result.Message,
		}
	}

	if result.Code != 0 {
		return nil, "", &RequestError{
			HTTPStatus: status,
			CraterCode: result.Code,
			Msg:        result.Message,
		}
	}

	return &result.Data, result.Message, nil
}

func (c *Client) ListAdminDownloadPage(opts ModelDownloadListOptions) (ModelDownloadPage, error) {
	opts.SkipSummary = true
	return c.listDownloadPage(AdminModelDLPfx+"/models/downloads", opts)
}

func (c *Client) ListAdminDownloadCandidates(category string) ([]ModelDownloadResp, error) {
	params := map[string]string{"category": category}
	page, err := fetchResourceList(c, AdminModelDLPfx+"/models/downloads", params, nil,
		func(download ModelDownloadResp) uint { return download.ID }, "")
	if err != nil {
		return nil, err
	}
	if page.Items == nil {
		return nil, page.validationError("invalid download list: expected an array")
	}
	sortDownloads(page.Items)
	return page.Items, nil
}

// FetchAllDownloadPages traverses immutable IDs and restores the download display order.
// Progress updates cannot move an ID across offsets. Changes in membership can still
// invalidate an offset read, and observed total or ID inconsistencies are errors.
func FetchAllDownloadPages(
	options ModelDownloadListOptions,
	fetch func(ModelDownloadListOptions) (ModelDownloadPage, error),
) (ModelDownloadPage, error) {
	options.ListOptions = options.ListOptions.Normalize()
	traversal := options.ListOptions
	traversal.Sort = "-id"
	var total int64
	var lastID uint
	var pageSize int
	summary := map[string]int64{}
	items, err := FetchAllPages(traversal, func(current ListOptions) (Page[ModelDownloadResp], error) {
		next := options
		next.ListOptions = current
		next.SkipSummary = options.SkipSummary || current.Page > 1
		page, err := fetch(next)
		if err != nil {
			return Page[ModelDownloadResp]{}, err
		}
		if current.Page == 1 {
			total = page.Total
			pageSize = page.PageSize
			if page.Summary != nil {
				summary = page.Summary
			}
		} else if page.Total != total {
			return Page[ModelDownloadResp]{}, page.validationError("download list total changed from %d to %d on page %d; retry the command",
				total, page.Total, current.Page)
		}
		for _, item := range page.Items {
			if item.ID == 0 || (lastID != 0 && item.ID >= lastID) {
				return Page[ModelDownloadResp]{}, page.validationError("download list page %d returned invalid, duplicate or out-of-order ID %d",
					current.Page, item.ID)
			}
			lastID = item.ID
		}
		return page.Page, nil
	})
	if err != nil {
		return ModelDownloadPage{}, err
	}
	sortDownloads(items)
	return ModelDownloadPage{
		Page:    Page[ModelDownloadResp]{Items: items, Total: total, Page: 1, PageSize: pageSize},
		Summary: summary,
	}, nil
}

func sortDownloads(items []ModelDownloadResp) {
	slices.SortFunc(items, func(a, b ModelDownloadResp) int {
		if order := b.UpdatedAt.Compare(a.UpdatedAt); order != 0 {
			return order
		}
		return cmp.Compare(b.ID, a.ID)
	})
}

// ListDownloadPage lists one server-side page of model or dataset download
// tasks for the active user.
func (c *Client) ListDownloadPage(opts ModelDownloadListOptions) (ModelDownloadPage, error) {
	return c.listDownloadPage(ModelDownloadListPath, opts)
}

func (c *Client) listDownloadPage(path string, opts ModelDownloadListOptions) (ModelDownloadPage, error) {
	opts.ListOptions = opts.ListOptions.Normalize()
	var result Response[json.RawMessage]
	resp, err := c.httpClient.R().
		SetSuccessResult(&result).
		SetErrorResult(&result).
		SetQueryParamsFromValues(modelDownloadListValues(opts)).
		Get(path)
	if err := errorFromRequest(resp, err, result.Code, result.Message); err != nil {
		return ModelDownloadPage{}, err
	}
	var data struct {
		pageResponse[ModelDownloadResp]
		Summary map[string]int64 `json:"summary"`
	}
	facts := result.pageFacts(resp.GetStatusCode())
	if err := json.Unmarshal(result.Data, &data); err != nil {
		return ModelDownloadPage{}, facts.validationError("invalid download list response: %s", err)
	}
	for _, item := range data.Items {
		if item.ID == 0 {
			return ModelDownloadPage{}, facts.validationError("invalid download list response: item has no valid id")
		}
	}
	page, err := data.validated(opts.ListOptions, facts)
	if err != nil {
		return ModelDownloadPage{}, err
	}
	if data.Summary == nil {
		data.Summary = map[string]int64{}
	}
	return ModelDownloadPage{Page: page, Summary: data.Summary}, nil
}

func modelDownloadListValues(opts ModelDownloadListOptions) url.Values {
	values := opts.ListOptions.Values()
	if opts.Category != "" {
		values.Set("category", opts.Category)
	}
	if opts.Status != "" {
		values.Set("status", opts.Status)
	}
	if opts.Search != "" {
		values.Set("search", opts.Search)
	}
	if opts.SkipSummary {
		values.Set("include_summary", "false")
	}
	return values
}

// GetDownload returns one download task by id.
func (c *Client) GetDownload(id uint) (*ModelDownloadResp, error) {
	var result Response[ModelDownloadResp]
	resp, err := c.httpClient.R().
		SetSuccessResult(&result).
		SetErrorResult(&result).
		Get(downloadItemPath(id))
	if err := errorFromRequest(resp, err, result.Code, result.Message); err != nil {
		return nil, err
	}
	return &result.Data, nil
}

// GetDownloadLogs returns the current logs for one download task.
func (c *Client) GetDownloadLogs(id uint) (string, error) {
	var result Response[string]
	resp, err := c.httpClient.R().
		SetSuccessResult(&result).
		SetErrorResult(&result).
		Get(downloadItemPath(id) + "/logs")
	if err := errorFromRequest(resp, err, result.Code, result.Message); err != nil {
		return "", err
	}
	return result.Data, nil
}

// RetryDownload retries a failed download task.
func (c *Client) RetryDownload(id uint) (*ModelDownloadResp, error) {
	return c.postDownloadAction(id, "retry")
}

// PauseDownload pauses a downloading task.
func (c *Client) PauseDownload(id uint) (*ModelDownloadResp, error) {
	return c.postDownloadAction(id, "pause")
}

// ResumeDownload resumes a paused download task.
func (c *Client) ResumeDownload(id uint) (*ModelDownloadResp, error) {
	return c.postDownloadAction(id, "resume")
}

// DeleteDownload removes the active user's association with a download task.
func (c *Client) DeleteDownload(id uint) (string, error) {
	var result Response[string]
	resp, err := c.httpClient.R().
		SetSuccessResult(&result).
		SetErrorResult(&result).
		Delete(downloadItemPath(id))
	if err != nil {
		return "", &NetworkError{Cause: err}
	}
	if err := errorFromResponse(resp, result.Code, result.Message); err != nil {
		return "", err
	}
	return result.Data, nil
}

func (c *Client) postDownloadAction(id uint, action string) (*ModelDownloadResp, error) {
	var result Response[ModelDownloadResp]
	resp, err := c.httpClient.R().
		SetBody(map[string]interface{}{}).
		SetSuccessResult(&result).
		SetErrorResult(&result).
		Post(downloadItemPath(id) + "/" + action)
	if err != nil {
		return nil, &NetworkError{Cause: err}
	}
	if err := errorFromResponse(resp, result.Code, result.Message); err != nil {
		return nil, err
	}
	return &result.Data, nil
}

func downloadItemPath(id uint) string {
	return fmt.Sprintf("%s/%d", ModelDownloadListPath, id)
}
