package eloquent_belongs_to

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/support/str"
)

// This file ports Laravel's tests/Integration/Database/EloquentBelongsToTest.php (12.x) onto the
// framework ORM: one Go test per applicable Laravel test method, in corpus order, named
// TestEloquentBelongsTo_<method without the test prefix>, running against a real sqlite database.
//
// # Mapping notes & omitted PHP-only tests
//
//   - testAssociateWithId and testAssociateWithIdUnsetsLoadedRelation are omitted: Go's
//     BelongsToRelation.Associate accepts a model struct pointer (or nil), not a bare scalar ID,
//     and plain Go structs carry typed fields rather than Eloquent's dynamic $relations cache bag
//     (relationLoaded('parent') has no Go counterpart).
//   - Eloquent's Model::setTable('foo') and Model::setConnection('foo') are modelled directly via
//     instance overrides consulted by TableName() and Connection() (contractsorm.ModelWithTableName
//     and contractsorm.ModelWithConnection), so Is / IsNot exercises the exact table and connection
//     identity comparisons ComparesRelatedModels::is performs.

// --- models ------------------------------------------------------------------

// ebtUser ports Illuminate\Tests\Integration\Database\EloquentBelongsToTest\User.
type ebtUser struct {
	ID         uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Slug       *string `gorm:"column:slug" db:"slug"`
	ParentID   *uint64 `gorm:"column:parent_id" db:"parent_id"`
	ParentSlug *string `gorm:"column:parent_slug" db:"parent_slug"`

	Parent       *ebtUser `gorm:"-" db:"-"`
	ParentBySlug *ebtUser `gorm:"-" db:"-"`

	tableOverride      string `gorm:"-" db:"-"`
	connectionOverride string `gorm:"-" db:"-"`
}

func (u ebtUser) TableName() string {
	if u.tableOverride != "" {
		return u.tableOverride
	}
	return "users"
}

func (u ebtUser) Connection() string {
	return u.connectionOverride
}

func (u *ebtUser) setTable(table string) {
	u.tableOverride = table
}

func (u *ebtUser) setConnection(connection string) {
	u.connectionOverride = connection
}

func (ebtUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Parent": contractsorm.BelongsTo{
			Related:    &ebtUser{},
			ForeignKey: "parent_id",
		},
		"ParentBySlug": contractsorm.BelongsTo{
			Related:    &ebtUser{},
			ForeignKey: "parent_slug",
			OwnerKey:   "slug",
		},
	}
}

// --- schema & seeding --------------------------------------------------------

// ebtSetup mirrors EloquentBelongsToTest::afterRefreshingDatabase().
func ebtSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement, slug varchar null, parent_id integer null, parent_slug varchar null)`,
	)

	slug := str.Random(16)
	user := ebtUser{Slug: &slug}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	child := ebtUser{ParentID: &user.ID, ParentSlug: user.Slug}
	require.NoError(t, cloneRelationQuery(t, query).Create(&child))

	return query
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentBelongsTo_HasSelf(t *testing.T) {
	query := ebtSetup(t)

	var users []ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).Has("Parent").Get(&users))

	assert.Len(t, users, 1)
}

func TestEloquentBelongsTo_HasSelfCustomOwnerKey(t *testing.T) {
	query := ebtSetup(t)

	var users []ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).Has("ParentBySlug").Get(&users))

	assert.Len(t, users, 1)
}

func TestEloquentBelongsTo_AssociateWithModel(t *testing.T) {
	query := ebtSetup(t)

	var parent ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).DoesntHave("Parent").First(&parent))
	var child ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).Has("Parent").First(&child))

	rel, ok := cloneRelationQuery(t, query).Related(&parent, "Parent").(contractsorm.BelongsToRelation)
	require.True(t, ok)
	require.NoError(t, rel.Associate(&child))

	require.NotNil(t, parent.ParentID)
	assert.Equal(t, child.ID, *parent.ParentID)

	require.NoError(t, cloneRelationQuery(t, query).Load(&parent, "Parent"))
	require.NotNil(t, parent.Parent)
	assert.Equal(t, child.ID, parent.Parent.ID)
}

func TestEloquentBelongsTo_ParentIsNotNull(t *testing.T) {
	query := ebtSetup(t)

	var child ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).Has("Parent").First(&child))
	var parent *ebtUser

	assert.False(t, cloneRelationQuery(t, query).Related(&child, "Parent").Is(parent))
	assert.True(t, cloneRelationQuery(t, query).Related(&child, "Parent").IsNot(parent))
}

func TestEloquentBelongsTo_ParentIsModel(t *testing.T) {
	query := ebtSetup(t)

	var child ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).Has("Parent").First(&child))
	var parent ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).DoesntHave("Parent").First(&parent))

	assert.True(t, cloneRelationQuery(t, query).Related(&child, "Parent").Is(&parent))
	assert.False(t, cloneRelationQuery(t, query).Related(&child, "Parent").IsNot(&parent))
}

func TestEloquentBelongsTo_ParentIsNotAnotherModel(t *testing.T) {
	query := ebtSetup(t)

	var child ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).Has("Parent").First(&child))
	parent := ebtUser{ID: 3}

	assert.False(t, cloneRelationQuery(t, query).Related(&child, "Parent").Is(&parent))
	assert.True(t, cloneRelationQuery(t, query).Related(&child, "Parent").IsNot(&parent))
}

func TestEloquentBelongsTo_NullParentIsNotModel(t *testing.T) {
	query := ebtSetup(t)

	var child ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).Has("Parent").First(&child))
	rel, ok := cloneRelationQuery(t, query).Related(&child, "Parent").(contractsorm.BelongsToRelation)
	require.True(t, ok)
	require.NoError(t, rel.Dissociate())

	var parent ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).DoesntHave("Parent").First(&parent))

	assert.False(t, cloneRelationQuery(t, query).Related(&child, "Parent").Is(&parent))
	assert.True(t, cloneRelationQuery(t, query).Related(&child, "Parent").IsNot(&parent))
}

func TestEloquentBelongsTo_ParentIsNotModelWithAnotherTable(t *testing.T) {
	query := ebtSetup(t)

	var child ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).Has("Parent").First(&child))
	var parent ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).DoesntHave("Parent").First(&parent))
	parent.setTable("foo")

	assert.False(t, cloneRelationQuery(t, query).Related(&child, "Parent").Is(&parent))
	assert.True(t, cloneRelationQuery(t, query).Related(&child, "Parent").IsNot(&parent))
}

func TestEloquentBelongsTo_ParentIsNotModelWithAnotherConnection(t *testing.T) {
	query := ebtSetup(t)

	var child ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).Has("Parent").First(&child))
	var parent ebtUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ebtUser{}).DoesntHave("Parent").First(&parent))
	parent.setConnection("foo")

	assert.False(t, cloneRelationQuery(t, query).Related(&child, "Parent").Is(&parent))
	assert.True(t, cloneRelationQuery(t, query).Related(&child, "Parent").IsNot(&parent))
}
