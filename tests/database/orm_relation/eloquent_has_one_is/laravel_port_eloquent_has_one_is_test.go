package eloquent_has_one_is

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
)

// This file ports Laravel's tests/Integration/Database/EloquentHasOneIsTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, in corpus order, named
// TestEloquentHasOneIs_<method without the test prefix>, running against a real sqlite database.

// --- models ------------------------------------------------------------------

// ehoAttachment ports Illuminate\Tests\Integration\Database\EloquentHasOneIsTest\Attachment.
type ehoAttachment struct {
	ID     uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	PostID *uint64 `gorm:"column:post_id" db:"post_id"`

	tableOverride      string `gorm:"-" db:"-"`
	connectionOverride string `gorm:"-" db:"-"`
}

func (a ehoAttachment) TableName() string {
	if a.tableOverride != "" {
		return a.tableOverride
	}
	return "attachments"
}

func (a ehoAttachment) Connection() string {
	return a.connectionOverride
}

func (a *ehoAttachment) setTable(table string) {
	a.tableOverride = table
}

func (a *ehoAttachment) setConnection(connection string) {
	a.connectionOverride = connection
}

// ehoPost ports Illuminate\Tests\Integration\Database\EloquentHasOneIsTest\Post.
type ehoPost struct {
	databaseorm.Timestamps
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`

	Attachment *ehoAttachment `gorm:"-" db:"-"`
}

func (ehoPost) TableName() string { return "posts" }

func (ehoPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Attachment": contractsorm.HasOne{
			Related:    &ehoAttachment{},
			ForeignKey: "post_id",
		},
	}
}

// --- schema & seeding --------------------------------------------------------

// ehoSetup mirrors EloquentHasOneIsTest::afterRefreshingDatabase().
func ehoSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table posts (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table attachments (id integer primary key autoincrement, post_id integer null)`,
	)

	post := ehoPost{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&post))

	attachment := ehoAttachment{}
	rel, ok := cloneRelationQuery(t, query).Related(&post, "Attachment").(contractsorm.HasOneRelation)
	require.True(t, ok)
	require.NoError(t, rel.Create(&attachment))

	return query
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentHasOneIs_ChildIsNotNull(t *testing.T) {
	query := ehoSetup(t)

	var parent ehoPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&ehoPost{}).First(&parent))
	var child *ehoAttachment

	assert.False(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").Is(child))
	assert.True(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").IsNot(child))
}

func TestEloquentHasOneIs_ChildIsModel(t *testing.T) {
	query := ehoSetup(t)

	var parent ehoPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&ehoPost{}).First(&parent))
	var child ehoAttachment
	require.NoError(t, cloneRelationQuery(t, query).Model(&ehoAttachment{}).First(&child))

	assert.True(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").Is(&child))
	assert.False(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").IsNot(&child))
}

func TestEloquentHasOneIs_ChildIsNotAnotherModel(t *testing.T) {
	query := ehoSetup(t)

	var parent ehoPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&ehoPost{}).First(&parent))
	child := ehoAttachment{ID: 2}

	assert.False(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").Is(&child))
	assert.True(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").IsNot(&child))
}

func TestEloquentHasOneIs_NullChildIsNotModel(t *testing.T) {
	query := ehoSetup(t)

	var parent ehoPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&ehoPost{}).First(&parent))
	var child ehoAttachment
	require.NoError(t, cloneRelationQuery(t, query).Model(&ehoAttachment{}).First(&child))
	child.PostID = nil

	assert.False(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").Is(&child))
	assert.True(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").IsNot(&child))
}

func TestEloquentHasOneIs_ChildIsNotModelWithAnotherTable(t *testing.T) {
	query := ehoSetup(t)

	var parent ehoPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&ehoPost{}).First(&parent))
	var child ehoAttachment
	require.NoError(t, cloneRelationQuery(t, query).Model(&ehoAttachment{}).First(&child))
	child.setTable("foo")

	assert.False(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").Is(&child))
	assert.True(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").IsNot(&child))
}

func TestEloquentHasOneIs_ChildIsNotModelWithAnotherConnection(t *testing.T) {
	query := ehoSetup(t)

	var parent ehoPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&ehoPost{}).First(&parent))
	var child ehoAttachment
	require.NoError(t, cloneRelationQuery(t, query).Model(&ehoAttachment{}).First(&child))
	child.setConnection("foo")

	assert.False(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").Is(&child))
	assert.True(t, cloneRelationQuery(t, query).Related(&parent, "Attachment").IsNot(&child))
}
