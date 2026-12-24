package eloquent_multi_dimensional_eager_loading

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
)

// This file ports Laravel's tests/Integration/Database/EloquentMultiDimensionalArrayEagerLoadingTest.php
// (12.x) onto the framework ORM: one Go test per Laravel test method, in corpus order, running
// against a real sqlite database.

// --- models ------------------------------------------------------------------

type mdUser struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`

	Posts  []*mdPost `gorm:"-" db:"-"`
	Avatar *mdAvatar `gorm:"-" db:"-"`
}

func (mdUser) TableName() string { return "users" }

func (mdUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts":  contractsorm.HasMany{Related: &mdPost{}, ForeignKey: "user_id", LocalKey: "id"},
		"Avatar": contractsorm.HasOne{Related: &mdAvatar{}, ForeignKey: "user_id", LocalKey: "id"},
	}
}

type mdAvatar struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID uint64 `gorm:"column:user_id" db:"user_id"`

	User *mdUser `gorm:"-" db:"-"`
}

func (mdAvatar) TableName() string { return "avatars" }

func (mdAvatar) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"User": contractsorm.BelongsTo{Related: &mdUser{}, ForeignKey: "user_id", OwnerKey: "id"},
	}
}

type mdPost struct {
	ID            uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Title         *string `gorm:"column:title" db:"title"`
	Content       *string `gorm:"column:content" db:"content"`
	UserID        uint64  `gorm:"column:user_id" db:"user_id"`
	CommentsCount *int64  `gorm:"column:comments_count;->" db:"comments_count"`

	Comments []*mdComment `gorm:"-" db:"-"`
	Image    *mdImage     `gorm:"-" db:"-"`
}

func (mdPost) TableName() string { return "posts" }

func (mdPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Comments": contractsorm.HasMany{Related: &mdComment{}, ForeignKey: "post_id", LocalKey: "id"},
		"Image":    contractsorm.HasOne{Related: &mdImage{}, ForeignKey: "post_id", LocalKey: "id"},
	}
}

type mdImage struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	PostID uint64 `gorm:"column:post_id" db:"post_id"`
}

func (mdImage) TableName() string { return "images" }

type mdComment struct {
	ID        uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Title     *string `gorm:"column:title" db:"title"`
	Content   *string `gorm:"column:content" db:"content"`
	PostID    uint64  `gorm:"column:post_id" db:"post_id"`
	TagsCount *int64  `gorm:"column:tags_count;->" db:"tags_count"`

	Tags []*mdTag `gorm:"-" db:"-"`
}

func (mdComment) TableName() string { return "comments" }

func (mdComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Tags": contractsorm.HasMany{Related: &mdTag{}, ForeignKey: "comment_id", LocalKey: "id"},
	}
}

type mdTag struct {
	ID        uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentID uint64 `gorm:"column:comment_id" db:"comment_id"`
}

func (mdTag) TableName() string { return "tags" }

// --- schema & seeding --------------------------------------------------------

func mdStrPtr(s string) *string { return &s }

func mdWithQueryLog(t *testing.T, query contractsorm.Query) (contractsorm.Query, context.Context) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())
	withCtx, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must implement QueryWithContext")

	return withCtx.WithContext(ctx), ctx
}

// mdSetup mirrors EloquentMultiDimensionalArrayEagerLoadingTest::afterRefreshingDatabase().
func mdSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement)`,
		`create table avatars (id integer primary key autoincrement, user_id integer not null)`,
		`create table posts (id integer primary key autoincrement, title varchar not null, content varchar not null, user_id integer not null)`,
		`create table images (id integer primary key autoincrement, post_id integer not null)`,
		`create table comments (id integer primary key autoincrement, title varchar not null, content varchar not null, post_id integer not null)`,
		`create table tags (id integer primary key autoincrement, comment_id integer not null)`,
	)

	user := mdUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	avatar := mdAvatar{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "Avatar").Create(&avatar))

	posts := []mdPost{
		{Title: mdStrPtr("1. post title"), Content: mdStrPtr("1. post content")},
		{Title: mdStrPtr("2. post title"), Content: mdStrPtr("2. post content")},
	}
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "Posts").(contractsorm.HasManyRelation).CreateMany(&posts))

	for i := range posts {
		img := mdImage{}
		require.NoError(t, cloneRelationQuery(t, query).Related(&posts[i], "Image").Create(&img))

		comment := mdComment{Title: mdStrPtr("comment title"), Content: mdStrPtr("comment content")}
		require.NoError(t, cloneRelationQuery(t, query).Related(&posts[i], "Comments").Create(&comment))

		for range 3 {
			tag := mdTag{}
			require.NoError(t, cloneRelationQuery(t, query).Related(&comment, "Tags").Create(&tag))
		}
	}

	return query
}

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentMultiDimensionalArrayEagerLoading_ItCanEagerLoad(t *testing.T) {
	query := mdSetup(t)
	logged, ctx := mdWithQueryLog(t, query)

	var users []mdUser
	require.NoError(t, logged.Model(&mdUser{}).
		With(
			"Avatar",
			map[string]any{
				"Posts": []any{
					map[string]any{
						"Comments": []string{"Tags"},
					},
					"Image",
				},
			},
		).
		Get(&users))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 6)
	require.Len(t, users, 1)

	assert.NotNil(t, users[0].Avatar)
	require.NotNil(t, users[0].Posts)
	require.Len(t, users[0].Posts, 2)
	assert.NotEqual(t, users[0].Posts[0].ID, users[0].Posts[1].ID)

	var allImages []*mdImage
	var allComments []*mdComment
	var allTags []*mdTag
	for _, post := range users[0].Posts {
		require.NotNil(t, post.Image)
		allImages = append(allImages, post.Image)

		require.NotNil(t, post.Comments)
		for _, comment := range post.Comments {
			allComments = append(allComments, comment)
			require.NotNil(t, comment.Tags)
			allTags = append(allTags, comment.Tags...)
		}
	}

	assert.Len(t, allImages, 2)
	assert.NotEqual(t, users[0].Posts[0].Image.ID, users[0].Posts[1].Image.ID)
	require.Len(t, allComments, 2)
	assert.NotEqual(t, users[0].Posts[0].Comments[0].ID, users[0].Posts[1].Comments[0].ID)
	assert.Len(t, allTags, 6)
}

