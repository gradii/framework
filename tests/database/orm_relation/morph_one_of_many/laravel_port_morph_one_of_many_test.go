package morph_one_of_many

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
)

// This file ports Laravel's tests/Database/DatabaseEloquentMorphOneOfManyTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, named TestMorphOneOfMany_<method without the
// test prefix>. The corpus's two tables mirror createSchema() in sqlite DDL — morphs('stateful')
// becomes the stateful_type + stateful_id column pair. Rows are seeded through the ORM, and
// relations are loaded explicitly through Query[T].Load — the harness's lazy-loading rule, since
// Go has no property-access magic.

// --- models ------------------------------------------------------------------

// morphOneOfManyProduct ports MorphOneOfManyTestProduct: only the id column is real; the relation
// destinations are kept out of the table by gorm:"-".
type morphOneOfManyProduct struct {
	ID uint `gorm:"column:id;primaryKey;autoIncrement"`

	States          []*morphOneOfManyState `gorm:"-"`
	CurrentState    *morphOneOfManyState   `gorm:"-"`
	CurrentFooState *morphOneOfManyState   `gorm:"-"`
}

func (morphOneOfManyProduct) TableName() string { return "products" }

func (morphOneOfManyProduct) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"States": contractsorm.MorphMany{Related: &morphOneOfManyState{}, Name: "stateful"},
		// current_state(): morphOne(...)->ofMany(), the aggregate defaulting to id MAX.
		"CurrentState": contractsorm.MorphOne{
			Related: &morphOneOfManyState{}, Name: "stateful",
			OnQuery: contractsorm.Rel[morphOneOfManyState](func(q contractsorm.Query[morphOneOfManyState]) contractsorm.Query[morphOneOfManyState] {
				return q.OfMany("", "")
			}),
		},
		// current_foo_state(): ofMany(['id' => 'max'], where type = foo).
		"CurrentFooState": contractsorm.MorphOne{
			Related: &morphOneOfManyState{}, Name: "stateful",
			OnQuery: contractsorm.Rel[morphOneOfManyState](func(q contractsorm.Query[morphOneOfManyState]) contractsorm.Query[morphOneOfManyState] {
				return q.OfManyColumns(
					[]contractsorm.OfManyColumn{{Column: "id", Aggregate: "max"}},
					func(sub contractsorm.Query[morphOneOfManyState]) contractsorm.Query[morphOneOfManyState] {
						return sub.Where("type", "foo")
					},
				)
			}),
		},
	}
}

// morphOneOfManyState ports MorphOneOfManyTestState. StatefulID/StatefulType are the
// morphs('stateful') column pair.
type morphOneOfManyState struct {
	ID           uint   `gorm:"column:id;primaryKey;autoIncrement"`
	StatefulID   uint   `gorm:"column:stateful_id"`
	StatefulType string `gorm:"column:stateful_type"`
	State        string `gorm:"column:state"`
	Type         string `gorm:"column:type"`
}

func (morphOneOfManyState) TableName() string { return "states" }

// morphOneOfManyAggregateDest is the scan target for the withExists reads: Laravel exposes
// current_state_exists / current_foo_state_exists as dynamic attributes on the product model, while
// a Go model's table columns are fixed — the alias destinations live on a separate struct or every
// products insert would try to write the pseudo-columns.
type morphOneOfManyAggregateDest struct {
	ID                    uint `gorm:"column:id"`
	CurrentStateExists    bool `gorm:"column:current_state_exists"`
	CurrentFooStateExists bool `gorm:"column:current_foo_state_exists"`
}

// --- schema and seeding ------------------------------------------------------

