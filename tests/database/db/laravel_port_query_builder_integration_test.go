package db

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	frameworkconfig "github.com/gradii/framework/config"
	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	frameworkdb "github.com/gradii/framework/database/db"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
	"github.com/gradii/framework/support/str"
	"github.com/gradii/framework/testing/utils"
	"github.com/gradii/sqlite"
)

// This file ports Laravel's tests/Integration/Database/QueryBuilderTest.php (12.x) onto the
// framework DB query builder (`contracts/database/db`), running all 41 corpus test methods against
// a real sqlite database in exact corpus order (`TestQueryBuilder_<method without test prefix>`).
//
// # Mapping notes
//
//   - `sole('id')` / `sole(['id', 'title'])`: `contractsdb.Query.Sole(dest)` takes only `dest`,
//     with single-column shorthand `SoleValue(column, &dest)` and multi-column projection via
//     `Select(columns...).Sole(&dest)`. Both are exercised in `TestQueryBuilder_SoleWithParameters`.
//   - `select(['id', 'title', 'foo' => fn($q) => ...])`: Go variadic `Select(columns ...string)`
//     takes string column names and expresses aliased subselects via `SelectSub(fn, "foo")`
//     (while `AddSelect(columns ...any)` also accepts `map[string]any{"foo": fn}`).
//   - `paginate(5, ['title', 'content'])`: expressed via `Select("title", "content").Paginate(1, 5, &rows, &total)`.
//   - `pluck('title', 'id')` (keyed pluck): `contractsdb.Query.Pluck(column string, dest any)` only
//     exposes the unkeyed single-column signature (keyed `Pluck(column, dest, key...)` lives on
//     `contractsorm.Query`), so `TestQueryBuilder_Pluck` ports the single-column `Pluck` cases
//     (with and without an existing `Select` override).

// --- real SQLite harness for package db integration ports --------------------

func newSQLiteIntegrationDB(t *testing.T, extraConnections ...string) contractsdb.DB {
	t.Helper()

	defaultConn := "db_sqlite_" + str.Random(6)
	allConns := append([]string{defaultConn}, extraConnections...)

	cfg := frameworkconfig.NewApplication("")
	cfg.Add("database.default", defaultConn)
	cfg.Add("database.pool", map[string]any{"max_open_conns": 1, "max_idle_conns": 1})

	tempDir := t.TempDir()
	for _, connName := range allConns {
		name := connName
		dsn := "file:" + filepath.ToSlash(filepath.Join(tempDir, name+".db")) + "?_pragma=foreign_keys(1)"
		cfg.Add("database.connections."+name, map[string]any{
			"driver": sqlite.Name,
			"dsn":    dsn,
			"via": func() (contractsdriver.Driver, error) {
				return sqlite.NewSqlite(cfg, nil, name), nil
			},
		})
	}

	ctx := context.Background()
	log := utils.NewTestLog()

	handle, err := frameworkdb.BuildDB(ctx, cfg, log, defaultConn, nil)
	require.NoError(t, err)
	t.Cleanup(func() {
		for _, connName := range allConns {
			_ = handle.Purge(connName)
		}
	})

	return handle
}

func runDBSchema(t *testing.T, conn contractsdb.Tx, statements ...string) {
	t.Helper()

	for _, stmt := range statements {
		require.NoError(t, conn.Statement(stmt), stmt)
	}
}

func newQueryBuilderPostsDB(t *testing.T) contractsdb.DB {
	t.Helper()

	conn := newSQLiteIntegrationDB(t)
	runDBSchema(t, conn,
		`create table posts (id integer primary key autoincrement, title varchar not null, content text not null, created_at datetime not null)`,
	)

	_, err := conn.Table("posts").Insert([]map[string]any{
		{"title": "Foo Post", "content": "Lorem Ipsum.", "created_at": "2017-11-12 13:14:15"},
		{"title": "Bar Post", "content": "Lorem Ipsum.", "created_at": "2018-01-02 03:04:05"},
	})
	require.NoError(t, err)

	return conn
}

