package schema

import (
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/suite"

	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	contractsschema "github.com/gradii/framework/contracts/database/schema"
	"github.com/gradii/framework/errors"
	mocksconfig "github.com/gradii/framework/mocks/config"
	mocksdb "github.com/gradii/framework/mocks/database/db"
	mocksdriver "github.com/gradii/framework/mocks/database/driver"
	mocksorm "github.com/gradii/framework/mocks/database/orm"
	mockslog "github.com/gradii/framework/mocks/log"
)

type User struct {
	ID int64 `gorm:"primaryKey"`
}

type Address struct {
	ID int64 `gorm:"primaryKey"`
}

type Relation struct {
	UserID    int64 `gorm:"primaryKey"`
	AddressID int64 `gorm:"primaryKey"`
}

func defaultModels() []any {
	return []any{&User{}}
}

type SchemaTestSuite struct {
	suite.Suite
}

func TestSchemaTestSuite(t *testing.T) {
	suite.Run(t, new(SchemaTestSuite))
}

func (r *SchemaTestSuite) TestExtendGoTypes() {
	defaultLen := len(defaultGoTypes())
	tests := []struct {
		name      string
		overrides []contractsschema.GoType
		assert    func(schema *Schema)
	}{
		{
			name:      "empty_overrides",
			overrides: nil,
			assert: func(schema *Schema) {
				r.Equal(defaultLen, len(schema.GoTypes()), "goTypes length should remain unchanged with nil overrides")
			},
		},
		{
			name: "add_single_new_type",
			overrides: []contractsschema.GoType{
				{Pattern: "custom_type", Type: "CustomType", NullType: "*CustomType", Import: "github.com/custom/pkg"},
			},
			assert: func(schema *Schema) {
				r.Equal(defaultLen+1, len(schema.GoTypes()), "goTypes length should increase by 1")

				customType, found := findGoTypeByPattern("custom_type", schema.GoTypes())
				r.True(found, "custom_type should be found in goTypes")
				r.Equal("CustomType", customType.Type, "Type should match")
				r.Equal("*CustomType", customType.NullType, "NullType should match")
				r.Equal("github.com/custom/pkg", customType.Import, "Import should match")
			},
		},
		{
			name: "add_multiple_new_types",
			overrides: []contractsschema.GoType{
				{Pattern: "type1", Type: "Type1", NullType: "*Type1", Import: "pkg1"},
				{Pattern: "type2", Type: "Type2", NullType: "*Type2", Import: "pkg2"},
			},
			assert: func(schema *Schema) {
				r.Equal(defaultLen+2, len(schema.GoTypes()), "goTypes length should increase by 2")

				type1, found := findGoTypeByPattern("type1", schema.GoTypes())
				r.True(found, "type1 should be found in goTypes")
				r.Equal("Type1", type1.Type, "Type should match for type1")

				type2, found := findGoTypeByPattern("type2", schema.GoTypes())
				r.True(found, "type2 should be found in goTypes")
				r.Equal("Type2", type2.Type, "Type should match for type2")
			},
		},
		{
			name: "override_existing_type_fully",
			overrides: []contractsschema.GoType{
				{Pattern: "(?i)^uuid$", Type: "custom.UUID", NullType: "*custom.UUID", Import: "custom/uuid", NullImport: "custom/uuid/null"},
			},
			assert: func(schema *Schema) {
				r.Equal(defaultLen, len(schema.GoTypes()), "goTypes length should remain unchanged when overriding")

				// Find the overridden type
				uuidType, found := findGoTypeByPattern("(?i)^uuid$", schema.GoTypes())
				r.True(found, "uuid type should be found in goTypes")
				r.Equal("custom.UUID", uuidType.Type, "Type should be overridden")
				r.Equal("*custom.UUID", uuidType.NullType, "NullType should be overridden")
				r.Equal("custom/uuid", uuidType.Import, "Import should be overridden")
				r.Equal("custom/uuid/null", uuidType.NullImport, "NullImport should be overridden")
			},
		},
		{
			name: "override_existing_type_partially",
			overrides: []contractsschema.GoType{
				{Pattern: "(?i)^timestamp$", Type: "time.Time", NullType: "", Import: "time"},
			},
			assert: func(schema *Schema) {
				timestampType, found := findGoTypeByPattern("(?i)^timestamp$", schema.GoTypes())
				r.True(found, "timestamp type should be found in goTypes")
				r.Equal("time.Time", timestampType.Type, "Type should be overridden")
				r.Equal("time", timestampType.Import, "Import should be overridden")

				originalTimestamp, _ := findGoTypeByPattern("(?i)^timestamp$", defaultGoTypes())
				r.Equal(originalTimestamp.NullType, timestampType.NullType, "NullType should remain unchanged")
			},
		},
		{
			name: "mix_new_and_override",
			overrides: []contractsschema.GoType{
				{Pattern: "new_pattern", Type: "NewType", NullType: "*NewType"},
				{Pattern: "(?i)^json$", Type: "CustomJSON", NullType: "*CustomJSON"},
			},
			assert: func(schema *Schema) {
				r.Equal(defaultLen+1, len(schema.GoTypes()), "goTypes length should increase by 1")

				// Check new type
				newType, found := findGoTypeByPattern("new_pattern", schema.GoTypes())
				r.True(found, "new_pattern should be found in goTypes")
				r.Equal("NewType", newType.Type, "Type should match for new pattern")

				// Check overridden type
				jsonType, found := findGoTypeByPattern("(?i)^json$", schema.GoTypes())
				r.True(found, "json type should be found in goTypes")
				r.Equal("CustomJSON", jsonType.Type, "Type should be overridden for json")
				r.Equal("*CustomJSON", jsonType.NullType, "NullType should be overridden for json")
			},
		},
		{
			name: "multiple_overrides_for_same_pattern",
			overrides: []contractsschema.GoType{
				{Pattern: "(?i)^uuid$", Type: "FirstUUID", NullType: "*FirstUUID"},
				{Pattern: "(?i)^uuid$", Type: "LastUUID", NullType: "*LastUUID"},
			},
			assert: func(schema *Schema) {
				uuidType, found := findGoTypeByPattern("(?i)^uuid$", schema.GoTypes())
				r.True(found, "uuid type should be found in goTypes")
				r.Equal("LastUUID", uuidType.Type, "Type should be set to the last override value")
				r.Equal("*LastUUID", uuidType.NullType, "NullType should be set to the last override value")
			},
		},
	}

	for _, test := range tests {
		r.Run(test.name, func() {
			schema := getSchema()
			schema.extendGoTypes(test.overrides)
			test.assert(schema)
		})
	}
}

