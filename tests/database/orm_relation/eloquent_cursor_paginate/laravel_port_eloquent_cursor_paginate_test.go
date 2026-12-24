package eloquent_cursor_paginate

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasegorm "github.com/gradii/framework/database/gorm"
	databaseorm "github.com/gradii/framework/database/orm"
	databasequery "github.com/gradii/framework/database/query"
)

// This file ports Laravel's tests/Integration/Database/EloquentCursorPaginateTest.php (12.x) onto
// the framework ORM and DB query builder: all 13 Laravel test methods, in corpus order, named
// TestEloquentCursorPaginate_<method without the test prefix>, running against a real sqlite DB.
//
// # Mapping notes
//
//   - Cursor order: Goravel's CursorPaginate requires an explicit OrderBy (pinned by
//     TestCursorPaginateRequiresAnOrder in database/gorm/cursor_test.go and documented in
//     tests/database/orm_relation/soft_deletes_integration), whereas Eloquent's
//     ensureOrderForCursorPagination defaults to `$this->orderBy($this->model->getQualifiedKeyName(), 'asc')`.
//     Tests where Laravel omits orderBy specify that qualified primary-key order explicitly.
//   - Union cursor pagination: `contracts/database/orm.Query` does not expose `Union` / `UnionAll`
//     directly (in Laravel, `Eloquent\Builder` forwards `unionAll` via `__call` onto its base
//     `Query\Builder`, and the other two union tests in this file call `->toBase()->union(...)`
//     explicitly). Those three union cases execute on the base `contracts/database/db.Query`
//     (`db.Table(...)`) sharing the same sqlite connection.
//   - `whereExists`: forwarded onto the inner `*databasequery.Builder` via `ob.GetQuery().WhereExists(...)`
//     (following `eloquent_where`'s `GetQuery()` convention for `Query\Builder` `__call` passthru).

// --- models & schema ---------------------------------------------------------

type ecpTestPost struct {
	ID     uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Title  *string `gorm:"column:title" db:"title"`
	UserID *uint64 `gorm:"column:user_id" db:"user_id"`
	databaseorm.Timestamps
}

func (ecpTestPost) TableName() string { return "test_posts" }

