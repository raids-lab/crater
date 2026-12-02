package reclaim

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"gorm.io/datatypes"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
)

const postgresDialect = "postgres"

var likePath = strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_")

func databasePath(column string) string {
	return model.ReclaimPathSQL(column)
}

func matchingPaths(tx *gorm.DB, column string, paths []string) *gorm.DB {
	if len(paths) == 0 {
		return tx.Where("1 = 0")
	}
	if tx.Name() == postgresDialect {
		column = databasePath(column)
	}
	roots := make(map[string]struct{})
	exact := make(map[string]struct{})
	public, _ := StoragePath(PublicPath(""))
	for _, relative := range paths {
		if relative == "" {
			return tx
		}
		roots[relative] = struct{}{}
		if relative == public {
			roots["public"] = struct{}{}
		} else if sub, ok := strings.CutPrefix(relative, public+"/"); ok {
			roots["public/"+sub] = struct{}{}
		}
	}
	var conditions []clause.Expression
	for relative := range roots {
		conditions = append(conditions, clause.Expr{SQL: column + " LIKE ? ESCAPE ?", Vars: []any{likePath.Replace(relative) + "/%", "\\"}})
		for directory := relative; directory != "." && directory != ""; directory = path.Dir(directory) {
			exact[directory] = struct{}{}
		}
	}
	values := make([]string, 0, len(exact))
	for value := range exact {
		values = append(values, value)
	}
	slices.Sort(values)
	conditions = append(conditions, clause.Expr{SQL: column + " IN ?", Vars: []any{values}})
	return tx.Where(clause.Or(conditions...))
}

func lockDatasets(tx *gorm.DB, paths []string) ([]model.Dataset, error) {
	var rows []model.Dataset
	err := matchingPaths(tx.Unscoped().Model(&model.Dataset{}), "url", paths).
		Clauses(clause.Locking{Strength: "UPDATE"}).Order("id").Find(&rows).Error
	if err != nil {
		return nil, err
	}
	valid := rows[:0]
	for i := range rows {
		if _, err := datasetStoragePath(rows[i].URL); err == nil {
			valid = append(valid, rows[i])
		}
	}
	return valid, nil
}

func resourceDatasets(tx *gorm.DB) *gorm.DB {
	return tx.Unscoped().Model(&model.Dataset{}).Where("type IN ?", []model.DataType{model.DataTypeModel, model.DataTypeDataset})
}

func matchingDownloads(tx *gorm.DB, paths []string) *gorm.DB {
	return matchingPaths(tx.Unscoped().Model(&model.ModelDownload{}), "path", paths)
}

func matchingActiveDownloads(tx *gorm.DB, paths []string) *gorm.DB {
	return matchingDownloads(tx, paths).Where("deleted_at IS NULL AND status IN ?",
		[]model.ModelDownloadStatus{model.ModelDownloadStatusPending, model.ModelDownloadStatusDownloading, model.ModelDownloadStatusPaused})
}

// All callers save only dataset rows acquired in ascending ID order in this transaction.
func saveDatasetReclaim(tx *gorm.DB, rows []model.Dataset) error {
	if len(rows) == 0 {
		return nil
	}
	if tx.Name() != postgresDialect {
		for i := range rows {
			row := &rows[i]
			if err := tx.Unscoped().Model(row).UpdateColumns(map[string]any{
				"reclaim_info": row.ReclaimInfo, "reclaim_idle_since": row.ReclaimIdleSince,
			}).Error; err != nil {
				return err
			}
		}
		return nil
	}
	type change struct {
		ID        uint                  `json:"id"`
		Info      model.DataReclaimInfo `json:"info"`
		IdleSince any                   `json:"idle_since"`
	}
	changes := make([]change, 0, len(rows))
	for i := range rows {
		row := &rows[i]
		changes = append(changes, change{ID: row.ID, Info: row.ReclaimInfo.Data(), IdleSince: row.ReclaimIdleSince})
	}
	data, err := json.Marshal(changes)
	if err != nil {
		return err
	}
	update := tx.Exec(`UPDATE datasets AS d SET reclaim_info = changes.info, reclaim_idle_since = changes.idle_since
		FROM jsonb_to_recordset(CAST(? AS jsonb)) AS changes(id bigint, info jsonb, idle_since timestamptz)
		WHERE d.id = changes.id`, string(data))
	if update.Error != nil {
		return update.Error
	}
	if update.RowsAffected != int64(len(rows)) {
		return fmt.Errorf("a dataset changed during the reclaim update")
	}
	return nil
}

func setReclaimInfo(row *model.Dataset, info *model.DataReclaimInfo) {
	row.ReclaimInfo = datatypes.NewJSONType(*info)
}
