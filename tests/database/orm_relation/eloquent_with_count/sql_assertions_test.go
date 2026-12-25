package eloquent_with_count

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

func enableWithCountQueryLog(t *testing.T, tx *contractsorm.Tx) (context.Context, *contractsorm.Tx) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())
	return ctx, tx.WithContext(ctx)
}

type sqlAssertSDAuthor struct {
	databaseorm.SoftDeletes

	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name       string `gorm:"column:name" db:"name"`
	BooksCount *int64 `gorm:"column:books_count;->" db:"books_count"`

	Books []*sqlAssertSDBook `gorm:"-" db:"-"`
}

func (sqlAssertSDAuthor) TableName() string { return "sd_authors" }

func (sqlAssertSDAuthor) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Books": contractsorm.HasMany{
			Related:    &sqlAssertSDBook{},
			ForeignKey: "author_id",
			LocalKey:   "id",
		},
	}
}

type sqlAssertSDBook struct {
	databaseorm.SoftDeletes

	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	AuthorID uint64 `gorm:"column:author_id" db:"author_id"`
	Status   string `gorm:"column:status" db:"status"`
}

func (sqlAssertSDBook) TableName() string { return "sd_books" }

func TestEloquentWithCountSQL_ScopedCallbackAndOuterWhereBindingsOrder(t *testing.T) {
	tx := newRelationQuery(t)
	ewcSchema(t, tx)

	one := ewcModel1{}
	require.NoError(t, tx.Query[ewcModel1]().Create(&one))

	two1 := ewcModel2{}
	two2 := ewcModel2{}
	require.NoError(t, tx.HasMany[ewcModel2](&one, "Twos").Create(&two1))
	require.NoError(t, tx.HasMany[ewcModel2](&one, "Twos").Create(&two2))

	four1 := ewcModel4{}
	four2 := ewcModel4{}
	require.NoError(t, tx.HasMany[ewcModel4](&one, "Fours").Create(&four1))
	require.NoError(t, tx.HasMany[ewcModel4](&one, "Fours").Create(&four2))

	// Chain outer Where BEFORE and AFTER WithCount callbacks to verify select bindings always precede where bindings.
	builder := tx.Query[ewcModel1]().
		Where("id", ">=", 1).
		WithCount(
			contractsorm.CountOf[ewcModel2]("Twos", "", func(q contractsorm.Query[ewcModel2]) contractsorm.Query[ewcModel2] {
				return q.Where("id", ">=", 2)
			}),
			contractsorm.CountOf[ewcModel4]("Fours", "fours_count", func(q contractsorm.Query[ewcModel4]) contractsorm.Query[ewcModel4] {
				return q.Where("one_id", "=", 1)
			}),
		).
		Where("id", "<=", 10)

	assert.Equal(t,
		`select "one".*, (select count(*) from "two" where "one"."id" = "two"."one_id" and "id" >= ?) as "twos_count", (select count(*) from "four" where "one"."id" = "four"."one_id" and "one_id" = ? and "id" > ?) as "fours_count" from "one" where "id" >= ? and "id" <= ?`,
		builder.ToSql().Get(),
	)
	assert.Equal(t,
		`select "one".*, (select count(*) from "two" where "one"."id" = "two"."one_id" and "id" >= 2) as "twos_count", (select count(*) from "four" where "one"."id" = "four"."one_id" and "one_id" = 1 and "id" > 1) as "fours_count" from "one" where "id" >= 1 and "id" <= 10`,
		builder.ToRawSql().Get(),
	)

	// Inspect raw select vs where binding buckets and flattened execution order on inner query.Builder.
	inner := builder.Unwrap().(*databasegorm.OrmBuilder).GetQuery()
	assert.Equal(t, []any{2, 1, 1}, inner.GetRawBindings()["select"])
	assert.Equal(t, []any{1, 10}, inner.GetRawBindings()["where"])
	assert.Equal(t, []any{2, 1, 1, 1, 10}, inner.GetBindings())

	ctx, logged := enableWithCountQueryLog(t, tx)
	results, err := logged.Query[ewcModel1]().
		Where("id", ">=", 1).
		WithCount(
			contractsorm.CountOf[ewcModel2]("Twos", "", func(q contractsorm.Query[ewcModel2]) contractsorm.Query[ewcModel2] {
				return q.Where("id", ">=", 2)
			}),
			contractsorm.CountOf[ewcModel4]("Fours", "fours_count", func(q contractsorm.Query[ewcModel4]) contractsorm.Query[ewcModel4] {
				return q.Where("one_id", "=", 1)
			}),
		).
		Where("id", "<=", 10).
		Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	require.NotNil(t, results[0].TwosCount)
	require.NotNil(t, results[0].FoursCount)
	assert.Equal(t, int64(1), *results[0].TwosCount)
	assert.Equal(t, int64(1), *results[0].FoursCount)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t,
		`select "one".*, (select count(*) from "two" where "one"."id" = "two"."one_id" and "id" >= 2) as "twos_count", (select count(*) from "four" where "one"."id" = "four"."one_id" and "one_id" = 1 and "id" > 1) as "fours_count" from "one" where "id" >= 1 and "id" <= 10`,
		logs[0].Query,
	)
}

