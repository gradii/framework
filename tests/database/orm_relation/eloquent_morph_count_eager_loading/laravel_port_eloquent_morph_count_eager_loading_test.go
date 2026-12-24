package eloquent_morph_count_eager_loading

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	"github.com/gradii/framework/database/orm/morphmap"
)

// This file ports Laravel's tests/Integration/Database/EloquentMorphCountEagerLoadingTest.php
// (12.x) onto the framework ORM: one Go test per Laravel test method, in corpus order, running
// against a real sqlite database.

const (
	emcelPostClass  = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphCountEagerLoadingTest\\Post"
	emcelVideoClass = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphCountEagerLoadingTest\\Video"
)

// --- models ------------------------------------------------------------------

type emcelComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (emcelComment) TableName() string { return "comments" }

func (emcelComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name:           "commentable",
			MorphWithCount: map[string][]any{emcelPostClass: {"Likes"}},
		},
	}
}

// emcelPlainComment shares the comments table without declaring MorphWithCount on MorphTo, so
// Query.LoadMorphCount can be exercised with a single string relation spec per morph type without
// eager/lazy MorphTo pre-populating LikesCount.
type emcelPlainComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (emcelPlainComment) TableName() string { return "comments" }

func (emcelPlainComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable"},
	}
}

type emcelPost struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	LikesCount *int64 `gorm:"column:likes_count;->" db:"likes_count"`

	Likes []*emcelLike `gorm:"-" db:"-"`
}

func (emcelPost) TableName() string { return "posts" }

func (emcelPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Likes": contractsorm.HasMany{Related: &emcelLike{}, ForeignKey: "post_id", LocalKey: "id"},
	}
}

type emcelVideo struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ViewsCount *int64 `gorm:"column:views_count;->" db:"views_count"`

	Views []*emcelView `gorm:"-" db:"-"`
}

func (emcelVideo) TableName() string { return "videos" }

func (emcelVideo) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Views": contractsorm.HasMany{Related: &emcelView{}, ForeignKey: "video_id", LocalKey: "id"},
	}
}

type emcelLike struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	PostID uint64 `gorm:"column:post_id" db:"post_id"`

	Post *emcelPost `gorm:"-" db:"-"`
}

func (emcelLike) TableName() string { return "likes" }

func (emcelLike) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Post": contractsorm.BelongsTo{Related: &emcelPost{}, ForeignKey: "post_id", OwnerKey: "id"},
	}
}

type emcelView struct {
	ID      uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	VideoID uint64 `gorm:"column:video_id" db:"video_id"`

	Video *emcelVideo `gorm:"-" db:"-"`
}

func (emcelView) TableName() string { return "views" }

func (emcelView) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Video": contractsorm.BelongsTo{Related: &emcelVideo{}, ForeignKey: "video_id", OwnerKey: "id"},
	}
}

// --- schema & seeding --------------------------------------------------------

func emcelSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	morphmap.Reset()
	morphmap.Register(map[string]any{
		emcelPostClass:  &emcelPost{},
		emcelVideoClass: &emcelVideo{},
	})
	t.Cleanup(morphmap.Reset)

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table likes (id integer primary key autoincrement, post_id integer not null)`,
		`create table views (id integer primary key autoincrement, video_id integer not null)`,
		`create table posts (id integer primary key autoincrement)`,
		`create table videos (id integer primary key autoincrement)`,
		`create table comments (id integer primary key autoincrement, commentable_type varchar not null, commentable_id integer not null)`,
	)

	post := emcelPost{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&post))

	video := emcelVideo{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&video))

	like1 := emcelLike{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&like1, "Post").(contractsorm.BelongsToRelation).Associate(&post))
	like2 := emcelLike{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&like2, "Post").(contractsorm.BelongsToRelation).Associate(&post))

	view := emcelView{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&view, "Video").(contractsorm.BelongsToRelation).Associate(&video))

	comment1 := emcelComment{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&comment1, "Commentable").(contractsorm.MorphToRelation).Associate(&post))

	comment2 := emcelComment{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&comment2, "Commentable").(contractsorm.MorphToRelation).Associate(&video))

	return query
}

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentMorphCountEagerLoading_WithMorphCountLoading(t *testing.T) {
	query := emcelSetup(t)

	var comments []emcelComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emcelComment{}).
		With("Commentable").
		OrderBy("id").
		Get(&comments))

	require.Len(t, comments, 2)
	require.NotNil(t, comments[0].Commentable)
	post, ok := comments[0].Commentable.(*emcelPost)
	require.True(t, ok, "comments[0].Commentable must be *emcelPost")
	if assert.NotNil(t, post.LikesCount) {
		assert.Equal(t, int64(2), *post.LikesCount)
	}

	require.NotNil(t, comments[1].Commentable)
	video, ok := comments[1].Commentable.(*emcelVideo)
	require.True(t, ok, "comments[1].Commentable must be *emcelVideo")
	assert.Nil(t, video.ViewsCount, "unconfigured Video morph type must not carry views_count")
}

func TestEloquentMorphCountEagerLoading_WithMorphCountLoadingWithSingleRelation(t *testing.T) {
	query := emcelSetup(t)

	// 1. Eager With("Commentable") using MorphTo.MorphWithCount with a single relation entry.
	eagerCtx := databasedb.EnableQueryLog(context.Background())
	eagerLogged := cloneRelationQuery(t, query).(contractsorm.QueryWithContext).WithContext(eagerCtx)

	var comments []emcelComment
	require.NoError(t, eagerLogged.Model(&emcelComment{}).
		With("Commentable").
		OrderBy("id").
		Get(&comments))

	eagerLogs := databasedb.GetQueryLog(eagerCtx)
	require.Len(t, eagerLogs, 3, "eager MorphWithCount must execute 3 queries (comments, posts with likes_count, videos)")
	assert.Contains(t, eagerLogs[1].Query, `as "likes_count"`)
	assert.NotContains(t, eagerLogs[2].Query, `views_count`)

	require.Len(t, comments, 2)
	require.NotNil(t, comments[0].Commentable)
	post, ok := comments[0].Commentable.(*emcelPost)
	require.True(t, ok, "comments[0].Commentable must be *emcelPost")
	if assert.NotNil(t, post.LikesCount) {
		assert.Equal(t, int64(2), *post.LikesCount)
	}

	require.NotNil(t, comments[1].Commentable)
	video, ok := comments[1].Commentable.(*emcelVideo)
	require.True(t, ok, "comments[1].Commentable must be *emcelVideo")
	assert.Nil(t, video.ViewsCount, "unconfigured Video morph type must not carry views_count")

	// 2. Query.LoadMorphCount passing a single string relation name (not a slice) per morph type,
	// directly mirroring Laravel's `[Post::class => 'likes']` scalar syntax.
	var freshComments []emcelPlainComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emcelPlainComment{}).
		OrderBy("id").
		Get(&freshComments))
	require.Len(t, freshComments, 2)

	loadCtx := databasedb.EnableQueryLog(context.Background())
	loadLogged := cloneRelationQuery(t, query).(contractsorm.QueryWithContext).WithContext(loadCtx)
	require.NoError(t, loadLogged.LoadMorphCount(&freshComments, "Commentable", map[string]any{
		emcelPostClass: "Likes",
	}))

	loadLogs := databasedb.GetQueryLog(loadCtx)
	require.Len(t, loadLogs, 3, "LoadMorphCount on unloaded comments must execute 3 queries (posts, videos, posts likes_count)")
	assert.Contains(t, loadLogs[2].Query, `as "likes_count"`)

	require.NotNil(t, freshComments[0].Commentable)
	loadedPost, ok := freshComments[0].Commentable.(*emcelPost)
	require.True(t, ok, "freshComments[0].Commentable must be *emcelPost")
	if assert.NotNil(t, loadedPost.LikesCount) {
		assert.Equal(t, int64(2), *loadedPost.LikesCount)
	}

	require.NotNil(t, freshComments[1].Commentable)
	loadedVideo, ok := freshComments[1].Commentable.(*emcelVideo)
	require.True(t, ok, "freshComments[1].Commentable must be *emcelVideo")
	assert.Nil(t, loadedVideo.ViewsCount, "unconfigured Video morph type must not carry views_count")
}
