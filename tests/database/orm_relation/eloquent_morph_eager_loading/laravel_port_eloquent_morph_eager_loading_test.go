package eloquent_morph_eager_loading

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
)

// This file ports Laravel's tests/Integration/Database/EloquentMorphEagerLoadingTest.php (12.x)
// onto the framework ORM: one Go test per Laravel test method, in corpus order, running against a
// real sqlite database.

const (
	emelUserClass  = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphEagerLoadingTest\\User"
	emelPostClass  = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphEagerLoadingTest\\Post"
	emelVideoClass = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphEagerLoadingTest\\Video"
)

// --- models ------------------------------------------------------------------

type emelUser struct {
	databaseorm.SoftDeletes

	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
}

func (emelUser) TableName() string { return "users" }

// emelPost ports Post (`protected $primaryKey = 'post_id'`).
type emelPost struct {
	PostID uint64 `gorm:"column:post_id;primaryKey;autoIncrement" db:"post_id"`
	UserID uint64 `gorm:"column:user_id" db:"user_id"`

	User *emelUser `gorm:"-" db:"-"`
}

func (emelPost) TableName() string { return "posts" }

func (emelPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"User": contractsorm.BelongsTo{Related: &emelUser{}, ForeignKey: "user_id", OwnerKey: "id"},
	}
}

// emelVideo ports Video (`protected $primaryKey = 'video_id'`).
type emelVideo struct {
	VideoID uint64 `gorm:"column:video_id;primaryKey;autoIncrement" db:"video_id"`
}

func (emelVideo) TableName() string { return "videos" }

// emelAction ports Action (`$this->morphTo()->withTrashed()`).
type emelAction struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	TargetType string `gorm:"column:target_type" db:"target_type"`
	TargetID   uint64 `gorm:"column:target_id" db:"target_id"`

	Target any `gorm:"-" db:"-"`
}

func (emelAction) TableName() string { return "actions" }

func (emelAction) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Target": contractsorm.MorphTo{
			Name:        "target",
			WithTrashed: true,
		},
	}
}

// emelComment ports Comment configured with MorphWith([Post::class => ['user']]).
type emelComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (emelComment) TableName() string { return "comments" }

func (emelComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name:      "commentable",
			MorphWith: map[string][]string{emelPostClass: {"User"}},
		},
	}
}

// emelPlainComment shares the comments table without declaring MorphWith on MorphTo, so
// Query.LoadMorph can be exercised with a single string relation spec per morph type without
// MorphTo pre-loading Post.User.
type emelPlainComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (emelPlainComment) TableName() string { return "comments" }

func (emelPlainComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable"},
	}
}

// --- schema & seeding --------------------------------------------------------

func emelSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	morphmap.Reset()
	morphmap.Register(map[string]any{
		emelUserClass:  &emelUser{},
		emelPostClass:  &emelPost{},
		emelVideoClass: &emelVideo{},
	})
	t.Cleanup(morphmap.Reset)

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement, deleted_at datetime null)`,
		`create table posts (post_id integer primary key autoincrement, user_id integer not null)`,
		`create table videos (video_id integer primary key autoincrement)`,
		`create table actions (id integer primary key autoincrement, target_type varchar not null, target_id integer not null)`,
		`create table comments (id integer primary key autoincrement, commentable_type varchar not null, commentable_id integer not null)`,
	)

	user := emelUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	user2 := emelUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user2))
	_, err := cloneRelationQuery(t, query).Delete(&user2)
	require.NoError(t, err)

	post := emelPost{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&post, "User").(contractsorm.BelongsToRelation).Associate(&user))

	video := emelVideo{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&video))

	comment1 := emelComment{CommentableType: emelPostClass, CommentableID: post.PostID}
	require.NoError(t, cloneRelationQuery(t, query).Create(&comment1))

	comment2 := emelComment{CommentableType: emelVideoClass, CommentableID: video.VideoID}
	require.NoError(t, cloneRelationQuery(t, query).Create(&comment2))

	action1 := emelAction{TargetType: emelVideoClass, TargetID: video.VideoID}
	require.NoError(t, cloneRelationQuery(t, query).Create(&action1))

	action2 := emelAction{TargetType: emelUserClass, TargetID: user2.ID}
	require.NoError(t, cloneRelationQuery(t, query).Create(&action2))

	return query
}

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentMorphEagerLoading_WithMorphLoading(t *testing.T) {
	query := emelSetup(t)

	var comments []emelComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emelComment{}).
		With("Commentable").
		OrderBy("id").
		Get(&comments))

	require.Len(t, comments, 2)
	require.NotNil(t, comments[0].Commentable)
	post, ok := comments[0].Commentable.(*emelPost)
	require.True(t, ok, "comments[0].Commentable must be *emelPost")
	assert.NotNil(t, post.User, "Post.User must be eager-loaded via MorphWith")

	require.NotNil(t, comments[1].Commentable)
	_, ok = comments[1].Commentable.(*emelVideo)
	assert.True(t, ok, "comments[1].Commentable must be *emelVideo")
}

func TestEloquentMorphEagerLoading_WithMorphLoadingWithSingleRelation(t *testing.T) {
	query := emelSetup(t)

	// 1. Eager With("Commentable") using MorphTo.MorphWith with a single relation entry.
	eagerCtx := databasedb.EnableQueryLog(context.Background())
	eagerLogged := cloneRelationQuery(t, query).(contractsorm.QueryWithContext).WithContext(eagerCtx)

	var comments []emelComment
	require.NoError(t, eagerLogged.Model(&emelComment{}).
		With("Commentable").
		OrderBy("id").
		Get(&comments))

	eagerLogs := databasedb.GetQueryLog(eagerCtx)
	assert.Len(t, eagerLogs, 4, "eager MorphWith must execute 4 queries (comments, posts, users, videos)")

	require.Len(t, comments, 2)
	require.NotNil(t, comments[0].Commentable)
	post, ok := comments[0].Commentable.(*emelPost)
	require.True(t, ok, "comments[0].Commentable must be *emelPost")
	assert.NotNil(t, post.User, "Post.User must be eager-loaded via MorphWith")

	require.NotNil(t, comments[1].Commentable)
	_, ok = comments[1].Commentable.(*emelVideo)
	assert.True(t, ok, "comments[1].Commentable must be *emelVideo")

	// 2. Query.LoadMorph passing a single string relation name (not a slice) per morph type,
	// directly mirroring Laravel's `[Post::class => 'user']` scalar syntax.
	var freshComments []emelPlainComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emelPlainComment{}).
		OrderBy("id").
		Get(&freshComments))
	require.Len(t, freshComments, 2)

	loadCtx := databasedb.EnableQueryLog(context.Background())
	loadLogged := cloneRelationQuery(t, query).(contractsorm.QueryWithContext).WithContext(loadCtx)
	require.NoError(t, loadLogged.LoadMorph(&freshComments, "Commentable", map[string]any{
		emelPostClass: "User",
	}))

	loadLogs := databasedb.GetQueryLog(loadCtx)
	assert.Len(t, loadLogs, 3, "LoadMorph on unloaded comments must execute 3 queries (posts, videos, users)")

	require.NotNil(t, freshComments[0].Commentable)
	loadedPost, ok := freshComments[0].Commentable.(*emelPost)
	require.True(t, ok, "freshComments[0].Commentable must be *emelPost")
	assert.NotNil(t, loadedPost.User, "Post.User must be loaded via single-string LoadMorph")

	require.NotNil(t, freshComments[1].Commentable)
	_, ok = freshComments[1].Commentable.(*emelVideo)
	assert.True(t, ok, "freshComments[1].Commentable must be *emelVideo")
}

func TestEloquentMorphEagerLoading_MorphLoadingMixedWithTrashedRelations(t *testing.T) {
	query := emelSetup(t)

	var actions []emelAction
	require.NoError(t, cloneRelationQuery(t, query).Model(&emelAction{}).
		With("Target").
		OrderBy("id").
		Get(&actions))

	require.Len(t, actions, 2)
	require.NotNil(t, actions[0].Target)
	_, ok := actions[0].Target.(*emelVideo)
	assert.True(t, ok, "actions[0].Target must be *emelVideo")

	require.NotNil(t, actions[1].Target)
	_, ok = actions[1].Target.(*emelUser)
	assert.True(t, ok, "actions[1].Target must be soft-deleted *emelUser via MorphTo.WithTrashed")
}

func TestEloquentMorphEagerLoading_MorphWithTrashedRelationLazyLoading(t *testing.T) {
	query := emelSetup(t)

	deletedUser := emelUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&deletedUser))
	_, err := cloneRelationQuery(t, query).Delete(&deletedUser)
	require.NoError(t, err)

	action := emelAction{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&action, "Target").(contractsorm.MorphToRelation).Associate(&deletedUser))
	action.Target = &deletedUser

	_, ok := action.Target.(*emelUser)
	require.True(t, ok)

	// Equivalent to $action->unsetRelation('target') followed by lazy-loading $action->target.
	action.Target = nil
	require.NoError(t, cloneRelationQuery(t, query).Load(&action, "Target"))

	loadedUser, ok := action.Target.(*emelUser)
	require.True(t, ok, "Load must resolve soft-deleted *emelUser when MorphTo declares WithTrashed: true")
	assert.Equal(t, deletedUser.ID, loadedUser.ID)
}
