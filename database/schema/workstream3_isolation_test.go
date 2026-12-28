package schema

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsconfig "github.com/gradii/framework/contracts/config"
	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsschema "github.com/gradii/framework/contracts/database/schema"
	"github.com/gradii/framework/errors"
	mocksconfig "github.com/gradii/framework/mocks/config"
	mocksdriver "github.com/gradii/framework/mocks/database/driver"
	mocksorm "github.com/gradii/framework/mocks/database/orm"
)

type mapConfigStub struct {
	contractsconfig.Config
	values map[string]any
}

func (c mapConfigStub) Get(path string, fallback ...any) any {
	if v, ok := c.values[path]; ok {
		return v
	}
	if len(fallback) > 0 {
		return fallback[0]
	}
	return nil
}

func (c mapConfigStub) GetString(path string, fallback ...string) string {
	if v, ok := c.values[path].(string); ok {
		return v
	}
	if len(fallback) > 0 {
		return fallback[0]
	}
	return ""
}

func TestPerInstanceDefaultStringLengthAndTimePrecisionIsolation(t *testing.T) {
	t.Cleanup(func() {
		require.NoError(t, SetDefaultStringLength(DefaultStringLength))
		require.NoError(t, SetDefaultTimePrecision(0))
	})

	schemaA := &Schema{connectionName: "conn_a"}
	schemaB := &Schema{connectionName: "conn_b"}

	// Validation
	require.ErrorIs(t, schemaA.DefaultStringLength(0), errors.SchemaInvalidLength)
	require.ErrorIs(t, schemaA.DefaultStringLength(-10), errors.SchemaInvalidLength)
	require.ErrorIs(t, schemaA.DefaultTimePrecision(-1), errors.SchemaInvalidPrecision)

	// Per-instance mutation on schemaA must not pollute schemaB or global defaults.
	require.NoError(t, schemaA.DefaultStringLength(191))
	require.NoError(t, schemaA.DefaultTimePrecision(2))

	bpA := NewBlueprint(schemaA, "", "users")
	assert.Equal(t, 191, bpA.String("name").GetLength())
	assert.Equal(t, 191, bpA.Char("code").GetLength())
	assert.Equal(t, 80, bpA.String("explicit", 80).GetLength())
	assert.Equal(t, 4, bpA.Char("explicit_char", 4).GetLength())
	assert.Equal(t, 2, bpA.Timestamp("created_at").GetPrecision())
	assert.Equal(t, 2, bpA.DateTime("published_at").GetPrecision())
	assert.Equal(t, 6, bpA.Timestamp("explicit_ts", 6).GetPrecision())

	bpB := NewBlueprint(schemaB, "", "users")
	assert.Equal(t, DefaultStringLength, bpB.String("name").GetLength())
	assert.Equal(t, DefaultStringLength, bpB.Char("code").GetLength())
	assert.Equal(t, 0, bpB.Timestamp("created_at").GetPrecision())

	// Global SetDefaultStringLength / SetDefaultTimePrecision remain fallback for unconfigured schemas.
	require.NoError(t, SetDefaultStringLength(180))
	require.NoError(t, SetDefaultTimePrecision(4))

	bpB2 := NewBlueprint(schemaB, "", "users")
	assert.Equal(t, 180, bpB2.String("name").GetLength())
	assert.Equal(t, 4, bpB2.Timestamp("created_at").GetPrecision())

	// schemaA still uses its per-instance overrides (191 / 2).
	bpA2 := NewBlueprint(schemaA, "", "users")
	assert.Equal(t, 191, bpA2.String("name").GetLength())
	assert.Equal(t, 2, bpA2.Timestamp("created_at").GetPrecision())

	// Connection-level configuration overrides global fallback without polluting sibling connections.
	cfg := mapConfigStub{values: map[string]any{
		"database.connections.conn_cfg.default_string_length":  160,
		"database.connections.conn_cfg.default_time_precision": 0,
	}}
	schemaCfg := &Schema{config: cfg, connectionName: "conn_cfg"}
	schemaOther := &Schema{config: cfg, connectionName: "conn_other"}

	bpCfg := NewBlueprint(schemaCfg, "", "users")
	assert.Equal(t, 160, bpCfg.String("name").GetLength())
	assert.Equal(t, 0, bpCfg.Timestamp("created_at").GetPrecision())

	bpOther := NewBlueprint(schemaOther, "", "users")
	assert.Equal(t, 180, bpOther.String("name").GetLength())
	assert.Equal(t, 4, bpOther.Timestamp("created_at").GetPrecision())
}

