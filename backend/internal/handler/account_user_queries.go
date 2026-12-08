package handler

import (
	"context"

	"gorm.io/gen/field"

	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/util"
)

func listUserAccountMemberships(ctx context.Context, userID uint) query.IUserAccountDo {
	a, ua := query.Account, query.UserAccount
	return ua.WithContext(ctx).
		Join(a, a.ID.EqCol(ua.AccountID), a.DeletedAt.IsNull()).
		Where(ua.UserID.Eq(userID))
}

func nameOrNicknameSearch(name, nickname *field.String, search string) field.Expr {
	pattern := util.ContainsPattern(search)
	return field.Or(name.Lower().Like(pattern), nickname.Lower().Like(pattern))
}
