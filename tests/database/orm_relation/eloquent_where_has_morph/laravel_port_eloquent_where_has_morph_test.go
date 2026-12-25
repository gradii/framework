package eloquent_where_has_morph

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasegorm "github.com/gradii/framework/database/gorm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
)

// This file ports Laravel's tests/Integration/Database/EloquentWhereHasMorphTest.php (12.x) onto
// the framework ORM: one Go test per Laravel test method, in corpus order, named
// TestEloquentWhereHasMorph_<method without the test prefix>, running against a real sqlite
// database.
//
// # Polymorphic class & morphMap mapping
//
// Laravel resolves unmapped morph_type strings via PHP's class_exists(Post::class). Go has no
// runtime class-string instantiation, so whmResetMorphMap() registers the corpus's two class-string
// identifiers as the baseline morph map (without MorphClass() overrides on the models). Calling
// morphmap.Register(map[string]any{"posts": &whmPost{}}) in the morphMap tests then remaps Post
// from whmPostClass to "posts" while leaving Video at whmVideoClass — reproducing
// `Relation::morphMap(['posts' => Post::class])` 1:1 for both explicit type lists and `'*'`
// auto-discovery.

const (
	whmPostClass  = "Illuminate\\Tests\\Integration\\Database\\EloquentWhereHasMorphTest\\Post"
	whmVideoClass = "Illuminate\\Tests\\Integration\\Database\\EloquentWhereHasMorphTest\\Video"
)

// --- models ------------------------------------------------------------------

// whmComment ports Illuminate\Tests\Integration\Database\EloquentWhereHasMorphTest\Comment.
type whmComment struct {
	databaseorm.SoftDeletes

	ID              uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Title           string  `gorm:"column:title" db:"title"`
	CommentableType *string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   *uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable               any `gorm:"-" db:"-"`
	CommentableWithConstraint any `gorm:"-" db:"-"`
	CommentableWithOwnerKey   any `gorm:"-" db:"-"`
}

func (whmComment) TableName() string { return "comments" }

func (whmComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable"},
		"CommentableWithConstraint": contractsorm.MorphTo{
			Name: "commentable",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Where("title", "bar")
			},
		},
		"CommentableWithOwnerKey": contractsorm.MorphTo{
			Name:     "commentable",
			OwnerKey: "slug",
		},
	}
}

// whmOwnerKeyComment addresses the altered `comments` schema in TestEloquentWhereHasMorph_WhereHasMorphWithOwnerKey
// where `commentable_id` is migrated to a nullable string column storing slug values such as "foo".
type whmOwnerKeyComment struct {
	databaseorm.SoftDeletes

	ID              uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Title           string  `gorm:"column:title" db:"title"`
	CommentableType *string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   *string `gorm:"column:commentable_id" db:"commentable_id"`

	CommentableWithOwnerKey any `gorm:"-" db:"-"`
}

func (whmOwnerKeyComment) TableName() string { return "comments" }

func (whmOwnerKeyComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"CommentableWithOwnerKey": contractsorm.MorphTo{
			Name:     "commentable",
			OwnerKey: "slug",
		},
	}
}

// whmSharedScopedModel is implemented by both whmPost and whmVideo to port the shared local scope
// `scopeSomeSharedModelScope($query)` exercised in TestEloquentWhereHasMorph_ModelScopesAreAccessible.
type whmSharedScopedModel interface {
	ScopeSomeSharedModelScope(query contractsorm.EngineQuery) contractsorm.EngineQuery
}

// whmPost ports Illuminate\Tests\Integration\Database\EloquentWhereHasMorphTest\Post (with SoftDeletes).
type whmPost struct {
	databaseorm.SoftDeletes

	ID    uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Title string  `gorm:"column:title" db:"title"`
	Slug  *string `gorm:"column:slug;->" db:"slug"`
}

func (whmPost) TableName() string { return "posts" }

func (whmPost) ScopeSomeSharedModelScope(query contractsorm.EngineQuery) contractsorm.EngineQuery {
	return query.Where("title", "=", "foo")
}

