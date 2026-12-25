package gorm

import (
	"database/sql/driver"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasegorm "github.com/gradii/framework/database/gorm"
	databaseorm "github.com/gradii/framework/database/orm"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/mysql"
	"github.com/gradii/postgres"
	"github.com/gradii/sqlite"
	"github.com/gradii/sqlserver"
)

type dpDialectSpec struct {
	key     string
	driver  string
	dialect func() contractsdriver.Dialect
}

func dpAllDialects() []dpDialectSpec {
	return []dpDialectSpec{
		{key: "mysql", driver: mysql.Name, dialect: func() contractsdriver.Dialect { return mysql.NewDialect() }},
		{key: "postgres", driver: postgres.Name, dialect: func() contractsdriver.Dialect { return postgres.NewDialect() }},
		{key: "sqlite", driver: sqlite.Name, dialect: func() contractsdriver.Dialect { return sqlite.NewDialect() }},
		{key: "sqlserver", driver: sqlserver.Name, dialect: func() contractsdriver.Dialect { return sqlserver.NewDialect() }},
	}
}

func dpStatements(rec *dialectRecorder) []recordedStatement {
	rec.mu.Lock()
	defer rec.mu.Unlock()

	out := make([]recordedStatement, len(rec.stmts))
	copy(out, rec.stmts)
	return out
}

func dpEncodeCursor(t *testing.T, params querybuilder.CursorParameters, pointsNext bool) string {
	t.Helper()

	encoded, err := querybuilder.NewCursor(params, pointsNext).Encode()
	require.NoError(t, err)
	return encoded
}

// --- distinct dp* test models (isolated from sibling test files in package gorm) ---

type dpPost struct {
	databaseorm.Model
	databaseorm.SoftDeletes
	UserID   uint   `gorm:"column:user_id"`
	Category string `gorm:"column:category"`
	Title    string `gorm:"column:title"`
	Path     string `gorm:"column:path"`
	Views    int    `gorm:"column:views"`
	Data     string `gorm:"column:data"`
}

func (dpPost) TableName() string { return "dp_posts" }

type dpAuthor struct {
	ID      uint   `gorm:"primaryKey;column:id"`
	Name    string `gorm:"column:name"`
	Country string `gorm:"column:country"`
	Score   int    `gorm:"column:score"`
	Path    string `gorm:"column:path"`
	Data    string `gorm:"column:data"`
}

func (dpAuthor) TableName() string { return "dp_authors" }

type dpComment struct {
	ID       uint   `gorm:"primaryKey;column:id"`
	PostID   uint   `gorm:"column:post_id"`
	AuthorID uint   `gorm:"column:author_id"`
	Status   string `gorm:"column:status"`
	Likes    int    `gorm:"column:likes"`
}

func (dpComment) TableName() string { return "dp_comments" }

