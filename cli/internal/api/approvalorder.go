package api

import (
	"fmt"
	"net/url"
	"time"
)

type ApprovalOrderClient interface {
	ListMyJobOrders() ([]ApprovalOrder, error)
	GetApprovalOrder(id uint, admin bool) (*ApprovalOrder, error)
	ListApprovalOrdersByName(name, orderType string) ([]ApprovalOrder, error)
	CreateApprovalOrder(req ApprovalOrderRequest) (string, error)
	UpdateApprovalOrder(id uint, req ApprovalOrderRequest) (string, error)
	ReviewApprovalOrder(id uint, req ApprovalOrderReviewRequest) (string, error)
	DeleteApprovalOrder(id uint) (string, error)
	CheckApprovalOrders() (string, error)
	ApproveJobOrder(id uint, req ApproveJobOrderRequest) (*ApproveJobOrderResult, error)
}

type ApprovalOrderContent struct {
	ApprovalOrderTypeID         uint             `json:"approvalorderTypeID"`
	ApprovalOrderReason         string           `json:"approvalorderReason"`
	ApprovalOrderExtensionHours uint             `json:"approvalorderExtensionHours"`
	ApprovedLock                *ApprovedJobLock `json:"approvedLock,omitempty"`
}

type ApprovalUserInfo struct {
	Username string `json:"username"`
	Nickname string `json:"nickname"`
}

type ApprovalOrder struct {
	ID          uint                 `json:"id"`
	Name        string               `json:"name"`
	Type        string               `json:"type"`
	Status      string               `json:"status"`
	Content     ApprovalOrderContent `json:"content"`
	ReviewNotes string               `json:"reviewNotes"`
	CreatedAt   time.Time            `json:"createdAt"`
	ReviewedAt  *time.Time           `json:"reviewedAt,omitempty"`
	CreatorID   uint                 `json:"creatorID"`
	Creator     ApprovalUserInfo     `json:"creator"`
	ReviewerID  uint                 `json:"reviewerID"`
	Reviewer    ApprovalUserInfo     `json:"reviewer"`
}

type ApprovalOrderRequest struct {
	Name           string `json:"name"`
	Type           string `json:"type"`
	Status         string `json:"status,omitempty"`
	TypeID         uint   `json:"approvalorderTypeID"`
	Reason         string `json:"approvalOrderReason"`
	ExtensionHours uint   `json:"approvalOrderExtensionHours"`
}

type ApprovalOrderReviewRequest struct {
	Status      string `json:"status"`
	ReviewNotes string `json:"reviewNotes,omitempty"`
}

type ApprovedJobLock struct {
	IsPermanent     bool      `json:"isPermanent"`
	DurationMinutes int64     `json:"durationMinutes,omitempty"`
	LockedUntil     time.Time `json:"lockedUntil"`
}

type JobOrderLockRequest struct {
	IsPermanent bool `json:"isPermanent"`
	Days        int  `json:"days"`
	Hours       int  `json:"hours"`
	Minutes     int  `json:"minutes"`
}

type ApproveJobOrderRequest struct {
	Lock        *JobOrderLockRequest `json:"lock,omitempty"`
	ReviewNotes string               `json:"reviewNotes,omitempty"`
}

type ApproveJobOrderResult struct {
	Message      string          `json:"message"`
	LockMessage  string          `json:"lockMessage"`
	ApprovedLock ApprovedJobLock `json:"approvedLock"`
}

func (c *Client) ListMyJobOrders() ([]ApprovalOrder, error) {
	params := map[string]string{"type": "job", "sort": "-createdAt"}
	page, err := fetchResourceList(c, ApprovalOrderPrefix, params, nil, func(order ApprovalOrder) uint { return order.ID }, "")
	return page.Items, err
}

func (c *Client) ListApprovalOrderPage(admin bool, options *ListOptions, status, orderType string) (Page[ApprovalOrder], error) {
	path := ApprovalOrderPrefix
	if admin {
		path = AdminApprovalPrefix
	}
	params := map[string]string{"status": status, "type": orderType}
	if options == nil || options.AllPages {
		// Read by immutable creation order while collecting. The command restores
		// lifecycle order after the last page, as status can change between reads.
		params["sort"] = "-createdAt"
	}
	return fetchResourceList(c, path, params, options, func(order ApprovalOrder) uint { return order.ID }, "")
}

