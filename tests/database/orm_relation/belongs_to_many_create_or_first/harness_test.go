// Package belongs_to_many_create_or_first ports the BelongsToMany createOrFirst corpus of Laravel's
// Eloquent test suite onto the framework's ORM, running each ported test against a real sqlite database.
package belongs_to_many_create_or_first

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"

	frameworkconfig "github.com/gradii/framework/config"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	frameworkdb "github.com/gradii/framework/database/db"
	databasedriver "github.com/gradii/framework/database/driver"
	databasegorm "github.com/gradii/framework/database/gorm"
	"github.com/gradii/framework/support/str"
	"github.com/gradii/framework/testing/utils"

	"github.com/gradii/sqlite"
	sqlitecontracts "github.com/gradii/sqlite/contracts"
	"github.com/stretchr/testify/require"
)

// newRelationQuery opens a fresh sqlite database for one test and returns a Go 1.27 generic ORM
// session handle bound to it.
func newRelationQuery(t *testing.T) *contractsorm.Tx {
	t.Helper()

	connection := "orm_relation_" + str.Random(6)
	dsn := "file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "relation.db")) + "?_pragma=foreign_keys(1)"

	config := frameworkconfig.NewApplication("")
	config.Add("database.default", connection)
	config.Add("database.pool", map[string]any{"max_open_conns": 1, "max_idle_conns": 1})
	config.Add("database.connections."+connection, map[string]any{
		"driver": sqlite.Name,
		"dsn":    dsn,
		"via": func() (contractsdriver.Driver, error) {
			return sqlite.NewSqlite(config, nil, connection), nil
		},
	})

	ctx := context.Background()
	log := utils.NewTestLog()

	db, err := frameworkdb.BuildDB(ctx, config, log, connection, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Purge()) })

	query, _, err := databasegorm.BuildQuery(ctx, config, connection, log, nil, nil)
	require.NoError(t, err)

	return contractsorm.NewTx(query)
}

// runRelationSchema executes DDL statements, one statement per string — sqlite executes a single
// statement per Exec — against the test's database.
func runRelationSchema(t *testing.T, tx *contractsorm.Tx, statements ...string) {
	t.Helper()

	for _, statement := range statements {
		_, err := tx.Exec(statement)
		require.NoError(t, err, statement)
	}
}

type relationSmokeUser struct {
	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name string `gorm:"column:name" db:"name"`
}

func (relationSmokeUser) TableName() string { return "users" }

func TestRelationHarnessSmoke(t *testing.T) {
	tx := newRelationQuery(t)
	runRelationSchema(t, tx, `create table users (id integer primary key autoincrement, name text)`)

	user := relationSmokeUser{Name: "Taylor"}
	require.NoError(t, tx.Query[relationSmokeUser]().Create(&user))
	require.NotZero(t, user.ID, "Create must read the generated key back")

	reloaded, err := tx.Query[relationSmokeUser]().Where("id", user.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.Equal(t, user.ID, reloaded.ID)
	require.Equal(t, "Taylor", reloaded.Name)
}

// splitRelationHandle is the read/write-split fixture: one ORM handle whose reads resolve to a
// reader pool pointed at a second sqlite file while its writes land in the writer pool — Laravel's
// $readPdo/$pdo split — plus the raw writer and reader pools a test seeds and asserts through.
type splitRelationHandle struct {
	tx     *contractsorm.Tx
	writer *sql.DB
	reader *sql.DB
}

// newSplitRelationQuery opens a sqlite connection whose reader pool is a *different* file from its
// writer pool: writes land in writeDsn, reads resolve to readDsn.
func newSplitRelationQuery(t *testing.T, writeDsn, readDsn string) splitRelationHandle {
	t.Helper()

	connection := "orm_relation_split_" + str.Random(6)

	config := frameworkconfig.NewApplication("")
	config.Add("database.default", connection)
	config.Add("database.pool", map[string]any{"max_open_conns": 1, "max_idle_conns": 1})
	config.Add("database.connections."+connection, map[string]any{
		"driver": sqlite.Name,
		"dsn":    writeDsn,
		"via": func() (contractsdriver.Driver, error) {
			return sqlite.NewSqlite(config, nil, connection), nil
		},
	})
	config.Add("database.connections."+connection+".read", []sqlitecontracts.Config{{Dsn: readDsn}})

	ctx := context.Background()
	log := utils.NewTestLog()

	db, err := frameworkdb.BuildDB(ctx, config, log, connection, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Purge()) })

	driver := sqlite.NewSqlite(config, nil, connection)
	pool := driver.Pool()
	require.NotEmpty(t, pool.Readers, "the driver must expose a reader pool from the read config")

	dialect, err := databasedriver.ResolveDialect(driver)
	require.NoError(t, err)
	conn, err := databasedriver.Open(config, frameworkdb.NewLogger(config, log), pool, connection, nil, dialect)
	require.NoError(t, err)
	require.NotSame(t, conn.Writer(), conn.Reader(), "the reader pool must be a distinct handle from the writer")

	query, _, err := databasegorm.BuildQuery(ctx, config, connection, log, nil, nil)
	require.NoError(t, err)

	return splitRelationHandle{tx: contractsorm.NewTx(query), writer: conn.Writer(), reader: conn.Reader()}
}

// countRows returns how many rows a table holds in the given raw pool — the split fixture's
// instrument for "nothing was written here".
func countRows(t *testing.T, db *sql.DB, table string) int64 {
	t.Helper()

	var n int64
	require.NoError(t, db.QueryRowContext(context.Background(), "select count(*) from "+table).Scan(&n))

	return n
}
