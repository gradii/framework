package gorm

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/errors"
	mocksorm "github.com/gradii/framework/mocks/database/orm"
)

type subqUser struct {
	databaseorm.SoftDeletes

	ID     uint64      `gorm:"column:id;primaryKey;autoIncrement"`
	Name   string      `gorm:"column:name"`
	Status string      `gorm:"column:status"`
	Orders []*subqItem `gorm:"-"`
	Tags   []*subqTag  `gorm:"-"`
}

func (subqUser) TableName() string { return "subq_users" }

func (subqUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Orders": contractsorm.HasMany{
			Related:    &subqItem{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
		"Tags": contractsorm.Many2Many{
			Related:         &subqTag{},
			Table:           "subq_user_tags",
			ForeignPivotKey: "user_id",
			RelatedPivotKey: "tag_id",
			ParentKey:       "id",
			RelatedKey:      "id",
		},
	}
}

type subqItem struct {
	databaseorm.SoftDeletes

	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	UserID uint64 `gorm:"column:user_id"`
	Amount int    `gorm:"column:amount"`
	Kind   string `gorm:"column:kind"`
}

func (subqItem) TableName() string { return "subq_items" }

type subqTag struct {
	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	Name string `gorm:"column:name"`
}

func (subqTag) TableName() string { return "subq_tags" }

func subqBase(t *testing.T, model any) *OrmBuilder {
	t.Helper()
	return compiledQuery(t, model)
}