// TestDialectPagination_PaginateAcrossFourDialects verifies the 2 exact SQL statements Paginate
// runs (COUNT(*) + page SELECT) across MySQL, Postgres, SQLite, and SQL Server:
//   - COUNT(*) strips ORDER BY (preventing T-SQL syntax errors on SQL Server) and wraps
//     GroupBy/Having queries in aggregate_table.
//   - Page SELECT emits `limit 5 offset 5` on MySQL/Postgres/SQLite and
//     `order by [id] asc offset 5 rows fetch next 5 rows only` on SQL Server.
func TestDialectPagination_PaginateAcrossFourDialects(t *testing.T) {
	t.Run("plain_ordered_paginate_strips_order_by_in_count_and_fetches_offset_page", func(t *testing.T) {
		type wantPair struct {
			countSql string
			pageSql  string
		}

		wants := map[string]wantPair{
			"mysql": {
				countSql: "select count(*) as aggregate from `dp_posts` where `views` >= ? and `dp_posts`.`deleted_at` is null",
				pageSql:  "select * from `dp_posts` where `views` >= ? and `dp_posts`.`deleted_at` is null order by `id` asc limit 5 offset 5",
			},
			"postgres": {
				countSql: `select count(*) as aggregate from "dp_posts" where "views" >= $1 and "dp_posts"."deleted_at" is null`,
				pageSql:  `select * from "dp_posts" where "views" >= $1 and "dp_posts"."deleted_at" is null order by "id" asc limit 5 offset 5`,
			},
			"sqlite": {
				countSql: `select count(*) as aggregate from "dp_posts" where "views" >= ? and "dp_posts"."deleted_at" is null`,
				pageSql:  `select * from "dp_posts" where "views" >= ? and "dp_posts"."deleted_at" is null order by "id" asc limit 5 offset 5`,
			},
			"sqlserver": {
				countSql: "select count(*) as aggregate from [dp_posts] where [views] >= @p1 and [dp_posts].[deleted_at] is null",
				pageSql:  "select * from [dp_posts] where [views] >= @p1 and [dp_posts].[deleted_at] is null order by [id] asc offset 5 rows fetch next 5 rows only",
			},
		}

		for _, spec := range dpAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				w := wants[spec.key]
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dpPost{})
				rec.returnRows("select count(*)", []string{"aggregate"}, []driver.Value{int64(10)})
				rec.returnRows("order by", []string{"id", "title", "views"},
					[]driver.Value{int64(6), "Sixth", int64(120)},
					[]driver.Value{int64(7), "Seventh", int64(150)},
				)

				var posts []dpPost
				var total int64
				err := q.Where("views", ">=", 100).OrderBy("id", "asc").Paginate(2, 5, &posts, &total)
				require.NoError(t, err)
				assert.Equal(t, int64(10), total)
				require.Len(t, posts, 2)
				assert.Equal(t, uint(6), posts[0].ID)
				assert.Equal(t, uint(7), posts[1].ID)

				stmts := dpStatements(rec)
				require.Len(t, stmts, 2)

				// Statement 0: COUNT(*) with ORDER BY stripped.
				assert.Equal(t, w.countSql, stmts[0].sql)
				assert.NotContains(t, stmts[0].sql, "order by")
				assert.Equal(t, []driver.Value{int64(100)}, stmts[0].args)

				// Statement 1: Page SELECT with dialect offset/limit.
				assert.Equal(t, w.pageSql, stmts[1].sql)
				assert.Equal(t, []driver.Value{int64(100)}, stmts[1].args)
			})
		}
	})

	t.Run("grouped_having_paginate_wraps_count_in_aggregate_table", func(t *testing.T) {
		type wantPair struct {
			countSql string
			pageSql  string
		}

		wants := map[string]wantPair{
			"mysql": {
				countSql: "select count(*) as aggregate from (select `category`, count(*) as total from `dp_posts` where `views` >= ? and `dp_posts`.`deleted_at` is null group by `category` having count(*) > ?) as `aggregate_table`",
				pageSql:  "select `category`, count(*) as total from `dp_posts` where `views` >= ? and `dp_posts`.`deleted_at` is null group by `category` having count(*) > ? order by `category` asc limit 5 offset 5",
			},
			"postgres": {
				countSql: `select count(*) as aggregate from (select "category", count(*) as total from "dp_posts" where "views" >= $1 and "dp_posts"."deleted_at" is null group by "category" having count(*) > $2) as "aggregate_table"`,
				pageSql:  `select "category", count(*) as total from "dp_posts" where "views" >= $1 and "dp_posts"."deleted_at" is null group by "category" having count(*) > $2 order by "category" asc limit 5 offset 5`,
			},
			"sqlite": {
				countSql: `select count(*) as aggregate from (select "category", count(*) as total from "dp_posts" where "views" >= ? and "dp_posts"."deleted_at" is null group by "category" having count(*) > ?) as "aggregate_table"`,
				pageSql:  `select "category", count(*) as total from "dp_posts" where "views" >= ? and "dp_posts"."deleted_at" is null group by "category" having count(*) > ? order by "category" asc limit 5 offset 5`,
			},
			"sqlserver": {
				countSql: "select count(*) as aggregate from (select [category], count(*) as total from [dp_posts] where [views] >= @p1 and [dp_posts].[deleted_at] is null group by [category] having count(*) > @p2) as [aggregate_table]",
				pageSql:  "select [category], count(*) as total from [dp_posts] where [views] >= @p1 and [dp_posts].[deleted_at] is null group by [category] having count(*) > @p2 order by [category] asc offset 5 rows fetch next 5 rows only",
			},
		}

		for _, spec := range dpAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				w := wants[spec.key]
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dpPost{})
				rec.returnRows("aggregate_table", []string{"aggregate"}, []driver.Value{int64(10)})

				var rows []dpPost
				var total int64
				err := q.
					Select("category").
					SelectRaw("count(*) as total").
					Where("views", ">=", 50).
					GroupBy("category").
					Having("count(*) > ?", 2).
					OrderBy("category", "asc").
					Paginate(2, 5, &rows, &total)
				require.NoError(t, err)
				assert.Equal(t, int64(10), total)

				stmts := dpStatements(rec)
				require.Len(t, stmts, 2)
				assert.Equal(t, w.countSql, stmts[0].sql)
				assert.NotContains(t, stmts[0].sql, "order by")
				assert.Equal(t, []driver.Value{int64(50), int64(2)}, stmts[0].args)

				assert.Equal(t, w.pageSql, stmts[1].sql)
				assert.Equal(t, []driver.Value{int64(50), int64(2)}, stmts[1].args)
			})
		}
	})

	t.Run("zero_count_short_circuits_page_select", func(t *testing.T) {
		for _, spec := range dpAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dpPost{})
				rec.returnRows("select count(*)", []string{"aggregate"}, []driver.Value{int64(0)})

				posts := []dpPost{{Title: "stale"}}
				var total int64
				err := q.OrderBy("id", "asc").Paginate(1, 5, &posts, &total)
				require.NoError(t, err)
				assert.Zero(t, total)
				assert.Empty(t, posts)
				assert.Len(t, dpStatements(rec), 1, "page query must not run when count is 0")
			})
		}
	})
}

