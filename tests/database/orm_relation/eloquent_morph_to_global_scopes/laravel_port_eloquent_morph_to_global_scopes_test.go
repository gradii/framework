package eloquent_morph_to_global_scopes

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
)

// This file ports Laravel's tests/Integration/Database/EloquentMorphToGlobalScopesTest.php (12.x)
// onto the framework ORM: one Go test per Laravel test method, in corpus order, running against a
// real sqlite database.

const emtgsPostClass = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphToGlobalScopesTest\\Post"

// --- models ------------------------------------------------------------------

type emtgsComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (emtgsComment) TableName() string { return "comments" }

func (emtgsComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable"},
	}
}

type emtgsPost struct {
	databaseorm.SoftDeletes

	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
}

func (emtgsPost) TableName() string { return "posts" }

// withoutAllScopes invokes RemoveAllScopes when available (the ORM builder's withoutGlobalScopes()
// counterpart), falling back to removing SoftDeletingScope explicitly.
func withoutAllScopes(q contractsorm.EngineQuery) contractsorm.EngineQuery {
	if remover, ok := q.(interface {
		RemoveAllScopes() contractsorm.EngineQuery
	}); ok {
		return remover.RemoveAllScopes()
	}

	return q.RemoveScope(contractsorm.SoftDeletingScope)
}

// --- schema & seeding --------------------------------------------------------

func emtgsSetup(t *testing.T) *contractsorm.Tx {
	t.Helper()

	morphmap.Reset()
	morphmap.Register(map[string]any{
		emtgsPostClass: &emtgsPost{},
	})
	t.Cleanup(morphmap.Reset)

	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table posts (id integer primary key autoincrement, deleted_at datetime null)`,
		`create table comments (id integer primary key autoincrement, commentable_type varchar not null, commentable_id integer not null)`,
	)

	livePost := emtgsPost{}
	require.NoError(t, tx.Query[emtgsPost]().Create(&livePost))
	comment1 := emtgsComment{}
	require.NoError(t, tx.MorphTo[emtgsPost](&comment1, "Commentable").Associate(&livePost))

	deletedPost := emtgsPost{}
	require.NoError(t, tx.Query[emtgsPost]().Create(&deletedPost))
	_, err := tx.Query[emtgsPost]().Delete(&deletedPost)
	require.NoError(t, err)
	comment2 := emtgsComment{}
	require.NoError(t, tx.MorphTo[emtgsPost](&comment2, "Commentable").Associate(&deletedPost))

	return tx
}

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentMorphToGlobalScopes_WithGlobalScopes(t *testing.T) {
	tx := emtgsSetup(t)

	comments, err := tx.Query[emtgsComment]().
		With("Commentable").
		OrderBy("id").
		Get()
	require.NoError(t, err)

	require.Len(t, comments, 2)
	assert.NotNil(t, comments[0].Commentable)
	assert.Nil(t, comments[1].Commentable)
}

func TestEloquentMorphToGlobalScopes_WithoutGlobalScope(t *testing.T) {
	tx := emtgsSetup(t)

	comments, err := tx.Query[emtgsComment]().
		With("Commentable", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.RemoveScope(contractsorm.SoftDeletingScope)
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	require.Len(t, comments, 2)
	assert.NotNil(t, comments[0].Commentable)
	assert.NotNil(t, comments[1].Commentable)
}

func TestEloquentMorphToGlobalScopes_WithoutGlobalScopes(t *testing.T) {
	tx := emtgsSetup(t)

	comments, err := tx.Query[emtgsComment]().
		With("Commentable", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return withoutAllScopes(q)
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	require.Len(t, comments, 2)
	assert.NotNil(t, comments[0].Commentable)
	assert.NotNil(t, comments[1].Commentable)
}

func TestEloquentMorphToGlobalScopes_LazyLoading(t *testing.T) {
	tx := emtgsSetup(t)

	comment, err := tx.Query[emtgsComment]().Latest("id").First()
	require.NoError(t, err)
	require.NotNil(t, comment)
	require.Equal(t, uint64(2), comment.ID)

	post, err := contractsorm.FromQuery[emtgsPost](withoutAllScopes(tx.MorphTo[emtgsPost](comment, "Commentable").Unwrap())).First()
	require.NoError(t, err)
	require.NotNil(t, post)
	assert.NotZero(t, post.ID)
	assert.Equal(t, uint64(2), post.ID)
}
