package eloquent_update

import (
	"context"
	"regexp"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databasedriver "github.com/gradii/framework/database/driver"
	databasegorm "github.com/gradii/framework/database/gorm"
	databasequery "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/support/carbon"
)

func enableUpdateQueryLog(t *testing.T, query contractsorm.Query) (context.Context, contractsorm.Query) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())
	withCtx, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must support WithContext")

	return ctx, withCtx.WithContext(ctx)
}

func TestEloquentUpdateSQL_JoinedUpdateAgainstTableSharingTimestampsAndSoftDeletes(t *testing.T) {
	query := newRelationQuery(t)
	eloquentUpdateSchema(t, query)

	frozen := carbon.NewDateTime(carbon.Parse("2024-01-01 00:00:00"))
	carbon.SetTestNow(frozen.Carbon)
	t.Cleanup(func() { carbon.ClearTestNow() })

	m2 := testUpdateModel2{Name: "Before"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&m2))

	m3 := testUpdateModel3{Counter: 42}
	require.NoError(t, cloneRelationQuery(t, query).Create(&m3))

	later := carbon.NewDateTime(carbon.Parse("2024-06-15 10:30:00"))
	carbon.SetTestNow(later.Carbon)

	// Join test_model3 (which ALSO has id, deleted_at, created_at, updated_at) onto test_model2.
	joinedBuilder := cloneRelationQuery(t, query).Model(&testUpdateModel2{}).
		Join("test_model3", func(join contractsorm.Query) contractsorm.Query {
			return join.WhereColumn("test_model3.id", "=", "test_model2.id").
				Where("test_model3.counter", "=", 42)
		})

	assert.Equal(t,
		`update "test_model2" set "job" = ?, "name" = ?, "updated_at" = ? where "rowid" in (select "test_model2"."rowid" from "test_model2" inner join "test_model3" on "test_model3"."id" = "test_model2"."id" and "test_model3"."counter" = ? where "test_model2"."deleted_at" is null)`,
		joinedBuilder.ToSql().Update(map[string]any{"test_model2.name": "Abdul", "job": "Engineer"}),
	)

	ctx, logged := enableUpdateQueryLog(t, query)
	res, err := logged.Model(&testUpdateModel2{}).
		Join("test_model3", func(join contractsorm.Query) contractsorm.Query {
			return join.WhereColumn("test_model3.id", "=", "test_model2.id").
				Where("test_model3.counter", "=", 42)
		}).
		Update(map[string]any{"test_model2.name": "Abdul", "job": "Engineer"})
	require.NoError(t, err)
	assert.Equal(t, int64(1), res.RowsAffected)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t,
		`update "test_model2" set "job" = 'Engineer', "name" = 'Abdul', "updated_at" = '2024-06-15 10:30:00' where "rowid" in (select "test_model2"."rowid" from "test_model2" inner join "test_model3" on "test_model3"."id" = "test_model2"."id" and "test_model3"."counter" = 42 where "test_model2"."deleted_at" is null)`,
		logs[0].Query,
	)

	var reloaded testUpdateModel2
	require.NoError(t, cloneRelationQuery(t, query).Find(&reloaded, m2.ID))
	assert.Equal(t, "Abdul", reloaded.Name)
	require.NotNil(t, reloaded.Job)
	assert.Equal(t, "Engineer", *reloaded.Job)
}

func TestEloquentUpdateSQL_JoinedUpdateQualifiesUpdatedAtColumn(t *testing.T) {
	// Laravel's Eloquent\Builder::addUpdatedAtColumn qualifies automatic updated_at with the model's
	// table (`$this->model->getQualifiedUpdatedAtColumn()`, i.e. "test_model2.updated_at"):
	//   1. On grammars that compile UPDATE ... INNER JOIN ... SET ... directly (MySQL / BaseGrammar),
	//      SET must qualify `"test_model2"."updated_at" = ?` so joining another timestamped table
	//      (`test_model3`) never triggers an ambiguous `updated_at` column error.
	//   2. When the caller explicitly passes `"test_model2.updated_at"` in a joined Update on SQLite,
	//      addUpdatedAtColumn must recognize the qualified key rather than injecting a second
	//      `"updated_at"` assignment in SET.
	query := newRelationQuery(t)
	eloquentUpdateSchema(t, query)

	carbon.SetTestNow(carbon.Parse("2024-06-15 10:30:00"))
	t.Cleanup(func() { carbon.ClearTestNow() })

	m2 := testUpdateModel2{Name: "Before"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&m2))
	m3 := testUpdateModel3{Counter: 7}
	require.NoError(t, cloneRelationQuery(t, query).Create(&m3))

	// 1. Verify join-in-place UPDATE grammar (BaseGrammar / MySQL shape) qualifies
	// "test_model2"."updated_at" = ? in SET so joined timestamped tables cannot cause ambiguous column errors.
	joinInPlaceQuery := databasegorm.NewOrmBuilder(
		context.Background(),
		nil,
		contractsdatabase.Config{Driver: "mysql"},
		nil,
		nil,
		nil,
		nil,
		nil,
		nil,
		databasedriver.QueryComponents{
			Grammar:   databasequery.NewBaseGrammar(""),
			Processor: databasequery.NewProcessor("mysql"),
		},
	).Model(&testUpdateModel2{}).
		Join("test_model3", func(join contractsorm.Query) contractsorm.Query {
			return join.WhereColumn("test_model3.id", "=", "test_model2.id").
				Where("test_model3.counter", "=", 7)
		})

	joinUpdateSQL := joinInPlaceQuery.ToSql().Update(map[string]any{"test_model2.name": "Abdul", "job": "Engineer"})
	assert.Contains(t, joinUpdateSQL, `"test_model2"."updated_at" = ?`,
		"joined Update must qualify updated_at with the model's table so joined timestamped tables do not cause ambiguous column errors; got: %s", joinUpdateSQL)

	// 2. Verify SQLite joined Update with caller-supplied qualified "test_model2.updated_at" does not
	// emit duplicate `"updated_at" = ...` assignments in SET.
	ctx, logged := enableUpdateQueryLog(t, query)
	_, err := logged.Model(&testUpdateModel2{}).
		Join("test_model3", func(join contractsorm.Query) contractsorm.Query {
			return join.WhereColumn("test_model3.id", "=", "test_model2.id").
				Where("test_model3.counter", "=", 7)
		}).
		Update(map[string]any{
			"test_model2.name":       "Abdul",
			"test_model2.updated_at": "2020-02-02 02:02:02",
		})
	require.NoError(t, err)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	updatedAtAssigns := regexp.MustCompile(`"updated_at"\s*=`).FindAllString(logs[0].Query, -1)
	assert.Len(t, updatedAtAssigns, 1, "caller-supplied qualified test_model2.updated_at must not be duplicated by auto updated_at: %s", logs[0].Query)
	assert.Contains(t, logs[0].Query, `"updated_at" = '2020-02-02 02:02:02'`)
}

