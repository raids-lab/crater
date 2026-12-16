package model

import (
	"time"

	"gorm.io/datatypes"
	"gorm.io/gorm"
)

type DataType string

const (
	DataTypeDataset   DataType = "dataset"
	DataTypeModel     DataType = "model"
	DataTypeShareFile DataType = "sharefile"
)

type ExtraContent struct {
	Tags     []string `json:"tag,omitempty"`
	WebURL   *string  `json:"weburl,omitempty"`
	Editable bool     `json:"editable,omitempty"`
}

type Dataset struct {
	gorm.Model
	Name       string                           `gorm:"type:varchar(256);not null;comment:数据集名"`
	URL        string                           `gorm:"type:varchar(512);not null;comment:数据集空间路径"`
	Describe   string                           `gorm:"type:text;comment:数据集描述"`
	Type       DataType                         `gorm:"type:varchar(32);not null;default:dataset;comment:数据类型"`
	Extra      datatypes.JSONType[ExtraContent] `gorm:"comment:额外信息(tags、weburl等)"`
	UserID     uint
	User       User
	MountCount int   `gorm:"column:mount_count;not null;default:0;comment:mount count"`
	SizeBytes  int64 `gorm:"not null;default:0;comment:资源文件总大小(字节)"`

	ModelDatasetSourceID *uint               `gorm:"index;comment:模型或数据集外部来源ID"`
	ModelDatasetSource   *ModelDatasetSource `gorm:"foreignKey:ModelDatasetSourceID"`

	ReclaimIdleSince *time.Time                          `gorm:"comment:目录连续空闲起点" json:"-"`
	ReclaimInfo      datatypes.JSONType[DataReclaimInfo] `gorm:"type:jsonb;not null;default:'{}'" json:"-"`

	UserDatasets    []UserDataset
	AccountDatasets []AccountDataset
}

// BeforeCreate 为新资源初始化空闲起点，后续由作业占用更新。
func (dataset *Dataset) BeforeCreate(_ *gorm.DB) error {
	if dataset.ReclaimIdleSince == nil && dataset.Type != DataTypeShareFile &&
		len(dataset.ReclaimInfo.Data().Uses) == 0 {
		if dataset.CreatedAt.IsZero() {
			dataset.CreatedAt = time.Now().UTC()
		}
		idleSince := dataset.CreatedAt
		dataset.ReclaimIdleSince = &idleSince
	}
	return nil
}

type UserDataset struct {
	gorm.Model
	UserID    uint `gorm:"primaryKey"`
	DatasetID uint `gorm:"primaryKey"`
}

type AccountDataset struct {
	gorm.Model
	AccountID uint `gorm:"primaryKey"`
	DatasetID uint `gorm:"primaryKey"`
}

// DataReclaimState 表示一次目录回收的处理状态。
type DataReclaimState string

const (
	DataReclaimQueued   DataReclaimState = "Queued"
	DataReclaimDeleting DataReclaimState = "Deleting"
	DataReclaimDeleted  DataReclaimState = "Deleted"
	DataReclaimSkipped  DataReclaimState = "Skipped"
	DataReclaimFailed   DataReclaimState = "CleanupFailed"
)

// DataReclaimInfo 是 datasets.reclaim_info 列的 JSON 结构，记录目录占用及当前和历史回收操作。
type DataReclaimInfo struct {
	NeedsBaseline  bool                   `json:"needsBaseline,omitempty"`
	Uses           []DataReclaimReference `json:"uses,omitempty"`
	IdleStorageKey string                 `json:"idleStorageKey,omitempty"`
	Operation      *DataReclaimOperation  `json:"operation,omitempty"`
	History        []DataReclaimOperation `json:"history,omitempty"`
}

// DataReclaimOperation 记录回收批次、目标目录、当前状态和重试信息。
type DataReclaimOperation struct {
	BatchID           string           `json:"batchId"`
	StorageKey        string           `json:"storageKey"`
	UserID            uint             `json:"userId"`
	Path              string           `json:"path"`
	RevisionTime      time.Time        `json:"revisionTime"`
	ResourceVersion   string           `json:"resourceVersion,omitempty"`
	IdleDays          int              `json:"idleDays"`
	SizeBytes         int64            `json:"sizeBytes,omitempty"`
	State             DataReclaimState `json:"state"`
	Reason            string           `json:"reason,omitempty"`
	Attempts          int              `json:"attempts"`
	NextAttemptAt     time.Time        `json:"nextAttemptAt"`
	DirectoryIdentity string           `json:"directoryIdentity,omitempty"`
	CreatedAt         time.Time        `json:"createdAt"`
	ReclaimedAt       *time.Time       `json:"reclaimedAt,omitempty"`
}

// DataReclaimReference 在操作开始前登记对目录的占用。
// Confirmed 表示 Kubernetes 已确认创建该工作负载，或后端已观测到它。
type DataReclaimReference struct {
	InstanceID          string                   `json:"instanceId,omitempty"`
	SubmitDeadline      *time.Time               `json:"submitDeadline,omitempty"`
	BaseResourceVersion string                   `json:"baseResourceVersion,omitempty"`
	AccountID           uint                     `json:"accountId,omitempty"`
	UserID              uint                     `json:"userId,omitempty"`
	ID                  string                   `json:"id"`
	StorageKey          string                   `json:"storageKey"`
	Kind                string                   `json:"kind,omitempty"`
	Namespace           string                   `json:"namespace,omitempty"`
	Name                string                   `json:"name,omitempty"`
	CreatedAt           time.Time                `json:"createdAt"`
	Confirmed           bool                     `json:"confirmed,omitempty"`
	ReadOnly            bool                     `json:"readOnly,omitempty"`
	RequestOwner        *DataReclaimRequestOwner `json:"requestOwner,omitempty"`
}

// DataReclaimRequestOwner 记录请求所在 Pod 和容器，用于核实进程退出后残留的占用。
type DataReclaimRequestOwner struct {
	Namespace string `json:"namespace"`
	Pod       string `json:"pod"`
	PodUID    string `json:"podUid"`
	Container string `json:"container"`
}

// ReclaimPathSQL 将旧记录中的路径统一为以斜杠分隔的相对路径。
// PostgreSQL 的路径索引和查询使用同一个表达式。
func ReclaimPathSQL(column string) string {
	return `regexp_replace(regexp_replace(btrim(regexp_replace(replace(` + column +
		`, chr(92), '/'), '/+', '/', 'g'), '/'), '(^|/)([.]/)+', chr(92)||'1', 'g'), '(^|/)[.]$', '')`
}