func (r *SchemaTestSuite) TestExtendModels() {
	defaultLen := len(defaultModels())
	tests := []struct {
		name      string
		overrides []any
		assert    func(schema *Schema)
	}{
		{
			name:      "empty_overrides",
			overrides: nil,
			assert: func(schema *Schema) {
				r.Equal(defaultLen, len(schema.registry.models), "models length should remain unchanged with nil overrides")
			},
		},
		{
			name:      "add_single_new_model",
			overrides: []any{&Address{}},
			assert: func(schema *Schema) {
				r.Equal(defaultLen+1, len(schema.registry.models), "models length should increase by 1")

				addressModel := schema.GetModel("schema.Address")
				r.NotNil(addressModel, "Address model should not be nil")
			},
		},
		{
			name:      "add_multiple_new_models",
			overrides: []any{&Address{}, &Relation{}},
			assert: func(schema *Schema) {
				r.Equal(defaultLen+2, len(schema.registry.models), "models length should increase by 2")

				addressModel := schema.GetModel("schema.Address")
				r.NotNil(addressModel, "Address model should not be nil")

				relationModel := schema.GetModel("schema.Relation")
				r.NotNil(relationModel, "Relation model should not be nil")
			},
		},
		{
			name:      "duplicate_model_ignored",
			overrides: []any{&User{}},
			assert: func(schema *Schema) {
				r.Equal(defaultLen, len(schema.registry.models), "models length should remain unchanged for duplicates")

				userModel := schema.GetModel("schema.User")
				r.NotNil(userModel, "User model should not be nil")
			},
		},
	}

	for _, test := range tests {
		r.Run(test.name, func() {
			schema := getSchema()
			schema.extendModels(test.overrides)
			test.assert(schema)
		})
	}
}

