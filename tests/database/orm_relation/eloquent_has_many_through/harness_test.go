// Package eloquent_has_many_through ports Laravel's
// tests/Integration/Database/EloquentHasManyThroughTest.php onto the framework's ORM, running each
// ported test against a real sqlite database.
//
// # Porting rule: relations are loaded explicitly
//
// Laravel lazy-loads a relation through property access: reading $user->teamMates runs the relation
// query and caches the result on the model. Go has no property-access magic, so a ported test must
// call the load function explicitly before asserting a relation's contents:
//
//   - tx.Query[User]().Load(&user, "TeamMates")        loads the relation even when it is already loaded
//   - tx.Query[User]().LoadMissing(&user, "TeamMates") loads it only when it is not already loaded
//   - tx.HasManyThrough[User](&user, "TeamMates")      the typed relation query/writer object
//   - tx.Query[User]().With("TeamMates").Get()         eager loading, Laravel's with('teamMates')
//
// # Harness
//
// Every call to newRelationQuery opens a fresh sqlite database and returns an ORM handle bound to it,
// so tests never share rows or schema. runRelationSchema creates the corpus's tables with plain DDL.
package eloquent_has_many_through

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

// runRelationSchema executes DDL statements, one statement per string, against the test's database.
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
