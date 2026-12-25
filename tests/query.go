package tests

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"slices"

	"github.com/gradii/framework/contracts/config"
	"github.com/gradii/framework/contracts/database"
	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	"github.com/gradii/framework/contracts/database/orm"
	contractsdocker "github.com/gradii/framework/contracts/testing/docker"
	databasedb "github.com/gradii/framework/database/db"
	databasedriver "github.com/gradii/framework/database/driver"
	databasegorm "github.com/gradii/framework/database/gorm"
	mocksconfig "github.com/gradii/framework/mocks/config"
	"github.com/gradii/framework/process"
	"github.com/gradii/framework/support/env"
	"github.com/gradii/framework/support/str"
	"github.com/gradii/framework/testing/utils"

	"github.com/gradii/mysql"
	mysqlcontracts "github.com/gradii/mysql/contracts"
	"github.com/gradii/postgres"
	postgrescontracts "github.com/gradii/postgres/contracts"
	"github.com/gradii/sqlite"
	sqlitecontracts "github.com/gradii/sqlite/contracts"
	"github.com/gradii/sqlserver"
	sqlservercontracts "github.com/gradii/sqlserver/contracts"
)

type TestQuery struct {
	config config.Config
	db     contractsdb.DB
	driver contractsdriver.Driver
	query  orm.EngineQuery
}

func NewTestQuery(ctx context.Context, driver contractsdriver.Driver, config config.Config, connection string) (*TestQuery, error) {
	driver = withDatabaseFixture(driver)
	pool := driver.Pool()
	dialect, err := databasedriver.ResolveDialect(driver)
	if err != nil {
		return nil, err
	}
	logger := databasedb.NewLogger(config, utils.NewTestLog())
	conn, err := databasedriver.Open(config, logger, pool, connection, nil, dialect)
	if err != nil {
		return nil, err
	}

	db, err := databasedb.NewDB(ctx, config, driver, logger, conn, nil)
	if err != nil {
		return nil, err
	}

	var writer *sql.DB
	if conn != nil {
		writer = conn.Writer()
	}

	options := contractsdriver.GrammarOptions{Driver: pool.Writers[0].Driver, Prefix: pool.Writers[0].Prefix}
	if conn != nil {
		options.ServerVersion = func() (string, error) { return conn.ServerVersion(ctx) }
	}
	components, err := databasedriver.ResolveQueryComponents(dialect, options)
	if err != nil {
		return nil, err
	}
	if conn != nil {
		components.VersionSource = conn.ServerVersion
	}
	testQuery := &TestQuery{
		config: config,
		db:     db,
		driver: driver,
		query:  databasegorm.NewOrmBuilder(ctx, config, pool.Writers[0], writer, nil, driver.Grammar(), utils.NewTestLog(), nil, nil, components),
	}

	return testQuery, nil
}

func (r *TestQuery) CreateTable(testTables ...TestTable) {
	driverName := r.driver.Pool().Writers[0].Driver

	for table, callback := range newTestTables(driverName, r.Driver().Grammar()).All() {
		if (len(testTables) == 0 && table != TestTableSchema) || slices.Contains(testTables, table) {
			sqls, err := callback()
			if err != nil {
				panic(fmt.Sprintf("create table %v failed: %v", table, err))
			}

			for _, sql := range sqls {
				if _, err = r.query.Exec(sql); err != nil {
					panic(fmt.Sprintf("create table %v failed: %v", table, err))
				}
			}
		}
	}
}

func (r *TestQuery) Config() config.Config {
	return r.config
}

func (r *TestQuery) DB() contractsdb.DB {
	return r.db
}

func (r *TestQuery) Driver() contractsdriver.Driver {
	return r.driver
}

func (r *TestQuery) MockConfig() *mocksconfig.Config {
	return r.config.(*mocksconfig.Config)
}

// EngineQuery returns a new engine query builder instance, cloning r.query so suites chaining
// clauses per subtest do not accumulate state on the shared fixture handle.
func (r *TestQuery) EngineQuery() orm.EngineQuery {
	if cloner, ok := r.query.(orm.QueryWithClone); ok {
		return cloner.Clone()
	}

	return r.query
}

