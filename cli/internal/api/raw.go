package api

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/imroc/req/v3"
)

type RawClient interface {
	GetRaw(path string, params map[string]string) (interface{}, error)
	GetRawString(path string, params map[string]string) (string, error)
}

func (c *Client) rawRequest(params map[string]string) *req.Request {
	req := c.httpClient.R()
	for key, value := range params {
		if value != "" {
			req.SetQueryParam(key, value)
		}
	}
	return req
}

func (c *Client) GetRaw(path string, params map[string]string) (interface{}, error) {
	var result Response[rawValue]
	resp, err := c.rawRequest(params).
		SetSuccessResult(&result).
		SetErrorResult(&result).
		Get(path)
	if err := errorFromRequest(resp, err, result.Code, result.Message); err != nil {
		return nil, err
	}
	return result.Data.value, nil
}

func (c *Client) GetRawString(path string, params map[string]string) (string, error) {
	var result Response[string]
	resp, err := c.rawRequest(params).
		SetSuccessResult(&result).
		SetErrorResult(&result).
		Get(path)
	if err := errorFromRequest(resp, err, result.Code, result.Message); err != nil {
		return "", err
	}
	return result.Data, nil
}

func UintPath(v uint) string {
	return strconv.FormatUint(uint64(v), 10)
}

func NamedPath(prefix, name, suffix string) string {
	if suffix == "" {
		return fmt.Sprintf("%s/%s", prefix, name)
	}
	return fmt.Sprintf("%s/%s/%s", prefix, name, suffix)
}

// rawResource retains all fields, including integer IDs above JSON float precision.
type rawResource map[string]interface{}

type rawValue struct{ value any }

func decodeRawJSON(data []byte, target any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	return decoder.Decode(target)
}

func (value *rawValue) UnmarshalJSON(data []byte) error {
	return decodeRawJSON(data, &value.value)
}

func (resource *rawResource) UnmarshalJSON(data []byte) error {
	return decodeRawJSON(data, (*map[string]interface{})(resource))
}

func (resource rawResource) id() uint64 {
	number, _ := resource["id"].(json.Number)
	id, err := strconv.ParseUint(number.String(), 10, 64)
	if err != nil {
		return 0
	}
	return id
}

func (c *Client) GetRawPages(path string, params map[string]string) ([]interface{}, error) {
	resources, err := FetchAllResourcePages(ListOptions{PageSize: 200}, rawResource.id, func(options ListOptions) (Page[rawResource], error) {
		return fetchListPage[rawResource](c, path, params, options)
	})
	if err != nil {
		return nil, err
	}
	items := make([]interface{}, len(resources))
	for i, resource := range resources {
		items[i] = map[string]interface{}(resource)
	}
	return items, nil
}
