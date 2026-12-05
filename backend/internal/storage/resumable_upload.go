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
	"github.com/golang-jwt/jwt/v5"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	"k8s.io/klog/v2"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/internal/resputil"
	"github.com/raids-lab/crater/pkg/config"
)

const (
	resumableChunkSize      int64 = 16 << 20
	resumableChunkTimeout         = 4 * time.Minute
	defaultUploadUserSlots        = 1
	defaultUploadTotalSlots       = 5
)

type resumableUploadResponse struct {
	ID             uint                          `json:"id"`
	Status         model.FileUploadSessionStatus `json:"status"`
	ConfirmedBytes int64                         `json:"confirmedBytes"`
	ChunkSize      int64                         `json:"chunkSize"`
	FailureReason  model.FileUploadEventKind     `json:"failureReason,omitempty"`
}

func registerResumableUploads(group *gin.RouterGroup) {
	uploads := group.Group("/resumable-upload")
	uploads.GET("/:id", readResumableUpload)
	uploads.POST("/:id/start", queueResumableUpload)
	uploads.POST("/:id/heartbeat", heartbeatResumableUpload)
	uploads.POST("/:id/pause", pauseResumableUpload)
	uploads.POST("/:id/chunk", appendResumableUpload)
	uploads.POST("/:id/complete", finishResumableUpload)
}

func resumableUploadIdentity(c *gin.Context) (sessionID, userID uint, err error) {
	token, err := CheckJWTToken(c)
	if errors.Is(err, jwt.ErrTokenExpired) {
		return 0, 0, bizerr.Auth.TokenExpired.New("access token is expired")
	}
	if err != nil {
		return 0, 0, bizerr.Auth.TokenInvalid.New("invalid token")
	}
	id, err := strconv.ParseUint(c.Param("id"), 10, strconv.IntSize)
	if err != nil || id == 0 {
		return 0, 0, bizerr.BadRequest.ParameterError.New("invalid upload session ID")
	}
	return uint(id), token.UserID, nil
}

func loadResumableUpload(db *gorm.DB, id, userID uint) (model.FileUploadSession, error) {
	var session model.FileUploadSession
	err := db.Where("id = ? AND user_id = ?", id, userID).Take(&session).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return session, bizerr.NotFound.DataBaseNotFound.New("upload session not found")
	}
	if err != nil {
		return session, bizerr.Internal.DatabaseError.Wrap(err, "load upload session")
	}
	if !model.ValidUploadSHA256(session.SHA256) || !validStageKey(session.StagingKey) {
		return session, bizerr.Conflict.ResourceStatusError.New("the order has no approved SHA-256, submit a new request")
	}
	return session, nil
}

func writeResumableUploadResponse(c *gin.Context, session *model.FileUploadSession) {
	c.Header("Cache-Control", "no-store")
	resputil.Success(c, resumableUploadResponse{
		ID: session.ID, Status: session.Status, ConfirmedBytes: session.ConfirmedBytes,
		ChunkSize: resumableChunkSize, FailureReason: session.FailureReason,
	})
}

func readResumableUpload(c *gin.Context) {
	id, userID, err := resumableUploadIdentity(c)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	session, err := loadResumableUpload(query.GetDB().WithContext(c.Request.Context()), id, userID)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	writeResumableUploadResponse(c, &session)
}

func appendResumableUpload(c *gin.Context) {
	offset, err := strconv.ParseInt(c.Query("offset"), 10, 64)
	if err != nil || offset < 0 {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("provide a non-negative byte offset"))
		return
	}

	// Bound work on a stalled connection without imposing a deadline on the whole file.
	requestContext := c.Request.Context()
	ctx, cancel := context.WithTimeout(requestContext, resumableChunkTimeout)
	defer cancel()
	controller := http.NewResponseController(c.Writer)
	if deadline, ok := ctx.Deadline(); ok && controller.SetReadDeadline(deadline) == nil {
		defer func() { _ = controller.SetReadDeadline(time.Time{}) }()
	}
	c.Request = c.Request.WithContext(ctx)
	id, userID, err := resumableUploadIdentity(c)
	if err == nil {
		err = reserveUploadCapacity(query.GetDB().WithContext(ctx), id, userID, offset)
	}
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	runResumableUploadMutation(c, id, userID, func(tx *gorm.DB, session *model.FileUploadSession) error {
		return appendUploadChunk(c.Request, tx, session, offset)
	})
}

func appendUploadChunk(req *http.Request, tx *gorm.DB, session *model.FileUploadSession, offset int64) error {
	if err := requireResumableUploadSlot(session); err != nil {
		return err
	}
	if session.StageReservedBytes < session.SizeBytes || offset != session.ConfirmedBytes ||
		offset >= session.SizeBytes {
		return bizerr.Conflict.ResourceStatusError.New("upload offset changed, reload the upload progress")
	}
	length := min(resumableChunkSize, session.SizeBytes-offset)
	if req.ContentLength >= 0 && req.ContentLength != length {
		return bizerr.BadRequest.ParameterError.New("chunk length does not match the approved file size")
	}
	if offset == 0 {
		parent, name, err := openResumableTarget(tx, session)
		if err != nil {
			return err
		}
		err = validateUploadTarget(parent, name, false)
		_ = parent.Close()
		if err != nil {
			return resumableTargetError(err)
		}
	}
	if err := storeResumableChunk(req.Context(), req.Body, session, offset, length); err != nil {
		return err
	}
	session.ConfirmedBytes += length
	now := time.Now()
	session.LastProgressAt = &now
	session.FailureReason = ""
	lease := now.Add(uploadQueueLease)
	session.LeaseUntil = &lease
	return nil
}

