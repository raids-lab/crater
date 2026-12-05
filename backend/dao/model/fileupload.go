package model

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"time"
)

// LargeFileUpload is the metadata reviewed before a user can upload a local file.
type LargeFileUpload struct {
	FileName  string `json:"fileName"`
	SizeBytes int64  `json:"sizeBytes"`
	TargetDir string `json:"targetDir"`
	SHA256    string `json:"sha256,omitempty"`
}

// ValidUploadSHA256 accepts a canonical hex-encoded SHA-256 digest.
func ValidUploadSHA256(digest string) bool {
	if len(digest) != sha256.Size*2 || digest != strings.ToLower(digest) {
		return false
	}
	_, err := hex.DecodeString(digest)
	return err == nil
}

// FileUploadSessionStatus is the transfer state, independent of the order status.
type FileUploadSessionStatus string

const (
	FileUploadSessionWaiting   FileUploadSessionStatus = "Waiting"
	FileUploadSessionQueued    FileUploadSessionStatus = "Queued"
	FileUploadSessionUploading FileUploadSessionStatus = "Uploading"
	FileUploadSessionVerifying FileUploadSessionStatus = "Verifying"
	FileUploadSessionCompleted FileUploadSessionStatus = "Completed"
)

// FileUploadSession records the approved destination and progress for one order.
type FileUploadSession struct {
	ID                  uint                    `gorm:"primaryKey"`
	OrderID             uint                    `gorm:"not null;uniqueIndex"`
	UserID              uint                    `gorm:"not null"`
	TargetPath          string                  `gorm:"type:text;not null"`
	SizeBytes           int64                   `gorm:"not null"`
	SHA256              string                  `gorm:"type:varchar(64);not null;default:''"`
	StagingKey          string                  `gorm:"type:varchar(32);not null;default:''"`
	ConfirmedBytes      int64                   `gorm:"not null;default:0"`
	Status              FileUploadSessionStatus `gorm:"type:varchar(32);not null"`
	QueuedAt            *time.Time
	LeaseUntil          *time.Time
	LastProgressAt      *time.Time
	StageReservedBytes  int64 `gorm:"not null;default:0"`
	StageReservedAt     *time.Time
	VerificationAttempt string `gorm:"type:varchar(32);not null;default:''"`
	VerifyUntil         *time.Time
	FailureReason       FileUploadEventKind `gorm:"type:varchar(32);not null;default:''"`
	CreatedAt           time.Time
	UpdatedAt           time.Time
}

// FileUploadEventKind identifies a user-visible transition of an upload task.
type FileUploadEventKind string

const (
	FileUploadSubmitted            FileUploadEventKind = "Submitted"
	FileUploadApprovalQueued       FileUploadEventKind = "ApprovalQueued"
	FileUploadPendingApproval      FileUploadEventKind = "PendingApproval"
	FileUploadApproved             FileUploadEventKind = "Approved"
	FileUploadRejected             FileUploadEventKind = "Rejected"
	FileUploadTransferQueued       FileUploadEventKind = "TransferQueued"
	FileUploadTransferStarted      FileUploadEventKind = "Started"
	FileUploadTransferResumed      FileUploadEventKind = "Resumed"
	FileUploadTransferPaused       FileUploadEventKind = "Paused"
	FileUploadSlotExpired          FileUploadEventKind = "SlotExpired"
	FileUploadProgressExpired      FileUploadEventKind = "ProgressExpired"
	FileUploadVerifying            FileUploadEventKind = "Verifying"
	FileUploadPublishFailed        FileUploadEventKind = "PublishFailed"
	FileUploadVerificationTimedOut FileUploadEventKind = "VerificationTimedOut"
	FileUploadIntegrityFailed      FileUploadEventKind = "IntegrityFailed"
	FileUploadTransferComplete     FileUploadEventKind = "Completed"
)

// FileUploadEvent records a transition and the confirmed progress at that time.
type FileUploadEvent struct {
	ID             uint                `gorm:"primaryKey;index:idx_file_upload_order_events,priority:2" json:"id"`
	OrderID        uint                `gorm:"not null;index:idx_file_upload_order_events,priority:1" json:"-"`
	Kind           FileUploadEventKind `gorm:"type:varchar(32);not null" json:"kind"`
	ConfirmedBytes int64               `gorm:"not null;default:0" json:"confirmedBytes"`
	CreatedAt      time.Time           `json:"createdAt"`
}