func TestWhereSubquery_BasicWhereOrWhereWhereNotOrWhereNot(t *testing.T) {
	t.Run("Where(col, closure) and Where(col, op, closure)", func(t *testing.T) {
		q := subqBase(t, &relUser{}).
			Where("id", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.Table("subq_items").Select("user_id").Where("amount", ">", 10)
			}).
			Where("score", ">=", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.Table("subq_items").Select("amount").Where("kind", "bonus")
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where "id" = (select "user_id" from "subq_items" where "amount" > ?) and "score" >= (select "amount" from "subq_items" where "kind" = ?)`,
			sql,
		)
		assert.Equal(t, []any{10, "bonus"}, bindings)
	})

	t.Run("OrWhere, WhereNot, OrWhereNot with closures and RelationCallback and void func", func(t *testing.T) {
		relCb := contractsorm.RelationCallback(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sub.Table("subq_items").Select("user_id").Where("kind", "b")
		})
		voidCb := func(sub contractsorm.EngineQuery) {
			sub.Table("subq_items").Select("user_id").Where("kind", "c")
		}

		q := subqBase(t, &relUser{}).
			Where("id", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.Table("subq_items").Select("user_id").Where("kind", "a")
			}).
			OrWhere("id", relCb).
			WhereNot("id", voidCb).
			OrWhereNot("id", ">", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.Table("subq_items").Select("user_id").Where("kind", "d")
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where "id" = (select "user_id" from "subq_items" where "kind" = ?) or "id" = (select "user_id" from "subq_items" where "kind" = ?) and not "id" = (select "user_id" from "subq_items" where "kind" = ?) or not "id" > (select "user_id" from "subq_items" where "kind" = ?)`,
			sql,
		)
		assert.Equal(t, []any{"a", "b", "c", "d"}, bindings)
	})

	t.Run("native database/query Builder and callback pass through", func(t *testing.T) {
		rawSub := querybuilder.NewBuilder(subqBase(t, &relUser{}).queryGrammar).
			Select("user_id").From("subq_items", "").Where("amount", 42)
		q := subqBase(t, &relUser{}).
			Where("id", rawSub).
			OrWhere("id", func(sub *querybuilder.Builder) *querybuilder.Builder {
				return sub.Select("user_id").From("subq_items", "").Where("amount", 99)
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where "id" = (select "user_id" from "subq_items" where "amount" = ?) or "id" = (select "user_id" from "subq_items" where "amount" = ?)`,
			sql,
		)
		assert.Equal(t, []any{42, 99}, bindings)
	})
}

func TestWhereSubquery_OneArgCollisionGuard(t *testing.T) {
	// 1-arg func(Query) Query and RelationCallback must remain nested-where groups carrying the
	// outer model (so OnlyTrashed / WhereHas inside the closure see the outer model).
	relCb := contractsorm.RelationCallback(func(nested contractsorm.EngineQuery) contractsorm.EngineQuery {
		return nested.Where("status", "vip").OnlyTrashed()
	})
	q := subqBase(t, &subqUser{}).
		WithTrashed().
		Where(func(nested contractsorm.EngineQuery) contractsorm.EngineQuery {
			return nested.Where("name", "alice").OrWhere("name", "bob")
		}).
		OrWhere(relCb).(*OrmBuilder)

	sql, bindings, err := q.compileSelect()
	require.NoError(t, err)
	assert.Equal(t,
		`select * from "subq_users" where ("name" = ? or "name" = ?) or ("status" = ? and "subq_users"."deleted_at" is not null)`,
		sql,
	)
	assert.Equal(t, []any{"alice", "bob", "vip"}, bindings)
}

func TestWhereSubquery_PassedOrmBuilderWithScopesAndImmutability(t *testing.T) {
	t.Run("SoftDeletingScope + ApplyScope with OR-regrouping + deferred WhereHas/OnlyTrashed", func(t *testing.T) {
		sub := subqBase(t, &subqUser{}).
			Select("id").
			Where("name", "alice").
			OrWhere("name", "bob").
			WhereHas("Orders", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Where("amount", ">", 50)
			}).
			ApplyScope("tenant", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Where("status", "active").OrWhere("status", "trial")
			}).(*OrmBuilder)

		origWheresLen := len(sub.query.State().Wheres)
		origBindings := append([]any(nil), sub.query.GetBindings()...)
		origFrom := sub.query.State().From

		outer := subqBase(t, &relUser{}).Where("id", sub).(*OrmBuilder)
		sql, bindings, err := outer.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where "id" = (select "id" from "subq_users" where ("name" = ? or "name" = ? and exists (select * from "subq_items" where "subq_users"."id" = "subq_items"."user_id" and "amount" > ? and "subq_items"."deleted_at" is null)) and "subq_users"."deleted_at" is null and ("status" = ? or "status" = ?))`,
			sql,
		)
		assert.Equal(t, []any{"alice", "bob", 50, "active", "trial"}, bindings)

		// Passed subquery builder must be 100% unmutated!
		assert.False(t, sub.scopesApplied)
		assert.Equal(t, origFrom, sub.query.State().From)
		assert.Len(t, sub.query.State().Wheres, origWheresLen)
		assert.Equal(t, origBindings, sub.query.GetBindings())

		// Reusing the same passed builder compiles identically a second time.
		outer2 := subqBase(t, &relUser{}).WhereIn("id", sub).(*OrmBuilder)
		sql2, bindings2, err := outer2.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where "id" in (select "id" from "subq_users" where ("name" = ? or "name" = ? and exists (select * from "subq_items" where "subq_users"."id" = "subq_items"."user_id" and "amount" > ? and "subq_items"."deleted_at" is null)) and "subq_users"."deleted_at" is null and ("status" = ? or "status" = ?))`,
			sql2,
		)
		assert.Equal(t, bindings, bindings2)
	})

	t.Run("passed builder with OnlyTrashed", func(t *testing.T) {
		sub := subqBase(t, &subqItem{}).Select("user_id").OnlyTrashed().Where("amount", ">", 5).(*OrmBuilder)
		outer := subqBase(t, &relUser{}).WhereIn("id", sub).(*OrmBuilder)

		sql, bindings, err := outer.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where "id" in (select "user_id" from "subq_items" where "subq_items"."deleted_at" is not null and "amount" > ?)`,
			sql,
		)
		assert.Equal(t, []any{5}, bindings)
		assert.False(t, sub.scopesApplied)
		assert.Nil(t, sub.query.State().From)
	})

	t.Run("passed RelationQuery omits read-only pivot_* aliases and stays unmutated", func(t *testing.T) {
		base := subqBase(t, &subqUser{})
		rel := base.Related(&subqUser{ID: 7}, "Tags")
		// Pass the RelationQuery directly (unwrapping via ormBuilderOf) with explicit select.
		rel.Select("subq_tags.id")

		outer := subqBase(t, &relUser{}).WhereIn("id", rel).(*OrmBuilder)
		sql, bindings, err := outer.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where "id" in (select "subq_tags"."id" from "subq_tags" inner join "subq_user_tags" ON "subq_user_tags"."tag_id" = "subq_tags"."id" where "subq_user_tags"."user_id" = ?)`,
			sql,
		)
		assert.NotContains(t, sql, "pivot_")
		assert.Equal(t, []any{uint64(7)}, bindings)
	})
}

func TestWhereSubquery_ClosureIsolationFromOuterScopes(t *testing.T) {
	// Outer has SoftDeletingScope AND a mounted ApplyScope; the closure subquery receives a fresh
	// model-less builder and must NOT inherit either one.
	outer := subqBase(t, &subqUser{}).
		ApplyScope("tenant", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("status", "active")
		}).
		Where("id", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sub.Table("subq_items").Select("user_id").Where("amount", 10)
		}).(*OrmBuilder)

	sql, bindings, err := outer.compileSelect()
	require.NoError(t, err)
	assert.Equal(t,
		`select * from "subq_users" where "id" = (select "user_id" from "subq_items" where "amount" = ?) and "subq_users"."deleted_at" is null and "status" = ?`,
		sql,
	)
	assert.Equal(t, []any{10, "active"}, bindings)
}

func TestWhereSubquery_LHSAndBothSides(t *testing.T) {
	t.Run("LHS subquery with operator and value", func(t *testing.T) {
		q := subqBase(t, &relUser{}).Where(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sub.Table("subq_items").SelectRaw("count(*)").Where("kind", "paid")
		}, ">=", 1).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where (select count(*) from "subq_items" where "kind" = ?) >= ?`,
			sql,
		)
		assert.Equal(t, []any{"paid", 1}, bindings)
	})

	t.Run("LHS subquery shorthand equality", func(t *testing.T) {
		lhs := subqBase(t, &subqItem{}).SelectRaw("count(*)").Where("kind", "vip")
		q := subqBase(t, &relUser{}).Where(lhs, 3).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where (select count(*) from "subq_items" where "kind" = ? and "subq_items"."deleted_at" is null) = ?`,
			sql,
		)
		assert.Equal(t, []any{"vip", 3}, bindings)
	})

	t.Run("both sides subqueries preserve exact binding order", func(t *testing.T) {
		lhs := subqBase(t, &subqItem{}).SelectRaw("count(*)").Where("kind", "left").WithTrashed()
		rhs := func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sub.Table("subq_items").SelectRaw("count(*)").Where("kind", "right")
		}
		q := subqBase(t, &relUser{}).Where("name", "first").Where(lhs, "=", rhs).Where("name", "last").(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where "name" = ? and (select count(*) from "subq_items" where "kind" = ?) = (select count(*) from "subq_items" where "kind" = ?) and "name" = ?`,
			sql,
		)
		assert.Equal(t, []any{"first", "left", "right", "last"}, bindings)
	})
}

