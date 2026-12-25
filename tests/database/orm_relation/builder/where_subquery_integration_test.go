package builder

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/errors"
)

type subqAccount struct {
	databaseorm.SoftDeletes

	ID     uint64       `gorm:"column:id;primaryKey;autoIncrement"`
	Name   string       `gorm:"column:name"`
	Tier   string       `gorm:"column:tier"`
	Score  int          `gorm:"column:score"`
	Orders []*subqOrder `gorm:"-"`
}

func (subqAccount) TableName() string { return "subq_accounts" }

func (subqAccount) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Orders": contractsorm.HasMany{
			Related:    &subqOrder{},
			ForeignKey: "account_id",
			LocalKey:   "id",
		},
	}
}

type subqOrder struct {
	databaseorm.SoftDeletes

	ID        uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	AccountID uint64 `gorm:"column:account_id"`
	Amount    int    `gorm:"column:amount"`
	Status    string `gorm:"column:status"`
}

func (subqOrder) TableName() string { return "subq_orders" }

type subqTier struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	Code     string `gorm:"column:code"`
	MinScore int    `gorm:"column:min_score"`
	Active   bool   `gorm:"column:active"`
}

func (subqTier) TableName() string { return "subq_tiers" }

func subqSetupSQLite(t *testing.T) (*contractsorm.Tx, *subqAccount, *subqAccount, *subqAccount, *subqAccount) {
	t.Helper()

	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table subq_accounts (id integer primary key autoincrement, name text not null, tier text not null, score integer not null, deleted_at datetime)`,
		`create table subq_orders (id integer primary key autoincrement, account_id integer not null, amount integer not null, status text not null, deleted_at datetime)`,
		`create table subq_tiers (id integer primary key autoincrement, code text not null, min_score integer not null, active integer not null)`,
	)

	alice := &subqAccount{Name: "alice", Tier: "gold", Score: 100}
	bob := &subqAccount{Name: "bob", Tier: "silver", Score: 60}
	carol := &subqAccount{Name: "carol", Tier: "bronze", Score: 20}
	dave := &subqAccount{Name: "dave", Tier: "gold", Score: 120}
	for _, acc := range []*subqAccount{alice, bob, carol, dave} {
		require.NoError(t, tx.Query[subqAccount]().Create(acc))
	}
	// Soft-delete dave to verify SoftDeletingScope isolation & application in subqueries.
	_, err := tx.Query[subqAccount]().Delete(dave)
	require.NoError(t, err)

	// Orders:
	// - alice: 2 paid (150, 200), 1 soft-deleted paid (999)
	// - bob: 1 paid (80), 1 pending (300)
	// - carol: 0 orders
	// - dave: 1 paid (500)
	o1 := &subqOrder{AccountID: alice.ID, Amount: 150, Status: "paid"}
	o2 := &subqOrder{AccountID: alice.ID, Amount: 200, Status: "paid"}
	o3 := &subqOrder{AccountID: alice.ID, Amount: 999, Status: "paid"}
	o4 := &subqOrder{AccountID: bob.ID, Amount: 80, Status: "paid"}
	o5 := &subqOrder{AccountID: bob.ID, Amount: 300, Status: "pending"}
	o6 := &subqOrder{AccountID: dave.ID, Amount: 500, Status: "paid"}
	for _, ord := range []*subqOrder{o1, o2, o3, o4, o5, o6} {
		require.NoError(t, tx.Query[subqOrder]().Create(ord))
	}
	_, err = tx.Query[subqOrder]().Delete(o3)
	require.NoError(t, err)

	for _, tier := range []*subqTier{
		{Code: "gold", MinScore: 100, Active: true},
		{Code: "silver", MinScore: 50, Active: true},
		{Code: "bronze", MinScore: 10, Active: false},
	} {
		require.NoError(t, tx.Query[subqTier]().WithZero("active").Create(tier))
	}

	return tx, alice, bob, carol, dave
}

func subqNames(rows []subqAccount) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = r.Name
	}
	return out
}

func TestWhereSubquery_EndToEnd_SQLite(t *testing.T) {
	tx, alice, bob, carol, _ := subqSetupSQLite(t)

	t.Run("Where / OrWhere / WhereNot / OrWhereNot with closure and builder subqueries", func(t *testing.T) {
		ctx := databasedb.EnableQueryLog(context.Background())
		withCtx := tx.WithContext(ctx)

		built := withCtx.Query[subqAccount]().
			Where("score", ">=", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.Table("subq_tiers").SelectRaw("max(min_score)").Where("active", true)
			}).
			OrWhere("id", "=", tx.Query[subqOrder]().Select("account_id").Where("status", "pending")).
			OrderBy("id")

		assert.Equal(t,
			`select * from "subq_accounts" where ("score" >= (select max(min_score) from "subq_tiers" where "active" = ?) or "id" = (select "account_id" from "subq_orders" where "status" = ? and "subq_orders"."deleted_at" is null)) and "subq_accounts"."deleted_at" is null order by "id" asc`,
			built.ToSql().Get(),
		)
		assert.Equal(t,
			`select * from "subq_accounts" where ("score" >= (select max(min_score) from "subq_tiers" where "active" = true) or "id" = (select "account_id" from "subq_orders" where "status" = 'pending' and "subq_orders"."deleted_at" is null)) and "subq_accounts"."deleted_at" is null order by "id" asc`,
			built.ToRawSql().Get(),
		)

		rows, err := built.Get()
		require.NoError(t, err)
		assert.Equal(t, []string{"alice", "bob"}, subqNames(rows))

		logs := databasedb.GetQueryLog(ctx)
		require.Len(t, logs, 1)
		assert.Equal(t,
			`select * from "subq_accounts" where ("score" >= (select max(min_score) from "subq_tiers" where "active" = true) or "id" = (select "account_id" from "subq_orders" where "status" = 'pending' and "subq_orders"."deleted_at" is null)) and "subq_accounts"."deleted_at" is null order by "id" asc`,
			logs[0].Query,
		)

		// WhereNot with subquery: exclude accounts whose tier is the highest active tier (gold).
		nonGold, err := tx.Query[subqAccount]().
			WhereNot("tier", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.Table("subq_tiers").Select("code").Where("min_score", 100)
			}).
			OrderBy("id").
			Get()
		require.NoError(t, err)
		assert.Equal(t, []string{"bob", "carol"}, subqNames(nonGold))
	})

	t.Run("WhereIn / WhereNotIn with scoped Query[T] subquery leaves passed builder unmutated", func(t *testing.T) {
		sub := tx.Query[subqOrder]().
			Select("account_id").
			Where("amount", ">=", 100).
			ApplyScope("paid_only", func(q contractsorm.Query[subqOrder]) contractsorm.Query[subqOrder] {
				return q.Where("status", "paid").OrWhere("status", "settled")
			})

		// Soft-deleted order (999) is excluded by sub's SoftDeletingScope; pending order (300) is
		// excluded by sub's mounted paid_only scope; dave is excluded by outer's SoftDeletingScope.
		inRows, err := tx.Query[subqAccount]().
			WhereIn("id", sub).
			OrderBy("id").
			Get()
		require.NoError(t, err)
		assert.Equal(t, []string{"alice"}, subqNames(inRows))

		// Reusing the exact same sub builder for WhereNotIn proves sub was NOT mutated.
		notInRows, err := tx.Query[subqAccount]().
			WhereNotIn("id", sub).
			OrderBy("id").
			Get()
		require.NoError(t, err)
		assert.Equal(t, []string{"bob", "carol"}, subqNames(notInRows))

		// Executing sub itself still returns the exact same live paid >= 100 orders (alice x2, dave x1).
		directOrders, err := sub.Get()
		require.NoError(t, err)
		assert.Len(t, directOrders, 3)
	})

	t.Run("LHS subquery and both-sides subquery execute against SQLite", func(t *testing.T) {
		// Correlated LHS subquery: accounts with >= 2 live paid orders.
		twoPlus, err := tx.Query[subqAccount]().
			Where(contractsorm.Rel[subqOrder](func(sub contractsorm.Query[subqOrder]) contractsorm.Query[subqOrder] {
				return sub.SelectRaw("count(*)").
					WhereColumn("subq_orders.account_id", "subq_accounts.id").
					Where("status", "paid")
			}), ">=", 2).
			OrderBy("id").
			Get()
		require.NoError(t, err)
		assert.Equal(t, []string{"alice"}, subqNames(twoPlus))

		// Both-sides subqueries: count of live paid orders == count of all live orders (so alice and carol,
		// not bob who has 1 paid and 1 pending).
		allPaid, err := tx.Query[subqAccount]().
			Where(
				contractsorm.Rel[subqOrder](func(sub contractsorm.Query[subqOrder]) contractsorm.Query[subqOrder] {
					return sub.SelectRaw("count(*)").
						WhereColumn("subq_orders.account_id", "subq_accounts.id").
						Where("status", "paid")
				}),
				"=",
				contractsorm.Rel[subqOrder](func(sub contractsorm.Query[subqOrder]) contractsorm.Query[subqOrder] {
					return sub.SelectRaw("count(*)").
						WhereColumn("subq_orders.account_id", "subq_accounts.id")
				}),
			).
			OrderBy("id").
			Get()
		require.NoError(t, err)
		assert.Equal(t, []string{"alice", "carol"}, subqNames(allPaid))
	})

	t.Run("array/map wheres and WhereAll/WhereAny/WhereNone with subquery values", func(t *testing.T) {
		mapRows, err := tx.Query[subqAccount]().
			Where(map[string]any{
				"tier": func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.Table("subq_tiers").Select("code").Where("min_score", 50)
				},
			}).
			Get()
		require.NoError(t, err)
		assert.Equal(t, []string{"bob"}, subqNames(mapRows))

		anyRows, err := tx.Query[subqAccount]().
			WhereAny([]string{"score", "id"}, "=", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.Table("subq_tiers").Select("min_score").Where("code", "gold")
			}).
			OrderBy("id").
			Get()
		require.NoError(t, err)
		assert.Equal(t, []string{"alice"}, subqNames(anyRows))

		noneRows, err := tx.Query[subqAccount]().
			WhereNone([]string{"tier"}, "=", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.Table("subq_tiers").Select("code").Where("code", "gold")
			}).
			OrderBy("id").
			Get()
		require.NoError(t, err)
		assert.Equal(t, []string{"bob", "carol"}, subqNames(noneRows))
	})

	t.Run("subquery embedded inside WhereHas preserves bindings order", func(t *testing.T) {
		rows, err := tx.Query[subqAccount]().
			Where("score", ">=", 50).
			WhereHasRel[subqOrder]("Orders", func(orders contractsorm.Query[subqOrder]) contractsorm.Query[subqOrder] {
				return orders.Where("amount", ">=", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.Table("subq_tiers").Select("min_score").Where("code", "gold")
				}).Where("status", "paid")
			}).
			OrderBy("id").
			Get()
		require.NoError(t, err)
		assert.Equal(t, []string{"alice"}, subqNames(rows))
	})

	t.Run("invalid operator with subquery closure binds operator literally and never invokes closure", func(t *testing.T) {
		invoked := false
		rows, err := tx.Query[subqAccount]().
			Where("name", "alice", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				invoked = true
				return sub.Table("subq_tiers").Select("code")
			}).
			Get()
		require.NoError(t, err)
		assert.False(t, invoked)
		assert.Equal(t, []string{"alice"}, subqNames(rows))
	})

	t.Run("array 1-element nested closure, 1-arg void closure, Raw subquery, and scalar WhereIn rejection", func(t *testing.T) {
		arrayRows, err := tx.Query[subqAccount]().
			Where([]any{
				[]any{"score", ">=", 20},
				[]any{func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.Where("tier", "gold").OrWhere("tier", "bronze")
				}},
			}).
			OrderBy("id").
			Get()
		require.NoError(t, err)
		assert.Equal(t, []string{"alice", "carol"}, subqNames(arrayRows))

		voidRows, err := tx.Query[subqAccount]().
			Where(func(sub contractsorm.Query[subqAccount]) {
				sub.Where("name", "alice").OrWhere("name", "bob")
			}).
			OrderBy("id").
			Get()
		require.NoError(t, err)
		assert.Equal(t, []string{"alice", "bob"}, subqNames(voidRows))

		rawSub := tx.Query[subqTier]().Raw("select code from subq_tiers where active = ?", true)
		rawRows, err := tx.Query[subqAccount]().
			WhereIn("tier", rawSub).
			OrderBy("id").
			Get()
		require.NoError(t, err)
		assert.Equal(t, []string{"alice", "bob"}, subqNames(rawRows))

		_, err = tx.Query[subqAccount]().
			WhereIn("id", 123).
			Get()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QueryWhereInValuesInvalid)
	})

	t.Run("Update, Delete, ForceDelete with subqueries and error propagation", func(t *testing.T) {
		// Error propagation must NOT be masked by OrmMissingWhereClause and must NOT mutate rows.
		badSub := func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sub.Table("subq_tiers").Select("code").OrderBy("id", "invalid")
		}
		_, err := tx.Query[subqAccount]().WhereIn("tier", badSub).Update("score", 777)
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QueryOrderDirectionInvalid)

		_, err = tx.Query[subqAccount]().Where("tier", badSub).Delete()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QueryOrderDirectionInvalid)

		_, err = tx.Query[subqAccount]().Where("tier", badSub).ForceDelete()
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.QueryOrderDirectionInvalid)

		// Working Update via WhereIn subquery: bump score on inactive-tier accounts (carol).
		res, err := tx.Query[subqAccount]().
			WhereIn("tier", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.Table("subq_tiers").Select("code").Where("active", false)
			}).
			Update("score", 35)
		require.NoError(t, err)
		assert.Equal(t, int64(1), res.RowsAffected)

		updatedCarol, err := tx.Query[subqAccount]().WhereKey(carol.ID).First()
		require.NoError(t, err)
		require.NotNil(t, updatedCarol)
		assert.Equal(t, 35, updatedCarol.Score)

		// Working ForceDelete via Where subquery: remove bob using a subquery on his pending order.
		delRes, err := tx.Query[subqAccount]().
			Where("id", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.Table("subq_orders").Select("account_id").Where("status", "pending")
			}).
			ForceDelete()
		require.NoError(t, err)
		assert.Equal(t, int64(1), delRes.RowsAffected)

		remaining, err := tx.Query[subqAccount]().OrderBy("id").Get()
		require.NoError(t, err)
		assert.Equal(t, []uint64{alice.ID, carol.ID}, []uint64{remaining[0].ID, remaining[1].ID})
		assert.Equal(t, bob.Name, "bob")
	})
}
