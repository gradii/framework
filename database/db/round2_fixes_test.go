package db

import (
	"context"
	"database/sql"
	sqldriver "database/sql/driver"
	"io"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsquery "github.com/gradii/framework/contracts/database/query"
	databasedriver "github.com/gradii/framework/database/driver"
	querybuilder "github.com/gradii/framework/database/query"
	mocksconfig "github.com/gradii/framework/mocks/config"
	mocksdriver "github.com/gradii/framework/mocks/database/driver"
	mockslogger "github.com/gradii/framework/mocks/database/logger"
	instrumentationdatabase "github.com/gradii/framework/telemetry/instrumentation/database"
)

type stubSQLDriver struct {
	execCount atomic.Int64
	txBegun   atomic.Int64
	serverVer string
}

type stubSQLConnector struct {
	drv *stubSQLDriver
}

func (c *stubSQLConnector) Connect(context.Context) (sqldriver.Conn, error) {
	return &stubSQLConn{drv: c.drv}, nil
}

func (c *stubSQLConnector) Driver() sqldriver.Driver {
	return c.drv
}

func (d *stubSQLDriver) Open(string) (sqldriver.Conn, error) {
	return &stubSQLConn{drv: d}, nil
}

type stubSQLConn struct {
	drv    *stubSQLDriver
	closed bool
}

func (c *stubSQLConn) Prepare(query string) (sqldriver.Stmt, error) {
	return &stubSQLStmt{conn: c, query: query}, nil
}

func (c *stubSQLConn) Close() error {
	c.closed = true
	return nil
}

func (c *stubSQLConn) Begin() (sqldriver.Tx, error) {
	c.drv.txBegun.Add(1)
	return &stubSQLTx{}, nil
}

func (c *stubSQLConn) BeginTx(context.Context, sqldriver.TxOptions) (sqldriver.Tx, error) {
	c.drv.txBegun.Add(1)
	return &stubSQLTx{}, nil
}

func (c *stubSQLConn) ExecContext(_ context.Context, _ string, _ []sqldriver.NamedValue) (sqldriver.Result, error) {
	if c.closed {
		return nil, sqldriver.ErrBadConn
	}
	c.drv.execCount.Add(1)
	return stubSQLResult{}, nil
}

func (c *stubSQLConn) QueryContext(_ context.Context, _ string, _ []sqldriver.NamedValue) (sqldriver.Rows, error) {
	if c.closed {
		return nil, sqldriver.ErrBadConn
	}
	ver := c.drv.serverVer
	if ver == "" {
		ver = "5.7.44-MariaDB"
	}
	return &stubSQLRows{values: [][]sqldriver.Value{{ver}}}, nil
}

type stubSQLStmt struct {
	conn  *stubSQLConn
	query string
}

func (s *stubSQLStmt) Close() error  { return nil }
func (s *stubSQLStmt) NumInput() int { return -1 }
func (s *stubSQLStmt) Exec([]sqldriver.Value) (sqldriver.Result, error) {
	s.conn.drv.execCount.Add(1)
	return stubSQLResult{}, nil
}
func (s *stubSQLStmt) Query([]sqldriver.Value) (sqldriver.Rows, error) {
	ver := s.conn.drv.serverVer
	if ver == "" {
		ver = "5.7.44"
	}
	return &stubSQLRows{values: [][]sqldriver.Value{{ver}}}, nil
}

type stubSQLTx struct{}

func (*stubSQLTx) Commit() error   { return nil }
func (*stubSQLTx) Rollback() error { return nil }

type stubSQLResult struct{}

func (stubSQLResult) LastInsertId() (int64, error) { return 1, nil }
func (stubSQLResult) RowsAffected() (int64, error) { return 1, nil }

type stubSQLRows struct {
	values [][]sqldriver.Value
	idx    int
}