func TestWhereSubquery_ArrayAndMapWheres(t *testing.T) {
	sub := subqBase(t, &subqItem{}).Select("user_id").Where("kind", "a").WithTrashed()

	t.Run("Where map with subquery value does not mutate caller map", func(t *testing.T) {
		conds := map[string]any{
			"id":   sub,
			"name": "alice",
		}
		q := subqBase(t, &relUser{}).Where(conds).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where ("id" = (select "user_id" from "subq_items" where "kind" = ?) and "name" = ?)`,
			sql,
		)
		assert.Equal(t, []any{"a", "alice"}, bindings)
		assert.Same(t, sub, conds["id"], "caller map must not be mutated")
	})

	t.Run("Where ordered slice tuples with RHS and LHS subqueries", func(t *testing.T) {
		lhsSub := func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
			return s.Table("subq_items").SelectRaw("count(*)").Where("kind", "b")
		}
		tuples := []any{
			[]any{"id", "=", sub},
			[]any{lhsSub, ">=", 2},
		}
		q := subqBase(t, &relUser{}).Where(tuples).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where ("id" = (select "user_id" from "subq_items" where "kind" = ?) and (select count(*) from "subq_items" where "kind" = ?) >= ?)`,
			sql,
		)
		assert.Equal(t, []any{"a", "b", 2}, bindings)
		assert.Same(t, sub, tuples[0].([]any)[2], "caller tuple slice must not be mutated")
	})

	t.Run("WhereNot and OrWhereNot map with subquery value", func(t *testing.T) {
		q := subqBase(t, &relUser{}).
			Where("name", "alice").
			WhereNot(map[string]any{"id": sub}).
			OrWhereNot(map[string]any{"id": func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
				return s.Table("subq_items").Select("user_id").Where("kind", "c")
			}}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where "name" = ? and not (not "id" = (select "user_id" from "subq_items" where "kind" = ?)) or not (not "id" = (select "user_id" from "subq_items" where "kind" = ?))`,
			sql,
		)
		assert.Equal(t, []any{"alice", "a", "c"}, bindings)
	})
}

func TestWhereSubquery_WhereAllAnyNone(t *testing.T) {
	sub := subqBase(t, &subqItem{}).Select("user_id").Where("kind", "x").WithTrashed()

	t.Run("WhereAll with builder subquery", func(t *testing.T) {
		q := subqBase(t, &relUser{}).WhereAll([]string{"a", "b"}, ">=", sub).(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where ("a" >= (select "user_id" from "subq_items" where "kind" = ?) and "b" >= (select "user_id" from "subq_items" where "kind" = ?))`,
			sql,
		)
		assert.Equal(t, []any{"x", "x"}, bindings)
	})

	t.Run("WhereAny with closure subquery", func(t *testing.T) {
		q := subqBase(t, &relUser{}).WhereAny([]string{"a", "b"}, func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
			return s.Table("subq_items").Select("user_id").Where("amount", 5)
		}).(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where ("a" = (select "user_id" from "subq_items" where "amount" = ?) or "b" = (select "user_id" from "subq_items" where "amount" = ?))`,
			sql,
		)
		assert.Equal(t, []any{5, 5}, bindings)
	})

	t.Run("WhereNone with closure subquery", func(t *testing.T) {
		q := subqBase(t, &relUser{}).WhereNone([]string{"a", "b"}, "=", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
			return s.Table("subq_items").Select("user_id").Where("amount", 9)
		}).(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where not ("a" = (select "user_id" from "subq_items" where "amount" = ?) or "b" = (select "user_id" from "subq_items" where "amount" = ?))`,
			sql,
		)
		assert.Equal(t, []any{9, 9}, bindings)
	})
}

