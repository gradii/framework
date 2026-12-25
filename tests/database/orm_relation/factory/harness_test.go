// Package factory ports the relation corpora of Laravel's Eloquent test suite (the tests/Database
// directory of laravel/framework) onto the framework's ORM, running each ported test against a real
// sqlite database.
//
// # Porting rule: relations are loaded explicitly
//
// Laravel lazy-loads a relation through property access: reading $user->posts runs the relation query
// and caches the result on the model. Go has no property-access magic, so a ported test must call the
// load function explicitly before asserting a relation's contents:
//
//   - tx.Query[User]().Load(&user, "Posts")        loads the relation even when it is already loaded
//   - tx.Query[User]().LoadMissing(&user, "Posts") loads it only when it is not already loaded
//   - tx.HasMany[Post](&user, "Posts")             typed relation builder, for relation reads and writes
//   - tx.Query[User]().With("Posts").Get()         eager loading, Laravel's with('posts')
//
// # Harness
//
// Every call to newRelationQuery opens a fresh sqlite database and returns a *contractsorm.Tx handle
// bound to it, so tests never share rows or schema. runRelationSchema creates the corpus's tables with
// plain DDL.
package factory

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

// newRelationQuery opens a fresh sqlite database for one test and returns a Go 1.27 generic *contractsorm.Tx
// handle bound to it.
//
// The database is a file under t.TempDir() — removed with the test — addressed by the driver's
// "file:" DSN form: unlike ":memory:", every pooled connection then sees the same database. The DSN
// pragma turns on foreign key enforcement for every connection, as Laravel's sqlite connection does
// by default, and database.pool is capped at one connection to keep a test's statements sequential.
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

// cloneEngineQuery returns an independent copy of the underlying low-level EngineQuery handle for
// tests that exercise EngineQuery directly (such as map-based Create or FactoryImpl).
func cloneEngineQuery(t *testing.T, tx *contractsorm.Tx) contractsorm.EngineQuery {
	t.Helper()

	cloner, ok := tx.EngineQuery().(contractsorm.QueryWithClone)
	require.True(t, ok, "the ORM query must support Clone so one chain cannot leak into the next")

	return cloner.Clone()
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
// runRelationSchema, an insert through the ORM, and a read-back through a generic Query[T].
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
