package tests

import (
	"fmt"
	"time"

	"github.com/gradii/framework/contracts/database"
	"github.com/gradii/framework/contracts/database/driver"
	mocksconfig "github.com/gradii/framework/mocks/config"
	"github.com/gradii/framework/process"
	"github.com/gradii/framework/testing/utils"
	"github.com/gradii/mysql"
	"github.com/gradii/postgres"
	"github.com/gradii/sqlite"
	"github.com/gradii/sqlserver"
)

func mockDatabaseConfig(mockConfig *mocksconfig.Config, config database.Config) {
	mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.write", config.Connection)).Return(nil)
	mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.read", config.Connection)).Return(nil)

	mockDatabaseConfigWithoutWriteAndRead(mockConfig, config)
}

func mockDatabaseConfigWithoutWriteAndRead(mockConfig *mocksconfig.Config, config database.Config) {
	connection := config.Connection
	mockConfig.EXPECT().Get("database.connections." + connection + ".isolation_level").Return(nil).Maybe()
	mockConfig.EXPECT().Get("database.connections." + connection + ".connector").Return(config.Connector).Maybe()
	mockConfig.EXPECT().GetString("database.connections." + connection + ".driver").Return(config.Driver).Maybe()
	mockConfig.EXPECT().GetString("database.connections." + connection + ".collation").Return("").Maybe()
	mockConfig.EXPECT().GetString("database.connections." + connection + ".engine").Return("").Maybe()
	mockConfig.EXPECT().GetString("app.timezone", "UTC").Return("UTC").Maybe()
	mockConfig.EXPECT().Get("database.connections." + connection + ".search_path").Return(nil).Maybe()
	mockConfig.EXPECT().GetBool("database.connections."+connection+".sticky", false).Return(false).Maybe()
	mockConfig.EXPECT().GetBool("database.connections."+connection+".use_upsert_alias", false).Return(false).Maybe()
	mockConfig.EXPECT().GetBool("database.connections."+connection+".truncate_cascade", true).Return(true).Maybe()
	mockConfig.EXPECT().Get("database.connections." + connection + ".default_string_length").Return(nil).Maybe()
	mockConfig.EXPECT().Get("database.connections." + connection + ".default_time_precision").Return(nil).Maybe()

	mockConfig.EXPECT().GetBool("app.debug").Return(true)
	mockConfig.EXPECT().GetInt("database.slow_threshold", 200).Return(200)
	mockConfig.EXPECT().GetInt("database.eager_load_chunk_size", 1000).Return(1000).Maybe()
	mockConfig.EXPECT().GetInt("database.pool.max_idle_conns", 10).Return(10)
	mockConfig.EXPECT().GetInt("database.pool.max_open_conns", 100).Return(100)
	mockConfig.EXPECT().GetDuration("database.pool.conn_max_idletime", time.Duration(3600)).Return(time.Duration(3600))
	mockConfig.EXPECT().GetDuration("database.pool.conn_max_lifetime", time.Duration(3600)).Return(time.Duration(3600))

	mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.host", connection)).Return(config.Host)
	mockConfig.EXPECT().GetInt(fmt.Sprintf("database.connections.%s.port", connection)).Return(config.Port)
	mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.username", connection)).Return(config.Username)
	mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.password", connection)).Return(config.Password)
	mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.database", connection)).Return(config.Database)
	mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.prefix", connection)).Return(config.Prefix)
	mockConfig.EXPECT().GetBool(fmt.Sprintf("database.connections.%s.singular", connection)).Return(config.Singular)
	mockConfig.EXPECT().GetBool(fmt.Sprintf("database.connections.%s.no_lower_case", connection)).Return(false)
	mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.dsn", connection)).Return("")
	mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.schema", connection)).Return(config.Schema).Maybe()
	mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.schema", connection), "public").Return("public").Maybe()
	mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.name_replacer", connection)).Return(nil)

	if config.Driver == postgres.Name {
		mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.sslmode", connection)).Return("disable")
		mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.timezone", connection)).Return(config.Timezone)
		mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.via", connection)).Return(func() (driver.Driver, error) {
			return postgres.NewPostgres(mockConfig, utils.NewTestLog(), process.New(), connection), nil
		})
	}
	if config.Driver == mysql.Name {
		mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.timezone", connection)).Return(config.Timezone)
		mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.charset", connection)).Return("utf8mb4")
		mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.via", connection)).Return(func() (driver.Driver, error) {
			return mysql.NewMysql(mockConfig, utils.NewTestLog(), process.New(), connection), nil
		})
	}
	if config.Driver == sqlserver.Name {
		mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.charset", connection)).Return("utf8mb4")
		mockConfig.EXPECT().GetString(fmt.Sprintf("database.connections.%s.timezone", connection)).Return(config.Timezone)
		mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.via", connection)).Return(func() (driver.Driver, error) {
			return sqlserver.NewSqlserver(mockConfig, utils.NewTestLog(), process.New(), connection), nil
		})
	}
	if config.Driver == sqlite.Name {
		mockConfig.EXPECT().Get(fmt.Sprintf("database.connections.%s.via", connection)).Return(func() (driver.Driver, error) {
			return sqlite.NewSqlite(mockConfig, utils.NewTestLog(), connection), nil
		})
	}
}
