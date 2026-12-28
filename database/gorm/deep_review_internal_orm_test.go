package gorm_test

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gradii/framework/contracts/binding"
	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedriver "github.com/gradii/framework/database/driver"
	"github.com/gradii/framework/database/gorm"
	"github.com/gradii/framework/database/internal"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/errors"
	mocksconfig "github.com/gradii/framework/mocks/config"
)

type extOrmConnModel struct {
	ID   uint   `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
}

func (extOrmConnModel) TableName() string  { return "ext_orm_models" }
func (extOrmConnModel) Connection() string { return "secondary" }

type extOrmChild struct {
	ID       uint `gorm:"column:id;primaryKey"`
	ParentID uint `gorm:"column:parent_id"`
}

func (extOrmChild) TableName() string { return "ext_orm_children" }

type extOrmParent struct {
	ID       uint           `gorm:"column:id;primaryKey"`
	Children []*extOrmChild `gorm:"-"`
}

func (extOrmParent) TableName() string { return "ext_orm_parents" }

func (extOrmParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Children": contractsorm.HasMany{Related: &extOrmChild{}, ForeignKey: "parent_id"},
	}
}

type extTxStub struct {
	rolledBack bool
	committed  bool
}

func (tx *extTxStub) Commit() error   { tx.committed = true; return nil }
func (tx *extTxStub) Rollback() error { tx.rolledBack = true; return nil }

type extConnStub struct {
	lastTx *extTxStub
}

func (c *extConnStub) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *extConnStub) Close() error                        { return nil }
func (c *extConnStub) Begin() (driver.Tx, error) {
	c.lastTx = &extTxStub{}
	return c.lastTx, nil
}

type extResultStub struct{}

func (extResultStub) LastInsertId() (int64, error) { return 1, nil }
func (extResultStub) RowsAffected() (int64, error) { return 1, nil }

func (c *extConnStub) ExecContext(context.Context, string, []driver.NamedValue) (driver.Result, error) {
	return extResultStub{}, nil
}
func (c *extConnStub) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return extEmptyRows{}, nil
}

type extEmptyRows struct{}

func (extEmptyRows) Columns() []string         { return []string{"id"} }
func (extEmptyRows) Close() error              { return nil }
func (extEmptyRows) Next([]driver.Value) error { return io.EOF }

type extConnector struct{ conn *extConnStub }

func (c extConnector) Connect(context.Context) (driver.Conn, error) { return c.conn, nil }
func (c extConnector) Driver() driver.Driver                        { return nil }

func newExtOrmBuilder(t *testing.T, cfg *mocksconfig.Config, connName string) (*gorm.OrmBuilder, *sql.DB, *extConnStub) {
	t.Helper()
	stub := &extConnStub{}
	db := sql.OpenDB(extConnector{conn: stub})
	t.Cleanup(func() { _ = db.Close() })

	grammar := querybuilder.NewBaseGrammar("")
	components := databasedriver.QueryComponents{Grammar: grammar, Processor: querybuilder.NewProcessor("")}
	dbCfg := contractsdatabase.Config{Driver: "sqlite", Connection: connName}
	return gorm.NewOrmBuilder(context.Background(), cfg, dbCfg, db, nil, nil, nil, nil, nil, components), db, stub
}

func TestDeepReview_C1_M1_InternalOrmExplicitConnectionAndCleanup(t *testing.T) {
	mockCfg := mocksconfig.NewConfig(t)
	mockCfg.EXPECT().GetString("database.default").Return("primary").Maybe()
	mockCfg.EXPECT().Get("database.connections.primary.isolation_level").Return(nil).Maybe()
	mockCfg.EXPECT().Get("database.connections.secondary.via").Return(nil).Maybe()
	mockCfg.EXPECT().GetString("database.connections.secondary.driver").Return("").Maybe()

	primaryBuilder, primaryDB, primaryStub := newExtOrmBuilder(t, mockCfg, "primary")
	secondaryBuilder, secondaryDB, _ := newExtOrmBuilder(t, mockCfg, "secondary")

	cache := internal.NewQueriesCache(
		map[string]contractsorm.EngineQuery{
			"primary":   primaryBuilder,
			"secondary": secondaryBuilder,
		},
		map[string]contractsdatabase.Config{
			"primary":   {Driver: "sqlite", Connection: "primary"},
			"secondary": {Driver: "sqlite", Connection: "secondary"},
		},
	)

	defaultOrm := internal.NewOrm(
		context.Background(),
		mockCfg,
		"primary",
		contractsdatabase.Config{Driver: "sqlite", Connection: "primary"},
		primaryBuilder,
		cache,
		nil,
		nil,
		nil,
		nil,
	)

	t.Run("default Orm attempts model Connection() switch while orm.Connection(name) pins explicit connection across WithContext", func(t *testing.T) {
		// Default Orm (explicitConnection == false) attempts to switch to extOrmConnModel's "secondary" connection via BuildQuery.
		var rows []extOrmConnModel
		defaultErr := defaultOrm.WithContext(context.Background()).NewQuery().Model(&extOrmConnModel{}).Get(&rows)
		require.Error(t, defaultErr, "non-explicit Orm query must attempt switching to model Connection() = secondary")

		// Explicit orm.Connection("primary") (and WithContext on it) pins "primary" and skips switching to "secondary".
		pinnedExplicit := defaultOrm.Connection("primary").WithContext(context.Background())
		pinnedQuery := pinnedExplicit.NewQuery()
		db, err := pinnedQuery.Model(&extOrmConnModel{}).DB()
		require.NoError(t, err)
		assert.Same(t, primaryDB, db)
		assert.NotSame(t, secondaryDB, db)
		require.NoError(t, pinnedQuery.Model(&extOrmConnModel{}).Get(&rows))

		// Explicit orm.Connection("secondary") runs on secondaryDB.
		secDB, err := defaultOrm.Connection("secondary").NewQuery().DB()
		require.NoError(t, err)
		assert.Same(t, secondaryDB, secDB)
	})

	t.Run("M1: nil query guards in DB(), Transaction(), and Related()", func(t *testing.T) {
		uninitOrm := internal.NewOrm(
			context.Background(),
			mockCfg,
			"missing",
			contractsdatabase.Config{},
			nil,
			internal.NewQueriesCache(nil, nil),
			nil,
			nil,
			nil,
			nil,
		)

		db, err := uninitOrm.DB()
		assert.Nil(t, db)
		assert.ErrorIs(t, err, errors.OrmInstanceNotInitialized)

		txErr := uninitOrm.Transaction(func(contractsorm.EngineQuery) error {
			return nil
		})
		assert.ErrorIs(t, txErr, errors.OrmInstanceNotInitialized)

		assert.Nil(t, uninitOrm.Related(&extOrmParent{ID: 1}, "Children"))
	})

	t.Run("M1: Transaction recovers panics with DatabaseTransactionPanic and rolls back, and Related delegates via EngineQuery", func(t *testing.T) {
		rel := defaultOrm.Related(&extOrmParent{ID: 7}, "Children")
		require.NotNil(t, rel)
		_, isHasMany := rel.(contractsorm.HasManyRelation)
		assert.True(t, isHasMany)

		err := defaultOrm.Transaction(func(contractsorm.EngineQuery) error {
			panic("boom_tx")
		})
		require.Error(t, err)
		assert.ErrorIs(t, err, errors.DatabaseTransactionPanic)
		assert.ErrorContains(t, err, "boom_tx")
		require.NotNil(t, primaryStub.lastTx)
		assert.True(t, primaryStub.lastTx.rolledBack)
		assert.False(t, primaryStub.lastTx.committed)
	})
}

type extObserverCounter struct {
	creatingCount atomic.Int64
}

func (o *extObserverCounter) Retrieved(contractsorm.Event) error     { return nil }
func (o *extObserverCounter) Creating(contractsorm.Event) error      { o.creatingCount.Add(1); return nil }
func (o *extObserverCounter) Created(contractsorm.Event) error       { return nil }
func (o *extObserverCounter) Updating(contractsorm.Event) error      { return nil }
func (o *extObserverCounter) Updated(contractsorm.Event) error       { return nil }
func (o *extObserverCounter) Saving(contractsorm.Event) error        { return nil }
func (o *extObserverCounter) Saved(contractsorm.Event) error         { return nil }
func (o *extObserverCounter) Deleting(contractsorm.Event) error      { return nil }
func (o *extObserverCounter) Deleted(contractsorm.Event) error       { return nil }
func (o *extObserverCounter) ForceDeleting(contractsorm.Event) error { return nil }
func (o *extObserverCounter) ForceDeleted(contractsorm.Event) error  { return nil }

func TestRound2_SH7_And_SL2_InternalOrmFreshAndConcurrentObserve(t *testing.T) {
	t.Run("S-H7: Orm.Fresh invalidates Orm, DB, and Schema bindings and tolerates nil fresh callback", func(t *testing.T) {
		mockCfg := mocksconfig.NewConfig(t)
		var refreshed []any
		ormInst := internal.NewOrm(
			context.Background(),
			mockCfg,
			"primary",
			contractsdatabase.Config{Driver: "sqlite", Connection: "primary"},
			nil,
			internal.NewQueriesCache(nil, nil),
			nil,
			nil,
			func(keys ...any) {
				refreshed = append(refreshed, keys...)
			},
			nil,
		)
		ormInst.Fresh()
		assert.Equal(t, []any{binding.Orm, binding.DB, binding.Schema}, refreshed)

		nilFreshOrm := internal.NewOrm(
			context.Background(),
			mockCfg,
			"primary",
			contractsdatabase.Config{Driver: "sqlite", Connection: "primary"},
			nil,
			internal.NewQueriesCache(nil, nil),
			nil,
			nil,
			nil,
			nil,
		)
		assert.NotPanics(t, func() { nilFreshOrm.Fresh() })
	})

	t.Run("S-L2: Observe synchronizes via QueriesCache without duplicate firing or race and reaches lazy connections", func(t *testing.T) {
		mockCfg := mocksconfig.NewConfig(t)
		mockCfg.EXPECT().GetString("database.default").Return("primary").Maybe()
		mockCfg.EXPECT().Get("database.connections.lazy.via").Return(nil).Maybe()

		primaryBuilder, _, _ := newExtOrmBuilder(t, mockCfg, "primary")
		lazyBuilder, _, _ := newExtOrmBuilder(t, mockCfg, "lazy")

		cache := internal.NewQueriesCache(
			map[string]contractsorm.EngineQuery{"primary": primaryBuilder},
			map[string]contractsdatabase.Config{"primary": {Driver: "sqlite", Connection: "primary"}},
		)
		rootOrm := internal.NewOrm(
			context.Background(),
			mockCfg,
			"primary",
			contractsdatabase.Config{Driver: "sqlite", Connection: "primary"},
			primaryBuilder,
			cache,
			nil,
			nil,
			nil,
			nil,
		)

		// Derived WithContext handle taken BEFORE Observe must still see observers added later.
		derivedBeforeObserve := rootOrm.WithContext(context.Background())

		obs := &extObserverCounter{}
		rootOrm.Observe(&extOrmParent{}, obs)

		// Observer must NOT be registered twice on primaryBuilder (creating fires once, not twice).
		require.NoError(t, rootOrm.NewQuery().Create(&extOrmParent{ID: 1}))
		assert.Equal(t, int64(1), obs.creatingCount.Load())

		// Concurrent Observe + Connection + WithContext + NewQuery must be completely race-free.
		cache2 := internal.NewQueriesCache(
			map[string]contractsorm.EngineQuery{
				"primary": primaryBuilder,
				"lazy":    lazyBuilder,
			},
			map[string]contractsdatabase.Config{
				"primary": {Driver: "sqlite", Connection: "primary"},
				"lazy":    {Driver: "sqlite", Connection: "lazy"},
			},
		)
		raceOrm := internal.NewOrm(
			context.Background(),
			mockCfg,
			"primary",
			contractsdatabase.Config{Driver: "sqlite", Connection: "primary"},
			primaryBuilder,
			cache2,
			nil,
			nil,
			nil,
			nil,
		)

		var wg sync.WaitGroup
		for i := 0; i < 8; i++ {
			wg.Add(3)
			go func() {
				defer wg.Done()
				raceOrm.Observe(&extOrmChild{}, &extObserverCounter{})
			}()
			go func() {
				defer wg.Done()
				_ = raceOrm.WithContext(context.Background()).Connection("lazy").NewQuery()
			}()
			go func() {
				defer wg.Done()
				_ = derivedBeforeObserve.Connection("primary").WithContext(context.Background()).NewQuery()
			}()
		}
		wg.Wait()
	})

	t.Run("isolated WithContext(ctx).Observe stays session-local without polluting global QueriesCache or sibling sessions", func(t *testing.T) {
		mockCfg := mocksconfig.NewConfig(t)
		mockCfg.EXPECT().GetString("database.default").Return("primary").Maybe()

		primaryBuilder, _, _ := newExtOrmBuilder(t, mockCfg, "primary")
		secondaryBuilder, _, _ := newExtOrmBuilder(t, mockCfg, "secondary")

		cache := internal.NewQueriesCache(
			map[string]contractsorm.EngineQuery{
				"primary":   primaryBuilder,
				"secondary": secondaryBuilder,
			},
			map[string]contractsdatabase.Config{
				"primary":   {Driver: "sqlite", Connection: "primary"},
				"secondary": {Driver: "sqlite", Connection: "secondary"},
			},
		)
		rootOrm := internal.NewOrm(
			context.Background(),
			mockCfg,
			"primary",
			contractsdatabase.Config{Driver: "sqlite", Connection: "primary"},
			primaryBuilder,
			cache,
			nil,
			nil,
			nil,
			nil,
		)

		globalObs := &extObserverCounter{}
		rootOrm.Observe(&extOrmParent{}, globalObs)

		isoA := rootOrm.WithContext(context.Background())
		isoB := rootOrm.WithContext(context.Background())

		localObsA := &extObserverCounter{}
		isoA.Observe(&extOrmParent{}, localObsA)

		// Child WithContext and Connection derived from isoA inherit localObsA, while child WithContext Observe does not leak back up to isoA.
		childA := isoA.WithContext(context.Background())
		childObs := &extObserverCounter{}
		childA.Observe(&extOrmParent{}, childObs)

		require.NoError(t, isoA.NewQuery().Create(&extOrmParent{ID: 10}))
		assert.Equal(t, int64(1), globalObs.creatingCount.Load())
		assert.Equal(t, int64(1), localObsA.creatingCount.Load())
		assert.Equal(t, int64(0), childObs.creatingCount.Load(), "child WithContext observer must not leak back onto parent isolated session")

		require.NoError(t, isoA.Connection("secondary").NewQuery().Create(&extOrmParent{ID: 11}))
		assert.Equal(t, int64(2), globalObs.creatingCount.Load())
		assert.Equal(t, int64(2), localObsA.creatingCount.Load(), "isolated observer must propagate across Connection()")

		require.NoError(t, childA.NewQuery().Create(&extOrmParent{ID: 12}))
		assert.Equal(t, int64(3), globalObs.creatingCount.Load())
		assert.Equal(t, int64(3), localObsA.creatingCount.Load())
		assert.Equal(t, int64(1), childObs.creatingCount.Load())

		// Root Orm and sibling WithContext session isoB must NEVER fire localObsA or childObs!
		require.NoError(t, rootOrm.NewQuery().Create(&extOrmParent{ID: 13}))
		require.NoError(t, rootOrm.Connection("secondary").NewQuery().Create(&extOrmParent{ID: 14}))
		require.NoError(t, isoB.NewQuery().Create(&extOrmParent{ID: 15}))
		assert.Equal(t, int64(6), globalObs.creatingCount.Load())
		assert.Equal(t, int64(3), localObsA.creatingCount.Load(), "isolated observer must never leak to rootOrm, cached connections, or sibling sessions")
		assert.Equal(t, int64(1), childObs.creatingCount.Load())
	})
}
