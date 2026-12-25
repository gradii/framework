package eloquent_morph_one_is

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
)

// This file ports Laravel's tests/Integration/Database/EloquentMorphOneIsTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, in corpus order, named
// TestEloquentMorphOneIs_<method without the test prefix>, running against a real sqlite database.

// --- models ------------------------------------------------------------------

// emoAttachment ports Illuminate\Tests\Integration\Database\EloquentMorphOneIsTest\Attachment.
type emoAttachment struct {
	ID             uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	AttachableType *string `gorm:"column:attachable_type" db:"attachable_type"`
	AttachableID   *uint64 `gorm:"column:attachable_id" db:"attachable_id"`

	tableOverride      string `gorm:"-" db:"-"`
	connectionOverride string `gorm:"-" db:"-"`
}

func (a emoAttachment) TableName() string {
	if a.tableOverride != "" {
		return a.tableOverride
	}
	return "attachments"
}

func (a emoAttachment) Connection() string {
	return a.connectionOverride
}

func (a *emoAttachment) setTable(table string) {
	a.tableOverride = table
}

func (a *emoAttachment) setConnection(connection string) {
	a.connectionOverride = connection
}

// emoPost ports Illuminate\Tests\Integration\Database\EloquentMorphOneIsTest\Post.
type emoPost struct {
	databaseorm.Timestamps
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`

	Attachment *emoAttachment `gorm:"-" db:"-"`
}

func (emoPost) TableName() string { return "posts" }

func (emoPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Attachment": contractsorm.MorphOne{
			Related: &emoAttachment{},
			Name:    "attachable",
		},
	}
}

// --- schema & seeding --------------------------------------------------------

// emoSetup mirrors EloquentMorphOneIsTest::afterRefreshingDatabase().
func emoSetup(t *testing.T) *contractsorm.Tx {
	t.Helper()

	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table posts (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table attachments (id integer primary key autoincrement, attachable_type varchar null, attachable_id integer null)`,
	)

	post := emoPost{}
	require.NoError(t, tx.Query[emoPost]().Create(&post))

	attachment := emoAttachment{}
	require.NoError(t, tx.MorphOne[emoAttachment](&post, "Attachment").Create(&attachment))

	return tx
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentMorphOneIs_ChildIsNotNull(t *testing.T) {
	tx := emoSetup(t)

	parent, err := tx.Query[emoPost]().First()
	require.NoError(t, err)
	require.NotNil(t, parent)
	var child *emoAttachment

	assert.False(t, tx.MorphOne[emoAttachment](parent, "Attachment").Is(child))
	assert.True(t, tx.MorphOne[emoAttachment](parent, "Attachment").IsNot(child))
}

func TestEloquentMorphOneIs_ChildIsModel(t *testing.T) {
	tx := emoSetup(t)

	parent, err := tx.Query[emoPost]().First()
	require.NoError(t, err)
	require.NotNil(t, parent)
	child, err := tx.Query[emoAttachment]().First()
	require.NoError(t, err)
	require.NotNil(t, child)

	assert.True(t, tx.MorphOne[emoAttachment](parent, "Attachment").Is(child))
	assert.False(t, tx.MorphOne[emoAttachment](parent, "Attachment").IsNot(child))
}

func TestEloquentMorphOneIs_ChildIsNotAnotherModel(t *testing.T) {
	tx := emoSetup(t)

	parent, err := tx.Query[emoPost]().First()
	require.NoError(t, err)
	require.NotNil(t, parent)
	child := emoAttachment{ID: 2}

	assert.False(t, tx.MorphOne[emoAttachment](parent, "Attachment").Is(&child))
	assert.True(t, tx.MorphOne[emoAttachment](parent, "Attachment").IsNot(&child))
}

func TestEloquentMorphOneIs_NullChildIsNotModel(t *testing.T) {
	tx := emoSetup(t)

	parent, err := tx.Query[emoPost]().First()
	require.NoError(t, err)
	require.NotNil(t, parent)
	child, err := tx.Query[emoAttachment]().First()
	require.NoError(t, err)
	require.NotNil(t, child)
	child.AttachableType = nil
	child.AttachableID = nil

	assert.False(t, tx.MorphOne[emoAttachment](parent, "Attachment").Is(child))
	assert.True(t, tx.MorphOne[emoAttachment](parent, "Attachment").IsNot(child))
}

func TestEloquentMorphOneIs_ChildIsNotModelWithAnotherTable(t *testing.T) {
	tx := emoSetup(t)

	parent, err := tx.Query[emoPost]().First()
	require.NoError(t, err)
	require.NotNil(t, parent)
	child, err := tx.Query[emoAttachment]().First()
	require.NoError(t, err)
	require.NotNil(t, child)
	child.setTable("foo")

	assert.False(t, tx.MorphOne[emoAttachment](parent, "Attachment").Is(child))
	assert.True(t, tx.MorphOne[emoAttachment](parent, "Attachment").IsNot(child))
}

func TestEloquentMorphOneIs_ChildIsNotModelWithAnotherConnection(t *testing.T) {
	tx := emoSetup(t)

	parent, err := tx.Query[emoPost]().First()
	require.NoError(t, err)
	require.NotNil(t, parent)
	child, err := tx.Query[emoAttachment]().First()
	require.NoError(t, err)
	require.NotNil(t, child)
	child.setConnection("foo")

	assert.False(t, tx.MorphOne[emoAttachment](parent, "Attachment").Is(child))
	assert.True(t, tx.MorphOne[emoAttachment](parent, "Attachment").IsNot(child))
}