// whmVideo ports Illuminate\Tests\Integration\Database\EloquentWhereHasMorphTest\Video (no SoftDeletes).
type whmVideo struct {
	ID    uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Title string `gorm:"column:title" db:"title"`
}

func (whmVideo) TableName() string { return "videos" }

func (whmVideo) ScopeSomeSharedModelScope(query contractsorm.EngineQuery) contractsorm.EngineQuery {
	return query.Where("title", "=", "foo")
}

func whmResetMorphMap() {
	morphmap.Register(map[string]any{
		whmPostClass:  &whmPost{},
		whmVideoClass: &whmVideo{},
	})
}

// --- schema & seeding --------------------------------------------------------

// whmSetup mirrors EloquentWhereHasMorphTest::afterRefreshingDatabase():
//   - posts 1 ('foo'), 2 ('bar'), 3 ('baz', soft-deleted)
//   - videos 1 ('foo'), 2 ('bar'), 3 ('baz')
//   - comments 1..3 associated with posts 1..3, comments 4..6 associated with videos 1..3,
//     comments 7..8 associated with nil (null morph columns), all with title = 'foo'.
func whmSetup(t *testing.T) *contractsorm.Tx {
	t.Helper()

	whmResetMorphMap()
	t.Cleanup(whmResetMorphMap)

	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table posts (id integer primary key autoincrement, title varchar not null, deleted_at datetime null)`,
		`create table videos (id integer primary key autoincrement, title varchar not null)`,
		`create table comments (id integer primary key autoincrement, title varchar not null, commentable_type varchar null, commentable_id integer null, deleted_at datetime null)`,
		`create index comments_commentable_type_commentable_id_index on comments (commentable_type, commentable_id)`,
	)

	post1 := whmPost{Title: "foo"}
	post2 := whmPost{Title: "bar"}
	post3 := whmPost{Title: "baz"}
	require.NoError(t, tx.Query[whmPost]().Create(&post1))
	require.NoError(t, tx.Query[whmPost]().Create(&post2))
	require.NoError(t, tx.Query[whmPost]().Create(&post3))
	_, err := tx.Query[whmPost]().Delete(&post3)
	require.NoError(t, err)

	video1 := whmVideo{Title: "foo"}
	video2 := whmVideo{Title: "bar"}
	video3 := whmVideo{Title: "baz"}
	require.NoError(t, tx.Query[whmVideo]().Create(&video1))
	require.NoError(t, tx.Query[whmVideo]().Create(&video2))
	require.NoError(t, tx.Query[whmVideo]().Create(&video3))

	models := []any{&post1, &post2, &post3, &video1, &video2, &video3, nil, nil}
	for _, model := range models {
		comment := whmComment{Title: "foo"}
		require.NoError(t, cloneEngineQuery(t, tx).Related(&comment, "Commentable").(contractsorm.MorphToRelation).Associate(model))
		require.NotZero(t, comment.ID)
	}

	return tx
}

func whmCommentIDs(comments []whmComment) []uint64 {
	ids := make([]uint64, len(comments))
	for i, c := range comments {
		ids[i] = c.ID
	}
	return ids
}

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentWhereHasMorph_WhereHasMorph(t *testing.T) {
	tx := whmSetup(t)

	comments, err := tx.Query[whmComment]().
		WhereHasMorph("Commentable", []any{&whmPost{}, &whmVideo{}}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{1, 4}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_WhereHasMorphWithMorphMap(t *testing.T) {
	tx := whmSetup(t)

	morphmap.Register(map[string]any{"posts": &whmPost{}})
	defer whmResetMorphMap()

	_, err := tx.Query[whmComment]().
		Where("commentable_type", whmPostClass).
		Update("commentable_type", "posts")
	require.NoError(t, err)

	comments, err := tx.Query[whmComment]().
		WhereHasMorph("Commentable", []any{&whmPost{}, &whmVideo{}}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{1, 4}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_WhereHasMorphWithWildcard(t *testing.T) {
	tx := whmSetup(t)

	// Test newModelQuery() without global scopes: soft-deleting all Video comments must still
	// allow wildcard auto-discovery to discover the Video morph type.
	_, err := tx.Query[whmComment]().
		Where("commentable_type", whmVideoClass).
		Delete()
	require.NoError(t, err)

	comments, err := tx.Query[whmComment]().
		WithTrashed().
		WhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{1, 4}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_WhereHasMorphWithWildcardAndMorphMap(t *testing.T) {
	tx := whmSetup(t)

	morphmap.Register(map[string]any{"posts": &whmPost{}})
	defer whmResetMorphMap()

	_, err := tx.Query[whmComment]().
		Where("commentable_type", whmPostClass).
		Update("commentable_type", "posts")
	require.NoError(t, err)

	comments, err := tx.Query[whmComment]().
		WhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{1, 4}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_WhereHasMorphWithWildcardAndOnlyNullMorphTypes(t *testing.T) {
	tx := whmSetup(t)

	_, err := tx.Query[whmComment]().
		WhereNotNull("commentable_type").
		ForceDelete()
	require.NoError(t, err)

	comments, err := tx.Query[whmComment]().
		WhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Empty(t, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_WhereHasMorphWithRelationConstraint(t *testing.T) {
	tx := whmSetup(t)

	comments, err := tx.Query[whmComment]().
		WhereHasMorph("CommentableWithConstraint", []any{&whmVideo{}}, contractsorm.Rel[whmVideo](func(q contractsorm.Query[whmVideo]) contractsorm.Query[whmVideo] {
			return q.Where("title", "like", "ba%")
		})).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{5}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_WhereHasMorphWitDifferentConstraints(t *testing.T) {
	tx := whmSetup(t)

	comments, err := tx.Query[whmComment]().
		WhereHasMorph("Commentable", []any{&whmPost{}, &whmVideo{}}, func(q contractsorm.EngineQuery, morphType string) contractsorm.EngineQuery {
			if morphType == whmPostClass {
				q = q.Where("title", "foo")
			}
			if morphType == whmVideoClass {
				q = q.Where("title", "bar")
			}
			return q
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{1, 5}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_WhereHasMorphWithOwnerKey(t *testing.T) {
	tx := whmSetup(t)

	runRelationSchema(t, tx,
		`alter table posts add column slug varchar null`,
		`drop index comments_commentable_type_commentable_id_index`,
	)

	_, err := tx.Query[whmPost]().
		Where("id", 1).
		Update("slug", "foo")
	require.NoError(t, err)

	_, err = tx.Query[whmOwnerKeyComment]().
		Where("id", 1).
		Update("commentable_id", "foo")
	require.NoError(t, err)

	comments, err := tx.Query[whmOwnerKeyComment]().
		WhereHasMorph("CommentableWithOwnerKey", []any{&whmPost{}}, contractsorm.Rel[whmPost](func(q contractsorm.Query[whmPost]) contractsorm.Query[whmPost] {
			return q.Where("title", "foo")
		})).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	ids := make([]uint64, len(comments))
	for i, c := range comments {
		ids[i] = c.ID
	}
	assert.Equal(t, []uint64{1}, ids)
}

func TestEloquentWhereHasMorph_HasMorph(t *testing.T) {
	tx := whmSetup(t)

	comments, err := tx.Query[whmComment]().
		HasMorph("Commentable", []any{&whmPost{}}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{1, 2}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_OrHasMorph(t *testing.T) {
	tx := whmSetup(t)

	comments, err := tx.Query[whmComment]().
		Where("id", 1).
		OrHasMorph("Commentable", []any{&whmVideo{}}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{1, 4, 5, 6}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_DoesntHaveMorph(t *testing.T) {
	tx := whmSetup(t)

	comments, err := tx.Query[whmComment]().
		DoesntHaveMorph("Commentable", []any{&whmPost{}}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{3}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_OrDoesntHaveMorph(t *testing.T) {
	tx := whmSetup(t)

	comments, err := tx.Query[whmComment]().
		Where("id", 1).
		OrDoesntHaveMorph("Commentable", []any{&whmPost{}}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{1, 3}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_OrWhereHasMorph(t *testing.T) {
	tx := whmSetup(t)

	comments, err := tx.Query[whmComment]().
		Where("id", 1).
		OrWhereHasMorph("Commentable", []any{&whmVideo{}}, contractsorm.Rel[whmVideo](func(q contractsorm.Query[whmVideo]) contractsorm.Query[whmVideo] {
			return q.Where("title", "foo")
		})).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{1, 4}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_OrWhereHasMorphWithWildcardAndOnlyNullMorphTypes(t *testing.T) {
	tx := whmSetup(t)

	_, err := tx.Query[whmComment]().
		WhereNotNull("commentable_type").
		ForceDelete()
	require.NoError(t, err)

	comments, err := tx.Query[whmComment]().
		Where("id", 7).
		OrWhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{7}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_WhereDoesntHaveMorph(t *testing.T) {
	tx := whmSetup(t)

	comments, err := tx.Query[whmComment]().
		WhereDoesntHaveMorph("Commentable", []any{&whmPost{}}, contractsorm.Rel[whmPost](func(q contractsorm.Query[whmPost]) contractsorm.Query[whmPost] {
			return q.Where("title", "foo")
		})).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{2, 3}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_WhereDoesntHaveMorphWithWildcardAndOnlyNullMorphTypes(t *testing.T) {
	tx := whmSetup(t)

	_, err := tx.Query[whmComment]().
		WhereNotNull("commentable_type").
		ForceDelete()
	require.NoError(t, err)

	comments, err := tx.Query[whmComment]().
		WhereDoesntHaveMorph("Commentable", []any{}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("title", "foo")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{7, 8}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_OrWhereDoesntHaveMorph(t *testing.T) {
	tx := whmSetup(t)

	comments, err := tx.Query[whmComment]().
		Where("id", 1).
		OrWhereDoesntHaveMorph("Commentable", []any{&whmPost{}}, contractsorm.Rel[whmPost](func(q contractsorm.Query[whmPost]) contractsorm.Query[whmPost] {
			return q.Where("title", "foo")
		})).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{1, 2, 3}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_ModelScopesAreAccessible(t *testing.T) {
	tx := whmSetup(t)

	// Verify each per-type subquery builder carries the concrete target model (*whmPost / *whmVideo)
	// so its shared local scope method (ScopeSomeSharedModelScope) is accessible via q.Scopes(...).
	comments, err := tx.Query[whmComment]().
		WhereHasMorph("Commentable", []any{&whmPost{}, &whmVideo{}}, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			ob, ok := q.(*databasegorm.OrmBuilder)
			require.True(t, ok)
			scopedModel, ok := ob.GetModel().(whmSharedScopedModel)
			require.True(t, ok, "subquery builder must carry the concrete related model implementing ScopeSomeSharedModelScope")
			return q.Scopes(scopedModel.ScopeSomeSharedModelScope)
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{1, 4}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_WhereDoesntHaveMorphWithNullableMorph(t *testing.T) {
	tx := whmSetup(t)

	comments, err := tx.Query[whmComment]().
		WhereDoesntHaveMorph("Commentable", []any{"*"}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Equal(t, []uint64{3, 7, 8}, whmCommentIDs(comments))
}

func TestEloquentWhereHasMorph_WhereDoesntHaveMorphWithNullableMorphAndAdditionalWhereIsLogicallyGrouped(t *testing.T) {
	tx := whmSetup(t)

	commentsWhereFirst, err := tx.Query[whmComment]().
		WhereNot("title", "foo").
		WhereDoesntHaveMorph("Commentable", []any{"*"}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	commentsWhereLast, err := tx.Query[whmComment]().
		WhereDoesntHaveMorph("Commentable", []any{"*"}).
		WhereNot("title", "foo").
		OrderBy("id").
		Get()
	require.NoError(t, err)

	assert.Len(t, commentsWhereFirst, 0)
	assert.Len(t, commentsWhereLast, 0)
}
