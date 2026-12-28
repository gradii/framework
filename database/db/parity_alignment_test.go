package db

import (
	"context"
	databasesql "database/sql"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsdb "github.com/gradii/framework/contracts/database/db"
	databasedriver "github.com/gradii/framework/database/driver"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/errors"
	mocksdb "github.com/gradii/framework/mocks/database/db"
	mocksdriver "github.com/gradii/framework/mocks/database/driver"
	mockslogger "github.com/gradii/framework/mocks/database/logger"
)

func TestTX2_RootBeginTransactionIsolatesStateWhileWithContextSharesSessionState(t *testing.T) {
	mockDriver := mocksdriver.NewDriver(t)
	mockDriver.EXPECT().Pool().Return(contractsdatabase.Pool{
		Writers: []contractsdatabase.Config{{Connection: "default", Driver: "sqlite"}},
	}).Maybe()
	mockDriver.EXPECT().Grammar().Return(nil).Maybe()

	rootDB, err := NewDB(context.Background(), nil, mysqlTestDriver{Driver: mockDriver}, nil, nil, nil)
	require.NoError(t, err)
	// Sticky on unisolated rootDB forks an isolated session and leaves rootDB untouched.
	stickySession := rootDB.Sticky(true).(*DB)
	assert.True(t, stickySession.isolated)
	assert.True(t, stickySession.state.sticky)
	assert.False(t, rootDB.isolated)
	assert.False(t, rootDB.state.sticky)

	// Configured sticky on unisolated rootDB propagates to BeginTransaction and WithContext.
	rootDB.state.sticky = true
	rootDB.state.serverVersion = func(context.Context) (string, error) { return "3.45.0", nil }
	rootDB.state.pretending = true

	// 1. Root BeginTransaction (!r.isolated) isolates tx.state from rootDB.state and sibling transactions.
	var wg sync.WaitGroup
	txStates := make([]*connectionState, 4)
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			tx, txErr := rootDB.BeginTransaction()
			require.NoError(t, txErr)
			concrete := tx.(*Tx)
			txStates[idx] = concrete.state
			concrete.state.mu.Lock()
			concrete.state.modified = idx%2 == 0
			concrete.state.total = time.Duration(idx+1) * time.Millisecond
			versionFn := concrete.state.serverVersion
			concrete.state.mu.Unlock()
			require.NotNil(t, versionFn)
			ver, verErr := versionFn(context.Background())
			require.NoError(t, verErr)
			assert.Equal(t, "3.45.0", ver)
			_ = tx.Rollback()
		}(i)
	}
	wg.Wait()

	assert.False(t, rootDB.HasModifiedRecords())
	assert.Zero(t, rootDB.TotalQueryDuration())
	for i := 0; i < 4; i++ {
		assert.NotSame(t, rootDB.state, txStates[i])
		for j := i + 1; j < 4; j++ {
			assert.NotSame(t, txStates[i], txStates[j])
		}
	}

	// 2. Explicit WithContext session (r.isolated == true) keeps tx.state == scoped.state so sticky
	// writes inside a transaction persist onto subsequent reads in the same request session.
	type ctxKey struct{}
	reqCtx := context.WithValue(context.Background(), ctxKey{}, "req-1")
	scoped := rootDB.WithContext(reqCtx)
	assert.Equal(t, reqCtx, scoped.Context())

	tx, err := scoped.BeginTransaction()
	require.NoError(t, err)
	assert.Equal(t, reqCtx, tx.Context())
	assert.Same(t, scoped.(*DB).state, tx.(*Tx).state)

	// Rebinding context on Tx and WriteConnection via WithContext / BindContext.
	subCtx := context.WithValue(context.Background(), ctxKey{}, "sub-ctx")
	reboundTx := contractsdb.BindContext(tx, subCtx)
	assert.Equal(t, subCtx, reboundTx.Context())
	assert.Equal(t, reqCtx, tx.Context())
	assert.Equal(t, context.Background(), contractsdb.BindContext(tx, nil).Context())

	wc, err := scoped.AcquireWriteConnection()
	require.NoError(t, err)
	defer func() { _ = wc.Close() }()
	assert.Equal(t, reqCtx, wc.Context())
	reboundWC := contractsdb.BindContext(wc, subCtx)
	assert.Equal(t, subCtx, reboundWC.Context())
	_, isWC := reboundWC.(contractsdb.WriteConnection)
	assert.True(t, isWC)
}

