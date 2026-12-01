package api

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"time"
)

// ModelDownloadClient handles model and dataset download task APIs.
type ModelDownloadClient interface {
	CreateDownload(req CreateModelDownloadReq) (*ModelDownloadResp, string, error)
	ListDownloads(category string) ([]ModelDownloadResp, error)
	ListDownloadPage(opts ModelDownloadListOptions) (ModelDownloadPage, error)
	ListAdminDownloads() ([]ModelDownloadResp, error)
	ListAdminDownloadPage(opts ListOptions) (ModelDownloadPage, error)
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

func (c *Client) ListDownloads(category string) ([]ModelDownloadResp, error) {
	return c.listDownloads(ModelDownloadListPath, ModelDownloadListOptions{Category: category})
}

func (c *Client) ListAdminDownloads() ([]ModelDownloadResp, error) {
	return c.listDownloads(AdminModelDLPfx+"/models/downloads", ModelDownloadListOptions{})
}

func (c *Client) ListAdminDownloadPage(opts ListOptions) (ModelDownloadPage, error) {
	return c.listDownloadPage(AdminModelDLPfx+"/models/downloads", ModelDownloadListOptions{ListOptions: opts, SkipSummary: true})
}

func (c *Client) listDownloads(path string, options ModelDownloadListOptions) ([]ModelDownloadResp, error) {
	options.PageSize = 200
	options.SkipSummary = true
	page, err := FetchAllDownloadPages(options, func(next ModelDownloadListOptions) (ModelDownloadPage, error) {
		return c.listDownloadPage(path, next)
	})
	return page.Items, err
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
	slices.SortFunc(items, func(a, b ModelDownloadResp) int {
		if order := b.UpdatedAt.Compare(a.UpdatedAt); order != 0 {
			return order
		}
		return cmp.Compare(b.ID, a.ID)
	})
	return ModelDownloadPage{
		Page:    Page[ModelDownloadResp]{Items: items, Total: total, Page: 1, PageSize: options.PageSize},
		Summary: summary,
	}, nil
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
	facts := result.pageFacts(resp.GetStatusCode())
	page, err := decodeDownloadPage(result.Data, opts)
	if err != nil {
		return ModelDownloadPage{}, facts.validationError("%s", err)
	}
	page.pageResponseFacts = facts
	return page, nil
}

func decodeDownloadPage(raw json.RawMessage, opts ModelDownloadListOptions) (ModelDownloadPage, error) {
	var data struct {
		Items    []ModelDownloadResp `json:"items"`
		Total    *int64              `json:"total"`
		Page     json.RawMessage     `json:"page"`
		PageSize json.RawMessage     `json:"page_size"`
		Summary  map[string]int64    `json:"summary"`
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return ModelDownloadPage{}, fmt.Errorf("invalid download list response: %w", err)
	}
	if data.Items == nil || data.Total == nil || *data.Total < int64(len(data.Items)) {
		return ModelDownloadPage{}, errors.New("invalid download list response: missing items or invalid total")
	}
	for _, item := range data.Items {
		if item.ID == 0 {
			return ModelDownloadPage{}, errors.New("invalid download list response: item has no valid id")
		}
	}
	page := Page[ModelDownloadResp]{Items: data.Items, Total: *data.Total}
	if json.Unmarshal(data.Page, &page.Page) != nil || json.Unmarshal(data.PageSize, &page.PageSize) != nil ||
		page.Page < 1 || page.PageSize < 1 {
		return ModelDownloadPage{}, errors.New("invalid download list response: page and page_size must be positive integers")
	}
	if page.Page != opts.Page {
		return ModelDownloadPage{}, fmt.Errorf("invalid download list response: requested page %d, received page %d", opts.Page, page.Page)
	}
	if page.PageSize != opts.PageSize {
		return ModelDownloadPage{}, fmt.Errorf("invalid download list response: requested page_size %d, received page_size %d", opts.PageSize, page.PageSize)
	}
	if len(page.Items) > page.PageSize {
		return ModelDownloadPage{}, errors.New("invalid download list response: item count exceeds page_size")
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
	if err != nil {
		return nil, &NetworkError{Cause: err}
	}
	if err := errorFromResponse(resp, result.Code, result.Message); err != nil {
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
	if err != nil {
		return "", &NetworkError{Cause: err}
	}
	if err := errorFromResponse(resp, result.Code, result.Message); err != nil {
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