// Query returns a new strongly-typed Query[T] bound to model struct T, the way Orm.Query[T]() does.
func (r *TestQuery) Query[T any]() orm.Query[T] {
	return orm.FromQuery[T](r.EngineQuery())
}

// Tx returns a multi-model transaction/session handle wrapping a fresh EngineQuery clone.
func (r *TestQuery) Tx() *orm.Tx {
	return orm.NewTx(r.EngineQuery())
}

func (r *TestQuery) WithSchema(schema string) {
	dbConfig := r.driver.Pool().Writers[0]
	if dbConfig.Driver != postgres.Name && dbConfig.Driver != sqlserver.Name {
		panic(fmt.Sprintf("%s does not support schema", dbConfig.Driver))
	}

	if _, err := r.query.Exec(fmt.Sprintf(`CREATE SCHEMA "%s"`, schema)); err != nil {
		panic(fmt.Sprintf("create schema %s failed: %v", schema, err))
	}

	if dbConfig.Driver == sqlserver.Name {
		return
	}

	r.MockConfig().EXPECT().Add(fmt.Sprintf("database.connections.%s.schema", dbConfig.Connection), schema)
	r.config.Add(fmt.Sprintf("database.connections.%s.schema", dbConfig.Connection), schema)

	query, _, err := databasegorm.BuildQuery(context.Background(), r.config, dbConfig.Connection, utils.NewTestLog(), nil, nil)
	if err != nil {
		panic(fmt.Sprintf("connect to %s failed: %v", dbConfig.Connection, err))
	}

	r.query = query
}

type TestQueryBuilder struct {
}

func NewTestQueryBuilder() *TestQueryBuilder {
	return &TestQueryBuilder{}
}

func (r *TestQueryBuilder) All(prefix string, singular bool) map[string]*TestQuery {
	postgresTestQuery := r.Postgres(prefix, singular)
	mysqlTestQuery := r.Mysql(prefix, singular)
	sqliteTestQuery := r.Sqlite(prefix, singular)

	queries := map[string]*TestQuery{
		postgresTestQuery.Driver().Pool().Writers[0].Driver: postgresTestQuery,
		mysqlTestQuery.Driver().Pool().Writers[0].Driver:    mysqlTestQuery,
		sqliteTestQuery.Driver().Pool().Writers[0].Driver:   sqliteTestQuery,
	}

	if env.IsX86() {
		sqlserverTestQuery := r.Sqlserver(prefix, singular)
		queries[sqlserverTestQuery.Driver().Pool().Writers[0].Driver] = sqlserverTestQuery
	}

	return queries
}

func (r *TestQueryBuilder) AllWithTimezone(timezone string) map[string]*TestQuery {
	postgresTestQuery := r.PostgresWithTimezone(timezone)
	mysqlTestQuery := r.MysqlWithTimezone(timezone)

	sqliteTestQuery := r.SqliteWithTimezone(timezone)

	queries := map[string]*TestQuery{
		postgresTestQuery.Driver().Pool().Writers[0].Driver: postgresTestQuery,
		mysqlTestQuery.Driver().Pool().Writers[0].Driver:    mysqlTestQuery,
		sqliteTestQuery.Driver().Pool().Writers[0].Driver:   sqliteTestQuery,
	}

	if env.IsX86() {
		sqlserverTestQuery := r.SqlserverWithTimezone(timezone)
		queries[sqlserverTestQuery.Driver().Pool().Writers[0].Driver] = sqlserverTestQuery
	}

	return queries
}

func (r *TestQueryBuilder) AllWithReadWrite() map[string]map[string]*TestQuery {
	queries := map[string]map[string]*TestQuery{
		postgres.Name: r.PostgresWithReadWrite(),
		mysql.Name:    r.MysqlWithReadWrite(),
		sqlite.Name:   r.SqliteWithReadWrite(),
	}

	if env.IsX86() {
		queries[sqlserver.Name] = r.SqlserverWithReadWrite()
	}

	return queries
}

