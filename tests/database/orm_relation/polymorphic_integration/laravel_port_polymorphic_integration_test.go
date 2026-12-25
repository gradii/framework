package polymorphic_integration

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databaseorm "github.com/gradii/framework/database/orm"
)

// This file ports Laravel's tests/Database/DatabaseEloquentPolymorphicIntegrationTest.php (12.x)
// onto the framework ORM: one Go test per Laravel test method, named
// TestPolymorphicIntegration_<method without the test prefix>.

// --- models ------------------------------------------------------------------

type polyUser struct {
	ID    uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Email string `gorm:"column:email"`

	Posts []*polyPost `gorm:"-"`
}

func (polyUser) TableName() string { return "users" }

func (polyUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{Related: &polyPost{}, ForeignKey: "user_id"},
	}
}

type polyPost struct {
	ID     uint   `gorm:"column:id;primaryKey;autoIncrement"`
	UserID uint   `gorm:"column:user_id"`
	Title  string `gorm:"column:title"`
	Body   string `gorm:"column:body"`

	Comments      []*polyComment `gorm:"-"`
	Owner         *polyUser      `gorm:"-"`
	Likes         []*polyLike    `gorm:"-"`
	CommentsCount int            `gorm:"-:migration"`
}

func (polyPost) TableName() string { return "posts" }

func (polyPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Comments": contractsorm.MorphMany{Related: &polyComment{}, Name: "commentable"},
		"Owner":    contractsorm.BelongsTo{Related: &polyUser{}, ForeignKey: "user_id"},
		"Likes":    contractsorm.MorphMany{Related: &polyLike{}, Name: "likeable"},
	}
}

type polyComment struct {
	ID              uint   `gorm:"column:id;primaryKey;autoIncrement"`
	CommentableID   uint   `gorm:"column:commentable_id"`
	CommentableType string `gorm:"column:commentable_type"`
	UserID          uint   `gorm:"column:user_id"`
	Body            string `gorm:"column:body"`

	Commentable any         `gorm:"-"`
	Owner       *polyUser   `gorm:"-"`
	Likes       []*polyLike `gorm:"-"`
	LikesCount  int         `gorm:"-:migration"`
}

func (polyComment) TableName() string { return "comments" }

func (polyComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Owner":       contractsorm.BelongsTo{Related: &polyUser{}, ForeignKey: "user_id"},
		"Commentable": contractsorm.MorphTo{Name: "commentable"},
		"Likes":       contractsorm.MorphMany{Related: &polyLike{}, Name: "likeable"},
	}
}

type polyLike struct {
	ID           uint   `gorm:"column:id;primaryKey;autoIncrement"`
	LikeableID   uint   `gorm:"column:likeable_id"`
	LikeableType string `gorm:"column:likeable_type"`

	Likeable any `gorm:"-"`
}

func (polyLike) TableName() string { return "likes" }

func (polyLike) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Likeable": contractsorm.MorphTo{Name: "likeable"},
	}
}

// --- schema and seeding ------------------------------------------------------

func polyMorphMap() {
	databaseorm.MorphMap(map[string]any{
		"comment": &polyComment{},
		"post":    &polyPost{},
	})
}

func polySchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table users (id integer primary key autoincrement, email varchar not null unique, created_at datetime null, updated_at datetime null)`,
		`create table posts (id integer primary key autoincrement, user_id integer not null, title varchar not null, body text not null, created_at datetime null, updated_at datetime null)`,
		`create table comments (id integer primary key autoincrement, commentable_id integer not null, commentable_type varchar not null, user_id integer not null, body text not null, created_at datetime null, updated_at datetime null)`,
		`create table likes (id integer primary key autoincrement, likeable_id integer not null, likeable_type varchar not null, created_at datetime null, updated_at datetime null)`,
	)
}

func polySeedData(t *testing.T, tx *contractsorm.Tx) (polyPost, polyComment, polyLike) {
	t.Helper()

	taylor := polyUser{ID: 1, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[polyUser]().Create(&taylor))
	require.Equal(t, uint(1), taylor.ID)

	post := polyPost{Title: "A title", Body: "A body"}
	require.NoError(t, tx.HasMany[polyPost](&taylor, "Posts").Create(&post))
	require.Equal(t, uint(1), post.UserID, "posts()->create() must set user_id from the parent")

	comment := polyComment{Body: "A comment body", UserID: 1}
	require.NoError(t, tx.MorphMany[polyComment](&post, "Comments").Create(&comment))
	require.Equal(t, post.ID, comment.CommentableID, "comments()->create() must set commentable_id")
	require.Equal(t, "post", comment.CommentableType, "comments()->create() must set commentable_type")

	like := polyLike{}
	require.NoError(t, tx.MorphMany[polyLike](&comment, "Likes").Create(&like))
	require.Equal(t, comment.ID, like.LikeableID, "likes()->create() must set likeable_id")
	require.Equal(t, "comment", like.LikeableType, "likes()->create() must set likeable_type")

	return post, comment, like
}

func polyFirstLike(t *testing.T, tx *contractsorm.Tx, with ...any) polyLike {
	t.Helper()

	q := tx.Query[polyLike]()
	if len(with) > 0 {
		q = q.With(with...)
	}
	likes, err := q.Get()
	require.NoError(t, err)
	require.Len(t, likes, 1)

	return likes[0]
}

// --- ports of the corpus -----------------------------------------------------

func TestPolymorphicIntegration_ItLoadsRelationshipsAutomatically(t *testing.T) {
	tx := newRelationQuery(t)
	polyMorphMap()
	polySchema(t, tx)

	_, comment, like := polySeedData(t, tx)

	got := polyFirstLike(t, tx, "Likeable")

	require.NotNil(t, got.Likeable)
	loaded, ok := got.Likeable.(*polyComment)
	require.True(t, ok, "likeable must resolve through the morph map to the comment model")
	assert.Equal(t, comment.ID, loaded.ID)
	assert.Equal(t, comment.CommentableID, loaded.CommentableID)
	assert.Equal(t, comment.CommentableType, loaded.CommentableType)
	assert.Equal(t, comment.UserID, loaded.UserID)
	assert.Equal(t, comment.Body, loaded.Body)

	assert.Equal(t, comment.ID, like.LikeableID)
	assert.Equal(t, "comment", like.LikeableType)
}

func TestPolymorphicIntegration_ItLoadsChainedRelationshipsAutomatically(t *testing.T) {
	tx := newRelationQuery(t)
	polyMorphMap()
	polySchema(t, tx)

	post, _, _ := polySeedData(t, tx)

	got := polyFirstLike(t, tx, "Likeable.Commentable")

	require.NotNil(t, got.Likeable)
	comment, ok := got.Likeable.(*polyComment)
	require.True(t, ok)

	require.NotNil(t, comment.Commentable)
	parent, ok := comment.Commentable.(*polyPost)
	require.True(t, ok)
	assert.Equal(t, post.ID, parent.ID)
	assert.Equal(t, post.UserID, parent.UserID)
	assert.Equal(t, post.Title, parent.Title)
	assert.Equal(t, post.Body, parent.Body)
}

func TestPolymorphicIntegration_ItLoadsNestedRelationshipsAutomatically(t *testing.T) {
	tx := newRelationQuery(t)
	polyMorphMap()
	polySchema(t, tx)

	polySeedData(t, tx)

	got := polyFirstLike(t, tx, "Likeable.Owner")

	require.NotNil(t, got.Likeable)
	comment, ok := got.Likeable.(*polyComment)
	require.True(t, ok)

	require.NotNil(t, comment.Owner)
	assert.Equal(t, uint(1), comment.Owner.ID)
	assert.Equal(t, "taylorotwell@gmail.com", comment.Owner.Email)
}

func TestPolymorphicIntegration_ItLoadsNestedRelationshipsOnDemand(t *testing.T) {
	tx := newRelationQuery(t)
	polyMorphMap()
	polySchema(t, tx)

	polySeedData(t, tx)

	got := polyFirstLike(t, tx, "Likeable.Owner")

	require.NotNil(t, got.Likeable)
	comment, ok := got.Likeable.(*polyComment)
	require.True(t, ok)
	require.NotNil(t, comment.Owner)
	assert.Equal(t, uint(1), comment.Owner.ID)
	assert.Equal(t, "taylorotwell@gmail.com", comment.Owner.Email)
}

func TestPolymorphicIntegration_ItLoadsNestedMorphRelationshipsOnDemand(t *testing.T) {
	tx := newRelationQuery(t)
	polyMorphMap()
	polySchema(t, tx)

	post, _, _ := polySeedData(t, tx)

	postLike := polyLike{}
	require.NoError(t, tx.MorphMany[polyLike](&post, "Likes").Create(&postLike))

	likes, err := tx.Query[polyLike]().OrderBy("id", "asc").With("Likeable.Owner").Get()
	require.NoError(t, err)
	require.Len(t, likes, 2)

	ctx := databasedb.EnableQueryLog(context.Background())
	require.NoError(t, tx.WithContext(ctx).Query[polyLike]().LoadMorphMany(&likes, "Likeable", map[string]any{
		"comment": []string{"Commentable"},
		"post":    "Comments",
	}))

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2)
	assert.Equal(t, `select * from "posts" where "posts"."id" in (1)`, logs[0].Query)
	assert.Equal(t, `select * from "comments" where "comments"."commentable_id" in (1) and "comments"."commentable_type" = 'post'`, logs[1].Query)

	firstComment, ok := likes[0].Likeable.(*polyComment)
	require.True(t, ok)
	require.NotNil(t, firstComment.Owner)
	assert.Equal(t, uint(1), firstComment.Owner.ID)
	require.NotNil(t, firstComment.Commentable)
	loadedPost, ok := firstComment.Commentable.(*polyPost)
	require.True(t, ok)
	assert.Equal(t, post.ID, loadedPost.ID)

	secondPost, ok := likes[1].Likeable.(*polyPost)
	require.True(t, ok)
	require.NotNil(t, secondPost.Owner)
	assert.Equal(t, uint(1), secondPost.Owner.ID)
	require.Len(t, secondPost.Comments, 1)
	assert.Equal(t, "A comment body", secondPost.Comments[0].Body)
}

func TestPolymorphicIntegration_ItLoadsNestedMorphRelationshipCountsOnDemand(t *testing.T) {
	tx := newRelationQuery(t)
	polyMorphMap()
	polySchema(t, tx)

	post, comment, _ := polySeedData(t, tx)

	postLike := polyLike{}
	require.NoError(t, tx.MorphMany[polyLike](&post, "Likes").Create(&postLike))
	commentLike := polyLike{}
	require.NoError(t, tx.MorphMany[polyLike](&comment, "Likes").Create(&commentLike))

	likes, err := tx.Query[polyLike]().OrderBy("id", "asc").With("Likeable.Owner").Get()
	require.NoError(t, err)
	require.Len(t, likes, 3)

	ctx := databasedb.EnableQueryLog(context.Background())
	require.NoError(t, tx.WithContext(ctx).Query[polyLike]().LoadMorphCountMany(&likes, "Likeable", map[string]any{
		"comment": []string{"Likes"},
		"post":    "Comments",
	}))

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2)
	assert.Equal(t, `select "id", (select count(*) from "likes" where "comments"."id" = "likes"."likeable_id" and "likes"."likeable_type" = 'comment') as "likes_count" from "comments" where "comments"."id" in (1, 1)`, logs[0].Query)
	assert.Equal(t, `select "id", (select count(*) from "comments" where "posts"."id" = "comments"."commentable_id" and "comments"."commentable_type" = 'post') as "comments_count" from "posts" where "posts"."id" in (1)`, logs[1].Query)

	like0Comment, ok := likes[0].Likeable.(*polyComment)
	require.True(t, ok)
	require.NotNil(t, like0Comment.Owner)
	assert.Equal(t, 2, like0Comment.LikesCount)

	like1Post, ok := likes[1].Likeable.(*polyPost)
	require.True(t, ok)
	require.NotNil(t, like1Post.Owner)
	assert.Equal(t, 1, like1Post.CommentsCount)

	like2Comment, ok := likes[2].Likeable.(*polyComment)
	require.True(t, ok)
	require.NotNil(t, like2Comment.Owner)
	assert.Equal(t, 2, like2Comment.LikesCount)
}
