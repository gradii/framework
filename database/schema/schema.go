package schema

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"

	"github.com/spf13/cast"

	"github.com/gradii/framework/contracts/config"
	contractsdb "github.com/gradii/framework/contracts/database/db"
	"github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	contractsschema "github.com/gradii/framework/contracts/database/schema"
	"github.com/gradii/framework/contracts/log"
	"github.com/gradii/framework/database/query/processors"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/color"
)

var _ contractsschema.Schema = (*Schema)(nil)

type schemaRegistry struct {
	mu               sync.RWMutex
	migrations       []contractsschema.Migration
	goTypes          []contractsschema.GoType
	models           []any
	modelsByFullName map[string]any
}

func newSchemaRegistry(migrations []contractsschema.Migration) *schemaRegistry {
	return &schemaRegistry{
		migrations:       slices.Clone(migrations),
		goTypes:          defaultGoTypes(),
		models:           make([]any, 0),
		modelsByFullName: make(map[string]any),
	}
}

func (r *schemaRegistry) clone() *schemaRegistry {
	if r == nil {
		return newSchemaRegistry(nil)
	}
	r.mu.RLock()
	defer r.mu.RUnlock()

	modelsByFullName := make(map[string]any, len(r.modelsByFullName))
	for name, model := range r.modelsByFullName {
		modelsByFullName[name] = model
	}

	return &schemaRegistry{
		migrations:       slices.Clone(r.migrations),
		goTypes:          slices.Clone(r.goTypes),
		models:           slices.Clone(r.models),
		modelsByFullName: modelsByFullName,
	}
}

type Schema struct {
	executor             contractsdb.Tx
	constraints          *schemaConstraintScope
	registry             *schemaRegistry
	defaultStringLength  *int
	defaultTimePrecision *int
	charset              string
	connectionName       string
	db                   contractsdb.DB
	driverName           string
	databaseName         string
	username             string
	queryProcessor       processors.Processor
	config               config.Config
	driver               driver.Driver
	grammar              driver.Grammar
	log                  log.Log
	orm                  contractsorm.Engine
	rootOrm              contractsorm.Engine
	rootConnection       string
	prefix               string
	processor            driver.Processor
	schema               string
}

func (r *Schema) ensureRegistry() *schemaRegistry {
	if r.registry == nil {
		r.registry = newSchemaRegistry(nil)
	}
	return r.registry
}

func NewSchema(config config.Config, log log.Log, orm contractsorm.Engine, databaseDriver driver.Driver, migrations []contractsschema.Migration, connections ...contractsdb.DB) (*Schema, error) {
	return newSchema(config, log, orm, databaseDriver, migrations, "", connections...)
}

func newSchema(config config.Config, log log.Log, orm contractsorm.Engine, databaseDriver driver.Driver, migrations []contractsschema.Migration, explicitConnection string, connections ...contractsdb.DB) (*Schema, error) {
	var connection contractsdb.DB
	if len(connections) > 0 {
		connection = connections[0]
	}
	if databaseDriver == nil {
		resolvedConn := explicitConnection
		if resolvedConn == "" && connection != nil {
			resolvedConn = connection.Name()
		}
		if resolvedConn == "" && orm != nil && config != nil {
			resolvedConn = config.GetString("database.default")
		}
		var rootConnection string
		var rootOrm contractsorm.Engine
		if orm != nil && resolvedConn != "" {
			rootConnection = resolvedConn
			rootOrm = orm
		}
		return &Schema{
			constraints:    &schemaConstraintScope{},
			registry:       newSchemaRegistry(migrations),
			connectionName: resolvedConn,
			db:             connection,
			config:         config,
			driver:         databaseDriver,
			log:            log,
			orm:            orm,
			rootOrm:        rootOrm,
			rootConnection: rootConnection,
		}, nil
	}

	writers := databaseDriver.Pool().Writers
	if len(writers) == 0 {
		return nil, errors.DatabaseConfigNotFound
	}

	prefix := writers[0].Prefix
	schema := writers[0].Schema
	grammar := databaseDriver.Grammar()
	if _, ok := databaseDriver.(driver.DriverWithDialect); ok && schemaNilComponent(grammar) {
		return nil, errors.DatabaseDialectComponentsMissing
	}
	if versioned, ok := grammar.(driver.SchemaGrammarWithVersionResolver); ok && connection != nil {
		versioned.SetVersionResolver(connection.ServerVersion)
	}
	processor := databaseDriver.Processor()

	resolvedConn := explicitConnection
	if resolvedConn == "" && connection != nil && orm != nil {
		resolvedConn = connection.Name()
	}
	if resolvedConn == "" && writers[0].Connection != "" {
		resolvedConn = writers[0].Connection
	}
	if resolvedConn == "" && orm != nil && config != nil {
		resolvedConn = config.GetString("database.default")
	}

	var rootConnection string
	var rootOrm contractsorm.Engine
	if orm != nil && resolvedConn != "" {
		rootConnection = resolvedConn
		rootOrm = orm
	}

	result := &Schema{
		constraints:    &schemaConstraintScope{},
		registry:       newSchemaRegistry(migrations),
		charset:        writers[0].Charset,
		connectionName: resolvedConn,
		db:             connection,
		driverName:     writers[0].Driver,
		databaseName:   writers[0].Database,
		username:       writers[0].Username,
		config:         config,
		driver:         databaseDriver,
		grammar:        grammar,
		log:            log,
		orm:            orm,
		rootOrm:        rootOrm,
		rootConnection: rootConnection,
		prefix:         prefix,
		processor:      processor,
		schema:         schema,
	}
	if provider, ok := databaseDriver.(driver.DriverWithDialect); ok {
		dialect := provider.Dialect()
		if schemaNilComponent(dialect) {
			return nil, errors.DatabaseDialectComponentsMissing
		}
		result.queryProcessor = dialect.NewProcessor()
		if schemaNilComponent(result.queryProcessor) {
			return nil, errors.DatabaseDialectComponentsMissing
		}
	}
	return result, nil
}