func TestJoinClause_TypedWhereInExistsAndWhereAllAnyNone(t *testing.T) {
	q := previewQuery()
	sub := previewQuery().From("roles").Select("user_id").Where("active", true)

	q.Join("posts", func(join contractsdb.JoinClause) contractsdb.JoinClause {
		return join.On("posts.user_id", "users.id").
			WhereIn("posts.status", []string{"published", "pinned"}).
			OrWhereIn("posts.author_id", sub).
			WhereNotIn("posts.category_id", []int{9, 10}).
			OrWhereNotIn("posts.editor_id", func(sq contractsdb.Query) contractsdb.Query {
				return sq.From("banned").Select("user_id")
			}).
			WhereExists(func(sq contractsdb.Query) contractsdb.Query {
				return sq.From("approvals").WhereColumn("approvals.post_id", "posts.id")
			}).
			WhereAny([]string{"posts.title", "posts.slug"}, "IN", []string{"a", "b"}).
			WhereAll([]string{"posts.score", "posts.rank"}, ">", 5).
			WhereNone([]string{"posts.tag", "posts.flag"}, "=", "spam")
	})

	assert.Equal(t,
		`select * from "users" inner join "posts" on "posts"."user_id" = "users"."id" and "posts"."status" in (?, ?) or "posts"."author_id" in (select "user_id" from "roles" where "active" = ?) and "posts"."category_id" not in (?, ?) or "posts"."editor_id" not in (select "user_id" from "banned") and exists (select * from "approvals" where "approvals"."post_id" = "posts"."id") and ("posts"."title" in (?, ?) or "posts"."slug" in (?, ?)) and ("posts"."score" > ? and "posts"."rank" > ?) and not ("posts"."tag" = ? or "posts"."flag" = ?)`,
		q.ToSql().Get(),
	)
	assert.Equal(t, []any{"published", "pinned", true, 9, 10, "a", "b", "a", "b", 5, 5, "spam", "spam"}, q.GetBindings())
}

func TestWhereNullSafeEqualsOnDBQuery(t *testing.T) {
	q := newDialectTestQuery(context.Background(), nil, nil, querybuilder.NewBaseGrammar(""), querybuilder.DialectPostgres, nil, "users", nil)
	sub := newDialectTestQuery(context.Background(), nil, nil, querybuilder.NewBaseGrammar(""), querybuilder.DialectPostgres, nil, "teams", nil).
		Select("lead_id").Where("active", true)

	q.WhereNullSafeEquals("team_lead_id", sub).
		OrWhereNullSafeEquals("fallback_id", 42)

	assert.Equal(t, `select * from "users" where "team_lead_id" is not distinct from (select "lead_id" from "teams" where "active" = $1) or "fallback_id" is not distinct from $2`, q.ToSql().Get())
	assert.Equal(t, []any{true, 42}, q.GetBindings())
}

