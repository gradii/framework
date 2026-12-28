package db

import (
	"context"
	"fmt"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractslogger "github.com/gradii/framework/contracts/database/logger"
	databasedriver "github.com/gradii/framework/database/driver"
	querybuilder "github.com/gradii/framework/database/query"
	mocksconfig "github.com/gradii/framework/mocks/config"
	mocksdriver "github.com/gradii/framework/mocks/database/driver"
	mockslog "github.com/gradii/framework/mocks/log"
	"github.com/gradii/framework/support/carbon"
)

func newMultiConnTestRootDB(t *testing.T, prefix string, names ...string) (*DB, map[string]*stubSQLDriver) {
	t.Helper()
	t.Cleanup(databasedriver.CloseConnections)

	cfg := mocksconfig.NewConfig(t)
	defaultName := prefix + "_" + names[0]
	cfg.EXPECT().GetString("database.default").Return(defaultName).Maybe()

	drivers := make(map[string]*stubSQLDriver, len(names))
	for _, short := range names {
		fullName := prefix + "_" + short
		sqlDrv := &stubSQLDriver{serverVer: "8.0.36"}
		drivers[short] = sqlDrv
		pool := contractsdatabase.Pool{
			Writers: []contractsdatabase.Config{
				{Driver: "mysql", Connection: fullName, Database: short + "_write", Connector: &stubSQLConnector{drv: sqlDrv}},
			},
			Readers: []contractsdatabase.Config{
				{Driver: "mysql", Connection: fullName, Database: short + "_read", Connector: &stubSQLConnector{drv: sqlDrv}},
			},
		}
		cfg.EXPECT().Get("database.connections."+fullName+".via").Return(func() (contractsdriver.Driver, error) {
			d := mocksdriver.NewDriver(t)
			d.EXPECT().Pool().Return(pool).Maybe()
			d.EXPECT().Grammar().Return(nil).Maybe()
			return mysqlTestDriver{d}, nil
		}).Maybe()
	}
	setupPoolConfig(cfg)

	rootDB, err := BuildDB(context.Background(), cfg, nil, defaultName, nil)
	require.NoError(t, err)
	require.NotNil(t, rootDB)
	return rootDB, drivers
}

