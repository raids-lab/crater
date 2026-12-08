package storagequota

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type FileMetadata struct {
	Name       string    `json:"name"`
	Type       string    `json:"type"`
	SizeBytes  int64     `json:"sizeBytes"`
	ModifiedAt time.Time `json:"modifiedAt"`
}

type FilePage struct {
	Items      []FileMetadata `json:"items"`
	NextCursor *int           `json:"nextCursor,omitempty"`
	Truncated  bool           `json:"truncated"`
}

func (c *Client) GetFileMetadata(ctx context.Context, scopeRoot, relativePath string) (FileMetadata, error) {
	var item FileMetadata
	err := c.do(ctx, http.MethodGet, "/internal/storage/file-metadata",
		url.Values{"root": {scopeRoot}, "path": {relativePath}}, nil, &item)
	return item, err
}

func (c *Client) ListFileMetadata(ctx context.Context, scopeRoot, relativePath, search string, cursor, limit int) (FilePage, error) {
	var page FilePage
	err := c.do(ctx, http.MethodGet, "/internal/storage/file-list",
		url.Values{"root": {scopeRoot}, "path": {relativePath}, "search": {search},
			"cursor": {strconv.Itoa(cursor)}, "limit": {strconv.Itoa(limit)}}, nil, &page)
	return page, err
}

func FileMetadataNotFound(err error) bool {
	var response *responseError
	return errors.As(err, &response) && response.code == http.StatusNotFound
}
