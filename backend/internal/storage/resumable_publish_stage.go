package storage

import (
	"errors"
	"io"
	"os"
	"syscall"

	"gorm.io/gorm"

	"github.com/raids-lab/crater/dao/model"
)

type resumablePublishStage struct {
	root *os.Root
	lock *os.File
}

func resumablePublishStageName(session *model.FileUploadSession) string {
	return ".crater-upload-resumable-" + resumableStageName(session)
}

func openResumablePublishStage(parent *os.Root, name string, create bool) (*resumablePublishStage, error) {
	if create {
		if err := parent.Mkdir(name, uploadStageDirMode); err != nil && !os.IsExist(err) {
			return nil, err
		}
	}
	root, err := openPrivateUploadDirectory(parent, name)
	if err != nil {
		return nil, err
	}
	lock, err := root.Open(".")
	if err != nil {
		_ = root.Close()
		return nil, err
	}
	stage := &resumablePublishStage{root: root, lock: lock}
	// A verifier can still hold filesystem handles after its database connection dies.
	err = tryLockUploadDirectory(lock)
	if err == nil {
		err = stage.checkName(parent, name)
	}
	if err != nil {
		stage.close()
		return nil, err
	}
	return stage, nil
}

func (stage *resumablePublishStage) checkName(parent *os.Root, name string) error {
	opened, err := stage.lock.Stat()
	if err != nil {
		return err
	}
	current, err := parent.Lstat(name)
	if err != nil {
		return err
	}
	if !os.SameFile(opened, current) {
		return &os.PathError{Op: "check upload staging directory", Path: name, Err: os.ErrInvalid}
	}
	return nil
}

func (stage *resumablePublishStage) close() {
	_ = stage.root.Close()
	_ = stage.lock.Close()
}

func (stage *resumablePublishStage) remove(parent *os.Root, name string) error {
	// Unlink the payload because a worker may have already linked it to the final name.
	if err := ignoreMissingUploadStage(stage.root.Remove(uploadStagePayload)); err != nil {
		return err
	}
	if err := stage.checkName(parent, name); err != nil {
		return ignoreMissingUploadStage(err)
	}
	return ignoreMissingUploadStage(parent.Remove(name))
}

func removeResumablePublishStage(parent *os.Root, session *model.FileUploadSession) error {
	name := resumablePublishStageName(session)
	stage, err := openResumablePublishStage(parent, name, false)
	if err != nil {
		return ignoreMissingUploadStage(err)
	}
	defer stage.close()
	return stage.remove(parent, name)
}

func copyAndPublishResumableFile(source io.Reader, parent *os.Root, target string, session *model.FileUploadSession) (err error) {
	if err := validateUploadTarget(parent, target, false); err != nil {
		return err
	}
	name := resumablePublishStageName(session)
	stage, err := openResumablePublishStage(parent, name, true)
	if err != nil {
		return err
	}
	defer stage.close()
	defer func() {
		if removeErr := stage.remove(parent, name); removeErr != nil {
			err = removeErr
		}
	}()
	if err := ignoreMissingUploadStage(stage.root.Remove(uploadStagePayload)); err != nil {
		return err
	}
	staged, err := stage.root.OpenFile(uploadStagePayload, os.O_WRONLY|os.O_CREATE|os.O_EXCL, uploadStageFileMode)
	if err != nil {
		return err
	}
	written, err := writeUploadStage(source, staged, uploadFileMode)
	if err != nil {
		return err
	}
	_, err = publishStagedUpload(stage.root, parent, target, false, written)
	return err
}

func reclaimResumablePublishStage(tx *gorm.DB, session *model.FileUploadSession) error {
	parent, _, err := openResumableTarget(tx, session)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, syscall.ENOTDIR) || errors.Is(err, gorm.ErrRecordNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer parent.Close()
	return removeResumablePublishStage(parent, session)
}
