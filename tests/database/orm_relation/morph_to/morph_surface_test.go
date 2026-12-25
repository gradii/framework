package morph_to

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
)

// This file extends the morph_to corpus with the MorphTo surface item morphport-morph-to-surface
// landed beyond Laravel's DatabaseEloquentMorphToTest.php: the per-class eager configuration
// (MorphTo::morphWith / morphWithCount / constrain — declaration-borne here as
// contractsorm.MorphTo.MorphWith / MorphWithCount / Constrain and consumed per bucket by the
// loader) and the trashed-scope family (MorphTo::withTrashed / withoutTrashed / onlyTrashed —
// contractsorm.MorphTo.WithTrashed / WithoutTrashed / OnlyTrashed).

// --- parent models (one table; one declaration per per-class config) -------------

// morphSurfaceComment is the plain MorphTo parent — no per-class config.
type morphSurfaceComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (morphSurfaceComment) TableName() string { return "morph_surface_comments" }

func (morphSurfaceComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable"},
	}
}

// morphSurfaceMorphWithComment declares MorphWith for the Post type — Laravel's
// $this->morphTo()->morphWith([Post::class => ['author']]).
type morphSurfaceMorphWithComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (morphSurfaceMorphWithComment) TableName() string { return "morph_surface_comments" }

func (morphSurfaceMorphWithComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name:      "commentable",
			MorphWith: map[string][]string{"morph_surface_post": {"Author"}},
		},
	}
}

// morphSurfaceCountComment declares MorphWithCount for the Post type — Laravel's
// $this->morphTo()->morphWithCount([Post::class => ['comments']]).
type morphSurfaceCountComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (morphSurfaceCountComment) TableName() string { return "morph_surface_comments" }

func (morphSurfaceCountComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name:           "commentable",
			MorphWithCount: map[string][]any{"morph_surface_post": {"Comments"}},
		},
	}
}

// morphSurfaceConstrainComment declares Constrain for the Post type — Laravel's
// $this->morphTo()->constrain([Post::class => fn ($query) => $query->where('title', '!=', 'blocked')]).
type morphSurfaceConstrainComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (morphSurfaceConstrainComment) TableName() string { return "morph_surface_comments" }

func (morphSurfaceConstrainComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name: "commentable",
			Constrain: map[string]contractsorm.RelationCallback{
				"morph_surface_post": contractsorm.Rel[morphSurfacePost](func(query contractsorm.Query[morphSurfacePost]) contractsorm.Query[morphSurfacePost] {
					return query.Where("title", "!=", "blocked")
				}),
			},
		},
	}
}

// morphSurfaceWithTrashedComment declares the withTrashed member of the trashed family.
type morphSurfaceWithTrashedComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (morphSurfaceWithTrashedComment) TableName() string { return "morph_surface_comments" }

func (morphSurfaceWithTrashedComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable", WithTrashed: true},
	}
}

// morphSurfaceWithoutTrashedComment declares the withoutTrashed member of the trashed family.
type morphSurfaceWithoutTrashedComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (morphSurfaceWithoutTrashedComment) TableName() string { return "morph_surface_comments" }

func (morphSurfaceWithoutTrashedComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable", WithoutTrashed: true},
	}
}

// morphSurfaceOnlyTrashedComment declares the onlyTrashed member of the trashed family.
type morphSurfaceOnlyTrashedComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (morphSurfaceOnlyTrashedComment) TableName() string { return "morph_surface_comments" }

func (morphSurfaceOnlyTrashedComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable", OnlyTrashed: true},
	}
}

// --- related models -------------------------------------------------------------

type morphSurfacePost struct {
	databaseorm.SoftDeletes

	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Title    string `gorm:"column:title" db:"title"`
	AuthorID uint64 `gorm:"column:author_id" db:"author_id"`

	Author        *morphSurfaceAuthor `gorm:"-" db:"-"`
	CommentsCount int                 `gorm:"column:comments_count" db:"comments_count"`
}

func (morphSurfacePost) TableName() string { return "morph_surface_posts" }

func (morphSurfacePost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Author":   contractsorm.BelongsTo{Related: &morphSurfaceAuthor{}, ForeignKey: "author_id"},
		"Comments": contractsorm.HasMany{Related: &morphSurfaceNestedComment{}, ForeignKey: "post_id"},
	}
}

type morphSurfaceVideo struct {
	ID    uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Title string `gorm:"column:title" db:"title"`

	Author        *morphSurfaceAuthor `gorm:"-" db:"-"`
	CommentsCount int                 `gorm:"column:comments_count" db:"comments_count"`
}

func (morphSurfaceVideo) TableName() string { return "morph_surface_videos" }

