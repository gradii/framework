package inverse_relation_morph_many

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/framework/support/carbon"
)

func init() {
	morphmap.Register(map[string]any{"test_posts": &inverseMorphManyPost{}})
}

// --- models ------------------------------------------------------------------

type inverseMorphManyPost struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`

	Comments           []*inverseMorphManyComment `gorm:"-"`
	GuessedComments    []*inverseMorphManyComment `gorm:"-"`
	LastComment        *inverseMorphManyComment   `gorm:"-"`
	GuessedLastComment *inverseMorphManyComment   `gorm:"-"`
	FirstComment       *inverseMorphManyComment   `gorm:"-"`
}

func (inverseMorphManyPost) TableName() string { return "test_posts" }

func (inverseMorphManyPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Comments":        contractsorm.MorphMany{Related: &inverseMorphManyComment{}, Name: "commentable", Inverse: "Commentable"},
		"GuessedComments": contractsorm.MorphMany{Related: &inverseMorphManyComment{}, Name: "commentable", Inverse: "Commentable"},
		"LastComment": contractsorm.MorphOne{
			Related: &inverseMorphManyComment{}, Name: "commentable", Inverse: "Commentable",
			OnQuery: contractsorm.Rel[inverseMorphManyComment](func(q contractsorm.Query[inverseMorphManyComment]) contractsorm.Query[inverseMorphManyComment] {
				return q.LatestOfMany()
			}),
		},
		"GuessedLastComment": contractsorm.MorphOne{
			Related: &inverseMorphManyComment{}, Name: "commentable", Inverse: "Commentable",
			OnQuery: contractsorm.Rel[inverseMorphManyComment](func(q contractsorm.Query[inverseMorphManyComment]) contractsorm.Query[inverseMorphManyComment] {
				return q.LatestOfMany()
			}),
		},
		"FirstComment": contractsorm.MorphOne{Related: &inverseMorphManyComment{}, Name: "commentable", Inverse: "Commentable"},
	}
}

type inverseMorphManyComment struct {
	ID              uint             `gorm:"column:id;primaryKey;autoIncrement"`
	CommentableType string           `gorm:"column:commentable_type"`
	CommentableID   uint             `gorm:"column:commentable_id"`
	CreatedAt       *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt       *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`

	Commentable any `gorm:"-"`
}

func (inverseMorphManyComment) TableName() string { return "test_comments" }

func (inverseMorphManyComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable"},
	}
}

// --- schema and seeding ------------------------------------------------------

func inverseMorphManySchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table test_posts (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table test_comments (id integer primary key autoincrement, commentable_type varchar not null, commentable_id integer not null, created_at datetime null, updated_at datetime null)`,
	)
}

func inverseMorphManyCreatePost(t *testing.T, tx *contractsorm.Tx) inverseMorphManyPost {
	t.Helper()

	post := inverseMorphManyPost{}
	require.NoError(t, tx.Query[inverseMorphManyPost]().Create(&post))
	require.NotZero(t, post.ID, "Create must read the generated key back")

	return post
}

func inverseMorphManySeedPostWithComments(t *testing.T, tx *contractsorm.Tx, count int) (inverseMorphManyPost, []*inverseMorphManyComment) {
	t.Helper()

	post := inverseMorphManyCreatePost(t, tx)

	comments := make([]*inverseMorphManyComment, 0, count)
	for i := 0; i < count; i++ {
		comment := inverseMorphManyComment{CommentableType: "test_posts", CommentableID: post.ID}
		require.NoError(t, tx.Query[inverseMorphManyComment]().Create(&comment))
		require.NotZero(t, comment.ID)
		comments = append(comments, &comment)
	}

	return post, comments
}

func inverseMorphManyLoadCommentable(t *testing.T, tx *contractsorm.Tx, comment *inverseMorphManyComment) *inverseMorphManyPost {
	t.Helper()

	require.NoError(t, tx.Query[inverseMorphManyComment]().Load(comment, "Commentable"))
	parent, ok := comment.Commentable.(*inverseMorphManyPost)
	require.True(t, ok, "the MorphTo load must resolve test_posts through the morph map")

	return parent
}

func inverseMorphManyAssertResolvesToParent(t *testing.T, tx *contractsorm.Tx, comment *inverseMorphManyComment, post *inverseMorphManyPost) {
	t.Helper()

	assert.Equal(t, post.ID, comment.CommentableID)
	assert.Equal(t, "test_posts", comment.CommentableType)
	assert.Equal(t, post.ID, inverseMorphManyLoadCommentable(t, tx, comment).ID)
}

func inverseMorphManyAssertChaperoned(t *testing.T, comment *inverseMorphManyComment, post *inverseMorphManyPost) {
	t.Helper()

	assert.Equal(t, post.ID, comment.CommentableID)
	assert.Equal(t, "test_posts", comment.CommentableType)
	require.NotNil(t, comment.Commentable, "the inverse declaration must link the child back to the parent")
	assert.Same(t, post, comment.Commentable)
}

// --- ports of the corpus -----------------------------------------------------

func TestInverseRelationMorphMany_MorphManyInverseRelationIsProperlySetToParentWhenLazyLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	for i := 0; i < 3; i++ {
		inverseMorphManySeedPostWithComments(t, tx, 3)
	}

	posts, err := tx.Query[inverseMorphManyPost]().Get()
	require.NoError(t, err)
	require.Len(t, posts, 3)

	for i := range posts {
		assert.Nil(t, posts[i].Comments)

		require.NoError(t, tx.Query[inverseMorphManyPost]().Load(&posts[i], "Comments"))
		require.Len(t, posts[i].Comments, 3)

		for _, comment := range posts[i].Comments {
			inverseMorphManyAssertChaperoned(t, comment, &posts[i])
		}
	}
}

func TestInverseRelationMorphMany_MorphManyInverseRelationIsProperlySetToParentWhenEagerLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	for i := 0; i < 3; i++ {
		inverseMorphManySeedPostWithComments(t, tx, 3)
	}

	posts, err := tx.Query[inverseMorphManyPost]().With("Comments").Get()
	require.NoError(t, err)
	require.Len(t, posts, 3)

	for i := range posts {
		require.Len(t, posts[i].Comments, 3)

		for _, comment := range posts[i].Comments {
			inverseMorphManyAssertChaperoned(t, comment, &posts[i])
		}
	}
}

func TestInverseRelationMorphMany_MorphManyGuessedInverseRelationIsProperlySetToParentWhenLazyLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	for i := 0; i < 3; i++ {
		inverseMorphManySeedPostWithComments(t, tx, 3)
	}

	posts, err := tx.Query[inverseMorphManyPost]().Get()
	require.NoError(t, err)
	require.Len(t, posts, 3)

	for i := range posts {
		assert.Nil(t, posts[i].GuessedComments)

		require.NoError(t, tx.Query[inverseMorphManyPost]().Load(&posts[i], "GuessedComments"))
		require.Len(t, posts[i].GuessedComments, 3)

		for _, comment := range posts[i].GuessedComments {
			inverseMorphManyAssertChaperoned(t, comment, &posts[i])
		}
	}
}

func TestInverseRelationMorphMany_MorphManyGuessedInverseRelationIsProperlySetToParentWhenEagerLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	for i := 0; i < 3; i++ {
		inverseMorphManySeedPostWithComments(t, tx, 3)
	}

	posts, err := tx.Query[inverseMorphManyPost]().With("GuessedComments").Get()
	require.NoError(t, err)
	require.Len(t, posts, 3)

	for i := range posts {
		require.Len(t, posts[i].GuessedComments, 3)

		for _, comment := range posts[i].GuessedComments {
			inverseMorphManyAssertChaperoned(t, comment, &posts[i])
		}
	}
}

func TestInverseRelationMorphMany_MorphLatestOfManyInverseRelationIsProperlySetToParentWhenLazyLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	newest := map[uint]uint{}
	for i := 0; i < 3; i++ {
		post, comments := inverseMorphManySeedPostWithComments(t, tx, 3)
		newest[post.ID] = comments[len(comments)-1].ID
	}

	posts, err := tx.Query[inverseMorphManyPost]().Get()
	require.NoError(t, err)
	require.Len(t, posts, 3)

	for i := range posts {
		assert.Nil(t, posts[i].LastComment)

		require.NoError(t, tx.Query[inverseMorphManyPost]().Load(&posts[i], "LastComment"))
		require.NotNil(t, posts[i].LastComment)

		assert.Equal(t, newest[posts[i].ID], posts[i].LastComment.ID)

		inverseMorphManyAssertChaperoned(t, posts[i].LastComment, &posts[i])
	}
}

func TestInverseRelationMorphMany_MorphLatestOfManyInverseRelationIsProperlySetToParentWhenEagerLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	newest := map[uint]uint{}
	for i := 0; i < 3; i++ {
		post, comments := inverseMorphManySeedPostWithComments(t, tx, 3)
		newest[post.ID] = comments[len(comments)-1].ID
	}

	posts, err := tx.Query[inverseMorphManyPost]().With("LastComment").Get()
	require.NoError(t, err)
	require.Len(t, posts, 3)

	for i := range posts {
		require.NotNil(t, posts[i].LastComment)

		assert.Equal(t, newest[posts[i].ID], posts[i].LastComment.ID)

		inverseMorphManyAssertChaperoned(t, posts[i].LastComment, &posts[i])
	}
}

func TestInverseRelationMorphMany_MorphLatestOfManyGuessedInverseRelationIsProperlySetToParentWhenLazyLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	newest := map[uint]uint{}
	for i := 0; i < 3; i++ {
		post, comments := inverseMorphManySeedPostWithComments(t, tx, 3)
		newest[post.ID] = comments[len(comments)-1].ID
	}

	posts, err := tx.Query[inverseMorphManyPost]().Get()
	require.NoError(t, err)
	require.Len(t, posts, 3)

	for i := range posts {
		assert.Nil(t, posts[i].GuessedLastComment)

		require.NoError(t, tx.Query[inverseMorphManyPost]().Load(&posts[i], "GuessedLastComment"))
		require.NotNil(t, posts[i].GuessedLastComment)

		assert.Equal(t, newest[posts[i].ID], posts[i].GuessedLastComment.ID)

		inverseMorphManyAssertChaperoned(t, posts[i].GuessedLastComment, &posts[i])
	}
}

func TestInverseRelationMorphMany_MorphLatestOfManyGuessedInverseRelationIsProperlySetToParentWhenEagerLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	newest := map[uint]uint{}
	for i := 0; i < 3; i++ {
		post, comments := inverseMorphManySeedPostWithComments(t, tx, 3)
		newest[post.ID] = comments[len(comments)-1].ID
	}

	posts, err := tx.Query[inverseMorphManyPost]().With("GuessedLastComment").Get()
	require.NoError(t, err)
	require.Len(t, posts, 3)

	for i := range posts {
		require.NotNil(t, posts[i].GuessedLastComment)

		assert.Equal(t, newest[posts[i].ID], posts[i].GuessedLastComment.ID)

		inverseMorphManyAssertChaperoned(t, posts[i].GuessedLastComment, &posts[i])
	}
}

func TestInverseRelationMorphMany_MorphOneOfManyInverseRelationIsProperlySetToParentWhenLazyLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	oldest := map[uint]uint{}
	for i := 0; i < 3; i++ {
		post, comments := inverseMorphManySeedPostWithComments(t, tx, 3)
		oldest[post.ID] = comments[0].ID
	}

	posts, err := tx.Query[inverseMorphManyPost]().Get()
	require.NoError(t, err)
	require.Len(t, posts, 3)

	for i := range posts {
		assert.Nil(t, posts[i].FirstComment)

		require.NoError(t, tx.Query[inverseMorphManyPost]().Load(&posts[i], "FirstComment"))
		require.NotNil(t, posts[i].FirstComment)

		assert.Equal(t, oldest[posts[i].ID], posts[i].FirstComment.ID)

		inverseMorphManyAssertChaperoned(t, posts[i].FirstComment, &posts[i])
	}
}

func TestInverseRelationMorphMany_MorphOneOfManyInverseRelationIsProperlySetToParentWhenEagerLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	oldest := map[uint]uint{}
	for i := 0; i < 3; i++ {
		post, comments := inverseMorphManySeedPostWithComments(t, tx, 3)
		oldest[post.ID] = comments[0].ID
	}

	posts, err := tx.Query[inverseMorphManyPost]().With("FirstComment").Get()
	require.NoError(t, err)
	require.Len(t, posts, 3)

	for i := range posts {
		require.NotNil(t, posts[i].FirstComment)

		assert.Equal(t, oldest[posts[i].ID], posts[i].FirstComment.ID)

		inverseMorphManyAssertChaperoned(t, posts[i].FirstComment, &posts[i])
	}
}

func TestInverseRelationMorphMany_MorphManyInverseRelationIsProperlySetToParentWhenMakingMany(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	post := inverseMorphManyCreatePost(t, tx)

	comments := make([]inverseMorphManyComment, 3)
	for i := range comments {
		made, err := tx.MorphMany[inverseMorphManyComment](&post, "Comments").FindOrNew(0)
		require.NoError(t, err)
		require.NotNil(t, made)
		comments[i] = *made
	}

	for i := range comments {
		assert.Zero(t, comments[i].ID, "makeMany() builds the children without persisting them")
		assert.Equal(t, post.ID, comments[i].CommentableID)
		assert.Equal(t, "test_posts", comments[i].CommentableType)

		resolved, err := tx.MorphTo[inverseMorphManyPost](&comments[i], "Commentable").First()
		require.NoError(t, err)
		require.NotNil(t, resolved)
		assert.Equal(t, post.ID, resolved.ID)
	}
}

func TestInverseRelationMorphMany_MorphManyInverseRelationIsProperlySetToParentWhenCreatingMany(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	post := inverseMorphManyCreatePost(t, tx)

	comments := make([]inverseMorphManyComment, 3)
	require.NoError(t, tx.MorphMany[inverseMorphManyComment](&post, "Comments").CreateMany(comments))

	for i := range comments {
		require.NotZero(t, comments[i].ID)
		inverseMorphManyAssertResolvesToParent(t, tx, &comments[i], &post)
	}
}

func TestInverseRelationMorphMany_MorphManyInverseRelationIsProperlySetToParentWhenCreatingManyQuietly(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	post := inverseMorphManyCreatePost(t, tx)

	comments := make([]inverseMorphManyComment, 3)
	require.NoError(t, tx.MorphMany[inverseMorphManyComment](&post, "Comments").CreateManyQuietly(comments))

	for i := range comments {
		require.NotZero(t, comments[i].ID)
		inverseMorphManyAssertResolvesToParent(t, tx, &comments[i], &post)
	}
}

func TestInverseRelationMorphMany_MorphManyInverseRelationIsProperlySetToParentWhenSavingMany(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	post := inverseMorphManyCreatePost(t, tx)

	comments := make([]inverseMorphManyComment, 3)
	require.NoError(t, tx.MorphMany[inverseMorphManyComment](&post, "Comments").SaveMany(comments))

	for i := range comments {
		require.NotZero(t, comments[i].ID)
		inverseMorphManyAssertResolvesToParent(t, tx, &comments[i], &post)
	}
}

func TestInverseRelationMorphMany_MorphManyInverseRelationIsProperlySetToParentWhenUpdatingMany(t *testing.T) {
	tx := newRelationQuery(t)
	inverseMorphManySchema(t, tx)

	post := inverseMorphManyCreatePost(t, tx)

	comments := make([]inverseMorphManyComment, 0, 3)
	for i := 0; i < 3; i++ {
		other := inverseMorphManyCreatePost(t, tx)
		comment := inverseMorphManyComment{CommentableType: "test_posts", CommentableID: other.ID}
		require.NoError(t, tx.Query[inverseMorphManyComment]().Create(&comment))
		comments = append(comments, comment)
	}

	for i := range comments {
		assert.NotEqual(t, post.ID, inverseMorphManyLoadCommentable(t, tx, &comments[i]).ID)
	}

	require.NoError(t, tx.MorphMany[inverseMorphManyComment](&post, "Comments").SaveMany(comments))

	for i := range comments {
		inverseMorphManyAssertResolvesToParent(t, tx, &comments[i], &post)
	}
}