func TestEloquentWithCountSQL_SoftDeletesInSubqueryAndOuterQuery(t *testing.T) {
	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table sd_authors (id integer primary key autoincrement, name text not null, deleted_at datetime null)`,
		`create table sd_books (id integer primary key autoincrement, author_id integer not null, status text not null, deleted_at datetime null)`,
	)

	alice := sqlAssertSDAuthor{Name: "Alice"}
	deletedAuthor := sqlAssertSDAuthor{Name: "Alice"}
	require.NoError(t, tx.Query[sqlAssertSDAuthor]().Create(&alice))
	require.NoError(t, tx.Query[sqlAssertSDAuthor]().Create(&deletedAuthor))
	_, err := tx.Query[sqlAssertSDAuthor]().Delete(&deletedAuthor)
	require.NoError(t, err)

	liveBook := sqlAssertSDBook{AuthorID: alice.ID, Status: "published"}
	trashedBook := sqlAssertSDBook{AuthorID: alice.ID, Status: "published"}
	draftBook := sqlAssertSDBook{AuthorID: alice.ID, Status: "draft"}
	require.NoError(t, tx.Query[sqlAssertSDBook]().Create(&liveBook))
	require.NoError(t, tx.Query[sqlAssertSDBook]().Create(&trashedBook))
	require.NoError(t, tx.Query[sqlAssertSDBook]().Create(&draftBook))
	_, err = tx.Query[sqlAssertSDBook]().Delete(&trashedBook)
	require.NoError(t, err)

	// 1. Default soft deletes on both inner count subquery and outer query.
	defaultBuilder := tx.Query[sqlAssertSDAuthor]().
		Where("name", "Alice").
		WithCountRel[sqlAssertSDBook]("Books", "", func(q contractsorm.Query[sqlAssertSDBook]) contractsorm.Query[sqlAssertSDBook] {
		return q.Where("status", "published")
	})

	assert.Equal(t,
		`select "sd_authors".*, (select count(*) from "sd_books" where "sd_authors"."id" = "sd_books"."author_id" and "status" = ? and "sd_books"."deleted_at" is null) as "books_count" from "sd_authors" where "name" = ? and "sd_authors"."deleted_at" is null`,
		defaultBuilder.ToSql().Get(),
	)
	assert.Equal(t,
		`select "sd_authors".*, (select count(*) from "sd_books" where "sd_authors"."id" = "sd_books"."author_id" and "status" = 'published' and "sd_books"."deleted_at" is null) as "books_count" from "sd_authors" where "name" = 'Alice' and "sd_authors"."deleted_at" is null`,
		defaultBuilder.ToRawSql().Get(),
	)
	assert.Equal(t, []any{"published", "Alice"}, defaultBuilder.Unwrap().(*databasegorm.OrmBuilder).GetQuery().GetBindings())

	ctx1, logged1 := enableWithCountQueryLog(t, tx)
	defaultAuthors, err := logged1.Query[sqlAssertSDAuthor]().
		Where("name", "Alice").
		WithCountRel[sqlAssertSDBook]("Books", "", func(q contractsorm.Query[sqlAssertSDBook]) contractsorm.Query[sqlAssertSDBook] {
		return q.Where("status", "published")
	}).
		Get()
	require.NoError(t, err)
	require.Len(t, defaultAuthors, 1)
	require.NotNil(t, defaultAuthors[0].BooksCount)
	assert.Equal(t, int64(1), *defaultAuthors[0].BooksCount)

	logs1 := databasedb.GetQueryLog(ctx1)
	require.Len(t, logs1, 1)
	assert.Equal(t,
		`select "sd_authors".*, (select count(*) from "sd_books" where "sd_authors"."id" = "sd_books"."author_id" and "status" = 'published' and "sd_books"."deleted_at" is null) as "books_count" from "sd_authors" where "name" = 'Alice' and "sd_authors"."deleted_at" is null`,
		logs1[0].Query,
	)

	// 2. Inner WithTrashed() inside WithCount callback omits inner deleted_at is null while preserving outer deleted_at is null.
	ctx2, logged2 := enableWithCountQueryLog(t, tx)
	innerTrashedQuery := logged2.Query[sqlAssertSDAuthor]().
		Where("name", "Alice").
		WithCountRel[sqlAssertSDBook]("Books", "", func(q contractsorm.Query[sqlAssertSDBook]) contractsorm.Query[sqlAssertSDBook] {
		return q.WithTrashed().Where("status", "published")
	})
	assert.Equal(t,
		`select "sd_authors".*, (select count(*) from "sd_books" where "sd_authors"."id" = "sd_books"."author_id" and "status" = ?) as "books_count" from "sd_authors" where "name" = ? and "sd_authors"."deleted_at" is null`,
		innerTrashedQuery.ToSql().Get(),
	)
	innerTrashedAuthors, err := innerTrashedQuery.Get()
	require.NoError(t, err)
	require.Len(t, innerTrashedAuthors, 1)
	require.NotNil(t, innerTrashedAuthors[0].BooksCount)
	assert.Equal(t, int64(2), *innerTrashedAuthors[0].BooksCount)

	logs2 := databasedb.GetQueryLog(ctx2)
	require.Len(t, logs2, 1)
	assert.Equal(t,
		`select "sd_authors".*, (select count(*) from "sd_books" where "sd_authors"."id" = "sd_books"."author_id" and "status" = 'published') as "books_count" from "sd_authors" where "name" = 'Alice' and "sd_authors"."deleted_at" is null`,
		logs2[0].Query,
	)
}
