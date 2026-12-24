package eloquent_morph_to_touches

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/framework/support/carbon"
)

// This file ports Laravel's tests/Integration/Database/EloquentMorphToTouchesTest.php (12.x) onto
// the framework ORM: one Go test per Laravel test method, in corpus order, running against a real
// sqlite database.

const emttPostClass = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphToTouchesTest\\Post"

// --- models ------------------------------------------------------------------

type emttComment struct {
	ID              uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType *string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   *uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (emttComment) TableName() string { return "comments" }

func (emttComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name:     "commentable",
			OwnerKey: "id",
			Touches:  true,
		},
	}
}

type emttPost struct {
	databaseorm.Timestamps

	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
}

func (emttPost) TableName() string { return "posts" }

// --- schema & seeding --------------------------------------------------------

func emttSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	morphmap.Reset()
	morphmap.Register(map[string]any{
		emttPostClass: &emttPost{},
	})
	t.Cleanup(morphmap.Reset)

	carbon.SetTestNow(carbon.Parse("2024-01-01 00:00:00"))
	t.Cleanup(carbon.ClearTestNow)

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table posts (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table comments (id integer primary key autoincrement, commentable_type varchar null, commentable_id integer null)`,
	)

	post := emttPost{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&post))

	return query
}

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentMorphToTouches_NotNull(t *testing.T) {
	query := emttSetup(t)

	var post emttPost
	require.NoError(t, cloneRelationQuery(t, query).OrderBy("id").First(&post))

	carbon.SetTestNow(carbon.Parse("2024-01-01 01:00:00"))

	// Mirrors PHP's `$comment->commentable()->associate($post)`, which sets commentable_type,
	// commentable_id, and the loaded in-memory relation `$comment->setRelation('commentable', $post)`.
	morphType := emttPostClass
	morphID := post.ID
	comment := emttComment{
		CommentableType: &morphType,
		CommentableID:   &morphID,
		Commentable:     &post,
	}

	ctx := databasedb.EnableQueryLog(context.Background())
	logged := cloneRelationQuery(t, query).(contractsorm.QueryWithContext).WithContext(ctx)
	require.NoError(t, logged.Save(&comment))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 2, "saving Comment with non-null MorphTo and Touches: true must execute 2 queries (insert comment + touch post)")

	var reloadedPost emttPost
	require.NoError(t, cloneRelationQuery(t, query).Where("id", post.ID).First(&reloadedPost))
	if assert.NotNil(t, reloadedPost.UpdatedAt) {
		assert.Equal(t, "2024-01-01 01:00:00", reloadedPost.UpdatedAt.ToDateTimeString())
	}
}

func TestEloquentMorphToTouches_Null(t *testing.T) {
	query := emttSetup(t)

	ctx := databasedb.EnableQueryLog(context.Background())
	logged := cloneRelationQuery(t, query).(contractsorm.QueryWithContext).WithContext(ctx)

	comment := emttComment{}
	require.NoError(t, logged.Create(&comment))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 1, "creating Comment with null MorphTo and Touches: true must execute only 1 query without touching")
}
