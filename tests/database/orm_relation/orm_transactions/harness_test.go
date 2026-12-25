// Package orm_transactions ports fedaco's transaction-with-models and database-transactions-manager
// suites onto Goravel's Go 1.27 generic ORM and DB facades, running against real file-backed SQLite
// databases.
package orm_transactions

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	frameworkconfig "github.com/gradii/framework/config"
	"github.com/gradii/framework/contracts/binding"
	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/contracts/foundation"
	"github.com/gradii/framework/database"
	frameworkdb "github.com/gradii/framework/database/db"
	"github.com/gradii/framework/foundation/json"
	mocksfoundation "github.com/gradii/framework/mocks/foundation"
	"github.com/gradii/framework/support/str"
	"github.com/gradii/framework/testing/utils"
	"github.com/gradii/sqlite"
)

var txOrmFactory func(foundation.Application) (any, error)

func TestMain(m *testing.M) {
	mockApp := &mocksfoundation.Application{}
	mockApp.EXPECT().GetJson().Return(json.New()).Maybe()
	mockApp.EXPECT().Singleton(mock.Anything, mock.Anything).Run(func(key any, callback func(foundation.Application) (any, error)) {
		if key == binding.Orm {
			txOrmFactory = callback
		}
	})
	(&database.ServiceProvider{}).Register(mockApp)
	sqlite.App = mockApp

	os.Exit(m.Run())
}

// newTransactionHarness opens a fresh file-backed SQLite database and returns both a Go 1.27
// *contractsorm.Orm handle and a DB facade sharing the same connection configuration.
func newTransactionHarness(t *testing.T) (*contractsorm.Orm, contractsdb.DB) {
	t.Helper()

	ormInstance, dbInstance, _, _ := newMultiConnectionHarnessWithCount(t, 1)
	return ormInstance, dbInstance
}

// newMultiConnectionTransactionHarness opens two separate file-backed SQLite databases (conn1.db
// and conn2.db under t.TempDir()) and returns a *contractsorm.Orm handle, a DB facade, and the two
// connection names (conn1, conn2).
func newMultiConnectionTransactionHarness(t *testing.T) (*contractsorm.Orm, contractsdb.DB, string, string) {
	t.Helper()

	return newMultiConnectionHarnessWithCount(t, 2)
}

func newMultiConnectionHarnessWithCount(t *testing.T, count int) (*contractsorm.Orm, contractsdb.DB, string, string) {
	t.Helper()
	require.NotNil(t, txOrmFactory, "txOrmFactory must be initialized by TestMain")

	tempDir := t.TempDir()
	cfg := frameworkconfig.NewApplication("")
	cfg.Add("database.pool", map[string]any{"max_open_conns": 1, "max_idle_conns": 1})

	connNames := make([]string, count)
	for i := 0; i < count; i++ {
		connName := "orm_tx_conn_" + str.Random(6)
		connNames[i] = connName
		dsn := "file:" + filepath.ToSlash(filepath.Join(tempDir, connName+".db")) + "?_pragma=foreign_keys(1)"
		nameCopy := connName
		cfg.Add("database.connections."+nameCopy, map[string]any{
			"driver": sqlite.Name,
			"dsn":    dsn,
			"via": func() (contractsdriver.Driver, error) {
				return sqlite.NewSqlite(cfg, nil, nameCopy), nil
			},
		})
	}
	cfg.Add("database.default", connNames[0])

	log := utils.NewTestLog()
	ctx := context.Background()

	dbInstance, err := frameworkdb.BuildDB(ctx, cfg, log, connNames[0], nil)
	require.NoError(t, err)

	app := &mocksfoundation.Application{}
	app.EXPECT().MakeConfig().Return(cfg)
	app.EXPECT().MakeLog().Return(log)
	app.EXPECT().MakeTelemetry().Return(nil)
	app.EXPECT().Fresh(mock.Anything).Maybe()

	rawOrm, err := txOrmFactory(app)
	require.NoError(t, err)
	engine, ok := rawOrm.(contractsorm.Engine)
	require.True(t, ok)
	ormInstance := contractsorm.Wrap(engine)
	require.NotNil(t, ormInstance)

	// Touch secondary connections up front so cleanup purges every pool this test opened.
	for _, name := range connNames[1:] {
		_ = dbInstance.Connection(name)
		_ = ormInstance.Connection(name)
	}

	t.Cleanup(func() {
		for _, name := range connNames {
			require.NoError(t, dbInstance.Purge(name))
		}
	})

	secondConn := ""
	if len(connNames) > 1 {
		secondConn = connNames[1]
	}

	return ormInstance, dbInstance, connNames[0], secondConn
}

func runTransactionSchema(t *testing.T, ormInstance *contractsorm.Orm, statements ...string) {
	t.Helper()

	for _, statement := range statements {
		_, err := ormInstance.Engine().NewQuery().Exec(statement)
		require.NoError(t, err, statement)
	}
}

type txSmokeUser struct {
	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name string `gorm:"column:name" db:"name"`
}

func (txSmokeUser) TableName() string { return "users" }

func TestTransactionHarnessSmoke(t *testing.T) {
	ormInstance, _ := newTransactionHarness(t)
	runTransactionSchema(t, ormInstance,
		`create table users (id integer primary key autoincrement, name text not null)`,
	)

	user := txSmokeUser{Name: "Alice"}
	require.NoError(t, ormInstance.Query[txSmokeUser]().Create(&user))
	require.NotZero(t, user.ID)

	reloaded, err := ormInstance.Query[txSmokeUser]().Where("id", user.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.Equal(t, "Alice", reloaded.Name)
}
