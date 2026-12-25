package morph_to

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
)

// This file ports Laravel's tests/Database/DatabaseEloquentMorphToTest.php (12.x) onto the
// framework ORM: one Go test per applicable Laravel test method, named
// TestMorphTo_<method without the test prefix>.

// --- models ------------------------------------------------------------------

// morphToModelStub ports EloquentMorphToModelStub: the corpus's parent table, whose real columns
// are the foreign key plus the morph type column getRelation() hands the MorphTo constructor
// ('morph_type'). Its relation destination is an `any` field — the shape the loader fills with the
// concrete type the morph map resolves from morph_type.
type morphToModelStub struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ForeignKey uint64 `gorm:"column:foreign_key" db:"foreign_key"`
	MorphType  string `gorm:"column:morph_type" db:"morph_type"`

	Relation any `gorm:"-" db:"-"`
}

func (morphToModelStub) TableName() string { return "eloquent_morph_to_model_stubs" }

func (morphToModelStub) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Relation": contractsorm.MorphTo{Name: "relation", TypeColumn: "morph_type", IDColumn: "foreign_key"},
	}
}

// morphToRelatedStub ports EloquentMorphToRelatedStub: the corpus's related table, which carries
// only its auto-incrementing key.
type morphToRelatedStub struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
}

func (morphToRelatedStub) TableName() string { return "eloquent_morph_to_related_stubs" }

func (morphToRelatedStub) MorphClass() string { return "eloquent_morph_to_related_stub" }

// morphToDefaultParent declares the corpus's withDefault() MorphTo.
type morphToDefaultParent struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ForeignKey uint64 `gorm:"column:foreign_key" db:"foreign_key"`
	MorphType  string `gorm:"column:morph_type" db:"morph_type"`
	Username   string `gorm:"column:username" db:"username"`

	Relation any `gorm:"-" db:"-"`
}

func (morphToDefaultParent) TableName() string { return "eloquent_morph_to_model_stubs" }

func (morphToDefaultParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Relation": contractsorm.MorphTo{Name: "relation", TypeColumn: "morph_type", IDColumn: "foreign_key", WithDefault: true},
	}
}

// morphToDynamicDefaultParent is withDefault(fn ($model) => $model->username = 'taylor').
type morphToDynamicDefaultParent struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ForeignKey uint64 `gorm:"column:foreign_key" db:"foreign_key"`
	MorphType  string `gorm:"column:morph_type" db:"morph_type"`
	Username   string `gorm:"column:username" db:"username"`

	Relation any `gorm:"-" db:"-"`
}

func (morphToDynamicDefaultParent) TableName() string { return "eloquent_morph_to_model_stubs" }

func (morphToDynamicDefaultParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Relation": contractsorm.MorphTo{
			Name: "relation", TypeColumn: "morph_type", IDColumn: "foreign_key",
			WithDefault: func(related, parent any) any {
				related.(*morphToDynamicDefaultParent).Username = "taylor"
				return nil
			},
		},
	}
}

// morphToArrayDefaultParent is withDefault(['username' => 'taylor']).
type morphToArrayDefaultParent struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ForeignKey uint64 `gorm:"column:foreign_key" db:"foreign_key"`
	MorphType  string `gorm:"column:morph_type" db:"morph_type"`
	Username   string `gorm:"column:username" db:"username"`

	Relation any `gorm:"-" db:"-"`
}

func (morphToArrayDefaultParent) TableName() string { return "eloquent_morph_to_model_stubs" }

func (morphToArrayDefaultParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Relation": contractsorm.MorphTo{Name: "relation", TypeColumn: "morph_type", IDColumn: "foreign_key", WithDefault: map[string]any{"username": "taylor"}},
	}
}

func init() {
	morphmap.Register(map[string]any{
		"eloquent_morph_to_related_stub":           &morphToRelatedStub{},
		"eloquent_morph_to_related_stub_connected": &morphToRelatedConnectedStub{},
	})
}

// --- schema and seeding ------------------------------------------------------

func morphToSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table eloquent_morph_to_model_stubs (id integer primary key autoincrement, foreign_key integer null, morph_type varchar null)`,
		`create table eloquent_morph_to_related_stubs (id integer primary key autoincrement)`,
	)
}

func morphToCreateParent(t *testing.T, tx *contractsorm.Tx, id uint64) morphToModelStub {
	t.Helper()

	parent := morphToModelStub{ID: id}
	_, err := tx.Query[morphToModelStub]().FillAndInsert(map[string]any{"id": id})
	require.NoError(t, err)

	return parent
}

func morphToCreateRelated(t *testing.T, tx *contractsorm.Tx, id uint64) morphToRelatedStub {
	t.Helper()

	related := morphToRelatedStub{ID: id}
	_, err := tx.Query[morphToRelatedStub]().FillAndInsert(map[string]any{"id": id})
	require.NoError(t, err)

	return related
}

// --- ports of the corpus -----------------------------------------------------

func TestMorphTo_AssociateMethodSetsForeignKeyAndTypeOnModel(t *testing.T) {
	tx := newRelationQuery(t)
	morphToSchema(t, tx)

	parent := morphToCreateParent(t, tx, 1)
	related := morphToCreateRelated(t, tx, 1)

	require.NoError(t, tx.MorphTo[morphToRelatedStub](&parent, "Relation").Associate(&related))

	assert.Equal(t, related.ID, parent.ForeignKey)
	assert.Equal(t, "eloquent_morph_to_related_stub", parent.MorphType)

	reloaded, err := tx.Query[morphToModelStub]().Where("id", parent.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, related.ID, reloaded.ForeignKey)
	assert.Equal(t, "eloquent_morph_to_related_stub", reloaded.MorphType)

	require.NoError(t, tx.Query[morphToModelStub]().Load(reloaded, "Relation"))
	require.NotNil(t, reloaded.Relation)
	loaded, ok := reloaded.Relation.(*morphToRelatedStub)
	require.True(t, ok, "the MorphTo load must resolve eloquent_morph_to_related_stubs through the morph map")
	assert.Equal(t, related.ID, loaded.ID)
}

func TestMorphTo_DissociateMethodDeletesUnsetsKeyAndTypeOnModel(t *testing.T) {
	tx := newRelationQuery(t)
	morphToSchema(t, tx)

	parent := morphToModelStub{ID: 1, ForeignKey: 1, MorphType: "eloquent_morph_to_related_stub"}
	require.NoError(t, tx.Query[morphToModelStub]().Create(&parent))

	require.NoError(t, tx.MorphTo[morphToRelatedStub](&parent, "Relation").Dissociate())
	assert.Zero(t, parent.ForeignKey)
	assert.Zero(t, parent.MorphType)

	reloaded, err := tx.Query[morphToModelStub]().Where("id", parent.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Zero(t, reloaded.ForeignKey)
	assert.Zero(t, reloaded.MorphType)

	require.NoError(t, tx.Query[morphToModelStub]().Load(reloaded, "Relation"))
	assert.Nil(t, reloaded.Relation)
}

func TestMorphTo_MorphToWithDefault(t *testing.T) {
	tx := newRelationQuery(t)
	morphToSchema(t, tx)

	parent := morphToDefaultParent{ID: 1}
	_, err := tx.Query[morphToDefaultParent]().FillAndInsert(map[string]any{"id": uint64(1)})
	require.NoError(t, err)

	require.NoError(t, tx.Query[morphToDefaultParent]().Load(&parent, "Relation"))
	require.NotNil(t, parent.Relation)
	fallback, ok := parent.Relation.(*morphToDefaultParent)
	require.True(t, ok, "an empty type column resolves the default to the parent's own class")
	assert.Zero(t, fallback.ID)
	assert.Empty(t, fallback.MorphType)
	assert.Empty(t, fallback.Username)

	related := morphToCreateRelated(t, tx, 1)
	linked := morphToDefaultParent{ID: 2, ForeignKey: 1, MorphType: "eloquent_morph_to_related_stub"}
	_, err = tx.Query[morphToDefaultParent]().FillAndInsert(map[string]any{
		"id": uint64(2), "foreign_key": uint64(1), "morph_type": "eloquent_morph_to_related_stub",
	})
	require.NoError(t, err)
	require.NoError(t, tx.Query[morphToDefaultParent]().Load(&linked, "Relation"))
	loaded, ok := linked.Relation.(*morphToRelatedStub)
	require.True(t, ok, "a matched morph target must win over the default")
	assert.Equal(t, related.ID, loaded.ID)

	missing := morphToDefaultParent{ID: 3, ForeignKey: 99, MorphType: "eloquent_morph_to_related_stub"}
	_, err = tx.Query[morphToDefaultParent]().FillAndInsert(map[string]any{
		"id": uint64(3), "foreign_key": uint64(99), "morph_type": "eloquent_morph_to_related_stub",
	})
	require.NoError(t, err)
	require.NoError(t, tx.Query[morphToDefaultParent]().Load(&missing, "Relation"))
	missingRelated, ok := missing.Relation.(*morphToRelatedStub)
	require.True(t, ok)
	assert.Zero(t, missingRelated.ID)

	foundParents, err := tx.Query[morphToDefaultParent]().With("Relation").OrderBy("id", "asc").Get()
	require.NoError(t, err)
	require.Len(t, foundParents, 3)
	fallbackEager, ok := foundParents[0].Relation.(*morphToDefaultParent)
	require.True(t, ok)
	assert.Zero(t, fallbackEager.ID)
	linkedEager, ok := foundParents[1].Relation.(*morphToRelatedStub)
	require.True(t, ok)
	assert.Equal(t, related.ID, linkedEager.ID)
	missingEager, ok := foundParents[2].Relation.(*morphToRelatedStub)
	require.True(t, ok)
	assert.Zero(t, missingEager.ID)
}

func TestMorphTo_MorphToWithDynamicDefault(t *testing.T) {
	tx := newRelationQuery(t)
	morphToSchema(t, tx)

	parent := morphToDynamicDefaultParent{ID: 1}
	_, err := tx.Query[morphToDynamicDefaultParent]().FillAndInsert(map[string]any{"id": uint64(1)})
	require.NoError(t, err)

	require.NoError(t, tx.Query[morphToDynamicDefaultParent]().Load(&parent, "Relation"))
	require.NotNil(t, parent.Relation)
	filled, ok := parent.Relation.(*morphToDynamicDefaultParent)
	require.True(t, ok)
	assert.Equal(t, "taylor", filled.Username)
}

func TestMorphTo_MorphToWithArrayDefault(t *testing.T) {
	tx := newRelationQuery(t)
	morphToSchema(t, tx)

	parent := morphToArrayDefaultParent{ID: 1}
	_, err := tx.Query[morphToArrayDefaultParent]().FillAndInsert(map[string]any{"id": uint64(1)})
	require.NoError(t, err)

	require.NoError(t, tx.Query[morphToArrayDefaultParent]().Load(&parent, "Relation"))
	require.NotNil(t, parent.Relation)
	filled, ok := parent.Relation.(*morphToArrayDefaultParent)
	require.True(t, ok)
	assert.Equal(t, "taylor", filled.Username)
}

func TestMorphTo_MorphToWithSpecifiedClassDefault(t *testing.T) {
	tx := newRelationQuery(t)
	morphToSchema(t, tx)

	parent := morphToDefaultParent{ID: 1, MorphType: "eloquent_morph_to_related_stub"}
	_, err := tx.Query[morphToDefaultParent]().FillAndInsert(map[string]any{
		"id": uint64(1), "morph_type": "eloquent_morph_to_related_stub",
	})
	require.NoError(t, err)

	require.NoError(t, tx.Query[morphToDefaultParent]().Load(&parent, "Relation"))
	require.NotNil(t, parent.Relation)
	related, ok := parent.Relation.(*morphToRelatedStub)
	require.True(t, ok, "the default instance's class must follow the morph type column")
	assert.Zero(t, related.ID)
}

func TestMorphTo_AssociateMethodIgnoresNullValue(t *testing.T) {
	tx := newRelationQuery(t)
	morphToSchema(t, tx)

	parent := morphToModelStub{ID: 1, ForeignKey: 1, MorphType: "eloquent_morph_to_related_stub"}
	require.NoError(t, tx.Query[morphToModelStub]().Create(&parent))

	require.NoError(t, tx.MorphTo[morphToRelatedStub](&parent, "Relation").Associate(nil))

	assert.Zero(t, parent.ForeignKey)
	assert.Zero(t, parent.MorphType)

	reloaded, err := tx.Query[morphToModelStub]().Where("id", parent.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Zero(t, reloaded.ForeignKey)
	assert.Zero(t, reloaded.MorphType)

	require.NoError(t, tx.Query[morphToModelStub]().Load(reloaded, "Relation"))
	assert.Nil(t, reloaded.Relation)
}

// --- relation-object is() / isNot() ------------------------------------------

type morphToRelatedConnectedStub struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
}

func (morphToRelatedConnectedStub) TableName() string  { return "eloquent_morph_to_related_stubs" }
func (morphToRelatedConnectedStub) Connection() string { return "relation" }
func (morphToRelatedConnectedStub) MorphClass() string {
	return "eloquent_morph_to_related_stub_connected"
}

type morphToStringFkParent struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ForeignKey string `gorm:"column:foreign_key" db:"foreign_key"`
	MorphType  string `gorm:"column:morph_type" db:"morph_type"`
}

func (morphToStringFkParent) TableName() string { return "eloquent_morph_to_model_stubs" }

func (morphToStringFkParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Relation": contractsorm.MorphTo{Name: "relation", TypeColumn: "morph_type", IDColumn: "foreign_key"},
	}
}

type morphToStringKeyRelatedStub struct {
	ID string `gorm:"column:id;primaryKey" db:"id"`
}

func (morphToStringKeyRelatedStub) TableName() string  { return "eloquent_morph_to_related_stubs" }
func (morphToStringKeyRelatedStub) Connection() string { return "relation" }

type morphToOtherTableRelatedStub struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
}

func (morphToOtherTableRelatedStub) TableName() string  { return "eloquent_morph_to_related_stubs.two" }
func (morphToOtherTableRelatedStub) Connection() string { return "relation" }

type morphToOtherConnRelatedStub struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
}

func (morphToOtherConnRelatedStub) TableName() string  { return "eloquent_morph_to_related_stubs" }
func (morphToOtherConnRelatedStub) Connection() string { return "relation.two" }

func TestMorphTo_IsNotNull(t *testing.T) {
	tx := newRelationQuery(t)

	parent := morphToModelStub{ID: 1, ForeignKey: 1, MorphType: "eloquent_morph_to_related_stub_connected"}
	rel := tx.EngineQuery().Related(&parent, "Relation")
	assert.False(t, rel.Is(nil))
}

func TestMorphTo_IsModel(t *testing.T) {
	tx := newRelationQuery(t)

	parent := morphToModelStub{ID: 1, ForeignKey: 1, MorphType: "eloquent_morph_to_related_stub_connected"}
	rel := tx.EngineQuery().Related(&parent, "Relation")
	assert.True(t, rel.Is(&morphToRelatedConnectedStub{ID: 1}))
}

func TestMorphTo_IsModelWithIntegerParentKey(t *testing.T) {
	tx := newRelationQuery(t)

	parent := morphToModelStub{ID: 1, ForeignKey: 1, MorphType: "eloquent_morph_to_related_stub_connected"}
	rel := tx.EngineQuery().Related(&parent, "Relation")
	assert.True(t, rel.Is(&morphToStringKeyRelatedStub{ID: "1"}))
}

func TestMorphTo_IsModelWithIntegerRelatedKey(t *testing.T) {
	tx := newRelationQuery(t)

	parent := morphToStringFkParent{ID: 1, ForeignKey: "1", MorphType: "eloquent_morph_to_related_stub_connected"}
	rel := tx.EngineQuery().Related(&parent, "Relation")
	assert.True(t, rel.Is(&morphToRelatedConnectedStub{ID: 1}))
}

func TestMorphTo_IsModelWithIntegerKeys(t *testing.T) {
	tx := newRelationQuery(t)

	parent := morphToModelStub{ID: 1, ForeignKey: 1, MorphType: "eloquent_morph_to_related_stub_connected"}
	rel := tx.EngineQuery().Related(&parent, "Relation")
	assert.True(t, rel.Is(&morphToRelatedConnectedStub{ID: 1}))
}

func TestMorphTo_IsNotModelWithNullParentKey(t *testing.T) {
	tx := newRelationQuery(t)

	parent := morphToModelStub{ID: 1, MorphType: "eloquent_morph_to_related_stub_connected"}
	rel := tx.EngineQuery().Related(&parent, "Relation")
	assert.False(t, rel.Is(&morphToRelatedConnectedStub{ID: 1}))
}

func TestMorphTo_IsNotModelWithNullRelatedKey(t *testing.T) {
	tx := newRelationQuery(t)

	parent := morphToModelStub{ID: 1, ForeignKey: 1, MorphType: "eloquent_morph_to_related_stub_connected"}
	rel := tx.EngineQuery().Related(&parent, "Relation")
	assert.False(t, rel.Is(&morphToRelatedConnectedStub{}))
}

func TestMorphTo_IsNotModelWithAnotherKey(t *testing.T) {
	tx := newRelationQuery(t)

	parent := morphToModelStub{ID: 1, ForeignKey: 1, MorphType: "eloquent_morph_to_related_stub_connected"}
	rel := tx.EngineQuery().Related(&parent, "Relation")
	assert.False(t, rel.Is(&morphToRelatedConnectedStub{ID: 2}))
}

func TestMorphTo_IsNotModelWithAnotherTable(t *testing.T) {
	tx := newRelationQuery(t)

	parent := morphToModelStub{ID: 1, ForeignKey: 1, MorphType: "eloquent_morph_to_related_stub_connected"}
	rel := tx.EngineQuery().Related(&parent, "Relation")
	assert.False(t, rel.Is(&morphToOtherTableRelatedStub{ID: 1}))
}

func TestMorphTo_IsNotModelWithAnotherConnection(t *testing.T) {
	tx := newRelationQuery(t)

	parent := morphToModelStub{ID: 1, ForeignKey: 1, MorphType: "eloquent_morph_to_related_stub_connected"}
	rel := tx.EngineQuery().Related(&parent, "Relation")
	assert.False(t, rel.Is(&morphToOtherConnRelatedStub{ID: 1}))
}