func TestWhereInSubquery_AllVariantsAndEdgeCases(t *testing.T) {
	t.Run("WhereIn / OrWhereIn / WhereNotIn / OrWhereNotIn with closure and OrmBuilder", func(t *testing.T) {
		sub := subqBase(t, &subqItem{}).Select("user_id").Where("kind", "vip")
		q := subqBase(t, &relUser{}).
			WhereIn("id", sub).
			OrWhereIn("id", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
				return s.Table("subq_items").Select("user_id").Where("kind", "pro")
			}).
			WhereNotIn("id", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
				return s.Table("subq_items").Select("user_id").Where("kind", "banned")
			}).
			OrWhereNotIn("id", sub).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where "id" in (select "user_id" from "subq_items" where "kind" = ? and "subq_items"."deleted_at" is null) or "id" in (select "user_id" from "subq_items" where "kind" = ?) and "id" not in (select "user_id" from "subq_items" where "kind" = ?) or "id" not in (select "user_id" from "subq_items" where "kind" = ? and "subq_items"."deleted_at" is null)`,
			sql,
		)
		assert.Equal(t, []any{"vip", "pro", "banned", "vip"}, bindings)
	})

	t.Run("Expression column with WhereIn subquery", func(t *testing.T) {
		q := subqBase(t, &relUser{}).
			WhereIn(querybuilder.Raw("lower(name)"), func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
				return s.Table("subq_tags").Select("name").Where("id", ">", 1)
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where lower(name) in (select "name" from "subq_tags" where "id" > ?)`,
			sql,
		)
		assert.Equal(t, []any{1}, bindings)
	})

	t.Run("empty slice -> 0 = 1 / 1 = 1; typed slice works; bare nil -> QueryNilValueListNotAllowed", func(t *testing.T) {
		qEmpty := subqBase(t, &relUser{}).WhereIn("id", []any{}).(*OrmBuilder)
		sql, bindings, err := qEmpty.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users" where 0 = 1`, sql)
		assert.Empty(t, bindings)

		var nilSlice []int
		qNilSlice := subqBase(t, &relUser{}).WhereNotIn("id", nilSlice).(*OrmBuilder)
		sql, bindings, err = qNilSlice.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users" where 1 = 1`, sql)
		assert.Empty(t, bindings)

		qTyped := subqBase(t, &relUser{}).WhereIn("id", []int{10, 20}).(*OrmBuilder)
		sql, bindings, err = qTyped.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users" where "id" in (?, ?)`, sql)
		assert.Equal(t, []any{10, 20}, bindings)

		qBareNil := subqBase(t, &relUser{}).WhereIn("id", nil).(*OrmBuilder)
		_, _, err = qBareNil.compileSelect()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QueryNilValueListNotAllowed)
	})
}

func TestWhereSubquery_InvalidOperatorNeverInvokesSubquery(t *testing.T) {
	t.Run("Where with invalid operator never invokes closure", func(t *testing.T) {
		invoked := false
		q := subqBase(t, &relUser{}).Where("id", "INVALID_OP", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
			invoked = true
			return s.Table("subq_items").Select("user_id")
		}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.False(t, invoked, "invalid operator must swap before invoking closure")
		assert.Equal(t, `select * from "rel_users" where "id" = ?`, sql)
		assert.Equal(t, []any{"INVALID_OP"}, bindings)
	})

	t.Run("Where with invalid operator never compiles passed builder or runs its scopes", func(t *testing.T) {
		scopeRan := false
		sub := subqBase(t, &subqItem{}).Select("user_id").ApplyScope("boom", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
			scopeRan = true
			return s.OrderBy("id", "invalid")
		})
		q := subqBase(t, &relUser{}).Where("id", "INVALID_OP", sub).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.False(t, scopeRan, "invalid operator must swap before compiling passed builder")
		assert.Equal(t, `select * from "rel_users" where "id" = ?`, sql)
		assert.Equal(t, []any{"INVALID_OP"}, bindings)
	})

	t.Run("WhereAll with invalid operator never invokes closure", func(t *testing.T) {
		invoked := false
		q := subqBase(t, &relUser{}).WhereAll([]string{"a", "b"}, "INVALID_OP", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
			invoked = true
			return s.Table("subq_items").Select("user_id")
		}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.False(t, invoked)
		assert.Equal(t, `select * from "rel_users" where ("a" = ? and "b" = ?)`, sql)
		assert.Equal(t, []any{"INVALID_OP", "INVALID_OP"}, bindings)
	})
}

func TestWhereSubquery_ErrorPropagationAcrossAllTerminals(t *testing.T) {
	cases := []struct {
		name  string
		build func(base *OrmBuilder) *OrmBuilder
		want  error
	}{
		{
			name: "failing closure in Where",
			build: func(base *OrmBuilder) *OrmBuilder {
				return base.Where("id", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.Table("subq_items").Select("user_id").OrderBy("id", "invalid")
				}).(*OrmBuilder)
			},
			want: errors.QueryOrderDirectionInvalid,
		},
		{
			name: "failing passed builder in WhereIn",
			build: func(base *OrmBuilder) *OrmBuilder {
				bad := subqBase(t, &subqItem{}).Select("user_id").Where("amount", ">", nil)
				return base.WhereIn("id", bad).(*OrmBuilder)
			},
			want: errors.QueryIllegalOperatorAndValue,
		},
		{
			name: "failing passed builder scope in Where",
			build: func(base *OrmBuilder) *OrmBuilder {
				bad := subqBase(t, &subqItem{}).Select("user_id").ApplyScope("bad", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.OrderBy("id", "nope")
				})
				return base.Where("id", bad).(*OrmBuilder)
			},
			want: errors.QueryOrderDirectionInvalid,
		},
		{
			name: "failing closure in map Where",
			build: func(base *OrmBuilder) *OrmBuilder {
				return base.Where(map[string]any{
					"id": func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
						return s.Table("subq_items").Select("user_id").OrderBy("id", "nope")
					},
				}).(*OrmBuilder)
			},
			want: errors.QueryOrderDirectionInvalid,
		},
		{
			name: "failing closure in WhereAll",
			build: func(base *OrmBuilder) *OrmBuilder {
				return base.WhereAll([]string{"a", "b"}, func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.Table("subq_items").Select("user_id").OrderBy("id", "nope")
				}).(*OrmBuilder)
			},
			want: errors.QueryOrderDirectionInvalid,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var users []relUser
			err := tc.build(subqBase(t, &relUser{})).Get(&users)
			require.Error(t, err)
			assert.ErrorIs(t, err, tc.want)

			var single relUser
			err = tc.build(subqBase(t, &relUser{})).First(&single)
			require.Error(t, err)
			assert.ErrorIs(t, err, tc.want)

			// Write terminals must surface the subquery error — NEVER OrmMissingWhereClause!
			_, err = tc.build(subqBase(t, &relUser{})).Delete()
			require.Error(t, err)
			assert.ErrorIs(t, err, tc.want)
			assert.NotErrorIs(t, err, errors.OrmMissingWhereClause)

			_, err = tc.build(subqBase(t, &relUser{})).Update("name", "updated")
			require.Error(t, err)
			assert.ErrorIs(t, err, tc.want)
			assert.NotErrorIs(t, err, errors.OrmMissingWhereClause)

			_, err = tc.build(subqBase(t, &relUser{})).ForceDelete()
			require.Error(t, err)
			assert.ErrorIs(t, err, tc.want)
			assert.NotErrorIs(t, err, errors.OrmMissingWhereClause)
		})
	}
}