func TestEloquentMultiDimensionalArrayEagerLoading_ItAppliesConstraintsViaClosuresAndCanContinueEagerLoading(t *testing.T) {
	query := mdSetup(t)
	logged, ctx := mdWithQueryLog(t, query)

	var users []mdUser
	require.NoError(t, logged.Model(&mdUser{}).
		With(map[string]any{
			"Posts": func(q contractsorm.Query) contractsorm.Query {
				return q.WithCount("Comments").With(map[string]any{
					"Comments": []string{"Tags"},
				})
			},
		}).
		Get(&users))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 4)
	require.Len(t, users, 1)
	require.NotNil(t, users[0].Posts)
	require.Len(t, users[0].Posts, 2)

	var allComments []*mdComment
	var allTags []*mdTag
	for _, post := range users[0].Posts {
		if assert.NotNil(t, post.CommentsCount) {
			assert.Equal(t, int64(1), *post.CommentsCount)
		}
		assert.NotNil(t, post.Comments, "Posts.Comments must be eager-loaded via closure With")
		for _, comment := range post.Comments {
			allComments = append(allComments, comment)
			assert.NotNil(t, comment.Tags, "Comments.Tags must be eager-loaded via closure With")
			allTags = append(allTags, comment.Tags...)
		}
	}

	assert.Len(t, allComments, 2)
	assert.Len(t, allTags, 6)
}

