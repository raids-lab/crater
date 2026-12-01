package api

import (
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestPageResponseRequiresValidPaginationObject(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		valid      bool
	}{
		{"server-capped page", `{"items":[1,2,3],"total":5,"page":1,"page_size":3}`, true},
		{"underfilled intermediate page", `{"items":[1,2],"total":5,"page":1,"page_size":3}`, false},
		{"larger than requested", `{"items":[],"total":0,"page":1,"page_size":11}`, false},
		{"wrong page", `{"items":[],"total":0,"page":2,"page_size":10}`, false},
		{"empty", `{"items":[],"total":0,"page":1,"page_size":10}`, true},
		{"historical array", `[1,2,3]`, false},
		{"historical empty array", `[]`, false},
		{"null data", `null`, false},
		{"missing items", `{"total":0,"page":1,"page_size":10}`, false},
		{"null items", `{"items":null,"total":0,"page":1,"page_size":10}`, false},
		{"missing total", `{"items":[],"page":1,"page_size":10}`, false},
		{"null total", `{"items":[],"total":null,"page":1,"page_size":10}`, false},
		{"negative total", `{"items":[],"total":-1,"page":1,"page_size":10}`, false},
		{"total below item count", `{"items":[1],"total":0,"page":1,"page_size":10}`, false},
		{"missing page", `{"items":[],"total":0,"page_size":10}`, false},
		{"null page", `{"items":[],"total":0,"page":null,"page_size":10}`, false},
		{"missing page size", `{"items":[],"total":0,"page":1}`, false},
		{"null page size", `{"items":[],"total":0,"page":1,"page_size":null}`, false},
		{"invalid page", `{"items":[],"total":0,"page":0,"page_size":10}`, false},
		{"invalid page size", `{"items":[],"total":0,"page":1,"page_size":-1}`, false},
		{"oversized page", `{"items":[1,2],"total":2,"page":1,"page_size":1}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			response, err := decodeListPage[int](Response[json.RawMessage]{Data: json.RawMessage(tc.data)}, http.StatusOK, ListOptions{Page: 1, PageSize: 10})
			if tc.valid != (err == nil) || (tc.valid && response.Items == nil) {
				t.Fatalf("page=%+v error=%v", response, err)
			}
		})
	}
}

func TestPageResponseItemCountAtListEnd(t *testing.T) {
	for _, tc := range []struct {
		name  string
		items []int
		total int64
		page  int
		valid bool
	}{
		{"partial final page", []int{3}, 3, 2, true},
		{"missing final row", []int{}, 3, 2, false},
		{"empty after final page", []int{}, 3, 3, true},
		{"row after final page", []int{4}, 3, 3, false},
		{"empty after last full page", []int{}, 4, 3, true},
		{"large page without overflow", []int{}, 3, math.MaxInt, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			page := pageResponse[int]{Items: tc.items, Total: &tc.total, Page: tc.page, PageSize: 2}
			_, err := page.validated(ListOptions{Page: tc.page, PageSize: 2}, pageResponseFacts{status: http.StatusOK})
			if tc.valid != (err == nil) {
				t.Fatalf("page=%+v error=%v", page, err)
			}
			if err != nil {
				var requestError *RequestError
				if !errors.As(err, &requestError) || requestError.HTTPStatus != http.StatusOK {
					t.Fatalf("expected HTTP response status to be preserved: %v", err)
				}
			}
		})
	}
}

func TestListOptionsNormalize(t *testing.T) {
	options := (ListOptions{}).Normalize()
	if options.Page != 1 || options.PageSize != DefaultCLIPageSize {
		t.Fatalf("unexpected defaults: %#v", options)
	}
}

func TestListOptionsValues(t *testing.T) {
	values := (ListOptions{Page: 2, PageSize: 100, Sort: "-createdAt"}).Values()
	if values.Get("page") != "2" || values.Get("page_size") != "100" || values.Get("sort") != "-createdAt" {
		t.Fatalf("unexpected query values: %v", values)
	}
}

func TestFetchAllPagesSequentially(t *testing.T) {
	requested := make([]int, 0, 3)
	fetch := func(options ListOptions) (Page[int], error) {
		requested = append(requested, options.Page)
		items := map[int][]int{1: {1, 2}, 2: {3, 4}, 3: {5}}[options.Page]
		return Page[int]{Items: items, Total: 5, Page: options.Page, PageSize: 2}, nil
	}

	items, err := FetchAllPages(ListOptions{PageSize: 2, AllPages: true}, fetch)
	if err != nil {
		t.Fatalf("FetchAllPages returned error: %v", err)
	}
	if !reflect.DeepEqual(requested, []int{1, 2, 3}) {
		t.Fatalf("unexpected request order: %v", requested)
	}
	if !reflect.DeepEqual(items, []int{1, 2, 3, 4, 5}) {
		t.Fatalf("unexpected items: %v", items)
	}
}

func TestFetchAllPagesAcceptsEmptyCollection(t *testing.T) {
	requests := 0
	fetch := func(options ListOptions) (Page[int], error) {
		requests++
		return Page[int]{Items: []int{}, Total: 0, Page: options.Page, PageSize: 2}, nil
	}

	items, err := FetchAllPages(ListOptions{AllPages: true}, fetch)
	if err != nil {
		t.Fatalf("FetchAllPages returned error: %v", err)
	}
	if requests != 1 || len(items) != 0 {
		t.Fatalf("unexpected empty page handling: requests=%d items=%v", requests, items)
	}
}

func TestFetchAllPagesRejectsUnexpectedEmptyPage(t *testing.T) {
	requests := 0
	fetch := func(options ListOptions) (Page[int], error) {
		requests++
		if options.Page == 1 {
			return Page[int]{Items: []int{1, 2}, Total: 5, Page: 1, PageSize: 2}, nil
		}
		return Page[int]{Items: []int{}, Total: 5, Page: options.Page, PageSize: 2}, nil
	}

	items, err := FetchAllPages(ListOptions{PageSize: 2}, fetch)
	if err == nil {
		t.Fatalf("expected an incomplete-pagination error, got items %v", items)
	}
	if items != nil {
		t.Fatalf("expected no partial result on error, got %v", items)
	}
	if requests != 2 {
		t.Fatalf("expected to stop at the first inconsistent empty page, got %d requests", requests)
	}
}

func TestFetchAllPagesHandlesChangingTotalAndShortLastPage(t *testing.T) {
	fetch := func(options ListOptions) (Page[int], error) {
		switch options.Page {
		case 1:
			return Page[int]{Items: []int{1, 2}, Total: 4, Page: 1, PageSize: 2}, nil
		case 2:
			return Page[int]{Items: []int{3, 4}, Total: 5, Page: 2, PageSize: 2}, nil
		default:
			return Page[int]{Items: []int{5}, Total: 5, Page: 3, PageSize: 2}, nil
		}
	}

	items, err := FetchAllPages(ListOptions{PageSize: 2}, fetch)
	if err != nil {
		t.Fatalf("FetchAllPages returned error: %v", err)
	}
	if !reflect.DeepEqual(items, []int{1, 2, 3, 4, 5}) {
		t.Fatalf("unexpected items: %v", items)
	}
}

func TestFetchAllPagesStopsAfterMaximumPageRequests(t *testing.T) {
	requests := 0
	fetch := func(options ListOptions) (Page[int], error) {
		requests++
		return Page[int]{Items: []int{options.Page}, Total: int64(options.Page + 1), Page: options.Page, PageSize: 1}, nil
	}

	items, err := FetchAllPages(ListOptions{PageSize: 1}, fetch)
	if err == nil {
		t.Fatalf("expected a maximum-request error, got items length %d", len(items))
	}
	if requests != MaxPageRequests {
		t.Fatalf("expected %d requests, got %d", MaxPageRequests, requests)
	}
	if items != nil {
		t.Fatalf("expected no partial result, got %d items", len(items))
	}
}

func TestFetchAllPagesRejectsInvalidPages(t *testing.T) {
	first := Page[int]{Items: []int{1, 2}, Total: 4, Page: 1, PageSize: 2}
	for _, tc := range []struct {
		name  string
		pages []Page[int]
		want  string
	}{
		{"missing page", []Page[int]{{Total: 0, PageSize: 2}}, "requested page 1, received page 0"},
		{"negative page", []Page[int]{{Page: -1, PageSize: 2}}, "received page -1"},
		{"skipped first page", []Page[int]{{Page: 2, PageSize: 2}}, "received page 2"},
		{"repeated page", []Page[int]{first, first}, "requested page 2, received page 1"},
		{"skipped page", []Page[int]{first, {Page: 3, PageSize: 2}}, "requested page 2, received page 3"},
		{"missing size", []Page[int]{{Page: 1}}, "page_size"},
		{"negative size", []Page[int]{{Page: 1, PageSize: -1}}, "page_size"},
		{"changing size", []Page[int]{first, {Items: []int{3}, Total: 3, Page: 2, PageSize: 1}}, "page_size"},
		{"negative total", []Page[int]{{Total: -1, Page: 1, PageSize: 2}}, "invalid total"},
		{"oversized page", []Page[int]{{Items: []int{1, 2, 3}, Total: 3, Page: 1, PageSize: 2}}, "item count"},
		{"nonempty zero total", []Page[int]{{Items: []int{1}, Total: 0, Page: 1, PageSize: 2}}, "exceeding reported total"},
		{"short intermediate page", []Page[int]{{Items: []int{1}, Total: 3, Page: 1, PageSize: 2}}, "short page 1"},
		{"total below collected count", []Page[int]{first, {Items: []int{3, 4}, Total: 3, Page: 2, PageSize: 2}}, "exceeding reported total"},
		{"empty page total below collected count", []Page[int]{first, {Total: 1, Page: 2, PageSize: 2}}, "exceeding reported total"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			items, err := FetchAllPages(ListOptions{PageSize: 2}, func(_ ListOptions) (Page[int], error) {
				if requests >= len(tc.pages) {
					t.Fatal("requested a page after invalid response")
				}
				page := tc.pages[requests]
				requests++
				return page, nil
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) || items != nil || requests != len(tc.pages) {
				t.Fatalf("items=%v err=%v requests=%d; want nil, %q, %d", items, err, requests, tc.want, len(tc.pages))
			}
		})
	}
}

func TestFetchAllPagesAcceptsConsistentDecreasingTotal(t *testing.T) {
	for _, tc := range []struct {
		name   string
		second Page[int]
		want   []int
	}{
		{"short final page", Page[int]{Items: []int{3}, Total: 3, Page: 2, PageSize: 2}, []int{1, 2, 3}},
		{"empty final page", Page[int]{Items: []int{}, Total: 2, Page: 2, PageSize: 2}, []int{1, 2}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items, err := FetchAllPages(ListOptions{PageSize: 2}, func(options ListOptions) (Page[int], error) {
				if options.Page == 1 {
					return Page[int]{Items: []int{1, 2}, Total: 5, Page: 1, PageSize: 2}, nil
				}
				return tc.second, nil
			})
			if err != nil || !reflect.DeepEqual(items, tc.want) {
				t.Fatalf("items=%v err=%v; want %v", items, err, tc.want)
			}
		})
	}
}

func TestFetchAllPagesAcceptsStableServerPageSizeAndEqualValues(t *testing.T) {
	// Page size may be capped by the server; generic values need not be unique.
	items, err := FetchAllPages(ListOptions{PageSize: 200}, func(options ListOptions) (Page[int], error) {
		return Page[int]{Items: []int{1}, Total: 2, Page: options.Page, PageSize: 1}, nil
	})
	if err != nil || !reflect.DeepEqual(items, []int{1, 1}) {
		t.Fatalf("items=%v err=%v; want [1 1]", items, err)
	}
}

func TestFetchAllPagesPreservesRequestFailure(t *testing.T) {
	failure := errors.New("network failure")
	items, err := FetchAllPages(ListOptions{PageSize: 1}, func(options ListOptions) (Page[int], error) {
		if options.Page == 1 {
			return Page[int]{Items: []int{1}, Total: 2, Page: 1, PageSize: 1}, nil
		}
		return Page[int]{}, failure
	})
	if items != nil || !errors.Is(err, failure) {
		t.Fatalf("items=%v err=%v; want nil and original failure", items, err)
	}
}

func TestFetchAllPagesCanCompleteOnLastAllowedRequest(t *testing.T) {
	items, err := FetchAllPages(ListOptions{PageSize: 1}, func(options ListOptions) (Page[int], error) {
		return Page[int]{Items: []int{options.Page}, Total: MaxPageRequests, Page: options.Page, PageSize: 1}, nil
	})
	if err != nil || len(items) != MaxPageRequests {
		t.Fatalf("items=%d err=%v", len(items), err)
	}
}

func TestFetchListPageRequiresPageEnvelopeAndPreservesAPIErrors(t *testing.T) {
	for _, tc := range []struct {
		name   string
		data   string
		code   int
		status int
	}{
		{"array", `[1,2]`, 0, http.StatusOK},
		{"null", `null`, 0, http.StatusOK},
		{"wrong page", `{"items":[],"total":0,"page":2,"page_size":2}`, 0, http.StatusPartialContent},
		{"wrong page size", `{"items":[],"total":0,"page":1,"page_size":3}`, 0, http.StatusOK},
		{"business error", `null`, 123, http.StatusOK},
		{"HTTP error", `null`, 321, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := modelDownloadTestClient(t, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_ = json.NewEncoder(w).Encode(Response[json.RawMessage]{Data: json.RawMessage(tc.data), Code: tc.code, Message: "upstream message"})
			})
			page, err := fetchListPage[int](client, "/test", nil, ListOptions{Page: 1, PageSize: 2})
			if err == nil || page.Items != nil {
				t.Fatalf("page=%+v err=%v", page, err)
			}
			var requestErr *RequestError
			if !errors.As(err, &requestErr) || requestErr.CraterCode != tc.code || requestErr.HTTPStatus != tc.status || requestErr.Msg != "upstream message" {
				t.Fatalf("lost API response facts: %+v", requestErr)
			}
			if (tc.code == 0) != (requestErr.Detail != "") {
				t.Fatalf("unexpected local validation detail: %+v", requestErr)
			}
		})
	}
}

func TestFetchAllListPagesRejectsMalformedLaterPage(t *testing.T) {
	for _, tc := range []struct{ name, data string }{
		{"legacy array", `[3]`},
		{"missing metadata", `{"items":[3],"total":3,"page":2}`},
		{"valid last page", `{"items":[3],"total":3,"page":2,"page_size":2}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requested []string
			client := jobTestClient(t, func(w http.ResponseWriter, r *http.Request) {
				q := r.URL.Query()
				requested = append(requested, q.Get("page"))
				if q.Get("page_size") != "200" || q.Get("sort") != "id" {
					t.Fatalf("unexpected request: %s", r.URL)
				}
				if q.Get("page") == "1" {
					writeJobTestResponse(t, w, Page[int]{Items: []int{1, 2}, Total: 3, Page: 1, PageSize: 2})
					return
				}
				writeJobTestResponse(t, w, json.RawMessage(tc.data))
			})

			page, err := fetchResourceList(client, "/test", map[string]string{"sort": "id"}, &ListOptions{PageSize: 200, AllPages: true}, func(id int) int { return id }, "")

			items := page.Items
			if !reflect.DeepEqual(requested, []string{"1", "2"}) {
				t.Fatalf("unexpected sequence: %v", requested)
			}
			if tc.name == "valid last page" {
				if err != nil || !reflect.DeepEqual(items, []int{1, 2, 3}) {
					t.Fatalf("valid pages returned %v, error=%v", items, err)
				}
			} else if err == nil || items != nil {
				t.Fatalf("broken second page returned partial data %v, error=%v", items, err)
			}
		})
	}
}

func TestResourceDriftRetainsFailingPageResponse(t *testing.T) {
	client := jobTestClient(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		page := 1
		message := "first page"
		if r.URL.Query().Get("page") == "2" {
			page = 2
			message = "second page"
			w.WriteHeader(http.StatusPartialContent)
		}
		err := json.NewEncoder(w).Encode(Response[Page[int]]{
			Data:    Page[int]{Items: []int{42}, Total: 2, Page: page, PageSize: 1},
			Message: message,
		})
		if err != nil {
			t.Fatal(err)
		}
	})
	page, err := fetchResourceList(client, "/test", map[string]string{"sort": "id"}, &ListOptions{PageSize: 200, AllPages: true}, func(id int) int { return id }, "")
	items := page.Items
	var requestErr *RequestError
	if items != nil || !errors.As(err, &requestErr) {
		t.Fatalf("expected a response error and no partial items, got %v, %v", items, err)
	}
	if requestErr.HTTPStatus != http.StatusPartialContent || requestErr.Msg != "second page" ||
		!strings.Contains(requestErr.Detail, "duplicate resource ID 42 on page 2") {
		t.Fatalf("unexpected failing page diagnostics: %+v", requestErr)
	}
}