func (r *Schema) Connection(name string) contractsschema.Schema {
	schema, err := r.newConnection(name)
	if err != nil {
		r.log.Panic(errors.SchemaConnectionNotFound.Args(name).SetModule(errors.ModuleSchedule).Error())
		return nil
	}

	return schema
}

func (r *Schema) Create(table string, callback func(table contractsschema.Blueprint)) error {
	blueprint := r.createBlueprint(table)
	blueprint.Create()
	callback(blueprint)

	if err := r.build(blueprint); err != nil {
		return withSchemaCause(errors.SchemaFailedToCreateTable.Args(table, err), err)
	}

	return nil
}

func (r *Schema) Drop(table string) error {
	blueprint := r.createBlueprint(table)
	blueprint.Drop()

	if err := r.build(blueprint); err != nil {
		return withSchemaCause(errors.SchemaFailedToDropTable.Args(table, err), err)
	}

	return nil
}

func (r *Schema) DropAllTables() error {
	if _, ok := r.grammar.(driver.SchemaOperationsGrammar); ok {
		return r.dropAllScoped("dropAllTables")
	}
	schemas, err := r.GetCurrentSchemaListing()
	if err != nil {
		return err
	}
	tables, err := r.GetTables(schemas...)
	if err != nil {
		return err
	}

	if _, ok := r.grammar.(driver.SchemaOperationsGrammar); ok {
		return r.executeSchemaOperation(driver.SchemaOperation{Kind: "dropAllTables", Tables: tables})
	}
	sqls := r.grammar.CompileDropAllTables(r.schema, tables)
	if sqls == nil {
		return nil
	}
	if r.orm == nil {
		return errors.DatabaseConnectionIsNil
	}

	return r.orm.Transaction(func(tx contractsorm.EngineQuery) error {
		for _, sql := range sqls {
			if _, err := tx.Exec(sql); err != nil {
				return err
			}
		}

		return nil
	})
}

func (r *Schema) DropAllTypes() error {
	if _, ok := r.grammar.(driver.SchemaOperationsGrammar); ok {
		return r.dropAllScoped("dropAllTypes")
	}
	schemas, err := r.GetCurrentSchemaListing()
	if err != nil {
		return err
	}
	types, err := r.GetTypes(schemas...)
	if err != nil {
		return err
	}

	if _, ok := r.grammar.(driver.SchemaOperationsGrammar); ok {
		return r.executeSchemaOperation(driver.SchemaOperation{Kind: "dropAllTypes", Types: types})
	}
	if r.orm == nil {
		return errors.DatabaseConnectionIsNil
	}
	return r.orm.Transaction(func(tx contractsorm.EngineQuery) error {
		for _, sql := range r.grammar.CompileDropAllTypes(r.schema, types) {
			if _, err := tx.Exec(sql); err != nil {
				return err
			}
		}

		return nil
	})
}

func (r *Schema) DropAllViews() error {
	if _, ok := r.grammar.(driver.SchemaOperationsGrammar); ok {
		return r.dropAllScoped("dropAllViews")
	}
	schemas, err := r.GetCurrentSchemaListing()
	if err != nil {
		return err
	}
	views, err := r.GetViews(schemas...)
	if err != nil {
		return err
	}

	if _, ok := r.grammar.(driver.SchemaOperationsGrammar); ok {
		return r.executeSchemaOperation(driver.SchemaOperation{Kind: "dropAllViews", Views: views})
	}
	sqls := r.grammar.CompileDropAllViews(r.schema, views)
	if sqls == nil {
		return nil
	}
	if r.orm == nil {
		return errors.DatabaseConnectionIsNil
	}

	return r.orm.Transaction(func(tx contractsorm.EngineQuery) error {
		for _, sql := range sqls {
			if _, err := tx.Exec(sql); err != nil {
				return err
			}
		}

		return nil
	})
}