func (r *SchemaTestSuite) TestConnectionUsesConnectionDriver() {
	mockConfig := mocksconfig.NewConfig(r.T())
	mockOrm := mocksorm.NewEngine(r.T())
	mockConnectionOrm := mocksorm.NewEngine(r.T())
	mockDriver := mocksdriver.NewDriver(r.T())
	mockGrammar := mocksdriver.NewGrammar(r.T())
	mockProcessor := mocksdriver.NewProcessor(r.T())

	mockConfig.EXPECT().Get("database.connections.analytics.via").Return(func() (contractsdriver.Driver, error) {
		return mockDriver, nil
	}).Once()
	mockOrm.EXPECT().Connection("analytics").Return(mockConnectionOrm).Once()
	mockDriver.EXPECT().Pool().Return(contractsdatabase.Pool{Writers: []contractsdatabase.Config{{Prefix: "tenant_", Schema: "reporting"}}}).Once()
	mockDriver.EXPECT().Grammar().Return(mockGrammar).Once()
	mockDriver.EXPECT().Processor().Return(mockProcessor).Once()

	schema := &Schema{
		config: mockConfig,
		orm:    mockOrm,
	}

	got, ok := schema.Connection("analytics").(*Schema)
	r.Require().True(ok)
	r.Same(mockConnectionOrm, got.orm)
	r.Same(mockDriver, got.driver)
	r.Same(mockGrammar, got.grammar)
	r.Same(mockProcessor, got.processor)
	r.Equal("tenant_", got.prefix)
	r.Equal("reporting", got.schema)
}

func (r *SchemaTestSuite) TestSetConnectionUsesConnectionDriver() {
	mockConfig := mocksconfig.NewConfig(r.T())
	mockOrm := mocksorm.NewEngine(r.T())
	mockConnectionOrm := mocksorm.NewEngine(r.T())
	mockDriver := mocksdriver.NewDriver(r.T())
	mockGrammar := mocksdriver.NewGrammar(r.T())
	mockProcessor := mocksdriver.NewProcessor(r.T())

	mockConfig.EXPECT().Get("database.connections.analytics.via").Return(func() (contractsdriver.Driver, error) {
		return mockDriver, nil
	}).Once()
	mockOrm.EXPECT().Connection("analytics").Return(mockConnectionOrm).Once()
	mockDriver.EXPECT().Pool().Return(contractsdatabase.Pool{Writers: []contractsdatabase.Config{{Prefix: "tenant_", Schema: "reporting"}}}).Once()
	mockDriver.EXPECT().Grammar().Return(mockGrammar).Once()
	mockDriver.EXPECT().Processor().Return(mockProcessor).Once()

	schema := &Schema{
		config: mockConfig,
		orm:    mockOrm,
	}

	schema.SetConnection("analytics")
	r.Same(mockConnectionOrm, schema.orm)
	r.Same(mockDriver, schema.driver)
	r.Same(mockGrammar, schema.grammar)
	r.Same(mockProcessor, schema.processor)
	r.Equal("tenant_", schema.prefix)
	r.Equal("reporting", schema.schema)
}

func getSchema() *Schema {
	schema := &Schema{
		registry: newSchemaRegistry(nil),
	}
	schema.Extend(contractsschema.Extension{
		Models: defaultModels(),
	})
	return schema
}

func TestGetModelName(t *testing.T) {
	tests := []struct {
		name  string
		model any
		want  string
	}{
		{"Pointer to struct", &User{}, "schema.User"},
		{"Value struct", User{}, "schema.User"},
		{"Nil", nil, ""},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := getModelName(tc.model)
			assert.Equal(t, tc.want, got)
		})
	}
}

func findGoTypeByPattern(pattern string, types []contractsschema.GoType) (contractsschema.GoType, bool) {
	for _, t := range types {
		if t.Pattern == pattern {
			return t, true
		}
	}
	return contractsschema.GoType{}, false
}

