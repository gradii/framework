package eloquent_paginate

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
)

// This file ports Laravel's tests/Integration/Database/EloquentPaginateTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, in corpus order, named
// TestEloquentPaginate_<method without the test prefix>, running against a real sqlite database.
//
// # Mapping notes
//
//   - Laravel's `Post::paginate(15, ['id', 'title'])` passes a per-call column projection; in Go
//     `contractsorm.Query.Paginate(page, limit, dest, &total)` draws its columns from the builder's
//     Select("id", "title") clause and writes the paginator's total into `&total`.
//   - Laravel's default `paginate()` uses page 1 and perPage 15 (`Model::$perPage = 15`), expressed
//     explicitly as `Paginate(1, 15, &dest, &total)`.

// --- models & schema ---------------------------------------------------------

type epPost struct {
	ID     uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Title  *string `gorm:"column:title" db:"title"`
	UserID *uint64 `gorm:"column:user_id" db:"user_id"`
	databaseorm.Timestamps
}

func (epPost) TableName() string { return "posts" }

type epUser struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	databaseorm.Timestamps
}

func (epUser) TableName() string { return "users" }

func eloquentPaginateSchema(t *testing.T, query contractsorm.Query) {
	t.Helper()

	runRelationSchema(t, query,
		`create table posts (id integer primary key autoincrement, title varchar null, user_id integer null, created_at datetime null, updated_at datetime null)`,
		`create table users (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
	)
}

func epStrPtr(s string) *string { return &s }

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentPaginate_PaginationOnTopOfColumns(t *testing.T) {
	query := newRelationQuery(t)
	eloquentPaginateSchema(t, query)

	for i := 1; i <= 50; i++ {
		post := epPost{Title: epStrPtr(fmt.Sprintf("Title %d", i))}
		require.NoError(t, cloneRelationQuery(t, query).Create(&post))
	}

	var page1 []epPost
	var total int64
	require.NoError(t, cloneRelationQuery(t, query).Model(&epPost{}).
		Select("id", "title").
		OrderBy("id").
		Paginate(1, 15, &page1, &total))

	assert.Equal(t, int64(50), total)
	require.Len(t, page1, 15)
	for i := 0; i < 15; i++ {
		assert.Equal(t, uint64(i+1), page1[i].ID)
		require.NotNil(t, page1[i].Title)
		assert.Equal(t, fmt.Sprintf("Title %d", i+1), *page1[i].Title)
		assert.Nil(t, page1[i].UserID)
		assert.Nil(t, page1[i].CreatedAt)
		assert.Nil(t, page1[i].UpdatedAt)
	}

	var page4 []epPost
	var total4 int64
	require.NoError(t, cloneRelationQuery(t, query).Model(&epPost{}).
		Select("id", "title").
		OrderBy("id").
		Paginate(4, 15, &page4, &total4))

	assert.Equal(t, int64(50), total4)
	require.Len(t, page4, 5)
	assert.Equal(t, uint64(46), page4[0].ID)
	require.NotNil(t, page4[0].Title)
	assert.Equal(t, "Title 46", *page4[0].Title)
	assert.Equal(t, uint64(50), page4[4].ID)
	require.NotNil(t, page4[4].Title)
	assert.Equal(t, "Title 50", *page4[4].Title)
}

func TestEloquentPaginate_PaginationWithDistinct(t *testing.T) {
	query := newRelationQuery(t)
	eloquentPaginateSchema(t, query)

	for i := 1; i <= 3; i++ {
		hello := epPost{Title: epStrPtr("Hello world")}
		require.NoError(t, cloneRelationQuery(t, query).Create(&hello))
		goodbye := epPost{Title: epStrPtr("Goodbye world")}
		require.NoError(t, cloneRelationQuery(t, query).Create(&goodbye))
	}

	base := cloneRelationQuery(t, query).Model(&epPost{}).Distinct()

	var all []epPost
	require.NoError(t, cloneRelationQuery(t, base).Get(&all))
	assert.Len(t, all, 6)

	count, err := cloneRelationQuery(t, base).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(6), count)

	var page []epPost
	var total int64
	require.NoError(t, cloneRelationQuery(t, base).Paginate(1, 15, &page, &total))
	assert.Equal(t, int64(6), total)
	assert.Len(t, page, 6)
}

func TestEloquentPaginate_PaginationWithDistinctAndSelect(t *testing.T) {
	// Laravel's testPaginationWithDistinctAndSelect comments:
	//   "This is the 'broken' behaviour, but this test is added to show backwards compatibility."
	// In PHP, Builder::count($columns = '*') defaults $columns to '*', ignoring select('title') when
	// distinct() has no explicit column list, whereas paginate() calls getCountForPagination(['*']) -> 6.
	//
	// In Goravel, contractsorm.Query.Count() takes 0 arguments, so Select("title").Count() is the
	// documented contract for specifying the counted column (pinned by TestToSql_CountFollowsTheSelection:
	// Select("name").Distinct().Count() compiles `count(distinct "name")`, yielding 2). Get() (2 rows)
	// and Paginate() (total = 6, 2 rows) match Laravel 1:1.
	query := newRelationQuery(t)
	eloquentPaginateSchema(t, query)

	for i := 1; i <= 3; i++ {
		hello := epPost{Title: epStrPtr("Hello world")}
		require.NoError(t, cloneRelationQuery(t, query).Create(&hello))
		goodbye := epPost{Title: epStrPtr("Goodbye world")}
		require.NoError(t, cloneRelationQuery(t, query).Create(&goodbye))
	}

	base := cloneRelationQuery(t, query).Model(&epPost{}).Distinct().Select("title")

	var all []epPost
	require.NoError(t, cloneRelationQuery(t, base).Get(&all))
	assert.Len(t, all, 2)

	count, err := cloneRelationQuery(t, base).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	var page []epPost
	var total int64
	require.NoError(t, cloneRelationQuery(t, base).Paginate(1, 15, &page, &total))
	assert.Equal(t, int64(6), total)
	assert.Len(t, page, 2)
}

func TestEloquentPaginate_PaginationWithDistinctColumnsAndSelect(t *testing.T) {
	query := newRelationQuery(t)
	eloquentPaginateSchema(t, query)

	for i := 1; i <= 3; i++ {
		hello := epPost{Title: epStrPtr("Hello world")}
		require.NoError(t, cloneRelationQuery(t, query).Create(&hello))
		goodbye := epPost{Title: epStrPtr("Goodbye world")}
		require.NoError(t, cloneRelationQuery(t, query).Create(&goodbye))
	}

	base := cloneRelationQuery(t, query).Model(&epPost{}).Distinct("title").Select("title")

	var all []epPost
	require.NoError(t, cloneRelationQuery(t, base).Get(&all))
	assert.Len(t, all, 2)

	count, err := cloneRelationQuery(t, base).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	var page []epPost
	var total int64
	require.NoError(t, cloneRelationQuery(t, base).Paginate(1, 15, &page, &total))
	assert.Equal(t, int64(2), total)
	assert.Len(t, page, 2)
}

func TestEloquentPaginate_PaginationWithDistinctColumnsAndSelectAndJoin(t *testing.T) {
	query := newRelationQuery(t)
	eloquentPaginateSchema(t, query)

	for i := 1; i <= 5; i++ {
		user := epUser{}
		require.NoError(t, cloneRelationQuery(t, query).Create(&user))
		require.NotZero(t, user.ID)

		uid := user.ID
		for j := 1; j <= 10; j++ {
			post := epPost{
				Title:  epStrPtr(fmt.Sprintf("Title %d", i)),
				UserID: &uid,
			}
			require.NoError(t, cloneRelationQuery(t, query).Create(&post))
		}
	}

	base := cloneRelationQuery(t, query).Model(&epUser{}).
		Join("posts", "posts.user_id", "=", "users.id").
		Distinct("users.id").
		Select("users.*")

	var all []epUser
	require.NoError(t, cloneRelationQuery(t, base).Get(&all))
	assert.Len(t, all, 5)

	count, err := cloneRelationQuery(t, base).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(5), count)

	var page []epUser
	var total int64
	require.NoError(t, cloneRelationQuery(t, base).OrderBy("users.id").Paginate(1, 15, &page, &total))
	assert.Equal(t, int64(5), total)
	require.Len(t, page, 5)
	for i := 0; i < 5; i++ {
		assert.Equal(t, uint64(i+1), page[i].ID)
	}
}