func (r *TestQueryBuilder) Mysql(prefix string, singular bool) *TestQuery {
	testQuery, _ := r.single(mysql.Name, prefix, "UTC", singular)
	return testQuery
}

func (r *TestQueryBuilder) MysqlWithTimezone(timezone string) *TestQuery {
	testQuery, _ := r.single(mysql.Name, "", timezone, false)
	return testQuery
}

func (r *TestQueryBuilder) MysqlWithReadWrite() map[string]*TestQuery {
	return r.readWriteMix(mysql.Name)
}

func (r *TestQueryBuilder) Postgres(prefix string, singular bool) *TestQuery {
	testQuery, _ := r.single(postgres.Name, prefix, "UTC", singular)
	return testQuery
}

func (r *TestQueryBuilder) PostgresWithTimezone(timezone string) *TestQuery {
	testQuery, _ := r.single(postgres.Name, "", timezone, false)
	return testQuery
}

func (r *TestQueryBuilder) PostgresWithReadWrite() map[string]*TestQuery {
	return r.readWriteMix(postgres.Name)
}

func (r *TestQueryBuilder) Sqlite(prefix string, singular bool) *TestQuery {
	connection := sqlite.Name + "_" + str.Random(6)
	mockConfig := &mocksconfig.Config{}
	docker := newSqliteFixture(fmt.Sprintf("%s_%s", testDatabase, str.Random(6)))
	err := docker.Build()
	if err != nil {
		panic(err)
	}
	recordCreatedDatabase(docker.Config())

	mockDatabaseConfig(mockConfig, database.Config{
		Driver:     sqlite.Name,
		Database:   docker.Config().Database,
		Connection: connection,
		Prefix:     prefix,
		Singular:   singular,
	})

	ctx := context.WithValue(context.Background(), testContextKey, "goravel")
	driver := sqlite.NewSqlite(mockConfig, utils.NewTestLog(), connection)
	testQuery, err := NewTestQuery(ctx, driver, mockConfig, connection)
	if err != nil {
		panic(err)
	}

	return testQuery
}

func (r *TestQueryBuilder) SqliteWithTimezone(timezone string) *TestQuery {
	connection := sqlite.Name
	mockConfig := &mocksconfig.Config{}
	docker := newSqliteFixture(fmt.Sprintf("%s_%s", testDatabase, str.Random(6)))
	err := docker.Build()
	if err != nil {
		panic(err)
	}
	recordCreatedDatabase(docker.Config())

	mockDatabaseConfig(mockConfig, database.Config{
		Driver:     sqlite.Name,
		Database:   docker.Config().Database,
		Connection: connection,
		Timezone:   timezone,
	})

	ctx := context.WithValue(context.Background(), testContextKey, "goravel")
	driver := sqlite.NewSqlite(mockConfig, utils.NewTestLog(), connection)
	testQuery, err := NewTestQuery(ctx, driver, mockConfig, connection)
	if err != nil {
		panic(err)
	}

	return testQuery
}

func (r *TestQueryBuilder) SqliteWithReadWrite() map[string]*TestQuery {
	writeTestQuery := r.Sqlite("", false)
	readTestQuery := r.Sqlite("", false)

	return map[string]*TestQuery{
		"write": writeTestQuery,
		"read":  readTestQuery,
		"mix": r.mix(sqlite.Name, contractsdocker.DatabaseConfig{
			Database: writeTestQuery.Driver().Pool().Writers[0].Database,
		}, contractsdocker.DatabaseConfig{
			Database: readTestQuery.Driver().Pool().Writers[0].Database,
		}),
	}
}

func (r *TestQueryBuilder) Sqlserver(prefix string, singular bool) *TestQuery {
	testQuery, _ := r.single(sqlserver.Name, prefix, "UTC", singular)
	return testQuery
}

func (r *TestQueryBuilder) SqlserverWithTimezone(timezone string) *TestQuery {
	testQuery, _ := r.single(sqlserver.Name, "", timezone, false)
	return testQuery
}