func (r *SchemaTestSuite) TestNilOrmAndNilDBGuards() {
	r.Run("dbName prefers databaseName then orm then empty", func() {
		s1 := &Schema{databaseName: "app_db"}
		r.Equal("app_db", s1.dbName())

		mockOrm := mocksorm.NewEngine(r.T())
		mockOrm.EXPECT().DatabaseName().Return("orm_db").Once()
		s2 := &Schema{orm: mockOrm}
		r.Equal("orm_db", s2.dbName())

		s3 := &Schema{}
		r.Equal("", s3.dbName())
	})

	r.Run("GetConnection and connName are nil-safe", func() {
		mockDB := mocksdb.NewDB(r.T())
		mockDB.EXPECT().Name().Return("db_conn").Once()
		s1 := &Schema{db: mockDB}
		r.Equal("db_conn", s1.GetConnection())

		mockOrm := mocksorm.NewEngine(r.T())
		mockOrm.EXPECT().Name().Return("orm_conn").Once()
		s2 := &Schema{orm: mockOrm}
		r.Equal("orm_conn", s2.connName())

		s3 := &Schema{}
		r.Equal("", s3.GetConnection())
		r.Equal("", s3.connName())
	})

	r.Run("Prune and Sql return DatabaseConnectionIsNil when db and orm are nil", func() {
		mockGrammar := mocksdriver.NewGrammar(r.T())
		mockGrammar.EXPECT().CompilePrune("app_db").Return("PRUNE SQL").Once()

		s := &Schema{
			databaseName: "app_db",
			grammar:      mockGrammar,
		}
		r.ErrorIs(s.Prune(), errors.DatabaseConnectionIsNil)
		r.ErrorIs(s.Sql("SELECT 1"), errors.DatabaseConnectionIsNil)
	})

	r.Run("legacyGetTables legacyGetViews legacyHasTable and HasType do not panic when orm is nil", func() {
		mockGrammar := mocksdriver.NewGrammar(r.T())
		mockLog := mockslog.NewLog(r.T())

		mockGrammar.EXPECT().CompileTables("app_db").Return("SELECT tables").Twice()
		mockGrammar.EXPECT().CompileViews("app_db").Return("SELECT views").Once()
		mockGrammar.EXPECT().CompileTypes().Return("SELECT types").Once()
		mockLog.EXPECT().Errorf(errors.SchemaFailedToGetTables.Args("", errors.DatabaseConnectionIsNil).Error()).Twice()

		s := &Schema{
			databaseName: "app_db",
			grammar:      mockGrammar,
			log:          mockLog,
		}

		tables, err := s.legacyGetTables()
		r.Nil(tables)
		r.ErrorIs(err, errors.DatabaseConnectionIsNil)

		views, err := s.legacyGetViews()
		r.Nil(views)
		r.ErrorIs(err, errors.DatabaseConnectionIsNil)

		r.False(s.legacyHasTable("users"))
		r.False(s.HasType("status_enum"))
	})
}

type testMigrationPlannerGrammar struct {
	contractsdriver.Grammar
	transactional                 bool
	foreignKeysOutsideTransaction bool
}

func (g *testMigrationPlannerGrammar) SchemaExecutionPolicy(contractsdriver.Blueprint) contractsdriver.SchemaExecutionPolicy {
	return contractsdriver.SchemaExecutionPolicy{Transactional: g.transactional}
}

func (g *testMigrationPlannerGrammar) CompileSchemaBlueprint(contractsdriver.Blueprint, contractsdriver.SchemaCatalog) ([]contractsdriver.SchemaStatement, bool, error) {
	return nil, false, nil
}

func (g *testMigrationPlannerGrammar) SchemaOperationPolicy(op contractsdriver.SchemaOperation) contractsdriver.SchemaExecutionPolicy {
	if op.Kind == "foreignKeys" {
		return contractsdriver.SchemaExecutionPolicy{ForeignKeysOutsideTransaction: g.foreignKeysOutsideTransaction}
	}
	return contractsdriver.SchemaExecutionPolicy{}
}

type sqlTxCarryingMockTx struct {
	*mocksdb.Tx
	stdTx *sql.Tx
}

func (t *sqlTxCarryingMockTx) SqlTx() *sql.Tx {
	return t.stdTx
}

type bindableMockOrmQuery struct {
	*mocksorm.EngineQuery
	boundTx *sql.Tx
	bound   contractsorm.EngineQuery
}

func (q *bindableMockOrmQuery) BindSqlTx(tx *sql.Tx) contractsorm.EngineQuery {
	q.boundTx = tx
	return q.bound
}

