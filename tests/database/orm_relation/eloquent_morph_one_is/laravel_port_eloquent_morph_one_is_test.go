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
func emoSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table posts (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table attachments (id integer primary key autoincrement, attachable_type varchar null, attachable_id integer null)`,
	)

	post := emoPost{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&post))

	attachment := emoAttachment{}
	rel, ok := cloneRelationQuery(t, query).Related(&post, "Attachment").(contractsorm.MorphOneRelation)
	require.True(t, ok)
	require.NoError(t, rel.Create(&attachment))

	return query
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentMorphOneIs_ChildIsNotNull(t *testing.T) {
	query := emoSetup(t)

	var parent emoPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&emoPost{}).First(&parent))
	var child *emoAttachment

	assert.False(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").Is(child))
	assert.True(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").IsNot(child))
}

func TestEloquentMorphOneIs_ChildIsModel(t *testing.T) {
	query := emoSetup(t)

	var parent emoPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&emoPost{}).First(&parent))
	var child emoAttachment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emoAttachment{}).First(&child))

	assert.True(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").Is(&child))
	assert.False(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").IsNot(&child))
}

func TestEloquentMorphOneIs_ChildIsNotAnotherModel(t *testing.T) {
	query := emoSetup(t)

	var parent emoPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&emoPost{}).First(&parent))
	child := emoAttachment{ID: 2}

	assert.False(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").Is(&child))
	assert.True(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").IsNot(&child))
}

func TestEloquentMorphOneIs_NullChildIsNotModel(t *testing.T) {
	query := emoSetup(t)

	var parent emoPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&emoPost{}).First(&parent))
	var child emoAttachment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emoAttachment{}).First(&child))
	child.AttachableType = nil
	child.AttachableID = nil

	assert.False(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").Is(&child))
	assert.True(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").IsNot(&child))
}

func TestEloquentMorphOneIs_ChildIsNotModelWithAnotherTable(t *testing.T) {
	query := emoSetup(t)

	var parent emoPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&emoPost{}).First(&parent))
	var child emoAttachment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emoAttachment{}).First(&child))
	child.setTable("foo")

	assert.False(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").Is(&child))
	assert.True(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").IsNot(&child))
}

func TestEloquentMorphOneIs_ChildIsNotModelWithAnotherConnection(t *testing.T) {
	query := emoSetup(t)

	var parent emoPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&emoPost{}).First(&parent))
	var child emoAttachment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emoAttachment{}).First(&child))
	child.setConnection("foo")

	assert.False(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").Is(&child))
	assert.True(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").IsNot(&child))
}
