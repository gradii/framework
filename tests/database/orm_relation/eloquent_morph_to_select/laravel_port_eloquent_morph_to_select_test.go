package eloquent_morph_to_select

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasegorm "github.com/gradii/framework/database/gorm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
)

// This file ports Laravel's tests/Integration/Database/EloquentMorphToSelectTest.php (12.x) onto
// the framework ORM: one Go test per Laravel test method, in corpus order, running against a real
// sqlite database.

const emtsPostClass = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphToSelectTest\\Post"

// --- models ------------------------------------------------------------------

type emtsComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (emtsComment) TableName() string { return "comments" }

func (emtsComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable"},
	}
}

type emtsPost struct {
	databaseorm.Timestamps

	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
}

func (emtsPost) TableName() string { return "posts" }

// --- schema & seeding --------------------------------------------------------

func emtsSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	morphmap.Reset()
	morphmap.Register(map[string]any{
		emtsPostClass: &emtsPost{},
	})
	t.Cleanup(morphmap.Reset)

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table posts (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table comments (id integer primary key autoincrement, commentable_type varchar not null, commentable_id integer not null)`,
	)

	post := emtsPost{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&post))
	require.NotNil(t, post.CreatedAt)
	require.NotNil(t, post.UpdatedAt)

	comment := emtsComment{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&comment, "Commentable").(contractsorm.MorphToRelation).Associate(&post))

	return query
}

func emtsAssertOnlyID1Selected(t *testing.T, target any) {
	t.Helper()

	require.NotNil(t, target)
	post, ok := target.(*emtsPost)
	require.True(t, ok, "Commentable must resolve to *emtsPost")
	assert.Equal(t, uint64(1), post.ID)
	assert.Nil(t, post.CreatedAt, "created_at must not be hydrated when only id is selected")
	assert.Nil(t, post.UpdatedAt, "updated_at must not be hydrated when only id is selected")
}

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentMorphToSelect_Select(t *testing.T) {
	query := emtsSetup(t)

	var comments []emtsComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtsComment{}).
		With("Commentable:id").
		OrderBy("id").
		Get(&comments))

	require.Len(t, comments, 1)
	emtsAssertOnlyID1Selected(t, comments[0].Commentable)
}

func TestEloquentMorphToSelect_SelectRaw(t *testing.T) {
	query := emtsSetup(t)

	var comments []emtsComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtsComment{}).
		With("Commentable", func(q contractsorm.Query) contractsorm.Query {
			return q.SelectRaw("id")
		}).
		OrderBy("id").
		Get(&comments))

	require.Len(t, comments, 1)
	emtsAssertOnlyID1Selected(t, comments[0].Commentable)
}

func TestEloquentMorphToSelect_SelectSub(t *testing.T) {
	query := emtsSetup(t)

	var comments []emtsComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtsComment{}).
		With("Commentable", func(q contractsorm.Query) contractsorm.Query {
			return q.SelectSub(func(sub contractsorm.Query) contractsorm.Query {
				return sub.Select("id")
			}, "id")
		}).
		OrderBy("id").
		Get(&comments))

	require.Len(t, comments, 1)
	emtsAssertOnlyID1Selected(t, comments[0].Commentable)
}

func TestEloquentMorphToSelect_AddSelect(t *testing.T) {
	query := emtsSetup(t)

	var comments []emtsComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emtsComment{}).
		With("Commentable", func(q contractsorm.Query) contractsorm.Query {
			ob, ok := q.(*databasegorm.OrmBuilder)
			require.True(t, ok)
			ob.GetQuery().AddSelect("id")
			return ob
		}).
		OrderBy("id").
		Get(&comments))

	require.Len(t, comments, 1)
	emtsAssertOnlyID1Selected(t, comments[0].Commentable)
}

func TestEloquentMorphToSelect_LazyLoading(t *testing.T) {
	query := emtsSetup(t)

	var comment emtsComment
	require.NoError(t, cloneRelationQuery(t, query).OrderBy("id").First(&comment))

	var post emtsPost
	require.NoError(t, cloneRelationQuery(t, query).Related(&comment, "Commentable").Select("id").First(&post))
	emtsAssertOnlyID1Selected(t, &post)
}
