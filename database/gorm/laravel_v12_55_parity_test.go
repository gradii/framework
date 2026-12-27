package gorm

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsconfig "github.com/gradii/framework/contracts/config"
	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
)

// ---------------------------------------------------------------------------
// Thread-safe recording SQL transport for v12.55.1 parity tests
// ---------------------------------------------------------------------------

type parityStmt struct {
	sql  string
	args []any
}

type parityRecorder struct {
	mu           sync.Mutex
	statements   []parityStmt
	rowsAffected func(sql string, args []any) int64
	failExec     func(sql string, args []any) error
	queryRows    func(sql string, args []any) ([]string, [][]driver.Value)
}

func (r *parityRecorder) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.statements = nil
}

func (r *parityRecorder) snapshot() []parityStmt {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]parityStmt, len(r.statements))
	copy(out, r.statements)
	return out
}

type parityTx struct{}

func (parityTx) Commit() error   { return nil }
func (parityTx) Rollback() error { return nil }

type parityExecResult struct {
	affected int64
}

func (parityExecResult) LastInsertId() (int64, error) { return 1, nil }
func (r parityExecResult) RowsAffected() (int64, error) {
	return r.affected, nil
}

type parityDriverConn struct {
	rec *parityRecorder
}

func (c *parityDriverConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *parityDriverConn) Close() error                        { return nil }
func (c *parityDriverConn) Begin() (driver.Tx, error)           { return parityTx{}, nil }
func (c *parityDriverConn) BeginTx(context.Context, driver.TxOptions) (driver.Tx, error) {
	return parityTx{}, nil
}

func (c *parityDriverConn) ExecContext(_ context.Context, query string, named []driver.NamedValue) (driver.Result, error) {
	args := make([]any, len(named))
	for i, nv := range named {
		args[i] = nv.Value
	}

	c.rec.mu.Lock()
	c.rec.statements = append(c.rec.statements, parityStmt{sql: query, args: args})
	failFn := c.rec.failExec
	affectedFn := c.rec.rowsAffected
	c.rec.mu.Unlock()

	if failFn != nil {
		if err := failFn(query, args); err != nil {
			return nil, err
		}
	}
	affected := int64(1)
	if affectedFn != nil {
		affected = affectedFn(query, args)
	}
	return parityExecResult{affected: affected}, nil
}

func (c *parityDriverConn) QueryContext(_ context.Context, query string, named []driver.NamedValue) (driver.Rows, error) {
	args := make([]any, len(named))
	for i, nv := range named {
		args[i] = nv.Value
	}

	c.rec.mu.Lock()
	c.rec.statements = append(c.rec.statements, parityStmt{sql: query, args: args})
	qFn := c.rec.queryRows
	c.rec.mu.Unlock()

	if qFn != nil {
		if cols, data := qFn(query, args); len(cols) > 0 {
			return &paritySliceRows{cols: cols, rows: data}, nil
		}
	}
	return &paritySliceRows{cols: []string{"id"}}, nil
}

type paritySliceRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *paritySliceRows) Columns() []string { return r.cols }
func (r *paritySliceRows) Close() error      { return nil }
func (r *paritySliceRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

type parityConnector struct {
	rec *parityRecorder
}

func (c parityConnector) Connect(context.Context) (driver.Conn, error) {
	return &parityDriverConn{rec: c.rec}, nil
}
func (c parityConnector) Driver() driver.Driver { return nil }

type parityEngineStub struct {
	base *OrmBuilder
}

func (e *parityEngineStub) Config() contractsdatabase.Config              { return e.base.dbConfig }
func (e *parityEngineStub) Connection(string) contractsorm.Engine         { return e }
func (e *parityEngineStub) DB() (*sql.DB, error)                          { return e.base.writer, nil }
func (e *parityEngineStub) Factory() contractsorm.Factory                 { return nil }
func (e *parityEngineStub) DatabaseName() string                          { return "test" }
func (e *parityEngineStub) Name() string                                  { return e.base.dbConfig.Connection }
func (e *parityEngineStub) Related(p any, r string) contractsorm.RelationQuery {
	return e.NewQuery().Related(p, r)
}
//nolint:staticcheck // Required to satisfy contractsorm.Engine in test stub.
func (e *parityEngineStub) Relation(p any, r string) contractsorm.RelationWriter {
	return e.NewQuery().Relation(p, r) //nolint:staticcheck
}
func (e *parityEngineStub) Observe(model any, observer contractsorm.Observer) {
	e.base.Observe(model, observer)
}
func (e *parityEngineStub) NewQuery() contractsorm.EngineQuery              { return e.base.NewSessionQuery() }
func (e *parityEngineStub) Fresh()                                          {}
func (e *parityEngineStub) SetQuery(contractsorm.EngineQuery)               {}
func (e *parityEngineStub) Transaction(fn func(contractsorm.EngineQuery) error) error {
	tx, err := e.NewQuery().BeginTransaction()
	if err != nil {
		return err
	}
	if err := fn(tx); err != nil {
		_ = tx.Rollback()
		return err
	}
	return tx.Commit()
}
func (e *parityEngineStub) WithContext(context.Context) contractsorm.Engine { return e }

type pObserverNoop struct{}

func (pObserverNoop) Retrieved(contractsorm.Event) error     { return nil }
func (pObserverNoop) Creating(contractsorm.Event) error      { return nil }
func (pObserverNoop) Created(contractsorm.Event) error       { return nil }
func (pObserverNoop) Updating(contractsorm.Event) error      { return nil }
func (pObserverNoop) Updated(contractsorm.Event) error       { return nil }
func (pObserverNoop) Saving(contractsorm.Event) error        { return nil }
func (pObserverNoop) Saved(contractsorm.Event) error         { return nil }
func (pObserverNoop) Deleting(contractsorm.Event) error      { return nil }
func (pObserverNoop) Deleted(contractsorm.Event) error       { return nil }
func (pObserverNoop) ForceDeleting(contractsorm.Event) error { return nil }
func (pObserverNoop) ForceDeleted(contractsorm.Event) error  { return nil }
func (pObserverNoop) Restoring(contractsorm.Event) error     { return nil }
func (pObserverNoop) Restored(contractsorm.Event) error      { return nil }

func newParityEnv(t *testing.T) (*OrmBuilder, *contractsorm.Orm, *parityRecorder) {
	t.Helper()
	q, _ := newR2Builder(t, "sqlite", "sqlite")
	rec := &parityRecorder{}
	db := sql.OpenDB(parityConnector{rec: rec})
	t.Cleanup(func() { _ = db.Close() })
	builder := NewOrmBuilder(context.Background(), nil, q.dbConfig, db, nil, nil, nil, nil, nil, q.components)
	ormHandle := contractsorm.Wrap(&parityEngineStub{base: builder})
	return builder, ormHandle, rec
}

// ---------------------------------------------------------------------------
// Fixtures for Part A, Part B, and Part C tests
// ---------------------------------------------------------------------------

type pGrandOwner struct {
	databaseorm.Timestamps
	ID   uint   `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
}

func (pGrandOwner) TableName() string { return "p_grand_owners" }

type pOwner struct {
	databaseorm.Timestamps
	ID           uint         `gorm:"column:id;primaryKey"`
	GrandOwnerID uint         `gorm:"column:grand_owner_id"`
	Name         string       `gorm:"column:name"`
	GrandOwner   *pGrandOwner `gorm:"-"`
}

func (pOwner) TableName() string { return "p_owners" }

func (pOwner) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"GrandOwner": contractsorm.BelongsTo{
			Related:    &pGrandOwner{},
			ForeignKey: "grand_owner_id",
			OwnerKey:   "id",
			Touches:    true,
		},
	}
}

type pChild struct {
	databaseorm.Timestamps
	ID      uint    `gorm:"column:id;primaryKey"`
	OwnerID uint    `gorm:"column:owner_id"`
	Title   string  `gorm:"column:title"`
	Owner   *pOwner `gorm:"-"`
}

func (pChild) TableName() string { return "p_children" }

func (pChild) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Owner": contractsorm.BelongsTo{
			Related:    &pOwner{},
			ForeignKey: "owner_id",
			OwnerKey:   "id",
			Touches:    true,
		},
	}
}

// PART A (TX-1): Session-scoped WithoutTouching & WithoutTouchingOn across Orm, Tx, Query[T],
// RelationQuery, Timestamps-only models (no orm.Model embed), and concurrent goroutines.
func TestParity_TX1_SessionScopedWithoutTouchingAndConcurrency(t *testing.T) {
	builder, ormHandle, rec := newParityEnv(t)

	t.Run("Orm, Query[T], and Tx handles remain immutable and suppress touching on Timestamps-only models", func(t *testing.T) {
		noTouchOrm := ormHandle.WithoutTouching()
		selectiveOrm := ormHandle.WithoutTouchingOn([]any{&pOwner{}})

		rec.reset()
		child1 := &pChild{ID: 10, OwnerID: 2, Title: "quiet", Owner: &pOwner{ID: 2, GrandOwnerID: 9, GrandOwner: &pGrandOwner{ID: 9}}}
		require.NoError(t, noTouchOrm.Query[pChild]().Save(child1))
		for _, st := range rec.snapshot() {
			assert.NotContains(t, st.sql, `"p_owners"`, "WithoutTouching must suppress p_owners touch")
			assert.NotContains(t, st.sql, `"p_grand_owners"`, "WithoutTouching must suppress p_grand_owners touch")
		}

		// Original ormHandle must NOT have been mutated by WithoutTouching() or WithoutTouchingOn().
		rec.reset()
		child2 := &pChild{ID: 11, OwnerID: 2, Title: "loud", Owner: &pOwner{ID: 2, GrandOwnerID: 9, GrandOwner: &pGrandOwner{ID: 9}}}
		require.NoError(t, ormHandle.Query[pChild]().Save(child2))
		stmts := rec.snapshot()
		var touchedOwner, touchedGrand bool
		for _, st := range stmts {
			if strings.Contains(st.sql, `update "p_owners"`) {
				touchedOwner = true
			}
			if strings.Contains(st.sql, `update "p_grand_owners"`) {
				touchedGrand = true
			}
		}
		assert.True(t, touchedOwner, "original Orm handle must still touch p_owners")
		assert.True(t, touchedGrand, "original Orm handle must still touch p_grand_owners")

		// WithoutTouchingOn([]any{&pOwner{}}) skips p_owners touch while walking through to p_grand_owners.
		rec.reset()
		child3 := &pChild{ID: 12, OwnerID: 2, Title: "selective", Owner: &pOwner{ID: 2, GrandOwnerID: 9, GrandOwner: &pGrandOwner{ID: 9}}}
		require.NoError(t, selectiveOrm.Query[pChild]().Save(child3))
		touchedOwner, touchedGrand = false, false
		for _, st := range rec.snapshot() {
			if strings.Contains(st.sql, `update "p_owners"`) {
				touchedOwner = true
			}
			if strings.Contains(st.sql, `update "p_grand_owners"`) {
				touchedGrand = true
			}
		}
		assert.False(t, touchedOwner, "p_owners is ignored in WithoutTouchingOn")
		assert.True(t, touchedGrand, "p_grand_owners is not ignored and still receives recursive touch")

		// Query[T] immutability
		baseQ := ormHandle.Query[pChild]()
		quietQ := baseQ.WithoutTouching()
		rec.reset()
		require.NoError(t, quietQ.Save(&pChild{ID: 13, OwnerID: 2, Title: "q1", Owner: &pOwner{ID: 2}}))
		for _, st := range rec.snapshot() {
			assert.NotContains(t, st.sql, `update "p_owners"`)
		}
		rec.reset()
		require.NoError(t, baseQ.Save(&pChild{ID: 14, OwnerID: 2, Title: "q2", Owner: &pOwner{ID: 2}}))
		touchedOwner = false
		for _, st := range rec.snapshot() {
			if strings.Contains(st.sql, `update "p_owners"`) {
				touchedOwner = true
			}
		}
		assert.True(t, touchedOwner, "base Query[T] must remain untouched after deriving quietQ")

		// Tx immutability
		tx, err := ormHandle.BeginTransaction()
		require.NoError(t, err)
		defer func() { _ = tx.Rollback() }()
		quietTx := tx.WithoutTouching()

		rec.reset()
		require.NoError(t, quietTx.Query[pChild]().Save(&pChild{ID: 15, OwnerID: 2, Title: "txQuiet", Owner: &pOwner{ID: 2}}))
		for _, st := range rec.snapshot() {
			assert.NotContains(t, st.sql, `update "p_owners"`)
		}
		rec.reset()
		require.NoError(t, tx.Query[pChild]().Save(&pChild{ID: 16, OwnerID: 2, Title: "txLoud", Owner: &pOwner{ID: 2}}))
		touchedOwner = false
		for _, st := range rec.snapshot() {
			if strings.Contains(st.sql, `update "p_owners"`) {
				touchedOwner = true
			}
		}
		assert.True(t, touchedOwner, "original Tx must remain untouched after deriving quietTx")
	})

	t.Run("concurrent goroutine isolation without cross-talk", func(t *testing.T) {
		_ = builder
		const workers = 24
		var wg sync.WaitGroup
		wg.Add(workers * 2)

		for i := range workers {
			go func(idx int) {
				defer wg.Done()
				_, localOrm, localRec := newParityEnv(t)
				c := &pChild{ID: uint(100 + idx), OwnerID: 5, Title: "quiet", Owner: &pOwner{ID: 5}}
				require.NoError(t, localOrm.WithoutTouching().Query[pChild]().Save(c))
				for _, st := range localRec.snapshot() {
					assert.NotContains(t, st.sql, `update "p_owners"`)
				}
			}(i)

			go func(idx int) {
				defer wg.Done()
				_, localOrm, localRec := newParityEnv(t)
				c := &pChild{ID: uint(200 + idx), OwnerID: 5, Title: "loud", Owner: &pOwner{ID: 5}}
				require.NoError(t, localOrm.Query[pChild]().Save(c))
				var touched bool
				for _, st := range localRec.snapshot() {
					if strings.Contains(st.sql, `update "p_owners"`) {
						touched = true
					}
				}
				assert.True(t, touched)
			}(i)
		}
		wg.Wait()
	})
}

// PART A (TX-3): Intra-transaction numbered savepoints and retry dest reset.
type pUniqueItem struct {
	ID        uint   `gorm:"column:id;primaryKey"`
	Email     string `gorm:"column:email"`
	Secret    string `gorm:"column:secret"`
	Transient string `gorm:"-"`
}

func (pUniqueItem) TableName() string { return "p_unique_items" }

type pNestedSavepointObserver struct {
	pObserverNoop
	fireNested func() error
}

func (o *pNestedSavepointObserver) Creating(contractsorm.Event) error {
	if o.fireNested != nil {
		return o.fireNested()
	}
	return nil
}

func TestParity_TX3_NumberedSavepointsAndRetryDestReset(t *testing.T) {
	builder, _, rec := newParityEnv(t)

	txEq, err := builder.BeginTransaction()
	require.NoError(t, err)
	txBuilder := txEq.(*OrmBuilder)

	nestedFired := false
	obs := &pNestedSavepointObserver{}
	obs.fireNested = func() error {
		if nestedFired {
			return nil
		}
		nestedFired = true
		nestedItem := &pUniqueItem{}
		return txBuilder.NewSessionQuery().CreateOrFirst(nestedItem, map[string]any{"email": "nested@example.com"})
	}
	txBuilder.Observe(&pUniqueItem{}, obs)

	rec.failExec = func(sqlStr string, args []any) error {
		if strings.Contains(sqlStr, `insert into "p_unique_items"`) {
			for _, a := range args {
				if a == "outer@example.com" {
					return errors.New("UNIQUE constraint failed: p_unique_items.email")
				}
			}
		}
		return nil
	}
	rec.queryRows = func(sqlStr string, _ []any) ([]string, [][]driver.Value) {
		if strings.Contains(sqlStr, `from "p_unique_items"`) {
			return []string{"id", "email"}, [][]driver.Value{{int64(77), "outer@example.com"}}
		}
		return nil, nil
	}

	rec.reset()
	dest := &pUniqueItem{Transient: "must-be-cleared", Secret: "stale-secret"}
	err = txBuilder.CreateOrFirst(dest, map[string]any{"email": "outer@example.com"}, map[string]any{"secret": "failed-insert-secret"})
	require.NoError(t, err)

	// Verify numbered savepoints trans2 (outer) and trans3 (nested inside Creating observer)!
	var savepointSQLs []string
	for _, st := range rec.snapshot() {
		if strings.Contains(strings.ToUpper(st.sql), "SAVEPOINT") {
			savepointSQLs = append(savepointSQLs, st.sql)
		}
	}
	assert.Equal(t, []string{
		"SAVEPOINT trans2",
		"SAVEPOINT trans3",
		"ROLLBACK TO SAVEPOINT trans2",
	}, savepointSQLs)

	// Verify dest struct was reset before the unique-violation re-read!
	assert.Equal(t, uint(77), dest.ID)
	assert.Equal(t, "outer@example.com", dest.Email)
	assert.Empty(t, dest.Secret, "unselected column from failed insert must be cleared on retry")
	assert.Empty(t, dest.Transient, "transient gorm:\"-\" field must be cleared on retry")
}

// PART B (E-1, E-2, E-9.1): Save(&model) insert-vs-update lock, HasUuids before Creating, and unscoped keyed Save.
type pUuidArticle struct {
	databaseorm.SoftDeletes
	ID     string `gorm:"column:id;primaryKey"`
	Title  string `gorm:"column:title"`
	Tenant string `gorm:"column:tenant"`
}

func (pUuidArticle) TableName() string      { return "p_uuid_articles" }
func (pUuidArticle) UsesUniqueIds() bool    { return true }
func (pUuidArticle) UniqueIds() []string    { return []string{"id"} }
func (*pUuidArticle) NewUniqueId() string   { return "uuid-generated-123" }
func (pUuidArticle) GlobalScopes() map[string]func(contractsorm.EngineQuery) contractsorm.EngineQuery {
	return map[string]func(contractsorm.EngineQuery) contractsorm.EngineQuery{
		"tenant": func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("tenant", "acme")
		},
	}
}

type pUuidCreatingObserver struct {
	pObserverNoop
	seenIDInCreating string
}

func (o *pUuidCreatingObserver) Creating(e contractsorm.Event) error {
	if v := e.GetAttribute("id"); v != nil {
		o.seenIDInCreating, _ = v.(string)
	}
	return nil
}

func TestParity_E1_E2_E91_SaveInsertLockHasUuidsAndUnscopedKeyedUpdate(t *testing.T) {
	builder, _, rec := newParityEnv(t)
	obs := &pUuidCreatingObserver{}
	builder.Observe(&pUuidArticle{}, obs)

	t.Run("Save on fresh HasUuids model generates UUID before Creating and runs INSERT (not UPDATE)", func(t *testing.T) {
		rec.reset()
		article := &pUuidArticle{Title: "Hello"}
		require.NoError(t, builder.NewSessionQuery().Save(article))

		assert.Equal(t, "uuid-generated-123", article.ID)
		assert.Equal(t, "uuid-generated-123", obs.seenIDInCreating, "UUID must be populated before EventCreating")
		stmts := rec.snapshot()
		require.Len(t, stmts, 1)
		assert.Contains(t, stmts[0].sql, `insert into "p_uuid_articles"`)
	})

	t.Run("Model(&pUuidArticle{}).Create(map[string]any) populates unique ID", func(t *testing.T) {
		rec.reset()
		payload := map[string]any{"title": "MapCreate"}
		require.NoError(t, builder.NewSessionQuery().Model(&pUuidArticle{}).Create(payload))
		assert.Equal(t, "uuid-generated-123", payload["id"])
		stmts := rec.snapshot()
		require.Len(t, stmts, 1)
		assert.Contains(t, stmts[0].sql, `insert into "p_uuid_articles"`)
	})

	t.Run("Save on trashed keyed model runs unscoped UPDATE without SoftDeletingScope or GlobalScopes", func(t *testing.T) {
		rec.reset()
		trashed := &pUuidArticle{ID: "existing-id", Title: "Updated Trashed"}
		_ = trashed.DeletedAt.Scan(time.Now())
		require.NoError(t, builder.NewSessionQuery().Save(trashed))

		stmts := rec.snapshot()
		require.Len(t, stmts, 1)
		assert.Contains(t, stmts[0].sql, `update "p_uuid_articles"`)
		assert.NotContains(t, stmts[0].sql, `"deleted_at" is null`, "keyed Save must not append deleted_at IS NULL")
		assert.NotContains(t, stmts[0].sql, "tenant", "keyed Save must not append mounted GlobalScopes")
	})
}

// PART B (E-3, E-4, E-8.2): CursorPaginate full Eloquent & BelongsToMany pivot parity + Refresh/Load clearing nil to-one pointer + EventRetrieved on slices/Sole/Cursor.
type pRolePivot struct {
	TeamID int `gorm:"column:team_id"`
}

func (pRolePivot) TableName() string { return "p_cursor_role_user" }

type pCursorRole struct {
	ID    uint       `gorm:"column:id;primaryKey"`
	Name  string     `gorm:"column:name"`
	Pivot pRolePivot `gorm:"-"`
}

func (pCursorRole) TableName() string { return "p_cursor_roles" }

type pCursorUser struct {
	ID       uint           `gorm:"column:id;primaryKey"`
	AuthorID uint           `gorm:"column:author_id"`
	Name     string         `gorm:"column:name"`
	Author   *pGrandOwner   `gorm:"-"`
	Roles    []*pCursorRole `gorm:"-"`
}

func (pCursorUser) TableName() string { return "p_cursor_users" }

func (pCursorUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Author": contractsorm.BelongsTo{Related: &pGrandOwner{}, ForeignKey: "author_id", OwnerKey: "id"},
		"Roles": contractsorm.Many2Many{
			Related:         &pCursorRole{},
			Table:           "p_cursor_role_user",
			ForeignPivotKey: "user_id",
			RelatedPivotKey: "role_id",
		},
	}
}

type pRetrievedCountObserver struct {
	pObserverNoop
	count int
}

func (o *pRetrievedCountObserver) Retrieved(contractsorm.Event) error {
	o.count++
	return nil
}

func TestParity_E3_E4_E82_CursorPaginateEagerClearAndEventRetrieved(t *testing.T) {
	builder, _, rec := newParityEnv(t)

	roleRetrieved := &pRetrievedCountObserver{}
	userRetrieved := &pRetrievedCountObserver{}
	builder.Observe(&pCursorRole{}, roleRetrieved)
	builder.Observe(&pCursorUser{}, userRetrieved)

	t.Run("CursorPaginate defaults perPage=15, adds PK ASC order, projects pivot_*, fires EventRetrieved and AfterQuery", func(t *testing.T) {
		rec.queryRows = func(sqlStr string, _ []any) ([]string, [][]driver.Value) {
			if strings.Contains(sqlStr, `from "p_cursor_roles"`) {
				return []string{"id", "name", "pivot_user_id", "pivot_role_id", "pivot_team_id"}, [][]driver.Value{
					{int64(3), "Admin", int64(1), int64(3), int64(42)},
				}
			}
			return nil, nil
		}

		parent := &pCursorUser{ID: 1}
		rawRel := builder.NewSessionQuery().Related(parent, "Roles")
		require.NoError(t, builderErrOf(rawRel))
		rel := rawRel.(contractsorm.Many2ManyRelation).WithPivot("team_id")

		afterQueryRan := false
		var roles []*pCursorRole
		page, err := rel.AfterQuery(func(dest any) error {
			afterQueryRan = true
			items := dest.(*[]*pCursorRole)
			(*items)[0].Name += "!"
			return nil
		}).CursorPaginate(0, "", &roles)
		require.NoError(t, err)
		assert.Empty(t, page.NextCursor)

		stmts := rec.snapshot()
		require.NotEmpty(t, stmts)
		assert.Contains(t, stmts[0].sql, `as "pivot_team_id"`)
		assert.Contains(t, stmts[0].sql, `order by "p_cursor_roles"."id" asc`)
		assert.Contains(t, stmts[0].sql, `limit 16`, "default perPage=15 fetches perPage+1=16")

		require.Len(t, roles, 1)
		assert.Equal(t, "Admin!", roles[0].Name)
		assert.Equal(t, 42, roles[0].Pivot.TeamID)
		assert.True(t, afterQueryRan)
		assert.Equal(t, 1, roleRetrieved.count)
	})

	t.Run("Load and Refresh clear stale to-one relation pointer when FK becomes zero", func(t *testing.T) {
		rec.queryRows = func(sqlStr string, _ []any) ([]string, [][]driver.Value) {
			if strings.Contains(sqlStr, `from "p_cursor_users"`) {
				return []string{"id", "author_id", "name"}, [][]driver.Value{{int64(1), int64(0), "Orphan"}}
			}
			return nil, nil
		}

		user := &pCursorUser{ID: 1, AuthorID: 0, Author: &pGrandOwner{ID: 99, Name: "Stale"}}
		require.NoError(t, builder.NewSessionQuery().Load(user, "Author"))
		assert.Nil(t, user.Author, "Load must clear stale non-nil BelongsTo pointer when FK is zero")

		user2 := &pCursorUser{ID: 1, AuthorID: 99, Author: &pGrandOwner{ID: 99, Name: "Stale"}}
		require.NoError(t, builder.NewSessionQuery().With("Author").Refresh(user2))
		assert.Equal(t, uint(0), user2.AuthorID)
		assert.Nil(t, user2.Author, "Refresh must clear stale non-nil BelongsTo pointer when refreshed FK is zero")
	})

	t.Run("EventRetrieved fires per hydrated model on Get(&slice), once on Sole, and on Cursor Row.Scan", func(t *testing.T) {
		userRetrieved.count = 0
		rec.queryRows = func(sqlStr string, _ []any) ([]string, [][]driver.Value) {
			if strings.Contains(sqlStr, `from "p_cursor_users"`) {
				return []string{"id", "author_id", "name"}, [][]driver.Value{
					{int64(1), int64(0), "A"},
					{int64(2), int64(0), "B"},
				}
			}
			return nil, nil
		}

		var list []pCursorUser
		require.NoError(t, builder.NewSessionQuery().Get(&list))
		assert.Equal(t, 2, userRetrieved.count, "Get(&slice) must fire EventRetrieved for each hydrated model")

		// Sole fires once on single row
		userRetrieved.count = 0
		rec.queryRows = func(sqlStr string, _ []any) ([]string, [][]driver.Value) {
			return []string{"id", "author_id", "name"}, [][]driver.Value{{int64(1), int64(0), "Only"}}
		}
		var single pCursorUser
		require.NoError(t, builder.NewSessionQuery().Sole(&single))
		assert.Equal(t, 1, userRetrieved.count, "Sole must fire EventRetrieved exactly once")

		// Cursor Row.Scan fires EventRetrieved and AfterQuery
		userRetrieved.count = 0
		afterCursor := 0
		rowsCh := builder.NewSessionQuery().Model(&pCursorUser{}).AfterQuery(func(dest any) error {
			afterCursor++
			return nil
		}).Cursor()
		for row := range rowsCh {
			require.NoError(t, row.Err())
			var scanned pCursorUser
			require.NoError(t, row.Scan(&scanned))
		}
		assert.Equal(t, 1, userRetrieved.count, "Cursor Row.Scan must fire EventRetrieved")
		assert.Equal(t, 1, afterCursor, "Cursor Row.Scan must invoke AfterQuery")
	})
}

// PART B (E-5, E-6, E-9.5): Event.SetAttribute on embedded structs / zero values / map dedup,
// Update("is_admin", false) IsDirty/GetAttribute, and DefaultAttributes < WithAttributes < caller values.
type pEmbedBase struct {
	Nickname string `gorm:"column:nickname"`
}

type pDefaultAccount struct {
	pEmbedBase
	ID      uint   `gorm:"column:id;primaryKey"`
	Role    string `gorm:"column:role"`
	Active  bool   `gorm:"column:active"`
	Credits int    `gorm:"column:credits"`
}

func (pDefaultAccount) TableName() string { return "p_default_accounts" }

func (pDefaultAccount) DefaultAttributes() map[string]any {
	return map[string]any{
		"role":    "member",
		"active":  true,
		"credits": 100,
	}
}

type pAccountObserver struct {
	pObserverNoop
	onCreating func(contractsorm.Event) error
	onUpdating func(contractsorm.Event) error
}

func (o *pAccountObserver) Creating(e contractsorm.Event) error {
	if o.onCreating != nil {
		return o.onCreating(e)
	}
	return nil
}

func (o *pAccountObserver) Updating(e contractsorm.Event) error {
	if o.onUpdating != nil {
		return o.onUpdating(e)
	}
	return nil
}

func TestParity_E5_E6_E95_EventAttributesAndWithAttributesPrecedence(t *testing.T) {
	builder, _, rec := newParityEnv(t)
	obs := &pAccountObserver{}
	builder.Observe(&pDefaultAccount{}, obs)

	t.Run("DefaultAttributes < WithAttributes (including zero false/0) < caller attributes", func(t *testing.T) {
		obs.onCreating = func(e contractsorm.Event) error {
			e.SetAttribute("nickname", "embed-nick")
			e.SetAttribute("credits", 0) // clear non-zero value to zero in observer!
			return nil
		}
		defer func() { obs.onCreating = nil }()

		rec.reset()
		acc := &pDefaultAccount{Credits: 50}
		q := builder.NewSessionQuery().WithAttributes(map[string]any{"active": false, "role": "guest"})
		require.NoError(t, q.Create(acc))

		assert.Equal(t, "embed-nick", acc.Nickname)
		assert.Equal(t, "guest", acc.Role)
		assert.False(t, acc.Active, "zero-valued false from WithAttributes must override DefaultAttributes true")
		assert.Equal(t, 0, acc.Credits, "Event.SetAttribute zero value must clear field and persist")

		stmts := rec.snapshot()
		require.Len(t, stmts, 1)
		assert.Contains(t, stmts[0].sql, `"active"`, "zero-valued WithAttributes column must appear in INSERT")
		assert.Contains(t, stmts[0].sql, `"credits"`, "zero-valued Event.SetAttribute column must appear in INSERT")
	})

	t.Run("Update with false marks column dirty and Event.SetAttribute deduplicates map column keys", func(t *testing.T) {
		var sawDirty bool
		var sawAttr any
		obs.onUpdating = func(e contractsorm.Event) error {
			sawDirty = e.IsDirty("active")
			sawAttr = e.GetAttribute("active")
			e.SetAttribute("Role", "admin")
			return nil
		}
		defer func() { obs.onUpdating = nil }()

		rec.reset()
		payload := map[string]any{"active": false, "role": "user"}
		_, err := builder.NewSessionQuery().Model(&pDefaultAccount{ID: 5, Active: true, Role: "member"}).Update(payload)
		require.NoError(t, err)
		assert.True(t, sawDirty, "Update(\"active\", false) must report IsDirty(\"active\") == true")
		assert.Equal(t, false, sawAttr, "GetAttribute(\"active\") must return false")
		assert.Len(t, payload, 2, "SetAttribute(\"Role\", ...) on map with \"role\" must replace duplicate DB column key")
	})
}

// PART B (E-7, E-8.1, E-9.2, E-9.4): SoftDeletes WithTrashed().Delete(), joined soft-delete qualification,
// ForceDelete event sequence, Delete in-memory DeletedAt sync, Restore(&m) full lifecycle vs mass Restore(),
// and DispatchesEvents + multi-Observer ordering.
type pSoftPost struct {
	databaseorm.Timestamps
	databaseorm.SoftDeletes
	ID      uint    `gorm:"column:id;primaryKey"`
	OwnerID uint    `gorm:"column:owner_id"`
	Title   string  `gorm:"column:title"`
	Owner   *pOwner `gorm:"-"`
}

func (pSoftPost) TableName() string { return "p_soft_posts" }

func (pSoftPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Owner": contractsorm.BelongsTo{Related: &pOwner{}, ForeignKey: "owner_id", OwnerKey: "id", Touches: true},
	}
}

func (*pSoftPost) DispatchesEvents() map[contractsorm.EventType]func(contractsorm.Event) error {
	return map[contractsorm.EventType]func(contractsorm.Event) error{
		contractsorm.EventRestoring: func(e contractsorm.Event) error {
			recordSoftEvent("dispatch:restoring")
			return nil
		},
	}
}

var (
	softEventsMu sync.Mutex
	softEvents   []string
)

func resetSoftEvents() {
	softEventsMu.Lock()
	defer softEventsMu.Unlock()
	softEvents = nil
}

func recordSoftEvent(name string) {
	softEventsMu.Lock()
	defer softEventsMu.Unlock()
	softEvents = append(softEvents, name)
}

func snapshotSoftEvents() []string {
	softEventsMu.Lock()
	defer softEventsMu.Unlock()
	out := make([]string, len(softEvents))
	copy(out, softEvents)
	return out
}

type pTraceObserver struct {
	prefix        string
	onDeletedHook func(contractsorm.Event)
}

func (o *pTraceObserver) Retrieved(contractsorm.Event) error     { recordSoftEvent(o.prefix + ":retrieved"); return nil }
func (o *pTraceObserver) Creating(contractsorm.Event) error      { recordSoftEvent(o.prefix + ":creating"); return nil }
func (o *pTraceObserver) Created(contractsorm.Event) error       { recordSoftEvent(o.prefix + ":created"); return nil }
func (o *pTraceObserver) Updating(contractsorm.Event) error      { recordSoftEvent(o.prefix + ":updating"); return nil }
func (o *pTraceObserver) Updated(contractsorm.Event) error       { recordSoftEvent(o.prefix + ":updated"); return nil }
func (o *pTraceObserver) Saving(contractsorm.Event) error        { recordSoftEvent(o.prefix + ":saving"); return nil }
func (o *pTraceObserver) Saved(contractsorm.Event) error         { recordSoftEvent(o.prefix + ":saved"); return nil }
func (o *pTraceObserver) Deleting(contractsorm.Event) error      { recordSoftEvent(o.prefix + ":deleting"); return nil }
func (o *pTraceObserver) Deleted(e contractsorm.Event) error {
	recordSoftEvent(o.prefix + ":deleted")
	if o.onDeletedHook != nil {
		o.onDeletedHook(e)
	}
	return nil
}
func (o *pTraceObserver) ForceDeleting(contractsorm.Event) error { recordSoftEvent(o.prefix + ":forceDeleting"); return nil }
func (o *pTraceObserver) ForceDeleted(contractsorm.Event) error  { recordSoftEvent(o.prefix + ":forceDeleted"); return nil }
func (o *pTraceObserver) Restoring(contractsorm.Event) error     { recordSoftEvent(o.prefix + ":restoring"); return nil }
func (o *pTraceObserver) Restored(contractsorm.Event) error      { recordSoftEvent(o.prefix + ":restored"); return nil }

func TestParity_E7_E81_E92_E94_SoftDeletesLifecycleAndMultiObservers(t *testing.T) {
	builder, _, rec := newParityEnv(t)

	var deletedAtWasValidInDeleted bool
	obs1 := &pTraceObserver{
		prefix: "obs1",
		onDeletedHook: func(contractsorm.Event) {},
	}
	obs2 := &pTraceObserver{prefix: "obs2"}
	builder.Observe(&pSoftPost{}, obs1)
	builder.Observe(&pSoftPost{}, obs2)

	plainObs := &pTraceObserver{prefix: "plain"}
	builder.Observe(&pGrandOwner{}, plainObs)

	t.Run("WithTrashed().Delete() soft-deletes without deleted_at IS NULL, and joined soft-delete qualifies table.deleted_at", func(t *testing.T) {
		sqlTrashed := builder.NewSessionQuery().Model(&pSoftPost{}).WithTrashed().Where("id", 7).ToSql().Delete()
		assert.Equal(t, `update "p_soft_posts" set "deleted_at" = ?, "updated_at" = ? where "id" = ?`, sqlTrashed)

		sqlJoined := builder.NewSessionQuery().Model(&pSoftPost{}).Join("p_owners on p_owners.id = p_soft_posts.owner_id").Where("p_owners.id", 3).ToSql().Delete()
		assert.Contains(t, sqlJoined, `"p_soft_posts"."deleted_at" = ?`)
	})

	t.Run("Delete(&m) syncs DeletedAt and UpdatedAt in memory BEFORE EventDeleted fires", func(t *testing.T) {
		post := &pSoftPost{ID: 10, OwnerID: 0, Title: "Soft"}
		obs1.onDeletedHook = func(contractsorm.Event) {
			deletedAtWasValidInDeleted = post.DeletedAt.Valid && post.UpdatedAt != nil
		}
		defer func() { obs1.onDeletedHook = nil }()

		resetSoftEvents()
		_, err := builder.NewSessionQuery().Delete(post)
		require.NoError(t, err)
		assert.True(t, deletedAtWasValidInDeleted, "post.DeletedAt and post.UpdatedAt must be populated before EventDeleted")
	})

	t.Run("ForceDelete fires ForceDeleting->Deleting->Deleted->ForceDeleted on SoftDeletes model, and ONLY Deleting->Deleted on plain model", func(t *testing.T) {
		resetSoftEvents()
		rec.reset()
		_, err := builder.NewSessionQuery().ForceDelete(&pSoftPost{ID: 21})
		require.NoError(t, err)
		assert.Equal(t, []string{
			"obs1:forceDeleting", "obs2:forceDeleting",
			"obs1:deleting", "obs2:deleting",
			"obs1:deleted", "obs2:deleted",
			"obs1:forceDeleted", "obs2:forceDeleted",
		}, snapshotSoftEvents())

		resetSoftEvents()
		rec.reset()
		_, err = builder.NewSessionQuery().ForceDelete(&pGrandOwner{ID: 99})
		require.NoError(t, err)
		assert.Equal(t, []string{"plain:deleting", "plain:deleted"}, snapshotSoftEvents())
	})

	t.Run("Mass Restore() fires zero events, while Restore(&m) fires DispatchesEvents + multi-Observer Restoring->Saving->Updating->Updated->Saved+touchOwners->Restored", func(t *testing.T) {
		resetSoftEvents()
		rec.reset()
		_, err := builder.NewSessionQuery().Model(&pSoftPost{}).Where("owner_id", 2).Restore()
		require.NoError(t, err)
		assert.Empty(t, snapshotSoftEvents(), "mass Restore() with unkeyed Model(&pSoftPost{}) must not fire model events")

		resetSoftEvents()
		rec.reset()
		post := &pSoftPost{ID: 33, OwnerID: 2, Title: "Restored Title", Owner: &pOwner{ID: 2}}
		_ = post.DeletedAt.Scan(carbon.Now().StdTime())
		_, err = builder.NewSessionQuery().Restore(post)
		require.NoError(t, err)

		assert.False(t, post.DeletedAt.Valid, "Restore(&m) must clear DeletedAt in memory")
		assert.Equal(t, []string{
			"dispatch:restoring", "obs1:restoring", "obs2:restoring",
			"obs1:saving", "obs2:saving",
			"obs1:updating", "obs2:updating",
			"obs1:updated", "obs2:updated",
			"obs1:saved", "obs2:saved",
			"obs1:restored", "obs2:restored",
		}, snapshotSoftEvents())

		var touchedOwner bool
		for _, st := range rec.snapshot() {
			if strings.Contains(st.sql, `update "p_owners"`) {
				touchedOwner = true
			}
		}
		assert.True(t, touchedOwner, "Restore(&m) must touchOwners via save lifecycle")
	})
}

// PART B (E-9.6, E-9.7, E-9.8, E-9.9): Multi-column Touch, Upsert explicit nil updated_at,
// Find empty slice / empty string / *OrFail missingKeys, and Query[T] scope & eager-load helpers.
type pIntStampModel struct {
	ID         uint   `gorm:"column:id;primaryKey"`
	LastSeenAt int64  `gorm:"column:last_seen_at"`
	PingedAt   string `gorm:"column:pinged_at"`
	UpdatedAt  int64  `gorm:"column:updated_at;autoUpdateTime"`
}

func (pIntStampModel) TableName() string { return "p_int_stamp_models" }

func TestParity_E96_E97_E98_E99_TouchUpsertFindAndGenericHelpers(t *testing.T) {
	builder, ormHandle, rec := newParityEnv(t)

	t.Run("Touch(col1, col2) updates only specified columns with schema-typed timestamps", func(t *testing.T) {
		rec.reset()
		_, err := builder.NewSessionQuery().Model(&pIntStampModel{}).Where("id", 1).Touch("last_seen_at", "pinged_at")
		require.NoError(t, err)
		stmts := rec.snapshot()
		require.Len(t, stmts, 1)
		assert.Contains(t, stmts[0].sql, `"last_seen_at" = ?`)
		assert.Contains(t, stmts[0].sql, `"pinged_at" = ?`)
		assert.NotContains(t, stmts[0].sql, `"updated_at"`, "Touch(customCols...) must not auto-stamp updated_at")
		require.Len(t, stmts[0].args, 3)
		var hasInt64, hasTextOrTime bool
		for _, a := range stmts[0].args[:2] {
			switch a.(type) {
			case int64:
				hasInt64 = true
			case string, time.Time:
				hasTextOrTime = true
			}
		}
		assert.True(t, hasInt64 && hasTextOrTime, "Touch must format int64 column as unix seconds and non-int column as datetime, got args=%#v", stmts[0].args)
	})

	t.Run("addUpsertTimestamps preserves explicit map[string]any{\"updated_at\": nil}", func(t *testing.T) {
		rows := []map[string]any{{"name": "a", "updated_at": nil}}
		builder.NewSessionQuery().Model(&pOwner{}).(*OrmBuilder).addUpsertTimestamps(rows)
		val, exists := rows[0]["updated_at"]
		assert.True(t, exists)
		assert.Nil(t, val, "explicit nil updated_at in upsert map must not be overwritten")
	})

	t.Run("Find empty slice returns nil, Find empty string PK runs WHERE id = '', and *OrFail formats missing keys", func(t *testing.T) {
		rec.reset()
		var list []pOwner
		require.NoError(t, builder.NewSessionQuery().Find(&list, []int{}))
		assert.Empty(t, rec.snapshot(), "Find(&slice, []int{}) must short-circuit with zero queries")

		rec.reset()
		var strArt pUuidArticle
		require.NoError(t, builder.NewSessionQuery().Find(&strArt, ""))
		stmts := rec.snapshot()
		require.Len(t, stmts, 1)
		assert.Contains(t, stmts[0].sql, `"p_uuid_articles"."id" = ?`)

		// FirstOrFail -> OrmModelNotFoundNoIds
		err := builder.NewSessionQuery().FirstOrFail(&pOwner{})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "No query results for model [gorm.pOwner].")

		// FindOrFail single ID -> OrmModelNotFound with key
		err = builder.NewSessionQuery().FindOrFail(&pOwner{}, 404)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "No query results for model [gorm.pOwner] 404")

		// FindOrFail slice -> reports only missingKeys (array_diff)
		rec.queryRows = func(sqlStr string, _ []any) ([]string, [][]driver.Value) {
			return []string{"id", "grand_owner_id", "name"}, [][]driver.Value{{int64(1), int64(0), "Found"}}
		}
		var partial []pOwner
		err = builder.NewSessionQuery().FindOrFail(&partial, []int{1, 2, 3})
		require.Error(t, err)
		assert.Contains(t, err.Error(), "No query results for model [gorm.pOwner] 2, 3")
		rec.queryRows = nil
	})

	t.Run("Query[T] RemoveScopes, RemoveAllScopes, RemovedScopes, WithoutEagerLoads, AfterQuery", func(t *testing.T) {
		q := ormHandle.Query[pUuidArticle]().
			With("UnknownCleared").
			RemoveScopes("tenant").
			AfterQuery(func(items []*pUuidArticle) error {
				for _, item := range items {
					item.Title += " [after]"
				}
				return nil
			})
		assert.Equal(t, []string{"tenant"}, q.RemovedScopes())

		qAll := q.RemoveAllScopes().WithoutEagerLoads()
		rec.queryRows = func(sqlStr string, _ []any) ([]string, [][]driver.Value) {
			return []string{"id", "title", "tenant"}, [][]driver.Value{{"u1", "Hello", "other"}}
		}
		defer func() { rec.queryRows = nil }()

		items, err := qAll.Get()
		require.NoError(t, err)
		require.Len(t, items, 1)
		assert.Equal(t, "Hello [after]", items[0].Title)
		stmts := rec.snapshot()
		assert.NotContains(t, stmts[len(stmts)-1].sql, "deleted_at", "RemoveAllScopes must remove SoftDeletingScope")
		assert.NotContains(t, stmts[len(stmts)-1].sql, `"tenant" = ?`, "RemoveAllScopes must remove GlobalScopes")
	})
}

// PART C (R-1 ~ R-6): Relations parity tests
type TeamRole struct {
	databaseorm.Timestamps
	databaseorm.SoftDeletes
	ID   uint   `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
}

func (TeamRole) TableName() string { return "p_team_roles" }

type pMorphNote struct {
	databaseorm.Timestamps
	ID           uint   `gorm:"column:id;primaryKey"`
	NotableType  string `gorm:"column:notable_type"`
	NotableID    uint   `gorm:"column:notable_id"`
	Body         string `gorm:"column:body"`
	Notable      any    `gorm:"-"`
}

func (pMorphNote) TableName() string { return "p_morph_notes" }

func (pMorphNote) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Notable": contractsorm.MorphTo{Name: "notable", TypeColumn: "notable_type", IDColumn: "notable_id"},
	}
}

