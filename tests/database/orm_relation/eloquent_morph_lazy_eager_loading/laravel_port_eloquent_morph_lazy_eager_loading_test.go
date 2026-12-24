package eloquent_morph_lazy_eager_loading

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	"github.com/gradii/framework/database/orm/morphmap"
)

// This file ports three upstream Laravel 12.x integration suites onto Query.LoadMorph,
// Query.LoadMorphCount, and Query.Load against a real sqlite database:
//   1. tests/Integration/Database/EloquentMorphLazyEagerLoadingTest.php (1 test)
//   2. tests/Integration/Database/EloquentMorphCountLazyEagerLoadingTest.php (1 test)
//   3. tests/Integration/Database/EloquentMorphToLazyEagerLoadingTest.php (1 test)

// =============================================================================
// 1. EloquentMorphLazyEagerLoadingTest.php
// =============================================================================

const mlelPostClass = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphLazyEagerLoadingTest\\Post"

type mlelUser struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
}

func (mlelUser) TableName() string { return "users" }

// mlelPost ports Post (`protected $primaryKey = 'post_id'`).
type mlelPost struct {
	PostID uint64 `gorm:"column:post_id;primaryKey;autoIncrement" db:"post_id"`
	UserID uint64 `gorm:"column:user_id" db:"user_id"`

	User *mlelUser `gorm:"-" db:"-"`
}

func (mlelPost) TableName() string { return "posts" }

func (mlelPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"User": contractsorm.BelongsTo{Related: &mlelUser{}, ForeignKey: "user_id", OwnerKey: "id"},
	}
}

type mlelComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (mlelComment) TableName() string { return "comments" }

func (mlelComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable"},
	}
}

func TestEloquentMorphLazyEagerLoading_LazyEagerLoading(t *testing.T) {
	morphmap.Reset()
	morphmap.Register(map[string]any{
		mlelPostClass: &mlelPost{},
	})
	t.Cleanup(morphmap.Reset)

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement)`,
		`create table posts (post_id integer primary key autoincrement, user_id integer not null)`,
		`create table comments (id integer primary key autoincrement, commentable_type varchar not null, commentable_id integer not null)`,
	)

	user := mlelUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	post := mlelPost{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&post, "User").(contractsorm.BelongsToRelation).Associate(&user))

	seededComment := mlelComment{CommentableType: mlelPostClass, CommentableID: post.PostID}
	require.NoError(t, cloneRelationQuery(t, query).Create(&seededComment))

	var comment mlelComment
	require.NoError(t, cloneRelationQuery(t, query).OrderBy("id").First(&comment))

	require.NoError(t, cloneRelationQuery(t, query).LoadMorph(&comment, "Commentable", map[string]any{
		mlelPostClass: []string{"User"},
	}))

	require.NotNil(t, comment.Commentable, "LoadMorph must lazy-load Commentable when not yet loaded")
	loadedPost, ok := comment.Commentable.(*mlelPost)
	require.True(t, ok, "comment.Commentable must be *mlelPost")
	assert.NotNil(t, loadedPost.User, "Post.User must be loaded by LoadMorph")
}

// =============================================================================
// 2. EloquentMorphCountLazyEagerLoadingTest.php
// =============================================================================

const mclelPostClass = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphCountLazyEagerLoadingTest\\Post"

type mclelLike struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	PostID uint64 `gorm:"column:post_id" db:"post_id"`

	Post *mclelPost `gorm:"-" db:"-"`
}

func (mclelLike) TableName() string { return "likes" }

func (mclelLike) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Post": contractsorm.BelongsTo{Related: &mclelPost{}, ForeignKey: "post_id", OwnerKey: "id"},
	}
}

type mclelPost struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	LikesCount *int64 `gorm:"column:likes_count;->" db:"likes_count"`

	Likes []*mclelLike `gorm:"-" db:"-"`
}

func (mclelPost) TableName() string { return "posts" }

func (mclelPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Likes": contractsorm.HasMany{Related: &mclelLike{}, ForeignKey: "post_id", LocalKey: "id"},
	}
}

type mclelComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (mclelComment) TableName() string { return "comments" }

func (mclelComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable"},
	}
}

func TestEloquentMorphCountLazyEagerLoading_LazyEagerLoading(t *testing.T) {
	morphmap.Reset()
	morphmap.Register(map[string]any{
		mclelPostClass: &mclelPost{},
	})
	t.Cleanup(morphmap.Reset)

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table likes (id integer primary key autoincrement, post_id integer not null)`,
		`create table posts (id integer primary key autoincrement)`,
		`create table comments (id integer primary key autoincrement, commentable_type varchar not null, commentable_id integer not null)`,
	)

	post := mclelPost{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&post))

	like1 := mclelLike{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&like1, "Post").(contractsorm.BelongsToRelation).Associate(&post))
	like2 := mclelLike{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&like2, "Post").(contractsorm.BelongsToRelation).Associate(&post))

	seededComment := mclelComment{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&seededComment, "Commentable").(contractsorm.MorphToRelation).Associate(&post))

	var comment mclelComment
	require.NoError(t, cloneRelationQuery(t, query).OrderBy("id").First(&comment))

	require.NoError(t, cloneRelationQuery(t, query).LoadMorphCount(&comment, "Commentable", map[string]any{
		mclelPostClass: []string{"Likes"},
	}))

	require.NotNil(t, comment.Commentable, "LoadMorphCount must lazy-load Commentable when not yet loaded")
	loadedPost, ok := comment.Commentable.(*mclelPost)
	require.True(t, ok, "comment.Commentable must be *mclelPost")
	if assert.NotNil(t, loadedPost.LikesCount) {
		assert.Equal(t, int64(2), *loadedPost.LikesCount)
	}
}

