package has_one_or_many_with_attributes_pending

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasegorm "github.com/gradii/framework/database/gorm"
	"github.com/gradii/framework/database/query/core"
)

// --- models ------------------------------------------------------------------

type relatedPendingAttributesModel struct {
	ID            uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	ParentID      uint64 `gorm:"column:parent_id"`
	Relatable     uint64 `gorm:"column:relatable"`
	RelatableID   uint64 `gorm:"column:relatable_id"`
	RelatableType string `gorm:"column:relatable_type"`
	AKey          string `gorm:"column:a key"`
	A             string `gorm:"column:a"`
	B             string `gorm:"column:b"`
	C             string `gorm:"column:c"`
	Attr          string `gorm:"column:attr"`
	IsAdmin       bool   `gorm:"column:is_admin"`
}

func (relatedPendingAttributesModel) TableName() string { return "related_pending_attributes_models" }

func (relatedPendingAttributesModel) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Children":        contractsorm.HasMany{Related: &relatedPendingAttributesModel{}, ForeignKey: "parent_id"},
		"OnlyChild":       contractsorm.HasOne{Related: &relatedPendingAttributesModel{}, ForeignKey: "parent_id"},
		"Relatables":      contractsorm.MorphMany{Related: &relatedPendingAttributesModel{}, Name: "relatable"},
		"SingleRelatable": contractsorm.MorphOne{Related: &relatedPendingAttributesModel{}, Name: "relatable"},
		"Overridable":     contractsorm.HasMany{Related: &relatedPendingAttributesModel{}, ForeignKey: "relatable"},
	}
}

// --- ports of the corpus -----------------------------------------------------

func TestHasOneOrManyWithAttributesPending_HasManyAddsAttributes(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedPendingAttributesModel{ID: 123}

	relatedModel, err := tx.HasMany[relatedPendingAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"a key": "the value"}, false).
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.ParentID)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributesPending_HasOneAddsAttributes(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedPendingAttributesModel{ID: 123}

	relatedModel, err := tx.HasOne[relatedPendingAttributesModel](&parent, "OnlyChild").
		WithAttributes(map[string]any{"a key": "the value"}, false).
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.ParentID)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributesPending_MorphManyAddsAttributes(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedPendingAttributesModel{ID: 123}

	relatedModel, err := tx.MorphMany[relatedPendingAttributesModel](&parent, "Relatables").
		WithAttributes(map[string]any{"a key": "the value"}, false).
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.RelatableID)
	assert.Equal(t, "related_pending_attributes_models", relatedModel.RelatableType)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributesPending_MorphOneAddsAttributes(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedPendingAttributesModel{ID: 123}

	relatedModel, err := tx.MorphOne[relatedPendingAttributesModel](&parent, "SingleRelatable").
		WithAttributes(map[string]any{"a key": "the value"}, false).
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.RelatableID)
	assert.Equal(t, "related_pending_attributes_models", relatedModel.RelatableType)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributesPending_PendingAttributesCanBeOverridden(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedPendingAttributesModel{}

	relatedModel, err := tx.HasMany[relatedPendingAttributesModel](&parent, "Overridable").
		WithAttributes(map[string]any{"a key": "a value"}, false).
		Make(map[string]any{"a key": "the value"})
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributesPending_QueryingDoesNotBreakWither(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedPendingAttributesModel{ID: 123}

	relatedModel, err := tx.HasMany[relatedPendingAttributesModel](&parent, "Children").
		Where("a key", "the value").
		WithAttributes(map[string]any{"a key": "the value"}, false).
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.ParentID)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributesPending_AttributesCanBeAppended(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedPendingAttributesModel{}

	relatedModel, err := tx.HasMany[relatedPendingAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"a": "A"}, false).
		WithAttributes(map[string]any{"b": "B"}, false).
		WithAttributes(map[string]any{"a": "AA"}, false).
		Make(map[string]any{"b": "BB", "c": "C"})
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, "AA", relatedModel.A)
	assert.Equal(t, "BB", relatedModel.B)
	assert.Equal(t, "C", relatedModel.C)
}

func TestHasOneOrManyWithAttributesPending_SingleAttributeApi(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedPendingAttributesModel{}

	relatedModel, err := tx.HasMany[relatedPendingAttributesModel](&parent, "Children").
		WithAttributes("attr", "Value", false).
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, "Value", relatedModel.Attr)
}

