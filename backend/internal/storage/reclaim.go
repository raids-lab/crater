package storage

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/reclaim"
	"github.com/raids-lab/crater/internal/resputil"
)

const storageReclaimTimeout = 20 * time.Minute

var errReclaimStorageBusy = errors.New("storage cleanup executor is busy")

func reserveStorageUse(c *gin.Context, paths ...string) func() {
	use, err := reclaim.BeginUse(c.Request.Context(), reclaim.Reference{}, paths...)
	if err != nil {
		resputil.HandleError(c, err)
		return nil
	}
	return use.Release
}

func reclaimItem(c *gin.Context) {
	parsed, err := strconv.ParseUint(c.Param("id"), 10, 32)
	batchID := c.Query("batchId")
	if err != nil || parsed == 0 || uuid.Validate(batchID) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid reclaim item"})
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), storageReclaimTimeout)
	defer cancel()
	root, err := os.OpenRoot(storageRootDir)
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "could not open shared storage"})
		return
	}
	defer root.Close()
	unlock, err := lockReclaimStorage(root)
	if errors.Is(err, errReclaimStorageBusy) {
		c.JSON(http.StatusLocked, gin.H{"error": errReclaimStorageBusy.Error()})
		return
	}
	if err != nil {
		c.JSON(http.StatusConflict, gin.H{"error": "storage cleanup executor is unavailable or busy"})
		return
	}
	defer unlock()
	var status int
	var message string
	err = reclaim.WithCleanupExecution(ctx, uint(parsed), func() {
		status, message = executeReclaim(ctx, root, uint(parsed), batchID)
	})
	switch {
	case errors.Is(err, reclaim.ErrCleanupExecuting):
		c.JSON(http.StatusLocked, gin.H{"error": errReclaimStorageBusy.Error()})
	case err != nil:
		c.JSON(http.StatusServiceUnavailable, gin.H{"error": "could not reserve reclaim item"})
	case status != http.StatusOK:
		c.JSON(status, gin.H{"error": message})
	default:
		c.JSON(http.StatusOK, gin.H{})
	}
}

func executeReclaim(ctx context.Context, root *os.Root, id uint, batchID string) (status int, message string) {
	item, err := reclaim.ItemForDeletion(ctx, id, batchID)
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return http.StatusConflict, "item is not queued for cleanup"
	}
	if err != nil {
		return http.StatusServiceUnavailable, "could not load reclaim item"
	}
	if err := removeReclaimDirectory(ctx, root, &item); err != nil {
		if saveErr := reclaim.FailDeletion(ctx, &item, err.Error(), errors.Is(err, errRemoveTargetChanged)); saveErr != nil {
			return http.StatusServiceUnavailable, "could not record directory cleanup result"
		}
		return http.StatusConflict, "directory cleanup could not be completed"
	}
	if err := reclaim.FinishDeletion(ctx, &item); err != nil {
		return http.StatusServiceUnavailable, "directory cleared but metadata could not be finalized"
	}
	return http.StatusOK, ""
}

func removeReclaimDirectory(ctx context.Context, root *os.Root, item *model.Dataset) error {
	op := item.ReclaimInfo.Data().Operation
	canonical := op.Path
	if !validReclaimDirectory(op) {
		return errRemoveTargetChanged
	}
	parent, err := openStorageRootNoSymlinks(root, path.Dir(canonical))
	if err != nil {
		return err
	}
	defer parent.Close()
	name := path.Base(canonical)
	info, err := parent.Lstat(name)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return errRemoveTargetChanged
	}
	identity, err := reclaimDirectoryIdentity(info)
	if err != nil {
		return err
	}
	if op.ExpectedIdentity != "" && op.ExpectedIdentity != identity {
		return errRemoveTargetChanged
	}
	if op.DirectoryIdentity == "" {
		if err := reclaim.SaveDirectoryIdentity(ctx, item, identity); err != nil {
			return err
		}
	} else if op.DirectoryIdentity != identity {
		return errRemoveTargetChanged
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return removeStorageDirectoryRecursive(parent, name, info)
}

func validReclaimDirectory(op *model.DataReclaimOperation) bool {
	if !reclaim.SafeResourceDirectory(op.Path) {
		return false
	}
	// Older operations without an inspected identity are limited to repository paths.
	return op.ExpectedIdentity != "" ||
		safeReclaimTarget(op.Path, reclaim.PublicPath("Models")) ||
		safeReclaimTarget(op.Path, reclaim.PublicPath("Datasets"))
}

func safeReclaimTarget(candidate, rawRoot string) bool {
	root, err := reclaim.StoragePath(rawRoot)
	if err != nil || root == "" || !strings.HasPrefix(candidate, root+"/") {
		return false
	}
	return strings.Count(strings.TrimPrefix(candidate, root+"/"), "/") == 1
}

func openStorageRootNoSymlinks(root *os.Root, relative string) (*os.Root, error) {
	current, err := root.OpenRoot(".")
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(relative, "/") {
		info, err := current.Lstat(part)
		if err != nil || !info.IsDir() {
			current.Close()
			return nil, errRemoveTargetChanged
		}
		next, err := current.OpenRoot(part)
		current.Close()
		if err != nil {
			return nil, err
		}
		opened, err := next.Stat(".")
		if err != nil || !os.SameFile(info, opened) {
			next.Close()
			return nil, errRemoveTargetChanged
		}
		current = next
	}
	return current, nil
}

// Only expose directory identities over the authenticated internal API.
func reclaimDirectories(c *gin.Context) {
	var paths []string
	if err := c.ShouldBindJSON(&paths); err != nil || len(paths) > 500 {
		c.Status(http.StatusBadRequest)
		return
	}
	root, err := os.OpenRoot(storageRootDir)
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	defer root.Close()
	found := make(map[string]string)
	for _, p := range paths {
		if !reclaim.SafeResourceDirectory(p) {
			continue
		}
		parent, err := openStorageRootNoSymlinks(root, path.Dir(p))
		if err != nil {
			continue
		}
		info, err := parent.Lstat(path.Base(p))
		parent.Close()
		if err != nil || !info.IsDir() {
			continue
		}
		if identity, err := reclaimDirectoryIdentity(info); err == nil {
			found[p] = identity
		}
	}
	c.JSON(http.StatusOK, found)
}