func TestQ2_CountPreservesExpressionsAndHandlesErrNoRows(t *testing.T) {
	ctx := context.Background()
	readBuilder := mocksdb.NewBuilder(t)
	writeBuilder := mocksdb.NewBuilder(t)
	mockLog := mockslogger.NewLogger(t)

	t.Run("SelectRaw expression with bindings and alias", func(t *testing.T) {
		q := newDialectTestQuery(ctx, readBuilder, writeBuilder, querybuilder.NewBaseGrammar(""), querybuilder.DialectMySQL, mockLog, "users", nil)
		q.SelectRaw("CASE WHEN score > ? THEN id END as qualified_id", 10).Where("active", true)

		assert.Equal(t, `select count(CASE WHEN score > ? THEN id END) as aggregate from "users" where "active" = ?`, q.ToSql().Count())

		// CAST(x AS INT) keeps inner AS intact.
		qCast := newDialectTestQuery(ctx, readBuilder, writeBuilder, querybuilder.NewBaseGrammar(""), querybuilder.DialectMySQL, mockLog, "users", nil)
		qCast.SelectRaw("CAST(score AS SIGNED)")
		assert.Equal(t, `select count(CAST(score AS SIGNED)) as aggregate from "users"`, qCast.ToSql().Count())

		// SelectSub strips outer alias and preserves bindings.
		qSub := newDialectTestQuery(ctx, readBuilder, writeBuilder, querybuilder.NewBaseGrammar(""), querybuilder.DialectMySQL, mockLog, "users", nil)
		qSub.SelectSub(func(sub contractsdb.Query) contractsdb.Query {
			return sub.From("posts").Select("id").Where("published", true).Limit(1)
		}, "latest_post_id").Where("tenant_id", 3)

		wantSQL := `select count((select "id" from "posts" where "published" = ? limit 1)) as aggregate from "users" where "tenant_id" = ?`
		assert.Equal(t, wantSQL, qSub.ToSql().Count())

		readBuilder.EXPECT().GetContext(ctx, mock.Anything, wantSQL, true, 3).Run(func(_ context.Context, dest any, _ string, _ ...any) {
			*(dest.(*int64)) = 5
		}).Return(nil).Once()
		readBuilder.EXPECT().Explain(wantSQL, true, 3).Return(wantSQL).Once()
		mockLog.EXPECT().Trace(ctx, mock.Anything, wantSQL, int64(-1), nil).Return().Once()

		cnt, err := qSub.Count()
		require.NoError(t, err)
		assert.Equal(t, int64(5), cnt)
	})

	t.Run("grouped Count matching 0 rows (sql.ErrNoRows) returns 0, nil", func(t *testing.T) {
		q := newDialectTestQuery(ctx, readBuilder, writeBuilder, querybuilder.NewBaseGrammar(""), querybuilder.DialectMySQL, mockLog, "users", nil)
		q.GroupBy("role").Where("active", true)

		wantSQL := `select count(*) as aggregate from "users" where "active" = ? group by "role"`
		readBuilder.EXPECT().GetContext(ctx, mock.Anything, wantSQL, true).Return(databasesql.ErrNoRows).Once()
		readBuilder.EXPECT().Explain(wantSQL, true).Return(wantSQL).Once()
		mockLog.EXPECT().Trace(ctx, mock.Anything, wantSQL, int64(-1), nil).Return().Once()

		cnt, err := q.Count()
		require.NoError(t, err)
		assert.Equal(t, int64(0), cnt)
	})
}

func TestQ3_MapConditionsParenthesization(t *testing.T) {
	newQ := func() contractsdb.Query {
		return newDialectTestQuery(context.Background(), nil, nil, querybuilder.NewBaseGrammar(""), querybuilder.DialectMySQL, nil, "users", nil)
	}

	// Multi-key Where(map) groups in parentheses with deterministic key order and handles nil -> is null.
	q1 := newQ().Where("a", 1).Where(map[string]any{"c": 3, "b": 2, "deleted_at": nil})
	assert.Equal(t, `select * from "users" where "a" = ? and ("b" = ? and "c" = ? and "deleted_at" is null)`, q1.ToSql().Get())
	assert.Equal(t, []any{1, 2, 3}, q1.GetBindings())

	// OrWhere(map) matches Laravel Query\Builder::addArrayOfWheres with 'or'.
	q2 := newQ().Where("a", 1).OrWhere(map[string]any{"c": 3, "b": 2})
	assert.Equal(t, `select * from "users" where "a" = ? or ("b" = ? or "c" = ?)`, q2.ToSql().Get())
	assert.Equal(t, []any{1, 2, 3}, q2.GetBindings())

	// WhereNot(map) and OrWhereNot(map) wrap the whole map group in negation.
	q3 := newQ().Where("a", 1).WhereNot(map[string]any{"c": 3, "b": 2})
	assert.Equal(t, `select * from "users" where "a" = ? and not (("b" = ? and "c" = ?))`, q3.ToSql().Get())
	assert.Equal(t, []any{1, 2, 3}, q3.GetBindings())

	q4 := newQ().Where("a", 1).OrWhereNot(map[string]any{"c": 3, "b": 2})
	assert.Equal(t, `select * from "users" where "a" = ? or not (("b" = ? or "c" = ?))`, q4.ToSql().Get())
	assert.Equal(t, []any{1, 2, 3}, q4.GetBindings())

	// Subquery value inside map.
	q5 := newQ().Where(map[string]any{
		"role_id": func(sub contractsdb.Query) contractsdb.Query {
			return sub.From("roles").Select("id").Where("name", "admin")
		},
		"active": true,
	})
	assert.Equal(t, `select * from "users" where ("active" = ? and "role_id" = (select "id" from "roles" where "name" = ?))`, q5.ToSql().Get())
	assert.Equal(t, []any{true, "admin"}, q5.GetBindings())
}

