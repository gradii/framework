package integration

import (
	"context"
	"path/filepath"
	"testing"

	frameworkconfig "github.com/gradii/framework/config"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	frameworkdb "github.com/gradii/framework/database/db"
	databasegorm "github.com/gradii/framework/database/gorm"
	"github.com/gradii/framework/support/str"
	"github.com/gradii/framework/testing/utils"

	"github.com/gradii/sqlite"
	"github.com/stretchr/testify/require"
)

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

// newMultiConnectionQueries opens two distinct file-backed sqlite databases for one test — the
// corpus's default connection and "second_connection" — registered together in the same config so
// models declaring Connection() == "second_connection" automatically route and refresh onto the
// second database when queried from defaultTx, while explicit second-connection reads and writes
// run directly on secondTx. Both connection pools are purged at test cleanup.
func newMultiConnectionQueries(t *testing.T) (*contractsorm.Tx, *contractsorm.Tx) {
	t.Helper()

	tempDir := t.TempDir()
	defaultConn := "orm_relation_" + str.Random(6)
	secondSource := "orm_relation_second_" + str.Random(6)
	defaultDSN := "file:" + filepath.ToSlash(filepath.Join(tempDir, "relation.db")) + "?_pragma=foreign_keys(1)"
	secondDSN := "file:" + filepath.ToSlash(filepath.Join(tempDir, "second.db")) + "?_pragma=foreign_keys(1)"

	config := frameworkconfig.NewApplication("")
	config.Add("database.default", defaultConn)
	config.Add("database.pool", map[string]any{"max_open_conns": 1, "max_idle_conns": 1})
	config.Add("database.connections."+defaultConn, map[string]any{
		"driver": sqlite.Name,
		"dsn":    defaultDSN,
		"via": func() (contractsdriver.Driver, error) {
			return sqlite.NewSqlite(config, nil, defaultConn), nil
		},
	})
	config.Add("database.connections."+secondSource, map[string]any{
		"driver": sqlite.Name,
		"dsn":    secondDSN,
		"via": func() (contractsdriver.Driver, error) {
			return sqlite.NewSqlite(config, nil, secondSource), nil
		},
	})
	config.Add("database.connections.second_connection", map[string]any{
		"driver": sqlite.Name,
		"dsn":    secondDSN,
		"via": func() (contractsdriver.Driver, error) {
			return sqlite.NewSqlite(config, nil, secondSource), nil
		},
	})

	ctx := context.Background()
	log := utils.NewTestLog()

	defaultDB, err := frameworkdb.BuildDB(ctx, config, log, defaultConn, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, defaultDB.Purge()) })

	secondDB, err := frameworkdb.BuildDB(ctx, config, log, "second_connection", nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, secondDB.Purge()) })

	defaultQuery, _, err := databasegorm.BuildQuery(ctx, config, defaultConn, log, nil, nil)
	require.NoError(t, err)

	secondQuery, _, err := databasegorm.BuildQuery(ctx, config, "second_connection", log, nil, nil)
	require.NoError(t, err)

	return contractsorm.NewTx(defaultQuery), contractsorm.NewTx(secondQuery)
}

func cloneEngineQuery(t *testing.T, tx *contractsorm.Tx) contractsorm.EngineQuery {
	t.Helper()

	cloner, ok := tx.EngineQuery().(contractsorm.QueryWithClone)
	require.True(t, ok, "the ORM query must support Clone so one chain cannot leak into the next")

	return cloner.Clone()
}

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