func (r *stubSQLRows) Columns() []string { return []string{"version"} }
func (r *stubSQLRows) Close() error      { return nil }
func (r *stubSQLRows) Next(dest []sqldriver.Value) error {
	if r.idx >= len(r.values) {
		return io.EOF
	}
	copy(dest, r.values[r.idx])
	r.idx++
	return nil
}

type versionRecordingDialect struct {
	baseTestDialect
	mu       sync.Mutex
	versions []string
}

func (d *versionRecordingDialect) ServerVersionSQL() string {
	return "select version()"
}

func (d *versionRecordingDialect) NewQueryGrammar(options contractsdriver.GrammarOptions) contractsquery.Grammar {
	if options.ServerVersion != nil {
		ver, err := options.ServerVersion()
		if err == nil {
			d.mu.Lock()
			d.versions = append(d.versions, ver)
			d.mu.Unlock()
		}
	}
	return querybuilder.NewBaseGrammar(options.Prefix)
}

type versionedTestDriver struct {
	contractsdriver.Driver
	dialect contractsdriver.Dialect
}

func (d versionedTestDriver) Dialect() contractsdriver.Dialect {
	return d.dialect
}

func setupPoolConfig(cfg *mocksconfig.Config) {
	cfg.EXPECT().GetInt("database.pool.max_idle_conns", 10).Return(10).Maybe()
	cfg.EXPECT().GetInt("database.pool.max_open_conns", 100).Return(100).Maybe()
	cfg.EXPECT().GetDuration("database.pool.conn_max_idletime", time.Duration(3600)).Return(time.Duration(3600)).Maybe()
	cfg.EXPECT().GetDuration("database.pool.conn_max_lifetime", time.Duration(3600)).Return(time.Duration(3600)).Maybe()
	cfg.EXPECT().GetBool(mock.Anything, mock.Anything).Return(false).Maybe()
	cfg.EXPECT().GetBool(mock.Anything).Return(false).Maybe()
	cfg.EXPECT().GetInt("database.slow_threshold", 200).Return(200).Maybe()
	cfg.EXPECT().GetString(mock.Anything, mock.Anything).Return("").Maybe()
	cfg.EXPECT().Get(mock.Anything).Return(nil).Maybe()
}