type qbAccountingRow struct {
	ID      int64   `db:"id"`
	Wallet1 float64 `db:"wallet_1"`
	Wallet2 float64 `db:"wallet_2"`
	UserID  int64   `db:"user_id"`
	Name    string  `db:"name"`
}

type qbPostRow struct {
	ID        int64     `db:"id"`
	Title     string    `db:"title"`
	Content   string    `db:"content"`
	CreatedAt time.Time `db:"created_at"`
}

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestQueryBuilder_Increment(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)
	runDBSchema(t, conn,
		`create table accounting (id integer primary key autoincrement, wallet_1 float not null, wallet_2 float not null, user_id integer not null, name varchar(20) not null)`,
	)

	_, err := conn.Table("accounting").Insert([]map[string]any{
		{"wallet_1": 100, "wallet_2": 200, "user_id": 1, "name": "Taylor"},
		{"wallet_1": 15, "wallet_2": 300, "user_id": 2, "name": "Otwell"},
	})
	require.NoError(t, err)

	conn.EnableQueryLog()
	conn.FlushQueryLog()

	_, err = conn.Table("accounting").Where("user_id", 2).IncrementEach(
		map[string]any{"wallet_1": 10, "wallet_2": -20},
		map[string]any{"name": "foo"},
	)
	require.NoError(t, err)

	queryLogs := conn.GetQueryLog()
	assert.Len(t, queryLogs, 1)
	conn.DisableQueryLog()

	var rows []qbAccountingRow
	require.NoError(t, conn.Table("accounting").OrderBy("id").Get(&rows))
	require.Len(t, rows, 2)
	assert.Equal(t, qbAccountingRow{ID: 1, Wallet1: 100, Wallet2: 200, UserID: 1, Name: "Taylor"}, rows[0])
	assert.Equal(t, qbAccountingRow{ID: 2, Wallet1: 15 + 10, Wallet2: 300 - 20, UserID: 2, Name: "foo"}, rows[1])

	// Without the second argument.
	affected, err := conn.Table("accounting").Where("user_id", 2).IncrementEach(map[string]any{
		"wallet_1": 20,
		"wallet_2": 20,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), affected.RowsAffected)

	rows = nil
	require.NoError(t, conn.Table("accounting").OrderBy("id").Get(&rows))
	assert.Equal(t, qbAccountingRow{ID: 2, Wallet1: 15 + 10 + 20, Wallet2: 300 - 20 + 20, UserID: 2, Name: "foo"}, rows[1])

	// Affect multiple rows at once (including string numeric "-32.5").
	affected, err = conn.Table("accounting").IncrementEach(map[string]any{
		"wallet_1": 31.5,
		"wallet_2": "-32.5",
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), affected.RowsAffected)

	rows = nil
	require.NoError(t, conn.Table("accounting").OrderBy("id").Get(&rows))
	assert.Equal(t, qbAccountingRow{ID: 1, Wallet1: 100 + 31.5, Wallet2: 200 - 32.5, UserID: 1, Name: "Taylor"}, rows[0])
	assert.Equal(t, qbAccountingRow{ID: 2, Wallet1: 15 + 10 + 20 + 31.5, Wallet2: 300 - 20 + 20 - 32.5, UserID: 2, Name: "foo"}, rows[1])

	// In case of a conflict, the second argument wins and sets a fixed value.
	affected, err = conn.Table("accounting").IncrementEach(
		map[string]any{"wallet_1": 3000},
		map[string]any{"wallet_1": 1.5},
	)
	require.NoError(t, err)
	assert.Equal(t, int64(2), affected.RowsAffected)

	rows = nil
	require.NoError(t, conn.Table("accounting").OrderBy("id").Get(&rows))
	assert.Equal(t, 1.5, rows[0].Wallet1)
	assert.Equal(t, 1.5, rows[1].Wallet1)
}

func TestQueryBuilder_Sole(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	var got map[string]any
	require.NoError(t, conn.Table("posts").Where("title", "Foo Post").Select("id", "title").Sole(&got))
	assert.Equal(t, map[string]any{"id": int64(1), "title": "Foo Post"}, got)
}