func TestWhereSubquery_TypedNilAndNonOrmBuilderMock(t *testing.T) {
	var (
		nilBuilder  *OrmBuilder
		nilClosure  func(contractsorm.EngineQuery) contractsorm.EngineQuery
		nilRelCb    contractsorm.RelationCallback
		nilVoidCb   func(contractsorm.EngineQuery)
		nilRawSub   *querybuilder.Builder
		nilRawSubCb func(*querybuilder.Builder) *querybuilder.Builder
	)

	t.Run("typed-nil values in Where normalize to nil (is null)", func(t *testing.T) {
		for _, val := range []any{nilBuilder, nilClosure, nilRelCb, nilVoidCb, nilRawSub, nilRawSubCb} {
			q := subqBase(t, &relUser{}).Where("id", val).(*OrmBuilder)
			sql, bindings, err := q.compileSelect()
			require.NoError(t, err)
			assert.Equal(t, `select * from "rel_users" where "id" is null`, sql)
			assert.Empty(t, bindings)
		}
	})

	t.Run("typed-nil values in WhereIn normalize to nil (QueryNilValueListNotAllowed)", func(t *testing.T) {
		for _, val := range []any{nilBuilder, nilClosure, nilRelCb, nilVoidCb, nilRawSub, nilRawSubCb} {
			q := subqBase(t, &relUser{}).WhereIn("id", val).(*OrmBuilder)
			_, _, err := q.compileSelect()
			require.Error(t, err)
			assert.ErrorIs(t, err, errors.QueryNilValueListNotAllowed)
		}
	})

	t.Run("typed-nil 1-arg nested closure is a safe no-op", func(t *testing.T) {
		q := subqBase(t, &relUser{}).Where(nilClosure).OrWhere(nilRelCb).WhereNot(nilClosure).OrWhereNot(nilRelCb).(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users"`, sql)
		assert.Empty(t, bindings)
	})

	t.Run("non-OrmBuilder mock Query surfaces QuerySubqueryTypeInvalid", func(t *testing.T) {
		mockQ := mocksorm.NewEngineQuery(t)

		q1 := subqBase(t, &relUser{}).Where("id", mockQ).(*OrmBuilder)
		_, _, err := q1.compileSelect()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)

		q2 := subqBase(t, &relUser{}).WhereIn("id", mockQ).(*OrmBuilder)
		_, _, err = q2.compileSelect()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)

		q3 := subqBase(t, &relUser{}).Where("id", func(contractsorm.EngineQuery) contractsorm.EngineQuery {
			return mockQ
		}).(*OrmBuilder)
		_, _, err = q3.compileSelect()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)

		q4 := subqBase(t, &relUser{}).Where("id", func(contractsorm.EngineQuery) contractsorm.EngineQuery {
			return nilBuilder
		}).(*OrmBuilder)
		_, _, err = q4.compileSelect()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)
	})
}

