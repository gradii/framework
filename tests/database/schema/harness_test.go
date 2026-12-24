package schema

import (
	"crypto/sha256"
	"fmt"
	"strings"
	"testing"

	frameworkconfig "github.com/gradii/framework/config"
	contractsconfig "github.com/gradii/framework/contracts/config"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsschema "github.com/gradii/framework/contracts/database/schema"
	frameworkschema "github.com/gradii/framework/database/schema"
	"github.com/gradii/framework/testing/utils"
	"github.com/gradii/mysql"
	"github.com/gradii/postgres"
	"github.com/gradii/sqlite"
	"github.com/gradii/sqlserver"
	"github.com/stretchr/testify/require"
)

type grammarOptions struct {
	prefix           string
	database         string
	charset          string
	collation        string
	engine           string
	schema           string
	driverName       string
	serverVersion    string
	serverVersionSet bool
	serverVersionErr error
}

type grammarOption func(*grammarOptions)

func withPrefix(prefix string) grammarOption {
	return func(o *grammarOptions) {
		o.prefix = prefix
	}
}

func withDatabase(database string) grammarOption {
	return func(o *grammarOptions) {
		o.database = database
	}
}

func withCharset(charset string) grammarOption {
	return func(o *grammarOptions) {
		o.charset = charset
	}
}

func withCollation(collation string) grammarOption {
	return func(o *grammarOptions) {
		o.collation = collation
	}
}

func withEngine(engine string) grammarOption {
	return func(o *grammarOptions) {
		o.engine = engine
	}
}

func withSchema(schemaName string) grammarOption {
	return func(o *grammarOptions) {
		o.schema = schemaName
	}
}

func withDriverName(driverName string) grammarOption {
	return func(o *grammarOptions) {
		o.driverName = driverName
	}
}

func withServerVersion(version string) grammarOption {
	return func(o *grammarOptions) {
		o.serverVersion = version
		o.serverVersionSet = true
	}
}

func withServerVersionError(err error) grammarOption {
	return func(o *grammarOptions) {
		o.serverVersionErr = err
		o.serverVersionSet = true
	}
}

func newInMemoryConfig(connection, driverName string, o grammarOptions) contractsconfig.Config {
	cfg := frameworkconfig.NewApplication("__nonexistent_schema_test_env__")
	base := "database.connections." + connection + "."
	cfg.Add(base+"driver", driverName)
	database := o.database
	if database == "" {
		database = "goravel"
	}
	cfg.Add(base+"database", database)
	cfg.Add(base+"prefix", o.prefix)
	if o.charset != "" {
		cfg.Add(base+"charset", o.charset)
	}
	if o.collation != "" {
		cfg.Add(base+"collation", o.collation)
	}
	if o.engine != "" {
		cfg.Add(base+"engine", o.engine)
	}
	if o.schema != "" {
		cfg.Add(base+"schema", o.schema)
	}
	cfg.Add("app.timezone", "UTC")
	return cfg
}

func applyServerVersion(drv contractsdriver.Driver, o grammarOptions, defaultVersion string) {
	sv, ok := drv.(contractsdriver.DriverWithServerVersion)
	if !ok {
		return
	}
	if o.serverVersionSet {
		if o.serverVersion == "" && o.serverVersionErr == nil {
			return
		}
		version, err := o.serverVersion, o.serverVersionErr
		sv.SetServerVersion(func() (string, error) {
			return version, err
		})
		return
	}
	if defaultVersion != "" {
		sv.SetServerVersion(func() (string, error) {
			return defaultVersion, nil
		})
	}
}

func mysqlGrammar(t testing.TB, opts ...grammarOption) contractsdriver.Grammar {
	t.Helper()
	o := grammarOptions{driverName: mysql.Name}
	for _, opt := range opts {
		opt(&o)
	}
	conn := "mysql_ddl_test"
	cfg := newInMemoryConfig(conn, o.driverName, o)
	drv := mysql.NewMysql(cfg, utils.NewTestLog(), nil, conn)
	applyServerVersion(drv, o, "8.0.32")
	return drv.Grammar()
}

