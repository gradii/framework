package eloquent_morph_many

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/framework/support/carbon"
	"github.com/gradii/framework/support/str"
)

// This file ports Laravel's tests/Integration/Database/EloquentMorphManyTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, in corpus order, running against a real
// sqlite database.

const (
	emmPostClass    = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphManyTest\\Post"
	emmCommentClass = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphManyTest\\Comment"
)

// --- models ------------------------------------------------------------------

type emmPost struct {
	databaseorm.Timestamps

	ID            uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Title         string `gorm:"column:title" db:"title"`
	CommentsCount *int64 `gorm:"column:comments_count;->" db:"comments_count"`

	Comments      []*emmComment `gorm:"-" db:"-"`
	LatestComment *emmComment   `gorm:"-" db:"-"`
	OldestComment *emmComment   `gorm:"-" db:"-"`
}

func (emmPost) TableName() string { return "posts" }

func (emmPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Comments": contractsorm.MorphMany{
			Related: &emmComment{},
			Name:    "commentable",
		},
		"LatestComment": contractsorm.MorphOne{
			Related: &emmComment{},
			Name:    "commentable",
			OnQuery: contractsorm.Rel[emmComment](func(q contractsorm.Query[emmComment]) contractsorm.Query[emmComment] {
				return q.LatestOfMany()
			}),
		},
		"OldestComment": contractsorm.MorphOne{
			Related: &emmComment{},
			Name:    "commentable",
			OnQuery: contractsorm.Rel[emmComment](func(q contractsorm.Query[emmComment]) contractsorm.Query[emmComment] {
				return q.OldestOfMany()
			}),
		},
	}
}

type emmComment struct {
	databaseorm.Timestamps

	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name            string `gorm:"column:name" db:"name"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`

	Commentable any           `gorm:"-" db:"-"`
	Replies     []*emmComment `gorm:"-" db:"-"`
}

func (emmComment) TableName() string { return "comments" }

func (emmComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable"},
		"Replies": contractsorm.MorphMany{
			Related: &emmComment{},
			Name:    "commentable",
		},
	}
}

// --- schema ------------------------------------------------------------------

func emmSetup(t *testing.T) *contractsorm.Tx {
	t.Helper()

	morphmap.Reset()
	morphmap.Register(map[string]any{
		emmPostClass:    &emmPost{},
		emmCommentClass: &emmComment{},
	})
	t.Cleanup(morphmap.Reset)

	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table posts (id integer primary key autoincrement, title varchar not null, created_at datetime null, updated_at datetime null)`,
		`create table comments (id integer primary key autoincrement, name varchar not null, commentable_id integer not null, commentable_type varchar not null, created_at datetime null, updated_at datetime null)`,
	)

	return tx
}

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentMorphMany_UpdateModelWithDefaultWithCount(t *testing.T) {
	tx := emmSetup(t)

	post := emmPost{Title: str.Random(16)}
	require.NoError(t, tx.Query[emmPost]().Create(&post))

	// Post declares protected $withCount = ['comments'] in PHP, which attaches a MorphMany count
	// subselect (carrying a select-phase morph_type binding) to Post's default builder. Verify both
	// updating through a builder carrying WithCount("Comments") and re-reading with WithCount.
	_, err := tx.Query[emmPost]().Model(&post).
		WithCount("Comments").
		Where("id", post.ID).
		Update("title", "new name")
	require.NoError(t, err)
	assert.Equal(t, "new name", post.Title)

	reloaded, err := tx.Query[emmPost]().
		WithCount("Comments").
		Where("id", post.ID).
		First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, "new name", reloaded.Title)
	if assert.NotNil(t, reloaded.CommentsCount) {
		assert.Equal(t, int64(0), *reloaded.CommentsCount)
	}
}

func TestEloquentMorphMany_SelfReferencingExistenceQuery(t *testing.T) {
	tx := emmSetup(t)

	post := emmPost{Title: "foo"}
	require.NoError(t, tx.Query[emmPost]().Create(&post))

	comment := emmComment{Name: "foo"}
	require.NoError(t, tx.MorphTo[emmPost](&comment, "Commentable").Associate(&post))

	reply := emmComment{Name: "bar"}
	require.NoError(t, tx.MorphTo[emmComment](&reply, "Commentable").Associate(&comment))

	comments, err := tx.Query[emmComment]().
		Has("Replies").
		OrderBy("id").
		Get()
	require.NoError(t, err)

	ids := make([]uint64, len(comments))
	for i, c := range comments {
		ids[i] = c.ID
	}
	assert.Equal(t, []uint64{1}, ids)
}

func TestEloquentMorphMany_CanMorphOne(t *testing.T) {
	tx := emmSetup(t)
	t.Cleanup(carbon.ClearTestNow)

	post := emmPost{Title: "Your favorite book by C.S. Lewis"}
	require.NoError(t, tx.Query[emmPost]().Create(&post))

	carbon.SetTestNow(carbon.Parse("1990-02-02 12:00:00"))
	oldestComment := emmComment{Name: "The Allegory Of Love"}
	require.NoError(t, tx.MorphTo[emmPost](&oldestComment, "Commentable").Associate(&post))

	carbon.SetTestNow(carbon.Parse("2000-07-02 09:00:00"))
	middleComment := emmComment{Name: "The Screwtape Letters"}
	require.NoError(t, tx.MorphTo[emmPost](&middleComment, "Commentable").Associate(&post))

	carbon.SetTestNow(carbon.Parse("2022-01-01 00:00:00"))
	latestComment := emmComment{Name: "The Silver Chair"}
	require.NoError(t, tx.MorphTo[emmPost](&latestComment, "Commentable").Associate(&post))

	morphMany := tx.MorphMany[emmComment](&post, "Comments")
	_, ok := morphMany.Unwrap().(contractsorm.MorphManyRelation)
	require.True(t, ok, "MorphMany(&post, \"Comments\") must wrap MorphManyRelation")

	one := morphMany.One()
	_, isMorphOne := one.Unwrap().(contractsorm.MorphOneRelation)
	assert.True(t, isMorphOne, "MorphMany.One() must wrap MorphOneRelation (Laravel's MorphOne::class)")

	require.NoError(t, tx.Query[emmPost]().Load(&post, "LatestComment", "OldestComment"))
	if assert.NotNil(t, post.LatestComment) {
		assert.Equal(t, latestComment.ID, post.LatestComment.ID)
	}
	if assert.NotNil(t, post.OldestComment) {
		assert.Equal(t, oldestComment.ID, post.OldestComment.ID)
	}
}
