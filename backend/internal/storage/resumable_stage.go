package storage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"strconv"
	"syscall"

	"golang.org/x/time/rate"
	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/internal/bizerr"
	"github.com/raids-lab/crater/pkg/config"
)

const (
	resumableStageDirectory = ".crater-resumable-uploads"
	resumableStageKeyLength = 26 // crypto/rand.Text returns 128 random bits in base32.
	defaultUploadMiBPerSec  = 32
	uploadReadBurst         = 256 << 10
)

var errResumableIntegrity = errors.New("staged file does not match the approved size or SHA-256")

func validStageKey(key string) bool {
	if len(key) != resumableStageKeyLength {
		return false
	}
	for _, part := range key {
		if (part < 'A' || part > 'Z') && (part < '2' || part > '7') {
			return false
		}
	}
	return true
}

func resumableStageName(session *model.FileUploadSession) string {
	return strconv.FormatUint(uint64(session.ID), 10) + "-" + session.StagingKey
}

func openResumableStageRoot(create bool) (*os.Root, error) {
	storage, err := os.OpenRoot(storageRootDir)
	if err != nil {
		return nil, err
	}
	defer storage.Close()
	if create {
		if err := storage.Mkdir(resumableStageDirectory, uploadStageDirMode); err != nil && !os.IsExist(err) {
			return nil, err
		}
	}
	return openPrivateUploadDirectory(storage, resumableStageDirectory)
}

func openPrivateUploadDirectory(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return nil, errors.New("invalid private upload directory")
	}
	return root.OpenRoot(name)
}

func openResumableStage(session *model.FileUploadSession, create bool) (*os.Root, error) {
	root, err := openResumableStageRoot(create)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	name := resumableStageName(session)
	if create {
		if err := root.Mkdir(name, uploadStageDirMode); err != nil && !os.IsExist(err) {
			return nil, err
		}
	}
	return openPrivateUploadDirectory(root, name)
}

func removeResumableStage(session *model.FileUploadSession) error {
	root, err := openResumableStageRoot(false)
	if err != nil {
		return ignoreMissingUploadStage(err)
	}
	defer root.Close()
	name := resumableStageName(session)
	stage, err := openPrivateUploadDirectory(root, name)
	if err != nil {
		return ignoreMissingUploadStage(err)
	}
	removeErr := stage.Remove(uploadStagePayload)
	closeErr := stage.Close()
	if err := errors.Join(ignoreMissingUploadStage(removeErr), closeErr); err != nil {
		return err
	}
	return ignoreMissingUploadStage(root.Remove(name))
}

func ignoreMissingUploadStage(err error) error {
	if os.IsNotExist(err) {
		return nil
	}
	return err
}

func storeResumableChunk(
	ctx context.Context, body io.Reader, session *model.FileUploadSession, offset, length int64,
) error {
	stage, err := openResumableStage(session, offset == 0)
	if err != nil {
		if os.IsNotExist(err) && offset > 0 {
			return errResumableIntegrity
		}
		return bizerr.Internal.FileSystemError.Wrap(err, "open upload staging directory")
	}
	defer stage.Close()

	flags := os.O_RDWR
	if offset == 0 {
		flags |= os.O_CREATE
	}
	file, err := stage.OpenFile(uploadStagePayload, flags, uploadStageFileMode)
	if err != nil {
		if os.IsNotExist(err) && offset > 0 {
			return errResumableIntegrity
		}
		return bizerr.Internal.FileSystemError.Wrap(err, "open staged upload")
	}
	defer file.Close()
	mibPerSec := config.GetConfig().Storage.LargeFileUpload.MaxMiBPerSecond
	if mibPerSec <= 0 {
		mibPerSec = defaultUploadMiBPerSec
	}
	return writeResumableChunk(ctx, file, body, offset, length, rate.Limit(mibPerSec)*(1<<20))
}

func writeResumableChunk(ctx context.Context, file *os.File, body io.Reader, offset, length int64, limit rate.Limit) error {
	info, err := file.Stat()
	if err != nil {
		return bizerr.Internal.FileSystemError.Wrap(err, "inspect staged upload")
	}
	if !info.Mode().IsRegular() || info.Size() < offset {
		return errResumableIntegrity
	}

	// PostgreSQL owns the offset. Drop any tail written by an interrupted request.
	if err := file.Truncate(offset); err != nil {
		return bizerr.Internal.FileSystemError.Wrap(err, "restore confirmed upload offset")
	}
	if _, err := file.Seek(offset, io.SeekStart); err != nil {
		return bizerr.Internal.FileSystemError.Wrap(err, "seek to confirmed upload offset")
	}

	source := &resumableUploadReader{
		ctx: ctx, source: io.LimitReader(body, length+1),
		limiter: rate.NewLimiter(limit, uploadReadBurst),
	}
	written, err := io.Copy(file, source)
	if err != nil || written != length {
		_ = file.Truncate(offset)
		switch {
		case source.readErr != nil:
			return bizerr.BadRequest.ParameterError.Wrap(source.readErr, "chunk interrupted, resume at the confirmed offset")
		case err != nil:
			return bizerr.Internal.FileSystemError.Wrap(err, "write upload chunk")
		default:
			return bizerr.BadRequest.ParameterError.New("chunk length does not match the approved file size")
		}
	}
	return bizerr.Internal.FileSystemError.Wrap(file.Sync(), "sync upload chunk")
}