func (c *Client) GetApprovalOrder(id uint, admin bool) (*ApprovalOrder, error) {
	prefix := ApprovalOrderPrefix
	if admin {
		prefix = AdminApprovalPrefix
	}
	var result Response[ApprovalOrder]
	resp, err := c.httpClient.R().SetSuccessResult(&result).SetErrorResult(&result).Get(fmt.Sprintf("%s/%d", prefix, id))
	if err := errorFromRequest(resp, err, result.Code, result.Message); err != nil {
		return nil, err
	}
	return &result.Data, nil
}

func (c *Client) ListApprovalOrdersByName(name, orderType string) ([]ApprovalOrder, error) {
	var result Response[[]ApprovalOrder]
	req := c.httpClient.R().SetSuccessResult(&result).SetErrorResult(&result)
	if orderType != "" {
		req.SetQueryParam("type", orderType)
	}
	resp, err := req.Get(ApprovalOrderPrefix + "/name/" + url.PathEscape(name))
	if err := errorFromRequest(resp, err, result.Code, result.Message); err != nil {
		return nil, err
	}
	return result.Data, nil
}

func (c *Client) CreateApprovalOrder(req ApprovalOrderRequest) (string, error) {
	var result Response[string]
	resp, err := c.httpClient.R().SetBody(&req).SetSuccessResult(&result).SetErrorResult(&result).Post(ApprovalOrderPrefix)
	if err != nil {
		return "", &NetworkError{Cause: err}
	}
	if err := errorFromResponse(resp, result.Code, result.Message); err != nil {
		return "", err
	}
	return result.Data, nil
}

func (c *Client) UpdateApprovalOrder(id uint, req ApprovalOrderRequest) (string, error) {
	var result Response[string]
	resp, err := c.httpClient.R().SetBody(&req).SetSuccessResult(&result).SetErrorResult(&result).Put(fmt.Sprintf("%s/%d", ApprovalOrderPrefix, id))
	if err != nil {
		return "", &NetworkError{Cause: err}
	}
	if err := errorFromResponse(resp, result.Code, result.Message); err != nil {
		return "", err
	}
	return result.Data, nil
}

func (c *Client) ReviewApprovalOrder(id uint, req ApprovalOrderReviewRequest) (string, error) {
	var result Response[string]
	resp, err := c.httpClient.R().SetBody(&req).SetSuccessResult(&result).SetErrorResult(&result).Put(fmt.Sprintf("%s/%d/review", AdminApprovalPrefix, id))
	if err != nil {
		return "", &NetworkError{Cause: err}
	}
	if err := errorFromResponse(resp, result.Code, result.Message); err != nil {
		return "", err
	}
	return result.Data, nil
}

func (c *Client) DeleteApprovalOrder(id uint) (string, error) {
	var result Response[string]
	resp, err := c.httpClient.R().SetSuccessResult(&result).SetErrorResult(&result).Delete(fmt.Sprintf("%s/%d", ApprovalOrderPrefix, id))
	if err != nil {
		return "", &NetworkError{Cause: err}
	}
	if err := errorFromResponse(resp, result.Code, result.Message); err != nil {
		return "", err
	}
	return result.Data, nil
}

func (c *Client) CheckApprovalOrders() (string, error) {
	var result Response[string]
	resp, err := c.httpClient.R().SetSuccessResult(&result).SetErrorResult(&result).Put(AdminApprovalPrefix + "/check")
	if err != nil {
		return "", &NetworkError{Cause: err}
	}
	if err := errorFromResponse(resp, result.Code, result.Message); err != nil {
		return "", err
	}
	return result.Data, nil
}

func (c *Client) ApproveJobOrder(id uint, req ApproveJobOrderRequest) (*ApproveJobOrderResult, error) {
	var result Response[ApproveJobOrderResult]
	path := fmt.Sprintf("%s/%d/approve-and-lock", AdminApprovalPrefix, id)
	resp, err := c.httpClient.R().SetBody(&req).SetSuccessResult(&result).SetErrorResult(&result).Put(path)
	if err != nil {
		return nil, &NetworkError{Cause: err}
	}
	if err := errorFromResponse(resp, result.Code, result.Message); err != nil {
		return nil, err
	}
	return &result.Data, nil
}