// =============================================================================
// 3. EloquentMorphToLazyEagerLoadingTest.php
// =============================================================================

const (
	mtlelPostClass  = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphToLazyEagerLoadingTest\\Post"
	mtlelVideoClass = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphToLazyEagerLoadingTest\\Video"
)

type mtlelUser struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
}

func (mtlelUser) TableName() string { return "users" }

// mtlelPost ports Post (`protected $primaryKey = 'post_id'; protected $with = ['user'];`).
type mtlelPost struct {
	PostID uint64 `gorm:"column:post_id;primaryKey;autoIncrement" db:"post_id"`
	UserID uint64 `gorm:"column:user_id" db:"user_id"`

	User *mtlelUser `gorm:"-" db:"-"`
}

func (mtlelPost) TableName() string { return "posts" }

func (mtlelPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"User": contractsorm.BelongsTo{Related: &mtlelUser{}, ForeignKey: "user_id", OwnerKey: "id"},
	}
}

// mtlelVideo ports Video (`protected $primaryKey = 'video_id';`).
type mtlelVideo struct {
	VideoID uint64 `gorm:"column:video_id;primaryKey;autoIncrement" db:"video_id"`
}

func (mtlelVideo) TableName() string { return "videos" }

type mtlelComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (mtlelComment) TableName() string { return "comments" }

func (mtlelComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name:      "commentable",
			MorphWith: map[string][]string{mtlelPostClass: {"User"}},
		},
	}
}

func TestEloquentMorphToLazyEagerLoading_LazyEagerLoading(t *testing.T) {
	morphmap.Reset()
	morphmap.Register(map[string]any{
		mtlelPostClass:  &mtlelPost{},
		mtlelVideoClass: &mtlelVideo{},
	})
	t.Cleanup(morphmap.Reset)

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement)`,
		`create table posts (post_id integer primary key autoincrement, user_id integer not null)`,
		`create table videos (video_id integer primary key autoincrement)`,
		`create table comments (id integer primary key autoincrement, commentable_type varchar not null, commentable_id integer not null)`,
	)

	user := mtlelUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	post := mtlelPost{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&post, "User").(contractsorm.BelongsToRelation).Associate(&user))

	video := mtlelVideo{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&video))

	comment1 := mtlelComment{CommentableType: mtlelPostClass, CommentableID: post.PostID}
	require.NoError(t, cloneRelationQuery(t, query).Create(&comment1))

	comment2 := mtlelComment{CommentableType: mtlelVideoClass, CommentableID: video.VideoID}
	require.NoError(t, cloneRelationQuery(t, query).Create(&comment2))

	var comments []mtlelComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&mtlelComment{}).OrderBy("id").Get(&comments))
	require.Len(t, comments, 2)

	ctx := databasedb.EnableQueryLog(context.Background())
	logged := cloneRelationQuery(t, query).(contractsorm.QueryWithContext).WithContext(ctx)
	require.NoError(t, logged.Load(&comments, "Commentable"))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 3)

	require.NotNil(t, comments[0].Commentable)
	loadedPost, ok := comments[0].Commentable.(*mtlelPost)
	require.True(t, ok, "comments[0].Commentable must be *mtlelPost")
	assert.NotNil(t, loadedPost.User)

	require.NotNil(t, comments[1].Commentable)
	_, ok = comments[1].Commentable.(*mtlelVideo)
	assert.True(t, ok, "comments[1].Commentable must be *mtlelVideo")
}