func TestWorkstream2_RootStickyAndForceWriterProtectSingletonWhileSessionsShareState(t *testing.T) {
	rootDB, _ := newMultiConnTestRootDB(t, "ws2_sticky", "primary", "analytics")

	// 1. Sticky and UseWriteConnectionWhenReading on unisolated rootDB fork isolated handles and leave rootDB untouched.
	stickyDB := rootDB.Sticky(true).(*DB)
	require.NotSame(t, rootDB, stickyDB)
	assert.True(t, stickyDB.isolated)
	assert.True(t, stickyDB.state.sticky)
	assert.False(t, stickyDB.state.sharedRoot)
	assert.False(t, rootDB.isolated)
	assert.False(t, rootDB.state.sticky)
	assert.False(t, rootDB.state.useWriter())

	writerDB := rootDB.UseWriteConnectionWhenReading(true).(*DB)
	require.NotSame(t, rootDB, writerDB)
	assert.True(t, writerDB.isolated)
	assert.True(t, writerDB.state.forceWriter)
	assert.True(t, writerDB.state.useWriter())
	assert.False(t, rootDB.isolated)
	assert.False(t, rootDB.state.forceWriter)
	assert.False(t, rootDB.state.useWriter())

	// Writes on stickyDB set modified = true and route subsequent reads to writer within stickyDB, without affecting rootDB.
	_, err := stickyDB.Table("users").Insert(map[string]any{"name": "Alice"})
	require.NoError(t, err)
	assert.True(t, stickyDB.HasModifiedRecords())
	assert.True(t, stickyDB.state.useWriter())
	assert.False(t, rootDB.HasModifiedRecords())
	assert.False(t, rootDB.state.useWriter())

	// 2. Direct writes on unisolated sharedRoot do NOT permanently latch modified = true across future requests,
	// even when sticky = true is configured on the connection.
	rootDB.state.mu.Lock()
	rootDB.state.sticky = true
	rootDB.state.mu.Unlock()
	assert.True(t, rootDB.state.sharedRoot)

	_, err = rootDB.Table("users").Insert(map[string]any{"name": "RootDirectWrite"})
	require.NoError(t, err)
	assert.False(t, rootDB.HasModifiedRecords(), "unisolated root singleton must not permanently latch modified = true")
	assert.False(t, rootDB.state.useWriter())

	// Derived WithContext session inherits configured sticky = true with sharedRoot = false and tracks modifications normally.
	reqDB := rootDB.WithContext(context.Background()).(*DB)
	assert.True(t, reqDB.state.sticky)
	assert.False(t, reqDB.state.sharedRoot)
	assert.False(t, reqDB.HasModifiedRecords())
	_, err = reqDB.Table("users").Insert(map[string]any{"name": "SessionWrite"})
	require.NoError(t, err)
	assert.True(t, reqDB.HasModifiedRecords())
	assert.True(t, reqDB.state.useWriter())
	assert.False(t, rootDB.HasModifiedRecords())

	// 3. Within an isolated WithContext session, Connection(name) shares sticky and forceWriter mutations in place.
	analyticsName := "ws2_sticky_analytics"
	a1 := reqDB.Connection(analyticsName)
	a2 := reqDB.Connection(analyticsName)
	require.Same(t, a1, a2)
	returnedSticky := a1.Sticky(true)
	returnedWriter := a1.UseWriteConnectionWhenReading(true)
	assert.Same(t, a1, returnedSticky)
	assert.Same(t, a1, returnedWriter)
	assert.True(t, a2.(*DB).state.sticky)
	assert.True(t, a2.(*DB).state.forceWriter)
	assert.True(t, a2.(*DB).state.useWriter())

	rootAnalytics := rootDB.Connection(analyticsName).(*DB)
	assert.False(t, rootAnalytics.isolated)
	assert.False(t, rootAnalytics.state.sticky)
	assert.False(t, rootAnalytics.state.forceWriter)

	// 4. Bare struct unit-test fallback (r.driver == nil) also forks without mutating unisolated receiver.
	bareRoot := &DB{state: newConnectionState("bare", "mysql")}
	bareSticky := bareRoot.Sticky(true).(*DB)
	assert.NotSame(t, bareRoot, bareSticky)
	assert.True(t, bareSticky.isolated)
	assert.True(t, bareSticky.state.sticky)
	assert.False(t, bareRoot.state.sticky)

	bareWriter := bareRoot.UseWriteConnectionWhenReading(true).(*DB)
	assert.NotSame(t, bareRoot, bareWriter)
	assert.True(t, bareWriter.isolated)
	assert.True(t, bareWriter.state.forceWriter)
	assert.False(t, bareRoot.state.forceWriter)
}