func verifyAndPublishResumableUpload(ctx context.Context, tx *gorm.DB, session *model.FileUploadSession) error {
	stage, err := openResumableStage(session, false)
	if err != nil {
		if os.IsNotExist(err) {
			return errResumableIntegrity
		}
		return bizerr.Internal.FileSystemError.Wrap(err, "open upload staging directory")
	}
	defer stage.Close()
	file, err := stage.Open(uploadStagePayload)
	if err != nil {
		if os.IsNotExist(err) {
			return errResumableIntegrity
		}
		return bizerr.Internal.FileSystemError.Wrap(err, "open staged upload for verification")
	}
	defer file.Close()

	info, err := verifyResumableFile(ctx, file, session)
	if err != nil {
		if errors.Is(err, errResumableIntegrity) {
			// Drop the staging link only. It may already have been published by a retried commit.
			if removeErr := ignoreMissingUploadStage(stage.Remove(uploadStagePayload)); removeErr != nil {
				return bizerr.Internal.FileSystemError.Wrap(removeErr, "remove invalid staged upload")
			}
			return err
		}
		return bizerr.Internal.FileSystemError.Wrap(err, "verify staged upload")
	}
	parent, target, err := openResumableTarget(tx, session)
	if err != nil {
		return err
	}
	defer parent.Close()
	if err := file.Chmod(uploadFileMode); err != nil {
		return bizerr.Internal.FileSystemError.Wrap(err, "set uploaded file permissions")
	}
	quotaAvailable := func() (int64, error) {
		return uploadQuotaAvailable(tx, session.UserID)
	}
	if err := publishResumableFile(ctx, stage, parent, file, info, target, session, quotaAvailable); err != nil {
		return resumableTargetError(err)
	}
	return nil
}

func verifyResumableFile(ctx context.Context, file *os.File, session *model.FileUploadSession) (os.FileInfo, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != session.SizeBytes {
		return nil, errResumableIntegrity
	}
	digest := sha256.New()
	n, err := io.Copy(digest, &resumableUploadReader{ctx: ctx, source: file})
	if err != nil {
		return nil, err
	}
	if n != session.SizeBytes || hex.EncodeToString(digest.Sum(nil)) != session.SHA256 {
		return nil, errResumableIntegrity
	}
	return info, nil
}

func publishResumableFile(
	ctx context.Context,
	stage, parent *os.Root,
	source *os.File,
	info os.FileInfo,
	name string,
	session *model.FileUploadSession,
	quotaAvailable func() (int64, error),
) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := removeResumablePublishStage(parent, session); err != nil {
		return err
	}
	err := validateUploadTarget(parent, name, false)
	if err == nil {
		available, quotaErr := quotaAvailable()
		if quotaErr != nil {
			return quotaErr
		}
		if available >= 0 && available < session.SizeBytes {
			return syscall.EDQUOT
		}
		if available < 0 {
			err = publishUploadNoClobber(stage, parent, name)
		}
		// Writing into the quota domain lets CephFS enforce the limit during
		// the copy. A hard link from the private staging area can bypass it.
		if available >= 0 || errors.Is(err, syscall.EXDEV) {
			if _, err := source.Seek(0, io.SeekStart); err != nil {
				return err
			}
			err = copyAndPublishResumableFile(&resumableUploadReader{ctx: ctx, source: source}, parent, name, session)
		}
	}
	if !os.IsExist(err) && !errors.Is(err, errUploadTargetExists) {
		return err
	}
	return verifyExistingResumableTarget(ctx, parent, info, name, session)
}

func verifyExistingResumableTarget(
	ctx context.Context, parent *os.Root, source os.FileInfo, name string, session *model.FileUploadSession,
) error {
	existing, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	if os.SameFile(existing, source) {
		return nil // The link succeeded before a previous database commit or response was lost.
	}
	if !existing.Mode().IsRegular() || existing.Size() != session.SizeBytes {
		return errUploadTargetExists
	}
	file, err := parent.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	verified, err := verifyResumableFile(ctx, file, session)
	if err != nil || !os.SameFile(existing, verified) {
		return errUploadTargetExists
	}
	return nil // A retried cross-filesystem publish may have already installed the same contents.
}

type resumableUploadReader struct {
	ctx     context.Context
	source  io.Reader
	limiter *rate.Limiter
	readErr error
}

func (reader *resumableUploadReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		reader.readErr = err
		return 0, err
	}
	if reader.limiter != nil {
		buffer = buffer[:min(len(buffer), uploadReadBurst)]
	}
	read, err := reader.source.Read(buffer)
	if reader.limiter != nil && read > 0 {
		if rateErr := reader.limiter.WaitN(reader.ctx, read); rateErr != nil {
			reader.readErr = rateErr
			return 0, rateErr
		}
	}
	if err != nil && !errors.Is(err, io.EOF) {
		reader.readErr = err
	}
	return read, err
}