func (r *TestQueryBuilder) SqlserverWithReadWrite() map[string]*TestQuery {
	return r.readWriteMix(sqlserver.Name)
}

func (r *TestQueryBuilder) single(driver, prefix, timezone string, singular bool) (*TestQuery, contractsdocker.DatabaseDriver) {
	var (
		dockerDriver   contractsdocker.DatabaseDriver
		databaseDriver contractsdriver.Driver

		connection = driver + "_" + str.Random(6)
		mockConfig = &mocksconfig.Config{}
	)

	switch driver {
	case postgres.Name:
		dockerDriver = newDatabaseFixture(postgres.Name, testDatabase, testUsername, testPassword, mockConfig, connection)
		databaseDriver = postgres.NewPostgres(mockConfig, utils.NewTestLog(), process.New(), connection)
	case mysql.Name:
		dockerDriver = newDatabaseFixture(mysql.Name, testDatabase, testUsername, testPassword, mockConfig, connection)
		databaseDriver = mysql.NewMysql(mockConfig, utils.NewTestLog(), process.New(), connection)
		if os.Getenv("GORAVEL_TEST_MARIADB") == "1" {
			dockerDriver.Image(contractsdocker.Image{
				Repository: "mariadb", Tag: "11.8",
				Env: []string{"MYSQL_ROOT_PASSWORD=" + testPassword, "MYSQL_DATABASE=" + testDatabase,
					"MYSQL_USER=" + testUsername, "MYSQL_PASSWORD=" + testPassword},
				ExposedPorts: []string{"3306"},
			})
		}
	case sqlserver.Name:
		dockerDriver = newDatabaseFixture(sqlserver.Name, testDatabase, testUsername, testPassword, mockConfig, connection)
		databaseDriver = sqlserver.NewSqlserver(mockConfig, utils.NewTestLog(), process.New(), connection)
		// The driver defaults to `:latest`, which now resolves to SQL Server
		// 2025. Its SQLPAL layer needs a newer kernel than the 5.4 of the CNB
		// runners, where the container aborts with
		// `ASSERT ... sqlpalstubs.cpp Line=887` and never opens its port, so
		// the tests wait out the whole retry budget and panic. Pin the tag to a
		// release whose SQLPAL still supports that kernel.
		dockerDriver.Image(contractsdocker.Image{
			Repository:   "mcr.microsoft.com/mssql/server",
			Tag:          testSqlserverImageTag,
			Env:          []string{"ACCEPT_EULA=Y", "MSSQL_SA_PASSWORD=" + testPassword, "MSSQL_MEMORY_LIMIT_MB=2048"},
			ExposedPorts: []string{"1433"},
		})
	}

	container := NewContainer(dockerDriver)
	if driver == mysql.Name && os.Getenv("GORAVEL_TEST_MARIADB") == "1" {
		container.name = "MariaDB_11.8"
	}
	containerInstance, err := container.Build()
	if err != nil {
		panic(err)
	}
	recordCreatedDatabase(containerInstance.Config())

	// goravel/*:docker.go#resetConfigPort
	mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.write", connection)).Return(nil)
	mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.read", connection)).Return(nil)
	mockConfig.EXPECT().Add(fmt.Sprintf("database.connections.%s.port", connection), containerInstance.Config().Port)

	if err := containerInstance.Ready(); err != nil {
		panic(err)
	}

	mockDatabaseConfigWithoutWriteAndRead(mockConfig, database.Config{
		Driver:     driver,
		Host:       containerInstance.Config().Host,
		Port:       containerInstance.Config().Port,
		Username:   containerInstance.Config().Username,
		Password:   containerInstance.Config().Password,
		Database:   containerInstance.Config().Database,
		Connection: connection,
		Prefix:     prefix,
		Singular:   singular,
		Timezone:   timezone,
	})

	ctx := context.WithValue(context.Background(), testContextKey, "goravel")
	testQuery, err := NewTestQuery(ctx, databaseDriver, mockConfig, connection)
	if err != nil {
		panic(err)
	}

	return testQuery, containerInstance
}

