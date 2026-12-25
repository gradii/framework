package has_many

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
)

func TestHasMany_LimitOnAnExistingParentCompilesThePlainLimit(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)
	for _, name := range []string{"a", "b", "c"} {
		hasManySeedItem(t, tx, &user, hasManyItem{Name: name})
	}

	ctx := databasedb.EnableQueryLog(context.Background())

	items, err := tx.WithContext(ctx).HasMany[hasManyItem](&user, "Items").Take(2).Get()
	require.NoError(t, err)
	assert.Len(t, items, 2, "the plain limit caps the existing parent's read")

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `select * from "items" where "items"."foreign_key" = 1 and "items"."foreign_key" is not null limit 2`, logs[0].Query)
}

func TestHasMany_LimitOnANewParentCompilesTheGroupLimit(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)
	for _, name := range []string{"a", "b", "c"} {
		hasManySeedItem(t, tx, &user, hasManyItem{Name: name})
	}

	ctx := databasedb.EnableQueryLog(context.Background())

	// A prototype parent: no key, so the relation routes the limit through groupLimit.
	items, err := tx.WithContext(ctx).HasMany[hasManyItem](&hasManyUser{}, "Items").Limit(2).Get()
	require.NoError(t, err)
	assert.Empty(t, items)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `select * from (select *, row_number() over (partition by "items"."foreign_key") as "laravel_row" from "items" where "items"."foreign_key" = 0 and "items"."foreign_key" is not null) as "laravel_table" where "laravel_row" <= 2 order by "laravel_row"`, logs[0].Query)
}

func TestHasMany_EagerLimitCompilesTheGroupLimit(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user1 := hasManySeedUser(t, tx, 1)
	user2 := hasManySeedUser(t, tx, 2)
	for _, name := range []string{"a", "b", "c"} {
		hasManySeedItem(t, tx, &user1, hasManyItem{Name: name})
		hasManySeedItem(t, tx, &user2, hasManyItem{Name: name})
	}

	ctx := databasedb.EnableQueryLog(context.Background())

	found, err := tx.WithContext(ctx).Query[hasManyUser]().OrderBy("id").
		WithRel[hasManyItem]("Items", func(q contractsorm.Query[hasManyItem]) contractsorm.Query[hasManyItem] {
		return q.Limit(2)
	}).
		Get()
	require.NoError(t, err)
	require.Len(t, found, 2)
	assert.Len(t, found[0].Items, 2, "the eager callback's limit caps rows per parent")
	assert.Len(t, found[1].Items, 2)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2)
	assert.Equal(t, `select * from (select *, row_number() over (partition by "items"."foreign_key") as "laravel_row" from "items" where "items"."foreign_key" in (1, 2)) as "laravel_table" where "laravel_row" <= 2 order by "laravel_row"`, logs[1].Query)
}
