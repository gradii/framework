package eloquent_aggregate

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databasegorm "github.com/gradii/framework/database/gorm"
	databaseorm "github.com/gradii/framework/database/orm"
)

func enableAggregateQueryLog(t *testing.T, query contractsorm.Query) (context.Context, contractsorm.Query) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())
	withCtx, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must support WithContext")

	return ctx, withCtx.WithContext(ctx)
}

type sqlAssertAggUser struct {
	ID              uint     `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	C               int      `gorm:"column:c" db:"c"`
	Name            string   `gorm:"column:name" db:"name"`
	Balance         *int     `gorm:"column:balance" db:"balance"`
	OrdersSumAmount *int64   `gorm:"column:orders_sum_amount;->" db:"orders_sum_amount"`
	OrdersAvgAmount *float64 `gorm:"column:orders_avg_amount;->" db:"orders_avg_amount"`
	OrdersMinAmount *int64   `gorm:"column:orders_min_amount;->" db:"orders_min_amount"`
	OrdersMaxAmount *int64   `gorm:"column:orders_max_amount;->" db:"orders_max_amount"`
	PaidTotal       *int64   `gorm:"column:paid_total;->" db:"paid_total"`

	Orders []*sqlAssertAggOrder `gorm:"-" db:"-"`
}

func (sqlAssertAggUser) TableName() string { return "users" }

func (sqlAssertAggUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Orders": contractsorm.HasMany{
			Related:    &sqlAssertAggOrder{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
	}
}

type sqlAssertAggOrder struct {
	databaseorm.SoftDeletes

	ID     uint   `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID uint   `gorm:"column:user_id" db:"user_id"`
	Amount int    `gorm:"column:amount" db:"amount"`
	Status string `gorm:"column:status" db:"status"`
}

func (sqlAssertAggOrder) TableName() string { return "orders" }

func TestEloquentAggregateSQL_DirectSumAvgMinMaxLoggedQueries(t *testing.T) {
	query := newRelationQuery(t)
	eloquentAggregateSchema(t, query)

	seedUserAggregateRow(t, query, 1, "u1", intPtr(10))
	seedUserAggregateRow(t, query, 2, "u2", intPtr(20))
	seedUserAggregateRow(t, query, 3, "u3", intPtr(40))
	seedUserAggregateRow(t, query, 4, "u4", nil)

	sumPreview := cloneRelationQuery(t, query).Model(&userAggregateTest{}).Where("c", ">=", 2)
	assert.Equal(t, `select sum("balance") as aggregate from "users" where "c" >= ?`, sumPreview.ToSql().Sum("balance", &userAggregateTest{}))
	assert.Equal(t, `select sum("balance") as aggregate from "users" where "c" >= 2`, sumPreview.ToRawSql().Sum("balance", &userAggregateTest{}))

	ctx, logged := enableAggregateQueryLog(t, query)

	var sum int64
	require.NoError(t, cloneRelationQuery(t, logged).Model(&userAggregateTest{}).Where("c", ">=", 2).Sum("balance", &sum))
	assert.Equal(t, int64(60), sum)

	var avg *float64
	require.NoError(t, cloneRelationQuery(t, logged).Model(&userAggregateTest{}).Where("c", ">=", 2).Avg("balance", &avg))
	require.NotNil(t, avg)
	assert.Equal(t, float64(30), *avg)

	var min *int64
	require.NoError(t, cloneRelationQuery(t, logged).Model(&userAggregateTest{}).Where("c", ">=", 2).Min("balance", &min))
	require.NotNil(t, min)
	assert.Equal(t, int64(20), *min)

	var max *int64
	require.NoError(t, cloneRelationQuery(t, logged).Model(&userAggregateTest{}).Where("c", ">=", 2).Max("balance", &max))
	require.NotNil(t, max)
	assert.Equal(t, int64(40), *max)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 4)
	assert.Equal(t, `select sum("balance") as aggregate from "users" where "c" >= 2`, logs[0].Query)
	assert.Equal(t, `select avg("balance") as aggregate from "users" where "c" >= 2`, logs[1].Query)
	assert.Equal(t, `select min("balance") as aggregate from "users" where "c" >= 2`, logs[2].Query)
	assert.Equal(t, `select max("balance") as aggregate from "users" where "c" >= 2`, logs[3].Query)
}

