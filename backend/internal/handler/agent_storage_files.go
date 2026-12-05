package handler

import (
	"io/fs"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/service"
	"github.com/raids-lab/crater/pkg/ceph"
	"github.com/raids-lab/crater/pkg/storagequota"
)

type agentFileQuery struct {
	agentStorageQuery
	Path string `form:"path" binding:"max=512"`
}

type agentFileListQuery struct {
	agentFileQuery
	Search string `form:"search" binding:"max=128"`
	Cursor int    `form:"cursor" binding:"min=0,max=10000"`
	Limit  int    `form:"limit,default=10" binding:"min=1,max=25"`
}

func (mgr *AgentMgr) registerStorageFileTools(g *gin.RouterGroup) {
	g.GET("/storage-file-list", agentQuery(mgr, agentListStorageFiles))
	g.GET("/storage-file-metadata", agentQuery(mgr, agentGetFileMetadata))
}

func agentStorageMetadataScope(c *gin.Context, claims *service.AgentContextClaims, opts *agentFileQuery) (string, error) {
	if opts.Path == "" {
		opts.Path = "."
	}
	if !fs.ValidPath(opts.Path) || strings.ContainsAny(opts.Path, "\\\x00") {
		return "", bizerr.BadRequest.ParameterError.New("expected a path relative to the selected storage scope")
	}
	return agentStoragePath(c.Request.Context(), claims, opts.Scope)
}

func agentListStorageFiles(c *gin.Context, claims *service.AgentContextClaims, opts agentFileListQuery) (any, error) {
	root, err := agentStorageMetadataScope(c, claims, &opts.agentFileQuery)
	if err != nil {
		return nil, err
	}
	if root == "" {
		return gin.H{"status": "not_configured", "scope": opts.Scope}, nil
	}
	result, err := ceph.ListStorageMetadata(c.Request.Context(), root, opts.Path,
		opts.Search, opts.Cursor, opts.Limit, storagePrefixes())
	if err != nil {
		return nil, agentMetadataError(err)
	}
	return gin.H{"status": service.AgentEvidenceAvailable, "scope": opts.Scope, "path": opts.Path, "files": result}, nil
}

func agentGetFileMetadata(c *gin.Context, claims *service.AgentContextClaims, opts agentFileQuery) (any, error) {
	root, err := agentStorageMetadataScope(c, claims, &opts)
	if err != nil {
		return nil, err
	}
	if root == "" {
		return gin.H{"status": "not_configured", "scope": opts.Scope}, nil
	}
	result, err := ceph.GetStorageMetadata(c.Request.Context(), root, opts.Path, storagePrefixes())
	if err != nil {
		return nil, agentMetadataError(err)
	}
	return gin.H{"status": service.AgentEvidenceAvailable, "scope": opts.Scope, "file": result}, nil
}

func agentMetadataError(err error) error {
	if storagequota.FileMetadataNotFound(err) {
		return bizerr.NotFound.DataBaseNotFound.New("storage entry not found")
	}
	return bizerr.ServiceError.ServiceUnavailable.New("storage metadata is not available")
}
