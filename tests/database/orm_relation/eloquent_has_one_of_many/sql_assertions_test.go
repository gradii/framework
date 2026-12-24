package eloquent_has_one_of_many

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/support/carbon"
)

func enableOfManyQueryLog(t *testing.T, query contractsorm.Query) (context.Context, contractsorm.Query) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())
	withCtx, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must support WithContext")

	return ctx, withCtx.WithContext(ctx)
}

func TestEloquentHasOneOfManySQL_EagerWithLatestLoginExecutesTwoQueriesWithMaxSubqueryJoin(t *testing.T) {
	query := ehoomSetup(t)

	user1 := ehoomUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user1))
	l1 := ehoomLogin{}
	l2 := ehoomLogin{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&user1, "LatestLogin").(contractsorm.HasOneRelation).Create(&l1))
	require.NoError(t, cloneRelationQuery(t, query).Related(&user1, "LatestLogin").(contractsorm.HasOneRelation).Create(&l2))

	user2 := ehoomUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user2))
	l3 := ehoomLogin{}
	l4 := ehoomLogin{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&user2, "LatestLogin").(contractsorm.HasOneRelation).Create(&l3))
	require.NoError(t, cloneRelationQuery(t, query).Related(&user2, "LatestLogin").(contractsorm.HasOneRelation).Create(&l4))

	// Preview lazy ToSql for LatestLogin on user1.
	lazyRel := cloneRelationQuery(t, query).Related(&user1, "LatestLogin")
	assert.Equal(t,
		`select "logins".* from "logins" inner join (select MAX("logins"."id") as "id_aggregate", "logins"."user_id" from "logins" where "logins"."user_id" = ? and "logins"."user_id" is not null group by "logins"."user_id") as "latest_login" on "latest_login"."id_aggregate" = "logins"."id" and "latest_login"."user_id" = "logins"."user_id" where "logins"."user_id" = ? and "logins"."user_id" is not null limit 1`,
		lazyRel.ToSql().First(&ehoomLogin{}),
	)

	// Eager With("LatestLogin") must execute EXACTLY 2 queries (1 parent + 1 MAX aggregate join).
	ctx, logged := enableOfManyQueryLog(t, query)
	var users []ehoomUser
	require.NoError(t, logged.Model(&ehoomUser{}).With("LatestLogin").OrderBy("id").Get(&users))

	require.Len(t, users, 2)
	require.NotNil(t, users[0].LatestLogin)
	require.NotNil(t, users[1].LatestLogin)
	assert.Equal(t, l2.ID, users[0].LatestLogin.ID)
	assert.Equal(t, l4.ID, users[1].LatestLogin.ID)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, `With("LatestLogin") must execute exactly 2 queries`)
	assert.Equal(t, `select * from "users" order by "id" asc`, logs[0].Query)
	assert.Equal(t,
		`select "logins".* from "logins" inner join (select MAX("logins"."id") as "id_aggregate", "logins"."user_id" from "logins" where "logins"."user_id" in (1, 2) group by "logins"."user_id") as "latest_login" on "latest_login"."id_aggregate" = "logins"."id" and "latest_login"."user_id" = "logins"."user_id"`,
		logs[1].Query,
	)
}