func TestQ4_OrWhereAllAnyNoneSubqueriesAndInExpansion(t *testing.T) {
	newQ := func() contractsdb.Query {
		return newDialectTestQuery(context.Background(), nil, nil, querybuilder.NewBaseGrammar(""), querybuilder.DialectMySQL, nil, "users", nil)
	}

	qIn := newQ().Where("active", true).
		OrWhereAny([]string{"name", "email"}, "IN", []string{"a", "b"}).
		OrWhereAll([]string{"role", "dept"}, "IN", []string{"eng"}).
		OrWhereNone([]string{"tag", "flag"}, "IN", []string{"x", "y"})

	assert.Equal(t,
		`select * from "users" where "active" = ? or ("name" in (?, ?) or "email" in (?, ?)) or ("role" in (?) and "dept" in (?)) or not ("tag" in (?, ?) or "flag" in (?, ?))`,
		qIn.ToSql().Get(),
	)
	assert.Equal(t, []any{true, "a", "b", "a", "b", "eng", "eng", "x", "y", "x", "y"}, qIn.GetBindings())

	qSub := newQ().Where("active", true).
		OrWhereAny([]string{"primary_id", "backup_id"}, "=", func(sub contractsdb.Query) contractsdb.Query {
			return sub.From("admins").Select("id").Where("enabled", 1)
		})
	assert.Equal(t,
		`select * from "users" where "active" = ? or ("primary_id" = (select "id" from "admins" where "enabled" = ?) or "backup_id" = (select "id" from "admins" where "enabled" = ?))`,
		qSub.ToSql().Get(),
	)
	assert.Equal(t, []any{true, 1, 1}, qSub.GetBindings())
}

func TestQ5_InsertAndTruncateMarkStickyRecordsModifiedOnZeroRowsAffected(t *testing.T) {
	ctx := context.Background()
	zeroResult := &MockResult{}
	zeroResult.On("RowsAffected").Return(int64(0), nil)

	t.Run("Insert with 0 rows affected still sets sticky modified state", func(t *testing.T) {
		rawWriter := mocksdb.NewBuilder(t)
		mockLog := mockslogger.NewLogger(t)
		state := newConnectionState("default", querybuilder.DialectMySQL)
		state.sticky = true
		observedWriter := observeBuilder(rawWriter, state, false, nil)

		rawWriter.EXPECT().ExecContext(ctx, `insert into "users" ("name") values (?)`, "Alice").Return(zeroResult, nil).Once()
		rawWriter.EXPECT().Explain(`insert into "users" ("name") values (?)`, "Alice").Return(`insert into "users" ("name") values ('Alice')`).Once()
		mockLog.EXPECT().Trace(ctx, mock.Anything, `insert into "users" ("name") values ('Alice')`, int64(0), nil).Return().Once()

		q := NewQuery(ctx, observedWriter, observedWriter, querybuilder.NewBaseGrammar(""), querybuilder.DialectMySQL, mockLog, "users", nil)
		res, err := q.Insert(map[string]any{"name": "Alice"})
		require.NoError(t, err)
		assert.Equal(t, int64(0), res.RowsAffected)
		assert.True(t, state.useWriter())
	})

	t.Run("Truncate with 0 rows affected still sets sticky modified state", func(t *testing.T) {
		rawWriter := mocksdb.NewBuilder(t)
		mockLog := mockslogger.NewLogger(t)
		state := newConnectionState("default", querybuilder.DialectMySQL)
		state.sticky = true
		observedWriter := observeBuilder(rawWriter, state, false, nil)

		rawWriter.EXPECT().ExecContext(ctx, `truncate table "users"`).Return(zeroResult, nil).Once()
		rawWriter.EXPECT().Explain(`truncate table "users"`).Return(`truncate table "users"`).Once()
		mockLog.EXPECT().Trace(ctx, mock.Anything, `truncate table "users"`, int64(-1), nil).Return().Once()

		q := NewQuery(ctx, observedWriter, observedWriter, querybuilder.NewBaseGrammar(""), querybuilder.DialectMySQL, mockLog, "users", nil)
		require.NoError(t, q.Truncate())
		assert.True(t, state.useWriter())
	})
}