type morphSurfaceAuthor struct {
	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name string `gorm:"column:name" db:"name"`
}

func (morphSurfaceAuthor) TableName() string { return "morph_surface_authors" }

type morphSurfaceNestedComment struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	PostID uint64 `gorm:"column:post_id" db:"post_id"`
	Body   string `gorm:"column:body" db:"body"`
}

func (morphSurfaceNestedComment) TableName() string { return "morph_surface_nested_comments" }

func init() {
	morphmap.Register(map[string]any{
		"morph_surface_post":  &morphSurfacePost{},
		"morph_surface_video": &morphSurfaceVideo{},
	})
}

// --- schema and seeding ---------------------------------------------------------

func morphSurfaceSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table morph_surface_comments (id integer primary key autoincrement, commentable_type varchar null, commentable_id integer null)`,
		`create table morph_surface_posts (id integer primary key autoincrement, title varchar null, author_id integer null, deleted_at datetime null)`,
		`create table morph_surface_videos (id integer primary key autoincrement, title varchar null)`,
		`create table morph_surface_authors (id integer primary key autoincrement, name varchar null)`,
		`create table morph_surface_nested_comments (id integer primary key autoincrement, post_id integer null, body varchar null)`,
	)
}

func morphSurfaceCreateAuthor(t *testing.T, tx *contractsorm.Tx, id uint64, name string) {
	t.Helper()

	author := morphSurfaceAuthor{ID: id, Name: name}
	require.NoError(t, tx.Query[morphSurfaceAuthor]().Create(&author))
}

func morphSurfaceCreatePost(t *testing.T, tx *contractsorm.Tx, id uint64, title string, deleted bool) {
	t.Helper()

	post := morphSurfacePost{ID: id, Title: title, AuthorID: 1}
	require.NoError(t, tx.Query[morphSurfacePost]().Create(&post))
	if deleted {
		_, err := tx.Query[morphSurfacePost]().Delete(&post)
		require.NoError(t, err)
	}
}

func morphSurfaceCreateVideo(t *testing.T, tx *contractsorm.Tx, id uint64, title string) {
	t.Helper()

	video := morphSurfaceVideo{ID: id, Title: title}
	require.NoError(t, tx.Query[morphSurfaceVideo]().Create(&video))
}

func morphSurfaceCreateNestedComment(t *testing.T, tx *contractsorm.Tx, id, postID uint64, body string) {
	t.Helper()

	nested := morphSurfaceNestedComment{ID: id, PostID: postID, Body: body}
	require.NoError(t, tx.Query[morphSurfaceNestedComment]().Create(&nested))
}

func morphSurfaceCreateComment(t *testing.T, tx *contractsorm.Tx, id uint64, alias string, targetID uint64) {
	t.Helper()

	comment := morphSurfaceComment{ID: id, CommentableType: alias, CommentableID: targetID}
	require.NoError(t, tx.Query[morphSurfaceComment]().Create(&comment))
}

// --- per-class eager configuration ----------------------------------------------

func TestMorphTo_MorphWithLoadsTheClassConfiguredRelations(t *testing.T) {
	tx := newRelationQuery(t)
	morphSurfaceSchema(t, tx)

	morphSurfaceCreateAuthor(t, tx, 1, "taylor")
	morphSurfaceCreatePost(t, tx, 1, "ok", false)
	morphSurfaceCreateVideo(t, tx, 1, "v1")
	morphSurfaceCreateComment(t, tx, 1, "morph_surface_post", 1)
	morphSurfaceCreateComment(t, tx, 2, "morph_surface_video", 1)

	found, err := tx.Query[morphSurfaceMorphWithComment]().With("Commentable").OrderBy("id", "asc").Get()
	require.NoError(t, err)
	require.Len(t, found, 2)

	post, ok := found[0].Commentable.(*morphSurfacePost)
	require.True(t, ok, "the first comment must resolve the Post type")
	require.NotNil(t, post.Author, "the Post type's morphWith list loads its author")
	assert.Equal(t, "taylor", post.Author.Name)

	video, ok := found[1].Commentable.(*morphSurfaceVideo)
	require.True(t, ok, "the second comment must resolve the Video type")
	assert.Nil(t, video.Author, "the unconfigured Video type still receives no author")
	assert.Equal(t, "v1", video.Title)
}

func TestMorphTo_MorphWithCountLoadsTheClassConfiguredCounts(t *testing.T) {
	tx := newRelationQuery(t)
	morphSurfaceSchema(t, tx)

	morphSurfaceCreatePost(t, tx, 1, "ok", false)
	morphSurfaceCreateVideo(t, tx, 1, "v1")
	morphSurfaceCreateNestedComment(t, tx, 1, 1, "first")
	morphSurfaceCreateNestedComment(t, tx, 2, 1, "second")
	morphSurfaceCreateComment(t, tx, 1, "morph_surface_post", 1)
	morphSurfaceCreateComment(t, tx, 2, "morph_surface_video", 1)

	found, err := tx.Query[morphSurfaceCountComment]().With("Commentable").OrderBy("id", "asc").Get()
	require.NoError(t, err)
	require.Len(t, found, 2)

	post, ok := found[0].Commentable.(*morphSurfacePost)
	require.True(t, ok, "the first comment must resolve the Post type")
	assert.Equal(t, 2, post.CommentsCount, "the Post type's morphWithCount counts its comments")

	video, ok := found[1].Commentable.(*morphSurfaceVideo)
	require.True(t, ok, "the second comment must resolve the Video type")
	assert.Zero(t, video.CommentsCount, "the unconfigured Video type receives no count column")
}

func TestMorphTo_ConstrainAppliesTheClassConstraintToItsTypeQuery(t *testing.T) {
	tx := newRelationQuery(t)
	morphSurfaceSchema(t, tx)

	morphSurfaceCreatePost(t, tx, 1, "ok", false)
	morphSurfaceCreatePost(t, tx, 2, "blocked", false)
	morphSurfaceCreateVideo(t, tx, 1, "v1")
	morphSurfaceCreateComment(t, tx, 1, "morph_surface_post", 1)
	morphSurfaceCreateComment(t, tx, 2, "morph_surface_post", 2)
	morphSurfaceCreateComment(t, tx, 3, "morph_surface_video", 1)

	found, err := tx.Query[morphSurfaceConstrainComment]().With("Commentable").OrderBy("id", "asc").Get()
	require.NoError(t, err)
	require.Len(t, found, 3)

	first, ok := found[0].Commentable.(*morphSurfacePost)
	require.True(t, ok)
	assert.Equal(t, "ok", first.Title)

	assert.Nil(t, found[1].Commentable, "the constrained-out post must not resolve")

	video, ok := found[2].Commentable.(*morphSurfaceVideo)
	require.True(t, ok)
	assert.Equal(t, "v1", video.Title, "the constraint applies to the Post type only")
}

// --- trashed family -------------------------------------------------------------

func TestMorphTo_DefaultReadExcludesSoftDeletedTargets(t *testing.T) {
	tx := newRelationQuery(t)
	morphSurfaceSchema(t, tx)

	morphSurfaceCreatePost(t, tx, 2, "ghost", true)
	morphSurfaceCreateComment(t, tx, 1, "morph_surface_post", 2)

	ghost := morphSurfaceComment{ID: 1, CommentableType: "morph_surface_post", CommentableID: 2}
	dest, err := tx.MorphTo[morphSurfacePost](&ghost, "Commentable").First()
	require.NoError(t, err)
	assert.Nil(t, dest, "the default object read excludes the soft-deleted target")
}

func TestMorphTo_WithTrashedResolvesSoftDeletedTargets(t *testing.T) {
	tx := newRelationQuery(t)
	morphSurfaceSchema(t, tx)

	morphSurfaceCreatePost(t, tx, 2, "ghost", true)
	morphSurfaceCreateComment(t, tx, 1, "morph_surface_post", 2)

	parent := morphSurfaceWithTrashedComment{ID: 1, CommentableType: "morph_surface_post", CommentableID: 2}
	require.NoError(t, tx.Query[morphSurfaceWithTrashedComment]().Load(&parent, "Commentable"))
	post, ok := parent.Commentable.(*morphSurfacePost)
	require.True(t, ok)
	assert.Equal(t, uint64(2), post.ID)
}

func TestMorphTo_OnlyTrashedResolvesOnlySoftDeletedTargets(t *testing.T) {
	tx := newRelationQuery(t)
	morphSurfaceSchema(t, tx)

	morphSurfaceCreatePost(t, tx, 1, "alive", false)
	morphSurfaceCreatePost(t, tx, 2, "ghost", true)
	morphSurfaceCreateComment(t, tx, 1, "morph_surface_post", 2)
	morphSurfaceCreateComment(t, tx, 2, "morph_surface_post", 1)

	ghostParent := morphSurfaceOnlyTrashedComment{ID: 1, CommentableType: "morph_surface_post", CommentableID: 2}
	require.NoError(t, tx.Query[morphSurfaceOnlyTrashedComment]().Load(&ghostParent, "Commentable"))
	post, ok := ghostParent.Commentable.(*morphSurfacePost)
	require.True(t, ok)
	assert.Equal(t, uint64(2), post.ID)

	liveParent := morphSurfaceOnlyTrashedComment{ID: 2, CommentableType: "morph_surface_post", CommentableID: 1}
	require.NoError(t, tx.Query[morphSurfaceOnlyTrashedComment]().Load(&liveParent, "Commentable"))
	assert.Nil(t, liveParent.Commentable)
}

func TestMorphTo_WithoutTrashedExcludesSoftDeletedTargetsOnTheEagerPath(t *testing.T) {
	tx := newRelationQuery(t)
	morphSurfaceSchema(t, tx)

	morphSurfaceCreatePost(t, tx, 1, "alive", false)
	morphSurfaceCreatePost(t, tx, 2, "ghost", true)
	morphSurfaceCreateComment(t, tx, 1, "morph_surface_post", 2)
	morphSurfaceCreateComment(t, tx, 2, "morph_surface_post", 1)

	found, err := tx.Query[morphSurfaceWithoutTrashedComment]().With("Commentable").OrderBy("id", "asc").Get()
	require.NoError(t, err)
	require.Len(t, found, 2)
	assert.Nil(t, found[0].Commentable, "the ghost target is excluded")

	post, ok := found[1].Commentable.(*morphSurfacePost)
	require.True(t, ok)
	assert.Equal(t, uint64(1), post.ID)
}

func TestMorphTo_WithTrashedIncludesSoftDeletedTargetsOnTheEagerPath(t *testing.T) {
	tx := newRelationQuery(t)
	morphSurfaceSchema(t, tx)

	morphSurfaceCreatePost(t, tx, 1, "alive", false)
	morphSurfaceCreatePost(t, tx, 2, "ghost", true)
	morphSurfaceCreateComment(t, tx, 1, "morph_surface_post", 2)
	morphSurfaceCreateComment(t, tx, 2, "morph_surface_post", 1)

	found, err := tx.Query[morphSurfaceWithTrashedComment]().With("Commentable").OrderBy("id", "asc").Get()
	require.NoError(t, err)
	require.Len(t, found, 2)

	ghost, ok := found[0].Commentable.(*morphSurfacePost)
	require.True(t, ok)
	assert.Equal(t, uint64(2), ghost.ID)

	alive, ok := found[1].Commentable.(*morphSurfacePost)
	require.True(t, ok)
	assert.Equal(t, uint64(1), alive.ID)
}

func TestMorphTo_ObjectChainTrashedScope(t *testing.T) {
	tx := newRelationQuery(t)
	morphSurfaceSchema(t, tx)

	morphSurfaceCreatePost(t, tx, 1, "alive", false)
	morphSurfaceCreatePost(t, tx, 2, "ghost", true)

	ghost := morphSurfaceComment{ID: 1, CommentableType: "morph_surface_post", CommentableID: 2}

	plain, err := tx.MorphTo[morphSurfacePost](&ghost, "Commentable").First()
	require.NoError(t, err)
	assert.Nil(t, plain, "the default chain read excludes the soft-deleted target")

	trashed, err := tx.MorphTo[morphSurfacePost](&ghost, "Commentable").WithTrashed().First()
	require.NoError(t, err)
	require.NotNil(t, trashed)
	assert.Equal(t, uint64(2), trashed.ID)

	only, err := tx.MorphTo[morphSurfacePost](&ghost, "Commentable").OnlyTrashed().First()
	require.NoError(t, err)
	require.NotNil(t, only)
	assert.Equal(t, uint64(2), only.ID)

	alive := morphSurfaceComment{ID: 2, CommentableType: "morph_surface_post", CommentableID: 1}
	live, err := tx.MorphTo[morphSurfacePost](&alive, "Commentable").OnlyTrashed().First()
	require.NoError(t, err)
	assert.Nil(t, live, "onlyTrashed leaves the live target out")
}

func TestMorphTo_MorphWithCollisionKeepsTheCallersNestedConstraint(t *testing.T) {
	tx := newRelationQuery(t)
	morphSurfaceSchema(t, tx)

	morphSurfaceCreateAuthor(t, tx, 1, "taylor")
	morphSurfaceCreatePost(t, tx, 1, "ok", false)
	morphSurfaceCreateComment(t, tx, 1, "morph_surface_post", 1)

	found, err := tx.Query[morphSurfaceMorphWithComment]().
		WithRel("Commentable.Author", func(q contractsorm.Query[morphSurfaceAuthor]) contractsorm.Query[morphSurfaceAuthor] {
			return q.Where("name", "nobody")
		}).OrderBy("id", "asc").Get()
	require.NoError(t, err)
	require.Len(t, found, 1)

	post, ok := found[0].Commentable.(*morphSurfacePost)
	require.True(t, ok, "the comment must resolve the Post type")
	assert.Nil(t, post.Author, "the caller's nested constraint survives the morphWith collision")
}
