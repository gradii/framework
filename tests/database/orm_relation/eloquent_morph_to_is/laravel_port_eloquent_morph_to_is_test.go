package eloquent_morph_to_is

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
)

// This file ports Laravel's tests/Integration/Database/EloquentMorphToIsTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, in corpus order, named
// TestEloquentMorphToIs_<method without the test prefix>, running against a real sqlite database.

const eloquentMorphToIsPostMorphClass = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphToIsTest\\Post"

// --- models ------------------------------------------------------------------

// emtComment ports Illuminate\Tests\Integration\Database\EloquentMorphToIsTest\Comment.
type emtComment struct {
	ID              uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType *string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   *uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (emtComment) TableName() string { return "comments" }

func (emtComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable"},
	}
}

// emtPost ports Illuminate\Tests\Integration\Database\EloquentMorphToIsTest\Post.
type emtPost struct {
	databaseorm.Timestamps
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`

	tableOverride      string `gorm:"-" db:"-"`
	connectionOverride string `gorm:"-" db:"-"`
}

func (p emtPost) TableName() string {
	if p.tableOverride != "" {
		return p.tableOverride
	}
	return "posts"
}

func (p emtPost) Connection() string {
	return p.connectionOverride
}

func (emtPost) MorphClass() string { return eloquentMorphToIsPostMorphClass }

func (p *emtPost) setTable(table string) {
	p.tableOverride = table
}

func (p *emtPost) setConnection(connection string) {
	p.connectionOverride = connection
}

// --- schema & seeding --------------------------------------------------------

// emtSetup mirrors EloquentMorphToIsTest::afterRefreshingDatabase().
func emtSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	morphmap.Reset()
	morphmap.Register(map[string]any{
		eloquentMorphToIsPostMorphClass: &emtPost{},
	})
	t.Cleanup(morphmap.Reset)

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table posts (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table comments (id integer primary key autoincrement, commentable_type varchar null, commentable_id integer null)`,
	)

	post := emtPost{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&post))

	comment := emtComment{}
	rel, ok := cloneRelationQuery(t, query).Related(&comment, "Commentable").(contractsorm.MorphToRelation)
	require.True(t, ok)
	require.NoError(t, rel.Associate(&post))

	return query
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentMorphToIs_ParentIsNotNull(t *testing.T) {
	query := emtSetup(t)

	var child emtComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtComment{}).First(&child))
	var parent *emtPost

	assert.False(t, cloneRelationQuery(t, query).Related(&child, "Commentable").Is(parent))
	assert.True(t, cloneRelationQuery(t, query).Related(&child, "Commentable").IsNot(parent))
}

func TestEloquentMorphToIs_ParentIsModel(t *testing.T) {
	query := emtSetup(t)

	var child emtComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtComment{}).First(&child))
	var parent emtPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtPost{}).First(&parent))

	assert.True(t, cloneRelationQuery(t, query).Related(&child, "Commentable").Is(&parent))
	assert.False(t, cloneRelationQuery(t, query).Related(&child, "Commentable").IsNot(&parent))
}

func TestEloquentMorphToIs_ParentIsNotAnotherModel(t *testing.T) {
	query := emtSetup(t)

	var child emtComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtComment{}).First(&child))
	parent := emtPost{ID: 2}

	assert.False(t, cloneRelationQuery(t, query).Related(&child, "Commentable").Is(&parent))
	assert.True(t, cloneRelationQuery(t, query).Related(&child, "Commentable").IsNot(&parent))
}

func TestEloquentMorphToIs_NullParentIsNotModel(t *testing.T) {
	query := emtSetup(t)

	var child emtComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtComment{}).First(&child))
	rel, ok := cloneRelationQuery(t, query).Related(&child, "Commentable").(contractsorm.MorphToRelation)
	require.True(t, ok)
	require.NoError(t, rel.Dissociate())

	var parent emtPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtPost{}).First(&parent))

	assert.False(t, cloneRelationQuery(t, query).Related(&child, "Commentable").Is(&parent))
	assert.True(t, cloneRelationQuery(t, query).Related(&child, "Commentable").IsNot(&parent))
}

func TestEloquentMorphToIs_ParentIsNotModelWithAnotherTable(t *testing.T) {
	query := emtSetup(t)

	var child emtComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtComment{}).First(&child))
	var parent emtPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtPost{}).First(&parent))
	parent.setTable("foo")

	assert.False(t, cloneRelationQuery(t, query).Related(&child, "Commentable").Is(&parent))
	assert.True(t, cloneRelationQuery(t, query).Related(&child, "Commentable").IsNot(&parent))
}

func TestEloquentMorphToIs_ParentIsNotModelWithAnotherConnection(t *testing.T) {
	query := emtSetup(t)

	var child emtComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtComment{}).First(&child))
	var parent emtPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtPost{}).First(&parent))
	parent.setConnection("foo")

	assert.False(t, cloneRelationQuery(t, query).Related(&child, "Commentable").Is(&parent))
	assert.True(t, cloneRelationQuery(t, query).Related(&child, "Commentable").IsNot(&parent))
}