func TestTx_SqlTx_ExposesUnderlyingTxEvenWithTelemetryAndReturnsNilForPretend(t *testing.T) {
	t.Cleanup(databasedriver.CloseConnections)

	sqlDrv := &stubSQLDriver{serverVer: "8.0.36"}
	connector := &stubSQLConnector{drv: sqlDrv}
	pool := contractsdatabase.Pool{
		Writers: []contractsdatabase.Config{
			{Driver: "mysql", Connection: "sqltx_conn", Database: "app", Connector: connector},
		},
	}

	cfg := mocksconfig.NewConfig(t)
	setupPoolConfig(cfg)
	cfg.EXPECT().GetBool("telemetry.instrumentation.database.enabled", true).Return(true).Maybe()

	logger := mockslogger.NewLogger(t)
	logger.On("Trace", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return().Maybe()

	dialect := &versionRecordingDialect{}
	conn, err := databasedriver.Open(cfg, logger, pool, "sqltx_conn", nil, dialect)
	require.NoError(t, err)
	require.NotNil(t, conn)

	rawDriver := mocksdriver.NewDriver(t)
	rawDriver.EXPECT().Pool().Return(pool).Maybe()
	rawDriver.EXPECT().Grammar().Return(nil).Maybe()
	drv := versionedTestDriver{Driver: rawDriver, dialect: dialect}

	dbInstance, err := NewDB(context.Background(), cfg, drv, logger, conn, nil)
	require.NoError(t, err)

	// Force a non-nil instrument onto dbInstance to prove WrapTxBuilder does not hide *sql.Tx.
	inst := instrumentationdatabase.NewInstrument(pool, "sqltx_conn", nil)
	dbInstance.slot.store(conn, inst)

	// Non-transactional base Tx has nil SqlTx.
	assert.Nil(t, dbInstance.Tx.(*Tx).SqlTx())

	// Pretend transaction has nil SqlTx.
	_, err = dbInstance.Pretend(func(d contractsdb.DB) error {
		ptx, txErr := d.BeginTransaction()
		require.NoError(t, txErr)
		assert.Nil(t, ptx.(*Tx).SqlTx())
		return ptx.Rollback()
	})
	require.NoError(t, err)

	// Real transaction with non-nil telemetry instrument exposes *sql.Tx.
	tx, err := dbInstance.BeginTransaction()
	require.NoError(t, err)
	stdTx := tx.(*Tx).SqlTx()
	require.NotNil(t, stdTx)
	assert.IsType(t, (*sql.Tx)(nil), stdTx)
	require.NoError(t, tx.Rollback())

	// Pinned write-connection transaction also exposes *sql.Tx.
	wc, err := dbInstance.AcquireWriteConnection()
	require.NoError(t, err)
	defer func() { assert.NoError(t, wc.Close()) }()
	pinnedTx, err := wc.BeginTransaction()
	require.NoError(t, err)
	require.NotNil(t, pinnedTx.(*Tx).SqlTx())
	require.NoError(t, pinnedTx.Rollback())
}

func TestDB_BeginTransaction_PreservesServerVersionInRealAndPretendModes(t *testing.T) {
	t.Cleanup(databasedriver.CloseConnections)

	sqlDrv := &stubSQLDriver{serverVer: "10.6.18-MariaDB"}
	connector := &stubSQLConnector{drv: sqlDrv}
	pool := contractsdatabase.Pool{
		Writers: []contractsdatabase.Config{
			{Driver: "mysql", Connection: "ver_tx_conn", Database: "app", Connector: connector},
		},
	}

	cfg := mocksconfig.NewConfig(t)
	setupPoolConfig(cfg)
	logger := mockslogger.NewLogger(t)
	logger.On("Trace", mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return().Maybe()

	dialect := &versionRecordingDialect{}
	conn, err := databasedriver.Open(cfg, logger, pool, "ver_tx_conn", nil, dialect)
	require.NoError(t, err)

	rawDriver := mocksdriver.NewDriver(t)
	rawDriver.EXPECT().Pool().Return(pool).Maybe()
	rawDriver.EXPECT().Grammar().Return(nil).Maybe()
	drv := versionedTestDriver{Driver: rawDriver, dialect: dialect}

	dbInstance, err := NewDB(context.Background(), cfg, drv, logger, conn, nil)
	require.NoError(t, err)

	dialect.mu.Lock()
	dialect.versions = nil
	dialect.mu.Unlock()

	// Real transaction must supply ServerVersion to NewQueryGrammar and VersionSource.
	tx, err := dbInstance.BeginTransaction()
	require.NoError(t, err)
	require.NotNil(t, tx.(*Tx).components.VersionSource)
	ver, err := tx.(*Tx).components.VersionSource(context.Background())
	require.NoError(t, err)
	assert.Equal(t, "10.6.18-MariaDB", ver)
	require.NoError(t, tx.Rollback())

	dialect.mu.Lock()
	recordedReal := append([]string(nil), dialect.versions...)
	dialect.versions = nil
	dialect.mu.Unlock()
	assert.Contains(t, recordedReal, "10.6.18-MariaDB")

	// Pretend transaction must also retain ServerVersion without hitting live SQL writes.
	_, err = dbInstance.Pretend(func(d contractsdb.DB) error {
		ptx, txErr := d.BeginTransaction()
		require.NoError(t, txErr)
		require.NotNil(t, ptx.(*Tx).components.VersionSource)
		pver, verErr := ptx.(*Tx).components.VersionSource(context.Background())
		require.NoError(t, verErr)
		assert.Equal(t, "10.6.18-MariaDB", pver)
		return ptx.Commit()
	})
	require.NoError(t, err)

	dialect.mu.Lock()
	recordedPretend := append([]string(nil), dialect.versions...)
	dialect.mu.Unlock()
	assert.Contains(t, recordedPretend, "10.6.18-MariaDB")
}

func TestDB_ReconnectAndPurge_RefreshStaleRootAndUseBackgroundContext(t *testing.T) {
	t.Cleanup(databasedriver.CloseConnections)

	sqlDrv := &stubSQLDriver{serverVer: "8.0.36"}
	connector := &stubSQLConnector{drv: sqlDrv}
	pool := contractsdatabase.Pool{
		Writers: []contractsdatabase.Config{
			{Driver: "mysql", Connection: "reconnect_conn", Database: "app", Connector: connector},
		},
	}

	cfg := mocksconfig.NewConfig(t)
	cfg.EXPECT().GetString("database.default").Return("reconnect_conn").Maybe()
	cfg.EXPECT().Get("database.connections.reconnect_conn.via").Return(func() (contractsdriver.Driver, error) {
		d := mocksdriver.NewDriver(t)
		d.EXPECT().Pool().Return(pool).Maybe()
		d.EXPECT().Grammar().Return(nil).Maybe()
		return versionedTestDriver{Driver: d, dialect: &versionRecordingDialect{}}, nil
	}).Maybe()
	setupPoolConfig(cfg)

	rootDB, err := BuildDB(context.Background(), cfg, nil, "reconnect_conn", nil)
	require.NoError(t, err)
	require.NotNil(t, rootDB)

	// Reconnect via a short-lived request context; canceling reqCtx must NOT poison queries.m.
	reqCtx, cancel := context.WithCancel(context.Background())
	scoped := rootDB.WithContext(reqCtx)
	reconnected, err := scoped.Reconnect()
	require.NoError(t, err)
	require.NotNil(t, reconnected)

	cancel()
	cached := rootDB.queries.m["reconnect_conn"].(*DB)
	assert.Equal(t, context.Background(), cached.ctx)
	assert.NoError(t, cached.ctx.Err())

	// Root handle itself must work immediately after Reconnect without "sql: database is closed".
	require.NoError(t, rootDB.Statement("UPDATE users SET active = 1"))
	tx, err := rootDB.BeginTransaction()
	require.NoError(t, err)
	require.NoError(t, tx.Commit())

	// Purge invalidates the current pool; rootDB must lazily refresh on next operation.
	require.NoError(t, rootDB.Purge())
	oldConn, _ := rootDB.peekConnectionAndInstrument()
	require.NotNil(t, oldConn)
	assert.False(t, oldConn.IsCurrent())

	require.NoError(t, rootDB.Statement("UPDATE users SET active = 1"))
	refreshedConn, _ := rootDB.peekConnectionAndInstrument()
	require.NotNil(t, refreshedConn)
	assert.True(t, refreshedConn.IsCurrent())
	assert.NotSame(t, oldConn, refreshedConn)

	// Purge followed by AcquireWriteConnection and WithContext must also lazily refresh.
	require.NoError(t, rootDB.Purge())
	wc, err := rootDB.AcquireWriteConnection()
	require.NoError(t, err)
	require.NoError(t, wc.Close())

	require.NoError(t, rootDB.Purge())
	afterPurgeScoped := rootDB.WithContext(context.Background())
	require.NoError(t, afterPurgeScoped.Statement("UPDATE users SET active = 1"))
}

func TestDB_SessionScopedConnections_IsolateStateAndPropagatePretend(t *testing.T) {
	t.Cleanup(databasedriver.CloseConnections)

	primarySQL := &stubSQLDriver{}
	analyticsSQL := &stubSQLDriver{}
	primaryPool := contractsdatabase.Pool{
		Writers: []contractsdatabase.Config{
			{Driver: "mysql", Connection: "primary_sess", Database: "app", Connector: &stubSQLConnector{drv: primarySQL}},
		},
	}
	analyticsPool := contractsdatabase.Pool{
		Writers: []contractsdatabase.Config{
			{Driver: "mysql", Connection: "analytics_sess", Database: "analytics", Connector: &stubSQLConnector{drv: analyticsSQL}},
		},
	}

	cfg := mocksconfig.NewConfig(t)
	cfg.EXPECT().GetString("database.default").Return("primary_sess").Maybe()
	cfg.EXPECT().Get("database.connections.primary_sess.via").Return(func() (contractsdriver.Driver, error) {
		d := mocksdriver.NewDriver(t)
		d.EXPECT().Pool().Return(primaryPool).Maybe()
		d.EXPECT().Grammar().Return(nil).Maybe()
		return mysqlTestDriver{d}, nil
	}).Maybe()
	cfg.EXPECT().Get("database.connections.analytics_sess.via").Return(func() (contractsdriver.Driver, error) {
		d := mocksdriver.NewDriver(t)
		d.EXPECT().Pool().Return(analyticsPool).Maybe()
		d.EXPECT().Grammar().Return(nil).Maybe()
		return mysqlTestDriver{d}, nil
	}).Maybe()
	setupPoolConfig(cfg)

	rootDB, err := BuildDB(context.Background(), cfg, nil, "primary_sess", nil)
	require.NoError(t, err)

	// 1. Repeated Connection("analytics_sess") on the same WithContext session preserves state.
	reqDB := rootDB.WithContext(context.Background())
	reqDB.EnableQueryLog()
	a1 := reqDB.Connection("analytics_sess")
	a2 := reqDB.Connection("analytics_sess")
	assert.Same(t, a1, a2)

	a1.Sticky(true)
	a1.UseWriteConnectionWhenReading(true)
	_, err = a1.Table("events").Insert(map[string]any{"name": "click"})
	require.NoError(t, err)
	assert.True(t, a2.HasModifiedRecords())
	assert.Len(t, a2.GetQueryLog(), 1)
	assert.True(t, a2.(*DB).state.useWriter())

	// 2. Pretend propagates pretending == true to child Connection("analytics_sess") (zero real SQL writes).
	execBefore := analyticsSQL.execCount.Load()
	pretendLogs, err := rootDB.Pretend(func(d contractsdb.DB) error {
		childConn := d.Connection("analytics_sess")
		assert.True(t, childConn.(*DB).state.pretend())
		_, insertErr := childConn.Table("events").Insert(map[string]any{"name": "pretended"})
		return insertErr
	})
	require.NoError(t, err)
	assert.Equal(t, execBefore, analyticsSQL.execCount.Load(), "Pretend child connection must never execute real SQL writes")
	require.Len(t, pretendLogs, 1)
	assert.Contains(t, pretendLogs[0].SQL, "insert into")
	assert.Equal(t, "analytics_sess", pretendLogs[0].ConnectionName)

	// 3. Concurrent WithContext(context.Background()).Connection("analytics_sess") never shares mutable *DB state.
	sharedPoolConn, _ := rootDB.Connection("analytics_sess").(*DB).peekConnectionAndInstrument()
	const workers = 32
	handles := make([]*DB, workers)
	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sessionDB := rootDB.WithContext(context.Background())
			conn := sessionDB.Connection("analytics_sess").(*DB)
			if idx%2 == 0 {
				conn.EnableQueryLog()
				conn.RecordsHaveBeenModified(true)
			}
			handles[idx] = conn
		}(i)
	}
	wg.Wait()

	for i := 0; i < workers; i++ {
		connI, _ := handles[i].peekConnectionAndInstrument()
		assert.Same(t, sharedPoolConn, connI)
		if i%2 == 0 {
			assert.True(t, handles[i].HasModifiedRecords())
		} else {
			assert.False(t, handles[i].HasModifiedRecords())
		}
		for j := i + 1; j < workers; j++ {
			assert.NotSame(t, handles[i], handles[j])
		}
	}
}
