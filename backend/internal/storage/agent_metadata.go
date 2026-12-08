package storage

import (
	"context"
	"errors"
	"io"
	iofs "io/fs"
	"net/http"
	"os"
	"path"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/raids-lab/crater/pkg/storagequota"
)

const agentListingMaximumCursor = 10_000
const agentMetadataFileType = "file"

type scopedFileRequest struct {
	Root string `form:"root" binding:"required,max=512"`
	Path string `form:"path" binding:"max=512"`
}

type scopedFileListRequest struct {
	scopedFileRequest
	Search string `form:"search" binding:"max=128"`
	Cursor int    `form:"cursor" binding:"min=0,max=10000"`
	Limit  int    `form:"limit" binding:"min=1,max=25"`
}

func registerFileMetadataRoutes(r *gin.Engine) {
	group := r.Group("/internal/storage", requireInternalStorageToken())
	group.GET("/file-metadata", getScopedFileMetadata)
	group.GET("/file-list", listScopedFileMetadata)
}

func getScopedFileMetadata(c *gin.Context) {
	var request scopedFileRequest
	if c.ShouldBindQuery(&request) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid metadata request"})
		return
	}
	root, relativePath, err := openScopedMetadataRoot(request)
	if err != nil {
		writeAgentMetadataError(c, err)
		return
	}
	defer root.Close()
	var base = path.Base(relativePath)
	var target = root
	if dir := path.Dir(relativePath); dir != "." {
		target, err = openStorageRootNoSymlinks(root, dir)
		if err != nil {
			writeAgentMetadataError(c, err)
			return
		}
		defer target.Close()
	}
	info, err := target.Lstat(base)
	if err != nil {
		writeAgentMetadataError(c, err)
		return
	}
	item, ok := agentMetadata(info)
	if !ok {
		writeAgentMetadataError(c, iofs.ErrNotExist)
		return
	}
	if relativePath == "." {
		item.Name = "."
	}
	c.JSON(http.StatusOK, item)
}

func listScopedFileMetadata(c *gin.Context) {
	var request scopedFileListRequest
	if c.ShouldBindQuery(&request) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid listing request"})
		return
	}
	root, relativePath, err := openScopedMetadataRoot(request.scopedFileRequest)
	if err != nil {
		writeAgentMetadataError(c, err)
		return
	}
	defer root.Close()
	directory, err := openStorageRootNoSymlinks(root, relativePath)
	if err != nil {
		writeAgentMetadataError(c, err)
		return
	}
	defer directory.Close()
	cursor, err := directory.Open(".")
	if err != nil {
		writeAgentMetadataError(c, err)
		return
	}
	defer cursor.Close()
	page, err := readMetadataPage(c.Request.Context(), cursor, request)
	if err != nil {
		writeAgentMetadataError(c, err)
		return
	}
	c.JSON(http.StatusOK, page)
}

func openScopedMetadataRoot(request scopedFileRequest) (*os.Root, string, error) {
	if request.Root == "." || !iofs.ValidPath(request.Root) || strings.ContainsAny(request.Root, "\\\x00") {
		return nil, "", iofs.ErrInvalid
	}
	relativePath := request.Path
	if relativePath == "" {
		relativePath = "."
	}
	if !iofs.ValidPath(relativePath) || strings.ContainsAny(relativePath, "\\\x00") {
		return nil, "", iofs.ErrInvalid
	}
	if relativePath != "." {
		for _, name := range strings.Split(relativePath, "/") {
			if !agentVisibleFileName(name) {
				return nil, "", iofs.ErrNotExist
			}
		}
	}
	storage, err := os.OpenRoot(storageRootDir)
	if err != nil {
		return nil, "", err
	}
	defer storage.Close()
	root, err := openStorageRootNoSymlinks(storage, request.Root)
	return root, relativePath, err
}

func readMetadataPage(ctx context.Context, cursor *os.File, request scopedFileListRequest) (storagequota.FilePage, error) {
	const batchSize, scanLimit = 64, 512
	result := storagequota.FilePage{Items: make([]storagequota.FileMetadata, 0, request.Limit)}
	search := strings.ToLower(request.Search)
	position, maxPosition := 0, min(agentListingMaximumCursor, request.Cursor+scanLimit)
	for position < maxPosition {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		entries, err := cursor.Readdir(min(batchSize, maxPosition-position))
		if err != nil && !errors.Is(err, io.EOF) {
			return result, err
		}
		for _, entry := range entries {
			if position >= request.Cursor && strings.Contains(strings.ToLower(entry.Name()), search) {
				if item, ok := agentMetadata(entry); ok {
					if len(result.Items) == request.Limit {
						result.NextCursor = &position
						return result, nil
					}
					result.Items = append(result.Items, item)
				}
			}
			position++
		}
		if errors.Is(err, io.EOF) || len(entries) == 0 {
			return result, nil
		}
	}
	result.Truncated = true
	if position < agentListingMaximumCursor {
		result.NextCursor = &position
	}
	return result, nil
}

func agentVisibleFileName(name string) bool {
	lower := strings.ToLower(name)
	return !strings.HasPrefix(lower, ".") && !strings.HasSuffix(lower, ".pem") &&
		!strings.HasSuffix(lower, ".key") && lower != "id_rsa" && lower != "id_ed25519"
}

func agentMetadata(info os.FileInfo) (storagequota.FileMetadata, bool) {
	item := storagequota.FileMetadata{Name: info.Name(), SizeBytes: info.Size(), ModifiedAt: info.ModTime()}
	switch {
	case info.IsDir():
		item.Type, item.SizeBytes = "directory", 0
	case info.Mode().IsRegular():
		item.Type = agentMetadataFileType
	default:
		return item, false
	}
	return item, info.Name() == "." || agentVisibleFileName(info.Name())
}

func writeAgentMetadataError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, iofs.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid storage path"})
	case errors.Is(err, iofs.ErrNotExist), errors.Is(err, errRemoveTargetChanged):
		c.JSON(http.StatusNotFound, gin.H{"error": "storage entry not found"})
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "storage metadata unavailable"})
	}
}