type pTeamMember struct {
	ID        uint          `gorm:"column:id;primaryKey"`
	UpdatedAt int64         `gorm:"column:touched_at;autoUpdateTime"`
	OwnerID   uint          `gorm:"column:owner_id"`
	Owner     *pOwner       `gorm:"-"`
	TeamRoles []*TeamRole   `gorm:"-"`
	Notes     []*pMorphNote `gorm:"-"`
}

func (pTeamMember) TableName() string { return "p_team_members" }

func (pTeamMember) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Owner": contractsorm.BelongsTo{Related: &pOwner{}, ForeignKey: "owner_id", OwnerKey: "id", Touches: true},
		"TeamRoles": contractsorm.Many2Many{
			Related:         &TeamRole{},
			Table:           "p_member_team_roles",
			ForeignPivotKey: "member_id",
			RelatedPivotKey: "team_role_id",
			Touches:         true,
			TouchesRelated:  true,
		},
		"Notes": contractsorm.MorphMany{
			Related:    &pMorphNote{},
			Name:       "notable",
			TypeColumn: "notable_type",
			IDColumn:   "notable_id",
			Touches:    true,
		},
	}
}

func TestParity_R1_To_R6_Relations(t *testing.T) {
	morphmap.Register(map[string]any{"p_team_members": &pTeamMember{}}, false)
	t.Cleanup(func() { morphmap.Register(nil, false) })

	builder, ormHandle, rec := newParityEnv(t)

	t.Run("R-1: WithPivotValue and WherePivot* are replayed in Sync, Detach, and UpdateExistingPivot", func(t *testing.T) {
		// Simulate DB having role 1 and role 9 under team_id = 5 (role 9 should be detached WITH team_id = 5 predicate!)
		rec.queryRows = func(sqlStr string, _ []any) ([]string, [][]driver.Value) {
			if strings.Contains(sqlStr, `from "p_member_team_roles"`) {
				return []string{"team_role_id"}, [][]driver.Value{{int64(1)}, {int64(9)}}
			}
			return nil, nil
		}
		defer func() { rec.queryRows = nil }()

		rec.reset()
		member := &pTeamMember{ID: 7, OwnerID: 3}
		rel := ormHandle.Many2Many[TeamRole](member, "TeamRoles").WithPivotValue("team_id", 5)
		changes, err := rel.Sync([]any{1, 2})
		require.NoError(t, err)
		assert.Equal(t, []any{uint(2)}, changes.Attached)
		assert.Equal(t, []any{uint(9)}, changes.Detached)

		var sawScopedPivotSelect, sawScopedPivotDelete, sawCustomParentTouch, sawCascadedOwnerTouch, sawRelatedTouch bool
		for _, st := range rec.snapshot() {
			if strings.Contains(st.sql, `select "team_role_id" from "p_member_team_roles"`) && strings.Contains(st.sql, `"team_id" = ?`) {
				sawScopedPivotSelect = true
			}
			if strings.Contains(st.sql, `delete from "p_member_team_roles"`) && strings.Contains(st.sql, `"team_id" = ?`) {
				sawScopedPivotDelete = true
			}
			if strings.Contains(st.sql, `update "p_team_members" set "touched_at" = ?`) {
				sawCustomParentTouch = true
			}
			if strings.Contains(st.sql, `update "p_owners" set "updated_at" = ?`) {
				sawCascadedOwnerTouch = true
			}
			if strings.Contains(st.sql, `update "p_team_roles" set "updated_at" = ?`) {
				sawRelatedTouch = true
			}
		}
		assert.True(t, sawScopedPivotSelect, "AllPivotIDs must replay WithPivotValue/WherePivot")
		assert.True(t, sawScopedPivotDelete, "DoDetach must replay WithPivotValue/WherePivot so team_id=9 rows stay untouched")
		assert.True(t, sawCustomParentTouch, "R-5: TouchIfTouching must stamp parent's custom integer touched_at column")
		assert.True(t, sawCascadedOwnerTouch, "R-5: TouchIfTouching must cascade touchOwners to parent's BelongsTo Owner")
		assert.True(t, sawRelatedTouch, "R-5: Many2Many TouchesRelated must touch related p_team_roles rows")
	})

	t.Run("R-2: Chained .WithTrashed() and .WithAttributes() survive on relation FirstOrCreate", func(t *testing.T) {
		rec.queryRows = func(sqlStr string, _ []any) ([]string, [][]driver.Value) {
			if strings.Contains(sqlStr, `from "p_team_roles"`) && !strings.Contains(sqlStr, "deleted_at") {
				return []string{"id", "name"}, [][]driver.Value{{int64(55), "ArchivedAdmin"}}
			}
			return nil, nil
		}
		defer func() { rec.queryRows = nil }()

		rec.reset()
		member := &pTeamMember{ID: 7}
		rel := ormHandle.Many2Many[TeamRole](member, "TeamRoles").WithTrashed()
		found, err := rel.FirstOrCreate(map[string]any{"name": "ArchivedAdmin"}, nil)
		require.NoError(t, err)
		assert.Equal(t, uint(55), found.ID, "WithTrashed() on relation query must be preserved during FirstOrCreate lookup")
	})

	t.Run("R-3: BelongsToMany.Touch() plucks AllRelatedIds and updates related table without INNER JOIN and with SoftDeletingScope", func(t *testing.T) {
		rec.queryRows = func(sqlStr string, _ []any) ([]string, [][]driver.Value) {
			if strings.Contains(sqlStr, `select "team_role_id" from "p_member_team_roles"`) {
				return []string{"team_role_id"}, [][]driver.Value{{int64(11)}, {int64(12)}}
			}
			return nil, nil
		}
		defer func() { rec.queryRows = nil }()

		rec.reset()
		member := &pTeamMember{ID: 7}
		_, err := ormHandle.Many2Many[TeamRole](member, "TeamRoles").Touch()
		require.NoError(t, err)

		stmts := rec.snapshot()
		require.Len(t, stmts, 2)
		assert.Contains(t, stmts[0].sql, `select "team_role_id" from "p_member_team_roles"`)
		assert.Contains(t, stmts[1].sql, `update "p_team_roles" set "updated_at" = ?`)
		assert.NotContains(t, stmts[1].sql, "join", "BelongsToMany.Touch UPDATE must not carry pivot JOIN")
		assert.Contains(t, stmts[1].sql, `"p_team_roles"."deleted_at" is null`, "BelongsToMany.Touch UPDATE must keep related SoftDeletingScope")
	})

	t.Run("R-4: WhereAttachedTo derives PascalCase plural relation name and handles [2]T value arrays without panicking", func(t *testing.T) {
		arr := [2]TeamRole{{ID: 4}, {ID: 8}}
		var sqlStr string
		require.NotPanics(t, func() {
			sqlStr = builder.NewSessionQuery().Model(&pTeamMember{}).WhereAttachedTo(arr).ToSql().Get(&[]pTeamMember{})
		})
		assert.Contains(t, sqlStr, `"p_team_roles"."id" in (4, 8)`)
	})

	t.Run("R-5: MorphMany Touches touches related morph rows on parent Save", func(t *testing.T) {
		rec.reset()
		member := &pTeamMember{ID: 19, OwnerID: 0}
		require.NoError(t, builder.NewSessionQuery().Save(member))

		var sawMorphTouch bool
		for _, st := range rec.snapshot() {
			if strings.Contains(st.sql, `update "p_morph_notes" set "updated_at" = ?`) && strings.Contains(st.sql, `"p_morph_notes"."notable_type" = ?`) {
				sawMorphTouch = true
			}
		}
		assert.True(t, sawMorphTouch, "MorphMany with Touches:true must touch morph children on parent Save")
	})

	t.Run("R-6: BelongsTo & MorphTo Associate/Dissociate sync in-memory fields, support scalar IDs, and WithAggregate allows empty function", func(t *testing.T) {
		child := &pChild{ID: 1}
		owner := &pOwner{ID: 42, Name: "Alice"}

		bt := ormHandle.BelongsTo[pOwner](child, "Owner")
		require.NoError(t, bt.Associate(owner))
		assert.Equal(t, uint(42), child.OwnerID)
		assert.Same(t, owner, child.Owner, "BelongsTo.Associate(&owner) must populate parent.Owner in memory")

		require.NoError(t, bt.AssociateKey(uint(77)))
		assert.Equal(t, uint(77), child.OwnerID)
		assert.Nil(t, child.Owner, "BelongsTo.AssociateKey(77) must clear stale parent.Owner pointer")

		child.Owner = owner
		require.NoError(t, bt.Dissociate())
		assert.Equal(t, uint(0), child.OwnerID)
		assert.Nil(t, child.Owner, "BelongsTo.Dissociate() must clear parent.Owner in memory")

		// MorphTo Associate & Dissociate
		note := &pMorphNote{ID: 5}
		member := &pTeamMember{ID: 9}
		mt := ormHandle.MorphTo[pTeamMember](note, "Notable")
		require.NoError(t, mt.Associate(member))
		assert.Equal(t, "p_team_members", note.NotableType)
		assert.Equal(t, uint(9), note.NotableID)
		assert.Same(t, member, note.Notable, "MorphTo.Associate must sync parent.Notable in memory")

		require.NoError(t, mt.Dissociate())
		assert.Empty(t, note.NotableType)
		assert.Equal(t, uint(0), note.NotableID)
		assert.Nil(t, note.Notable, "MorphTo.Dissociate must clear parent.Notable in memory")

		// WithAggregate with fn == "" compiles LIMIT 1 subselect
		aggSQL := builder.NewSessionQuery().Model(&pOwner{}).WithAggregate("GrandOwner", "name", "").ToSql().Get(&[]pOwner{})
		assert.Contains(t, aggSQL, `(select "p_grand_owners"."name" from "p_grand_owners" where "p_owners"."grand_owner_id" = "p_grand_owners"."id" limit 1) as "grand_owner_name"`)
	})
}