func finishResumableUpload(c *gin.Context) {
	id, userID, err := resumableUploadIdentity(c)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	session, err := requestUploadVerification(query.GetDB().WithContext(c.Request.Context()), id, userID)
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	writeResumableUploadResponse(c, &session)
}

func recordResumableEvent(tx *gorm.DB, session *model.FileUploadSession, kind model.FileUploadEventKind) error {
	event := model.FileUploadEvent{
		OrderID: session.OrderID, Kind: kind, ConfirmedBytes: session.ConfirmedBytes,
	}
	return bizerr.Internal.DatabaseError.Wrap(tx.Create(&event).Error, "record upload activity")
}

func requireResumableUploadSlot(session *model.FileUploadSession) error {
	if session.Status != model.FileUploadSessionUploading || session.LeaseUntil == nil ||
		!session.LeaseUntil.After(time.Now()) {
		return bizerr.Conflict.ResourceStatusError.New("the upload has not reached its turn or its slot has expired")
	}
	return nil
}

// runResumableUploadMutation serializes file and offset updates on the same PostgreSQL row.
// On a lost response, the client recovers the last committed offset from GET.
func runResumableUploadMutation(c *gin.Context, id, userID uint, mutate func(*gorm.DB, *model.FileUploadSession) error) {
	var session model.FileUploadSession
	var integrityMismatch bool
	err := query.GetDB().WithContext(c.Request.Context()).Transaction(func(tx *gorm.DB) error {
		loaded, err := loadResumableUpload(tx.Clauses(clause.Locking{Strength: "UPDATE"}), id, userID)
		if err != nil {
			return err
		}
		session = loaded
		err = mutate(tx, &session)
		integrityMismatch = errors.Is(err, errResumableIntegrity)
		if integrityMismatch {
			if err := recordResumableEvent(tx, &session, model.FileUploadIntegrityFailed); err != nil {
				return err
			}
			session.Status, session.ConfirmedBytes = model.FileUploadSessionWaiting, 0
			session.LeaseUntil = nil
			if err := removeResumableStage(&session); err != nil {
				return err
			}
			session.FailureReason = model.FileUploadIntegrityFailed
			session.StageReservedBytes, session.StageReservedAt = 0, nil
			session.LastProgressAt = nil
		} else if err != nil {
			return err
		}
		return bizerr.Internal.DatabaseError.Wrap(tx.Model(&session).
			Select("confirmed_bytes", "status", "lease_until", "updated_at", "last_progress_at",
				"stage_reserved_bytes", "stage_reserved_at", "failure_reason").Updates(&session).Error, "save upload progress")
	})
	if err != nil {
		resputil.HandleError(c, err)
		return
	}
	if integrityMismatch {
		wakeCtx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 3*time.Second)
		defer cancel()
		if err := WakeResumableUploadQueue(query.GetDB().WithContext(wakeCtx)); err != nil {
			klog.Errorf("wake queue after upload session %d released its slot: %v", session.ID, err)
		}
	}
	if integrityMismatch {
		resputil.HandleError(c, bizerr.BadRequest.ParameterError.New("uploaded file differs from the approved size or SHA-256"))
		return
	}
	writeResumableUploadResponse(c, &session)
}

func openResumableTarget(tx *gorm.DB, session *model.FileUploadSession) (parent *os.Root, name string, err error) {
	logical, err := NormalizePersonalUploadTarget(path.Dir(session.TargetPath), path.Base(session.TargetPath))
	if err != nil || logical != session.TargetPath {
		return nil, "", bizerr.BadRequest.ParameterError.New("invalid approved upload destination")
	}
	var user model.User
	if err := tx.Select("space").Take(&user, session.UserID).Error; err != nil {
		return nil, "", bizerr.Internal.DatabaseError.Wrap(err, "load the upload owner's personal space")
	}
	if user.Space == "" {
		return nil, "", bizerr.Forbidden.PermissionDenied.New("the upload owner has no personal space")
	}
	realRoot := config.GetConfig().Storage.Prefix.User + "/" + user.Space
	parent, name, err = openUploadTarget(storageRootDir, realRoot, realRoot+strings.TrimPrefix(logical, model.UserPath))
	if err != nil {
		return nil, "", resumableTargetError(err)
	}
	return parent, name, nil
}

func resumableTargetError(err error) error {
	switch {
	case errors.Is(err, errUploadTargetExists), errors.Is(err, errUploadTargetNotRegular):
		return bizerr.Conflict.ResourceAlreadyExists.Wrap(err, "a file already exists at the approved destination")
	case errors.Is(err, errUploadParentInvalid) && !isUploadParentInfrastructureFailure(err):
		return bizerr.Conflict.ResourceStatusError.Wrap(err, "the approved destination directory is unavailable")
	default:
		return bizerr.Internal.FileSystemError.Wrap(err, "access approved upload destination")
	}
}
