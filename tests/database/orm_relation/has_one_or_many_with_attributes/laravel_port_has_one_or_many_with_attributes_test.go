package has_one_or_many_with_attributes

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasegorm "github.com/gradii/framework/database/gorm"
	"github.com/gradii/framework/database/query/core"
)

// --- models ------------------------------------------------------------------

type relatedWithAttributesModel struct {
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

func (relatedWithAttributesModel) TableName() string { return "related_with_attributes_models" }

func (relatedWithAttributesModel) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Children":        contractsorm.HasMany{Related: &relatedWithAttributesModel{}, ForeignKey: "parent_id"},
		"OnlyChild":       contractsorm.HasOne{Related: &relatedWithAttributesModel{}, ForeignKey: "parent_id"},
		"Relatables":      contractsorm.MorphMany{Related: &relatedWithAttributesModel{}, Name: "relatable"},
		"SingleRelatable": contractsorm.MorphOne{Related: &relatedWithAttributesModel{}, Name: "relatable"},
		"Overridable":     contractsorm.HasMany{Related: &relatedWithAttributesModel{}, ForeignKey: "relatable"},
	}
}

// --- ports of the corpus -----------------------------------------------------

func TestHasOneOrManyWithAttributes_HasManyAddsAttributes(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedWithAttributesModel{ID: 123}

	relatedModel, err := tx.HasMany[relatedWithAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"a key": "the value"}).
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.ParentID)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributes_HasOneAddsAttributes(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedWithAttributesModel{ID: 123}

	relatedModel, err := tx.HasOne[relatedWithAttributesModel](&parent, "OnlyChild").
		WithAttributes(map[string]any{"a key": "the value"}).
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.ParentID)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributes_MorphManyAddsAttributes(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedWithAttributesModel{ID: 123}

	relatedModel, err := tx.MorphMany[relatedWithAttributesModel](&parent, "Relatables").
		WithAttributes(map[string]any{"a key": "the value"}).
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.RelatableID)
	assert.Equal(t, "related_with_attributes_models", relatedModel.RelatableType)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributes_MorphOneAddsAttributes(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedWithAttributesModel{ID: 123}

	relatedModel, err := tx.MorphOne[relatedWithAttributesModel](&parent, "SingleRelatable").
		WithAttributes(map[string]any{"a key": "the value"}).
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.RelatableID)
	assert.Equal(t, "related_with_attributes_models", relatedModel.RelatableType)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributes_WithAttributesCanBeOverridden(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedWithAttributesModel{}

	relatedModel, err := tx.HasMany[relatedWithAttributesModel](&parent, "Overridable").
		WithAttributes(map[string]any{"a key": "a value"}).
		Make(map[string]any{"a key": "the value"})
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributes_QueryingDoesNotBreakWither(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedWithAttributesModel{ID: 123}

	relatedModel, err := tx.HasMany[relatedWithAttributesModel](&parent, "Children").
		Where("a key", "the value").
		WithAttributes(map[string]any{"a key": "the value"}).
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.ParentID)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributes_AttributesCanBeAppended(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedWithAttributesModel{}

	relatedModel, err := tx.HasMany[relatedWithAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"a": "A"}).
		WithAttributes(map[string]any{"b": "B"}).
		WithAttributes(map[string]any{"a": "AA"}).
		Make(map[string]any{"b": "BB", "c": "C"})
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, "AA", relatedModel.A)
	assert.Equal(t, "BB", relatedModel.B)
	assert.Equal(t, "C", relatedModel.C)
}

func TestHasOneOrManyWithAttributes_SingleAttributeApi(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedWithAttributesModel{}

	relatedModel, err := tx.HasMany[relatedWithAttributesModel](&parent, "Children").
		WithAttributes("attr", "Value").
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

func TestHasOneOrManyWithAttributes_WheresAreSet(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedWithAttributesModel{ID: 123}

	relationship := tx.HasMany[relatedWithAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"a key": "the value"})

	wheres := relationBaseWheres(t, relationship.Unwrap())

	assert.Contains(t, wheres, core.Where{
		Type:     core.WhereBasic,
		Column:   "related_with_attributes_models.a key",
		Operator: "=",
		Value:    "the value",
		Boolean:  core.BooleanAnd,
	})
	assert.Contains(t, wheres, core.Where{
		Type:     core.WhereBasic,
		Column:   "related_with_attributes_models.parent_id",
		Operator: "=",
		Value:    uint64(123),
		Boolean:  core.BooleanAnd,
	})
}

func TestHasOneOrManyWithAttributes_NullValueIsAccepted(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedWithAttributesModel{ID: 123}

	relationship := tx.HasMany[relatedWithAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"a key": nil})

	wheres := relationBaseWheres(t, relationship.Unwrap())

	relatedModel, err := relationship.Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Empty(t, relatedModel.AKey)
	assert.Contains(t, wheres, core.Where{
		Type:    core.WhereNullType,
		Column:  "related_with_attributes_models.a key",
		Boolean: core.BooleanAnd,
	})
}

func TestHasOneOrManyWithAttributes_OneKeepsAttributesFromHasMany(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedWithAttributesModel{ID: 123}

	relatedModel, err := tx.HasMany[relatedWithAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"a key": "the value"}).
		One().
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.ParentID)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributes_OneKeepsAttributesFromMorphMany(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedWithAttributesModel{ID: 123}

	relatedModel, err := tx.MorphMany[relatedWithAttributesModel](&parent, "Relatables").
		WithAttributes(map[string]any{"a key": "the value"}).
		One().
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.RelatableID)
	assert.Equal(t, "related_with_attributes_models", relatedModel.RelatableType)
	assert.Equal(t, "the value", relatedModel.AKey)
}

func TestHasOneOrManyWithAttributes_HasManyAddsCastedAttributes(t *testing.T) {
	tx := newRelationQuery(t)

	parent := relatedWithAttributesModel{ID: 123}

	relatedModel, err := tx.HasMany[relatedWithAttributesModel](&parent, "Children").
		WithAttributes(map[string]any{"is_admin": true}).
		Make()
	require.NoError(t, err)
	require.NotNil(t, relatedModel)

	assert.Equal(t, uint64(123), relatedModel.ParentID)
	assert.True(t, relatedModel.IsAdmin)
}