type fkConstraintTestGrammar struct {
	contractsdriver.Grammar
}

func (fkConstraintTestGrammar) CompileSchemaOperation(op contractsdriver.SchemaOperation) ([]contractsdriver.SchemaStatement, error) {
	if op.Kind == "foreignKeys" {
		if op.Enabled {
			return []contractsdriver.SchemaStatement{{SQL: "PRAGMA foreign_keys = ON"}}, nil
		}
		return []contractsdriver.SchemaStatement{{SQL: "PRAGMA foreign_keys = OFF"}}, nil
	}
	return nil, nil
}

func (fkConstraintTestGrammar) ForeignKeyStateQuery() string {
	return "PRAGMA foreign_keys"
}

type singleConnLeaseTx struct {
	contractsdb.Tx
	mu         sync.Mutex
	fkEnabled  bool
	statements []string
	release    func()
	closed     bool
}

func (t *singleConnLeaseTx) Scalar(sql string, _ ...any) (any, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.statements = append(t.statements, sql)
	return t.fkEnabled, nil
}

func (t *singleConnLeaseTx) Statement(sql string, _ ...any) error {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.statements = append(t.statements, sql)
	switch sql {
	case "PRAGMA foreign_keys = OFF":
		t.fkEnabled = false
	case "PRAGMA foreign_keys = ON":
		t.fkEnabled = true
	}
	return nil
}

func (t *singleConnLeaseTx) StatementContext(_ context.Context, sql string, bindings ...any) error {
	return t.Statement(sql, bindings...)
}

func (t *singleConnLeaseTx) TransactionLevel() int { return 0 }

func (t *singleConnLeaseTx) Close() error {
	t.mu.Lock()
	if !t.closed {
		t.closed = true
		release := t.release
		t.mu.Unlock()
		if release != nil {
			release()
		}
		return nil
	}
	t.mu.Unlock()
	return nil
}

// singleConnPoolDB simulates a sql.DB with MaxOpenConns(1): acquiring a second
// write connection while the sole connection is leased blocks until timeout.
type singleConnPoolDB struct {
	contractsdb.DB
	slot       chan struct{}
	tx         *singleConnLeaseTx
	acquires   int
	fkInitTrue bool
}

func newSingleConnPoolDB() *singleConnPoolDB {
	slot := make(chan struct{}, 1)
	slot <- struct{}{}
	p := &singleConnPoolDB{slot: slot, fkInitTrue: true}
	p.tx = &singleConnLeaseTx{
		fkEnabled: true,
		release: func() {
			slot <- struct{}{}
		},
	}
	return p
}

func (p *singleConnPoolDB) AcquireWriteConnection() (contractsdb.WriteConnection, error) {
	select {
	case <-p.slot:
		p.acquires++
		p.tx.closed = false
		return p.tx, nil
	case <-time.After(200 * time.Millisecond):
		return nil, context.DeadlineExceeded
	}
}

