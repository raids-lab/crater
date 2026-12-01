package api

import (
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
)

// DefaultCLIPageSize keeps interactive list output compact unless callers opt in to more rows.
const DefaultCLIPageSize = 15

// MaxPageRequests bounds complete-list reads when totals or continue tokens
// keep advancing without ever reaching a terminal page.
const MaxPageRequests = 10000

type Page[T any] struct {
	Items    []T   `json:"items"`
	Total    int64 `json:"total"`
	Page     int   `json:"page"`
	PageSize int   `json:"page_size"`

	// Keep transport details off the wire when a Page is encoded again.
	pageResponseFacts
}

type pageResponseFacts struct {
	status  int
	code    int
	message string
}

func (response Response[T]) pageFacts(status int) pageResponseFacts {
	return pageResponseFacts{status: status, code: response.Code, message: response.Message}
}

func (facts pageResponseFacts) validationError(format string, args ...any) error {
	err := fmt.Errorf(format, args...)
	if facts.status == 0 {
		return err
	}
	return &RequestError{HTTPStatus: facts.status, CraterCode: facts.code, Msg: facts.message, Detail: err.Error()}
}

// pageResponse is the wire format for requests that explicitly ask for pagination.
// Keep the non-paginated clients on their own historical response types.
type pageResponse[T any] struct {
	Page[T]
}