func TestQueryBuilder_SoleWithParameters(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	var idVal int64
	require.NoError(t, conn.Table("posts").Where("title", "Foo Post").SoleValue("id", &idVal))
	assert.Equal(t, int64(1), idVal)

	var onlyID map[string]any
	require.NoError(t, conn.Table("posts").Where("title", "Foo Post").Select("id").Sole(&onlyID))
	assert.Equal(t, map[string]any{"id": int64(1)}, onlyID)

	var idAndTitle map[string]any
	require.NoError(t, conn.Table("posts").Where("title", "Foo Post").Select("id", "title").Sole(&idAndTitle))
	assert.Equal(t, map[string]any{"id": int64(1), "title": "Foo Post"}, idAndTitle)
}

func TestQueryBuilder_SoleFailsForMultipleRecords(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	_, err := conn.Table("posts").Insert(map[string]any{
		"title":      "Foo Post",
		"content":    "Lorem Ipsum.",
		"created_at": "2017-11-12 13:14:15",
	})
	require.NoError(t, err)

	var got map[string]any
	err = conn.Table("posts").Where("title", "Foo Post").Sole(&got)
	require.Error(t, err)
	assert.ErrorIs(t, err, errors.QueryMultipleRecordsFound)
	assert.EqualError(t, err, errors.QueryMultipleRecordsFound.Args(2).Error())
}

func TestQueryBuilder_SoleFailsIfNoRecords(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	var got map[string]any
	err := conn.Table("posts").Where("title", "Baz Post").Sole(&got)
	require.Error(t, err)
	assert.ErrorIs(t, err, errors.QueryRecordsNotFound)
}

func TestQueryBuilder_Select(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)
	expected := map[string]any{"id": int64(1), "title": "Foo Post"}

	var got1 map[string]any
	require.NoError(t, conn.Table("posts").Select("id", "title").First(&got1))
	assert.Equal(t, expected, got1)

	var got2 map[string]any
	cols := []string{"id", "title"}
	require.NoError(t, conn.Table("posts").Select(cols...).First(&got2))
	assert.Equal(t, expected, got2)

	var gotAll map[string]any
	require.NoError(t, conn.Table("posts").Select().First(&gotAll))
	assert.Len(t, gotAll, 4)
}

func TestQueryBuilder_SelectReplacesExistingSelects(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	var got map[string]any
	require.NoError(t, conn.Table("posts").Select("content").Select("id", "title").First(&got))
	assert.Equal(t, map[string]any{"id": int64(1), "title": "Foo Post"}, got)
}

func TestQueryBuilder_SelectWithSubQuery(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	var got map[string]any
	require.NoError(t, conn.Table("posts").
		Select("id", "title").
		SelectSub(func(q contractsdb.Query) contractsdb.Query {
			return q.Select("content")
		}, "foo").
		First(&got))
	assert.Equal(t, map[string]any{"id": int64(1), "title": "Foo Post", "foo": "Lorem Ipsum."}, got)
}

func TestQueryBuilder_AddSelect(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)
	expected := map[string]any{"id": int64(1), "title": "Foo Post", "content": "Lorem Ipsum."}

	var got1 map[string]any
	require.NoError(t, conn.Table("posts").Select("id").AddSelect("title", "content").First(&got1))
	assert.Equal(t, expected, got1)

	var got2 map[string]any
	require.NoError(t, conn.Table("posts").Select("id").AddSelect([]string{"title", "content"}).First(&got2))
	assert.Equal(t, expected, got2)

	var got3 map[string]any
	require.NoError(t, conn.Table("posts").AddSelect([]string{"id", "title", "content"}).First(&got3))
	assert.Equal(t, expected, got3)

	var got4 map[string]any
	require.NoError(t, conn.Table("posts").AddSelect([]string{}).First(&got4))
	assert.Len(t, got4, 4)

	var got5 map[string]any
	require.NoError(t, conn.Table("posts").Select("id").AddSelect([]string{}).First(&got5))
	assert.Equal(t, map[string]any{"id": int64(1)}, got5)
}

func TestQueryBuilder_AddSelectWithSubQuery(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	var got map[string]any
	require.NoError(t, conn.Table("posts").
		AddSelect("id", "title").
		AddSelect(map[string]any{
			"foo": func(q contractsdb.Query) contractsdb.Query {
				return q.Select("content")
			},
		}).
		First(&got))
	assert.Equal(t, map[string]any{"id": int64(1), "title": "Foo Post", "foo": "Lorem Ipsum."}, got)
}

