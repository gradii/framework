package inverse_relation_has_one

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/support/carbon"
)

// --- models ------------------------------------------------------------------

type inverseHasOneParent struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`

	Child *inverseHasOneChild `gorm:"-"`
}

func (inverseHasOneParent) TableName() string { return "test_parent" }

func (inverseHasOneParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Child": contractsorm.HasOne{Related: &inverseHasOneChild{}, ForeignKey: "parent_id", Inverse: "Parent"},
	}
}

type inverseHasOneChild struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	ParentID  uint             `gorm:"column:parent_id"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`

	Parent *inverseHasOneParent `gorm:"-"`
}

func (inverseHasOneChild) TableName() string { return "test_child" }

func (inverseHasOneChild) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Parent": contractsorm.BelongsTo{Related: &inverseHasOneParent{}, ForeignKey: "parent_id"},
	}
}

// --- schema and seeding ------------------------------------------------------

func inverseHasOneSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table test_parent (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table test_child (id integer primary key autoincrement, parent_id integer not null unique, created_at datetime null, updated_at datetime null)`,
	)
}

func inverseHasOneSeedParent(t *testing.T, tx *contractsorm.Tx) inverseHasOneParent {
	t.Helper()

	parent := inverseHasOneParent{}
	require.NoError(t, tx.Query[inverseHasOneParent]().Create(&parent))

	return parent
}

func inverseHasOneSeedChild(t *testing.T, tx *contractsorm.Tx, parent *inverseHasOneParent) inverseHasOneChild {
	t.Helper()

	child := inverseHasOneChild{}
	require.NoError(t, tx.HasOne[inverseHasOneChild](parent, "Child").Create(&child))

	return child
}

func inverseHasOneReloadChild(t *testing.T, tx *contractsorm.Tx, id uint) inverseHasOneChild {
	t.Helper()

	reloaded, err := tx.Query[inverseHasOneChild]().Where("id", id).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)

	return *reloaded
}

func inverseHasOneAssertChaperoned(t *testing.T, child *inverseHasOneChild, parent *inverseHasOneParent) {
	t.Helper()

	assert.Equal(t, parent.ID, child.ParentID)
	require.NotNil(t, child.Parent, "the inverse declaration must link the child back to the parent")
	assert.Same(t, parent, child.Parent)
}

// --- ports of the corpus -----------------------------------------------------

func TestInverseRelationHasOne_HasOneInverseRelationIsProperlySetToParentWhenLazyLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasOneSchema(t, tx)

	for i := 0; i < 5; i++ {
		parent := inverseHasOneSeedParent(t, tx)
		_ = inverseHasOneSeedChild(t, tx, &parent)
	}

	parents, err := tx.Query[inverseHasOneParent]().Get()
	require.NoError(t, err)
	require.Len(t, parents, 5)

	for i := range parents {
		parent := &parents[i]

		require.Nil(t, parent.Child)

		require.NoError(t, tx.Query[inverseHasOneParent]().Load(parent, "Child"))
		require.NotNil(t, parent.Child)

		inverseHasOneAssertChaperoned(t, parent.Child, parent)
	}
}

func TestInverseRelationHasOne_HasOneInverseRelationIsProperlySetToParentWhenEagerLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasOneSchema(t, tx)

	for i := 0; i < 5; i++ {
		parent := inverseHasOneSeedParent(t, tx)
		_ = inverseHasOneSeedChild(t, tx, &parent)
	}

	parents, err := tx.Query[inverseHasOneParent]().With("Child").Get()
	require.NoError(t, err)
	require.Len(t, parents, 5)

	for i := range parents {
		parent := &parents[i]
		require.NotNil(t, parent.Child, "with(\"Child\") must attach every parent's child")

		inverseHasOneAssertChaperoned(t, parent.Child, parent)
	}
}

func TestInverseRelationHasOne_HasOneInverseRelationIsProperlySetToParentWhenMaking(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasOneSchema(t, tx)

	parent := inverseHasOneSeedParent(t, tx)

	child, err := tx.HasOne[inverseHasOneChild](&parent, "Child").Make(map[string]any{})
	require.NoError(t, err)
	require.NotNil(t, child)

	assert.Zero(t, child.ID, "make() persists nothing")
	assert.Equal(t, parent.ID, child.ParentID)
	require.NotNil(t, child.Parent, "make() must link the child back to the parent")
	assert.Same(t, &parent, child.Parent)
}