func TestEloquentAggregateSQL_WithSumWithAvgWithMinWithMaxAndRelationDirectAggregates(t *testing.T) {
	query := newRelationQuery(t)
	eloquentAggregateSchema(t, query)
	runRelationSchema(t, query,
		`create table orders (id integer primary key autoincrement, user_id integer not null, amount integer not null, status text not null, deleted_at datetime null)`,
	)

	seedUserAggregateRow(t, query, 1, "Alice", intPtr(100))
	seedUserAggregateRow(t, query, 2, "Bob", intPtr(200))

	orders := []sqlAssertAggOrder{
		{UserID: 1, Amount: 10, Status: "paid"},
		{UserID: 1, Amount: 30, Status: "paid"},
		{UserID: 1, Amount: 50, Status: "pending"},
		{UserID: 1, Amount: 90, Status: "paid"},
	}
	for i := range orders {
		require.NoError(t, cloneRelationQuery(t, query).Create(&orders[i]))
	}
	// Soft-delete the 90 order to verify soft-delete filtering inside WithSum/Avg/Min/Max and direct relation aggregates.
	_, err := cloneRelationQuery(t, query).Delete(&orders[3])
	require.NoError(t, err)

	// 1. WithSum, WithAvg, WithMin, WithMax, and constrained WithSum alias on a single SELECT.
	withAggBuilder := cloneRelationQuery(t, query).Model(&sqlAssertAggUser{}).
		Where("name", "Alice").
		WithSum("Orders", "amount").
		WithAvg("Orders", "amount").
		WithMin("Orders", "amount").
		WithMax("Orders", "amount").
		WithSum("Orders as paid_total", "amount", func(q contractsorm.Query) contractsorm.Query {
			return q.Where("status", "paid")
		})

	expectedToSQL := `select "users".*, ` +
		`(select sum("orders"."amount") from "orders" where "users"."id" = "orders"."user_id" and "orders"."deleted_at" is null) as "orders_sum_amount", ` +
		`(select avg("orders"."amount") from "orders" where "users"."id" = "orders"."user_id" and "orders"."deleted_at" is null) as "orders_avg_amount", ` +
		`(select min("orders"."amount") from "orders" where "users"."id" = "orders"."user_id" and "orders"."deleted_at" is null) as "orders_min_amount", ` +
		`(select max("orders"."amount") from "orders" where "users"."id" = "orders"."user_id" and "orders"."deleted_at" is null) as "orders_max_amount", ` +
		`(select sum("orders"."amount") from "orders" where "users"."id" = "orders"."user_id" and "status" = ? and "orders"."deleted_at" is null) as "paid_total" ` +
		`from "users" where "name" = ?`
	expectedRawSQL := `select "users".*, ` +
		`(select sum("orders"."amount") from "orders" where "users"."id" = "orders"."user_id" and "orders"."deleted_at" is null) as "orders_sum_amount", ` +
		`(select avg("orders"."amount") from "orders" where "users"."id" = "orders"."user_id" and "orders"."deleted_at" is null) as "orders_avg_amount", ` +
		`(select min("orders"."amount") from "orders" where "users"."id" = "orders"."user_id" and "orders"."deleted_at" is null) as "orders_min_amount", ` +
		`(select max("orders"."amount") from "orders" where "users"."id" = "orders"."user_id" and "orders"."deleted_at" is null) as "orders_max_amount", ` +
		`(select sum("orders"."amount") from "orders" where "users"."id" = "orders"."user_id" and "status" = 'paid' and "orders"."deleted_at" is null) as "paid_total" ` +
		`from "users" where "name" = 'Alice'`

	assert.Equal(t, expectedToSQL, withAggBuilder.ToSql().Get(&[]sqlAssertAggUser{}))
	assert.Equal(t, expectedRawSQL, withAggBuilder.ToRawSql().Get(&[]sqlAssertAggUser{}))
	assert.Equal(t, []any{"paid", "Alice"}, withAggBuilder.(*databasegorm.OrmBuilder).GetQuery().GetBindings())

	ctxWith, loggedWith := enableAggregateQueryLog(t, query)
	var users []sqlAssertAggUser
	require.NoError(t, loggedWith.Model(&sqlAssertAggUser{}).
		Where("name", "Alice").
		WithSum("Orders", "amount").
		WithAvg("Orders", "amount").
		WithMin("Orders", "amount").
		WithMax("Orders", "amount").
		WithSum("Orders as paid_total", "amount", func(q contractsorm.Query) contractsorm.Query {
			return q.Where("status", "paid")
		}).
		Get(&users))

	require.Len(t, users, 1)
	require.NotNil(t, users[0].OrdersSumAmount)
	require.NotNil(t, users[0].OrdersAvgAmount)
	require.NotNil(t, users[0].OrdersMinAmount)
	require.NotNil(t, users[0].OrdersMaxAmount)
	require.NotNil(t, users[0].PaidTotal)
	assert.Equal(t, int64(90), *users[0].OrdersSumAmount)
	assert.Equal(t, float64(30), *users[0].OrdersAvgAmount)
	assert.Equal(t, int64(10), *users[0].OrdersMinAmount)
	assert.Equal(t, int64(50), *users[0].OrdersMaxAmount)
	assert.Equal(t, int64(40), *users[0].PaidTotal)

	logsWith := databasedb.GetQueryLog(ctxWith)
	require.Len(t, logsWith, 1)
	assert.Equal(t, expectedRawSQL, logsWith[0].Query)

	// 2. Direct Sum/Avg/Min/Max on relation query with constraints.
	alice := sqlAssertAggUser{ID: 1}
	ctxRel, loggedRel := enableAggregateQueryLog(t, query)

	var relSum int64
	require.NoError(t, cloneRelationQuery(t, loggedRel).Related(&alice, "Orders").Where("status", "paid").Sum("amount", &relSum))
	assert.Equal(t, int64(40), relSum)

	var relAvg *float64
	require.NoError(t, cloneRelationQuery(t, loggedRel).Related(&alice, "Orders").Where("status", "paid").Avg("amount", &relAvg))
	require.NotNil(t, relAvg)
	assert.Equal(t, float64(20), *relAvg)

	var relMin *int64
	require.NoError(t, cloneRelationQuery(t, loggedRel).Related(&alice, "Orders").Where("status", "paid").Min("amount", &relMin))
	require.NotNil(t, relMin)
	assert.Equal(t, int64(10), *relMin)

	var relMax *int64
	require.NoError(t, cloneRelationQuery(t, loggedRel).Related(&alice, "Orders").Where("status", "paid").Max("amount", &relMax))
	require.NotNil(t, relMax)
	assert.Equal(t, int64(30), *relMax)

	logsRel := databasedb.GetQueryLog(ctxRel)
	require.Len(t, logsRel, 4)
	assert.Equal(t, `select sum("amount") as aggregate from "orders" where "orders"."user_id" = 1 and "orders"."user_id" is not null and "status" = 'paid' and "orders"."deleted_at" is null`, logsRel[0].Query)
	assert.Equal(t, `select avg("amount") as aggregate from "orders" where "orders"."user_id" = 1 and "orders"."user_id" is not null and "status" = 'paid' and "orders"."deleted_at" is null`, logsRel[1].Query)
	assert.Equal(t, `select min("amount") as aggregate from "orders" where "orders"."user_id" = 1 and "orders"."user_id" is not null and "status" = 'paid' and "orders"."deleted_at" is null`, logsRel[2].Query)
	assert.Equal(t, `select max("amount") as aggregate from "orders" where "orders"."user_id" = 1 and "orders"."user_id" is not null and "status" = 'paid' and "orders"."deleted_at" is null`, logsRel[3].Query)
}