func (r *Schema) DropColumns(table string, columns []string) error {
	blueprint := r.createBlueprint(table)
	blueprint.DropColumn(columns...)

	if err := r.build(blueprint); err != nil {
		return withSchemaCause(errors.SchemaFailedToDropColumns.Args(table, err), err)
	}

	return nil
}

func (r *Schema) DropIfExists(table string) error {
	blueprint := r.createBlueprint(table)
	blueprint.DropIfExists()

	if err := r.build(blueprint); err != nil {
		return withSchemaCause(errors.SchemaFailedToDropTable.Args(table, err), err)
	}

	return nil
}

func (r *Schema) Extend(extend contractsschema.Extension) contractsschema.Schema {
	r.extendGoTypes(extend.GoTypes)
	r.extendModels(extend.Models)
	return r
}

func (r *Schema) GetColumnListing(table string) []string {
	columns, err := r.GetColumns(table)
	if err != nil {
		r.log.Errorf("failed to get %s columns: %v", table, err)
		return nil
	}

	var names []string
	for _, column := range columns {
		names = append(names, column.Name)
	}

	return names
}

// rawDBColumn mirrors driver.DBColumn for the schema-column scan. The drivers
// report Nullable and Extra with the database's own type - a bool on PostgreSQL
// and SQL Server (`not a.attnotnull` / `col.is_nullable`), an int64 on SQLite
// (`not "notnull"`, `hidden`) and a string on MySQL (`is_nullable`, `extra`) -
// so they are scanned as any and coerced to the string the processor reads.
// driver.DBColumn cannot declare that union: the released driver modules read
// the fields as strings, so widening the contract would not compile against them.
type rawDBColumn struct {
	Collation     string
	Comment       string
	Default       string
	Extra         any
	Name          string
	Nullable      any
	Type          string
	TypeName      string
	Length        int
	Places        int
	Precision     int
	Autoincrement bool
	Primary       bool
}

func (r *Schema) legacySelect(dest any, sql string, bindings ...any) error {
	if connection := r.executionConnection(); connection != nil {
		return connection.Select(dest, sql, bindings...)
	}
	if r.orm != nil {
		return r.orm.NewQuery().Raw(sql, bindings...).Scan(dest)
	}

	return errors.DatabaseConnectionIsNil
}

func (r *Schema) legacyGetColumns(table string) ([]driver.Column, error) {
	var rawColumns []rawDBColumn
	sql, err := r.grammar.CompileColumns(r.schema, table)
	if err != nil {
		return nil, err
	}

	if err := r.legacySelect(&rawColumns, sql); err != nil {
		return nil, err
	}

	dbColumns := make([]driver.DBColumn, 0, len(rawColumns))
	for _, raw := range rawColumns {
		dbColumns = append(dbColumns, driver.DBColumn{
			Autoincrement: raw.Autoincrement,
			Collation:     raw.Collation,
			Comment:       raw.Comment,
			Default:       raw.Default,
			Extra:         cast.ToString(raw.Extra),
			Length:        raw.Length,
			Name:          raw.Name,
			Nullable:      cast.ToString(raw.Nullable),
			Places:        raw.Places,
			Precision:     raw.Precision,
			Primary:       raw.Primary,
			Type:          raw.Type,
			TypeName:      raw.TypeName,
		})
	}

	return r.processor.ProcessColumns(dbColumns), nil
}

func (r *Schema) GetConnection() string {
	if r.db != nil {
		return r.db.Name()
	}
	if r.orm != nil {
		return r.orm.Name()
	}
	return r.connectionName
}

func (r *Schema) connName() string {
	return r.GetConnection()
}

func (r *Schema) dbName() string {
	if r.databaseName != "" {
		return r.databaseName
	}
	if r.orm != nil {
		return r.orm.DatabaseName()
	}
	return ""
}

func (r *Schema) legacyGetForeignKeys(table string) ([]driver.ForeignKey, error) {
	table = r.prefix + table

	var dbForeignKeys []driver.DBForeignKey
	if err := r.legacySelect(&dbForeignKeys, r.grammar.CompileForeignKeys(r.schema, table)); err != nil {
		return nil, err
	}

	return r.processor.ProcessForeignKeys(dbForeignKeys), nil
}

func (r *Schema) GetIndexListing(table string) []string {
	indexes, err := r.GetIndexes(table)
	if err != nil {
		r.log.Errorf("failed to get %s indexes: %v", table, err)
		return nil
	}

	var names []string
	for _, index := range indexes {
		names = append(names, index.Name)
	}

	return names
}

func (r *Schema) legacyGetIndexes(table string) ([]driver.Index, error) {
	var dbIndexes []driver.DBIndex
	sql, err := r.grammar.CompileIndexes(r.schema, table)
	if err != nil {
		return nil, err
	}

	if err := r.legacySelect(&dbIndexes, sql); err != nil {
		return nil, err
	}

	return r.processor.ProcessIndexes(dbIndexes), nil
}

