package main

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/go-gormigrate/gormigrate/v2"
	"golang.org/x/crypto/bcrypt"
	"gorm.io/datatypes"
	"gorm.io/gorm"
	v1 "k8s.io/api/core/v1"
	"k8s.io/utils/ptr"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/pkg/monitor"
)

type modelDownloadSourceMetadataMigration struct {
	DisplayName         string     `gorm:"type:varchar(256);comment:源站展示名称"`
	SourceDescription   string     `gorm:"type:text;comment:源站简介摘要"`
	SourceReadme        string     `gorm:"type:text;comment:源站README内容(截断保存)"`
	License             string     `gorm:"type:varchar(128);comment:源站许可证"`
	Task                string     `gorm:"type:varchar(128);comment:源站任务分类"`
	Library             string     `gorm:"type:varchar(128);comment:源站框架或库"`
	ModelType           string     `gorm:"type:varchar(128);comment:源站模型类型"`
	ParameterCount      int64      `gorm:"default:0;comment:模型参数量"`
	SourcePrivate       bool       `gorm:"default:false;comment:源站是否私有"`
	SourceGated         bool       `gorm:"default:false;comment:源站是否需要申请访问"`
	SourceLoginRequired bool       `gorm:"default:false;comment:源站是否要求登录下载"`
	SourceCreatedAt     *time.Time `gorm:"comment:源站创建时间"`
}

func modelDatasetSourceMigration() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "202607121200",
		Migrate: func(tx *gorm.DB) error {
			if err := createTableIfMissing(tx, &model.ModelDatasetSource{}); err != nil {
				return err
			}
			if err := createTableIfMissing(tx, &model.ModelDatasetDiscovery{}); err != nil {
				return err
			}
			if err := addColumnIfMissing(tx, "datasets", &model.Dataset{}, "ModelDatasetSourceID"); err != nil {
				return err
			}
			if err := addColumnIfMissing(
				tx, "model_downloads", &model.ModelDownload{}, "ModelDatasetSourceID",
			); err != nil {
				return err
			}
			if err := createConstraintIfMissing(
				tx, "datasets", &model.Dataset{}, "ModelDatasetSource",
			); err != nil {
				return err
			}
			if err := createConstraintIfMissing(
				tx, "model_downloads", &model.ModelDownload{}, "ModelDatasetSource",
			); err != nil {
				return err
			}
			if err := createIndexIfMissing(
				tx, "datasets", &model.Dataset{}, "ModelDatasetSourceID",
			); err != nil {
				return err
			}
			return createIndexIfMissing(
				tx, "model_downloads", &model.ModelDownload{}, "ModelDatasetSourceID",
			)
		},
		Rollback: func(tx *gorm.DB) error {
			if err := dropIndexIfPresent(
				tx, "model_downloads", &model.ModelDownload{}, "ModelDatasetSourceID",
			); err != nil {
				return err
			}
			if err := dropIndexIfPresent(tx, "datasets", &model.Dataset{}, "ModelDatasetSourceID"); err != nil {
				return err
			}
			if err := dropConstraintIfPresent(
				tx, "model_downloads", &model.ModelDownload{}, "ModelDatasetSource",
			); err != nil {
				return err
			}
			if err := dropConstraintIfPresent(
				tx, "datasets", &model.Dataset{}, "ModelDatasetSource",
			); err != nil {
				return err
			}
			if err := dropColumnIfPresent(
				tx, "model_downloads", &model.ModelDownload{}, "ModelDatasetSourceID",
			); err != nil {
				return err
			}
			if err := dropColumnIfPresent(tx, "datasets", &model.Dataset{}, "ModelDatasetSourceID"); err != nil {
				return err
			}
			if err := dropTableIfPresent(tx, &model.ModelDatasetDiscovery{}); err != nil {
				return err
			}
			return dropTableIfPresent(tx, &model.ModelDatasetSource{})
		},
	}
}

func modelDownloadSubmissionMigration() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "202607181200",
		Migrate: func(tx *gorm.DB) error {
			if err := createTableIfMissing(tx, &model.ModelDownloadSubmission{}); err != nil {
				return err
			}
			if !tx.Migrator().HasTable(&model.ModelDownload{}) {
				return nil
			}
			// Active downloads that predate quota tracking still need one owner
			// reservation so an upgrade cannot temporarily bypass both limits.
			return tx.Exec(`
				INSERT INTO model_download_submissions
					(user_id, model_download_id, action, status, created_at)
				SELECT download.creator_id, download.id, ?, ?, CURRENT_TIMESTAMP
				FROM model_downloads AS download
				WHERE download.status IN ? AND download.deleted_at IS NULL
					AND NOT EXISTS (
						SELECT 1 FROM model_download_submissions AS submission
						WHERE submission.model_download_id = download.id
							AND submission.status = ?
					)`,
				model.ModelDownloadSubmissionCreate,
				model.ModelDownloadSubmissionReserved,
				[]model.ModelDownloadStatus{
					model.ModelDownloadStatusPending, model.ModelDownloadStatusDownloading,
				},
				model.ModelDownloadSubmissionReserved,
			).Error
		},
		Rollback: func(tx *gorm.DB) error {
			return dropTableIfPresent(tx, &model.ModelDownloadSubmission{})
		},
	}
}

func createTableIfMissing(db *gorm.DB, value any) error {
	if db.Migrator().HasTable(value) {
		return nil
	}
	return db.Migrator().CreateTable(value)
}

func dropTableIfPresent(db *gorm.DB, value any) error {
	if !db.Migrator().HasTable(value) {
		return nil
	}
	return db.Migrator().DropTable(value)
}

func addColumnIfMissing(db *gorm.DB, table string, value any, field string) error {
	migrator := db.Table(table).Migrator()
	if migrator.HasColumn(value, field) {
		return nil
	}
	return migrator.AddColumn(value, field)
}

func dropColumnIfPresent(db *gorm.DB, table string, value any, field string) error {
	migrator := db.Table(table).Migrator()
	if !migrator.HasColumn(value, field) {
		return nil
	}
	return migrator.DropColumn(value, field)
}

func createConstraintIfMissing(db *gorm.DB, table string, value any, name string) error {
	migrator := db.Table(table).Migrator()
	if migrator.HasConstraint(value, name) {
		return nil
	}
	return migrator.CreateConstraint(value, name)
}

func dropConstraintIfPresent(db *gorm.DB, table string, value any, name string) error {
	migrator := db.Table(table).Migrator()
	if !migrator.HasConstraint(value, name) {
		return nil
	}
	return migrator.DropConstraint(value, name)
}

func createIndexIfMissing(db *gorm.DB, table string, value any, name string) error {
	migrator := db.Table(table).Migrator()
	if migrator.HasIndex(value, name) {
		return nil
	}
	return migrator.CreateIndex(value, name)
}

func dropIndexIfPresent(db *gorm.DB, table string, value any, name string) error {
	migrator := db.Table(table).Migrator()
	if !migrator.HasIndex(value, name) {
		return nil
	}
	return migrator.DropIndex(value, name)
}

func createDatasetReclaimIndexes(tx *gorm.DB) error {
	for _, statement := range []string{
		"CREATE INDEX IF NOT EXISTS idx_datasets_reclaim_path ON datasets ((" + model.ReclaimPathSQL("url") + ") text_pattern_ops)",
		"CREATE INDEX IF NOT EXISTS idx_model_downloads_reclaim_path ON model_downloads " +
			"((" + model.ReclaimPathSQL("path") + ") text_pattern_ops)",
		"CREATE INDEX IF NOT EXISTS idx_datasets_reclaim_info ON datasets USING gin (reclaim_info jsonb_path_ops)",
		"CREATE INDEX IF NOT EXISTS idx_datasets_reclaim_operation ON datasets " +
			"((reclaim_info->'operation'->>'storageKey'), (reclaim_info->'operation'->>'batchId')) " +
			"WHERE reclaim_info->'operation'->>'storageKey' IS NOT NULL",
	} {
		if err := tx.Exec(statement).Error; err != nil {
			return err
		}
	}
	return nil
}

