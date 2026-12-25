// Package eloquent_cursor_paginate ports Laravel's
// tests/Integration/Database/EloquentCursorPaginateTest.php onto the framework's ORM and DB query
// builder, running each ported test against a real sqlite database.
//
// # Harness
//
// Every call to newRelationQuery or newRelationQueryAndDB opens a fresh sqlite database and returns
// an ORM handle (and, when needed for toBase()/union queries, the matching DB handle) bound to the
// same pooled connection, so tests never share rows or schema.
package eloquent_cursor_paginate

import (
	"context"
	"path/filepath"
	"testing"

	frameworkconfig "github.com/gradii/framework/config"
	contractsdb "github.com/gradii/framework/contracts/database/db"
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

	tx, _ := newRelationQueryAndDB(t)
	return tx
}

// newRelationQueryAndDB returns both the ORM handle and the DB query facade bound to the same pooled
// sqlite database so tests porting Laravel's `->toBase()->union(...)` chains can run against the
// rows seeded through the ORM.
func newRelationQueryAndDB(t *testing.T) (*contractsorm.Tx, contractsdb.DB) {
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

	return contractsorm.NewTx(query), db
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