// TestDialectPagination_SimpleAndCursorPaginate verifies SimplePaginate (limit + 1 probe with 0
// count query) and CursorPaginate (forward & backward single-column and multi-column keyset
// predicates with exact $1..$N and @p1..@pN numbering) across all 4 dialects.
func TestDialectPagination_SimpleAndCursorPaginate(t *testing.T) {
	t.Run("simple_paginate_fetches_limit_plus_one_without_count", func(t *testing.T) {
		wantsPage1 := map[string]string{
			"mysql":     "select * from `dp_authors` where `country` = ? order by `id` asc limit 6 offset 0",
			"postgres":  `select * from "dp_authors" where "country" = $1 order by "id" asc limit 6 offset 0`,
			"sqlite":    `select * from "dp_authors" where "country" = ? order by "id" asc limit 6 offset 0`,
			"sqlserver": "select top 6 * from [dp_authors] where [country] = @p1 order by [id] asc",
		}
		wantsPage2 := map[string]string{
			"mysql":     "select * from `dp_authors` where `country` = ? order by `id` asc limit 6 offset 5",
			"postgres":  `select * from "dp_authors" where "country" = $1 order by "id" asc limit 6 offset 5`,
			"sqlite":    `select * from "dp_authors" where "country" = ? order by "id" asc limit 6 offset 5`,
			"sqlserver": "select * from [dp_authors] where [country] = @p1 order by [id] asc offset 5 rows fetch next 6 rows only",
		}

		for _, spec := range dpAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dpAuthor{})
				rec.returnRows("dp_authors", []string{"id", "name"},
					[]driver.Value{int64(1), "A1"},
					[]driver.Value{int64(2), "A2"},
					[]driver.Value{int64(3), "A3"},
					[]driver.Value{int64(4), "A4"},
					[]driver.Value{int64(5), "A5"},
					[]driver.Value{int64(6), "A6-probe"},
				)

				var page1 []dpAuthor
				hasMore, err := q.Clone().Where("country", "US").OrderBy("id", "asc").SimplePaginate(1, 5, &page1)
				require.NoError(t, err)
				assert.True(t, hasMore)
				require.Len(t, page1, 5, "probe row must be trimmed from dest")
				assert.Equal(t, uint(5), page1[4].ID)

				var page2 []dpAuthor
				q2, rec2 := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dpAuthor{})
				rec2.returnRows("dp_authors", []string{"id", "name"},
					[]driver.Value{int64(6), "A6"},
					[]driver.Value{int64(7), "A7"},
				)
				hasMore2, err := q2.Where("country", "US").OrderBy("id", "asc").SimplePaginate(2, 5, &page2)
				require.NoError(t, err)
				assert.False(t, hasMore2)
				require.Len(t, page2, 2)

				stmts1 := dpStatements(rec)
				require.Len(t, stmts1, 1, "SimplePaginate must execute zero COUNT queries")
				assert.Equal(t, wantsPage1[spec.key], stmts1[0].sql)
				assert.Equal(t, []driver.Value{"US"}, stmts1[0].args)

				stmts2 := dpStatements(rec2)
				require.Len(t, stmts2, 1)
				assert.Equal(t, wantsPage2[spec.key], stmts2[0].sql)
				assert.Equal(t, []driver.Value{"US"}, stmts2[0].args)
			})
		}
	})

	t.Run("cursor_paginate_single_column_forward_and_backward", func(t *testing.T) {
		type wantCase struct {
			firstSql    string
			forwardSql  string
			backwardSql string
		}

		wants := map[string]wantCase{
			"mysql": {
				firstSql:    "select * from `dp_authors` where `country` = ? order by `id` asc limit 6",
				forwardSql:  "select * from `dp_authors` where `country` = ? and (`id` > ?) order by `id` asc limit 6",
				backwardSql: "select * from `dp_authors` where `country` = ? and (`id` < ?) order by `id` desc limit 6",
			},
			"postgres": {
				firstSql:    `select * from "dp_authors" where "country" = $1 order by "id" asc limit 6`,
				forwardSql:  `select * from "dp_authors" where "country" = $1 and ("id" > $2) order by "id" asc limit 6`,
				backwardSql: `select * from "dp_authors" where "country" = $1 and ("id" < $2) order by "id" desc limit 6`,
			},
			"sqlite": {
				firstSql:    `select * from "dp_authors" where "country" = ? order by "id" asc limit 6`,
				forwardSql:  `select * from "dp_authors" where "country" = ? and ("id" > ?) order by "id" asc limit 6`,
				backwardSql: `select * from "dp_authors" where "country" = ? and ("id" < ?) order by "id" desc limit 6`,
			},
			"sqlserver": {
				firstSql:    "select top 6 * from [dp_authors] where [country] = @p1 order by [id] asc",
				forwardSql:  "select top 6 * from [dp_authors] where [country] = @p1 and ([id] > @p2) order by [id] asc",
				backwardSql: "select top 6 * from [dp_authors] where [country] = @p1 and ([id] < @p2) order by [id] desc",
			},
		}

		forwardCursor := dpEncodeCursor(t, querybuilder.CursorParameters{{Column: "id", Value: 20}}, true)
		backwardCursor := dpEncodeCursor(t, querybuilder.CursorParameters{{Column: "id", Value: 20}}, false)

		for _, spec := range dpAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				w := wants[spec.key]

				// First page (empty cursor).
				qFirst, recFirst := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dpAuthor{})
				var firstItems []dpAuthor
				_, err := qFirst.Where("country", "US").OrderBy("id", "asc").CursorPaginate(5, "", &firstItems)
				require.NoError(t, err)
				stmtsFirst := dpStatements(recFirst)
				require.Len(t, stmtsFirst, 1)
				assert.Equal(t, w.firstSql, stmtsFirst[0].sql)
				assert.Equal(t, []driver.Value{"US"}, stmtsFirst[0].args)

				// Forward cursor.
				qFwd, recFwd := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dpAuthor{})
				var fwdItems []dpAuthor
				_, err = qFwd.Where("country", "US").OrderBy("id", "asc").CursorPaginate(5, forwardCursor, &fwdItems)
				require.NoError(t, err)
				stmtsFwd := dpStatements(recFwd)
				require.Len(t, stmtsFwd, 1)
				assert.Equal(t, w.forwardSql, stmtsFwd[0].sql)
				assert.Equal(t, []driver.Value{"US", "20"}, stmtsFwd[0].args)

				// Backward cursor flips ORDER BY and predicate, and NewCursorPaginator reverses page.Items back to ascending order.
				qBack, recBack := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dpAuthor{})
				recBack.returnRows("dp_authors", []string{"id", "name"},
					[]driver.Value{int64(19), "Nineteen"},
					[]driver.Value{int64(18), "Eighteen"},
				)
				var backItems []dpAuthor
				backPage, err := qBack.Where("country", "US").OrderBy("id", "asc").CursorPaginate(5, backwardCursor, &backItems)
				require.NoError(t, err)
				require.Len(t, backPage.Items, 2)
				assert.Equal(t, []any{int64(18), int64(19)}, []any{backPage.Items[0]["id"], backPage.Items[1]["id"]})
				require.Len(t, backItems, 2)
				assert.Equal(t, []uint{18, 19}, []uint{backItems[0].ID, backItems[1].ID})

				stmtsBack := dpStatements(recBack)
				require.Len(t, stmtsBack, 1)
				assert.Equal(t, w.backwardSql, stmtsBack[0].sql)
				assert.Equal(t, []driver.Value{"US", "20"}, stmtsBack[0].args)
			})
		}
	})

	t.Run("cursor_paginate_multi_column_forward_and_backward", func(t *testing.T) {
		type wantCase struct {
			forwardSql  string
			backwardSql string
		}

		// Original order: score DESC, id ASC.
		// Forward:  (score < v0 or (score = v0 and (id > v1))) order by score desc, id asc
		// Backward: (score > v0 or (score = v0 and (id < v1))) order by score asc, id desc
		wants := map[string]wantCase{
			"mysql": {
				forwardSql:  "select * from `dp_authors` where `country` = ? and (`score` < ? or (`score` = ? and (`id` > ?))) order by `score` desc, `id` asc limit 4",
				backwardSql: "select * from `dp_authors` where `country` = ? and (`score` > ? or (`score` = ? and (`id` < ?))) order by `score` asc, `id` desc limit 4",
			},
			"postgres": {
				forwardSql:  `select * from "dp_authors" where "country" = $1 and ("score" < $2 or ("score" = $3 and ("id" > $4))) order by "score" desc, "id" asc limit 4`,
				backwardSql: `select * from "dp_authors" where "country" = $1 and ("score" > $2 or ("score" = $3 and ("id" < $4))) order by "score" asc, "id" desc limit 4`,
			},
			"sqlite": {
				forwardSql:  `select * from "dp_authors" where "country" = ? and ("score" < ? or ("score" = ? and ("id" > ?))) order by "score" desc, "id" asc limit 4`,
				backwardSql: `select * from "dp_authors" where "country" = ? and ("score" > ? or ("score" = ? and ("id" < ?))) order by "score" asc, "id" desc limit 4`,
			},
			"sqlserver": {
				forwardSql:  "select top 4 * from [dp_authors] where [country] = @p1 and ([score] < @p2 or ([score] = @p3 and ([id] > @p4))) order by [score] desc, [id] asc",
				backwardSql: "select top 4 * from [dp_authors] where [country] = @p1 and ([score] > @p2 or ([score] = @p3 and ([id] < @p4))) order by [score] asc, [id] desc",
			},
		}

		params := querybuilder.CursorParameters{
			{Column: "score", Value: 50},
			{Column: "id", Value: 12},
		}
		fwdMulti := dpEncodeCursor(t, params, true)
		backMulti := dpEncodeCursor(t, params, false)

		for _, spec := range dpAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				w := wants[spec.key]

				qFwd, recFwd := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dpAuthor{})
				var fwdItems []dpAuthor
				_, err := qFwd.Where("country", "CA").OrderBy("score", "desc").OrderBy("id", "asc").CursorPaginate(3, fwdMulti, &fwdItems)
				require.NoError(t, err)
				stmtsFwd := dpStatements(recFwd)
				require.Len(t, stmtsFwd, 1)
				assert.Equal(t, w.forwardSql, stmtsFwd[0].sql)
				assert.Equal(t, []driver.Value{"CA", "50", "50", "12"}, stmtsFwd[0].args)

				qBack, recBack := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dpAuthor{})
				var backItems []dpAuthor
				_, err = qBack.Where("country", "CA").OrderBy("score", "desc").OrderBy("id", "asc").CursorPaginate(3, backMulti, &backItems)
				require.NoError(t, err)
				stmtsBack := dpStatements(recBack)
				require.Len(t, stmtsBack, 1)
				assert.Equal(t, w.backwardSql, stmtsBack[0].sql)
				assert.Equal(t, []driver.Value{"CA", "50", "50", "12"}, stmtsBack[0].args)
			})
		}
	})
}