func TestWhereSubquery_IdempotencyCloneAndWhereHasEmbedding(t *testing.T) {
	t.Run("repeated ToSql and Clone idempotency", func(t *testing.T) {
		sub := subqBase(t, &subqItem{}).Select("user_id").Where("amount", ">", 10)
		q := subqBase(t, &subqUser{}).
			Where("name", "alice").
			WhereIn("id", sub).
			Where("id", "=", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
				return s.Table("subq_items").Select("user_id").Where("kind", "vip")
			}).(*OrmBuilder)

		var rows []subqUser
		want := `select * from "subq_users" where "name" = ? and "id" in (select "user_id" from "subq_items" where "amount" > ? and "subq_items"."deleted_at" is null) and "id" = (select "user_id" from "subq_items" where "kind" = ?) and "subq_users"."deleted_at" is null`

		assert.Equal(t, want, q.ToSql().Get(&rows))
		assert.Equal(t, want, q.ToSql().Get(&rows))

		cloned := q.Clone().(*OrmBuilder)
		sql, bindings, err := cloned.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, want, sql)
		assert.Equal(t, []any{"alice", 10, "vip"}, bindings)

		// Mutating clone does not affect original.
		cloned.Where("status", "extra")
		sqlOrig, bindingsOrig, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, want, sqlOrig)
		assert.Equal(t, []any{"alice", 10, "vip"}, bindingsOrig)
	})

	t.Run("embedding subqueries inside WhereHas preserves exact binding order", func(t *testing.T) {
		q := subqBase(t, &subqUser{}).
			Where("name", "first").
			WhereHas("Orders", func(orders contractsorm.EngineQuery) contractsorm.EngineQuery {
				return orders.
					Where("amount", ">", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
						return s.Table("subq_items").SelectRaw("min(amount)").Where("kind", "floor")
					}).
					Where("kind", "paid")
			}).
			WhereIn("id", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
				return s.Table("subq_user_tags").Select("user_id").Where("tag_id", 7)
			}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "subq_users" where "name" = ? and exists (select * from "subq_items" where "subq_users"."id" = "subq_items"."user_id" and "amount" > (select min(amount) from "subq_items" where "kind" = ?) and "kind" = ? and "subq_items"."deleted_at" is null) and "id" in (select "user_id" from "subq_user_tags" where "tag_id" = ?) and "subq_users"."deleted_at" is null`,
			sql,
		)
		assert.Equal(t, []any{"first", "floor", "paid", 7}, bindings)
	})
}

func TestWhereSubquery_ArrayNestedClosuresAndNestedMaps(t *testing.T) {
	fn := func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
		return sub.Where("a", 1).OrWhere("b", 2)
	}
	relCb := contractsorm.RelationCallback(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
		return sub.Where("a", 3).OrWhere("b", 4)
	})
	voidCb := func(sub contractsorm.EngineQuery) {
		sub.Where("a", 5).OrWhere("b", 6)
	}

	t.Run("Where with 1-element closure tuples (Query, RelationCallback, void func)", func(t *testing.T) {
		q := subqBase(t, &relUser{}).Where([]any{
			[]any{"status", "active"},
			[]any{fn},
			[]any{relCb},
			[]any{voidCb},
		}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where ("status" = ? and ("a" = ? or "b" = ?) and ("a" = ? or "b" = ?) and ("a" = ? or "b" = ?))`,
			sql,
		)
		assert.Equal(t, []any{"active", 1, 2, 3, 4, 5, 6}, bindings)
	})

	t.Run("WhereNot and OrWhereNot with 1-element closure tuple match Laravel oracle", func(t *testing.T) {
		qNot := subqBase(t, &relUser{}).Where("x", 1).WhereNot([]any{[]any{fn}}).(*OrmBuilder)
		sql, bindings, err := qNot.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users" where "x" = ? and not (not ("a" = ? or "b" = ?))`, sql)
		assert.Equal(t, []any{1, 1, 2}, bindings)

		qOrNot := subqBase(t, &relUser{}).Where("x", 1).OrWhereNot([]any{[]any{fn}}).(*OrmBuilder)
		sql, bindings, err = qOrNot.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users" where "x" = ? or not (not ("a" = ? or "b" = ?))`, sql)
		assert.Equal(t, []any{1, 1, 2}, bindings)
	})

	t.Run("nested map inside multi-element tuple adapts subquery values", func(t *testing.T) {
		sub := subqBase(t, &subqItem{}).Select("user_id").Where("kind", "vip").WithTrashed()
		q := subqBase(t, &relUser{}).Where([]any{
			[]any{map[string]any{"id": sub}, "ignored"},
		}).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users" where (("id" = (select "user_id" from "subq_items" where "kind" = ?)))`, sql)
		assert.Equal(t, []any{"vip"}, bindings)
	})

	t.Run("typed-nil closure in 1-element tuple is a safe no-op; returning typed-nil errors", func(t *testing.T) {
		var nilFn func(contractsorm.EngineQuery) contractsorm.EngineQuery
		var nilVoid func(contractsorm.EngineQuery)
		q := subqBase(t, &relUser{}).Where([]any{
			[]any{"status", "active"},
			[]any{nilFn},
			[]any{nilVoid},
		}).(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users" where ("status" = ?)`, sql)
		assert.Equal(t, []any{"active"}, bindings)

		var nilBuilder *OrmBuilder
		qErr := subqBase(t, &relUser{}).Where([]any{
			[]any{func(contractsorm.EngineQuery) contractsorm.EngineQuery { return nilBuilder }},
		}).(*OrmBuilder)
		_, _, err = qErr.compileSelect()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)
	})
}