func TestQueryBuilder_FromWithAlias(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	var rows []map[string]any
	require.NoError(t, conn.Query().From("posts", "alias").Select("alias.*").Get(&rows))
	assert.Len(t, rows, 2)
}

func TestQueryBuilder_FromWithSubQuery(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	var got map[string]any
	require.NoError(t, conn.Query().From(func(q contractsdb.Query) contractsdb.Query {
		return q.SelectRaw("'Fake Post' as title")
	}, "posts").First(&got))
	assert.Equal(t, "Fake Post", got["title"])
}

func TestQueryBuilder_WhereValueSubQuery(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	subQuery := func(q contractsdb.Query) contractsdb.Query {
		return q.SelectRaw("'Sub query value'")
	}

	exists, err := conn.Table("posts").Where(subQuery, "Sub query value").Exists()
	require.NoError(t, err)
	assert.True(t, exists)

	exists, err = conn.Table("posts").Where(subQuery, "Does not match").Exists()
	require.NoError(t, err)
	assert.False(t, exists)

	exists, err = conn.Table("posts").Where(subQuery, "!=", "Does not match").Exists()
	require.NoError(t, err)
	assert.True(t, exists)
}

func TestQueryBuilder_WhereValueSubQueryBuilder(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	subQuery := conn.Table("posts").SelectRaw("'Sub query value'").Limit(1)

	exists, err := conn.Table("posts").Where(subQuery, "Sub query value").Exists()
	require.NoError(t, err)
	assert.True(t, exists)

	exists, err = conn.Table("posts").Where(subQuery, "Does not match").Exists()
	require.NoError(t, err)
	assert.False(t, exists)

	exists, err = conn.Table("posts").Where(subQuery, "!=", "Does not match").Exists()
	require.NoError(t, err)
	assert.True(t, exists)

	exists, err = conn.Table("posts").Where(frameworkdb.Raw("'Sub query value'"), subQuery).Exists()
	require.NoError(t, err)
	assert.True(t, exists)

	exists, err = conn.Table("posts").Where(frameworkdb.Raw("'Does not match'"), subQuery).Exists()
	require.NoError(t, err)
	assert.False(t, exists)

	exists, err = conn.Table("posts").Where(frameworkdb.Raw("'Does not match'"), "!=", subQuery).Exists()
	require.NoError(t, err)
	assert.True(t, exists)
}

func TestQueryBuilder_WhereNot(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	var results []qbPostRow
	require.NoError(t, conn.Table("posts").WhereNot(func(q contractsdb.Query) contractsdb.Query {
		return q.Where("title", "Foo Post")
	}).Get(&results))

	require.Len(t, results, 1)
	assert.Equal(t, "Bar Post", results[0].Title)
}

func TestQueryBuilder_WhereNotInputStringParameter(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	var results []qbPostRow
	require.NoError(t, conn.Table("posts").WhereNot("title", "Foo Post").Get(&results))
	require.Len(t, results, 1)
	assert.Equal(t, "Bar Post", results[0].Title)

	_, err := conn.Table("posts").Insert(map[string]any{
		"title":      "Baz Post",
		"content":    "Lorem Ipsum.",
		"created_at": "2017-11-12 13:14:15",
	})
	require.NoError(t, err)

	results = nil
	require.NoError(t, conn.Table("posts").
		WhereNot("title", "Foo Post").
		WhereNot("title", "Bar Post").
		Get(&results))
	require.Len(t, results, 1)
	assert.Equal(t, "Baz Post", results[0].Title)
}

func TestQueryBuilder_OrWhereNot(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	var results []qbPostRow
	require.NoError(t, conn.Table("posts").Where("id", 1).OrWhereNot(func(q contractsdb.Query) contractsdb.Query {
		return q.Where("title", "Foo Post")
	}).Get(&results))

	assert.Len(t, results, 2)
}