func postgresGrammar(t testing.TB, opts ...grammarOption) contractsdriver.Grammar {
	t.Helper()
	var o grammarOptions
	for _, opt := range opts {
		opt(&o)
	}
	conn := "postgres_ddl_test"
	cfg := newInMemoryConfig(conn, postgres.Name, o)
	drv := postgres.NewPostgres(cfg, utils.NewTestLog(), nil, conn)
	applyServerVersion(drv, o, "18.0")
	return drv.Grammar()
}

func sqliteGrammar(t testing.TB, opts ...grammarOption) contractsdriver.Grammar {
	t.Helper()
	var o grammarOptions
	for _, opt := range opts {
		opt(&o)
	}
	conn := "sqlite_ddl_test"
	cfg := newInMemoryConfig(conn, sqlite.Name, o)
	drv := sqlite.NewSqlite(cfg, utils.NewTestLog(), conn)
	return drv.Grammar()
}

func sqlserverGrammar(t testing.TB, opts ...grammarOption) contractsdriver.Grammar {
	t.Helper()
	var o grammarOptions
	for _, opt := range opts {
		opt(&o)
	}
	conn := "sqlserver_ddl_test"
	cfg := newInMemoryConfig(conn, sqlserver.Name, o)
	drv := sqlserver.NewSqlserver(cfg, utils.NewTestLog(), nil, conn)
	applyServerVersion(drv, o, "16.00.1000")
	return drv.Grammar()
}

type stubSchema struct {
	contractsschema.Schema
	columns []contractsdriver.Column
	indexes []contractsdriver.Index
}

func (s *stubSchema) GetColumns(string) ([]contractsdriver.Column, error) {
	return s.columns, nil
}

func (s *stubSchema) GetIndexes(string) ([]contractsdriver.Index, error) {
	return s.indexes, nil
}

type stubCatalog struct {
	prefix     string
	columns    []contractsdriver.ColumnMetadata
	selectFunc func(contractsdriver.SchemaStatement) ([]map[string]any, error)
}

func (c *stubCatalog) Select(statement contractsdriver.SchemaStatement) ([]map[string]any, error) {
	if c.selectFunc != nil {
		return c.selectFunc(statement)
	}
	return nil, nil
}

func (c *stubCatalog) Columns(string) ([]contractsdriver.ColumnMetadata, error) {
	return c.columns, nil
}

func (c *stubCatalog) ResolveTable(reference string) (string, string, error) {
	if ns, tbl, ok := strings.Cut(reference, "."); ok {
		return ns, c.prefix + tbl, nil
	}
	return "", c.prefix + reference, nil
}

func compileBlueprint(
	t testing.TB,
	grammar contractsdriver.Grammar,
	prefix, table string,
	fn func(bp *frameworkschema.Blueprint),
) ([]string, error) {
	t.Helper()
	return compileBlueprintWithSchema(t, grammar, &stubSchema{}, prefix, table, fn)
}

func compileBlueprintWithSchema(
	t testing.TB,
	grammar contractsdriver.Grammar,
	stub *stubSchema,
	prefix, table string,
	fn func(bp *frameworkschema.Blueprint),
) ([]string, error) {
	t.Helper()
	bp := frameworkschema.NewBlueprint(stub, prefix, table)
	fn(bp)
	return bp.ToSql(grammar)
}

func mustCompileBlueprint(
	t testing.TB,
	grammar contractsdriver.Grammar,
	prefix, table string,
	fn func(bp *frameworkschema.Blueprint),
) []string {
	t.Helper()
	sqls, err := compileBlueprint(t, grammar, prefix, table, fn)
	require.NoError(t, err)
	return sqls
}

func compileBlueprintStatements(
	t testing.TB,
	grammar contractsdriver.Grammar,
	prefix, table string,
	fn func(bp *frameworkschema.Blueprint),
) ([]contractsdriver.SchemaStatement, error) {
	t.Helper()
	bp := frameworkschema.NewBlueprint(&stubSchema{}, prefix, table)
	fn(bp)
	return bp.CompileStatements(grammar)
}

func expectedEnumConstraintName(fullTable, column string) string {
	sum := sha256.Sum256([]byte(fullTable + "\x00" + column))
	return fmt.Sprintf("gradii_enum_%x", sum[:12])
}