func TestWithoutForeignKeyConstraints_NestedSingleConnPoolNoDeadlockAndOptionIsolation(t *testing.T) {
	pool := newSingleConnPoolDB()
	root := &Schema{
		constraints: &schemaConstraintScope{},
		db:          pool,
		grammar:     fkConstraintTestGrammar{},
	}

	err := root.WithoutForeignKeyConstraints(func(outer contractsschema.Schema) error {
		require.NoError(t, outer.DefaultStringLength(200))
		require.False(t, pool.tx.fkEnabled, "FKs must be disabled inside outer scope")
		require.Equal(t, 1, pool.acquires)

		outerImpl := outer.(*Schema)
		assert.Equal(t, 200, NewBlueprint(outerImpl, "", "users").String("name").GetLength())

		// Nested WithoutForeignKeyConstraints must reuse outer pinned lease (no 2nd AcquireWriteConnection)
		// and isolate per-instance options from outer scope.
		err := outer.WithoutForeignKeyConstraints(func(inner contractsschema.Schema) error {
			require.NoError(t, inner.DefaultStringLength(120))
			require.Equal(t, 1, pool.acquires, "nested call must not acquire a second connection")
			require.Same(t, outer.DB(), inner.DB(), "nested call must reuse outer pinned write connection")
			require.False(t, pool.tx.fkEnabled, "FKs must stay disabled inside nested scope")

			innerImpl := inner.(*Schema)
			assert.Equal(t, 120, NewBlueprint(innerImpl, "", "users").String("name").GetLength())
			return inner.Sql("CREATE TABLE child (id INT)")
		})
		require.NoError(t, err)

		// After nested exits, outer lease must STILL be open and FKs must STILL be disabled,
		// and outer's DefaultStringLength(200) must not have been overwritten by inner's 120.
		require.False(t, pool.tx.closed, "nested exit must not close outer pinned connection")
		require.False(t, pool.tx.fkEnabled, "nested exit must not prematurely re-enable FKs")
		assert.Equal(t, 200, NewBlueprint(outerImpl, "", "users").String("name").GetLength())

		return outer.Sql("DROP TABLE child")
	})
	require.NoError(t, err)

	// After outer exits, FKs must be restored and the lease closed back to the MaxOpenConns(1) pool.
	require.True(t, pool.tx.fkEnabled, "outer exit must restore FK enforcement")
	require.True(t, pool.tx.closed, "outer exit must release leased write connection")
	require.Equal(t, 1, len(pool.slot), "connection slot must be returned to pool")
	assert.Equal(t, DefaultStringLength, NewBlueprint(root, "", "users").String("name").GetLength())
	assert.Equal(t, []string{
		"PRAGMA foreign_keys",
		"PRAGMA foreign_keys = OFF",
		"CREATE TABLE child (id INT)",
		"DROP TABLE child",
		"PRAGMA foreign_keys = ON",
	}, pool.tx.statements)
}

func TestNewSchemaInitializesRootConnectionFromConfigDefaultAndConcurrentRegistry(t *testing.T) {
	mockConfig := mocksconfig.NewConfig(t)
	rootOrm := mocksorm.NewEngine(t)
	subOrm := mocksorm.NewEngine(t)
	mockDriver := mocksdriver.NewDriver(t)
	mockGrammar := mocksdriver.NewGrammar(t)
	mockProcessor := mocksdriver.NewProcessor(t)

	// writers[0].Connection is empty; NewSchema must resolve rootConnection from config "database.default".
	mockConfig.EXPECT().GetString("database.default").Return("primary").Once()
	mockConfig.EXPECT().Get("database.connections.primary.via").Return(func() (contractsdriver.Driver, error) {
		return mockDriver, nil
	}).Maybe()
	mockConfig.EXPECT().Get("database.connections.analytics.via").Return(func() (contractsdriver.Driver, error) {
		return mockDriver, nil
	}).Maybe()

	mockDriver.EXPECT().Pool().Return(contractsdatabase.Pool{
		Writers: []contractsdatabase.Config{{Connection: "", Driver: "postgres"}},
	}).Maybe()
	mockDriver.EXPECT().Grammar().Return(mockGrammar).Maybe()
	mockDriver.EXPECT().Processor().Return(mockProcessor).Maybe()
	rootOrm.EXPECT().Name().Return("primary").Maybe()
	rootOrm.EXPECT().Connection("analytics").Return(subOrm).Maybe()

	s, err := NewSchema(mockConfig, nil, rootOrm, mockDriver, nil)
	require.NoError(t, err)
	assert.Equal(t, "primary", s.rootConnection)
	assert.Same(t, rootOrm, s.rootOrm)

	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			for i := 0; i < 25; i++ {
				_ = s.GetConnection()
				s.Register([]contractsschema.Migration{
					testMigrationStub{sig: fmt.Sprintf("2026_01_%02d_%02d", id, i)},
				})
				_ = s.Migrations()
				s.Extend(contractsschema.Extension{
					GoTypes: []contractsschema.GoType{
						{Pattern: fmt.Sprintf("custom_%d", id), Type: "string", NullType: "*string"},
					},
					Models: []any{&User{}, &Address{}},
				})
				_ = s.GoTypes()
				_ = s.GetModel("schema.User")
				connSchema := s.Connection("primary")
				assert.Same(t, rootOrm, connSchema.(*Schema).OrmEngine())
			}
		}(worker)
	}
	wg.Wait()
}