func datasetReclaimMigration() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "202611241335",
		Migrate: func(tx *gorm.DB) error {
			for _, field := range []string{"ReclaimIdleSince", "ReclaimInfo"} {
				if err := addColumnIfMissing(tx, "datasets", &model.Dataset{}, field); err != nil {
					return err
				}
			}
			// 存量资源的空闲起点由首次占用扫描确定。
			if err := tx.Exec(`UPDATE datasets SET reclaim_info = '{"needsBaseline": true}'::jsonb
				WHERE type IN ('model', 'dataset') AND reclaim_info = '{}'::jsonb`).Error; err != nil {
				return err
			}
			return createDatasetReclaimIndexes(tx)
		},
		Rollback: func(tx *gorm.DB) error {
			var protected int64
			err := tx.Unscoped().Model(&model.Dataset{}).
				Where("reclaim_info->'operation'->>'state' IN ('Queued','Deleting','CleanupFailed')").
				Count(&protected).Error
			if err != nil {
				return err
			}
			if protected != 0 {
				return fmt.Errorf("finish outstanding idle data reclaim operations before rolling back")
			}
			for _, index := range []string{
				"idx_datasets_reclaim_path", "idx_model_downloads_reclaim_path",
				"idx_datasets_reclaim_info", "idx_datasets_reclaim_operation",
			} {
				if err := tx.Exec("DROP INDEX IF EXISTS " + index).Error; err != nil {
					return err
				}
			}
			for _, field := range []string{"ReclaimInfo", "ReclaimIdleSince"} {
				if err := dropColumnIfPresent(tx, "datasets", &model.Dataset{}, field); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

//nolint:gocyclo // The registry keeps migration and rollback steps in version order.
func migrations() []*gormigrate.Migration {
	return []*gormigrate.Migration{
		// your migrations here
		// See https://pkg.go.dev/github.com/go-gormigrate/gormigrate/v2#Migration for details.
		//
		// {
		// 	ID: "202411182330",
		// 	Migrate: func(tx *gorm.DB) error {
		// 		type Job struct {
		// 			Template string `gorm:"type:text;comment:作业的模板配置"`
		// 		}
		// 		return tx.Migrator().AddColumn(&Job{}, "Template")
		// 	},
		// 	Rollback: func(tx *gorm.DB) error {
		// 		type Job struct {
		// 			Template string `gorm:"type:text;comment:作业的模板配置"`
		// 		}
		// 		return tx.Migrator().DropColumn(&Job{}, "Template")
		// 	},
		// },
		// {
		// 	ID: "202412131147",
		// 	Migrate: func(tx *gorm.DB) error {
		// 		type Kaniko struct {
		// 			BuildSource model.BuildSource `gorm:"type:varchar(32);not null;default:buildkit;comment:构建来源"`
		// 		}
		// 		return tx.Migrator().AddColumn(&Kaniko{}, "BuildSource")
		// 	},
		// 	Rollback: func(tx *gorm.DB) error {
		// 		type Kaniko struct {
		// 			BuildSource model.BuildSource `gorm:"type:varchar(32);not null;default:buildkit;comment:构建来源"`
		// 		}
		// 		return tx.Migrator().DropColumn(&Kaniko{}, "BuildSource")
		// 	},
		// },
		{
			ID: "202412162220", // 确保ID是唯一的
			Migrate: func(tx *gorm.DB) error {
				type Datasets struct {
					Type  model.DataType                         `gorm:"type:varchar(32);not null;default:dataset;comment:数据类型"`
					Extra datatypes.JSONType[model.ExtraContent] `gorm:"comment:额外信息(tags、weburl等)"`
				}
				if err := tx.Migrator().AddColumn(&Datasets{}, "Type"); err != nil {
					return err
				}
				return tx.Migrator().AddColumn(&Datasets{}, "Extra")
			},
			Rollback: func(tx *gorm.DB) error {
				type Datasets struct {
					Type  model.DataType                         `gorm:"type:varchar(32);not null;default:dataset;comment:数据类型"`
					Extra datatypes.JSONType[model.ExtraContent] `gorm:"comment:额外信息(tags、weburl等)"`
				}
				if err := tx.Migrator().DropColumn(&Datasets{}, "Extra"); err != nil {
					return err
				}
				return tx.Migrator().DropColumn(&Datasets{}, "Type")
			},
		},
		{
			ID: "202412241200", // 确保ID是唯一的
			Migrate: func(tx *gorm.DB) error {
				type Job struct {
					AlertEnabled bool `gorm:"type:boolean;default:true;comment:是否启用通知"`
				}
				return tx.Migrator().AddColumn(&Job{}, "AlertEnabled")
			},
			Rollback: func(tx *gorm.DB) error {
				type Job struct {
					AlertEnabled bool `gorm:"type:boolean;default:true;comment:是否启用通知"`
				}
				return tx.Migrator().DropColumn(&Job{}, "AlertEnabled")
			},
		},
		{
			ID: "202503061740",
			Migrate: func(tx *gorm.DB) error {
				type Job struct {
					ProfileData datatypes.JSONType[*monitor.ProfileData] `gorm:"comment:作业的性能数据"`
				}
				return tx.Migrator().AddColumn(&Job{}, "ProfileData")
			},
			Rollback: func(tx *gorm.DB) error {
				type Job struct {
					ProfileData datatypes.JSONType[*monitor.ProfileData] `gorm:"comment:作业的性能数据"`
				}
				return tx.Migrator().DropColumn(&Job{}, "ProfileData")
			},
		},
		{
			ID: "202503251830",
			Migrate: func(tx *gorm.DB) error {
				type JobTemplate struct {
					gorm.Model
					Name     string `gorm:"not null;type:varchar(256)"`
					Describe string `gorm:"type:varchar(512)"`
					Document string `gorm:"type:text"`
					Template string `gorm:"type:text"`
					UserID   uint   `gorm:"index"`
					User     model.User
				}

				// 明确指定表名
				if err := tx.Table("jobtemplates").Migrator().CreateTable(&JobTemplate{}); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable("jobtemplates") // 删除 jobtemplates 表
			},
		},
		{
			ID: "202504050201", // 确保ID是唯一的
			Migrate: func(tx *gorm.DB) error {
				type Job struct {
					LockedTimestamp time.Time `gorm:"comment:作业锁定时间"`
				}
				return tx.Migrator().AddColumn(&Job{}, "LockedTimestamp")
			},
			Rollback: func(tx *gorm.DB) error {
				type Job struct {
					LockedTimestamp time.Time `gorm:"comment:作业锁定时间"`
				}
				return tx.Migrator().DropColumn(&Job{}, "LockedTimestamp")
			},
		},
		{
			ID: "202504061413", // 确保ID是唯一的
			Migrate: func(tx *gorm.DB) error {
				type User struct {
					LastEmailVerifiedAt time.Time `gorm:"comment:最后一次邮箱验证时间"`
				}
				return tx.Migrator().AddColumn(&User{}, "LastEmailVerifiedAt")
			},
			Rollback: func(tx *gorm.DB) error {
				type User struct {
					LastEmailVerifiedAt time.Time `gorm:"comment:最后一次邮箱验证时间"`
				}
				return tx.Migrator().DropColumn(&User{}, "LastEmailVerifiedAt")
			},
		},
		{
			ID: "202504112350", // 确保ID是唯一的
			//nolint:dupl // ignore duplicate code
			Migrate: func(tx *gorm.DB) error {
				type Job struct {
					ScheduleData     *datatypes.JSONType[*model.ScheduleData]           `gorm:"comment:作业的调度数据"`
					Events           *datatypes.JSONType[[]v1.Event]                    `gorm:"comment:作业的事件 (运行时、失败时采集)"`
					TerminatedStates *datatypes.JSONType[[]v1.ContainerStateTerminated] `gorm:"comment:作业的终止状态 (运行时、失败时采集)"`
				}
				if err := tx.Migrator().AddColumn(&Job{}, "ScheduleData"); err != nil {
					return err
				}
				if err := tx.Migrator().AddColumn(&Job{}, "Events"); err != nil {
					return err
				}
				if err := tx.Migrator().AddColumn(&Job{}, "TerminatedStates"); err != nil {
					return err
				}
				return nil
			},
			//nolint:dupl // ignore duplicate code
			Rollback: func(tx *gorm.DB) error {
				type Job struct {
					ScheduleData     *datatypes.JSONType[*model.ScheduleData]           `gorm:"comment:作业的调度数据"`
					Events           *datatypes.JSONType[[]v1.Event]                    `gorm:"comment:作业的事件 (运行时、失败时采集)"`
					TerminatedStates *datatypes.JSONType[[]v1.ContainerStateTerminated] `gorm:"comment:作业的终止状态 (运行时、失败时采集)"`
				}
				if err := tx.Migrator().DropColumn(&Job{}, "ScheduleData"); err != nil {
					return err
				}
				if err := tx.Migrator().DropColumn(&Job{}, "Events"); err != nil {
					return err
				}
				if err := tx.Migrator().DropColumn(&Job{}, "TerminatedStates"); err != nil {
					return err
				}
				return nil
			},
		},
		{
			ID: "202504181353", // Ensure the ID is unique
			Migrate: func(tx *gorm.DB) error {
				type Alert struct {
					gorm.Model
					JobName        string    `gorm:"type:varchar(255);not null;comment:作业名" json:"jobName"`
					AlertType      string    `gorm:"type:varchar(255);not null;comment:邮件类型" json:"alertType"`
					AlertTimestamp time.Time `gorm:"comment:邮件发送时间"`
					AllowRepeat    bool      `gorm:"type:boolean;default:false;comment:是否允许重复发送"`
					SendCount      int       `gorm:"not null;comment:邮件发送次数"`
				}

				// Create the table for alerts
				if err := tx.Migrator().CreateTable(&Alert{}); err != nil {
					return err
				}

				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				// Drop the alerts table if rolling back
				return tx.Migrator().DropTable("alerts")
			},
		},
		{
			ID: "202504221200", // 确保ID是唯一的
			Migrate: func(tx *gorm.DB) error {
				type AITask struct {
					DeletedAt gorm.DeletedAt `gorm:"index"`
				}

				// Add the DeletedAt column to the AITask table
				if err := tx.Migrator().AddColumn(&AITask{}, "DeletedAt"); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				type AITask struct {
					DeletedAt gorm.DeletedAt `gorm:"index"`
				}

				// Drop the DeletedAt column from the AITask table
				if err := tx.Migrator().DropColumn(&AITask{}, "DeletedAt"); err != nil {
					return err
				}
				return nil
			},
		},
		{
			ID: "202504272234",
			Migrate: func(tx *gorm.DB) error {
				type Resource struct {
					// Resource relationship
					Type *model.CraterResourceType `gorm:"type:varchar(32);comment:资源类型" json:"type"`
				}

				// Add the Type and Networks columns to the Resource tableturn err

				if err := tx.Migrator().AddColumn(&Resource{}, "Type"); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				type Resource struct {
					// Resource relationship
					Type *model.CraterResourceType `gorm:"type:varchar(32);comment:资源类型" json:"type"`
				}

				// Drop the Type and Networks columns from the Resource table
				if err := tx.Migrator().DropColumn(&Resource{}, "Type"); err != nil {
					return err
				}
				return nil
			},
		},
		{
			ID: "202504272311", // 确保ID是唯一的
			Migrate: func(tx *gorm.DB) error {
				type ResourceNetwork struct {
					gorm.Model
					ResourceID uint `gorm:"primaryKey;comment:资源ID" json:"resourceId"`
					NetworkID  uint `gorm:"primaryKey;comment:网络ID" json:"networkId"`

					Resource model.Resource `gorm:"foreignKey:ResourceID;constraint:OnDelete:CASCADE;" json:"resource"`
					Network  model.Resource `gorm:"foreignKey:NetworkID;constraint:OnDelete:CASCADE;" json:"network"`
				}
				// Create the table for resource networks
				if err := tx.Migrator().CreateTable(&ResourceNetwork{}); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				// Drop the resource_networks table if rolling back
				return tx.Migrator().DropTable("resource_networks")
			},
		},
		//nolint:dupl// 相似的migrate代码
		{
			ID: "202504281510",
			Migrate: func(tx *gorm.DB) error {
				type Kaniko struct {
					// Resource relationship
					Tags datatypes.JSONType[[]string] `gorm:"null;comment:镜像标签"`
				}

				// Add the Type and Networks columns to the Resource tableturn err

				if err := tx.Migrator().AddColumn(&Kaniko{}, "Tags"); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				type Kaniko struct {
					// Resource relationship
					Tags datatypes.JSONType[[]string] `gorm:"null;comment:镜像标签"`
				}

				// Drop the Type and Networks columns from the Resource table
				if err := tx.Migrator().DropColumn(&Kaniko{}, "Tags"); err != nil {
					return err
				}
				return nil
			},
		},
		//nolint:dupl// 相似的migrate代码
		{
			ID: "202504281511",
			Migrate: func(tx *gorm.DB) error {
				type Image struct {
					// Resource relationship
					Tags datatypes.JSONType[[]string] `gorm:"null;comment:镜像标签"`
				}

				// Add the Type and Networks columns to the Resource tableturn err

				if err := tx.Migrator().AddColumn(&Image{}, "Tags"); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				type Image struct {
					// Resource relationship
					Tags datatypes.JSONType[[]string] `gorm:"null;comment:镜像标签"`
				}

				// Drop the Type and Networks columns from the Resource table
				if err := tx.Migrator().DropColumn(&Image{}, "Tags"); err != nil {
					return err
				}
				return nil
			},
		},
		{
			ID: "202505061457",
			Migrate: func(tx *gorm.DB) error {
				type Kaniko struct {
					Template string `gorm:"type:text;comment:镜像的模板配置"`
				}
				// Add the Type and Networks columns to the Resource tableturn err
				if err := tx.Migrator().AddColumn(&Kaniko{}, "Template"); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				type Kaniko struct {
					Template string `gorm:"type:text;comment:镜像的模板配置"`
				}
				// Drop the Type and Networks columns from the Resource table
				if err := tx.Migrator().DropColumn(&Kaniko{}, "Template"); err != nil {
					return err
				}
				return nil
			},
		},
		{
			ID: "202505192046",
			Migrate: func(tx *gorm.DB) error {
				type ImageUser struct {
					gorm.Model
					ImageID uint
					Image   model.Image
					UserID  uint
					User    model.User
				}

				// 明确指定表名
				if err := tx.Table("image_users").Migrator().CreateTable(&ImageUser{}); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable("image_users") // 删除 imageuser 表
			},
		},
		{
			ID: "202505192047",
			Migrate: func(tx *gorm.DB) error {
				type ImageAccount struct {
					gorm.Model
					ImageID   uint
					Image     model.Image
					AccountID uint
					Account   model.Account
				}

				// 明确指定表名
				if err := tx.Table("image_accounts").Migrator().CreateTable(&ImageAccount{}); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable("image_accounts") // 删除 image_accounts 表
			},
		},
		{
			ID: "202507141714",
			Migrate: func(tx *gorm.DB) error {
				type CudaBaseImage struct {
					gorm.Model
					Label      string `gorm:"type:varchar(128);not null;comment:image label showed in UI"`
					ImageLabel string `gorm:"uniqueIndex;type:varchar(128);null;comment:image label for imagelink generate"`
					Value      string `gorm:"type:varchar(512);comment:Full Cuda Image Link"`
				}

				// 明确指定表名
				if err := tx.Table("cuda_base_images").Migrator().CreateTable(&CudaBaseImage{}); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable("cuda_base_images")
			},
		},
		//nolint:dupl// 相似的migrate代码
		{
			ID: "202507291446",
			Migrate: func(tx *gorm.DB) error {
				type Kaniko struct {
					Archs datatypes.JSONType[[]string] `gorm:"null;comment:镜像架构"`
				}
				if err := tx.Migrator().AddColumn(&Kaniko{}, "Archs"); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				type Kaniko struct {
					Archs datatypes.JSONType[[]string] `gorm:"null;comment:镜像架构"`
				}
				if err := tx.Migrator().DropColumn(&Kaniko{}, "Archs"); err != nil {
					return err
				}
				return nil
			},
		},
		//nolint:dupl// 相似的migrate代码
		{
			ID: "202507291447",
			Migrate: func(tx *gorm.DB) error {
				type Image struct {
					Archs datatypes.JSONType[[]string] `gorm:"null;comment:镜像架构"`
				}
				if err := tx.Migrator().AddColumn(&Image{}, "Archs"); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				type Image struct {
					Archs datatypes.JSONType[[]string] `gorm:"null;comment:镜像架构"`
				}
				if err := tx.Migrator().DropColumn(&Image{}, "Archs"); err != nil {
					return err
				}
				return nil
			},
		},
		{
			ID: "202508041548",
			Migrate: func(tx *gorm.DB) error {
				type ApprovalOrder struct {
					gorm.Model
					Name        string                                         `gorm:"type:varchar(256);not null;comment:审批订单名称"`
					Type        model.ApprovalOrderType                        `gorm:"type:varchar(32);not null;default:job;comment:审批订单类型"`
					Status      model.ApprovalOrderStatus                      `gorm:"type:varchar(32);not null;default:Pending;comment:审批订单状态"`
					Content     datatypes.JSONType[model.ApprovalOrderContent] `gorm:"comment:审批订单内容"`
					ReviewNotes string                                         `gorm:"type:varchar(512);comment:审批备注"`
					CreatorID   uint                                           `gorm:"comment:创建者ID"`
					ReviewerID  uint                                           `gorm:"comment:审批者ID"`
				}
				// 明确指定表名
				if err := tx.Table("approval_orders").Migrator().CreateTable(&ApprovalOrder{}); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable("approval_orders")
			},
		},
		{
			ID: "202508241756",
			Migrate: func(tx *gorm.DB) error {
				// ResourceVGPU is the table for GPU and VGPU resource relationships
				// It stores the one-to-one association between GPU resources and VGPU resources
				type ResourceVGPU struct {
					gorm.Model
					// GPU resource ID (nvidia.com/gpu)
					GPUResourceID uint `gorm:"not null;comment:GPU资源ID" json:"gpuResourceId"`
					// VGPU resource ID (nvidia.com/gpucores or nvidia.com/gpumem)
					VGPUResourceID uint `gorm:"not null;comment:VGPU资源ID" json:"vgpuResourceId"`

					// Configuration range
					Min         *int    `gorm:"comment:最小值" json:"min"`
					Max         *int    `gorm:"comment:最大值" json:"max"`
					Description *string `gorm:"type:text;comment:备注说明(用于区分是Cores还是Mem)" json:"description"`

					// Foreign key relationships
					GPUResource  model.Resource `gorm:"foreignKey:GPUResourceID;constraint:OnDelete:CASCADE;" json:"gpuResource"`
					VGPUResource model.Resource `gorm:"foreignKey:VGPUResourceID;constraint:OnDelete:CASCADE;" json:"vgpuResource"`
				}

				if err := tx.Migrator().CreateTable(&ResourceVGPU{}); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable(&model.ResourceVGPU{})
			},
		},
		{
			ID: "202509171000",
			Migrate: func(tx *gorm.DB) error {
				type Account struct {
					UserDefaultQuota datatypes.JSONType[model.QueueQuota] `gorm:"comment:账户中用户默认的资源配额模版"`
				}
				return tx.Migrator().AddColumn(&Account{}, "UserDefaultQuota")
			},
			Rollback: func(tx *gorm.DB) error {
				type Account struct {
					UserDefaultQuota datatypes.JSONType[model.QueueQuota] `gorm:"comment:账户中用户默认的资源配额模版"`
				}
				return tx.Migrator().DropColumn(&Account{}, "UserDefaultQuota")
			},
		},
		{
			ID: "202510272300",
			Migrate: func(tx *gorm.DB) error {
				type CronJobRecord struct {
					gorm.Model
					Name        string                    `gorm:"type:varchar(128);not null;index;comment:Cronjob名称" json:"name"`
					ExecuteTime time.Time                 `gorm:"not null;index;comment:执行时间" json:"executeTime"`
					Status      model.CronJobRecordStatus `gorm:"type:varchar(128);not null;index;default:unknown;comment:执行状态" json:"status"`
					Message     string                    `gorm:"type:text;comment:执行消息或错误信息" json:"message"`
					JobData     datatypes.JSON            `gorm:"type:jsonb;comment:任务数据(包含提醒和删除的任务列表)" json:"jobData"`
				}
				return tx.Table("cron_job_records").Migrator().CreateTable(&CronJobRecord{})
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable("cron_job_records")
			},
		},
		{
			ID: "202510202499",
			Migrate: func(tx *gorm.DB) error {
				type CronJobConfig struct {
					gorm.Model
					Name    string            `gorm:"type:varchar(128);not null;index;unique;comment:Cronjob配置名称" json:"name"`
					Type    model.CronJobType `gorm:"type:varchar(128);not null;index;comment:Cronjob类型" json:"type"`
					Spec    string            `gorm:"type:varchar(128);not null;index;comment:Cron调度规范" json:"spec"`
					Suspend bool              `gorm:"not null;default:false;comment:是否暂停执行" json:"suspend"`
					Config  datatypes.JSON    `gorm:"type:jsonb;comment:Cronjob配置数据" json:"config"`
					EntryID int               `gorm:"type:int;comment:Cronjob标识ID" json:"entry_id"`
				}
				if err := tx.Table("cron_job_configs").Migrator().CreateTable(&CronJobConfig{}); err != nil {
					return err
				}

				initialConfigs := []*CronJobConfig{
					{
						Name:    "clean-long-time-job",
						Type:    model.CronJobTypeCleanerFunc,
						Spec:    "*/5 * * * *",
						Suspend: true,
						Config:  datatypes.JSON(`{"batchDays": "4", "interactiveDays": 4}`),
						EntryID: -1,
					},
					{
						Name:    "clean-low-gpu-util-job",
						Type:    model.CronJobTypeCleanerFunc,
						Spec:    "*/5 * * * *",
						Suspend: true,
						Config:  datatypes.JSON(`{"util": 0, "waitTime": 30, "timeRange": 90}`),
						EntryID: -1,
					},
					{
						Name:    "clean-waiting-jupyter",
						Type:    model.CronJobTypeCleanerFunc,
						Spec:    "*/5 * * * *",
						Suspend: true,
						Config:  datatypes.JSON(`{"waitMinitues": 5}`),
						EntryID: -1,
					},
				}

				for _, config := range initialConfigs {
					if err := tx.Where("name = ?", config.Name).FirstOrCreate(&config).Error; err != nil {
						return err
					}
				}

				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable("cron_job_configs")
			},
		},
		{
			ID: "202511061031",
			Migrate: func(tx *gorm.DB) error {
				type CronJobConfig struct {
					Suspend *bool                     `gorm:"not null;default:false;comment:是否暂停执行" json:"suspend"`
					Status  model.CronJobConfigStatus `gorm:"type:varchar(128);index;default:unknown;comment:执行状态" json:"status"`
				}
				if err := tx.Migrator().AddColumn(&CronJobConfig{}, "Status"); err != nil {
					return err
				}
				// suspend == true -> suspended
				if err := tx.Model(&CronJobConfig{}).
					Where("suspend = ?", true).
					Update("status", model.CronJobConfigStatusSuspended).Error; err != nil {
					return err
				}
				// suspend == false -> idle
				if err := tx.Model(&CronJobConfig{}).
					Where("suspend = ?", false).
					Update("status", model.CronJobConfigStatusIdle).Error; err != nil {
					return err
				}

				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				type CronJobConfig struct {
					Status model.CronJobConfigStatus `gorm:"type:varchar(128);index;default:unknown;comment:执行状态" json:"status"`
				}
				return tx.Migrator().DropColumn(&CronJobConfig{}, "Status")
			},
		},
		{
			ID: "202511101503",
			Migrate: func(tx *gorm.DB) error {
				type CronJobConfig struct {
					Suspend *bool `gorm:"not null;default:true;comment:是否暂停执行" json:"suspend"`
				}
				if err := tx.Migrator().DropColumn(&CronJobConfig{}, "Suspend"); err != nil {
					return err
				}

				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				type CronJobConfig struct {
					Suspend *bool `gorm:"not null;default:true;comment:是否暂停执行" json:"suspend"`
				}
				if err := tx.Migrator().AddColumn(&CronJobConfig{}, "Suspend"); err != nil {
					return err
				}
				return nil
			},
		},
		{
			ID: "202511131200",
			Migrate: func(tx *gorm.DB) error {
				type ModelDownload struct {
					gorm.Model
					Name            string `gorm:"type:varchar(512);not null;uniqueIndex:idx_download_unique,priority:1;comment:模型/数据集名称"`
					Source          string `gorm:"type:varchar(32);not null;default:modelscope;uniqueIndex:idx_download_unique,priority:2;comment:下载来源"`
					Category        string `gorm:"type:varchar(32);not null;default:model;uniqueIndex:idx_download_unique,priority:3;comment:类别(模型/数据集)"`
					Revision        string `gorm:"type:varchar(128);uniqueIndex:idx_download_unique,priority:4;comment:版本/分支/commit"`
					Path            string `gorm:"type:varchar(512);not null;comment:实际下载路径"`
					SizeBytes       int64  `gorm:"default:0;comment:文件总大小(字节)"`
					DownloadedBytes int64  `gorm:"default:0;comment:已下载大小(字节)"`
					DownloadSpeed   string `gorm:"type:varchar(32);comment:下载速度(如: 10MB/s)"`
					Status          string `gorm:"type:varchar(32);not null;default:Pending;comment:下载状态"`
					Message         string `gorm:"type:text;comment:状态消息(错误信息等)"`
					JobName         string `gorm:"type:varchar(256);comment:K8s Job名称"`
					CreatorID       uint   `gorm:"not null;comment:首个发起下载的用户ID"`
					ReferenceCount  int    `gorm:"default:0;comment:引用计数"`
				}
				return tx.Migrator().CreateTable(&ModelDownload{})
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable("model_downloads")
			},
		},
		{
			ID: "202511131210",
			Migrate: func(tx *gorm.DB) error {
				type UserModelDownload struct {
					ID              uint      `gorm:"primaryKey"`
					UserID          uint      `gorm:"not null;uniqueIndex:idx_user_download,priority:1"`
					ModelDownloadID uint      `gorm:"not null;uniqueIndex:idx_user_download,priority:2"`
					CreatedAt       time.Time `gorm:"comment:用户添加此下载的时间"`
				}
				return tx.Migrator().CreateTable(&UserModelDownload{})
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable("user_model_downloads")
			},
		},
		{
			ID: "202512061528",
			Migrate: func(tx *gorm.DB) error {
				type SystemConfig struct {
					Key   string `gorm:"primarykey;size:100;comment:配置项的键"`
					Value string `gorm:"type:text;comment:配置项的值"`
				}
				type GpuAnalysis struct {
					ID                uint `gorm:"primarykey"`
					CreatedAt         time.Time
					DeletedAt         gorm.DeletedAt     `gorm:"index;comment:软删除时间戳"` // 必须显式定义为 gorm.DeletedAt
					JobID             uint               `gorm:"index;comment:关联的作业ID，用于跳转，但不设外键约束"`
					JobName           string             `gorm:"index;comment:关联的作业名称 (冗余字段，用于显示)"`
					UserID            uint               `gorm:"index;comment:关联的用户ID，用于统计"`
					UserName          string             `gorm:"comment:提交作业的用户名 (冗余字段，用于显示)"`
					PodName           string             `gorm:"index;comment:被分析的Pod名称"`
					Namespace         string             `gorm:"comment:Pod所在的命名空间"`
					Phase1Score       int                `gorm:"comment:基于监控数据的初步评分"`
					Phase2Score       int                `gorm:"comment:结合脚本内容的二次评分"`
					Phase1LLMReason   string             `gorm:"type:text;comment:LLM给出的初步分析理由"`
					Phase2LLMReason   string             `gorm:"type:text;comment:LLM给出的二次分析理由"`
					LLMVersion        string             `gorm:"size:100;comment:使用的LLM模型版本"`
					Command           string             `gorm:"type:text;comment:GPU进程的启动命令"`
					ScriptContent     string             `gorm:"type:text;comment:获取到的脚本内容" json:"-"`
					HistoricalMetrics string             `gorm:"type:text;comment:用于分析的历史指标摘要(JSON格式)"`
					ReviewStatus      model.ReviewStatus `gorm:"default:1;comment:审核状态 (1: Pending, 2: Confirmed, 3: Ignored)"`
				}
				return tx.Migrator().CreateTable(&GpuAnalysis{}, &SystemConfig{})
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable(&model.GpuAnalysis{}, &model.SystemConfig{})
			},
		},
		{
			ID: "202512261300",
			Migrate: func(tx *gorm.DB) error {
				config := &model.CronJobConfig{
					Name:    "clean-waiting-custom",
					Type:    model.CronJobTypeCleanerFunc,
					Spec:    "*/5 * * * *",
					Status:  model.CronJobConfigStatusSuspended,
					Config:  datatypes.JSON(`{"waitMinitues": 5, "jobTypes": ["custom"]}`),
					EntryID: -1,
				}
				if err := tx.Where("name = ?", config.Name).FirstOrCreate(&config).Error; err != nil {
					return err
				}

				// 2. Update clean-waiting-jupyter
				if err := tx.Model(&model.CronJobConfig{}).
					Where("name = ?", "clean-waiting-jupyter").
					Update("config", datatypes.JSON(`{"waitMinitues": 5, "jobTypes": ["jupyter"]}`)).Error; err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				if err := tx.Unscoped().Where("name = ?", "clean-waiting-custom").Delete(&model.CronJobConfig{}).Error; err != nil {
					return err
				}
				if err := tx.Model(&model.CronJobConfig{}).
					Where("name = ?", "clean-waiting-jupyter").
					Update("config", datatypes.JSON(`{"waitMinitues": 5}`)).Error; err != nil {
					return err
				}
				return nil
			},
		},
		{
			ID: "202603170000",
			Migrate: func(tx *gorm.DB) error {
				return tx.AutoMigrate(&model.OperationLog{})
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable(&model.OperationLog{})
			},
		},
		{
			ID: "202603311930",
			Migrate: func(tx *gorm.DB) error {
				type Account struct {
					BillingIssueAmount        *int64     `gorm:"comment:账户周期发放点数额度(内部微点, 为空表示未配置)"`
					BillingIssuePeriodMinutes *int       `gorm:"comment:账户周期发放间隔分钟(<=0表示关闭, 为空表示未配置)"`
					BillingLastIssuedAt       *time.Time `gorm:"comment:账户上次发放时间"`
				}
				type UserAccount struct {
					BillingIssueAmountOverride *int64 `gorm:"comment:用户在账户内的周期发放额度覆盖(内部微点, 为空表示沿用账户配置)"`
					PeriodFreeBalance          int64  `gorm:"not null;default:0;comment:用户在当前周期的免费额度剩余(内部微点)"`
				}
				type User struct {
					ExtraBalance int64 `gorm:"type:bigint;not null;default:0;comment:用户额外点数余额(内部微点, 充值/奖励)"`
				}
				type Job struct {
					LastSettledAt     *time.Time `gorm:"comment:作业上次结算时间"`
					BilledPointsTotal int64      `gorm:"not null;default:0;comment:作业累计已结算点数(内部微点)"`
				}
				type Resource struct {
					UnitPrice int64 `gorm:"not null;default:0;comment:资源单位价格(内部微点, 展示为点数/单位/小时)"`
				}

				if err := tx.Migrator().AddColumn(&Account{}, "BillingIssueAmount"); err != nil {
					return err
				}
				if err := tx.Migrator().AddColumn(&Account{}, "BillingIssuePeriodMinutes"); err != nil {
					return err
				}
				if err := tx.Migrator().AddColumn(&Account{}, "BillingLastIssuedAt"); err != nil {
					return err
				}
				if err := tx.Migrator().AddColumn(&UserAccount{}, "BillingIssueAmountOverride"); err != nil {
					return err
				}
				if err := tx.Migrator().AddColumn(&UserAccount{}, "PeriodFreeBalance"); err != nil {
					return err
				}
				if err := tx.Migrator().AddColumn(&User{}, "ExtraBalance"); err != nil {
					return err
				}
				if err := tx.Migrator().AddColumn(&Job{}, "LastSettledAt"); err != nil {
					return err
				}
				if err := tx.Migrator().AddColumn(&Job{}, "BilledPointsTotal"); err != nil {
					return err
				}
				if err := tx.Migrator().AddColumn(&Resource{}, "UnitPrice"); err != nil {
					return err
				}

				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				type Account struct {
					BillingIssueAmount        *int64     `gorm:"comment:账户周期发放点数额度(内部微点, 为空表示未配置)"`
					BillingIssuePeriodMinutes *int       `gorm:"comment:账户周期发放间隔分钟(<=0表示关闭, 为空表示未配置)"`
					BillingLastIssuedAt       *time.Time `gorm:"comment:账户上次发放时间"`
				}
				type UserAccount struct {
					BillingIssueAmountOverride *int64 `gorm:"comment:用户在账户内的周期发放额度覆盖(内部微点, 为空表示沿用账户配置)"`
					PeriodFreeBalance          int64  `gorm:"not null;default:0;comment:用户在当前周期的免费额度剩余(内部微点)"`
				}
				type User struct {
					ExtraBalance int64 `gorm:"type:bigint;not null;default:0;comment:用户额外点数余额(内部微点, 充值/奖励)"`
				}
				type Job struct {
					LastSettledAt     *time.Time `gorm:"comment:作业上次结算时间"`
					BilledPointsTotal int64      `gorm:"not null;default:0;comment:作业累计已结算点数(内部微点)"`
				}
				type Resource struct {
					UnitPrice int64 `gorm:"not null;default:0;comment:资源单位价格(内部微点, 展示为点数/单位/小时)"`
				}

				if err := tx.Migrator().DropColumn(&Account{}, "BillingIssueAmount"); err != nil {
					return err
				}
				if err := tx.Migrator().DropColumn(&Account{}, "BillingIssuePeriodMinutes"); err != nil {
					return err
				}
				if err := tx.Migrator().DropColumn(&Account{}, "BillingLastIssuedAt"); err != nil {
					return err
				}
				if err := tx.Migrator().DropColumn(&UserAccount{}, "BillingIssueAmountOverride"); err != nil {
					return err
				}
				if err := tx.Migrator().DropColumn(&UserAccount{}, "PeriodFreeBalance"); err != nil {
					return err
				}
				if err := tx.Migrator().DropColumn(&User{}, "ExtraBalance"); err != nil {
					return err
				}
				if err := tx.Migrator().DropColumn(&Job{}, "LastSettledAt"); err != nil {
					return err
				}
				if err := tx.Migrator().DropColumn(&Job{}, "BilledPointsTotal"); err != nil {
					return err
				}
				return tx.Migrator().DropColumn(&Resource{}, "UnitPrice")
			},
		},
		{
			ID: "202603111300",
			Migrate: func(tx *gorm.DB) error {
				type Job struct {
					ID    uint   `gorm:"primaryKey"`
					Queue string `gorm:"type:varchar(256);index:idx_jobs_queue;comment:作业提交的volcano队列"`
				}

				if err := tx.Migrator().AddColumn(&Job{}, "Queue"); err != nil {
					return err
				}
				return tx.Migrator().CreateIndex(&Job{}, "Queue")
			},
			Rollback: func(tx *gorm.DB) error {
				type Job struct {
					Queue string `gorm:"type:varchar(256);index:idx_jobs_queue;comment:作业提交的volcano队列"`
				}

				if err := tx.Migrator().DropIndex(&Job{}, "Queue"); err != nil {
					return err
				}
				return tx.Migrator().DropColumn(&Job{}, "Queue")
			},
		},
		{
			ID: "202603140930",
			Migrate: func(tx *gorm.DB) error {
				type QueueQuotaLimit struct {
					gorm.Model
					Name                  string                                `gorm:"uniqueIndex;type:varchar(256);not null;comment:队列名字"`
					Enabled               bool                                  `gorm:"not null;default:false;comment:是否启用队列资源限制"`
					PrequeueCandidateSize int                                   `gorm:"not null;default:10;comment:Prequeue 候选作业集大小"`
					Quota                 datatypes.JSONType[map[string]string] `gorm:"type:jsonb;comment:队列内资源限制"`
				}
				return tx.Table("queue_quotas").Migrator().CreateTable(&QueueQuotaLimit{})
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable("queue_quotas")
			},
		},
		{
			ID: "202604011747",
			Migrate: func(tx *gorm.DB) error {
				type Job struct {
					gorm.Model
					ScheduleType *int `gorm:"index:idx_jobs_schedule_type;default:1;not null;comment:调度类型"`
				}
				if err := tx.Migrator().AddColumn(&Job{}, "ScheduleType"); err != nil {
					return err
				}
				return tx.Migrator().CreateIndex(&Job{}, "ScheduleType")
			},
			Rollback: func(tx *gorm.DB) error {
				type Job struct {
					ScheduleType *int `gorm:"index:idx_jobs_schedule_type;default:1;not null;comment:调度类型"`
				}
				if err := tx.Migrator().DropIndex(&Job{}, "ScheduleType"); err != nil {
					return err
				}
				return tx.Migrator().DropColumn(&Job{}, "ScheduleType")
			},
		},
		{
			ID: "202604041030",
			Migrate: func(tx *gorm.DB) error {
				type Job struct {
					gorm.Model
					WaitingToleranceSeconds *int64 `gorm:"comment:作业等待忍耐时间(秒)"`
				}
				return tx.Migrator().AddColumn(&Job{}, "WaitingToleranceSeconds")
			},
			Rollback: func(tx *gorm.DB) error {
				type Job struct {
					WaitingToleranceSeconds *int64 `gorm:"comment:作业等待忍耐时间(秒)"`
				}
				return tx.Migrator().DropColumn(&Job{}, "WaitingToleranceSeconds")
			},
		},
		{
			ID: "202604091400",
			Migrate: func(tx *gorm.DB) error {
				type PrequeueConfig struct {
					gorm.Model
					Key      string     `gorm:"uniqueIndex:idx_prequeue_configs_key;size:100;not null;comment:配置项的键"`
					Value    string     `gorm:"type:text;not null;comment:配置项的值"`
					ExpireAt *time.Time `gorm:"index:idx_prequeue_configs_expire_at;comment:配置项过期时间"`
				}
				migrator := tx.Table("prequeue_configs").Migrator()
				if err := migrator.CreateTable(&PrequeueConfig{}); err != nil {
					return err
				}
				if !migrator.HasIndex(&PrequeueConfig{}, "idx_prequeue_configs_key") {
					if err := migrator.CreateIndex(&PrequeueConfig{}, "idx_prequeue_configs_key"); err != nil {
						return err
					}
				}
				if !migrator.HasIndex(&PrequeueConfig{}, "idx_prequeue_configs_expire_at") {
					if err := migrator.CreateIndex(&PrequeueConfig{}, "idx_prequeue_configs_expire_at"); err != nil {
						return err
					}
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Migrator().DropTable("prequeue_configs")
			},
		},
		{
			ID: "202604161300",
			Migrate: func(tx *gorm.DB) error {
				defaults := map[string]string{
					"backfill_enabled":    strconv.FormatBool(false),
					"queue_quota_enabled": strconv.FormatBool(false),
				}

				for key, value := range defaults {
					var count int64
					if err := tx.Table("prequeue_configs").Where("key = ?", key).Count(&count).Error; err != nil {
						return err
					}
					if count > 0 {
						continue
					}
					if err := tx.Table("prequeue_configs").Create(map[string]any{
						"created_at": time.Now(),
						"updated_at": time.Now(),
						"key":        key,
						"value":      value,
					}).Error; err != nil {
						return err
					}
				}

				return tx.Table("prequeue_configs").Where("key = ?", "enabled").Delete(nil).Error
			},
			Rollback: func(tx *gorm.DB) error {
				if err := tx.Table("prequeue_configs").Where("key IN ?", []string{
					"backfill_enabled",
					"queue_quota_enabled",
				}).Delete(nil).Error; err != nil {
					return err
				}

				var count int64
				if err := tx.Table("prequeue_configs").Where("key = ?", "enabled").Count(&count).Error; err != nil {
					return err
				}
				if count > 0 {
					return nil
				}

				return tx.Table("prequeue_configs").Create(map[string]any{
					"created_at": time.Now(),
					"updated_at": time.Now(),
					"key":        "enabled",
					"value":      strconv.FormatBool(false),
				}).Error
			},
		},
		{
			ID: "202604171200",
			Migrate: func(tx *gorm.DB) error {
				defaults := map[string]string{
					"activate_ticker_interval_seconds": strconv.FormatInt(5, 10),
					"max_total_activations_per_round":  strconv.FormatInt(500, 10),
				}
				for key, value := range defaults {
					var count int64
					if err := tx.Table("prequeue_configs").Where("key = ?", key).Count(&count).Error; err != nil {
						return err
					}
					if count > 0 {
						continue
					}
					if err := tx.Table("prequeue_configs").Create(map[string]any{
						"created_at": time.Now(),
						"updated_at": time.Now(),
						"key":        key,
						"value":      value,
					}).Error; err != nil {
						return err
					}
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Table("prequeue_configs").Where("key IN ?", []string{
					"activate_ticker_interval_seconds",
					"max_total_activations_per_round",
				}).Delete(nil).Error
			},
		},
		{
			ID: "202604141700",
			Migrate: func(tx *gorm.DB) error {
				type Dataset struct {
					MountCount int `gorm:"column:mount_count;not null;default:0;comment:mount count"`
				}
				return tx.Migrator().AddColumn(&Dataset{}, "MountCount")
			},
			Rollback: func(tx *gorm.DB) error {
				type Dataset struct {
					MountCount int `gorm:"column:mount_count;not null;default:0;comment:mount count"`
				}
				return tx.Migrator().DropColumn(&Dataset{}, "MountCount")
			},
		},
		{
			ID: "202604261000",
			Migrate: func(tx *gorm.DB) error {
				type QueueQuotaLimit struct {
					Enabled               bool
					PrequeueCandidateSize int `gorm:"not null;default:10;comment:Prequeue 候选作业集大小"`
				}
				migrator := tx.Table("queue_quotas").Migrator()
				if err := migrator.DropColumn(&QueueQuotaLimit{}, "enabled"); err != nil {
					return err
				}
				if err := migrator.DropColumn(&QueueQuotaLimit{}, "prequeue_candidate_size"); err != nil {
					return err
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				type QueueQuotaLimit struct {
					Enabled               bool `gorm:"not null;default:false;comment:是否启用队列资源限制"`
					PrequeueCandidateSize int  `gorm:"not null;default:10;comment:Prequeue 候选作业集大小"`
				}
				migrator := tx.Table("queue_quotas").Migrator()
				if err := migrator.AddColumn(&QueueQuotaLimit{}, "enabled"); err != nil {
					return err
				}
				if err := migrator.AddColumn(&QueueQuotaLimit{}, "prequeue_candidate_size"); err != nil {
					return err
				}
				return nil
			},
		},
		{
			ID: "202607100100",
			Migrate: func(tx *gorm.DB) error {
				for _, index := range jobListIndexes() {
					if err := tx.Exec(index.create).Error; err != nil {
						return err
					}
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				indexes := jobListIndexes()
				for index := len(indexes) - 1; index >= 0; index-- {
					if err := tx.Exec(indexes[index].drop).Error; err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			ID: "202607111400",
			Migrate: func(tx *gorm.DB) error {
				type ModelDownload struct {
					Logs        string     `gorm:"type:text;comment:终态时保存的Pod日志(K8s Job被GC后仍可查看)"`
					LogsSavedAt *time.Time `gorm:"comment:日志保存时间"`
				}
				migrator := tx.Table("model_downloads").Migrator()
				if err := migrator.AddColumn(&ModelDownload{}, "Logs"); err != nil {
					return err
				}
				return migrator.AddColumn(&ModelDownload{}, "LogsSavedAt")
			},
			Rollback: func(tx *gorm.DB) error {
				type ModelDownload struct {
					Logs        string     `gorm:"type:text"`
					LogsSavedAt *time.Time `gorm:""`
				}
				migrator := tx.Table("model_downloads").Migrator()
				if err := migrator.DropColumn(&ModelDownload{}, "Logs"); err != nil {
					return err
				}
				return migrator.DropColumn(&ModelDownload{}, "LogsSavedAt")
			},
		},
		{
			ID: "202607111930",
			Migrate: func(tx *gorm.DB) error {
				type ModelDownload struct {
					Organization    string     `gorm:"type:varchar(128);comment:源站组织或作者"`
					LogoURL         string     `gorm:"type:varchar(512);comment:源站组织头像地址"`
					SourceURL       string     `gorm:"type:varchar(512);comment:源站仓库详情地址"`
					SourceDownloads int64      `gorm:"default:0;comment:源站下载次数"`
					SourceLikes     int64      `gorm:"default:0;comment:源站点赞次数"`
					SourceUpdatedAt *time.Time `gorm:"comment:源站更新时间"`
				}
				migrator := tx.Table("model_downloads").Migrator()
				for _, field := range []string{"Organization", "LogoURL", "SourceURL", "SourceDownloads", "SourceLikes", "SourceUpdatedAt"} {
					if err := migrator.AddColumn(&ModelDownload{}, field); err != nil {
						return err
					}
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				type ModelDownload struct {
					Organization    string
					LogoURL         string
					SourceURL       string
					SourceDownloads int64
					SourceLikes     int64
					SourceUpdatedAt *time.Time
				}
				migrator := tx.Table("model_downloads").Migrator()
				for _, field := range []string{"SourceUpdatedAt", "SourceLikes", "SourceDownloads", "SourceURL", "LogoURL", "Organization"} {
					if err := migrator.DropColumn(&ModelDownload{}, field); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			ID: "202607112045",
			Migrate: func(tx *gorm.DB) error {
				type ModelDownload struct {
					MetadataRefreshedAt *time.Time `gorm:"comment:源站元数据刷新时间;index"`
				}
				return tx.Table("model_downloads").Migrator().AddColumn(&ModelDownload{}, "MetadataRefreshedAt")
			},
			Rollback: func(tx *gorm.DB) error {
				type ModelDownload struct {
					MetadataRefreshedAt *time.Time
				}
				return tx.Table("model_downloads").Migrator().DropColumn(&ModelDownload{}, "MetadataRefreshedAt")
			},
		},
		{
			ID: "202607112100",
			Migrate: func(tx *gorm.DB) error {
				type Dataset struct {
					SizeBytes int64 `gorm:"not null;default:0;comment:资源文件总大小(字节)"`
				}
				return tx.Table("datasets").Migrator().AddColumn(&Dataset{}, "SizeBytes")
			},
			Rollback: func(tx *gorm.DB) error {
				type Dataset struct {
					SizeBytes int64
				}
				return tx.Table("datasets").Migrator().DropColumn(&Dataset{}, "SizeBytes")
			},
		},
		{
			ID: "202607112110",
			Migrate: func(tx *gorm.DB) error {
				type ModelDownload struct {
					Status              string     `gorm:"index:idx_download_metadata_refresh,priority:1"`
					MetadataRefreshedAt *time.Time `gorm:"index:idx_download_metadata_refresh,priority:2"`
				}
				return tx.Table("model_downloads").Migrator().CreateIndex(
					&ModelDownload{}, "idx_download_metadata_refresh",
				)
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Table("model_downloads").Migrator().DropIndex(
					&model.ModelDownload{}, "idx_download_metadata_refresh",
				)
			},
		},
		{
			ID: "202607112120",
			Migrate: func(tx *gorm.DB) error {
				migrator := tx.Table("model_downloads").Migrator()
				for _, field := range []string{
					"DisplayName", "SourceDescription", "SourceReadme", "License", "Task", "Library", "ModelType",
					"ParameterCount", "SourcePrivate", "SourceGated", "SourceLoginRequired", "SourceCreatedAt",
				} {
					if err := migrator.AddColumn(&modelDownloadSourceMetadataMigration{}, field); err != nil {
						return err
					}
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				migrator := tx.Table("model_downloads").Migrator()
				for _, field := range []string{
					"SourceCreatedAt", "SourceLoginRequired", "SourceGated", "SourcePrivate", "ParameterCount",
					"ModelType", "Library", "Task", "License", "SourceReadme", "SourceDescription", "DisplayName",
				} {
					if err := migrator.DropColumn(&modelDownloadSourceMetadataMigration{}, field); err != nil {
						return err
					}
				}
				return nil
			},
		},
		{
			ID: "202607112130",
			Migrate: func(tx *gorm.DB) error {
				type ModelDownload struct {
					Status   string `gorm:"index:idx_download_resource_lookup,priority:1"`
					Name     string `gorm:"index:idx_download_resource_lookup,priority:2"`
					Category string `gorm:"index:idx_download_resource_lookup,priority:3"`
				}
				return tx.Table("model_downloads").Migrator().CreateIndex(
					&ModelDownload{}, "idx_download_resource_lookup",
				)
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Table("model_downloads").Migrator().DropIndex(
					&model.ModelDownload{}, "idx_download_resource_lookup",
				)
			},
		},
		modelDatasetSourceMigration(),
		{
			ID: "202607171900",
			Migrate: func(tx *gorm.DB) error {
				type User struct {
					BannedTimestamp *time.Time     `gorm:"index;comment:用户封禁截止时间，晚于当前时间表示封禁中"`
					BanRestrictions datatypes.JSON `gorm:"type:jsonb;not null;default:'{}';comment:最近一次封禁配置的限制内容，仅在封禁截止时间有效时生效"`
				}
				if err := addColumnIfMissing(tx, "users", &User{}, "BannedTimestamp"); err != nil {
					return err
				}
				if err := createIndexIfMissing(tx, "users", &User{}, "BannedTimestamp"); err != nil {
					return err
				}
				if err := addColumnIfMissing(tx, "users", &User{}, "BanRestrictions"); err != nil {
					return err
				}

				type UserBanRecord struct {
					ID              uint           `gorm:"primarykey"`
					CreatedAt       time.Time      `gorm:"index:idx_user_ban_records_created_at"`
					UserID          uint           `gorm:"index:idx_user_ban_records_user_id;not null"`
					UserName        string         `gorm:"type:varchar(64);not null"`
					OperatorID      uint           `gorm:"index:idx_user_ban_records_operator_id;not null"`
					OperatorName    string         `gorm:"type:varchar(64);not null"`
					Action          string         `gorm:"type:varchar(16);not null"`
					BannedTimestamp *time.Time     `gorm:"comment:操作后的封禁截止时间，为空表示解除封禁"`
					BanRestrictions datatypes.JSON `gorm:"type:jsonb;not null;default:'{}';comment:操作后的封禁限制内容"`
					Reason          string         `gorm:"type:text;not null"`
				}
				migrator := tx.Table("user_ban_records").Migrator()
				if !tx.Migrator().HasTable("user_ban_records") {
					if err := migrator.CreateTable(&UserBanRecord{}); err != nil {
						return err
					}
				}
				if err := addColumnIfMissing(
					tx, "user_ban_records", &UserBanRecord{}, "BanRestrictions",
				); err != nil {
					return err
				}
				for _, index := range []string{
					"idx_user_ban_records_created_at",
					"idx_user_ban_records_user_id",
					"idx_user_ban_records_operator_id",
				} {
					if migrator.HasIndex(&UserBanRecord{}, index) {
						continue
					}
					if err := migrator.CreateIndex(&UserBanRecord{}, index); err != nil {
						return err
					}
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				if tx.Migrator().HasTable("user_ban_records") {
					if err := tx.Migrator().DropTable("user_ban_records"); err != nil {
						return err
					}
				}
				type User struct {
					BannedTimestamp *time.Time
					BanRestrictions datatypes.JSON
				}
				if err := dropColumnIfPresent(tx, "users", &User{}, "BanRestrictions"); err != nil {
					return err
				}
				if err := dropIndexIfPresent(tx, "users", &User{}, "BannedTimestamp"); err != nil {
					return err
				}
				return dropColumnIfPresent(tx, "users", &User{}, "BannedTimestamp")
			},
		},
		modelDownloadSubmissionMigration(),
		storageQuotaMigration(),
		{
			ID: "202609010950",
			Migrate: func(tx *gorm.DB) error {
				if !tx.Migrator().HasTable("prequeue_configs") {
					return nil
				}
				var rows []struct {
					Key   string
					Value string
				}
				if err := tx.Table("prequeue_configs").
					Where("deleted_at IS NULL AND (expire_at IS NULL OR expire_at > ?)", time.Now()).
					Find(&rows).Error; err != nil {
					return err
				}
				legacy := make(map[string]string, len(rows))
				for _, row := range rows {
					legacy[row.Key] = row.Value
				}

				values := map[string]string{}
				quotaEnabled, quotaErr := strconv.ParseBool(legacy["queue_quota_enabled"])
				backfillEnabled, backfillErr := strconv.ParseBool(legacy["backfill_enabled"])
				if quotaErr == nil {
					values["QUEUE_QUOTA_ENABLED"] = strconv.FormatBool(quotaEnabled)
				}
				if quotaErr == nil || backfillErr == nil {
					values["SCHEDULER_EXTENDER_ENABLED"] = strconv.FormatBool(quotaEnabled || backfillEnabled)
				}
				tolerance, toleranceErr := strconv.ParseInt(legacy["normal_job_waiting_tolerance_seconds"], 10, 64)
				if toleranceErr == nil && tolerance > 0 {
					values["JOB_WAITING_TOLERANCE_SECONDS"] = strconv.FormatInt(tolerance, 10)
				}

				for key, value := range values {
					var count int64
					if err := tx.Table("system_configs").Where("key = ?", key).Count(&count).Error; err != nil {
						return err
					}
					if count > 0 {
						continue
					}
					if err := tx.Table("system_configs").Create(map[string]any{"key": key, "value": value}).Error; err != nil {
						return err
					}
				}
				return nil
			},
			Rollback: func(tx *gorm.DB) error {
				return tx.Table("system_configs").Where("key IN ?", []string{
					"SCHEDULER_EXTENDER_ENABLED",
					"QUEUE_QUOTA_ENABLED",
					"JOB_WAITING_TOLERANCE_SECONDS",
				}).Delete(nil).Error
			},
		},
		{
			ID: "202609011000",
			Migrate: func(tx *gorm.DB) error {
				return dropTableIfPresent(tx, "prequeue_configs")
			},
			Rollback: func(tx *gorm.DB) error {
				type PrequeueConfig struct {
					gorm.Model
					Key      string     `gorm:"uniqueIndex:idx_prequeue_configs_key;size:100;not null;comment:配置项的键"`
					Value    string     `gorm:"type:text;not null;comment:配置项的值"`
					ExpireAt *time.Time `gorm:"index:idx_prequeue_configs_expire_at;comment:配置项过期时间"`
				}
				return createTableIfMissing(tx, &PrequeueConfig{})
			},
		},
		{
			ID: "202609011200",
			Migrate: func(tx *gorm.DB) error {
				type Job struct {
					ScheduleType *int `gorm:"index:idx_jobs_schedule_type;default:1;not null;comment:调度类型"`
				}
				if tx.Table("jobs").Migrator().HasColumn(&Job{}, "ScheduleType") {
					if err := tx.Table("jobs").
						Where("schedule_type = 0 AND deleted_at IS NULL").
						Update("last_settled_at", time.Now()).Error; err != nil {
						return err
					}
				}
				if err := dropIndexIfPresent(tx, "jobs", &Job{}, "ScheduleType"); err != nil {
					return err
				}
				return dropColumnIfPresent(tx, "jobs", &Job{}, "ScheduleType")
			},
			Rollback: func(tx *gorm.DB) error {
				type Job struct {
					ScheduleType *int `gorm:"index:idx_jobs_schedule_type;default:1;not null;comment:调度类型"`
				}
				if err := addColumnIfMissing(tx, "jobs", &Job{}, "ScheduleType"); err != nil {
					return err
				}
				return createIndexIfMissing(tx, "jobs", &Job{}, "ScheduleType")
			},
		},
		{
			ID: "202609071000",
			Migrate: func(tx *gorm.DB) error {
				type Job struct {
					PodGroupPhase string `gorm:"comment:volcano PodGroup 的原始 phase"`
				}
				return addColumnIfMissing(tx, "jobs", &Job{}, "PodGroupPhase")
			},
			Rollback: func(tx *gorm.DB) error {
				type Job struct {
					PodGroupPhase string `gorm:"comment:volcano PodGroup 的原始 phase"`
				}
				return dropColumnIfPresent(tx, "jobs", &Job{}, "PodGroupPhase")
			},
		},
		userContainerSysAdminMigration(),
		{
			ID: "202610291500",
			Migrate: func(tx *gorm.DB) error {
				if err := createTableIfMissing(tx, &model.UserLLMConfig{}); err != nil {
					return err
				}
				if err := createTableIfMissing(tx, &model.AgentConversation{}); err != nil {
					return err
				}
				if err := createTableIfMissing(tx, &model.AgentRun{}); err != nil {
					return err
				}
				return createTableIfMissing(tx, &model.AgentMessage{})
			},
			Rollback: func(tx *gorm.DB) error {
				if err := dropTableIfPresent(tx, &model.AgentMessage{}); err != nil {
					return err
				}
				if err := dropTableIfPresent(tx, &model.AgentRun{}); err != nil {
					return err
				}
				if err := dropTableIfPresent(tx, &model.AgentConversation{}); err != nil {
					return err
				}
				return dropTableIfPresent(tx, &model.UserLLMConfig{})
			},
		},
		approvalOrderReviewerMigration(),
		userLastLoginMigration(),
		{
			ID: "202611220001",
			Migrate: func(tx *gorm.DB) error {
				type ResourceUsageDaily struct {
					StatDate              time.Time `gorm:"type:date;primaryKey;comment:统计日期(UTC)"`
					UserID                uint      `gorm:"primaryKey;autoIncrement:false;index:idx_daily_usage_user;comment:用户ID"`
					AccountID             uint      `gorm:"primaryKey;autoIncrement:false;index:idx_daily_usage_account;comment:账户ID"`
					ResourceName          string    `gorm:"type:varchar(255);primaryKey;comment:资源名称(空串表示日进度标记)"`
					UsageSeconds          float64   `gorm:"type:numeric(30,9);not null;comment:分配用量(资源单位秒)"`
					EffectiveUsageSeconds float64   `gorm:"type:numeric(30,9);not null;comment:估算有效用量(资源单位秒)"`
					ProfiledUsageSeconds  float64   `gorm:"type:numeric(30,9);not null;comment:已评估分配用量(资源单位秒)"`
					CoveredUntil          time.Time `gorm:"not null;comment:统计覆盖截止时间"`
					IsComplete            bool      `gorm:"not null;default:false;comment:当日统计是否完成"`

					UpdatedAt time.Time `gorm:"not null;autoUpdateTime:false;comment:统计水位更新时间"`
				}
				if !tx.Migrator().HasTable("resource_usage_daily") {
					if err := tx.Table("resource_usage_daily").Migrator().CreateTable(&ResourceUsageDaily{}); err != nil {
						return err
					}
				}
				config := model.CronJobConfig{
					Name:    "aggregate-resource-usage-daily",
					Type:    model.CronJobTypePatrolFunc,
					Spec:    "CRON_TZ=UTC */20 * * * *",
					Status:  model.CronJobConfigStatusIdle,
					Config:  datatypes.JSON(`{}`),
					EntryID: -1,
				}
				return tx.Where("name = ?", config.Name).FirstOrCreate(&config).Error
			},
			Rollback: func(tx *gorm.DB) error {
				if err := tx.Where("name = ?", "aggregate-resource-usage-daily").Unscoped().Delete(&model.CronJobConfig{}).Error; err != nil {
					return err
				}
				if tx.Migrator().HasTable("resource_usage_daily") {
					return tx.Migrator().DropTable("resource_usage_daily")
				}
				return nil
			},
		},
		fileUploadTableMigration("202611290001", &model.FileUploadSession{}),
		fileUploadColumnsMigration("202611290002", "SHA256", "StagingKey"),
		fileUploadColumnsMigration("202611290003", "QueuedAt", "LeaseUntil"),
		fileUploadTableMigration("202611290004", &model.FileUploadEvent{}),
		agentRunActionMigration(),
		datasetReclaimMigration(),
		jobClientInfoMigration(),
		uploadRecoveryMigration(),
		buildDownloadClientInfoMigration(),
		noticeMigration(),
		noticeCapabilityMigration(),
		imageBuildRecoveryMigration(),
		userSSOMigration(),
		{
			ID:       "202612230002",
			Migrate:  func(tx *gorm.DB) error { return tx.AutoMigrate(&model.DeviceLogin{}) },
			Rollback: func(tx *gorm.DB) error { return dropTableIfPresent(tx, &model.DeviceLogin{}) },
		},
		{
			ID: "202612290001",
			Migrate: func(tx *gorm.DB) error {
				// A platform username alone cannot prove ownership of a CAS identity.
				return createIndexIfMissing(tx, "users", &model.User{}, "CASLoginName")
			},
			Rollback: func(tx *gorm.DB) error {
				return dropIndexIfPresent(tx, "users", &model.User{}, "CASLoginName")
			},
		},
		{
			ID: "202612081820",
			Migrate: func(tx *gorm.DB) error {
				type Kaniko struct {
					PublishedDigest *string `gorm:"type:varchar(71);comment:构建产物的镜像 digest"`
				}
				type Image struct {
					ImageLink string `gorm:"type:varchar(512);not null"`
				}
				return tx.Transaction(func(tx *gorm.DB) error {
					migrator := tx.Migrator()
					if err := migrator.AddColumn(&Kaniko{}, "PublishedDigest"); err != nil {
						return err
					}
					return migrator.AlterColumn(&Image{}, "ImageLink")
				})
			},
			Rollback: func(tx *gorm.DB) error {
				type Kaniko struct {
					PublishedDigest *string
				}
				type Image struct {
					ImageLink string `gorm:"type:varchar(128);not null;check:image_link_rollback_length,char_length(image_link) <= 128"`
				}
				return tx.Transaction(func(tx *gorm.DB) error {
					migrator := tx.Migrator()
					// PostgreSQL's explicit varchar cast truncates longer links.
					if err := migrator.CreateConstraint(&Image{}, "image_link_rollback_length"); err != nil {
						return err
					}
					if err := migrator.AlterColumn(&Image{}, "ImageLink"); err != nil {
						return err
					}
					if err := migrator.DropConstraint(&Image{}, "image_link_rollback_length"); err != nil {
						return err
					}
					return migrator.DropColumn(&Kaniko{}, "PublishedDigest")
				})
			},
		},
	}
}

func main() {
	db := query.GetDB()
	m := gormigrate.New(db, gormigrate.DefaultOptions, migrations())
	m.InitSchema(func(tx *gorm.DB) error {
		err := tx.AutoMigrate(
			&model.DeviceLogin{},
			&model.User{},
			&model.Account{},
			&model.UserAccount{},
			&model.ModelDatasetSource{},
			&model.Dataset{},
			&model.AccountDataset{},
			&model.UserDataset{},
			&model.Resource{},
			&model.ResourceUsageDaily{},
			&model.Job{},
			&model.AITask{},
			&model.Kaniko{},
			&model.Image{},
			&model.Jobtemplate{},
			&model.Alert{},
			&model.ImageAccount{},
			&model.ImageUser{},
			&model.CudaBaseImage{},
			&model.ApprovalOrder{},
			&model.FileUploadSession{},
			&model.FileUploadEvent{},
			&model.ResourceNetwork{},
			&model.ResourceVGPU{},
			&model.ModelDownload{},
			&model.ModelDatasetDiscovery{},
			&model.UserModelDownload{},
			&model.ModelDownloadSubmission{},
			&model.CronJobConfig{},
			&model.CronJobRecord{},
			&model.GpuAnalysis{},
			&model.SystemConfig{},
			&model.OperationLog{},
			&model.Notice{},
			&model.NoticeRead{},
			&model.QueueQuotaLimit{},
			&model.UserBanRecord{},
			&model.UserSpaceSize{},
			&model.UserLLMConfig{},
			&model.AgentConversation{},
			&model.AgentRun{},
			&model.AgentMessage{},
		)
		if err != nil {
			return err
		}

		if err := createDatasetReclaimIndexes(tx); err != nil {
			return err
		}
		if err := createUploadHistoryIndex(tx); err != nil {
			return err
		}

		// create default account
		account := model.Account{
			Name:     "default",
			Nickname: "公共账户",
			Space:    "/public",
			Quota:    datatypes.NewJSONType(model.QueueQuota{}),
		}

		res := tx.Create(&account)
		if res.Error != nil {
			return res.Error
		}

		// create default admin user, add to default queue
		// 1. generate a random name and password
		var name, password string
		var ok bool
		if name, ok = os.LookupEnv("CRATER_ADMIN_USERNAME"); !ok {
			return fmt.Errorf("ADMIN_NAME is required for initial admin user")
		}
		if password, ok = os.LookupEnv("CRATER_ADMIN_PASSWORD"); !ok {
			return fmt.Errorf("ADMIN_PASSWORD is required for initial admin user")
		}
		hashedPassword, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			return err
		}
		// 2. create a user with the name and password
		user := model.User{
			Name:     name,
			Nickname: "管理员",
			Password: ptr.To(string(hashedPassword)),
			Role:     model.RoleAdmin, // todo: change to model.RoleUser
			Status:   model.StatusActive,
			Space:    "u-admin",
			Attributes: datatypes.NewJSONType(model.UserAttribute{
				ID:       1,
				Name:     name,
				Nickname: "管理员",
				Email:    ptr.To("admin@crater.io"),
				Teacher:  ptr.To("管理员"),
				Group:    ptr.To("管理员"),
				UID:      ptr.To("1001"),
				GID:      ptr.To("1001"),
			}),
		}

		res = tx.Create(&user)
		if res.Error != nil {
			return res.Error
		}

		// 3. add the user to the default queue
		userQueue := model.UserAccount{
			UserID:     user.ID,
			AccountID:  account.ID,
			Role:       model.RoleAdmin,
			AccessMode: model.AccessModeRW,
		}

		res = tx.Create(&userQueue)
		if res.Error != nil {
			return res.Error
		}

		// 4. print the name and password
		fmt.Printf(`Default admin user created:
	Name: %s
	Password: %s
		`, name, password)

		// 5. create initial cronjob configs
		initialCronJobConfigs := []*model.CronJobConfig{
			{
				Name:    "aggregate-resource-usage-daily",
				Type:    model.CronJobTypePatrolFunc,
				Spec:    "CRON_TZ=UTC */20 * * * *",
				Status:  model.CronJobConfigStatusIdle,
				Config:  datatypes.JSON(`{}`),
				EntryID: -1,
			},
			{
				Name:    "clean-long-time-job",
				Type:    model.CronJobTypeCleanerFunc,
				Spec:    "*/5 * * * *",
				Status:  model.CronJobConfigStatusSuspended,
				Config:  datatypes.JSON(`{"batchDays": 4, "interactiveDays": 4}`),
				EntryID: -1,
			},
			{
				Name:    "clean-low-gpu-util-job",
				Type:    model.CronJobTypeCleanerFunc,
				Spec:    "*/5 * * * *",
				Status:  model.CronJobConfigStatusSuspended,
				Config:  datatypes.JSON(`{"util": 0, "waitTime": 30, "timeRange": 90}`),
				EntryID: -1,
			},
			{
				Name:    "clean-waiting-jupyter",
				Type:    model.CronJobTypeCleanerFunc,
				Spec:    "*/5 * * * *",
				Status:  model.CronJobConfigStatusSuspended,
				Config:  datatypes.JSON(`{"waitMinitues": 5, "jobTypes": ["jupyter"]}`),
				EntryID: -1,
			},
			{
				Name:    "clean-waiting-custom",
				Type:    model.CronJobTypeCleanerFunc,
				Spec:    "*/5 * * * *",
				Status:  model.CronJobConfigStatusSuspended,
				Config:  datatypes.JSON(`{"waitMinitues": 5, "jobTypes": ["custom"]}`),
				EntryID: -1,
			},
		}

		for _, config := range initialCronJobConfigs {
			if err := tx.Where("name = ?", config.Name).FirstOrCreate(&config).Error; err != nil {
				return err
			}
		}

		return nil
	})

	if err := m.Migrate(); err != nil {
		panic(fmt.Errorf("could not migrate: %w", err))
	}
}

func storageQuotaMigration() *gormigrate.Migration {
	type userStorageColumns struct {
		SpaceQuota int64 `gorm:"type:bigint;default:-1"`
	}

	return &gormigrate.Migration{
		ID: "202608020001",
		Migrate: func(tx *gorm.DB) error {
			if err := tx.AutoMigrate(&model.UserSpaceSize{}); err != nil {
				return err
			}

			migrator := tx.Table("users").Migrator()
			if !migrator.HasColumn(&userStorageColumns{}, "SpaceQuota") {
				return migrator.AddColumn(&userStorageColumns{}, "SpaceQuota")
			}
			return nil
		},
		Rollback: func(tx *gorm.DB) error {
			migrator := tx.Table("users").Migrator()
			if migrator.HasColumn(&userStorageColumns{}, "SpaceQuota") {
				if err := migrator.DropColumn(&userStorageColumns{}, "SpaceQuota"); err != nil {
					return err
				}
			}
			return tx.Migrator().DropTable(&model.UserSpaceSize{})
		},
	}
}

type jobListIndex struct {
	create string
	drop   string
}

func jobListIndexes() []jobListIndex {
	return []jobListIndex{
		{
			create: `CREATE INDEX IF NOT EXISTS idx_jobs_creation_timestamp ON jobs (creation_timestamp DESC)`,
			drop:   `DROP INDEX IF EXISTS idx_jobs_creation_timestamp`,
		},
		{
			create: `CREATE INDEX IF NOT EXISTS idx_jobs_account_creation_timestamp ON jobs (account_id, creation_timestamp DESC)`,
			drop:   `DROP INDEX IF EXISTS idx_jobs_account_creation_timestamp`,
		},
		{
			create: `CREATE INDEX IF NOT EXISTS idx_jobs_user_creation_timestamp ON jobs (user_id, creation_timestamp DESC)`,
			drop:   `DROP INDEX IF EXISTS idx_jobs_user_creation_timestamp`,
		},
		{
			create: `CREATE INDEX IF NOT EXISTS idx_jobs_status_creation_timestamp ON jobs (status, creation_timestamp DESC)`,
			drop:   `DROP INDEX IF EXISTS idx_jobs_status_creation_timestamp`,
		},
		{
			create: `CREATE INDEX IF NOT EXISTS idx_jobs_type_creation_timestamp ON jobs (job_type, creation_timestamp DESC)`,
			drop:   `DROP INDEX IF EXISTS idx_jobs_type_creation_timestamp`,
		},
	}
}

func userContainerSysAdminMigration() *gormigrate.Migration {
	type userContainerPermission struct {
		ContainerSysAdminEnabled bool `gorm:"not null;default:false"`
	}
	return &gormigrate.Migration{
		ID: "202611021600",
		Migrate: func(tx *gorm.DB) error {
			return addColumnIfMissing(tx, "users", &userContainerPermission{}, "ContainerSysAdminEnabled")
		},
		Rollback: func(tx *gorm.DB) error {
			return dropColumnIfPresent(tx, "users", &userContainerPermission{}, "ContainerSysAdminEnabled")
		},
	}
}

func agentRunActionMigration() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "202612011200",
		Migrate: func(tx *gorm.DB) error {
			for _, field := range []string{"TriggerToolCallID", "AccountID", "Context"} {
				if err := addColumnIfMissing(tx, "agent_runs", &model.AgentRun{}, field); err != nil {
					return err
				}
			}
			return createIndexIfMissing(tx, "agent_runs", &model.AgentRun{}, "TriggerToolCallID")
		},
		Rollback: func(tx *gorm.DB) error {
			if err := dropIndexIfPresent(tx, "agent_runs", &model.AgentRun{}, "TriggerToolCallID"); err != nil {
				return err
			}
			for _, field := range []string{"Context", "AccountID", "TriggerToolCallID"} {
				if err := dropColumnIfPresent(tx, "agent_runs", &model.AgentRun{}, field); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func approvalOrderReviewerMigration() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "202611121600",
		Migrate: func(tx *gorm.DB) error {
			// Both the old uint model and the pointer model use a nullable column.
			// Older databases without the reviewer foreign key may contain zero IDs.
			return tx.Table("approval_orders").
				Where("reviewer_id = ?", model.InvalidUserID).
				Update("reviewer_id", nil).Error
		},
		Rollback: func(_ *gorm.DB) error {
			// Keep NULL: restoring zero IDs would violate the reviewer foreign key.
			// No schema change is needed when rolling back the Go representation.
			return nil
		},
	}
}

func fileUploadTableMigration(id string, table any) *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: id,
		Migrate: func(tx *gorm.DB) error {
			return createTableIfMissing(tx, table)
		},
		Rollback: func(tx *gorm.DB) error {
			return tx.Migrator().DropTable(table)
		},
	}
}

func fileUploadColumnsMigration(id string, columns ...string) *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: id,
		Migrate: func(tx *gorm.DB) error {
			session := &model.FileUploadSession{}
			migrator := tx.Migrator()
			for _, column := range columns {
				if migrator.HasColumn(session, column) {
					continue
				}
				if err := migrator.AddColumn(session, column); err != nil {
					return err
				}
			}
			return nil
		},
		Rollback: func(tx *gorm.DB) error {
			session := &model.FileUploadSession{}
			migrator := tx.Migrator()
			for _, column := range columns {
				if err := migrator.DropColumn(session, column); err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func createUploadHistoryIndex(tx *gorm.DB) error {
	return tx.Exec("CREATE INDEX IF NOT EXISTS idx_upload_task_history ON approval_orders (creator_id, created_at DESC, id DESC) " +
		"WHERE type = 'large-file-upload' AND deleted_at IS NULL").Error
}

func uploadRecoveryMigration() *gormigrate.Migration {
	m := fileUploadColumnsMigration("202612060001", "LastProgressAt", "StageReservedBytes", "StageReservedAt",
		"VerificationAttempt", "VerifyUntil", "FailureReason")
	addColumns := m.Migrate
	m.Migrate = func(tx *gorm.DB) error {
		if err := addColumns(tx); err != nil {
			return err
		}
		if err := createUploadHistoryIndex(tx); err != nil {
			return err
		}
		// Preserve the retention window and capacity already consumed by pre-upgrade sessions.
		return tx.Model(&model.FileUploadSession{}).
			Where("confirmed_bytes > 0 AND status <> ? AND last_progress_at IS NULL", model.FileUploadSessionCompleted).
			UpdateColumns(map[string]any{"last_progress_at": gorm.Expr("updated_at"), "stage_reserved_bytes": gorm.Expr("confirmed_bytes")}).Error
	}
	dropColumns := m.Rollback
	m.Rollback = func(tx *gorm.DB) error {
		if err := tx.Exec("DROP INDEX IF EXISTS idx_upload_task_history").Error; err != nil {
			return err
		}
		return dropColumns(tx)
	}
	return m
}

func noticeMigration() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: "202612070002",
		Migrate: func(tx *gorm.DB) error {
			return createTableIfMissing(tx, &model.Notice{})
		},
		Rollback: func(tx *gorm.DB) error {
			return dropTableIfPresent(tx, &model.Notice{})
		},
	}
}

func noticeCapabilityMigration() *gormigrate.Migration {
	columns := []string{
		"Category",
		"Severity",
		"Audience",
		"UserID",
		"Source",
		"SourceKey",
		"TemplateKey",
		"TemplateParams",
		"RelatedType",
		"RelatedID",
		"CreatedBy",
	}
	return &gormigrate.Migration{
		ID: "202612090001",
		Migrate: func(tx *gorm.DB) error {
			for _, field := range columns {
				if err := addColumnIfMissing(tx, "notices", &model.Notice{}, field); err != nil {
					return err
				}
			}
			statements := []string{
				"CREATE UNIQUE INDEX IF NOT EXISTS idx_notices_source_key ON notices (source_key)",
				"CREATE INDEX IF NOT EXISTS idx_notices_audience_user ON notices (audience, user_id)",
				"CREATE INDEX IF NOT EXISTS idx_notices_severity ON notices (severity)",
				"CREATE INDEX IF NOT EXISTS idx_notices_source ON notices (source)",
			}
			for _, statement := range statements {
				if err := tx.Exec(statement).Error; err != nil {
					return err
				}
			}
			return createTableIfMissing(tx, &model.NoticeRead{})
		},
		Rollback: func(tx *gorm.DB) error {
			if err := ensureNoPersonalNoticesBeforeRollback(tx); err != nil {
				return err
			}
			if err := dropTableIfPresent(tx, &model.NoticeRead{}); err != nil {
				return err
			}
			indexes := []string{
				"idx_notices_source",
				"idx_notices_severity",
				"idx_notices_audience_user",
				"idx_notices_source_key",
			}
			for _, index := range indexes {
				if err := tx.Exec("DROP INDEX IF EXISTS " + index).Error; err != nil {
					return err
				}
			}
			columnNames := map[string]string{
				"Category":       "category",
				"Severity":       "severity",
				"Audience":       "audience",
				"UserID":         "user_id",
				"Source":         "source",
				"SourceKey":      "source_key",
				"TemplateKey":    "template_key",
				"TemplateParams": "template_params",
				"RelatedType":    "related_type",
				"RelatedID":      "related_id",
				"CreatedBy":      "created_by",
			}
			for i := len(columns) - 1; i >= 0; i-- {
				field := columns[i]
				if !tx.Migrator().HasColumn(&model.Notice{}, field) {
					continue
				}
				if err := tx.Exec("ALTER TABLE notices DROP COLUMN " + columnNames[field]).Error; err != nil {
					return err
				}
			}
			return nil
		},
	}
}

func ensureNoPersonalNoticesBeforeRollback(tx *gorm.DB) error {
	if !tx.Migrator().HasTable(&model.Notice{}) ||
		!tx.Migrator().HasColumn(&model.Notice{}, "Audience") {
		return nil
	}
	noticeQuery := tx.Unscoped().Model(&model.Notice{}).
		Where("audience = ?", model.NoticeAudienceUser)
	if tx.Migrator().HasColumn(&model.Notice{}, "UserID") {
		noticeQuery = noticeQuery.Or("user_id IS NOT NULL")
	}
	var personalCount int64
	if err := noticeQuery.Count(&personalCount).Error; err != nil {
		return err
	}
	if personalCount > 0 {
		return fmt.Errorf(
			"cannot roll back notice capability migration: %d personal notification(s) exist; retain or remove them before rollback",
			personalCount,
		)
	}
	return nil
}

func jobClientInfoMigration() *gormigrate.Migration {
	type Job struct {
		ClientInfo datatypes.JSON `gorm:"type:jsonb;comment:作业创建客户端元数据"`
	}
	return &gormigrate.Migration{
		ID: "202612011900",
		Migrate: func(tx *gorm.DB) error {
			return addColumnIfMissing(tx, "jobs", &Job{}, "ClientInfo")
		},
		Rollback: func(tx *gorm.DB) error {
			return dropColumnIfPresent(tx, "jobs", &Job{}, "ClientInfo")
		},
	}
}

// buildDownloadClientInfoMigration records the UA-derived source of image
// builds and downloads. Existing rows stay NULL and are shown as unknown.
func buildDownloadClientInfoMigration() *gormigrate.Migration {
	type Kaniko struct {
		ClientInfo datatypes.JSON `gorm:"type:jsonb;comment:镜像构建创建客户端元数据"`
	}
	type ModelDownload struct {
		ClientInfo datatypes.JSON `gorm:"type:jsonb;comment:下载任务创建客户端元数据"`
	}
	return &gormigrate.Migration{
		ID: "202612070001",
		Migrate: func(tx *gorm.DB) error {
			if err := addColumnIfMissing(tx, "kanikos", &Kaniko{}, "ClientInfo"); err != nil {
				return err
			}
			return addColumnIfMissing(tx, "model_downloads", &ModelDownload{}, "ClientInfo")
		},
		Rollback: func(tx *gorm.DB) error {
			if err := dropColumnIfPresent(tx, "model_downloads", &ModelDownload{}, "ClientInfo"); err != nil {
				return err
			}
			return dropColumnIfPresent(tx, "kanikos", &Kaniko{}, "ClientInfo")
		},
	}
}

// A dedicated nullable column keeps historical users unknown until their next login.
func userLastLoginMigration() *gormigrate.Migration {
	type User struct {
		LastLoginAt *time.Time `gorm:"comment:最后一次成功登录时间"`
	}
	return &gormigrate.Migration{
		ID: "202611150001",
		Migrate: func(tx *gorm.DB) error {
			return addColumnIfMissing(tx, "users", &User{}, "LastLoginAt")
		},
		Rollback: func(tx *gorm.DB) error {
			return dropColumnIfPresent(tx, "users", &User{}, "LastLoginAt")
		},
	}
}

func imageBuildRecoveryMigration() *gormigrate.Migration {
	type recoveryColumns struct {
		Submission datatypes.JSON `gorm:"type:jsonb"`
	}
	return &gormigrate.Migration{
		ID:       "202612231200",
		Migrate:  func(tx *gorm.DB) error { return addColumnIfMissing(tx, "kanikos", &recoveryColumns{}, "Submission") },
		Rollback: func(tx *gorm.DB) error { return dropColumnIfPresent(tx, "kanikos", &recoveryColumns{}, "Submission") },
	}
}

func userSSOMigration() *gormigrate.Migration {
	type User struct {
		EmployeeNumber *string `gorm:"index;type:varchar(64)"`
		CASLoginName   *string `gorm:"type:text"`
	}
	return &gormigrate.Migration{
		ID: "202612230001",
		Migrate: func(tx *gorm.DB) error {
			for _, field := range []string{"EmployeeNumber", "CASLoginName"} {
				if err := addColumnIfMissing(tx, "users", &User{}, field); err != nil {
					return err
				}
			}
			if !tx.Migrator().HasIndex(&User{}, "EmployeeNumber") {
				return tx.Migrator().CreateIndex(&User{}, "EmployeeNumber")
			}
			return nil
		},
		Rollback: func(tx *gorm.DB) error {
			if tx.Migrator().HasIndex(&User{}, "EmployeeNumber") {
				if err := tx.Migrator().DropIndex(&User{}, "EmployeeNumber"); err != nil {
					return err
				}
			}
			if err := dropColumnIfPresent(tx, "users", &User{}, "CASLoginName"); err != nil {
				return err
			}
			return dropColumnIfPresent(tx, "users", &User{}, "EmployeeNumber")
		},
	}
}
