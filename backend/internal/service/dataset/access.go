package dataset

import (
	"context"

	"gorm.io/gen/field"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/util"
)

// ShareCondition matches a direct user grant or a grant to the active or public account.
func ShareCondition(ctx context.Context, q *query.Query, token util.JWTMessage) field.Expr {
	d := q.Dataset
	ud := q.UserDataset
	ad := q.AccountDataset
	userGrants := ud.WithContext(ctx).Select(ud.DatasetID).Where(ud.UserID.Eq(token.UserID))
	accountGrants := ad.WithContext(ctx).Select(ad.DatasetID).
		Where(ad.AccountID.In(model.DefaultAccountID, token.AccountID))
	datasetID := d.WithContext(ctx).Columns(d.ID)
	return field.Or(datasetID.In(userGrants), datasetID.In(accountGrants))
}