// GetModel retrieves a registered model by name. If the name doesn't contain a package
// (no dot), it automatically prepends "models." to the name. Returns nil if the model
// is not found in the registry.
func (r *Schema) GetModel(name string) any {
	if r.registry == nil {
		return nil
	}
	// If no dot, assume "models" package
	if !strings.Contains(name, ".") {
		name = "models." + name
	}

	r.registry.mu.RLock()
	defer r.registry.mu.RUnlock()
	return r.registry.modelsByFullName[name]
}

func (r *Schema) legacyGetTables() ([]driver.Table, error) {
	var tables []driver.Table
	if err := r.legacySelect(&tables, r.grammar.CompileTables(r.dbName())); err != nil {
		return nil, err
	}

	return tables, nil
}

func (r *Schema) legacyGetTypes() ([]driver.Type, error) {
	var types []driver.Type
	if err := r.legacySelect(&types, r.grammar.CompileTypes()); err != nil {
		return nil, err
	}

	return r.processor.ProcessTypes(types), nil
}

func (r *Schema) legacyGetViews() ([]driver.View, error) {
	var views []driver.View
	if err := r.legacySelect(&views, r.grammar.CompileViews(r.dbName())); err != nil {
		return nil, err
	}

	return views, nil
}

func (r *Schema) GoTypes() []contractsschema.GoType {
	if r.registry == nil {
		return nil
	}
	r.registry.mu.RLock()
	defer r.registry.mu.RUnlock()
	return slices.Clone(r.registry.goTypes)
}

func (r *Schema) HasColumn(table, column string) bool {
	for _, name := range r.GetColumnListing(table) {
		if strings.EqualFold(name, column) {
			return true
		}
	}
	return false
}

func (r *Schema) HasColumns(table string, columns []string) bool {
	columnListing := r.GetColumnListing(table)
	for _, column := range columns {
		if !slices.ContainsFunc(columnListing, func(name string) bool { return strings.EqualFold(name, column) }) {
			return false
		}
	}

	return true
}

func (r *Schema) legacyHasTable(name string) bool {
	var schema string
	if strings.Contains(name, ".") {
		lastDotIndex := strings.LastIndex(name, ".")
		schema = name[:lastDotIndex]
		name = name[lastDotIndex+1:]
	}

	tableName := r.prefix + name

	tables, err := r.GetTables()
	if err != nil {
		if r.log != nil {
			r.log.Errorf(errors.SchemaFailedToGetTables.Args(r.connName(), err).Error())
		}
		return false
	}

	for _, table := range tables {
		if table.Name == tableName {
			if schema == "" || schema == table.Schema {
				return true
			}
		}
	}

	return false
}

func (r *Schema) HasType(name string) bool {
	types, err := r.GetTypes()
	if err != nil {
		if r.log != nil {
			r.log.Errorf(errors.SchemaFailedToGetTables.Args(r.connName(), err).Error())
		}
		return false
	}

	for _, t := range types {
		if t.Name == name {
			return true
		}
	}

	return false
}

func (r *Schema) Migrations() []contractsschema.Migration {
	if r.registry == nil {
		return nil
	}
	r.registry.mu.RLock()
	defer r.registry.mu.RUnlock()
	return slices.Clone(r.registry.migrations)
}

func (r *Schema) SetMigrations(migrations []contractsschema.Migration) {
	reg := r.ensureRegistry()
	reg.mu.Lock()
	defer reg.mu.Unlock()
	reg.migrations = slices.Clone(migrations)
}

func (r *Schema) Orm() *contractsorm.Orm {
	return contractsorm.Wrap(r.orm)
}

func (r *Schema) OrmEngine() contractsorm.Engine {
	return r.orm
}

func (r *Schema) SetOrmEngine(engine contractsorm.Engine) {
	r.orm = engine
}

func (r *Schema) Prune() error {
	if sql := r.grammar.CompilePrune(r.dbName()); len(sql) > 0 {
		if connection := r.executionConnection(); connection != nil {
			return connection.Statement(sql)
		}
		if r.orm != nil {
			_, err := r.orm.NewQuery().Exec(sql)
			return err
		}

		return errors.DatabaseConnectionIsNil
	}

	return nil
}

func (r *Schema) Register(migrations []contractsschema.Migration) {
	reg := r.ensureRegistry()
	reg.mu.Lock()
	defer reg.mu.Unlock()

	existingSignatures := make(map[string]bool, len(reg.migrations)+len(migrations))
	for _, existing := range reg.migrations {
		existingSignatures[existing.Signature()] = true
	}

	for _, migration := range migrations {
		signature := migration.Signature()

		if existingSignatures[signature] {
			color.Errorf("Duplicate migration signature: %s in %T\n", signature, migration)
		} else {
			existingSignatures[signature] = true
			reg.migrations = append(reg.migrations, migration)
		}
	}
}