func TestQ9_1_HavingAndOrHavingNestedCallbacksAndRawRouting(t *testing.T) {
	q := previewQuery().GroupBy("dept", "role").
		Having(func(h contractsdb.Query) contractsdb.Query {
			return h.Having("dept", "eng").OrHaving("count(*) > ?", 5)
		}).
		OrHaving(func(h contractsdb.Query) {
			h.Having("role", "lead").Having("sum(score) >= ?", 100)
		}).
		OrHaving("count(*) > 1")

	assert.Equal(t,
		`select * from "users" group by "dept", "role" having ("dept" = ? or count(*) > ?) or ("role" = ? and sum(score) >= ?) or count(*) > 1`,
		q.ToSql().Get(),
	)
	assert.Equal(t, []any{"eng", 5, "lead", 100}, q.GetBindings())
}

func TestQ9_2_ValueAndSoleValueWithPreExistingMultiColumnSelect(t *testing.T) {
	ctx := context.Background()
	readBuilder := mocksdb.NewBuilder(t)
	writeBuilder := mocksdb.NewBuilder(t)
	mockLog := mockslogger.NewLogger(t)

	newSelectedQuery := func() contractsdb.Query {
		return NewQuery(ctx, readBuilder, writeBuilder, querybuilder.NewBaseGrammar(""), querybuilder.DialectMySQL, mockLog, "users", nil,
			databasedriver.QueryComponents{Grammar: querybuilder.NewBaseGrammar(""), Processor: querybuilder.NewProcessor(querybuilder.DialectMySQL)},
		).Select("id", "name")
	}

	t.Run("Value extracts target column when multi-column Select is active", func(t *testing.T) {
		sqlStr := `select "id", "name" from "users" limit 1`
		readBuilder.EXPECT().GetContext(ctx, mock.AnythingOfType("*map[string]interface {}"), sqlStr).Run(func(_ context.Context, dest any, _ string, _ ...any) {
			*(dest.(*map[string]any)) = map[string]any{"id": int64(7), "name": "Alice"}
		}).Return(nil).Once()
		readBuilder.EXPECT().Explain(sqlStr).Return(sqlStr).Once()
		mockLog.EXPECT().Trace(ctx, mock.Anything, sqlStr, int64(1), nil).Return().Once()

		var name string
		require.NoError(t, newSelectedQuery().Value("users.name", &name))
		assert.Equal(t, "Alice", name)

		// Missing row zeroes dest without error.
		readBuilder.EXPECT().GetContext(ctx, mock.AnythingOfType("*map[string]interface {}"), sqlStr).Return(databasesql.ErrNoRows).Once()
		readBuilder.EXPECT().Explain(sqlStr).Return(sqlStr).Once()
		mockLog.EXPECT().Trace(ctx, mock.Anything, sqlStr, int64(0), nil).Return().Once()

		name = "preset"
		require.NoError(t, newSelectedQuery().Value("name", &name))
		assert.Equal(t, "", name)
	})

	t.Run("SoleValue extracts target column and enforces 0/1/>1 semantics", func(t *testing.T) {
		sqlStr := `select "id", "name" from "users" limit 2`

		// Single row -> succeeds.
		readBuilder.EXPECT().SelectContext(ctx, mock.AnythingOfType("*[]map[string]interface {}"), sqlStr).Run(func(_ context.Context, dest any, _ string, _ ...any) {
			*(dest.(*[]map[string]any)) = []map[string]any{{"id": int64(1), "name": "Bob"}}
		}).Return(nil).Once()
		readBuilder.EXPECT().Explain(sqlStr).Return(sqlStr).Once()
		mockLog.EXPECT().Trace(ctx, mock.Anything, sqlStr, int64(1), nil).Return().Once()

		var name string
		require.NoError(t, newSelectedQuery().SoleValue("name", &name))
		assert.Equal(t, "Bob", name)

		// Zero rows -> QueryRecordsNotFound.
		readBuilder.EXPECT().SelectContext(ctx, mock.AnythingOfType("*[]map[string]interface {}"), sqlStr).Run(func(_ context.Context, dest any, _ string, _ ...any) {
			*(dest.(*[]map[string]any)) = []map[string]any{}
		}).Return(nil).Once()
		readBuilder.EXPECT().Explain(sqlStr).Return(sqlStr).Once()
		mockLog.EXPECT().Trace(ctx, mock.Anything, sqlStr, int64(0), nil).Return().Once()

		assert.ErrorIs(t, newSelectedQuery().SoleValue("name", &name), errors.QueryRecordsNotFound)

		// Multiple rows -> QueryMultipleRecordsFound.
		readBuilder.EXPECT().SelectContext(ctx, mock.AnythingOfType("*[]map[string]interface {}"), sqlStr).Run(func(_ context.Context, dest any, _ string, _ ...any) {
			*(dest.(*[]map[string]any)) = []map[string]any{{"id": int64(1), "name": "Bob"}, {"id": int64(2), "name": "Eve"}}
		}).Return(nil).Once()
		readBuilder.EXPECT().Explain(sqlStr).Return(sqlStr).Once()
		mockLog.EXPECT().Trace(ctx, mock.Anything, sqlStr, int64(2), nil).Return().Once()

		assert.ErrorIs(t, newSelectedQuery().SoleValue("name", &name), errors.QueryMultipleRecordsFound)
	})
}

