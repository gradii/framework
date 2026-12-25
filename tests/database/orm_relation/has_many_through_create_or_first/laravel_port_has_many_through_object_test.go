package has_many_through_create_or_first

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
)

func hasManyThroughObject(tx *contractsorm.Tx, parent any) contractsorm.HasManyThroughQuery[hasManyThroughCreateOrFirstChild] {
	return tx.HasManyThrough[hasManyThroughCreateOrFirstChild](parent, "Children")
}

// --- firstOrNew --------------------------------------------------------------

func TestHasManyThroughObject_FirstOrNewMissFillsTheInstanceWithoutPersisting(t *testing.T) {
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)
	hasManyThroughCreateOrFirstFreezeNow(t)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}
	hasManyThroughCreateOrFirstSeedPivot(t, tx, 456, 123)

	ctx := databasedb.EnableQueryLog(context.Background())

	result, err := hasManyThroughObject(tx.WithContext(ctx), &parent).FirstOrNew(
		map[string]any{"attr": "new"}, map[string]any{"val": "nv"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Zero(t, result.ID, "firstOrNew never persists")
	assert.Equal(t, "new", result.Attr)
	assert.Equal(t, "nv", result.Val)
	assert.Nil(t, result.CreatedAt)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1, "the miss is the lookup select alone")
	assert.Equal(t, `select "child".*, "pivot"."parent_id" as "laravel_through_key" from "child" inner join "pivot" on "pivot"."id" = "child"."pivot_id" where "pivot"."parent_id" = 123 and "attr" = 'new' limit 1`, logs[0].Query)

	rows, err := tx.Query[hasManyThroughCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(0), rows)
}

func TestHasManyThroughObject_FirstOrNewHitReturnsTheRow(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	hasManyThroughCreateOrFirstSeedPivot(t, tx, 456, 123)
	seeded := hasManyThroughCreateOrFirstSeedChild(t, tx, 789, 456, "foo", "bar", now)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}

	ctx := databasedb.EnableQueryLog(context.Background())

	result, err := hasManyThroughObject(tx.WithContext(ctx), &parent).FirstOrNew(
		map[string]any{"attr": "foo"}, map[string]any{"val": "ignored"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, seeded.ID, result.ID)
	assert.Equal(t, uint(456), result.PivotID)
	assert.Equal(t, "bar", result.Val, "a hit returns the stored row untouched")

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `select "child".*, "pivot"."parent_id" as "laravel_through_key" from "child" inner join "pivot" on "pivot"."id" = "child"."pivot_id" where "pivot"."parent_id" = 123 and "attr" = 'foo' limit 1`, logs[0].Query)
}

// --- firstOrCreate -----------------------------------------------------------

func TestHasManyThroughObject_FirstOrCreateMissCreatesTheRecord(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}
	hasManyThroughCreateOrFirstSeedPivot(t, tx, 456, 123)

	ctx := databasedb.EnableQueryLog(context.Background())

	result, err := hasManyThroughObject(tx.WithContext(ctx), &parent).FirstOrCreate(
		map[string]any{"attr": "fresh"}, map[string]any{"val": "fv"})
	require.NoError(t, err)
	require.NotNil(t, result)

	require.NotZero(t, result.ID)
	assert.Equal(t, "fresh", result.Attr)
	assert.Equal(t, "fv", result.Val)
	require.NotNil(t, result.CreatedAt)
	assert.True(t, result.CreatedAt.StdTime().Equal(now.StdTime()))

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the miss is the lookup select plus the insert")
	assert.Equal(t, `select "child".*, "pivot"."parent_id" as "laravel_through_key" from "child" inner join "pivot" on "pivot"."id" = "child"."pivot_id" where "pivot"."parent_id" = 123 and "attr" = 'fresh' limit 1`, logs[0].Query)
	assert.Equal(t, `insert into "child" ("attr", "created_at", "updated_at", "val") values ('fresh', '2023-01-01 00:00:00', '2023-01-01 00:00:00', 'fv')`, logs[1].Query)

	rows, err := tx.Query[hasManyThroughCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyThroughObject_FirstOrCreateHitReturnsTheRow(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	hasManyThroughCreateOrFirstSeedPivot(t, tx, 456, 123)
	seeded := hasManyThroughCreateOrFirstSeedChild(t, tx, 789, 456, "foo", "bar", now)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}

	ctx := databasedb.EnableQueryLog(context.Background())

	result, err := hasManyThroughObject(tx.WithContext(ctx), &parent).FirstOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "ignored"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, seeded.ID, result.ID)
	assert.Equal(t, "bar", result.Val, "a hit returns the stored row untouched")

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1, "the hit is the lookup select alone")
	assert.Equal(t, `select "child".*, "pivot"."parent_id" as "laravel_through_key" from "child" inner join "pivot" on "pivot"."id" = "child"."pivot_id" where "pivot"."parent_id" = 123 and "attr" = 'foo' limit 1`, logs[0].Query)
}

// --- createOrFirst -----------------------------------------------------------