func TestWhereSubquery_VoidNestedClosureAndNestedReturnGuards(t *testing.T) {
	t.Run("1-arg void closure on Where/OrWhere/WhereNot/OrWhereNot", func(t *testing.T) {
		q := subqBase(t, &relUser{}).
			Where(func(sub contractsorm.EngineQuery) { sub.Where("a", 1).OrWhere("b", 2) }).
			OrWhere(func(sub contractsorm.EngineQuery) { sub.Where("c", 3) }).
			WhereNot(func(sub contractsorm.EngineQuery) { sub.Where("d", 4) }).
			OrWhereNot(func(sub contractsorm.EngineQuery) { sub.Where("e", 5) }).(*OrmBuilder)

		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t,
			`select * from "rel_users" where ("a" = ? or "b" = ?) or ("c" = ?) and not ("d" = ?) or not ("e" = ?)`,
			sql,
		)
		assert.Equal(t, []any{1, 2, 3, 4, 5}, bindings)
	})

	t.Run("typed-nil void closure is a safe no-op", func(t *testing.T) {
		var nilVoid func(contractsorm.EngineQuery)
		q := subqBase(t, &relUser{}).Where(nilVoid).OrWhere(nilVoid).WhereNot(nilVoid).OrWhereNot(nilVoid).(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users"`, sql)
		assert.Empty(t, bindings)
	})

	t.Run("nested closure returning typed-nil *OrmBuilder or mock records QuerySubqueryTypeInvalid without panicking", func(t *testing.T) {
		var nilBuilder *OrmBuilder
		mockQ := mocksorm.NewEngineQuery(t)

		for _, returned := range []contractsorm.EngineQuery{nilBuilder, mockQ} {
			cb := func(contractsorm.EngineQuery) contractsorm.EngineQuery { return returned }
			for _, apply := range []func(*OrmBuilder) contractsorm.EngineQuery{
				func(b *OrmBuilder) contractsorm.EngineQuery { return b.Where(cb) },
				func(b *OrmBuilder) contractsorm.EngineQuery { return b.OrWhere(cb) },
				func(b *OrmBuilder) contractsorm.EngineQuery { return b.WhereNot(cb) },
				func(b *OrmBuilder) contractsorm.EngineQuery { return b.OrWhereNot(cb) },
			} {
				var q *OrmBuilder
				require.NotPanics(t, func() {
					q = apply(subqBase(t, &relUser{})).(*OrmBuilder)
				})
				_, _, err := q.compileSelect()
				require.Error(t, err)
				assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)
			}
		}
	})
}

