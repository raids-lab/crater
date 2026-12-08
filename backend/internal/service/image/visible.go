package image

import (
	"context"

	"gorm.io/gen/field"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"github.com/raids-lab/crater/dao/model"
	"github.com/raids-lab/crater/dao/query"
	"github.com/raids-lab/crater/internal/util"
)

// VisibleQuery is shared by management tables and the complete job-image selector.
func VisibleQuery(ctx context.Context, queries *query.Query, userID, accountID uint, isAdmin bool, search string) (*gorm.DB, clause.Expr) {
	i, u := queries.Image, queries.User
	visibility := visibilityExpression(ctx, queries, userID, accountID, isAdmin)
	db := i.WithContext(ctx).LeftJoin(u, i.UserID.EqCol(u.ID)).Where(i.ImageLink.Neq(""))
	if search != "" {
		pattern := util.ContainsPattern(search)
		db = db.Where(field.Or(i.ImageLink.Lower().Like(pattern), i.Description.Lower().Like(pattern),
			i.ImagePackName.Lower().Like(pattern), u.Name.Lower().Like(pattern), u.Nickname.Lower().Like(pattern)))
	}
	result := db.UnderlyingDB()
	if !isAdmin {
		result = result.Where(clause.Expr{SQL: "(?) IS NOT NULL", Vars: []any{visibility}})
	}
	return result, visibility
}

func visibilityExpression(ctx context.Context, queries *query.Query, userID, accountID uint, isAdmin bool) clause.Expr {
	i, ia, iu := queries.Image, queries.ImageAccount, queries.ImageUser
	accountImages := func(account uint) field.Expr {
		subquery := ia.WithContext(ctx).Select(ia.ImageID).Where(ia.AccountID.Eq(account)).UnderlyingDB()
		return field.ContainsSubQuery([]field.Expr{i.ID}, subquery)
	}
	public := field.Or(i.IsPublic.Is(true), accountImages(model.DefaultAccountID))
	if isAdmin {
		return clause.Expr{SQL: "CASE WHEN ? THEN ? ELSE ? END", Vars: []any{public.RawExpr(), string(model.Public), string(model.Private)}}
	}
	userImages := iu.WithContext(ctx).Select(iu.ImageID).Where(iu.UserID.Eq(userID)).UnderlyingDB()
	// Only the derived visibility label needs CASE. All IDs, labels and association
	// subqueries are bound by GORM; there is no formatted or concatenated SQL.
	return clause.Expr{
		SQL: "CASE WHEN ? THEN ? WHEN ? THEN ? WHEN ? THEN ? WHEN ? THEN ? ELSE NULL END",
		Vars: []any{public.RawExpr(), string(model.Public), accountImages(accountID).RawExpr(), string(model.AccountShare),
			i.UserID.Eq(userID).RawExpr(), string(model.Private),
			field.ContainsSubQuery([]field.Expr{i.ID}, userImages).RawExpr(), string(model.UserShare)},
	}
}