type pPrefixedConnRole struct {
	ID       uint   `gorm:"column:id;primaryKey"`
	OwnerID  uint   `gorm:"column:owner_id"`
	RoleName string `gorm:"column:role_name"`
}

func (pPrefixedConnRole) TableName() string  { return "roles" }
func (pPrefixedConnRole) Connection() string { return "prefixed_conn" }

type pPrefixedParent struct {
	ID    uint                 `gorm:"column:id;primaryKey"`
	Roles []*pPrefixedConnRole `gorm:"-"`
}

func (pPrefixedParent) TableName() string { return "parents" }

func (pPrefixedParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Roles": contractsorm.HasMany{Related: &pPrefixedConnRole{}, ForeignKey: "owner_id", LocalKey: "id"},
	}
}

type pConfigStub struct {
	contractsconfig.Config
	values map[string]string
}

func (c pConfigStub) Get(key string, defaultValue ...any) any {
	if v, ok := c.values[key]; ok {
		return v
	}
	if len(defaultValue) > 0 {
		return defaultValue[0]
	}
	return nil
}

func (c pConfigStub) GetInt(string, ...int) int     { return 0 }
func (c pConfigStub) GetBool(string, ...bool) bool  { return false }

func (c pConfigStub) GetString(key string, defaultValue ...string) string {
	if v, ok := c.values[key]; ok {
		return v
	}
	if len(defaultValue) > 0 {
		return defaultValue[0]
	}
	return ""
}