func TestQ9_6_ToSqlAndToRawSqlNeverMutateReceiver(t *testing.T) {
	q := previewQuery()
	q.Where("active", true)

	assert.Equal(t, `select * from "users" where "active" = ? limit 1`, q.ToSql().First())
	assert.Equal(t, `select * from "users" where "active" = 1 limit 1`, q.ToRawSql().First())
	assert.Nil(t, q.GetLimit(), "ToSql().First() must not set Limit(1) on receiver")

	assert.Equal(t,
		`insert into "users" ("name") select "name" from "archived_users" where "ok" = ?`,
		q.ToSql().InsertUsing([]string{"name"}, func(sub contractsdb.Query) contractsdb.Query {
			return sub.From("archived_users").Select("name").Where("ok", 1)
		}),
	)
	assert.Equal(t, `update "users" set "votes" = "votes" + 2, "tag" = ? where "active" = ?`,
		q.ToSql().IncrementEach(map[string]any{"votes": 2}, map[string]any{"tag": "hot"}))
	assert.Equal(t, `update "users" set "votes" = "votes" - 1 where "active" = ?`,
		q.ToSql().DecrementEach(map[string]any{"votes": 1}))

	// Receiver query must still compile its original SELECT without limit or residual write state.
	assert.Equal(t, `select * from "users" where "active" = ?`, q.ToSql().Get())
	assert.Equal(t, []any{true}, q.GetBindings())
	assert.Nil(t, q.builder.UpdateValues())
}