// morphOneOfManySchema mirrors the corpus's createSchema() in sqlite DDL.
func morphOneOfManySchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table products (id integer primary key autoincrement)`,
		`create table states (id integer primary key autoincrement, stateful_type varchar not null, stateful_id integer not null, state varchar not null, type varchar null)`,
	)
}

// morphOneOfManySeedProduct creates the single products row the corpus's create() would: id 1.
func morphOneOfManySeedProduct(t *testing.T, tx *contractsorm.Tx) morphOneOfManyProduct {
	t.Helper()

	// The corpus's products table carries only the auto-increment id, and the ORM compiles an
	// all-defaults struct insert as `insert into "products" () values ()`, which sqlite rejects.
	// The helper therefore writes the explicit id the auto increment would assign; every assertion
	// observes the same rows.
	product := morphOneOfManyProduct{ID: 1}
	_, err := tx.Query[morphOneOfManyProduct]().FillAndInsert(map[string]any{"id": 1})
	require.NoError(t, err)

	return product
}

// morphOneOfManyCreateState ports $product->states()->create([...]) for the given attributes.
func morphOneOfManyCreateState(t *testing.T, tx *contractsorm.Tx, product *morphOneOfManyProduct, state morphOneOfManyState) morphOneOfManyState {
	t.Helper()

	require.NoError(t, tx.MorphMany[morphOneOfManyState](product, "States").Create(&state))

	return state
}

// --- ports of the corpus -----------------------------------------------------

func TestMorphOneOfMany_EagerLoadingAppliesConstraintsToInnerJoinSubQuery(t *testing.T) {
	tx := newRelationQuery(t)
	morphOneOfManySchema(t, tx)

	product := morphOneOfManySeedProduct(t, tx)
	_ = morphOneOfManyCreateState(t, tx, &product, morphOneOfManyState{State: "draft"})

	ctx := databasedb.EnableQueryLog(context.Background())
	found, err := tx.WithContext(ctx).Query[morphOneOfManyProduct]().With("CurrentState").Get()
	require.NoError(t, err)
	require.Len(t, found, 1)
	require.NotNil(t, found[0].CurrentState)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the main read and the eager read")
	assert.Equal(t, `select "states".* from "states" inner join (select MAX("states"."id") as "id_aggregate", "states"."stateful_id", "states"."stateful_type" from "states" where "states"."stateful_id" in (1) and "states"."stateful_type" = 'products' group by "states"."stateful_id", "states"."stateful_type") as "current_state" on "current_state"."id_aggregate" = "states"."id" and "current_state"."stateful_type" = "states"."stateful_type" and "current_state"."stateful_id" = "states"."stateful_id"`, logs[1].Query)
}

func TestMorphOneOfMany_ReceivingModel(t *testing.T) {
	tx := newRelationQuery(t)
	morphOneOfManySchema(t, tx)

	product := morphOneOfManySeedProduct(t, tx)
	_ = morphOneOfManyCreateState(t, tx, &product, morphOneOfManyState{State: "draft"})
	_ = morphOneOfManyCreateState(t, tx, &product, morphOneOfManyState{State: "active"})

	// Laravel reads $product->current_state, which lazy-loads; the port loads explicitly.
	require.NoError(t, tx.Query[morphOneOfManyProduct]().Load(&product, "CurrentState"))
	require.NotNil(t, product.CurrentState)
	assert.Equal(t, "active", product.CurrentState.State)
}

func TestMorphOneOfMany_MorphType(t *testing.T) {
	tx := newRelationQuery(t)
	morphOneOfManySchema(t, tx)

	product := morphOneOfManySeedProduct(t, tx)
	_ = morphOneOfManyCreateState(t, tx, &product, morphOneOfManyState{State: "draft"})
	_ = morphOneOfManyCreateState(t, tx, &product, morphOneOfManyState{State: "active"})

	// Laravel: $state = $product->states()->make(['state' => 'foo']); $state->stateful_type = 'bar';
	// $state->save(); FindOrNew with no row at the id returns a new instance pre-setting the FK
	// (and morph type) without persisting, and the override + Save below then writes the row
	// carrying the foreign morph type.
	state, err := tx.MorphMany[morphOneOfManyState](&product, "States").FindOrNew(999)
	require.NoError(t, err)
	require.NotNil(t, state)
	require.Equal(t, uint(1), state.StatefulID)
	state.State = "foo"
	state.StatefulType = "bar"
	require.NoError(t, tx.Query[morphOneOfManyState]().Save(state))
	require.NotZero(t, state.ID, "Save must have inserted the foreign-type row")

	require.NoError(t, tx.Query[morphOneOfManyProduct]().Load(&product, "CurrentState"))
	require.NotNil(t, product.CurrentState)
	assert.Equal(t, "active", product.CurrentState.State)
}

func TestMorphOneOfMany_ForceCreateMorphType(t *testing.T) {
	tx := newRelationQuery(t)
	morphOneOfManySchema(t, tx)

	product := morphOneOfManySeedProduct(t, tx)

	relation := tx.MorphMany[morphOneOfManyState](&product, "States")

	state := morphOneOfManyState{State: "active"}
	require.NoError(t, relation.ForceCreate(&state))
	require.NotZero(t, state.ID)
	// The FK and morph columns are set on the created model from the parent.
	assert.Equal(t, uint(1), state.StatefulID)
	assert.Equal(t, "products", state.StatefulType)

	require.NoError(t, tx.Query[morphOneOfManyProduct]().Load(&product, "CurrentState"))
	require.NotNil(t, product.CurrentState)
	// Laravel asserts $product->current_state->stateful_type === MorphOneOfManyTestProduct::class —
	// the created row carries the parent's default morph identity, which this framework represents
	// as the parent's table name.
	assert.Equal(t, "products", product.CurrentState.StatefulType)
}

func TestMorphOneOfMany_Exists(t *testing.T) {
	tx := newRelationQuery(t)
	morphOneOfManySchema(t, tx)

	product := morphOneOfManySeedProduct(t, tx)
	previousState := morphOneOfManyCreateState(t, tx, &product, morphOneOfManyState{State: "draft"})
	currentState := morphOneOfManyCreateState(t, tx, &product, morphOneOfManyState{State: "active"})

	// Laravel: whereHas('current_state', whereKey(previous_state))->exists() is false because the
	// one-of-many join inside the exists subquery narrows it to the current state; constraining by
	// the current state's key is true.
	exists, err := tx.Query[morphOneOfManyProduct]().WhereHasRel("CurrentState", func(q contractsorm.Query[morphOneOfManyState]) contractsorm.Query[morphOneOfManyState] {
		return q.Where("states.id", previousState.ID)
	}).Exists()
	require.NoError(t, err)
	assert.False(t, exists)

	exists, err = tx.Query[morphOneOfManyProduct]().WhereHasRel("CurrentState", func(q contractsorm.Query[morphOneOfManyState]) contractsorm.Query[morphOneOfManyState] {
		return q.Where("states.id", currentState.ID)
	}).Exists()
	require.NoError(t, err)
	assert.True(t, exists)
}

func TestMorphOneOfMany_WithWhereHas(t *testing.T) {
	tx := newRelationQuery(t)
	morphOneOfManySchema(t, tx)

	product := morphOneOfManySeedProduct(t, tx)
	previousState := morphOneOfManyCreateState(t, tx, &product, morphOneOfManyState{State: "draft"})
	currentState := morphOneOfManyCreateState(t, tx, &product, morphOneOfManyState{State: "active"})

	// Laravel: withWhereHas('current_state', whereKey(previous_state))->exists() is false, and the
	// current state's key yields one product with the relation loaded.
	exists, err := tx.Query[morphOneOfManyProduct]().WithWhereHasRel("CurrentState", func(q contractsorm.Query[morphOneOfManyState]) contractsorm.Query[morphOneOfManyState] {
		return q.Where("states.id", previousState.ID)
	}).Exists()
	require.NoError(t, err)
	assert.False(t, exists)

	products, err := tx.Query[morphOneOfManyProduct]().WithWhereHasRel("CurrentState", func(q contractsorm.Query[morphOneOfManyState]) contractsorm.Query[morphOneOfManyState] {
		return q.Where("states.id", currentState.ID)
	}).Get()
	require.NoError(t, err)
	require.Len(t, products, 1)
	require.NotNil(t, products[0].CurrentState)
	assert.Equal(t, currentState.State, products[0].CurrentState.State)
}

func TestMorphOneOfMany_WithWhereRelation(t *testing.T) {
	tx := newRelationQuery(t)
	morphOneOfManySchema(t, tx)

	product := morphOneOfManySeedProduct(t, tx)
	currentState := morphOneOfManyCreateState(t, tx, &product, morphOneOfManyState{State: "active"})

	// Laravel's withWhereRelation is whereRelation(...)->with(callback); this ORM exposes the pair
	// through WithWhereHasRel, which builds exactly that (existence check + eager load under the
	// same typed callback), so the port calls it directly.
	activeState := func(q contractsorm.Query[morphOneOfManyState]) contractsorm.Query[morphOneOfManyState] {
		return q.Where("state", "active")
	}

	exists, err := tx.Query[morphOneOfManyProduct]().WithWhereHasRel("CurrentState", activeState).Exists()
	require.NoError(t, err)
	assert.True(t, exists)

	products, err := tx.Query[morphOneOfManyProduct]().WithWhereHasRel("CurrentState", activeState).Get()
	require.NoError(t, err)

	require.Len(t, products, 1)
	require.NotNil(t, products[0].CurrentState)
	assert.Equal(t, currentState.State, products[0].CurrentState.State)
}

func TestMorphOneOfMany_WithExists(t *testing.T) {
	tx := newRelationQuery(t)
	morphOneOfManySchema(t, tx)

	product := morphOneOfManySeedProduct(t, tx)

	found := morphOneOfManyAggregateDest{}
	require.NoError(t, tx.Query[morphOneOfManyProduct]().WithExists("CurrentState").Limit(1).Scan(&found))
	assert.False(t, found.CurrentStateExists)

	_ = morphOneOfManyCreateState(t, tx, &product, morphOneOfManyState{State: "draft"})

	require.NoError(t, tx.Query[morphOneOfManyProduct]().WithExists("CurrentState").Limit(1).Scan(&found))
	assert.True(t, found.CurrentStateExists)
}

func TestMorphOneOfMany_WithExistsWithConstraintsInJoinSubSelect(t *testing.T) {
	tx := newRelationQuery(t)
	morphOneOfManySchema(t, tx)

	product := morphOneOfManySeedProduct(t, tx)

	found := morphOneOfManyAggregateDest{}
	require.NoError(t, tx.Query[morphOneOfManyProduct]().WithExists("CurrentFooState").Limit(1).Scan(&found))
	assert.False(t, found.CurrentFooStateExists)

	_ = morphOneOfManyCreateState(t, tx, &product, morphOneOfManyState{State: "draft", Type: "foo"})

	require.NoError(t, tx.Query[morphOneOfManyProduct]().WithExists("CurrentFooState").Limit(1).Scan(&found))
	assert.True(t, found.CurrentFooStateExists)
}