func TestEloquentHasOneOfManySQL_MinAggregateAndMultiColumnOfManyNestedSubqueries(t *testing.T) {
	query := ehoomSetup(t)

	user := ehoomUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	s1 := ehoomState{
		State: "draft",
		Type:  "normal",
		Timestamps: databaseorm.Timestamps{
			CreatedAt: carbon.NewDateTime(carbon.Parse("2023-01-01 00:00:00")),
			UpdatedAt: carbon.NewDateTime(carbon.Parse("2023-01-02 00:00:00")),
		},
	}
	s2 := ehoomState{
		State: "active",
		Type:  "normal",
		Timestamps: databaseorm.Timestamps{
			CreatedAt: carbon.NewDateTime(carbon.Parse("2023-01-02 00:00:00")),
			UpdatedAt: carbon.NewDateTime(carbon.Parse("2023-01-03 00:00:00")),
		},
	}
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "States").(contractsorm.HasManyRelation).Create(&s1))
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "States").(contractsorm.HasManyRelation).Create(&s2))

	// 1. Lazy MIN aggregate on non-key column (`OldestUpdatedState`: MIN(updated_at) + MAX(id) tie-breaker).
	ctxMin, loggedMin := enableOfManyQueryLog(t, query)
	require.NoError(t, loggedMin.Load(&user, "OldestUpdatedState"))
	require.NotNil(t, user.OldestUpdatedState)
	assert.Equal(t, s1.ID, user.OldestUpdatedState.ID)

	logsMin := databasedb.GetQueryLog(ctxMin)
	require.Len(t, logsMin, 1)
	assert.Equal(t,
		`select "states".* from "states" inner join (`+
			`select min("states"."id") as "id_aggregate", min("states"."updated_at") as "updated_at_aggregate", "states"."user_id" `+
			`from "states" inner join (`+
			`select min("states"."updated_at") as "updated_at_aggregate", "states"."user_id" `+
			`from "states" where "states"."user_id" in (1) group by "states"."user_id"`+
			`) as "oldest_updated_state" on "oldest_updated_state"."updated_at_aggregate" = "states"."updated_at" and "oldest_updated_state"."user_id" = "states"."user_id" `+
			`group by "states"."user_id"`+
			`) as "oldest_updated_state" on "oldest_updated_state"."id_aggregate" = "states"."id" and "oldest_updated_state"."updated_at_aggregate" = "states"."updated_at" and "oldest_updated_state"."user_id" = "states"."user_id"`,
		logsMin[0].Query,
	)

	// 2. Multi-aggregate `OfManyColumns` (`LatestUpdatedLatestCreatedState`: MAX(updated_at) -> MAX(created_at) -> MAX(id)).
	ctxMulti, loggedMulti := enableOfManyQueryLog(t, query)
	var users []ehoomUser
	require.NoError(t, loggedMulti.Model(&ehoomUser{}).
		With("LatestUpdatedLatestCreatedState", "OldestUpdatedOldestCreatedState").
		Get(&users))
	require.Len(t, users, 1)
	require.NotNil(t, users[0].LatestUpdatedLatestCreatedState)
	require.NotNil(t, users[0].OldestUpdatedOldestCreatedState)
	assert.Equal(t, s2.ID, users[0].LatestUpdatedLatestCreatedState.ID)
	assert.Equal(t, s1.ID, users[0].OldestUpdatedOldestCreatedState.ID)

	logsMulti := databasedb.GetQueryLog(ctxMulti)
	require.Len(t, logsMulti, 3, "1 parent query + 1 query per OfManyColumns eager relation")
	assert.Equal(t, `select * from "users"`, logsMulti[0].Query)
	assert.Equal(t,
		`select "states".* from "states" inner join (`+
			`select MAX("states"."id") as "id_aggregate", min("states"."created_at") as "created_at_aggregate", min("states"."updated_at") as "updated_at_aggregate", "states"."user_id" `+
			`from "states" inner join (`+
			`select max("states"."created_at") as "created_at_aggregate", min("states"."updated_at") as "updated_at_aggregate", "states"."user_id" `+
			`from "states" inner join (`+
			`select max("states"."updated_at") as "updated_at_aggregate", "states"."user_id" `+
			`from "states" where "states"."user_id" in (1) group by "states"."user_id"`+
			`) as "latest_updated_latest_created_state" on "latest_updated_latest_created_state"."updated_at_aggregate" = "states"."updated_at" and "latest_updated_latest_created_state"."user_id" = "states"."user_id" `+
			`group by "states"."user_id"`+
			`) as "latest_updated_latest_created_state" on "latest_updated_latest_created_state"."created_at_aggregate" = "states"."created_at" and "latest_updated_latest_created_state"."updated_at_aggregate" = "states"."updated_at" and "latest_updated_latest_created_state"."user_id" = "states"."user_id" `+
			`group by "states"."user_id"`+
			`) as "latest_updated_latest_created_state" on "latest_updated_latest_created_state"."id_aggregate" = "states"."id" and "latest_updated_latest_created_state"."created_at_aggregate" = "states"."created_at" and "latest_updated_latest_created_state"."updated_at_aggregate" = "states"."updated_at" and "latest_updated_latest_created_state"."user_id" = "states"."user_id"`,
		logsMulti[1].Query,
	)
	assert.Equal(t,
		`select "states".* from "states" inner join (`+
			`select MAX("states"."id") as "id_aggregate", min("states"."created_at") as "created_at_aggregate", min("states"."updated_at") as "updated_at_aggregate", "states"."user_id" `+
			`from "states" inner join (`+
			`select min("states"."created_at") as "created_at_aggregate", min("states"."updated_at") as "updated_at_aggregate", "states"."user_id" `+
			`from "states" inner join (`+
			`select min("states"."updated_at") as "updated_at_aggregate", "states"."user_id" `+
			`from "states" where "states"."user_id" in (1) group by "states"."user_id"`+
			`) as "oldest_updated_oldest_created_state" on "oldest_updated_oldest_created_state"."updated_at_aggregate" = "states"."updated_at" and "oldest_updated_oldest_created_state"."user_id" = "states"."user_id" `+
			`group by "states"."user_id"`+
			`) as "oldest_updated_oldest_created_state" on "oldest_updated_oldest_created_state"."created_at_aggregate" = "states"."created_at" and "oldest_updated_oldest_created_state"."updated_at_aggregate" = "states"."updated_at" and "oldest_updated_oldest_created_state"."user_id" = "states"."user_id" `+
			`group by "states"."user_id"`+
			`) as "oldest_updated_oldest_created_state" on "oldest_updated_oldest_created_state"."id_aggregate" = "states"."id" and "oldest_updated_oldest_created_state"."created_at_aggregate" = "states"."created_at" and "oldest_updated_oldest_created_state"."updated_at_aggregate" = "states"."updated_at" and "oldest_updated_oldest_created_state"."user_id" = "states"."user_id"`,
		logsMulti[2].Query,
	)
}