// TestDialectSubquery_SelectSubWhereSubDistinctAndLocks verifies SelectSub + Where scalar
// subquery + WhereIn subquery binding order, Distinct("name") Get vs Count, and LockForUpdate /
// SharedLock across all 4 dialects.
func TestDialectSubquery_SelectSubWhereSubDistinctAndLocks(t *testing.T) {
	t.Run("select_sub_where_scalar_subquery_and_where_in_subquery_binding_order", func(t *testing.T) {
		wantsSql := map[string]string{
			"mysql": "select `dp_authors`.`id`, (select count(*) from `dp_comments` where `dp_comments`.`author_id` = `dp_authors`.`id` and `status` = ?) as `approved_comments` " +
				"from `dp_authors` where `score` >= (select max(`views`) from `dp_posts` where `category` = ? and `dp_posts`.`deleted_at` is null) " +
				"and `id` in (select `author_id` from `dp_comments` where `likes` >= ?)",
			"postgres": `select "dp_authors"."id", (select count(*) from "dp_comments" where "dp_comments"."author_id" = "dp_authors"."id" and "status" = $1) as "approved_comments" ` +
				`from "dp_authors" where "score" >= (select max("views") from "dp_posts" where "category" = $2 and "dp_posts"."deleted_at" is null) ` +
				`and "id" in (select "author_id" from "dp_comments" where "likes" >= $3)`,
			"sqlite": `select "dp_authors"."id", (select count(*) from "dp_comments" where "dp_comments"."author_id" = "dp_authors"."id" and "status" = ?) as "approved_comments" ` +
				`from "dp_authors" where "score" >= (select max("views") from "dp_posts" where "category" = ? and "dp_posts"."deleted_at" is null) ` +
				`and "id" in (select "author_id" from "dp_comments" where "likes" >= ?)`,
			"sqlserver": "select [dp_authors].[id], (select count(*) from [dp_comments] where [dp_comments].[author_id] = [dp_authors].[id] and [status] = @p1) as [approved_comments] " +
				"from [dp_authors] where [score] >= (select max([views]) from [dp_posts] where [category] = @p2 and [dp_posts].[deleted_at] is null) " +
				"and [id] in (select [author_id] from [dp_comments] where [likes] >= @p3)",
		}
		wantsRaw := map[string]string{
			"mysql": "select `dp_authors`.`id`, (select count(*) from `dp_comments` where `dp_comments`.`author_id` = `dp_authors`.`id` and `status` = 'approved') as `approved_comments` " +
				"from `dp_authors` where `score` >= (select max(`views`) from `dp_posts` where `category` = 'tech' and `dp_posts`.`deleted_at` is null) " +
				"and `id` in (select `author_id` from `dp_comments` where `likes` >= 10)",
			"postgres": `select "dp_authors"."id", (select count(*) from "dp_comments" where "dp_comments"."author_id" = "dp_authors"."id" and "status" = 'approved') as "approved_comments" ` +
				`from "dp_authors" where "score" >= (select max("views") from "dp_posts" where "category" = 'tech' and "dp_posts"."deleted_at" is null) ` +
				`and "id" in (select "author_id" from "dp_comments" where "likes" >= 10)`,
			"sqlite": `select "dp_authors"."id", (select count(*) from "dp_comments" where "dp_comments"."author_id" = "dp_authors"."id" and "status" = 'approved') as "approved_comments" ` +
				`from "dp_authors" where "score" >= (select max("views") from "dp_posts" where "category" = 'tech' and "dp_posts"."deleted_at" is null) ` +
				`and "id" in (select "author_id" from "dp_comments" where "likes" >= 10)`,
			"sqlserver": "select [dp_authors].[id], (select count(*) from [dp_comments] where [dp_comments].[author_id] = [dp_authors].[id] and [status] = 'approved') as [approved_comments] " +
				"from [dp_authors] where [score] >= (select max([views]) from [dp_posts] where [category] = 'tech' and [dp_posts].[deleted_at] is null) " +
				"and [id] in (select [author_id] from [dp_comments] where [likes] >= 10)",
		}

		for _, spec := range dpAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				d := spec.dialect()
				q, rec := newRecordingDialectQuery(t, d, spec.driver, &dpAuthor{})

				subSelect := newDialectQuery(t, d, spec.driver, nil, &dpComment{}).
					SelectRaw("count(*)").
					WhereColumn("dp_comments.author_id", "dp_authors.id").
					Where("status", "approved")

				maxViewsSub := newDialectQuery(t, d, spec.driver, nil, &dpPost{}).
					SelectRaw("max("+q.GetQuery().Grammar().Wrap("views")+")").
					Where("category", "tech")

				built := q.
					Select("dp_authors.id").
					SelectSub(subSelect, "approved_comments").
					Where("score", ">=", maxViewsSub).
					WhereIn("id", func(inSub contractsorm.EngineQuery) contractsorm.EngineQuery {
						return inSub.Model(&dpComment{}).Select("author_id").Where("likes", ">=", 10)
					})

				assert.Equal(t, wantsSql[spec.key], built.ToSql().Get(&[]dpAuthor{}))
				assert.Equal(t, wantsRaw[spec.key], built.ToRawSql().Get(&[]dpAuthor{}))

				var out []dpAuthor
				require.NoError(t, built.Get(&out))
				stmts := dpStatements(rec)
				require.Len(t, stmts, 1)
				assert.Equal(t, wantsSql[spec.key], stmts[0].sql)
				assert.Equal(t, []driver.Value{"approved", "tech", int64(10)}, stmts[0].args)
			})
		}
	})

	t.Run("distinct_get_and_count", func(t *testing.T) {
		type wantCase struct {
			getSql   string
			getRaw   string
			countSql string
			countRaw string
		}

		wants := map[string]wantCase{
			"mysql": {
				getSql:   "select distinct `name` from `dp_authors` where `country` = ?",
				getRaw:   "select distinct `name` from `dp_authors` where `country` = 'US'",
				countSql: "select count(distinct `name`) as aggregate from `dp_authors` where `country` = ?",
				countRaw: "select count(distinct `name`) as aggregate from `dp_authors` where `country` = 'US'",
			},
			"postgres": {
				getSql:   `select distinct on ("name") "name" from "dp_authors" where "country" = $1`,
				getRaw:   `select distinct on ("name") "name" from "dp_authors" where "country" = 'US'`,
				countSql: `select count(distinct "name") as aggregate from "dp_authors" where "country" = $1`,
				countRaw: `select count(distinct "name") as aggregate from "dp_authors" where "country" = 'US'`,
			},
			"sqlite": {
				getSql:   `select distinct "name" from "dp_authors" where "country" = ?`,
				getRaw:   `select distinct "name" from "dp_authors" where "country" = 'US'`,
				countSql: `select count(distinct "name") as aggregate from "dp_authors" where "country" = ?`,
				countRaw: `select count(distinct "name") as aggregate from "dp_authors" where "country" = 'US'`,
			},
			"sqlserver": {
				getSql:   "select distinct [name] from [dp_authors] where [country] = @p1",
				getRaw:   "select distinct [name] from [dp_authors] where [country] = 'US'",
				countSql: "select count(distinct [name]) as aggregate from [dp_authors] where [country] = @p1",
				countRaw: "select count(distinct [name]) as aggregate from [dp_authors] where [country] = 'US'",
			},
		}

		for _, spec := range dpAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				w := wants[spec.key]
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dpAuthor{})
				rec.returnRows("select count(", []string{"aggregate"}, []driver.Value{int64(4)})

				dq := q.Select("name").Distinct("name").Where("country", "US").(*databasegorm.OrmBuilder)
				assert.Equal(t, w.getSql, dq.ToSql().Get(&[]dpAuthor{}))
				assert.Equal(t, w.getRaw, dq.ToRawSql().Get(&[]dpAuthor{}))
				assert.Equal(t, w.countSql, dq.ToSql().Count())
				assert.Equal(t, w.countRaw, dq.ToRawSql().Count())

				var authors []dpAuthor
				require.NoError(t, dq.Clone().Get(&authors))
				cnt, err := dq.Clone().Count()
				require.NoError(t, err)
				assert.Equal(t, int64(4), cnt)

				stmts := dpStatements(rec)
				require.Len(t, stmts, 2)
				assert.Equal(t, w.getSql, stmts[0].sql)
				assert.Equal(t, []driver.Value{"US"}, stmts[0].args)
				assert.Equal(t, w.countSql, stmts[1].sql)
				assert.Equal(t, []driver.Value{"US"}, stmts[1].args)
			})
		}
	})

	t.Run("lock_for_update_and_shared_lock", func(t *testing.T) {
		type wantCase struct {
			forUpdateSql  string
			forUpdateRaw  string
			sharedLockSql string
			sharedLockRaw string
		}

		wants := map[string]wantCase{
			"mysql": {
				forUpdateSql:  "select * from `dp_authors` where `id` = ? for update",
				forUpdateRaw:  "select * from `dp_authors` where `id` = 7 for update",
				sharedLockSql: "select * from `dp_authors` where `id` = ? lock in share mode",
				sharedLockRaw: "select * from `dp_authors` where `id` = 7 lock in share mode",
			},
			"postgres": {
				forUpdateSql:  `select * from "dp_authors" where "id" = $1 for update`,
				forUpdateRaw:  `select * from "dp_authors" where "id" = 7 for update`,
				sharedLockSql: `select * from "dp_authors" where "id" = $1 for share`,
				sharedLockRaw: `select * from "dp_authors" where "id" = 7 for share`,
			},
			"sqlite": {
				forUpdateSql:  `select * from "dp_authors" where "id" = ?`,
				forUpdateRaw:  `select * from "dp_authors" where "id" = 7`,
				sharedLockSql: `select * from "dp_authors" where "id" = ?`,
				sharedLockRaw: `select * from "dp_authors" where "id" = 7`,
			},
			"sqlserver": {
				forUpdateSql:  "select * from [dp_authors] with(rowlock,updlock,holdlock) where [id] = @p1",
				forUpdateRaw:  "select * from [dp_authors] with(rowlock,updlock,holdlock) where [id] = 7",
				sharedLockSql: "select * from [dp_authors] with(rowlock,holdlock) where [id] = @p1",
				sharedLockRaw: "select * from [dp_authors] with(rowlock,holdlock) where [id] = 7",
			},
		}

		for _, spec := range dpAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				w := wants[spec.key]
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dpAuthor{})

				qUpdate := q.Clone().Where("id", 7).LockForUpdate()
				assert.Equal(t, w.forUpdateSql, qUpdate.ToSql().Get(&[]dpAuthor{}))
				assert.Equal(t, w.forUpdateRaw, qUpdate.ToRawSql().Get(&[]dpAuthor{}))

				qShared := q.Clone().Where("id", 7).SharedLock()
				assert.Equal(t, w.sharedLockSql, qShared.ToSql().Get(&[]dpAuthor{}))
				assert.Equal(t, w.sharedLockRaw, qShared.ToRawSql().Get(&[]dpAuthor{}))

				var out []dpAuthor
				require.NoError(t, qUpdate.Get(&out))
				require.NoError(t, qShared.Get(&out))

				stmts := dpStatements(rec)
				require.Len(t, stmts, 2)
				assert.Equal(t, w.forUpdateSql, stmts[0].sql)
				assert.Equal(t, []driver.Value{int64(7)}, stmts[0].args)
				assert.Equal(t, w.sharedLockSql, stmts[1].sql)
				assert.Equal(t, []driver.Value{int64(7)}, stmts[1].args)
			})
		}
	})
}