func TestQueryBuilder_WhereDate(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	count, err := conn.Table("posts").WhereDate("created_at", "2018-01-02").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)

	count, err = conn.Table("posts").WhereDate("created_at", carbon.Parse("2018-01-02")).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestQueryBuilder_WhereDateWithInvalidOperator(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	q := conn.Table("posts").WhereDate("created_at", "? OR 1=1", "2018-01-02")
	assert.Equal(t, []any{"? OR 1=1"}, q.GetBindings())

	count, err := q.Count()
	require.NoError(t, err)
	assert.Equal(t, int64(0), count)
}

func TestQueryBuilder_OrWhereDate(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	count, err := conn.Table("posts").Where("id", 1).OrWhereDate("created_at", "2018-01-02").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	count, err = conn.Table("posts").Where("id", 1).OrWhereDate("created_at", carbon.Parse("2018-01-02")).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
}

func TestQueryBuilder_OrWhereDateWithInvalidOperator(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	q := conn.Table("posts").Where("id", 1).OrWhereDate("created_at", "? OR 1=1", "2018-01-02")
	assert.Equal(t, []any{1, "? OR 1=1"}, q.GetBindings())

	count, err := q.Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestQueryBuilder_WhereDay(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	count, err := conn.Table("posts").WhereDay("created_at", "02").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)

	count, err = conn.Table("posts").WhereDay("created_at", 2).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)

	count, err = conn.Table("posts").WhereDay("created_at", carbon.Parse("2018-01-02")).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestQueryBuilder_WhereDayWithInvalidOperator(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	q := conn.Table("posts").WhereDay("created_at", "? OR 1=1", "02")
	assert.Equal(t, []any{"00"}, q.GetBindings())

	count, err := q.Count()
	require.NoError(t, err)
	assert.Equal(t, int64(0), count)
}

func TestQueryBuilder_OrWhereDay(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	count, err := conn.Table("posts").Where("id", 1).OrWhereDay("created_at", "02").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	count, err = conn.Table("posts").Where("id", 1).OrWhereDay("created_at", 2).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	count, err = conn.Table("posts").Where("id", 1).OrWhereDay("created_at", carbon.Parse("2018-01-02")).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
}

func TestQueryBuilder_OrWhereDayWithInvalidOperator(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	q := conn.Table("posts").Where("id", 1).OrWhereDay("created_at", "? OR 1=1", "02")
	assert.Equal(t, []any{1, "00"}, q.GetBindings())

	count, err := q.Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestQueryBuilder_WhereMonth(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	count, err := conn.Table("posts").WhereMonth("created_at", "01").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)

	count, err = conn.Table("posts").WhereMonth("created_at", 1).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)

	count, err = conn.Table("posts").WhereMonth("created_at", carbon.Parse("2018-01-02")).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestQueryBuilder_WhereMonthWithInvalidOperator(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	q := conn.Table("posts").WhereMonth("created_at", "? OR 1=1", "01")
	assert.Equal(t, []any{"00"}, q.GetBindings())

	count, err := q.Count()
	require.NoError(t, err)
	assert.Equal(t, int64(0), count)
}

func TestQueryBuilder_OrWhereMonth(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	count, err := conn.Table("posts").Where("id", 1).OrWhereMonth("created_at", "01").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	count, err = conn.Table("posts").Where("id", 1).OrWhereMonth("created_at", 1).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	count, err = conn.Table("posts").Where("id", 1).OrWhereMonth("created_at", carbon.Parse("2018-01-02")).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
}

func TestQueryBuilder_OrWhereMonthWithInvalidOperator(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	q := conn.Table("posts").Where("id", 1).OrWhereMonth("created_at", "? OR 1=1", "01")
	assert.Equal(t, []any{1, "00"}, q.GetBindings())

	count, err := q.Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestQueryBuilder_WhereYear(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	count, err := conn.Table("posts").WhereYear("created_at", "2018").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)

	count, err = conn.Table("posts").WhereYear("created_at", 2018).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)

	count, err = conn.Table("posts").WhereYear("created_at", carbon.Parse("2018-01-02")).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestQueryBuilder_WhereYearWithInvalidOperator(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	q := conn.Table("posts").WhereYear("created_at", "? OR 1=1", "2018")
	assert.Equal(t, []any{"? OR 1=1"}, q.GetBindings())

	count, err := q.Count()
	require.NoError(t, err)
	assert.Equal(t, int64(0), count)
}

