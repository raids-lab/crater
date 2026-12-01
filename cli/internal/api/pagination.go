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
	Items    []T    `json:"items"`
	Total    *int64 `json:"total"`
	Page     int    `json:"page"`
	PageSize int    `json:"page_size"`
}

func (wire pageResponse[T]) validated(options ListOptions, facts pageResponseFacts) (Page[T], error) {
	if wire.Items == nil || wire.Total == nil || *wire.Total < int64(len(wire.Items)) {
		return Page[T]{}, facts.validationError("invalid paginated list response: missing items or invalid total")
	}
	if wire.Page < 1 || wire.PageSize < 1 {
		return Page[T]{}, facts.validationError("invalid paginated list response: page and page_size must be positive integers")
	}
	if len(wire.Items) > wire.PageSize {
		return Page[T]{}, facts.validationError("invalid paginated list response: item count exceeds page_size")
	}
	if wire.Page != options.Page || wire.PageSize > options.PageSize {
		return Page[T]{}, facts.validationError("invalid pagination metadata: requested page %d (size %d), received page %d (size %d)",
			options.Page, options.PageSize, wire.Page, wire.PageSize)
	}
	// Compare before multiplying so large page numbers cannot overflow.
	pageIndex, pageSize := int64(wire.Page-1), int64(wire.PageSize)
	var expected int64
	if pageIndex <= *wire.Total/pageSize {
		expected = min(pageSize, *wire.Total-pageIndex*pageSize)
	}
	if int64(len(wire.Items)) > expected {
		return Page[T]{}, facts.validationError("invalid paginated list response: items extend past total")
	}
	if int64(len(wire.Items)) < expected {
		return Page[T]{}, facts.validationError("invalid paginated list response: page %d has %d items, expected %d", wire.Page, len(wire.Items), expected)
	}
	return Page[T]{Items: wire.Items, Total: *wire.Total, Page: wire.Page, PageSize: wire.PageSize, pageResponseFacts: facts}, nil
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
		return page, checkResourceIDs(page, seen, key)
	})
}

func checkResourceIDs[T any, K comparable](page Page[T], seen map[K]struct{}, key func(T) K) error {
	var zero K
	for _, item := range page.Items {
		id := key(item)
		if id == zero {
			return page.validationError("invalid resource ID on page %d", page.Page)
		}
		if _, ok := seen[id]; ok {
			return page.validationError("duplicate resource ID %v on page %d; retry the command", id, page.Page)
		}
		seen[id] = struct{}{}
	}
	return nil
}

// Passing nil requests the route's complete legacy representation in one read.
// Commands use it when local-only predicates require the entire candidate set.
func fetchResourceList[T any, K comparable](client *Client, path string, params map[string]string, options *ListOptions, key func(T) K, legacyField string) (Page[T], error) {
	if options == nil {
		result, status, err := client.fetchListData(path, params)
		if err != nil {
			return Page[T]{}, err
		}
		data := result.Data
		facts := result.pageFacts(status)
		if legacyField != "" {
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(data, &fields); err != nil || fields[legacyField] == nil {
				return Page[T]{}, facts.validationError("invalid complete list: missing %s", legacyField)
			}
			data = fields[legacyField]
		}
		var items []T
		if err := json.Unmarshal(data, &items); err != nil {
			return Page[T]{}, facts.validationError("invalid complete list response: %s", err)
		}
		if legacyField != "" && items == nil {
			return Page[T]{}, facts.validationError("invalid complete list: %s must be an array", legacyField)
		}
		page := Page[T]{Items: items, Total: int64(len(items)), Page: 1, pageResponseFacts: facts}
		if err := checkResourceIDs(page, make(map[K]struct{}, len(items)), key); err != nil {
			return Page[T]{}, err
		}
		return page, nil
	}
	if !options.AllPages {
		page, err := fetchListPage[T](client, path, params, *options)
		if err != nil {
			return Page[T]{}, err
		}
		if err := checkResourceIDs(page, make(map[K]struct{}, len(page.Items)), key); err != nil {
			return Page[T]{}, err
		}
		return page, nil
	}
	items, err := FetchAllResourcePages(*options, key, func(batch ListOptions) (Page[T], error) {
		return fetchListPage[T](client, path, params, batch)
	})
	return Page[T]{Items: items, Total: int64(len(items))}, err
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
	if err := json.Unmarshal(result.Data, &data); err != nil {
		return Page[T]{}, facts.validationError("invalid paginated list response: %s", err)
	}
	return data.validated(options, facts)
}

func (client *Client) fetchListData(path string, params map[string]string) (Response[json.RawMessage], int, error) {
	var result Response[json.RawMessage]
	response, err := client.rawRequest(params).SetSuccessResult(&result).SetErrorResult(&result).Get(path)
	if err := errorFromRequest(response, err, result.Code, result.Message); err != nil {
		return Response[json.RawMessage]{}, 0, err
	}
	return result, response.GetStatusCode(), nil
}