func (r *TestQueryBuilder) readWriteMix(driver string) map[string]*TestQuery {
	writeTestQuery, writeDatabaseDriver := r.single(driver, "", "UTC", false)
	readTestQuery, readDatabaseDriver := r.single(driver, "", "UTC", false)

	return map[string]*TestQuery{
		"write": writeTestQuery,
		"read":  readTestQuery,
		"mix":   r.mix(driver, writeDatabaseDriver.Config(), readDatabaseDriver.Config()),
	}
}

func (r *TestQueryBuilder) mix(driver string, writeDatabaseConfig, readDatabaseConfig contractsdocker.DatabaseConfig) *TestQuery {
	var (
		databaseDriver contractsdriver.Driver

		connection = driver + "_" + str.Random(6)
		mockConfig = &mocksconfig.Config{}
	)

	switch driver {
	case postgres.Name:
		databaseDriver = postgres.NewPostgres(mockConfig, utils.NewTestLog(), process.New(), connection)
		mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.write", connection)).Return([]postgrescontracts.Config{
			{
				Host:     writeDatabaseConfig.Host,
				Port:     writeDatabaseConfig.Port,
				Username: writeDatabaseConfig.Username,
				Password: writeDatabaseConfig.Password,
				Database: writeDatabaseConfig.Database,
			},
		})
		mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.read", connection)).Return([]postgrescontracts.Config{
			{
				Host:     readDatabaseConfig.Host,
				Port:     readDatabaseConfig.Port,
				Username: readDatabaseConfig.Username,
				Password: readDatabaseConfig.Password,
				Database: readDatabaseConfig.Database,
			},
		})

	case mysql.Name:
		databaseDriver = mysql.NewMysql(mockConfig, utils.NewTestLog(), process.New(), connection)
		mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.write", connection)).Return([]mysqlcontracts.Config{
			{
				Host:     writeDatabaseConfig.Host,
				Port:     writeDatabaseConfig.Port,
				Username: writeDatabaseConfig.Username,
				Password: writeDatabaseConfig.Password,
				Database: writeDatabaseConfig.Database,
			},
		})
		mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.read", connection)).Return([]mysqlcontracts.Config{
			{
				Host:     readDatabaseConfig.Host,
				Port:     readDatabaseConfig.Port,
				Username: readDatabaseConfig.Username,
				Password: readDatabaseConfig.Password,
				Database: readDatabaseConfig.Database,
			},
		})
	case sqlserver.Name:
		databaseDriver = sqlserver.NewSqlserver(mockConfig, utils.NewTestLog(), process.New(), connection)
		mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.write", connection)).Return([]sqlservercontracts.Config{
			{
				Host:     writeDatabaseConfig.Host,
				Port:     writeDatabaseConfig.Port,
				Username: writeDatabaseConfig.Username,
				Password: writeDatabaseConfig.Password,
				Database: writeDatabaseConfig.Database,
			},
		})
		mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.read", connection)).Return([]sqlservercontracts.Config{
			{
				Host:     readDatabaseConfig.Host,
				Port:     readDatabaseConfig.Port,
				Username: readDatabaseConfig.Username,
				Password: readDatabaseConfig.Password,
				Database: readDatabaseConfig.Database,
			},
		})
	case sqlite.Name:
		databaseDriver = sqlite.NewSqlite(mockConfig, utils.NewTestLog(), connection)
		mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.write", connection)).Return([]sqlitecontracts.Config{
			{
				Database: writeDatabaseConfig.Database,
			},
		})
		mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.read", connection)).Return([]sqlitecontracts.Config{
			{
				Database: readDatabaseConfig.Database,
			},
		})
	}

	mockDatabaseConfigWithoutWriteAndRead(mockConfig, database.Config{
		Driver:     driver,
		Connection: connection,
		Prefix:     "",
		Singular:   false,
		Timezone:   "UTC",
	})

	ctx := context.WithValue(context.Background(), testContextKey, "goravel")
	testQuery, err := NewTestQuery(ctx, databaseDriver, mockConfig, connection)
	if err != nil {
		panic(err)
	}

	return testQuery
}