func (r *Schema) Rename(from, to string) error {
	blueprint := r.createBlueprint(from)
	blueprint.Rename(to)

	if err := r.build(blueprint); err != nil {
		return withSchemaCause(errors.SchemaFailedToRenameTable.Args(from, err), err)
	}

	return nil
}

func (r *Schema) SetConnection(name string) {
	schema, err := r.newConnection(name)
	if err != nil {
		r.log.Panic(errors.SchemaConnectionNotFound.Args(name).SetModule(errors.ModuleSchedule).Error())
		return
	}

	if r.constraints != nil {
		if err := r.restoreForeignKeyConstraints(true); err != nil {
			r.log.Panic(err.Error())
			return
		}
	}
	r.charset = schema.charset
	r.connectionName = schema.connectionName
	r.constraints = schema.constraints
	r.defaultStringLength = schema.defaultStringLength
	r.defaultTimePrecision = schema.defaultTimePrecision
	r.executor = schema.executor
	r.driver = schema.driver
	r.grammar = schema.grammar
	r.orm = schema.orm
	r.prefix = schema.prefix
	r.processor = schema.processor
	r.schema = schema.schema
	r.db = schema.db
	r.driverName = schema.driverName
	r.databaseName = schema.databaseName
	r.username = schema.username
	r.queryProcessor = schema.queryProcessor
}

func (r *Schema) newConnection(name string) (*Schema, error) {
	connection := r.connectionNameFor(name)
	connectionDriver, err := r.driverForConnection(connection)
	if err != nil {
		return nil, err
	}

	var connectionDB contractsdb.DB
	if r.db != nil {
		connectionDB = r.db.Connection(connection)
	}
	var connectionORM contractsorm.Engine
	if r.rootOrm != nil && connection == r.rootConnection {
		connectionORM = r.rootOrm
	} else if r.orm != nil {
		connectionORM = r.orm.Connection(connection)
	}
	schema, err := newSchema(r.config, r.log, connectionORM, connectionDriver, nil, connection, connectionDB)
	if err != nil {
		return nil, err
	}

	if r.rootOrm != nil {
		schema.rootOrm = r.rootOrm
		schema.rootConnection = r.rootConnection
	}

	if r.registry != nil {
		schema.registry = r.registry.clone()
	}

	return schema, nil
}

func (r *Schema) connectionNameFor(name string) string {
	if name != "" {
		return name
	}

	return r.config.GetString("database.default")
}

func (r *Schema) driverForConnection(name string) (driver.Driver, error) {
	driverCallback, exist := r.config.Get(fmt.Sprintf("database.connections.%s.via", name)).(func() (driver.Driver, error))
	if !exist {
		return nil, errors.DatabaseConfigNotFound
	}

	return driverCallback()
}

func (r *Schema) Sql(sql string, bindings ...any) error {
	if connection := r.executionConnection(); connection != nil {
		return connection.Statement(sql, bindings...)
	}
	if r.orm != nil {
		_, err := r.orm.NewQuery().Exec(sql, bindings...)
		return err
	}

	return errors.DatabaseConnectionIsNil
}

func (r *Schema) Table(table string, callback func(table contractsschema.Blueprint)) error {
	blueprint := r.createBlueprint(table)
	callback(blueprint)

	if err := r.build(blueprint); err != nil {
		return withSchemaCause(errors.SchemaFailedToChangeTable.Args(table, err), err)
	}

	return nil
}

func (r *Schema) build(blueprint contractsschema.Blueprint) error {
	if native, ok := blueprint.(*Blueprint); ok && r.executionConnection() != nil {
		return r.buildNative(native)
	}
	if r.orm == nil {
		return errors.DatabaseConnectionIsNil
	}
	if r.orm.NewQuery().InTransaction() {
		return blueprint.Build(r.orm.NewQuery(), r.grammar)
	}

	return r.orm.Transaction(func(tx contractsorm.EngineQuery) error {
		return blueprint.Build(tx, r.grammar)
	})
}

func (r *Schema) createBlueprint(table string) contractsschema.Blueprint {
	return NewBlueprint(r, r.prefix, table)
}