func TestSchema_RunMigration_UnifiesDBAndOrmTransactionsByDialectPolicy(t *testing.T) {
	t.Run("PostgreSQL/SQL Server transactional DDL shares single sql.Tx between Schema and Orm", func(t *testing.T) {
		mockDB := mocksdb.NewDB(t)
		mockInnerTx := mocksdb.NewTx(t)
		stdTx := new(sql.Tx)
		txHandle := &sqlTxCarryingMockTx{Tx: mockInnerTx, stdTx: stdTx}

		mockOrm := mocksorm.NewEngine(t)
		boundQuery := mocksorm.NewEngineQuery(t)
		origQuery := &bindableMockOrmQuery{EngineQuery: mocksorm.NewEngineQuery(t), bound: boundQuery}

		s := &Schema{
			db: mockDB,
			grammar: &testMigrationPlannerGrammar{
				Grammar:                       mocksdriver.NewGrammar(t),
				transactional:                 true,
				foreignKeysOutsideTransaction: false,
			},
			orm: mockOrm,
		}
		assert.True(t, s.supportsMigrationTransaction())

		mockDB.EXPECT().Transaction(mock.Anything).RunAndReturn(func(cb func(contractsdb.Tx) error, _ ...int) error {
			return cb(txHandle)
		}).Once()

		var events []string
		mockOrm.EXPECT().NewQuery().Return(origQuery).Once()
		mockOrm.EXPECT().SetQuery(boundQuery).Run(func(contractsorm.EngineQuery) {
			events = append(events, "bind_tx")
		}).Once()
		mockOrm.EXPECT().SetQuery(origQuery).Run(func(contractsorm.EngineQuery) {
			events = append(events, "restore_orig")
		}).Once()

		err := s.RunMigration(func() error {
			events = append(events, "run_fn")
			assert.Same(t, txHandle, s.executor)
			assert.Same(t, stdTx, origQuery.boundTx)
			return nil
		})
		assert.NoError(t, err)
		assert.Nil(t, s.executor)
		assert.Equal(t, []string{"bind_tx", "run_fn", "restore_orig"}, events)
	})

	t.Run("SQLite/MySQL non-transactional migration runs directly without competing Orm transaction", func(t *testing.T) {
		mockDB := mocksdb.NewDB(t)
		mockOrm := mocksorm.NewEngine(t)

		sqliteSchema := &Schema{
			db: mockDB,
			grammar: &testMigrationPlannerGrammar{
				Grammar:                       mocksdriver.NewGrammar(t),
				transactional:                 true,
				foreignKeysOutsideTransaction: true,
			},
			orm: mockOrm,
		}
		assert.False(t, sqliteSchema.supportsMigrationTransaction())

		mysqlSchema := &Schema{
			db:      mockDB,
			grammar: mocksdriver.NewGrammar(t),
			orm:     mockOrm,
		}
		assert.False(t, mysqlSchema.supportsMigrationTransaction())

		called := false
		assert.NoError(t, sqliteSchema.RunMigration(func() error {
			called = true
			assert.Nil(t, sqliteSchema.executor)
			return nil
		}))
		assert.True(t, called)
	})

	t.Run("Fallback when db is nil uses Orm transaction or returns DatabaseConnectionIsNil", func(t *testing.T) {
		emptySchema := &Schema{}
		assert.ErrorIs(t, emptySchema.RunMigration(func() error { return nil }), errors.DatabaseConnectionIsNil)

		mockOrm := mocksorm.NewEngine(t)
		origQuery := mocksorm.NewEngineQuery(t)
		txQuery := mocksorm.NewEngineQuery(t)
		mockOrm.EXPECT().Transaction(mock.Anything).RunAndReturn(func(cb func(contractsorm.EngineQuery) error) error {
			return cb(txQuery)
		}).Once()
		mockOrm.EXPECT().NewQuery().Return(origQuery).Once()
		mockOrm.EXPECT().SetQuery(txQuery).Once()
		mockOrm.EXPECT().SetQuery(origQuery).Once()

		ormOnlySchema := &Schema{orm: mockOrm}
		ran := false
		assert.NoError(t, ormOnlySchema.RunMigration(func() error {
			ran = true
			return nil
		}))
		assert.True(t, ran)
	})
}

func TestSchema_SetConnection_RestoresRootOrmSingleton(t *testing.T) {
	mockConfig := mocksconfig.NewConfig(t)
	rootOrm := mocksorm.NewEngine(t)
	subOrm := mocksorm.NewEngine(t)
	mockDriver := mocksdriver.NewDriver(t)
	mockGrammar := mocksdriver.NewGrammar(t)
	mockProcessor := mocksdriver.NewProcessor(t)

	mockConfig.EXPECT().Get("database.connections.primary.via").Return(func() (contractsdriver.Driver, error) {
		return mockDriver, nil
	}).Once()
	mockConfig.EXPECT().Get("database.connections.sqlite.via").Return(func() (contractsdriver.Driver, error) {
		return mockDriver, nil
	}).Once()

	mockDriver.EXPECT().Pool().Return(contractsdatabase.Pool{
		Writers: []contractsdatabase.Config{{Connection: "primary", Driver: "postgres"}},
	}).Times(3)
	mockDriver.EXPECT().Grammar().Return(mockGrammar).Times(3)
	mockDriver.EXPECT().Processor().Return(mockProcessor).Times(3)

	s, err := NewSchema(mockConfig, nil, rootOrm, mockDriver, nil)
	assert.NoError(t, err)
	assert.Same(t, rootOrm, s.OrmEngine())

	rootOrm.EXPECT().Connection("sqlite").Return(subOrm).Once()
	s.SetConnection("sqlite")
	assert.Same(t, subOrm, s.OrmEngine())

	// Switching back to "primary" must restore rootOrm directly without calling subOrm.Connection("primary").
	s.SetConnection("primary")
	assert.Same(t, rootOrm, s.OrmEngine())
}
