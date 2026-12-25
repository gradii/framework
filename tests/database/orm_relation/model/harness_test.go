// Package model ports Laravel's DatabaseEloquentModelTest.php corpus and model/WithZero/connection
// integration tests onto the framework's Go 1.27 generic ORM, running against real sqlite databases.
package model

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

// newRelationQuery opens a fresh sqlite database for one test and returns a Go 1.27 generic *Tx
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

	// The DB handle owns the connection: BuildQuery below shares the same pool, so the purge at
	// cleanup closes both.
	db, err := frameworkdb.BuildDB(ctx, config, log, connection, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Purge()) })

	query, _, err := databasegorm.BuildQuery(ctx, config, connection, log, nil, nil)
	require.NoError(t, err)

	return contractsorm.NewTx(query)
}

// newVariedConnectionQueries opens three isolated file-backed sqlite databases under one config —
// a random database.default connection, "non_default", and "different_connection" — so relation
// queries started from "non_default" can prove both connection inheritance (when a related model
// declares no Connection()) and explicit connection switching (when a related model implements
// ModelWithConnection returning "different_connection") without leaking onto database.default.
func newVariedConnectionQueries(t *testing.T) (defaultQuery, nonDefaultQuery, differentQuery *contractsorm.Tx) {
	t.Helper()

	tempDir := t.TempDir()
	defaultConn := "orm_relation_" + str.Random(6)

	config := frameworkconfig.NewApplication("")
	config.Add("database.default", defaultConn)
	config.Add("database.pool", map[string]any{"max_open_conns": 1, "max_idle_conns": 1})

	register := func(name, filename string) {
		dsn := "file:" + filepath.ToSlash(filepath.Join(tempDir, filename)) + "?_pragma=foreign_keys(1)"
		config.Add("database.connections."+name, map[string]any{
			"driver": sqlite.Name,
			"dsn":    dsn,
			"via": func() (contractsdriver.Driver, error) {
				return sqlite.NewSqlite(config, nil, name), nil
			},
		})
	}

	register(defaultConn, "default.db")
	register("non_default", "non_default.db")
	register("different_connection", "different_connection.db")

	ctx := context.Background()
	log := utils.NewTestLog()

	open := func(name string) *contractsorm.Tx {
		db, err := frameworkdb.BuildDB(ctx, config, log, name, nil)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, db.Purge()) })

		query, _, err := databasegorm.BuildQuery(ctx, config, name, log, nil, nil)
		require.NoError(t, err)

		return contractsorm.NewTx(query)
	}

	return open(defaultConn), open("non_default"), open("different_connection")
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

// relationSmokeUser is the corpus's plain users row: an auto-incrementing integer key and a name.
type relationSmokeUser struct {
	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name string `gorm:"column:name" db:"name"`
}

func (relationSmokeUser) TableName() string { return "users" }

// TestRelationHarnessSmoke proves the harness end to end: a fresh database, a schema through
// runRelationSchema, an insert through the ORM, and a read-back on an isolated typed query.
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