type ecpTestUser struct {
	ID    uint64        `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name  *string       `gorm:"column:name" db:"name"`
	Posts []ecpTestPost `gorm:"-"`
	databaseorm.Timestamps
}

func (ecpTestUser) TableName() string { return "test_users" }

func (ecpTestUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{Related: &ecpTestPost{}, ForeignKey: "user_id", LocalKey: "id"},
	}
}

func eloquentCursorPaginateSchema(t *testing.T, query contractsorm.Query) {
	t.Helper()

	runRelationSchema(t, query,
		`create table test_posts (id integer primary key autoincrement, title varchar null, user_id integer null, created_at datetime null, updated_at datetime null)`,
		`create table test_users (id integer primary key autoincrement, name varchar null, created_at datetime null, updated_at datetime null)`,
	)
}

func encodeTestCursor(t *testing.T, column string, value any, pointsNext bool) string {
	t.Helper()

	encoded, err := databasequery.NewCursor(
		databasequery.CursorParameters{{Column: column, Value: value}},
		pointsNext,
	).Encode()
	require.NoError(t, err)
	return encoded
}

func cursorParameterNames(t *testing.T, encoded string) []string {
	t.Helper()

	decoded, err := databasequery.DecodeCursor(encoded)
	require.NoError(t, err)
	names := make([]string, len(decoded.Parameters))
	for i, param := range decoded.Parameters {
		names[i] = param.Column
	}
	return names
}

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentCursorPaginate_CursorPaginationOnTopOfColumns(t *testing.T) {
	query := newRelationQuery(t)
	eloquentCursorPaginateSchema(t, query)

	posts := make([]map[string]any, 0, 16)
	for i := 1; i <= 16; i++ {
		posts = append(posts, map[string]any{
			"title": fmt.Sprintf("Title %d", i),
		})
	}
	_, err := cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert(posts)
	require.NoError(t, err)

	var dest []ecpTestPost
	page1, err := cloneRelationQuery(t, query).Model(&ecpTestPost{}).
		Select("id", "title").
		OrderBy("test_posts.id").
		CursorPaginate(15, "", &dest)
	require.NoError(t, err)
	require.Len(t, page1.Items, 15)
	assert.Equal(t, 15, page1.PerPage)
	assert.True(t, page1.HasMorePages)
	require.NotNil(t, page1.NextCursor)
	assert.Nil(t, page1.PreviousCursor)
	for i := 0; i < 15; i++ {
		assert.Equal(t, int64(i+1), page1.Items[i]["id"])
		assert.Equal(t, fmt.Sprintf("Title %d", i+1), page1.Items[i]["title"])
		_, hasCreatedAt := page1.Items[i]["created_at"]
		assert.False(t, hasCreatedAt, "Select(id, title) must not project created_at")
	}

	// Traverse forward to page 2 and verify the 16th row.
	dest = nil
	page2, err := cloneRelationQuery(t, query).Model(&ecpTestPost{}).
		Select("id", "title").
		OrderBy("test_posts.id").
		CursorPaginate(15, *page1.NextCursor, &dest)
	require.NoError(t, err)
	require.Len(t, page2.Items, 1)
	assert.Equal(t, int64(16), page2.Items[0]["id"])
	assert.Equal(t, "Title 16", page2.Items[0]["title"])
	assert.False(t, page2.HasMorePages)
	assert.Nil(t, page2.NextCursor)
	require.NotNil(t, page2.PreviousCursor)

	// Traverse backward to page 1 via PreviousCursor.
	dest = nil
	backToPage1, err := cloneRelationQuery(t, query).Model(&ecpTestPost{}).
		Select("id", "title").
		OrderBy("test_posts.id").
		CursorPaginate(15, *page2.PreviousCursor, &dest)
	require.NoError(t, err)
	require.Len(t, backToPage1.Items, 15)
	assert.Equal(t, "Title 1", backToPage1.Items[0]["title"])
	assert.Equal(t, "Title 15", backToPage1.Items[14]["title"])
	assert.True(t, backToPage1.HasMorePages)
	assert.Nil(t, backToPage1.PreviousCursor)
}

func TestEloquentCursorPaginate_PaginationWithUnion(t *testing.T) {
	query, db := newRelationQueryAndDB(t)
	eloquentCursorPaginateSchema(t, query)

	_, err := cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert([]map[string]any{
		{"title": "Hello world", "user_id": 1},
		{"title": "Goodbye world", "user_id": 2},
		{"title": "Howdy", "user_id": 3},
		{"title": "4th", "user_id": 4},
	})
	require.NoError(t, err)

	newUnionQuery := func(perPage int, cursor string) ([]map[string]any, bool, *string, *string) {
		table1 := db.Table("test_posts").WhereIn("user_id", []int{1, 2})
		table2 := db.Table("test_posts").WhereIn("user_id", []int{3, 4})
		var rows []map[string]any
		page, err := table1.UnionAll(table2).OrderBy("user_id", "desc").CursorPaginate(perPage, cursor, &rows)
		require.NoError(t, err)
		return page.Items, page.HasMorePages, page.NextCursor, page.PreviousCursor
	}

	items1, hasMore1, next1, prev1 := newUnionQuery(1, "")
	require.Len(t, items1, 1)
	assert.Equal(t, int64(4), items1[0]["user_id"])
	assert.Equal(t, "4th", items1[0]["title"])
	assert.True(t, hasMore1)
	assert.Nil(t, prev1)
	require.NotNil(t, next1)
	assert.Equal(t, []string{"user_id"}, cursorParameterNames(t, *next1))

	// Walk the remaining 3 union pages in descending user_id order.
	items2, hasMore2, next2, prev2 := newUnionQuery(1, *next1)
	require.Len(t, items2, 1)
	assert.Equal(t, int64(3), items2[0]["user_id"])
	assert.Equal(t, "Howdy", items2[0]["title"])
	assert.True(t, hasMore2)
	require.NotNil(t, prev2)
	require.NotNil(t, next2)

	items3, hasMore3, next3, _ := newUnionQuery(1, *next2)
	require.Len(t, items3, 1)
	assert.Equal(t, int64(2), items3[0]["user_id"])
	assert.Equal(t, "Goodbye world", items3[0]["title"])
	assert.True(t, hasMore3)
	require.NotNil(t, next3)

	items4, hasMore4, next4, prev4 := newUnionQuery(1, *next3)
	require.Len(t, items4, 1)
	assert.Equal(t, int64(1), items4[0]["user_id"])
	assert.Equal(t, "Hello world", items4[0]["title"])
	assert.False(t, hasMore4)
	assert.Nil(t, next4)
	require.NotNil(t, prev4)

	// Walk one page backward from user_id=1 -> user_id=2.
	backItems, backHasMore, _, _ := newUnionQuery(1, *prev4)
	require.Len(t, backItems, 1)
	assert.Equal(t, int64(2), backItems[0]["user_id"])
	assert.True(t, backHasMore)
}

func TestEloquentCursorPaginate_PaginationWithDistinct(t *testing.T) {
	query := newRelationQuery(t)
	eloquentCursorPaginateSchema(t, query)

	var posts []map[string]any
	for i := 1; i <= 3; i++ {
		posts = append(posts,
			map[string]any{"title": "Hello world"},
			map[string]any{"title": "Goodbye world"},
		)
	}
	_, err := cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert(posts)
	require.NoError(t, err)

	base := cloneRelationQuery(t, query).Model(&ecpTestPost{}).Distinct()

	var all []ecpTestPost
	require.NoError(t, cloneRelationQuery(t, base).Get(&all))
	assert.Len(t, all, 6)

	count, err := cloneRelationQuery(t, base).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(6), count)

	var dest []ecpTestPost
	page, err := cloneRelationQuery(t, base).OrderBy("test_posts.id").CursorPaginate(15, "", &dest)
	require.NoError(t, err)
	assert.Len(t, page.Items, 6)
	assert.False(t, page.HasMorePages)
	assert.Nil(t, page.NextCursor)
	assert.Nil(t, page.PreviousCursor)
}

func TestEloquentCursorPaginate_PaginationWithWhereClause(t *testing.T) {
	query := newRelationQuery(t)
	eloquentCursorPaginateSchema(t, query)

	var posts []map[string]any
	for i := 1; i <= 3; i++ {
		posts = append(posts,
			map[string]any{"title": "Hello world", "user_id": nil},
			map[string]any{"title": "Goodbye world", "user_id": 2},
		)
	}
	_, err := cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert(posts)
	require.NoError(t, err)

	base := cloneRelationQuery(t, query).Model(&ecpTestPost{}).WhereNull("user_id")

	var all []ecpTestPost
	require.NoError(t, cloneRelationQuery(t, base).Get(&all))
	assert.Len(t, all, 3)

	count, err := cloneRelationQuery(t, base).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(3), count)

	var dest []ecpTestPost
	page, err := cloneRelationQuery(t, base).OrderBy("test_posts.id").CursorPaginate(15, "", &dest)
	require.NoError(t, err)
	require.Len(t, page.Items, 3)
	assert.Equal(t, int64(1), page.Items[0]["id"])
	assert.Equal(t, int64(3), page.Items[1]["id"])
	assert.Equal(t, int64(5), page.Items[2]["id"])
	assert.False(t, page.HasMorePages)

	// Multi-page traversal with perPage=2 over the filtered set (ids 1, 3 -> id 5).
	page1, err := cloneRelationQuery(t, base).OrderBy("test_posts.id").CursorPaginate(2, "", &dest)
	require.NoError(t, err)
	require.Len(t, page1.Items, 2)
	assert.True(t, page1.HasMorePages)
	require.NotNil(t, page1.NextCursor)

	page2, err := cloneRelationQuery(t, base).OrderBy("test_posts.id").CursorPaginate(2, *page1.NextCursor, &dest)
	require.NoError(t, err)
	require.Len(t, page2.Items, 1)
	assert.Equal(t, int64(5), page2.Items[0]["id"])
	assert.False(t, page2.HasMorePages)
}

func TestEloquentCursorPaginate_PaginationWithHasClause(t *testing.T) {
	query := newRelationQuery(t)
	eloquentCursorPaginateSchema(t, query)

	_, err := cloneRelationQuery(t, query).Model(&ecpTestUser{}).FillAndInsert([]map[string]any{{}, {}, {}})
	require.NoError(t, err)

	var posts []map[string]any
	for i := 1; i <= 3; i++ {
		posts = append(posts,
			map[string]any{"title": "Hello world", "user_id": nil},
			map[string]any{"title": "Goodbye world", "user_id": 2},
			map[string]any{"title": "Howdy", "user_id": 3},
		)
	}
	_, err = cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert(posts)
	require.NoError(t, err)

	base := cloneRelationQuery(t, query).Model(&ecpTestUser{}).Has("Posts")

	var all []ecpTestUser
	require.NoError(t, cloneRelationQuery(t, base).Get(&all))
	assert.Len(t, all, 2)

	count, err := cloneRelationQuery(t, base).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	var dest []ecpTestUser
	page, err := cloneRelationQuery(t, base).OrderBy("test_users.id").CursorPaginate(15, "", &dest)
	require.NoError(t, err)
	require.Len(t, page.Items, 2)
	assert.Equal(t, int64(2), page.Items[0]["id"])
	assert.Equal(t, int64(3), page.Items[1]["id"])
	assert.False(t, page.HasMorePages)

	// Multi-page traversal with perPage=1 (user 2 -> user 3).
	p1, err := cloneRelationQuery(t, base).OrderBy("test_users.id").CursorPaginate(1, "", &dest)
	require.NoError(t, err)
	require.Len(t, p1.Items, 1)
	assert.Equal(t, int64(2), p1.Items[0]["id"])
	assert.True(t, p1.HasMorePages)
	require.NotNil(t, p1.NextCursor)

	p2, err := cloneRelationQuery(t, base).OrderBy("test_users.id").CursorPaginate(1, *p1.NextCursor, &dest)
	require.NoError(t, err)
	require.Len(t, p2.Items, 1)
	assert.Equal(t, int64(3), p2.Items[0]["id"])
	assert.False(t, p2.HasMorePages)
}

func TestEloquentCursorPaginate_PaginationWithWhereHasClause(t *testing.T) {
	query := newRelationQuery(t)
	eloquentCursorPaginateSchema(t, query)

	_, err := cloneRelationQuery(t, query).Model(&ecpTestUser{}).FillAndInsert([]map[string]any{{}, {}, {}})
	require.NoError(t, err)

	var posts []map[string]any
	for i := 1; i <= 3; i++ {
		posts = append(posts,
			map[string]any{"title": "Hello world", "user_id": nil},
			map[string]any{"title": "Goodbye world", "user_id": 2},
			map[string]any{"title": "Howdy", "user_id": 3},
		)
	}
	_, err = cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert(posts)
	require.NoError(t, err)

	base := cloneRelationQuery(t, query).Model(&ecpTestUser{}).WhereHas("Posts", func(q contractsorm.Query) contractsorm.Query {
		return q.Where("title", "Howdy")
	})

	var all []ecpTestUser
	require.NoError(t, cloneRelationQuery(t, base).Get(&all))
	assert.Len(t, all, 1)

	count, err := cloneRelationQuery(t, base).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)

	var dest []ecpTestUser
	page, err := cloneRelationQuery(t, base).OrderBy("test_users.id").CursorPaginate(15, "", &dest)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, int64(3), page.Items[0]["id"])
	assert.False(t, page.HasMorePages)
	assert.Nil(t, page.NextCursor)
	assert.Nil(t, page.PreviousCursor)
}

func TestEloquentCursorPaginate_PaginationWithWhereExistsClause(t *testing.T) {
	query := newRelationQuery(t)
	eloquentCursorPaginateSchema(t, query)

	_, err := cloneRelationQuery(t, query).Model(&ecpTestUser{}).FillAndInsert([]map[string]any{{}, {}, {}})
	require.NoError(t, err)

	var posts []map[string]any
	for i := 1; i <= 3; i++ {
		posts = append(posts,
			map[string]any{"title": "Hello world", "user_id": nil},
			map[string]any{"title": "Goodbye world", "user_id": 2},
			map[string]any{"title": "Howdy", "user_id": 3},
		)
	}
	_, err = cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert(posts)
	require.NoError(t, err)

	base := cloneRelationQuery(t, query).Model(&ecpTestUser{})
	ob := base.(*databasegorm.OrmBuilder)
	ob.GetQuery().WhereExists(func(sub *databasequery.Builder) *databasequery.Builder {
		return sub.Select(databasequery.Raw("1")).
			From("test_posts", "").
			WhereColumn("test_posts.user_id", "=", "test_users.id", "and")
	}, "and", false)

	var all []ecpTestUser
	require.NoError(t, cloneRelationQuery(t, base).Get(&all))
	assert.Len(t, all, 2)

	count, err := cloneRelationQuery(t, base).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	var dest []ecpTestUser
	page, err := cloneRelationQuery(t, base).OrderBy("test_users.id").CursorPaginate(15, "", &dest)
	require.NoError(t, err)
	require.Len(t, page.Items, 2)
	assert.Equal(t, int64(2), page.Items[0]["id"])
	assert.Equal(t, int64(3), page.Items[1]["id"])
	assert.False(t, page.HasMorePages)
}

func TestEloquentCursorPaginate_PaginationWithMultipleWhereClauses(t *testing.T) {
	query := newRelationQuery(t)
	eloquentCursorPaginateSchema(t, query)

	_, err := cloneRelationQuery(t, query).Model(&ecpTestUser{}).FillAndInsert([]map[string]any{{}, {}, {}, {}})
	require.NoError(t, err)

	var posts []map[string]any
	for i := 1; i <= 4; i++ {
		posts = append(posts,
			map[string]any{"title": "Hello world", "user_id": nil},
			map[string]any{"title": "Goodbye world", "user_id": 2},
			map[string]any{"title": "Howdy", "user_id": 3},
			map[string]any{"title": "Howdy", "user_id": 4},
		)
	}
	_, err = cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert(posts)
	require.NoError(t, err)

	base := cloneRelationQuery(t, query).Model(&ecpTestUser{})
	ob := base.(*databasegorm.OrmBuilder)
	ob.GetQuery().WhereExists(func(sub *databasequery.Builder) *databasequery.Builder {
		return sub.Select(databasequery.Raw("1")).
			From("test_posts", "").
			WhereColumn("test_posts.user_id", "=", "test_users.id", "and")
	}, "and", false)
	base = base.WhereHas("Posts", func(q contractsorm.Query) contractsorm.Query {
		return q.Where("title", "Howdy")
	}).Where("id", "<", 5).OrderBy("id")

	clonedQuery := cloneRelationQuery(t, base)
	anotherQuery := cloneRelationQuery(t, base)

	var all []ecpTestUser
	require.NoError(t, cloneRelationQuery(t, base).Get(&all))
	assert.Len(t, all, 2)

	count, err := cloneRelationQuery(t, base).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	var dest []ecpTestUser
	fullPage, err := base.CursorPaginate(15, "", &dest)
	require.NoError(t, err)
	require.Len(t, fullPage.Items, 2)
	assert.Equal(t, int64(3), fullPage.Items[0]["id"])
	assert.Equal(t, int64(4), fullPage.Items[1]["id"])
	assert.False(t, fullPage.HasMorePages)

	dest = nil
	singlePage, err := clonedQuery.CursorPaginate(1, "", &dest)
	require.NoError(t, err)
	require.Len(t, singlePage.Items, 1)
	assert.Equal(t, int64(3), singlePage.Items[0]["id"])
	assert.True(t, singlePage.HasMorePages)
	require.NotNil(t, singlePage.NextCursor)

	dest = nil
	cursorFromID3 := encodeTestCursor(t, "id", 3, true)
	after3Page, err := anotherQuery.CursorPaginate(5, cursorFromID3, &dest)
	require.NoError(t, err)
	require.Len(t, after3Page.Items, 1)
	assert.Equal(t, int64(4), after3Page.Items[0]["id"])
	assert.False(t, after3Page.HasMorePages)
	assert.Nil(t, after3Page.NextCursor)
	require.NotNil(t, after3Page.PreviousCursor)
}

func TestEloquentCursorPaginate_PaginationWithMultipleUnionAndMultipleWhereClauses(t *testing.T) {
	query, db := newRelationQueryAndDB(t)
	eloquentCursorPaginateSchema(t, query)

	_, err := cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert([]map[string]any{
		{"title": "Post A", "user_id": 100},
		{"title": "Post B", "user_id": 101},
	})
	require.NoError(t, err)

	table1 := db.Table("test_posts").Select("id", "title", "user_id").Where("user_id", 100)
	table2 := db.Table("test_posts").Select("id", "title", "user_id").Where("user_id", 101)
	table3 := db.Table("test_posts").Select("id", "title", "user_id").Where("user_id", 101)

	cursor := encodeTestCursor(t, "id", 1, true)

	var rows []map[string]any
	result, err := table1.Clone().
		Union(table2.Clone()).
		Union(table3.Clone()).
		OrderBy("id", "asc").
		CursorPaginate(1, cursor, &rows)
	require.NoError(t, err)

	require.NotNil(t, result.PreviousCursor)
	assert.Equal(t, []string{"id"}, cursorParameterNames(t, *result.PreviousCursor))

	var postB ecpTestPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&ecpTestPost{}).
		Select("id", "title", "user_id").
		Where("user_id", 101).
		Where("id", ">", 1).
		First(&postB))
	require.NotNil(t, postB.Title)
	assert.Equal(t, "Post B", *postB.Title, "Expect `Post B` is the result of the second query")

	require.Len(t, result.Items, 1, "Expect cursor paginated query should have 1 result")
	assert.Equal(t, "Post B", result.Items[0]["title"], "Expect the paginated query would return `Post B`")
	assert.False(t, result.HasMorePages)
	assert.Nil(t, result.NextCursor)
}

func TestEloquentCursorPaginate_PaginationWithMultipleAliases(t *testing.T) {
	query, db := newRelationQueryAndDB(t)
	eloquentCursorPaginateSchema(t, query)

	_, err := cloneRelationQuery(t, query).Model(&ecpTestUser{}).FillAndInsert([]map[string]any{
		{"name": "A (user)"},
		{"name": "C (user)"},
	})
	require.NoError(t, err)

	_, err = cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert([]map[string]any{
		{"title": "B (post)"},
		{"title": "D (post)"},
	})
	require.NoError(t, err)

	buildAliasUnion := func() func(cursor string) ([]map[string]any, bool, *string, *string) {
		return func(cursor string) ([]map[string]any, bool, *string, *string) {
			table1 := db.Table("test_posts").Select("title as alias")
			table2 := db.Table("test_users").Select("name as alias")
			var rows []map[string]any
			res, err := table1.Union(table2).OrderBy("alias", "asc").CursorPaginate(1, cursor, &rows)
			require.NoError(t, err)
			return res.Items, res.HasMorePages, res.NextCursor, res.PreviousCursor
		}
	}()

	cursor := encodeTestCursor(t, "alias", "A (user)", true)
	items, hasMore, next, prev := buildAliasUnion(cursor)

	require.NotNil(t, next)
	assert.Equal(t, []string{"alias"}, cursorParameterNames(t, *next))
	require.NotNil(t, prev)
	assert.Equal(t, []string{"alias"}, cursorParameterNames(t, *prev))
	assert.True(t, hasMore)
	require.Len(t, items, 1, "Expect cursor paginated query should have 1 result")
	assert.Equal(t, "B (post)", items[0]["alias"], "Expect the paginated query would return `B (post)`")

	// Continue traversing C (user) -> D (post).
	itemsC, hasMoreC, nextC, _ := buildAliasUnion(*next)
	require.Len(t, itemsC, 1)
	assert.Equal(t, "C (user)", itemsC[0]["alias"])
	assert.True(t, hasMoreC)
	require.NotNil(t, nextC)

	itemsD, hasMoreD, nextD, prevD := buildAliasUnion(*nextC)
	require.Len(t, itemsD, 1)
	assert.Equal(t, "D (post)", itemsD[0]["alias"])
	assert.False(t, hasMoreD)
	assert.Nil(t, nextD)
	require.NotNil(t, prevD)
}

func TestEloquentCursorPaginate_PaginationWithAliasedOrderBy(t *testing.T) {
	query := newRelationQuery(t)
	eloquentCursorPaginateSchema(t, query)

	_, err := cloneRelationQuery(t, query).Model(&ecpTestUser{}).FillAndInsert([]map[string]any{
		{}, {}, {}, {}, {}, {},
	})
	require.NoError(t, err)

	base := cloneRelationQuery(t, query).Model(&ecpTestUser{}).Select("id as user_id").OrderBy("user_id")
	clonedQuery := cloneRelationQuery(t, base)
	anotherQuery := cloneRelationQuery(t, base)

	var all []map[string]any
	require.NoError(t, cloneRelationQuery(t, base).Get(&all))
	assert.Len(t, all, 6)

	count, err := cloneRelationQuery(t, base).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(6), count)

	var dest []map[string]any
	fullPage, err := base.CursorPaginate(15, "", &dest)
	require.NoError(t, err)
	assert.Len(t, fullPage.Items, 6)
	assert.False(t, fullPage.HasMorePages)

	dest = nil
	firstThree, err := clonedQuery.CursorPaginate(3, "", &dest)
	require.NoError(t, err)
	require.Len(t, firstThree.Items, 3)
	assert.Equal(t, int64(1), firstThree.Items[0]["user_id"])
	assert.Equal(t, int64(2), firstThree.Items[1]["user_id"])
	assert.Equal(t, int64(3), firstThree.Items[2]["user_id"])
	assert.True(t, firstThree.HasMorePages)
	require.NotNil(t, firstThree.NextCursor)

	dest = nil
	cursorFromUserID2 := encodeTestCursor(t, "user_id", 2, true)
	after2, err := anotherQuery.CursorPaginate(10, cursorFromUserID2, &dest)
	require.NoError(t, err)
	require.Len(t, after2.Items, 4)
	assert.Equal(t, int64(3), after2.Items[0]["user_id"])
	assert.Equal(t, int64(4), after2.Items[1]["user_id"])
	assert.Equal(t, int64(5), after2.Items[2]["user_id"])
	assert.Equal(t, int64(6), after2.Items[3]["user_id"])
	assert.False(t, after2.HasMorePages)
	assert.Nil(t, after2.NextCursor)
	require.NotNil(t, after2.PreviousCursor)

	// Walk back via PreviousCursor -> user_id 1, 2.
	dest = nil
	before3, err := cloneRelationQuery(t, query).Model(&ecpTestUser{}).
		Select("id as user_id").
		OrderBy("user_id").
		CursorPaginate(10, *after2.PreviousCursor, &dest)
	require.NoError(t, err)
	require.Len(t, before3.Items, 2)
	assert.Equal(t, int64(1), before3.Items[0]["user_id"])
	assert.Equal(t, int64(2), before3.Items[1]["user_id"])
}

func TestEloquentCursorPaginate_PaginationWithDistinctColumnsAndSelect(t *testing.T) {
	query := newRelationQuery(t)
	eloquentCursorPaginateSchema(t, query)

	var posts []map[string]any
	for i := 1; i <= 3; i++ {
		posts = append(posts,
			map[string]any{"title": "Hello world"},
			map[string]any{"title": "Goodbye world"},
		)
	}
	_, err := cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert(posts)
	require.NoError(t, err)

	base := cloneRelationQuery(t, query).Model(&ecpTestPost{}).
		OrderBy("title").
		Distinct("title").
		Select("title")

	var all []ecpTestPost
	require.NoError(t, cloneRelationQuery(t, base).Get(&all))
	assert.Len(t, all, 2)

	count, err := cloneRelationQuery(t, base).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	var dest []ecpTestPost
	page, err := cloneRelationQuery(t, base).CursorPaginate(15, "", &dest)
	require.NoError(t, err)
	require.Len(t, page.Items, 2)
	assert.Equal(t, "Goodbye world", page.Items[0]["title"])
	assert.Equal(t, "Hello world", page.Items[1]["title"])
	assert.False(t, page.HasMorePages)

	// Multi-page traversal with perPage=1 across distinct titles.
	p1, err := cloneRelationQuery(t, base).CursorPaginate(1, "", &dest)
	require.NoError(t, err)
	require.Len(t, p1.Items, 1)
	assert.Equal(t, "Goodbye world", p1.Items[0]["title"])
	assert.True(t, p1.HasMorePages)
	require.NotNil(t, p1.NextCursor)

	p2, err := cloneRelationQuery(t, base).CursorPaginate(1, *p1.NextCursor, &dest)
	require.NoError(t, err)
	require.Len(t, p2.Items, 1)
	assert.Equal(t, "Hello world", p2.Items[0]["title"])
	assert.False(t, p2.HasMorePages)
}

func TestEloquentCursorPaginate_PaginationWithDistinctColumnsAndSelectAndJoin(t *testing.T) {
	query := newRelationQuery(t)
	eloquentCursorPaginateSchema(t, query)

	_, err := cloneRelationQuery(t, query).Model(&ecpTestUser{}).FillAndInsert([]map[string]any{
		{}, {}, {}, {}, {},
	})
	require.NoError(t, err)

	var users []ecpTestUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ecpTestUser{}).OrderBy("id").Get(&users))
	require.Len(t, users, 5)

	var posts []map[string]any
	for i := 1; i <= 5; i++ {
		user := users[i-1]
		for j := 1; j <= 10; j++ {
			posts = append(posts, map[string]any{
				"title":   fmt.Sprintf("Title %d", i),
				"user_id": user.ID,
			})
		}
	}
	_, err = cloneRelationQuery(t, query).Model(&ecpTestPost{}).FillAndInsert(posts)
	require.NoError(t, err)

	base := cloneRelationQuery(t, query).Model(&ecpTestUser{}).
		Join("test_posts", "test_posts.user_id", "=", "test_users.id").
		Distinct("test_users.id").
		Select("test_users.*")

	var all []ecpTestUser
	require.NoError(t, cloneRelationQuery(t, base).Get(&all))
	assert.Len(t, all, 5)

	count, err := cloneRelationQuery(t, base).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(5), count)

	var dest []ecpTestUser
	page, err := cloneRelationQuery(t, base).OrderBy("test_users.id").CursorPaginate(15, "", &dest)
	require.NoError(t, err)
	require.Len(t, page.Items, 5)
	for i := 0; i < 5; i++ {
		assert.Equal(t, int64(i+1), page.Items[i]["id"])
	}
	assert.False(t, page.HasMorePages)

	// Multi-page cursor traversal (2 -> 2 -> 1) over the joined distinct query.
	p1, err := cloneRelationQuery(t, base).OrderBy("test_users.id").CursorPaginate(2, "", &dest)
	require.NoError(t, err)
	require.Len(t, p1.Items, 2)
	assert.Equal(t, int64(1), p1.Items[0]["id"])
	assert.Equal(t, int64(2), p1.Items[1]["id"])
	assert.True(t, p1.HasMorePages)
	require.NotNil(t, p1.NextCursor)

	p2, err := cloneRelationQuery(t, base).OrderBy("test_users.id").CursorPaginate(2, *p1.NextCursor, &dest)
	require.NoError(t, err)
	require.Len(t, p2.Items, 2)
	assert.Equal(t, int64(3), p2.Items[0]["id"])
	assert.Equal(t, int64(4), p2.Items[1]["id"])
	assert.True(t, p2.HasMorePages)
	require.NotNil(t, p2.NextCursor)

	p3, err := cloneRelationQuery(t, base).OrderBy("test_users.id").CursorPaginate(2, *p2.NextCursor, &dest)
	require.NoError(t, err)
	require.Len(t, p3.Items, 1)
	assert.Equal(t, int64(5), p3.Items[0]["id"])
	assert.False(t, p3.HasMorePages)
}