func TestWhereSubquery_RawSubquery(t *testing.T) {
	rawSub := subqBase(t, nil).Raw("select user_id from subq_items where kind = ?", "a")

	t.Run("WhereIn with Raw subquery", func(t *testing.T) {
		q := subqBase(t, &relUser{}).WhereIn("id", rawSub).(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users" where "id" in (select user_id from subq_items where kind = ?)`, sql)
		assert.Equal(t, []any{"a"}, bindings)
	})

	t.Run("Where RHS with Raw subquery", func(t *testing.T) {
		q := subqBase(t, &relUser{}).Where("id", rawSub).(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users" where "id" = (select user_id from subq_items where kind = ?)`, sql)
		assert.Equal(t, []any{"a"}, bindings)
	})

	t.Run("Where LHS with Raw subquery", func(t *testing.T) {
		q := subqBase(t, &relUser{}).Where(rawSub, ">", 5).(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users" where (select user_id from subq_items where kind = ?) > ?`, sql)
		assert.Equal(t, []any{"a", 5}, bindings)
	})

	t.Run("closure returning Raw subquery", func(t *testing.T) {
		q := subqBase(t, &relUser{}).WhereIn("id", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
			return s.Raw("select user_id from subq_items where kind = ?", "b")
		}).(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users" where "id" in (select user_id from subq_items where kind = ?)`, sql)
		assert.Equal(t, []any{"b"}, bindings)
	})
}

func TestWhereSubquery_LHSTypedNilAndBuilderNilOperator(t *testing.T) {
	var (
		nilBuilder  *OrmBuilder
		nilClosure  func(contractsorm.EngineQuery) contractsorm.EngineQuery
		nilRelCb    contractsorm.RelationCallback
		nilVoidCb   func(contractsorm.EngineQuery)
		nilRawSub   *querybuilder.Builder
		nilRawSubCb func(*querybuilder.Builder) *querybuilder.Builder
	)

	t.Run("typed-nil LHS subquery rejected across Where/OrWhere/WhereNot/OrWhereNot and array tuple", func(t *testing.T) {
		for _, val := range []any{nilBuilder, nilClosure, nilRelCb, nilVoidCb, nilRawSub, nilRawSubCb} {
			for _, build := range []func(*OrmBuilder) *OrmBuilder{
				func(b *OrmBuilder) *OrmBuilder { return b.Where(val, "=", 1).(*OrmBuilder) },
				func(b *OrmBuilder) *OrmBuilder { return b.OrWhere(val, ">", 5).(*OrmBuilder) },
				func(b *OrmBuilder) *OrmBuilder { return b.WhereNot(val, "=", 1).(*OrmBuilder) },
				func(b *OrmBuilder) *OrmBuilder { return b.OrWhereNot(val, "=", 1).(*OrmBuilder) },
				func(b *OrmBuilder) *OrmBuilder { return b.Where([]any{[]any{val, "=", 1}}).(*OrmBuilder) },
			} {
				q := build(subqBase(t, &relUser{}))
				_, _, err := q.compileSelect()
				require.Error(t, err)
				assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)

				_, _, err = q.compileDelete()
				require.Error(t, err)
				assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)
			}
		}
	})

	t.Run("1-arg and 3-arg nil-operator builder rejected with QuerySubqueryTypeInvalid", func(t *testing.T) {
		other := subqBase(t, &subqItem{}).SelectRaw("? + amount", 10).Where("amount", ">", 5)
		rawSub := querybuilder.NewBuilder(subqBase(t, &relUser{}).queryGrammar).Select("id").From("subq_items", "")

		for _, sub := range []any{other, nilBuilder, rawSub, nilRawSub} {
			for _, build := range []func(*OrmBuilder) *OrmBuilder{
				func(b *OrmBuilder) *OrmBuilder { return b.Where(sub).(*OrmBuilder) },
				func(b *OrmBuilder) *OrmBuilder { return b.OrWhere(sub).(*OrmBuilder) },
				func(b *OrmBuilder) *OrmBuilder { return b.WhereNot(sub).(*OrmBuilder) },
				func(b *OrmBuilder) *OrmBuilder { return b.OrWhereNot(sub).(*OrmBuilder) },
				func(b *OrmBuilder) *OrmBuilder { return b.Where(sub, nil, nil).(*OrmBuilder) },
				func(b *OrmBuilder) *OrmBuilder { return b.OrWhere(sub, nil, nil).(*OrmBuilder) },
				func(b *OrmBuilder) *OrmBuilder { return b.WhereNot(sub, nil, nil).(*OrmBuilder) },
				func(b *OrmBuilder) *OrmBuilder { return b.OrWhereNot(sub, nil, nil).(*OrmBuilder) },
				func(b *OrmBuilder) *OrmBuilder { return b.Where([]any{[]any{sub}}).(*OrmBuilder) },
				func(b *OrmBuilder) *OrmBuilder { return b.Where([]any{[]any{sub, nil, nil}}).(*OrmBuilder) },
			} {
				q := build(subqBase(t, &relUser{}))
				_, _, err := q.compileSelect()
				require.Error(t, err)
				assert.ErrorIs(t, err, errors.QuerySubqueryTypeInvalid)
			}
		}
	})

	t.Run("3-arg closure with nil operator runs addNestedWhereQuery carrying outer model", func(t *testing.T) {
		cb := func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
			return s.Where("status", "vip").OnlyTrashed()
		}

		q := subqBase(t, &subqUser{}).WithTrashed().Where(cb, nil, nil).(*OrmBuilder)
		sql, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "subq_users" where ("status" = ? and "subq_users"."deleted_at" is not null)`, sql)
		assert.Equal(t, []any{"vip"}, bindings)

		qNot := subqBase(t, &subqUser{}).WithTrashed().WhereNot(cb, nil, nil).(*OrmBuilder)
		sql, bindings, err = qNot.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "subq_users" where not ("status" = ? and "subq_users"."deleted_at" is not null)`, sql)
		assert.Equal(t, []any{"vip"}, bindings)

		qArr := subqBase(t, &subqUser{}).WithTrashed().Where([]any{[]any{cb, nil, nil}}).(*OrmBuilder)
		sql, bindings, err = qArr.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "subq_users" where (("status" = ? and "subq_users"."deleted_at" is not null))`, sql)
		assert.Equal(t, []any{"vip"}, bindings)
	})
}

func TestWhereIn_RejectsNonSliceValuesOnOrm(t *testing.T) {
	for _, val := range []any{123, "select id from subq_items", func() {}, map[string]any{"a": 1}} {
		for _, build := range []func(*OrmBuilder) *OrmBuilder{
			func(b *OrmBuilder) *OrmBuilder { return b.WhereIn("id", val).(*OrmBuilder) },
			func(b *OrmBuilder) *OrmBuilder { return b.OrWhereIn("id", val).(*OrmBuilder) },
			func(b *OrmBuilder) *OrmBuilder { return b.WhereNotIn("id", val).(*OrmBuilder) },
			func(b *OrmBuilder) *OrmBuilder { return b.OrWhereNotIn("id", val).(*OrmBuilder) },
		} {
			q := build(subqBase(t, &relUser{}))
			_, _, err := q.compileSelect()
			require.Error(t, err)
			assert.ErrorIs(t, err, errors.QueryWhereInValuesInvalid)
		}
	}
}

func TestWhereSubquery_ChunkAndCursorPaginatePreserveQueryError(t *testing.T) {
	t.Run("table-only Chunk preserves WhereIn nil error instead of QueryOrderRequired", func(t *testing.T) {
		var rows []relUser
		err := subqBase(t, nil).Table("rel_users").WhereIn("id", nil).Chunk(10, &rows, func(int) error {
			return nil
		})
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QueryNilValueListNotAllowed)
		assert.NotErrorIs(t, err, errors.QueryOrderRequired)
	})

	t.Run("CursorPaginate preserves subquery error instead of QueryOrderRequired", func(t *testing.T) {
		var rows []relUser
		_, err := subqBase(t, &relUser{}).WhereIn("id", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
			return s.Table("subq_items").Select("user_id").OrderBy("id", "invalid")
		}).CursorPaginate(10, "", &rows)
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QueryOrderDirectionInvalid)
		assert.NotErrorIs(t, err, errors.QueryOrderRequired)
	})

	t.Run("table-only CursorPaginate preserves WhereIn nil error instead of QueryOrderRequired", func(t *testing.T) {
		var rows []map[string]any
		_, err := subqBase(t, nil).Table("rel_users").WhereIn("id", nil).CursorPaginate(10, "", &rows)
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QueryNilValueListNotAllowed)
		assert.NotErrorIs(t, err, errors.QueryOrderRequired)
	})
}