// extendGoTypes merges user-provided GoType overrides and additions into the schema's default mappings.
// New patterns (not present in defaults) are prepended for highest priority. Existing patterns are updated with non-zero override fields.
func (r *Schema) extendGoTypes(overrides []contractsschema.GoType) {
	if len(overrides) == 0 {
		return
	}

	reg := r.ensureRegistry()
	reg.mu.Lock()
	defer reg.mu.Unlock()

	defaults := reg.goTypes
	defaultPatterns := make(map[string]bool, len(defaults))
	for _, d := range defaults {
		defaultPatterns[d.Pattern] = true
	}

	overrideMap := make(map[string]contractsschema.GoType, len(overrides))
	var newPatterns []contractsschema.GoType
	for _, o := range overrides {
		overrideMap[o.Pattern] = o
		if !defaultPatterns[o.Pattern] {
			newPatterns = append(newPatterns, o)
		}
	}

	result := make([]contractsschema.GoType, 0, len(defaults)+len(newPatterns))
	result = append(result, newPatterns...)

	for _, d := range defaults {
		if o, exists := overrideMap[d.Pattern]; exists {
			if o.Type != "" {
				d.Type = o.Type
			}
			if o.NullType != "" {
				d.NullType = o.NullType
			}
			if o.Import != "" {
				d.Import = o.Import
			}
			if o.NullImport != "" {
				d.NullImport = o.NullImport
			}
		}
		result = append(result, d)
	}

	reg.goTypes = result
}

func (r *Schema) extendModels(models []any) {
	if len(models) == 0 {
		return
	}

	reg := r.ensureRegistry()
	reg.mu.Lock()
	defer reg.mu.Unlock()

	for _, m := range models {
		fullName := getModelName(m)
		if fullName == "" {
			continue
		}

		// Use full name for duplicate detection
		if _, exists := reg.modelsByFullName[fullName]; exists {
			continue
		}

		reg.models = append(reg.models, m)
		reg.modelsByFullName[fullName] = m
	}
}

// modelType returns the reflect.Type for a model, dereferencing pointers.
func modelType(m any) reflect.Type {
	if m == nil {
		return nil
	}
	t := reflect.TypeOf(m)
	if t.Kind() == reflect.Pointer {
		return t.Elem()
	}
	return t
}

// getModelName returns package.TypeName (e.g., "models.User").
func getModelName(m any) string {
	t := modelType(m)
	if t == nil {
		return ""
	}
	if pkg := t.PkgPath(); pkg != "" {
		if i := strings.LastIndexByte(pkg, '/'); i >= 0 {
			pkg = pkg[i+1:]
		}
		return pkg + "." + t.Name()
	}
	return t.Name()
}