func TestWorkstream2_SessionHooksOverlayAndCacheIsolation(t *testing.T) {
	t.Run("1. primary WithContext session isolates local hooks while preserving root hooks and Pretend/BeginTransaction", func(t *testing.T) {
		rootDB, _ := newMultiConnTestRootDB(t, "ws2_hooks_p1", "primary")

		var mu sync.Mutex
		var order []string
		record := func(tag string) {
			mu.Lock()
			order = append(order, tag)
			mu.Unlock()
		}
		popOrder := func() []string {
			mu.Lock()
			defer mu.Unlock()
			out := append([]string(nil), order...)
			order = nil
			return out
		}

		rootDB.BeforeExecuting(func(context.Context, string, []any) error {
			record("root:before")
			return nil
		})
		rootDB.Listen(func(contractsdb.QueryExecuted) {
			record("root:listen")
		})
		rootDB.WhenQueryingForLongerThan(-time.Nanosecond, func(contractsdb.QueryExecuted) {
			record("root:duration")
		})
		rootDB.BeforeStartingTransaction(func(contractsdb.Tx) error {
			record("root:beforeTx")
			return nil
		})

		reqDB := rootDB.WithContext(context.Background())
		otherDB := rootDB.WithContext(context.Background())

		reqDB.BeforeExecuting(func(context.Context, string, []any) error {
			record("req:before")
			return nil
		})
		reqDB.Listen(func(contractsdb.QueryExecuted) {
			record("req:listen")
		})
		reqDB.WhenQueryingForLongerThan(-time.Nanosecond, func(contractsdb.QueryExecuted) {
			record("req:duration")
		})
		reqDB.BeforeStartingTransaction(func(contractsdb.Tx) error {
			record("req:beforeTx")
			return nil
		})

		// Query on reqDB runs root hooks first, then req local hooks.
		require.NoError(t, reqDB.Statement("UPDATE users SET active = 1"))
		assert.Equal(t, []string{"root:before", "req:before", "root:listen", "req:listen", "root:duration", "req:duration"}, popOrder())

		// AllowQueryDurationHandlersToRunAgain resets both firedRoot and firedLocal on reqDB.
		reqDB.AllowQueryDurationHandlersToRunAgain()
		require.NoError(t, reqDB.Statement("UPDATE users SET active = 2"))
		assert.Equal(t, []string{"root:before", "req:before", "root:listen", "req:listen", "root:duration", "req:duration"}, popOrder())

		// reqDB.Pretend inherits reqDB's local hooks one-way without leaking pretend-registered hooks back.
		_, err := reqDB.Pretend(func(p contractsdb.DB) error {
			p.Listen(func(contractsdb.QueryExecuted) {
				record("pretend:listen")
			})
			return p.Statement("UPDATE users SET active = 3")
		})
		require.NoError(t, err)
		assert.Equal(t, []string{"root:before", "req:before", "root:listen", "req:listen", "pretend:listen", "root:duration", "req:duration"}, popOrder())

		// reqDB.BeginTransaction runs root:beforeTx then req:beforeTx, and queries inside tx run reqDB hooks.
		tx, err := reqDB.BeginTransaction()
		require.NoError(t, err)
		require.NoError(t, tx.Statement("UPDATE users SET active = 4"))
		require.NoError(t, tx.Rollback())
		assert.Equal(t, []string{"root:beforeTx", "req:beforeTx", "root:before", "req:before", "root:listen", "req:listen"}, popOrder())

		// rootDB and otherDB must NEVER see reqDB's local hooks or pretend's hooks!
		require.NoError(t, rootDB.Statement("UPDATE users SET active = 5"))
		rootTx, err := rootDB.BeginTransaction()
		require.NoError(t, err)
		require.NoError(t, rootTx.Rollback())
		assert.Equal(t, []string{"root:before", "root:listen", "root:duration", "root:beforeTx"}, popOrder())

		require.NoError(t, otherDB.Statement("UPDATE users SET active = 6"))
		otherTx, err := otherDB.BeginTransaction()
		require.NoError(t, err)
		require.NoError(t, otherTx.Rollback())
		assert.Equal(t, []string{"root:before", "root:listen", "root:duration", "root:beforeTx"}, popOrder())
	})

	t.Run("2. uncached secondary connection opened from reqDB runs session hooks without polluting shared cache", func(t *testing.T) {
		rootDB, _ := newMultiConnTestRootDB(t, "ws2_hooks_p2", "primary", "uncached")
		uncachedName := "ws2_hooks_p2_uncached"

		var rootCount, reqCount atomic.Int64
		var rootTxCount, reqTxCount atomic.Int64
		rootDB.Listen(func(contractsdb.QueryExecuted) { rootCount.Add(1) })
		rootDB.BeforeStartingTransaction(func(contractsdb.Tx) error { rootTxCount.Add(1); return nil })

		reqDB := rootDB.WithContext(context.Background())
		reqDB.Listen(func(contractsdb.QueryExecuted) { reqCount.Add(1) })
		reqDB.BeforeStartingTransaction(func(contractsdb.Tx) error { reqTxCount.Add(1); return nil })

		// Open "uncached" for the first time via reqDB.
		reqUncached := reqDB.Connection(uncachedName)
		require.NoError(t, reqUncached.Statement("UPDATE logs SET seen = 1"))
		tx, err := reqUncached.BeginTransaction()
		require.NoError(t, err)
		require.NoError(t, tx.Rollback())

		assert.Equal(t, int64(1), rootCount.Load())
		assert.Equal(t, int64(1), reqCount.Load())
		assert.Equal(t, int64(1), rootTxCount.Load())
		assert.Equal(t, int64(1), reqTxCount.Load())

		// Inspect cached handle directly: localHooks MUST be nil.
		cachedHandle := rootDB.queries.m[uncachedName].(*DB)
		assert.Nil(t, cachedHandle.state.localHooks)
		assert.Same(t, rootDB.queries.rootHooks, cachedHandle.state.rootHooks)

		// rootDB.Connection("uncached") and otherSession.Connection("uncached") must NOT trigger reqCount/reqTxCount.
		rootUncached := rootDB.Connection(uncachedName)
		require.NoError(t, rootUncached.Statement("UPDATE logs SET seen = 2"))
		rtx, err := rootUncached.BeginTransaction()
		require.NoError(t, err)
		require.NoError(t, rtx.Rollback())

		otherSession := rootDB.WithContext(context.Background())
		otherUncached := otherSession.Connection(uncachedName)
		require.NoError(t, otherUncached.Statement("UPDATE logs SET seen = 3"))
		otx, err := otherUncached.BeginTransaction()
		require.NoError(t, err)
		require.NoError(t, otx.Rollback())

		assert.Equal(t, int64(3), rootCount.Load())
		assert.Equal(t, int64(1), reqCount.Load(), "reqDB listener must not leak into shared cache")
		assert.Equal(t, int64(3), rootTxCount.Load())
		assert.Equal(t, int64(1), reqTxCount.Load(), "reqDB BeforeStartingTransaction must not leak into shared cache")
	})

	t.Run("3. already-cached secondary connection opened from reqDB still receives reqDB session hooks", func(t *testing.T) {
		rootDB, _ := newMultiConnTestRootDB(t, "ws2_hooks_p3", "primary", "cached")
		cachedName := "ws2_hooks_p3_cached"

		var rootCount, reqCount, lateReqCount atomic.Int64
		rootDB.Listen(func(contractsdb.QueryExecuted) { rootCount.Add(1) })

		// Warm cache before creating reqDB.
		warmed := rootDB.Connection(cachedName)
		require.NoError(t, warmed.Statement("UPDATE items SET n = 1"))
		assert.Equal(t, int64(1), rootCount.Load())

		reqDB := rootDB.WithContext(context.Background())
		reqDB.Listen(func(contractsdb.QueryExecuted) { reqCount.Add(1) })

		reqCached := reqDB.Connection(cachedName)
		require.NoError(t, reqCached.Statement("UPDATE items SET n = 2"))
		assert.Equal(t, int64(2), rootCount.Load())
		assert.Equal(t, int64(1), reqCount.Load())

		// Hook registered on reqDB even after reqCached was opened shares sessionScope.hooks.
		reqDB.Listen(func(contractsdb.QueryExecuted) { lateReqCount.Add(1) })
		require.NoError(t, reqCached.Statement("UPDATE items SET n = 3"))
		assert.Equal(t, int64(3), rootCount.Load())
		assert.Equal(t, int64(2), reqCount.Load())
		assert.Equal(t, int64(1), lateReqCount.Load())

		// Warmed root connection remains unaffected.
		require.NoError(t, rootDB.Connection(cachedName).Statement("UPDATE items SET n = 4"))
		assert.Equal(t, int64(4), rootCount.Load())
		assert.Equal(t, int64(2), reqCount.Load())
		assert.Equal(t, int64(1), lateReqCount.Load())
	})

	t.Run("4. Reconnect from reqDB keeps session hooks on session handle without leaking to shared cache", func(t *testing.T) {
		rootDB, _ := newMultiConnTestRootDB(t, "ws2_hooks_p4", "primary", "cached", "unopened")
		cachedName := "ws2_hooks_p4_cached"
		unopenedName := "ws2_hooks_p4_unopened"

		var rootCount, reqCount atomic.Int64
		rootDB.Listen(func(contractsdb.QueryExecuted) { rootCount.Add(1) })

		// Warm cachedName first.
		_ = rootDB.Connection(cachedName)

		reqDB := rootDB.WithContext(context.Background())
		reqDB.Listen(func(contractsdb.QueryExecuted) { reqCount.Add(1) })

		// Open cachedName in reqDB first so session.connections[cachedName] exists before Reconnect.
		existingSessionConn := reqDB.Connection(cachedName)
		reconnectedCached, err := reqDB.Reconnect(cachedName)
		require.NoError(t, err)
		assert.Same(t, existingSessionConn, reconnectedCached)

		require.NoError(t, reconnectedCached.Statement("UPDATE events SET ok = 1"))
		assert.Equal(t, int64(1), rootCount.Load())
		assert.Equal(t, int64(1), reqCount.Load())

		// Also Reconnect a connection that reqDB had not opened yet.
		reconnectedUnopened, err := reqDB.Reconnect(unopenedName)
		require.NoError(t, err)
		require.NoError(t, reconnectedUnopened.Statement("UPDATE events SET ok = 2"))
		assert.Equal(t, int64(2), rootCount.Load())
		assert.Equal(t, int64(2), reqCount.Load())

		// Neither cached entry in rootDB.queries.m may carry localHooks, and root/other sessions must not fire reqCount.
		assert.Nil(t, rootDB.queries.m[cachedName].(*DB).state.localHooks)
		assert.Nil(t, rootDB.queries.m[unopenedName].(*DB).state.localHooks)

		require.NoError(t, rootDB.Connection(cachedName).Statement("UPDATE events SET ok = 3"))
		require.NoError(t, rootDB.Connection(unopenedName).Statement("UPDATE events SET ok = 4"))

		otherSession := rootDB.WithContext(context.Background())
		require.NoError(t, otherSession.Connection(cachedName).Statement("UPDATE events SET ok = 5"))
		require.NoError(t, otherSession.Connection(unopenedName).Statement("UPDATE events SET ok = 6"))

		assert.Equal(t, int64(6), rootCount.Load())
		assert.Equal(t, int64(2), reqCount.Load(), "Reconnect from isolated session must not leak local hooks")
	})
}

