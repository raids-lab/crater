package api

import (
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"strconv"
)

type OperationLogs struct {
	Items []json.RawMessage `json:"items"`
	Total int64             `json:"total"`
}

// GetOperationLogs reads one logical page in one request. For large pages the
// route's existing limit parameter avoids moving offsets during active writes.
func (c *Client) GetOperationLogs(page, limit int, params map[string]string) (OperationLogs, error) {
	if page < 1 || limit < 1 || page > math.MaxInt/limit {
		return OperationLogs{}, fmt.Errorf("invalid operation log page or limit")
	}

	const maximumPageSize = 200
	legacyLimit := limit > maximumPageSize
	values := make(map[string]string, len(params)+2)
	maps.Copy(values, params)
	values["page"] = strconv.Itoa(page)
	if legacyLimit {
		values["limit"] = strconv.Itoa(limit)
	} else {
		values["page_size"] = strconv.Itoa(limit)
	}
	data, status, err := c.fetchListData(AdminOperationLogs, values)
	if err != nil {
		return OperationLogs{}, err
	}

	var logs OperationLogs
	if legacyLimit {
		var response struct {
			Items []json.RawMessage `json:"items"`
			Total *int64            `json:"total"`
		}
		if err := json.Unmarshal(data, &response); err != nil {
			return OperationLogs{}, &RequestError{HTTPStatus: status, Msg: "invalid operation log list response: " + err.Error()}
		}
		if response.Items == nil || response.Total == nil || *response.Total < 0 {
			return OperationLogs{}, &RequestError{HTTPStatus: status, Msg: "invalid operation log list response: missing items or invalid total"}
		}
		logs = OperationLogs{Items: response.Items, Total: *response.Total}
	} else {
		result, err := decodeListPage[json.RawMessage](data, status, ListOptions{Page: page, PageSize: limit})
		if err != nil {
			return OperationLogs{}, err
		}
		if result.PageSize != limit {
			return OperationLogs{}, &RequestError{
				HTTPStatus: status,
				Msg:        fmt.Sprintf("invalid pagination metadata for operation logs page %d", page),
			}
		}
		logs = OperationLogs{Items: result.Items, Total: result.Total}
	}
	offset := int64((page - 1) * limit)
	expected := int(min(int64(limit), max(0, logs.Total-offset)))
	if len(logs.Items) != expected {
		return OperationLogs{}, &RequestError{
			HTTPStatus: status,
			Msg:        fmt.Sprintf("incomplete operation logs page %d: received %d items, expected %d", page, len(logs.Items), expected),
		}
	}
	return logs, nil
}