type pIncCounter struct {
	databaseorm.Timestamps
	ID      uint    `gorm:"column:id;primaryKey"`
	OwnerID uint    `gorm:"column:owner_id"`
	Slug    string  `gorm:"column:slug"`
	Hits    int     `gorm:"column:hits"`
	Owner   *pOwner `gorm:"-"`
}

func (pIncCounter) TableName() string { return "p_inc_counters" }

func (pIncCounter) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Owner": contractsorm.BelongsTo{Related: &pOwner{}, ForeignKey: "owner_id", OwnerKey: "id", Touches: true},
	}
}

func TestParity_E93_R5_IncrementOrCreateSessionFlagsAndCrossConnectionPrefix(t *testing.T) {
	builder, _, rec := newParityEnv(t)

	t.Run("E-9.3: modelIncrementQuery preserves WithoutEvents, WithoutTimestamps, and WithoutTouching", func(t *testing.T) {
		q := builder.NewSessionQuery().WithoutEvents().WithoutTouching().(*OrmBuilder)
		q.withoutTimestamps = 1
		incQ := q.modelIncrementQuery(&pIncCounter{ID: 3, OwnerID: 9})
		assert.True(t, incQ.withoutEvents)
		assert.Equal(t, 1, incQ.withoutTimestamps)
		assert.True(t, incQ.ignoringAllTouch)
		_ = rec
	})

	t.Run("R-5: subqueryBuilder resolves cross-connection table prefix in WhereHas and WithAggregate", func(t *testing.T) {
		cfg := pConfigStub{values: map[string]string{
			"database.connections.prefixed_conn.prefix": "ext_",
			"database.connections.prefixed_conn.driver": "sqlite",
		}}
		withCfg := builder.cloneInternal()
		withCfg.config = cfg

		sqlStr := withCfg.Model(&pPrefixedParent{}).
			WhereHas("Roles").
			WithAggregate("Roles", "role_name", "").
			ToSql().Get(&[]pPrefixedParent{})

		assert.Contains(t, sqlStr, `from "ext_roles"`, "cross-connection subquery must apply related connection's table prefix")
	})
}