func TestHasManyThroughObject_CreateOrFirstMissInsertsWithoutALookup(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}
	hasManyThroughCreateOrFirstSeedPivot(t, tx, 456, 123)

	ctx := databasedb.EnableQueryLog(context.Background())

	result, err := hasManyThroughObject(tx.WithContext(ctx), &parent).CreateOrFirst(
		map[string]any{"attr": "direct"}, map[string]any{"val": "dv"})
	require.NoError(t, err)
	require.NotNil(t, result)

	require.NotZero(t, result.ID)
	assert.Equal(t, "direct", result.Attr)
	assert.Equal(t, "dv", result.Val)
	require.NotNil(t, result.CreatedAt)
	assert.True(t, result.CreatedAt.StdTime().Equal(now.StdTime()))

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1, "createOrFirst attempts the insert with no lookup first")
	assert.Equal(t, `insert into "child" ("attr", "created_at", "updated_at", "val") values ('direct', '2023-01-01 00:00:00', '2023-01-01 00:00:00', 'dv')`, logs[0].Query)
}

func TestHasManyThroughObject_CreateOrFirstLostRaceReadsTheWinnerBack(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	runRelationSchema(t, tx, `create unique index child_attr_unique on child (attr)`)
	hasManyThroughCreateOrFirstSeedPivot(t, tx, 456, 123)
	seeded := hasManyThroughCreateOrFirstSeedChild(t, tx, 789, 456, "foo", "bar", now)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}

	ctx := databasedb.EnableQueryLog(context.Background())

	result, err := hasManyThroughObject(tx.WithContext(ctx), &parent).CreateOrFirst(
		map[string]any{"attr": "foo"}, map[string]any{"val": "ignored"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, seeded.ID, result.ID, "the catch's re-read returns the unique-constraint winner")
	assert.Equal(t, uint(456), result.PivotID)
	assert.Equal(t, "bar", result.Val)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the failed insert attempt, then the catch's re-read")
	assert.Equal(t, `insert into "child" ("attr", "created_at", "updated_at", "val") values ('foo', '2023-01-01 00:00:00', '2023-01-01 00:00:00', 'ignored')`, logs[0].Query)
	assert.Equal(t, `select "child".*, "pivot"."parent_id" as "laravel_through_key" from "child" inner join "pivot" on "pivot"."id" = "child"."pivot_id" where "pivot"."parent_id" = 123 and "attr" = 'foo' limit 1`, logs[1].Query)
}

// --- updateOrCreate ----------------------------------------------------------

func TestHasManyThroughObject_UpdateOrCreateMissCreatesTheRecord(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}
	hasManyThroughCreateOrFirstSeedPivot(t, tx, 456, 123)

	ctx := databasedb.EnableQueryLog(context.Background())

	result, err := hasManyThroughObject(tx.WithContext(ctx), &parent).UpdateOrCreate(
		map[string]any{"attr": "upd"}, map[string]any{"val": "uv"})
	require.NoError(t, err)
	require.NotNil(t, result)

	require.NotZero(t, result.ID)
	assert.Equal(t, "upd", result.Attr)
	assert.Equal(t, "uv", result.Val)
	require.NotNil(t, result.CreatedAt)
	assert.True(t, result.CreatedAt.StdTime().Equal(now.StdTime()))

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the miss is the lookup select plus the insert")
	assert.Equal(t, `select "child".*, "pivot"."parent_id" as "laravel_through_key" from "child" inner join "pivot" on "pivot"."id" = "child"."pivot_id" where "pivot"."parent_id" = 123 and "attr" = 'upd' limit 1`, logs[0].Query)
	assert.Equal(t, `insert into "child" ("attr", "created_at", "updated_at", "val") values ('upd', '2023-01-01 00:00:00', '2023-01-01 00:00:00', 'uv')`, logs[1].Query)
}

func TestHasManyThroughObject_UpdateOrCreateHitUpdatesTheRecord(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	hasManyThroughCreateOrFirstSeedPivot(t, tx, 456, 123)
	seeded := hasManyThroughCreateOrFirstSeedChild(t, tx, 789, 456, "foo", "bar", now)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}

	ctx := databasedb.EnableQueryLog(context.Background())

	result, err := hasManyThroughObject(tx.WithContext(ctx), &parent).UpdateOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, seeded.ID, result.ID)
	assert.Equal(t, "baz", result.Val)

	reloaded, err := tx.Query[hasManyThroughCreateOrFirstChild]().Where("id", seeded.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, "baz", reloaded.Val, "the found row is filled with the values and saved")

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the hit is the lookup select plus the update")
	assert.Equal(t, `select "child".*, "pivot"."parent_id" as "laravel_through_key" from "child" inner join "pivot" on "pivot"."id" = "child"."pivot_id" where "pivot"."parent_id" = 123 and "attr" = 'foo' limit 1`, logs[0].Query)
	assert.Equal(t, `update "child" set "attr" = 'foo', "created_at" = '2023-01-01 00:00:00', "pivot_id" = 456, "updated_at" = '2023-01-01 00:00:00', "val" = 'baz' where "id" = 789`, logs[1].Query)
}