func TestQueryBuilder_OrWhereYear(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	count, err := conn.Table("posts").Where("id", 1).OrWhereYear("created_at", "2018").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	count, err = conn.Table("posts").Where("id", 1).OrWhereYear("created_at", 2018).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	count, err = conn.Table("posts").Where("id", 1).OrWhereYear("created_at", carbon.Parse("2018-01-02")).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
}

func TestQueryBuilder_OrWhereYearWithInvalidOperator(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	q := conn.Table("posts").Where("id", 1).OrWhereYear("created_at", "? OR 1=1", "2018")
	assert.Equal(t, []any{1, "? OR 1=1"}, q.GetBindings())

	count, err := q.Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestQueryBuilder_WhereTime(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	count, err := conn.Table("posts").WhereTime("created_at", "03:04:05").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)

	count, err = conn.Table("posts").WhereTime("created_at", carbon.Parse("2018-01-02 03:04:05")).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestQueryBuilder_WhereTimeWithInvalidOperator(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	q := conn.Table("posts").WhereTime("created_at", "? OR 1=1", "03:04:05")
	assert.Equal(t, []any{"? OR 1=1"}, q.GetBindings())

	count, err := q.Count()
	require.NoError(t, err)
	assert.Equal(t, int64(0), count)
}

func TestQueryBuilder_OrWhereTime(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	count, err := conn.Table("posts").Where("id", 1).OrWhereTime("created_at", "03:04:05").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	count, err = conn.Table("posts").Where("id", 1).OrWhereTime("created_at", carbon.Parse("2018-01-02 03:04:05")).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
}

func TestQueryBuilder_OrWhereTimeWithInvalidOperator(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	q := conn.Table("posts").Where("id", 1).OrWhereTime("created_at", "? OR 1=1", "03:04:05")
	assert.Equal(t, []any{1, "? OR 1=1"}, q.GetBindings())

	count, err := q.Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestQueryBuilder_WhereNested(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	count, err := conn.Table("posts").
		Where("content", "Lorem Ipsum.").
		WhereNested(func(q contractsdb.Query) contractsdb.Query {
			return q.Where("title", "Foo Post").OrWhere("title", "Bar Post")
		}).
		Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
}

func TestQueryBuilder_PaginateWithSpecificColumns(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	var rows []map[string]any
	var total int64
	require.NoError(t, conn.Table("posts").Select("title", "content").Paginate(1, 5, &rows, &total))
	assert.Equal(t, int64(2), total)
	assert.Equal(t, []map[string]any{
		{"title": "Foo Post", "content": "Lorem Ipsum."},
		{"title": "Bar Post", "content": "Lorem Ipsum."},
	}, rows)
}

func TestQueryBuilder_ChunkMap(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	conn.EnableQueryLog()
	conn.FlushQueryLog()

	results, err := conn.Table("posts").OrderBy("id").ChunkMap(1, func(row contractsdb.Row) (any, error) {
		var post qbPostRow
		if err := row.Scan(&post); err != nil {
			return nil, err
		}
		return post.Title, nil
	})
	require.NoError(t, err)

	require.Len(t, results, 2)
	assert.Equal(t, "Foo Post", results[0])
	assert.Equal(t, "Bar Post", results[1])
	assert.Len(t, conn.GetQueryLog(), 3)
}

func TestQueryBuilder_Pluck(t *testing.T) {
	conn := newQueryBuilderPostsDB(t)

	// Without SELECT override.
	var withoutSelect []string
	require.NoError(t, conn.Table("posts").Pluck("title", &withoutSelect))
	assert.Equal(t, []string{"Foo Post", "Bar Post"}, withoutSelect)

	// With SELECT override: Laravel's pluck extracts the named column even when an explicit select
	// list with multiple columns was already placed on the builder.
	var withSelect []string
	require.NoError(t, conn.Table("posts").Select("content", "id", "title").Pluck("title", &withSelect))
	assert.Equal(t, []string{"Foo Post", "Bar Post"}, withSelect)
}