// TestDialectSubquery_PlaceholderAndToRawSqlEdgeCases pins placeholder rebinding ($1..$N and
// @p1..@pN) and ToRawSql() literal rendering on Postgres and SQL Server when values or identifiers
// contain trailing backslashes (`C:\`) or embedded question marks (`[ok?]`).
func TestDialectSubquery_PlaceholderAndToRawSqlEdgeCases(t *testing.T) {
	t.Run("bound_trailing_backslash_literal_postgres_and_sqlserver", func(t *testing.T) {
		pg := newDialectQuery(t, postgres.NewDialect(), postgres.Name, nil, &dpAuthor{}).
			Where("path", `C:\`).
			Where("id", 7)
		assert.Equal(t, `select * from "dp_authors" where "path" = $1 and "id" = $2`, pg.ToSql().Get(&[]dpAuthor{}))
		assert.Equal(t, `select * from "dp_authors" where "path" = 'C:\' and "id" = 7`, pg.ToRawSql().Get(&[]dpAuthor{}))

		pgExec, pgRec := newRecordingDialectQuery(t, postgres.NewDialect(), postgres.Name, &dpAuthor{})
		var pgRows []dpAuthor
		require.NoError(t, pgExec.Where("path", `C:\`).Where("id", 7).Get(&pgRows))
		pgStmts := dpStatements(pgRec)
		require.Len(t, pgStmts, 1)
		assert.Equal(t, `select * from "dp_authors" where "path" = $1 and "id" = $2`, pgStmts[0].sql)
		assert.Equal(t, []driver.Value{`C:\`, int64(7)}, pgStmts[0].args)

		ss := newDialectQuery(t, sqlserver.NewDialect(), sqlserver.Name, nil, &dpAuthor{}).
			Where("path", `C:\`).
			Where("id", 7)
		assert.Equal(t, "select * from [dp_authors] where [path] = @p1 and [id] = @p2", ss.ToSql().Get(&[]dpAuthor{}))
		assert.Equal(t, `select * from [dp_authors] where [path] = 'C:\' and [id] = 7`, ss.ToRawSql().Get(&[]dpAuthor{}))

		ssExec, ssRec := newRecordingDialectQuery(t, sqlserver.NewDialect(), sqlserver.Name, &dpAuthor{})
		var ssRows []dpAuthor
		require.NoError(t, ssExec.Where("path", `C:\`).Where("id", 7).Get(&ssRows))
		ssStmts := dpStatements(ssRec)
		require.Len(t, ssStmts, 1)
		assert.Equal(t, "select * from [dp_authors] where [path] = @p1 and [id] = @p2", ssStmts[0].sql)
		assert.Equal(t, []driver.Value{`C:\`, int64(7)}, ssStmts[0].args)
	})

	t.Run("sqlserver_bracket_alias_containing_question_mark", func(t *testing.T) {
		ss, ssRec := newRecordingDialectQuery(t, sqlserver.NewDialect(), sqlserver.Name, &dpAuthor{})
		q := ss.SelectRaw("1 as [ok?]").Where("id", 7)

		assert.Equal(t, "select 1 as [ok?] from [dp_authors] where [id] = @p1", q.ToSql().Get(&[]dpAuthor{}))
		assert.Equal(t, "select 1 as [ok?] from [dp_authors] where [id] = 7", q.ToRawSql().Get(&[]dpAuthor{}))

		var rows []dpAuthor
		require.NoError(t, q.Get(&rows))
		stmts := dpStatements(ssRec)
		require.Len(t, stmts, 1)
		assert.Equal(t, "select 1 as [ok?] from [dp_authors] where [id] = @p1", stmts[0].sql)
		assert.Equal(t, []driver.Value{int64(7)}, stmts[0].args)
	})

	t.Run("postgres_quoted_alias_containing_question_mark", func(t *testing.T) {
		pg, pgRec := newRecordingDialectQuery(t, postgres.NewDialect(), postgres.Name, &dpAuthor{})
		q := pg.SelectRaw(`1 as "ok?"`).Where("id", 7)

		assert.Equal(t, `select 1 as "ok?" from "dp_authors" where "id" = $1`, q.ToSql().Get(&[]dpAuthor{}))
		assert.Equal(t, `select 1 as "ok?" from "dp_authors" where "id" = 7`, q.ToRawSql().Get(&[]dpAuthor{}))

		var rows []dpAuthor
		require.NoError(t, q.Get(&rows))
		stmts := dpStatements(pgRec)
		require.Len(t, stmts, 1)
		assert.Equal(t, `select 1 as "ok?" from "dp_authors" where "id" = $1`, stmts[0].sql)
		assert.Equal(t, []driver.Value{int64(7)}, stmts[0].args)
	})

	t.Run("inline_raw_trailing_backslash_and_postgres_json_key_to_raw_sql", func(t *testing.T) {
		pg, pgRec := newRecordingDialectQuery(t, postgres.NewDialect(), postgres.Name, &dpAuthor{})
		pgQ := pg.WhereRaw(`"path" = 'C:\'`).Where("id", 7)
		assert.Equal(t, `select * from "dp_authors" where "path" = 'C:\' and "id" = $1`, pgQ.ToSql().Get(&[]dpAuthor{}))
		assert.Equal(t, `select * from "dp_authors" where "path" = 'C:\' and "id" = 7`, pgQ.ToRawSql().Get(&[]dpAuthor{}))

		var pgRows []dpAuthor
		require.NoError(t, pgQ.Get(&pgRows))
		pgStmts := dpStatements(pgRec)
		require.Len(t, pgStmts, 1)
		assert.Equal(t, `select * from "dp_authors" where "path" = 'C:\' and "id" = $1`, pgStmts[0].sql)
		assert.Equal(t, []driver.Value{int64(7)}, pgStmts[0].args)

		pgJsonKey := newDialectQuery(t, postgres.NewDialect(), postgres.Name, nil, &dpAuthor{}).
			WhereJsonContainsKey("data->ok").
			Where("id", 7)
		assert.Equal(t, `select * from "dp_authors" where coalesce(("data")::jsonb ? 'ok', false) and "id" = $1`, pgJsonKey.ToSql().Get(&[]dpAuthor{}))
		assert.Equal(t, `select * from "dp_authors" where coalesce(("data")::jsonb ? 'ok', false) and "id" = 7`, pgJsonKey.ToRawSql().Get(&[]dpAuthor{}))

		ss, ssRec := newRecordingDialectQuery(t, sqlserver.NewDialect(), sqlserver.Name, &dpAuthor{})
		ssQ := ss.WhereRaw(`[path] = 'C:\'`).Where("id", 7)
		assert.Equal(t, `select * from [dp_authors] where [path] = 'C:\' and [id] = @p1`, ssQ.ToSql().Get(&[]dpAuthor{}))
		assert.Equal(t, `select * from [dp_authors] where [path] = 'C:\' and [id] = 7`, ssQ.ToRawSql().Get(&[]dpAuthor{}))

		var ssRows []dpAuthor
		require.NoError(t, ssQ.Get(&ssRows))
		ssStmts := dpStatements(ssRec)
		require.Len(t, ssStmts, 1)
		assert.Equal(t, `select * from [dp_authors] where [path] = 'C:\' and [id] = @p1`, ssStmts[0].sql)
		assert.Equal(t, []driver.Value{int64(7)}, ssStmts[0].args)
	})

	t.Run("postgres_scan_lexical_dollar_quotes_comments_unbound_jsonb_and_native_params", func(t *testing.T) {
		pg, pgRec := newRecordingDialectQuery(t, postgres.NewDialect(), postgres.Name, &dpAuthor{})

		// Zero-binding WhereRaw(`"data" ? 'email'`) + unescaped `@?`/`?|` in WhereRaw + dollar-quote + nested comment.
		q := pg.
			SelectRaw(`$$it's ?$$ as "note", "dp_authors".*`).
			WhereRaw(`"data" ? 'email'`).
			WhereRaw(`/* outer ? /* inner 'it's ?' */ ? */ "data" @? ? and "data" ?| array[?]`, []any{"$.ok", "admin"}).
			Where("id", 7)

		wantSQL := `select $$it's ?$$ as "note", "dp_authors".* from "dp_authors" where "data" ? 'email' and /* outer ? /* inner 'it's ?' */ ? */ "data" @? $1 and "data" ?| array[$2] and "id" = $3`
		wantRaw := `select $$it's ?$$ as "note", "dp_authors".* from "dp_authors" where "data" ? 'email' and /* outer ? /* inner 'it's ?' */ ? */ "data" @? '$.ok' and "data" ?| array['admin'] and "id" = 7`

		assert.Equal(t, wantSQL, q.ToSql().Get(&[]dpAuthor{}))
		assert.Equal(t, wantRaw, q.ToRawSql().Get(&[]dpAuthor{}))

		var rows []dpAuthor
		require.NoError(t, q.Get(&rows))
		stmts := dpStatements(pgRec)
		require.Len(t, stmts, 1)
		assert.Equal(t, wantSQL, stmts[0].sql)
		assert.Equal(t, []driver.Value{"$.ok", "admin", int64(7)}, stmts[0].args)

		// Native $1 query through OrmBuilder.Raw preserves JSONB `?` operator without rewriting it to $1.
		pgNative, pgNativeRec := newRecordingDialectQuery(t, postgres.NewDialect(), postgres.Name, &dpAuthor{})
		var nativeRows []dpAuthor
		require.NoError(t, pgNative.Raw(`select * from "dp_authors" where "data" ? 'email' and "id" = $1`, 7).Scan(&nativeRows))
		nativeStmts := dpStatements(pgNativeRec)
		require.Len(t, nativeStmts, 1)
		assert.Equal(t, `select * from "dp_authors" where "data" ? 'email' and "id" = $1`, nativeStmts[0].sql)
		assert.Equal(t, []driver.Value{int64(7)}, nativeStmts[0].args)
	})
}