func TestWorkstream2_ConcurrentContextQueryLogRaceSafety(t *testing.T) {
	ctx := EnableQueryLog(context.Background())

	// Silent+1 (Error) avoids invoking mockLog on non-error fast queries while still recording query logs in Trace.
	dbLogger := &Logger{
		level:         contractslogger.Error,
		slowThreshold: time.Hour,
	}

	const writers = 16
	const perWriter = 32
	var wg sync.WaitGroup
	stopReaders := make(chan struct{})
	var readerWG sync.WaitGroup

	for r := 0; r < 4; r++ {
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			for {
				select {
				case <-stopReaders:
					return
				default:
					snapshot := GetQueryLog(ctx)
					if len(snapshot) > 0 {
						// Mutating the returned slice must not race with writers or other readers.
						snapshot[0].Query = "mutated-local-copy"
					}
				}
			}
		}()
	}

	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for j := 0; j < perWriter; j++ {
				dbLogger.Trace(ctx, carbon.Now(), fmt.Sprintf("SELECT %d, %d", worker, j), 1, nil)
			}
		}(w)
	}

	wg.Wait()
	close(stopReaders)
	readerWG.Wait()

	logs := GetQueryLog(ctx)
	require.Len(t, logs, writers*perWriter)
	for _, entry := range logs {
		assert.NotEqual(t, "mutated-local-copy", entry.Query)
	}

	disabledCtx := DisableQueryLog(ctx)
	dbLogger.Trace(disabledCtx, carbon.Now(), "SELECT 999", 1, nil)
	assert.Nil(t, GetQueryLog(disabledCtx))
}