func defaultGoTypes() []contractsschema.GoType {
	return []contractsschema.GoType{
		// Special cases first - these need to be matched before general patterns
		{Pattern: "(?i)^tinyint\\(1\\)$", Type: "bool", NullType: "*bool"}, // MySQL boolean representation

		// Boolean types
		{Pattern: "(?i)^bool(ean)?$", Type: "bool", NullType: "*bool"},
		{Pattern: "(?i)^bit(\\(1\\))?$", Type: "bool", NullType: "*bool"}, // Single bit as boolean

		// Integer types - ordered from most specific to general
		// Unsigned variants (MySQL)
		{Pattern: "(?i)^bigint\\s+unsigned(\\(\\d+\\))?$", Type: "uint64", NullType: "*uint64"},
		{Pattern: "(?i)^int(eger)?\\s+unsigned(\\(\\d+\\))?$", Type: "uint32", NullType: "*uint32"},
		{Pattern: "(?i)^mediumint\\s+unsigned(\\(\\d+\\))?$", Type: "uint32", NullType: "*uint32"},
		{Pattern: "(?i)^smallint\\s+unsigned(\\(\\d+\\))?$", Type: "uint16", NullType: "*uint16"},
		{Pattern: "(?i)^tinyint\\s+unsigned(\\(\\d+\\))?$", Type: "uint8", NullType: "*uint8"},

		// PostgreSQL serials
		{Pattern: "(?i)^bigserial(\\(\\d+\\))?$", Type: "int64", NullType: "*int64"},
		{Pattern: "(?i)^serial(\\(\\d+\\))?$", Type: "int", NullType: "*int"},
		{Pattern: "(?i)^smallserial(\\(\\d+\\))?$", Type: "int16", NullType: "*int16"},

		// Standard integer types
		{Pattern: "(?i)^bigint(\\(\\d+\\))?$", Type: "int64", NullType: "*int64"},
		{Pattern: "(?i)^int8(\\(\\d+\\))?$", Type: "int64", NullType: "*int64"},      // PostgreSQL
		{Pattern: "(?i)^mediumint(\\(\\d+\\))?$", Type: "int32", NullType: "*int32"}, // MySQL
		{Pattern: "(?i)^int(eger)?(\\(\\d+\\))?$", Type: "int", NullType: "*int"},
		{Pattern: "(?i)^int4(\\(\\d+\\))?$", Type: "int32", NullType: "*int32"}, // PostgreSQL
		{Pattern: "(?i)^smallint(\\(\\d+\\))?$", Type: "int16", NullType: "*int16"},
		{Pattern: "(?i)^int2(\\(\\d+\\))?$", Type: "int16", NullType: "*int16"},  // PostgreSQL
		{Pattern: "(?i)^tinyint(\\(\\d+\\))?$", Type: "int8", NullType: "*int8"}, // MySQL (when not tinyint(1))
		{Pattern: "(?i)^year(\\(\\d+\\))?$", Type: "int16", NullType: "*int16"},  // MySQL YEAR type

		// Bit/binary integer types
		{Pattern: "(?i)^bit(\\(\\d+\\))?$", Type: "[]byte", NullType: "[]byte"}, // Multi-bit

		// Fixed-precision types
		{Pattern: "(?i)^money(\\(\\d+,?\\d*\\))?$", Type: "float64", NullType: "*float64"}, // PostgreSQL, SQL Server
		{Pattern: "(?i)^decimal(\\(\\d+,?\\d*\\))?$", Type: "float64", NullType: "*float64"},
		{Pattern: "(?i)^dec(\\(\\d+,?\\d*\\))?$", Type: "float64", NullType: "*float64"},
		{Pattern: "(?i)^numeric(\\(\\d+,?\\d*\\))?$", Type: "float64", NullType: "*float64"},
		{Pattern: "(?i)^fixed(\\(\\d+,?\\d*\\))?$", Type: "float64", NullType: "*float64"}, // MySQL

		// Floating point types
		{Pattern: "(?i)^double precision(\\(\\d+,?\\d*\\))?$", Type: "float64", NullType: "*float64"},
		{Pattern: "(?i)^double(\\(\\d+,?\\d*\\))?$", Type: "float64", NullType: "*float64"},
		{Pattern: "(?i)^float8(\\(\\d+,?\\d*\\))?$", Type: "float64", NullType: "*float64"}, // PostgreSQL
		{Pattern: "(?i)^float4(\\(\\d+,?\\d*\\))?$", Type: "float32", NullType: "*float32"}, // PostgreSQL
		{Pattern: "(?i)^float(\\(\\d+,?\\d*\\))?$", Type: "float32", NullType: "*float32"},  // MySQL
		{Pattern: "(?i)^real(\\(\\d+,?\\d*\\))?$", Type: "float32", NullType: "*float32"},

		// String types - longer/specific types first
		{Pattern: "(?i)^character\\s+varying(\\(\\d+\\))?$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^varchar(\\(\\d+\\))?$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^character(\\(\\d+\\))?$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^nvarchar(\\(\\d+\\))?$", Type: "string", NullType: "*string"}, // SQL Server
		{Pattern: "(?i)^nchar(\\(\\d+\\))?$", Type: "string", NullType: "*string"},    // SQL Server
		{Pattern: "(?i)^national\\s+char(acter)?(\\(\\d+\\))?$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^national\\s+varchar(\\(\\d+\\))?$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^longtext$", Type: "string", NullType: "*string"},   // MySQL
		{Pattern: "(?i)^mediumtext$", Type: "string", NullType: "*string"}, // MySQL
		{Pattern: "(?i)^tinytext$", Type: "string", NullType: "*string"},   // MySQL
		{Pattern: "(?i)^ntext$", Type: "string", NullType: "*string"},      // SQL Server
		{Pattern: "(?i)^text(\\(\\d+\\))?$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^char(\\(\\d+\\))?$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^varchar2(\\(\\d+\\))?$", Type: "string", NullType: "*string"},  // Oracle
		{Pattern: "(?i)^nvarchar2(\\(\\d+\\))?$", Type: "string", NullType: "*string"}, // Oracle
		{Pattern: "(?i)^citext$", Type: "string", NullType: "*string"},                 // PostgreSQL

		// JSON types
		{Pattern: "(?i)^jsonb$", Type: "string", NullType: "*string"}, // PostgreSQL
		{Pattern: "(?i)^json$", Type: "string", NullType: "*string"},

		// Date and Time types
		{Pattern: "(?i)^timestamptz(\\(\\d+\\))?$", Type: "carbon.DateTime", NullType: "*carbon.DateTime", Import: "github.com/gradii/framework/support/carbon"},                             // PostgreSQL
		{Pattern: "(?i)^timestamp(\\(\\d+\\))?\\s+with(out)?\\s+time\\s+zone$", Type: "carbon.DateTime", NullType: "*carbon.DateTime", Import: "github.com/gradii/framework/support/carbon"}, // PostgreSQL
		{Pattern: "(?i)^timestamp(\\(\\d+\\))?$", Type: "carbon.DateTime", NullType: "*carbon.DateTime", Import: "github.com/gradii/framework/support/carbon"},
		{Pattern: "(?i)^datetime(\\(\\d+\\))?$", Type: "carbon.DateTime", NullType: "*carbon.DateTime", Import: "github.com/gradii/framework/support/carbon"},                           // MySQL
		{Pattern: "(?i)^datetime2(\\(\\d+\\))?$", Type: "carbon.DateTime", NullType: "*carbon.DateTime", Import: "github.com/gradii/framework/support/carbon"},                          // SQL Server
		{Pattern: "(?i)^datetimeoffset(\\(\\d+\\))?$", Type: "carbon.DateTime", NullType: "*carbon.DateTime", Import: "github.com/gradii/framework/support/carbon"},                     // SQL Server
		{Pattern: "(?i)^smalldatetime$", Type: "carbon.DateTime", NullType: "*carbon.DateTime", Import: "github.com/gradii/framework/support/carbon"},                                   // SQL Server
		{Pattern: "(?i)^timetz(\\(\\d+\\))?$", Type: "carbon.DateTime", NullType: "*carbon.DateTime", Import: "github.com/gradii/framework/support/carbon"},                             // PostgreSQL
		{Pattern: "(?i)^time(\\(\\d+\\))?\\s+with(out)?\\s+time\\s+zone$", Type: "carbon.DateTime", NullType: "*carbon.DateTime", Import: "github.com/gradii/framework/support/carbon"}, // PostgreSQL
		{Pattern: "(?i)^time(\\(\\d+\\))?$", Type: "carbon.DateTime", NullType: "*carbon.DateTime", Import: "github.com/gradii/framework/support/carbon"},
		{Pattern: "(?i)^date$", Type: "carbon.DateTime", NullType: "*carbon.DateTime", Import: "github.com/gradii/framework/support/carbon"},
		{Pattern: "(?i)^interval$", Type: "string", NullType: "*string"}, // PostgreSQL

		// Range types (PostgreSQL)
		{Pattern: "(?i)^int4range$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^int8range$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^numrange$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^tsrange$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^tstzrange$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^daterange$", Type: "string", NullType: "*string"},

		// Enum types
		{Pattern: "(?i)^enum\\([^)]*\\)$", Type: "string", NullType: "*string"}, // MySQL
		{Pattern: "(?i)^set\\([^)]*\\)$", Type: "string", NullType: "*string"},  // MySQL

		// Binary types - larger types first
		{Pattern: "(?i)^longblob$", Type: "[]byte", NullType: "[]byte"},               // MySQL
		{Pattern: "(?i)^mediumblob$", Type: "[]byte", NullType: "[]byte"},             // MySQL
		{Pattern: "(?i)^tinyblob$", Type: "[]byte", NullType: "[]byte"},               // MySQL
		{Pattern: "(?i)^blob(\\(\\d+\\))?$", Type: "[]byte", NullType: "[]byte"},      // MySQL
		{Pattern: "(?i)^image$", Type: "[]byte", NullType: "[]byte"},                  // SQL Server
		{Pattern: "(?i)^varbinary(\\(\\d+\\))?$", Type: "[]byte", NullType: "[]byte"}, // MySQL/SQL Server
		{Pattern: "(?i)^binary(\\(\\d+\\))?$", Type: "[]byte", NullType: "[]byte"},    // MySQL/SQL Server
		{Pattern: "(?i)^bytea$", Type: "[]byte", NullType: "[]byte"},                  // PostgreSQL

		// Network types (PostgreSQL)
		{Pattern: "(?i)^macaddr8$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^macaddr$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^cidr$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^inet$", Type: "string", NullType: "*string"},

		// Geometric types (PostgreSQL)
		{Pattern: "(?i)^circle$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^polygon$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^path$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^box$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^lseg$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^line$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^point$", Type: "string", NullType: "*string"},

		// UUID/GUID types
		{Pattern: "(?i)^uuid$", Type: "string", NullType: "*string"},             // PostgreSQL
		{Pattern: "(?i)^uniqueidentifier$", Type: "string", NullType: "*string"}, // SQL Server

		// XML and other text types
		{Pattern: "(?i)^xml$", Type: "string", NullType: "*string"},
		{Pattern: "(?i)^rowversion$", Type: "[]byte", NullType: "[]byte"}, // SQL Server

		// Spatial/Geometry types
		{Pattern: "(?i)^geometry$", Type: "string", NullType: "*string"},    // MySQL/PostgreSQL/SQL Server
		{Pattern: "(?i)^geography$", Type: "string", NullType: "*string"},   // SQL Server
		{Pattern: "(?i)^st_geometry$", Type: "string", NullType: "*string"}, // PostgreSQL PostGIS

		// Miscellaneous specialized types
		{Pattern: "(?i)^hstore$", Type: "map[string]string", NullType: "*map[string]string"}, // PostgreSQL
		{Pattern: "(?i)^hierarchyid$", Type: "string", NullType: "*string"},                  // SQL Server

		// SQLite specific
		{Pattern: "(?i)^rowid$", Type: "int64", NullType: "*int64"}, // SQLite

		// Array types (PostgreSQL)
		{Pattern: "(?i)^(.+)\\[\\]$", Type: "string", NullType: "*string"}, // Match any array type like "text[]"

		// Fallback for unknown types
		{Pattern: ".*", Type: "any", NullType: "any"},
	}
}

func schemaNilComponent(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Pointer, reflect.Interface, reflect.Map, reflect.Slice, reflect.Func, reflect.Chan:
		return reflected.IsNil()
	default:
		return false
	}
}