func TestEloquentMultiDimensionalArrayEagerLoading_ItCanSpecifyAttributesToSelectInKeys(t *testing.T) {
	query := mdSetup(t)
	logged, ctx := mdWithQueryLog(t, query)

	var users []mdUser
	require.NoError(t, logged.Model(&mdUser{}).
		With(map[string]any{
			"Posts:id,title,user_id": map[string]any{
				"Comments:id,content,post_id": []string{"Tags"},
			},
		}).
		Get(&users))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 4)
	require.Len(t, users, 1)
	require.NotNil(t, users[0].Posts)
	require.Len(t, users[0].Posts, 2)

	var allComments []*mdComment
	var allTags []*mdTag
	for _, post := range users[0].Posts {
		assert.NotZero(t, post.ID)
		assert.NotNil(t, post.Title)
		assert.Nil(t, post.Content, "content must not be hydrated when pruned by Posts:id,title,user_id")
		assert.NotZero(t, post.UserID)

		require.NotNil(t, post.Comments)
		for _, comment := range post.Comments {
			assert.NotZero(t, comment.ID)
			assert.Nil(t, comment.Title, "title must not be hydrated when pruned by Comments:id,content,post_id")
			assert.NotNil(t, comment.Content)
			assert.NotZero(t, comment.PostID)

			allComments = append(allComments, comment)
			require.NotNil(t, comment.Tags)
			allTags = append(allTags, comment.Tags...)
		}
	}

	assert.Len(t, allComments, 2)
	assert.Len(t, allTags, 6)
}

func TestEloquentMultiDimensionalArrayEagerLoading_ItMixesWithDotNotation(t *testing.T) {
	query := mdSetup(t)
	logged, ctx := mdWithQueryLog(t, query)

	var users []mdUser
	require.NoError(t, logged.Model(&mdUser{}).
		With(
			map[string]any{
				"Posts": []string{"Comments"},
			},
			"Posts.Image",
		).
		Get(&users))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 4)
	require.Len(t, users, 1)
	require.NotNil(t, users[0].Posts)
	require.Len(t, users[0].Posts, 2)

	var allComments []*mdComment
	var allImages []*mdImage
	for _, post := range users[0].Posts {
		require.NotNil(t, post.Comments)
		allComments = append(allComments, post.Comments...)
		require.NotNil(t, post.Image)
		allImages = append(allImages, post.Image)
	}

	assert.Len(t, allComments, 2)
	assert.Len(t, allImages, 2)
}

func TestEloquentMultiDimensionalArrayEagerLoading_ItMixesConstraintsFromDotNotation(t *testing.T) {
	query := mdSetup(t)
	logged, ctx := mdWithQueryLog(t, query)

	var users []mdUser
	require.NoError(t, logged.Model(&mdUser{}).
		With(map[string]any{
			"Posts.Comments": func(q contractsorm.Query) contractsorm.Query {
				return q.With("Tags")
			},
			"Posts:id,title,user_id": map[string]any{
				"Comments": func(q contractsorm.Query) contractsorm.Query {
					return q.WithCount("Tags")
				},
			},
		}).
		Get(&users))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 4)
	require.Len(t, users, 1)
	require.NotNil(t, users[0].Posts)
	require.Len(t, users[0].Posts, 2)

	var allComments []*mdComment
	var allTags []*mdTag
	for _, post := range users[0].Posts {
		assert.Nil(t, post.Content, "content must be nil when Posts:id,title,user_id constraint applies")
		require.NotNil(t, post.Comments)
		for _, comment := range post.Comments {
			allComments = append(allComments, comment)
			if assert.NotNil(t, comment.TagsCount) {
				assert.Equal(t, int64(3), *comment.TagsCount)
			}
			assert.NotNil(t, comment.Tags, "Tags must be eager-loaded via Posts.Comments closure With")
			allTags = append(allTags, comment.Tags...)
		}
	}

	assert.Len(t, allComments, 2)
	assert.Len(t, allTags, 6)
}