func TestEloquentUpdateSQL_SaveAndIncrementLoggedSQL(t *testing.T) {
	query := newRelationQuery(t)
	eloquentUpdateSchema(t, query)

	t0 := carbon.Parse("2024-03-01 08:00:00")
	carbon.SetTestNow(t0)
	t.Cleanup(func() { carbon.ClearTestNow() })

	// 1. Save on an unkeyed model compiles and logs INSERT.
	unkeyed := testUpdateModel2{Name: "Initial", Job: strPtr("Dev")}
	assert.Equal(t,
		`insert into "test_model2" ("created_at", "job", "name", "updated_at") values (?, ?, ?, ?)`,
		cloneRelationQuery(t, query).ToSql().Save(&unkeyed),
	)

	ctxInsert, loggedInsert := enableUpdateQueryLog(t, query)
	require.NoError(t, loggedInsert.Save(&unkeyed))
	require.NotZero(t, unkeyed.ID)

	logsInsert := databasedb.GetQueryLog(ctxInsert)
	require.Len(t, logsInsert, 1)
	assert.Equal(t,
		`insert into "test_model2" ("created_at", "job", "name", "updated_at") values ('2024-03-01 08:00:00', 'Dev', 'Initial', '2024-03-01 08:00:00')`,
		logsInsert[0].Query,
	)

	// 2. Save on a keyed model compiles and logs UPDATE scoped to primary key and soft-delete guard.
	t1 := carbon.Parse("2024-03-02 09:30:00")
	carbon.SetTestNow(t1)
	unkeyed.Name = "Promoted"
	unkeyed.Job = strPtr("Staff")

	assert.Equal(t,
		`update "test_model2" set "created_at" = ?, "job" = ?, "name" = ?, "updated_at" = ? where "test_model2"."deleted_at" is null and "id" = ?`,
		cloneRelationQuery(t, query).ToSql().Save(&unkeyed),
	)

	ctxSaveUpdate, loggedSaveUpdate := enableUpdateQueryLog(t, query)
	require.NoError(t, loggedSaveUpdate.Save(&unkeyed))

	logsSaveUpdate := databasedb.GetQueryLog(ctxSaveUpdate)
	require.Len(t, logsSaveUpdate, 1)
	assert.Equal(t,
		`update "test_model2" set "created_at" = '2024-03-01 08:00:00', "job" = 'Staff', "name" = 'Promoted', "updated_at" = '2024-03-02 09:30:00' where "test_model2"."deleted_at" is null and "id" = 1`,
		logsSaveUpdate[0].Query,
	)

	// 3. Increment compiles atomic `"counter" = "counter" + <step>` + updated_at + soft-delete scope.
	m3 := testUpdateModel3{Counter: 10}
	require.NoError(t, cloneRelationQuery(t, query).Create(&m3))

	t2 := carbon.Parse("2024-03-03 11:00:00")
	carbon.SetTestNow(t2)

	ctxInc, loggedInc := enableUpdateQueryLog(t, query)
	res, err := loggedInc.Model(&testUpdateModel3{}).Where("id", m3.ID).Increment("counter", 5)
	require.NoError(t, err)
	assert.Equal(t, int64(1), res.RowsAffected)

	logsInc := databasedb.GetQueryLog(ctxInc)
	require.Len(t, logsInc, 1)
	assert.Equal(t,
		`update "test_model3" set "counter" = "counter" + 5, "updated_at" = '2024-03-03 11:00:00' where "id" = 1 and "test_model3"."deleted_at" is null`,
		logsInc[0].Query,
	)
}