func (response *pageResponse[T]) UnmarshalJSON(data []byte) error {
	var wire struct {
		Items    []T    `json:"items"`
		Total    *int64 `json:"total"`
		Page     int    `json:"page"`
		PageSize int    `json:"page_size"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return fmt.Errorf("invalid paginated list response: %w", err)
	}
	if wire.Items == nil || wire.Total == nil || *wire.Total < int64(len(wire.Items)) {
		return fmt.Errorf("invalid paginated list response: missing items or invalid total")
	}
	if wire.Page < 1 || wire.PageSize < 1 || len(wire.Items) > wire.PageSize {
		return fmt.Errorf("invalid paginated list response: invalid page, page_size or item count")
	}
	response.Page = Page[T]{Items: wire.Items, Total: *wire.Total, Page: wire.Page, PageSize: wire.PageSize}
	return nil
}

type ListOptions struct {
	Page     int
	PageSize int
	Sort     string
	AllPages bool
}

func (options ListOptions) Normalize() ListOptions {
	if options.Page < 1 {
		options.Page = 1
	}
	if options.PageSize < 1 {
		options.PageSize = DefaultCLIPageSize
	}
	return options
}

func (options ListOptions) Values() url.Values {
	options = options.Normalize()
	values := url.Values{
		"page":      {strconv.Itoa(options.Page)},
		"page_size": {strconv.Itoa(options.PageSize)},
	}
	if options.Sort != "" {
		values.Set("sort", options.Sort)
	}
	return values
}

func FetchAllPages[T any](
	options ListOptions,
	fetch func(ListOptions) (Page[T], error),
) ([]T, error) {
	options = options.Normalize()
	options.Page = 1
	items := make([]T, 0)
	pageRequests := 0
	pageSize := 0
	for {
		page, err := fetch(options)
		if err != nil {
			return nil, err
		}
		pageRequests++
		if page.Page != options.Page {
			return nil, page.validationError("fetch all pages: requested page %d, received page %d", options.Page, page.Page)
		}
		if page.PageSize < 1 || (pageSize != 0 && page.PageSize != pageSize) {
			return nil, page.validationError("fetch all pages: invalid or changing page_size on page %d", options.Page)
		}
		pageSize = page.PageSize
		if page.Total < 0 || len(page.Items) > pageSize {
			return nil, page.validationError("fetch all pages: invalid total or item count on page %d", options.Page)
		}
		collected := int64(len(items)) + int64(len(page.Items))
		if collected > page.Total {
			return nil, page.validationError("fetch all pages: collected %d items, exceeding reported total %d on page %d", collected, page.Total, options.Page)
		}
		if len(page.Items) == 0 {
			if collected == page.Total {
				return items, nil
			}
			return nil, page.validationError(
				"fetch all pages: page %d was empty after collecting %d of %d reported items",
				options.Page,
				len(items),
				page.Total,
			)
		}
		items = append(items, page.Items...)
		if collected == page.Total {
			return items, nil
		}
		// Offset pages must be full until the reported total is reached. Moving
		// past a short intermediate page would skip records in the next offset.
		if len(page.Items) < pageSize {
			return nil, page.validationError("fetch all pages: short page %d after collecting %d of %d reported items", options.Page, collected, page.Total)
		}
		if pageRequests >= MaxPageRequests {
			return nil, page.validationError("fetch all pages: exceeded maximum of %d page requests", MaxPageRequests)
		}
		options.Page++
	}
}

// FetchAllResourcePages guards complete resource lists against observable offset drift.
func FetchAllResourcePages[T any, K comparable](options ListOptions, key func(T) K, fetch func(ListOptions) (Page[T], error)) ([]T, error) {
	seen := make(map[K]struct{})
	var zero K
	var total int64
	return FetchAllPages(options, func(next ListOptions) (Page[T], error) {
		page, err := fetch(next)
		if err != nil {
			return Page[T]{}, err
		}
		if next.Page > 1 && page.Total != total {
			return Page[T]{}, page.validationError("resource count changed from %d to %d on page %d; retry the command", total, page.Total, next.Page)
		}
		total = page.Total
		for _, item := range page.Items {
			id := key(item)
			if id == zero {
				return Page[T]{}, page.validationError("invalid resource ID on page %d", next.Page)
			}
			if _, ok := seen[id]; ok {
				return Page[T]{}, page.validationError("duplicate resource ID %v on page %d; retry the command", id, next.Page)
			}
			seen[id] = struct{}{}
		}
		return page, nil
	})
}

func fetchAllListPages[T any, K comparable](client *Client, path, sort string, key func(T) K) ([]T, error) {
	params := map[string]string{"sort": sort}
	return FetchAllResourcePages(ListOptions{PageSize: 200}, key, func(options ListOptions) (Page[T], error) {
		return fetchListPage[T](client, path, params, options)
	})
}

func fetchListPage[T any](client *Client, path string, params map[string]string, options ListOptions) (Page[T], error) {
	options = options.Normalize()
	values := make(map[string]string, len(params)+2)
	for key, value := range params {
		values[key] = value
	}
	values["page"] = strconv.Itoa(options.Page)
	values["page_size"] = strconv.Itoa(options.PageSize)
	result, status, err := client.fetchListData(path, values)
	if err != nil {
		return Page[T]{}, err
	}
	return decodeListPage[T](result, status, options)
}

func decodeListPage[T any](result Response[json.RawMessage], status int, options ListOptions) (Page[T], error) {
	facts := result.pageFacts(status)
	var data pageResponse[T]
	if err := data.UnmarshalJSON(result.Data); err != nil {
		return Page[T]{}, facts.validationError("%s", err)
	}
	if data.Page.Page != options.Page || data.Page.PageSize > options.PageSize {
		return Page[T]{}, facts.validationError("invalid pagination metadata: requested page %d (size %d), received page %d (size %d)",
			options.Page, options.PageSize, data.Page.Page, data.Page.PageSize)
	}
	data.Page.pageResponseFacts = facts
	return data.Page, nil
}

func (client *Client) fetchListData(path string, params map[string]string) (Response[json.RawMessage], int, error) {
	var result Response[json.RawMessage]
	response, err := client.rawRequest(params).SetSuccessResult(&result).SetErrorResult(&result).Get(path)
	if err := errorFromRequest(response, err, result.Code, result.Message); err != nil {
		return Response[json.RawMessage]{}, 0, err
	}
	return result, response.GetStatusCode(), nil
}