func TestInverseRelationHasOne_HasOneInverseRelationIsProperlySetToParentWhenCreating(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasOneSchema(t, tx)

	parent := inverseHasOneSeedParent(t, tx)

	child := inverseHasOneChild{}
	require.NoError(t, tx.HasOne[inverseHasOneChild](&parent, "Child").Create(&child))
	assert.Equal(t, parent.ID, child.ParentID)

	persisted := inverseHasOneReloadChild(t, tx, child.ID)
	assert.Equal(t, parent.ID, persisted.ParentID)

	inverseHasOneAssertChaperoned(t, &child, &parent)
}

func TestInverseRelationHasOne_HasOneInverseRelationIsProperlySetToParentWhenCreatingQuietly(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasOneSchema(t, tx)

	parent := inverseHasOneSeedParent(t, tx)

	child := inverseHasOneChild{}
	require.NoError(t, tx.HasOne[inverseHasOneChild](&parent, "Child").CreateQuietly(&child))
	assert.Equal(t, parent.ID, child.ParentID)

	persisted := inverseHasOneReloadChild(t, tx, child.ID)
	assert.Equal(t, parent.ID, persisted.ParentID)

	inverseHasOneAssertChaperoned(t, &child, &parent)
}

func TestInverseRelationHasOne_HasOneInverseRelationIsProperlySetToParentWhenForceCreating(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasOneSchema(t, tx)

	parent := inverseHasOneSeedParent(t, tx)

	child := inverseHasOneChild{}
	require.NoError(t, tx.HasOne[inverseHasOneChild](&parent, "Child").ForceCreate(&child))
	assert.Equal(t, parent.ID, child.ParentID)

	persisted := inverseHasOneReloadChild(t, tx, child.ID)
	assert.Equal(t, parent.ID, persisted.ParentID)

	inverseHasOneAssertChaperoned(t, &child, &parent)
}

func TestInverseRelationHasOne_HasOneInverseRelationIsProperlySetToParentWhenSaving(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasOneSchema(t, tx)

	parent := inverseHasOneSeedParent(t, tx)

	child := inverseHasOneChild{}
	require.Nil(t, child.Parent)

	require.NoError(t, tx.HasOne[inverseHasOneChild](&parent, "Child").Save(&child))
	assert.Equal(t, parent.ID, child.ParentID)

	persisted := inverseHasOneReloadChild(t, tx, child.ID)
	assert.Equal(t, parent.ID, persisted.ParentID)

	inverseHasOneAssertChaperoned(t, &child, &parent)
}

func TestInverseRelationHasOne_HasOneInverseRelationIsProperlySetToParentWhenSavingQuietly(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasOneSchema(t, tx)

	parent := inverseHasOneSeedParent(t, tx)

	child := inverseHasOneChild{}
	require.Nil(t, child.Parent)

	require.NoError(t, tx.HasOne[inverseHasOneChild](&parent, "Child").SaveQuietly(&child))
	assert.Equal(t, parent.ID, child.ParentID)

	persisted := inverseHasOneReloadChild(t, tx, child.ID)
	assert.Equal(t, parent.ID, persisted.ParentID)

	inverseHasOneAssertChaperoned(t, &child, &parent)
}

func TestInverseRelationHasOne_HasOneInverseRelationIsProperlySetToParentWhenUpdating(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasOneSchema(t, tx)

	parent := inverseHasOneSeedParent(t, tx)

	otherParent := inverseHasOneSeedParent(t, tx)
	child := inverseHasOneSeedChild(t, tx, &otherParent)

	require.NoError(t, tx.Query[inverseHasOneChild]().Load(&child, "Parent"))
	require.NotNil(t, child.Parent)
	assert.NotEqual(t, parent.ID, child.Parent.ID)

	require.NoError(t, tx.HasOne[inverseHasOneChild](&parent, "Child").Save(&child))
	assert.Equal(t, parent.ID, child.ParentID)

	persisted := inverseHasOneReloadChild(t, tx, child.ID)
	assert.Equal(t, parent.ID, persisted.ParentID)

	inverseHasOneAssertChaperoned(t, &child, &parent)
}