func TestWorkstream2_LoggerLevelImmutabilityAndConcurrentToSqlBeforeQuerySafety(t *testing.T) {
	t.Run("Logger.Level returns shallow copy without mutating original under concurrency", func(t *testing.T) {
		mockLog := mockslog.NewLog(t)
		base := &Logger{
			log:           mockLog,
			level:         contractslogger.Silent,
			slowThreshold: 200 * time.Millisecond,
		}

		const workers = 16
		var wg sync.WaitGroup
		levels := []contractslogger.Level{
			contractslogger.Silent,
			contractslogger.Error,
			contractslogger.Warn,
			contractslogger.Info,
		}
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func(idx int) {
				defer wg.Done()
				lvl := levels[idx%len(levels)]
				derived := base.Level(lvl).(*Logger)
				assert.NotSame(t, base, derived)
				assert.Equal(t, lvl, derived.level)
				assert.Equal(t, contractslogger.Silent, base.level)
				// Base remains Silent, so Trace is a safe no-op with zero race.
				base.Trace(context.Background(), carbon.Now(), "SELECT 1", 1, nil)
			}(i)
		}
		wg.Wait()
		assert.Equal(t, contractslogger.Silent, base.level)
	})

	t.Run("ToSql and ToRawSql clone before ApplyBeforeQueryCallbacks across concurrent read and write previews", func(t *testing.T) {
		q := newDialectTestQuery(context.Background(), nil, nil, querybuilder.NewBaseGrammar(""), querybuilder.DialectPostgres, nil, "users", nil)
		q.Where("org_id", 42)

		var callbackRuns atomic.Int64
		q.BeforeQuery(func(sub contractsdb.Query) contractsdb.Query {
			callbackRuns.Add(1)
			return sub.Where("deleted_at", nil).Where("tenant_id", 7)
		})

		const workers = 16
		var wg sync.WaitGroup
		for i := 0; i < workers; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				assert.Equal(t, `select * from "users" where "org_id" = $1 and "deleted_at" is null and "tenant_id" = $2`, q.ToSql().Get())
				assert.Equal(t, `select * from "users" where "org_id" = $1 and "deleted_at" is null and "tenant_id" = $2 limit 1`, q.ToSql().First())
				assert.Equal(t, `select count(*) as aggregate from "users" where "org_id" = $1 and "deleted_at" is null and "tenant_id" = $2`, q.ToSql().Count())
				assert.Equal(t, `select "email" from "users" where "org_id" = $1 and "deleted_at" is null and "tenant_id" = $2`, q.ToSql().Pluck("email", nil))
				assert.Equal(t, `delete from "users" where "org_id" = $1 and "deleted_at" is null and "tenant_id" = $2`, q.ToSql().Delete())
				assert.Equal(t, `update "users" set "name" = $1 where "org_id" = $2 and "deleted_at" is null and "tenant_id" = $3`, q.ToSql().Update("name", "Alice"))
				assert.Equal(t, `insert into "users" ("name") values ($1)`, q.ToSql().Insert(map[string]any{"name": "Alice"}))
				assert.Equal(t, `insert into "users" ("name") values ($1)`, q.ToSql().InsertGetID(map[string]any{"name": "Alice"}))
				assert.Equal(t, `insert into "users" ("name") select "name" from "staging" where "ready" = $1`,
					q.ToSql().InsertUsing([]string{"name"}, func(sub contractsdb.Query) contractsdb.Query {
						return sub.From("staging").Select("name").Where("ready", true)
					}))
				assert.Equal(t, `update "users" set "score" = "score" + 1 where "org_id" = $1 and "deleted_at" is null and "tenant_id" = $2`,
					q.ToSql().IncrementEach(map[string]any{"score": 1}))
				assert.Equal(t, `update "users" set "score" = "score" - 1 where "org_id" = $1 and "deleted_at" is null and "tenant_id" = $2`,
					q.ToSql().DecrementEach(map[string]any{"score": 1}))
				assert.Equal(t, []string{`truncate table "users"`}, q.ToSql().Truncate())
			}()
		}
		wg.Wait()

		// Original query must remain completely unmutated with its BeforeQuery callback still queued!
		assert.True(t, q.builder.HasBeforeQueryCallbacks())
		assert.Equal(t, []any{42}, q.GetBindings())
		assert.Nil(t, q.GetLimit())
		assert.GreaterOrEqual(t, callbackRuns.Load(), int64(workers*12))
	})
}