func relationBaseWheres(t *testing.T, rel contractsorm.RelationQuery) []core.Where {
	t.Helper()

	unwrapper, ok := rel.(interface {
		GetQuery() contractsorm.EngineQuery
	})
	require.True(t, ok, "relation must expose GetQuery")
	ob, ok := unwrapper.GetQuery().(*databasegorm.OrmBuilder)
	require.True(t, ok, "relation query must be *OrmBuilder")

	return ob.ToBase().State().Wheres
}

func TestHasOneOrManyWithAttributesPending_WheresAreNotSet(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedPendingAttributesModel{ID: 123}

	relationship := tx.HasMany[relatedPendingAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"a key": "the value"}, false)

	wheres := relationBaseWheres(t, relationship.Unwrap())

	assert.Contains(t, wheres, core.Where{
		Type:     core.WhereBasic,
		Column:   "related_pending_attributes_models.parent_id",
		Operator: "=",
		Value:    uint64(123),
		Boolean:  core.BooleanAnd,
	})
	assert.Contains(t, wheres, core.Where{
		Type:    core.WhereNotNullType,
		Column:  "related_pending_attributes_models.parent_id",
		Boolean: core.BooleanAnd,
	})
	assert.Len(t, wheres, 2)
}

func TestHasOneOrManyWithAttributesPending_NullValueIsAccepted(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedPendingAttributesModel{ID: 123}

	relationship := tx.HasMany[relatedPendingAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"a key": nil}, false)

	wheres := relationBaseWheres(t, relationship.Unwrap())

	relatedModel, err := relationship.Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Empty(t, relatedModel.AKey)
	assert.Contains(t, wheres, core.Where{
		Type:     core.WhereBasic,
		Column:   "related_pending_attributes_models.parent_id",
		Operator: "=",
		Value:    uint64(123),
		Boolean:  core.BooleanAnd,
	})
	assert.Contains(t, wheres, core.Where{
		Type:    core.WhereNotNullType,
		Column:  "related_pending_attributes_models.parent_id",
		Boolean: core.BooleanAnd,
	})
	assert.Len(t, wheres, 2)
}

func TestHasOneOrManyWithAttributesPending_OneKeepsAttributesFromHasMany(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedPendingAttributesModel{ID: 123}

	relatedModel, err := tx.HasMany[relatedPendingAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"a key": "the value"}, false).
		One().
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.ParentID)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributesPending_OneKeepsAttributesFromMorphMany(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedPendingAttributesModel{ID: 123}

	relatedModel, err := tx.MorphMany[relatedPendingAttributesModel](&parent, "Relatables").
		WithAttributes(map[string]any{"a key": "the value"}, false).
		One().
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.RelatableID)
	assert.Equal(t, "related_pending_attributes_models", relatedModel.RelatableType)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributesPending_HasManyAddsCastedAttributes(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedPendingAttributesModel{ID: 123}

	relatedModel, err := tx.HasMany[relatedPendingAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"is_admin": true}, false).
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.ParentID)
	assert.True(t, relatedModel.IsAdmin)
}

func TestHasOneOrManyWithAttributesPending_SaveCarriesPendingAttributes(t *testing.T) {
	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table related_pending_attributes_models (id integer primary key autoincrement, parent_id integer, relatable integer, relatable_id integer, relatable_type text, "a key" text, a text, b text, c text, attr text, is_admin integer)`)

	parent := relatedPendingAttributesModel{ID: 123}

	var relatedModel relatedPendingAttributesModel
	require.NoError(t, tx.HasMany[relatedPendingAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"a key": "the value"}, false).
		Save(&relatedModel))

	reloaded, err := tx.Query[relatedPendingAttributesModel]().Where("parent_id", uint64(123)).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, uint64(123), reloaded.ParentID)
	assert.Equal(t, "the value", reloaded.AKey, "save carries the pending attribute, as HasOneOrMany.php:498 does for create and save alike")
}

func TestHasOneOrManyWithAttributesPending_FirstOrCreateCarriesPendingAttributes(t *testing.T) {
	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table related_pending_attributes_models (id integer primary key autoincrement, parent_id integer, relatable integer, relatable_id integer, relatable_type text, "a key" text, a text, b text, c text, attr text, is_admin integer)`)

	parent := relatedPendingAttributesModel{ID: 123}

	_, err := tx.HasMany[relatedPendingAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"a key": "the value"}, false).
		FirstOrCreate()
	require.NoError(t, err)

	reloaded, err := tx.Query[relatedPendingAttributesModel]().Where("parent_id", uint64(123)).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, uint64(123), reloaded.ParentID)
	assert.Equal(t, "the value", reloaded.AKey, "firstOrCreate's createOrFirst fallback merges the pending attribute (HasOneOrMany.php:498 via create)")
}
