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
//     `contractsorm.Query[T].Paginate(page, limit)` draws its columns from the builder's
//     Select("id", "title") clause and returns `(rows, total, err)`.
//   - Laravel's default `paginate()` uses page 1 and perPage 15 (`Model::$perPage = 15`), expressed
//     explicitly as `Paginate(1, 15)`.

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

func eloquentPaginateSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table posts (id integer primary key autoincrement, title varchar null, user_id integer null, created_at datetime null, updated_at datetime null)`,
		`create table users (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
	)
}

func epStrPtr(s string) *string { return &s }

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentPaginate_PaginationOnTopOfColumns(t *testing.T) {
	tx := newRelationQuery(t)
	eloquentPaginateSchema(t, tx)

	for i := 1; i <= 50; i++ {
		post := epPost{Title: epStrPtr(fmt.Sprintf("Title %d", i))}
		require.NoError(t, tx.Query[epPost]().Create(&post))
	}

	page1, total, err := tx.Query[epPost]().
		Select("id", "title").
		OrderBy("id").
		Paginate(1, 15)
	require.NoError(t, err)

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

	page4, total4, err := tx.Query[epPost]().
		Select("id", "title").
		OrderBy("id").
		Paginate(4, 15)
	require.NoError(t, err)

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
	tx := newRelationQuery(t)
	eloquentPaginateSchema(t, tx)

	for i := 1; i <= 3; i++ {
		hello := epPost{Title: epStrPtr("Hello world")}
		require.NoError(t, tx.Query[epPost]().Create(&hello))
		goodbye := epPost{Title: epStrPtr("Goodbye world")}
		require.NoError(t, tx.Query[epPost]().Create(&goodbye))
	}

	base := tx.Query[epPost]().Distinct()

	all, err := base.Clone().Get()
	require.NoError(t, err)
	assert.Len(t, all, 6)

	count, err := base.Clone().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(6), count)

	page, total, err := base.Clone().Paginate(1, 15)
	require.NoError(t, err)
	assert.Equal(t, int64(6), total)
	assert.Len(t, page, 6)
}

func TestEloquentPaginate_PaginationWithDistinctAndSelect(t *testing.T) {
	// Laravel's testPaginationWithDistinctAndSelect comments:
	//   "This is the 'broken' behaviour, but this test is added to show backwards compatibility."
	// In PHP, Builder::count($columns = '*') defaults $columns to '*', ignoring select('title') when
	// distinct() has no explicit column list, whereas paginate() calls getCountForPagination(['*']) -> 6.
	//
	// In Goravel, contractsorm.Query[T].Count() takes 0 arguments, so Select("title").Count() is the
	// documented contract for specifying the counted column (pinned by TestToSql_CountFollowsTheSelection:
	// Select("name").Distinct().Count() compiles `count(distinct "name")`, yielding 2). Get() (2 rows)
	// and Paginate() (total = 6, 2 rows) match Laravel 1:1.
	tx := newRelationQuery(t)
	eloquentPaginateSchema(t, tx)

	for i := 1; i <= 3; i++ {
		hello := epPost{Title: epStrPtr("Hello world")}
		require.NoError(t, tx.Query[epPost]().Create(&hello))
		goodbye := epPost{Title: epStrPtr("Goodbye world")}
		require.NoError(t, tx.Query[epPost]().Create(&goodbye))
	}

	base := tx.Query[epPost]().Distinct().Select("title")

	all, err := base.Clone().Get()
	require.NoError(t, err)
	assert.Len(t, all, 2)

	count, err := base.Clone().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	page, total, err := base.Clone().Paginate(1, 15)
	require.NoError(t, err)
	assert.Equal(t, int64(6), total)
	assert.Len(t, page, 2)
}

func TestEloquentPaginate_PaginationWithDistinctColumnsAndSelect(t *testing.T) {
	tx := newRelationQuery(t)
	eloquentPaginateSchema(t, tx)

	for i := 1; i <= 3; i++ {
		hello := epPost{Title: epStrPtr("Hello world")}
		require.NoError(t, tx.Query[epPost]().Create(&hello))
		goodbye := epPost{Title: epStrPtr("Goodbye world")}
		require.NoError(t, tx.Query[epPost]().Create(&goodbye))
	}

	base := tx.Query[epPost]().Distinct("title").Select("title")

	all, err := base.Clone().Get()
	require.NoError(t, err)
	assert.Len(t, all, 2)

	count, err := base.Clone().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	page, total, err := base.Clone().Paginate(1, 15)
	require.NoError(t, err)
	assert.Equal(t, int64(2), total)
	assert.Len(t, page, 2)
}

func TestEloquentPaginate_PaginationWithDistinctColumnsAndSelectAndJoin(t *testing.T) {
	tx := newRelationQuery(t)
	eloquentPaginateSchema(t, tx)

	for i := 1; i <= 5; i++ {
		user := epUser{}
		require.NoError(t, tx.Query[epUser]().Create(&user))
		require.NotZero(t, user.ID)

		uid := user.ID
		for j := 1; j <= 10; j++ {
			post := epPost{
				Title:  epStrPtr(fmt.Sprintf("Title %d", i)),
				UserID: &uid,
			}
			require.NoError(t, tx.Query[epPost]().Create(&post))
		}
	}

	base := tx.Query[epUser]().
		Join("posts", "posts.user_id", "=", "users.id").
		Distinct("users.id").
		Select("users.*")

	all, err := base.Clone().Get()
	require.NoError(t, err)
	assert.Len(t, all, 5)

	count, err := base.Clone().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(5), count)

	page, total, err := base.Clone().OrderBy("users.id").Paginate(1, 15)
	require.NoError(t, err)
	assert.Equal(t, int64(5), total)
	require.Len(t, page, 5)
	for i := 0; i < 5; i++ {
		assert.Equal(t, uint64(i+1), page[i].ID)
	}
}
