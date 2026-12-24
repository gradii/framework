package eloquent_lazy_eager_loading

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
)

// This file ports three upstream Laravel 12.x integration suites onto Query.Load and
// Query.LoadMissing against a real sqlite database:
//   1. tests/Integration/Database/EloquentLazyEagerLoadingTest.php (1 test)
//   2. tests/Integration/Database/EloquentModelLoadMissingTest.php (2 tests)
//   3. tests/Integration/Database/EloquentCollectionLoadMissingTest.php (11 tests)

func lazyWithQueryLog(t *testing.T, query contractsorm.Query) (contractsorm.Query, context.Context) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())
	withCtx, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must implement QueryWithContext")

	return withCtx.WithContext(ctx), ctx
}

// =============================================================================
// 1. EloquentLazyEagerLoadingTest.php
// =============================================================================

type lelModel1 struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`

	Twos   []*lelModel2 `gorm:"-" db:"-"`
	Threes []*lelModel3 `gorm:"-" db:"-"`
}

func (lelModel1) TableName() string { return "one" }

func (lelModel1) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Twos":   contractsorm.HasMany{Related: &lelModel2{}, ForeignKey: "one_id", LocalKey: "id"},
		"Threes": contractsorm.HasMany{Related: &lelModel3{}, ForeignKey: "one_id", LocalKey: "id"},
	}
}

type lelModel2 struct {
	ID    uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	OneID uint64 `gorm:"column:one_id" db:"one_id"`

	One *lelModel1 `gorm:"-" db:"-"`
}

func (lelModel2) TableName() string { return "two" }

func (lelModel2) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"One": contractsorm.BelongsTo{Related: &lelModel1{}, ForeignKey: "one_id", OwnerKey: "id"},
	}
}

type lelModel3 struct {
	ID    uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	OneID uint64 `gorm:"column:one_id" db:"one_id"`

	One *lelModel1 `gorm:"-" db:"-"`
}

func (lelModel3) TableName() string { return "three" }

func (lelModel3) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"One": contractsorm.BelongsTo{Related: &lelModel1{}, ForeignKey: "one_id", OwnerKey: "id"},
	}
}

func TestEloquentLazyEagerLoading_ItBasic(t *testing.T) {
	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table one (id integer primary key autoincrement)`,
		`create table two (id integer primary key autoincrement, one_id integer not null)`,
		`create table three (id integer primary key autoincrement, one_id integer not null)`,
	)

	one := lelModel1{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&one))

	two := lelModel2{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&one, "Twos").Create(&two))

	three := lelModel3{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&one, "Threes").Create(&three))

	// Model1 carries protected $with = ['twos'] in PHP, so finding it eager-loads Twos while
	// leaving Threes unloaded. Use a bounded context so a connection-pool leak in Find+With fails
	// promptly instead of hanging for the full test binary timeout.
	findCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	findQuery := cloneRelationQuery(t, query).(contractsorm.QueryWithContext).WithContext(findCtx)

	var model lelModel1
	require.NoError(t, findQuery.With("Twos").Find(&model, one.ID))

	assert.NotNil(t, model.Twos)
	assert.Len(t, model.Twos, 1)
	assert.Nil(t, model.Threes)

	logged, ctx := lazyWithQueryLog(t, query)
	require.NoError(t, logged.Load(&model, "Threes"))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 1)
	assert.NotNil(t, model.Threes)
	assert.Len(t, model.Threes, 1)
	assert.Len(t, model.Twos, 1)
}

// =============================================================================
// 2. EloquentModelLoadMissingTest.php
// =============================================================================

type mlmUser struct {
	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name string `gorm:"column:name" db:"name"`
}

func (mlmUser) TableName() string { return "users" }

type mlmComment struct {
	ID       uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ParentID *uint64 `gorm:"column:parent_id" db:"parent_id"`
	PostID   uint64  `gorm:"column:post_id" db:"post_id"`
	Content  *string `gorm:"column:content" db:"content"`

	Parent        *mlmComment `gorm:"-" db:"-"`
	MentionsUsers []*mlmUser  `gorm:"-" db:"-"`
}

func (mlmComment) TableName() string { return "comments" }

func (mlmComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Parent": contractsorm.BelongsTo{Related: &mlmComment{}, ForeignKey: "parent_id", OwnerKey: "id"},
		"MentionsUsers": contractsorm.Many2Many{
			Related:         &mlmUser{},
			Table:           "comment_mentions_users",
			ForeignPivotKey: "comment_id",
			RelatedPivotKey: "user_id",
			ParentKey:       "id",
			RelatedKey:      "id",
		},
	}
}

type mlmPost struct {
	ID             uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	FirstCommentID *uint64 `gorm:"column:first_comment_id" db:"first_comment_id"`
	Content        *string `gorm:"column:content" db:"content"`

	Comments     []*mlmComment `gorm:"-" db:"-"`
	FirstComment *mlmComment   `gorm:"-" db:"-"`
}

func (mlmPost) TableName() string { return "posts" }

func (mlmPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Comments":     contractsorm.HasMany{Related: &mlmComment{}, ForeignKey: "post_id", LocalKey: "id"},
		"FirstComment": contractsorm.BelongsTo{Related: &mlmComment{}, ForeignKey: "first_comment_id", OwnerKey: "id"},
	}
}

func mlmSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement, name varchar not null)`,
		`create table comment_mentions_users (comment_id integer not null, user_id integer not null)`,
		`create table posts (id integer primary key autoincrement, first_comment_id integer null, content varchar null)`,
		`create table comments (id integer primary key autoincrement, parent_id integer null, post_id integer not null, content varchar null)`,
	)

	post := mlmPost{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&post))

	hello := "Hello <u:1> <u:2>"
	c1 := mlmComment{ParentID: nil, PostID: 1, Content: &hello}
	require.NoError(t, cloneRelationQuery(t, query).Create(&c1))

	parentID := uint64(1)
	c2 := mlmComment{ParentID: &parentID, PostID: 1}
	require.NoError(t, cloneRelationQuery(t, query).Create(&c2))

	u1 := mlmUser{Name: "Taylor"}
	u2 := mlmUser{Name: "Otwell"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&u1))
	require.NoError(t, cloneRelationQuery(t, query).Create(&u2))

	var firstComment mlmComment
	require.NoError(t, cloneRelationQuery(t, query).OrderBy("id").First(&firstComment))
	require.NoError(t, cloneRelationQuery(t, query).Related(&firstComment, "MentionsUsers").(contractsorm.BelongsToManyRelation).Attach([]any{1, 2}))

	var firstPost mlmPost
	require.NoError(t, cloneRelationQuery(t, query).OrderBy("id").First(&firstPost))
	_, err := cloneRelationQuery(t, query).Model(&firstPost).Where("id", firstPost.ID).Update("first_comment_id", 1)
	require.NoError(t, err)

	return query
}

func TestEloquentModelLoadMissing_LoadMissing(t *testing.T) {
	query := mlmSetup(t)

	var post mlmPost
	require.NoError(t, cloneRelationQuery(t, query).With("Comments").OrderBy("id").First(&post))
	require.Len(t, post.Comments, 2)

	logged, ctx := lazyWithQueryLog(t, query)
	require.NoError(t, logged.LoadMissing(&post, "Comments.Parent"))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 1, "Comments is already loaded, so only Parent must be queried")
	assert.Nil(t, post.Comments[0].Parent)
	if assert.NotNil(t, post.Comments[1].Parent) {
		assert.Equal(t, uint64(1), post.Comments[1].Parent.ID)
	}
}

func TestEloquentModelLoadMissing_LoadMissingNoUnnecessaryAttributeMutatorAccess(t *testing.T) {
	query := mlmSetup(t)

	var posts []mlmPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&mlmPost{}).Get(&posts))
	require.Len(t, posts, 1)

	logged, ctx := lazyWithQueryLog(t, query)
	require.NoError(t, logged.LoadMissing(&posts, "FirstComment.Parent"))

	// FirstComment resolves to Comment 1 whose parent_id is NULL, so only 1 query (loading
	// FirstComment) executes and Parent short-circuits on empty FK keys with 0 queries.
	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 1)
	if assert.NotNil(t, posts[0].FirstComment) {
		assert.Equal(t, uint64(1), posts[0].FirstComment.ID)
		assert.Nil(t, posts[0].FirstComment.Parent)
	}
}

// =============================================================================
// 3. EloquentCollectionLoadMissingTest.php
// =============================================================================

type clmUser struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`

	Posts []*clmPost `gorm:"-" db:"-"`
}

func (clmUser) TableName() string { return "users" }

func (clmUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{Related: &clmPost{}, ForeignKey: "user_id", LocalKey: "id"},
	}
}

type clmPost struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID uint64 `gorm:"column:user_id" db:"user_id"`

	Comments     []*clmComment    `gorm:"-" db:"-"`
	User         *clmUser         `gorm:"-" db:"-"`
	PostRelation *clmPostRelation `gorm:"-" db:"-"`
}

func (clmPost) TableName() string { return "posts" }

func (clmPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Comments":     contractsorm.HasMany{Related: &clmComment{}, ForeignKey: "post_id", LocalKey: "id"},
		"User":         contractsorm.BelongsTo{Related: &clmUser{}, ForeignKey: "user_id", OwnerKey: "id"},
		"PostRelation": contractsorm.HasOne{Related: &clmPostRelation{}, ForeignKey: "post_id", LocalKey: "id"},
	}
}

type clmComment struct {
	ID       uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ParentID *uint64 `gorm:"column:parent_id" db:"parent_id"`
	PostID   *uint64 `gorm:"column:post_id" db:"post_id"`

	Parent    *clmComment    `gorm:"-" db:"-"`
	Revisions []*clmRevision `gorm:"-" db:"-"`
}

func (clmComment) TableName() string { return "comments" }

func (clmComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Parent":    contractsorm.BelongsTo{Related: &clmComment{}, ForeignKey: "parent_id", OwnerKey: "id"},
		"Revisions": contractsorm.HasMany{Related: &clmRevision{}, ForeignKey: "comment_id", LocalKey: "id"},
	}
}

type clmRevision struct {
	ID        *uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentID uint64  `gorm:"column:comment_id" db:"comment_id"`
}

func (clmRevision) TableName() string { return "revisions" }

type clmPostRelation struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	PostID uint64 `gorm:"column:post_id" db:"post_id"`

	PostSubRelations []*clmPostSubRelation `gorm:"-" db:"-"`
}

func (clmPostRelation) TableName() string { return "post_relations" }

func (clmPostRelation) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"PostSubRelations": contractsorm.HasMany{Related: &clmPostSubRelation{}, ForeignKey: "post_relation_id", LocalKey: "id"},
	}
}

type clmPostSubRelation struct {
	ID             uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	PostRelationID uint64 `gorm:"column:post_relation_id" db:"post_relation_id"`

	PostSubSubRelations []*clmPostSubSubRelation `gorm:"-" db:"-"`
}

func (clmPostSubRelation) TableName() string { return "post_sub_relations" }

func (clmPostSubRelation) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"PostSubSubRelations": contractsorm.HasMany{Related: &clmPostSubSubRelation{}, ForeignKey: "post_sub_relation_id", LocalKey: "id"},
	}
}

type clmPostSubSubRelation struct {
	ID                uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	PostSubRelationID uint64 `gorm:"column:post_sub_relation_id" db:"post_sub_relation_id"`
}

func (clmPostSubSubRelation) TableName() string { return "post_sub_sub_relations" }

func clmUintPtr(v uint64) *uint64 { return &v }

// clmSetup mirrors EloquentCollectionLoadMissingTest::afterRefreshingDatabase().
func clmSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement)`,
		`create table posts (id integer primary key autoincrement, user_id integer not null)`,
		`create table comments (id integer primary key autoincrement, parent_id integer null, post_id integer not null)`,
		`create table revisions (id integer primary key autoincrement, comment_id integer not null)`,
		`create table post_relations (id integer primary key autoincrement, post_id integer not null)`,
		`create table post_sub_relations (id integer primary key autoincrement, post_relation_id integer not null)`,
		`create table post_sub_sub_relations (id integer primary key autoincrement, post_sub_relation_id integer not null)`,
	)

	user := clmUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	p1 := clmPost{UserID: 1}
	p2 := clmPost{UserID: 1}
	require.NoError(t, cloneRelationQuery(t, query).Create(&p1))
	require.NoError(t, cloneRelationQuery(t, query).Create(&p2))

	c1 := clmComment{ParentID: nil, PostID: clmUintPtr(1)}
	c2 := clmComment{ParentID: clmUintPtr(1), PostID: clmUintPtr(1)}
	c3 := clmComment{ParentID: clmUintPtr(2), PostID: clmUintPtr(1)}
	require.NoError(t, cloneRelationQuery(t, query).Create(&c1))
	require.NoError(t, cloneRelationQuery(t, query).Create(&c2))
	require.NoError(t, cloneRelationQuery(t, query).Create(&c3))

	rev := clmRevision{CommentID: 1}
	require.NoError(t, cloneRelationQuery(t, query).Create(&rev))

	pr := clmPostRelation{PostID: 2}
	require.NoError(t, cloneRelationQuery(t, query).Create(&pr))

	psr := clmPostSubRelation{PostRelationID: 1}
	require.NoError(t, cloneRelationQuery(t, query).Create(&psr))

	pssr := clmPostSubSubRelation{PostSubRelationID: 1}
	require.NoError(t, cloneRelationQuery(t, query).Create(&pssr))

	return query
}

func TestEloquentCollectionLoadMissing_LoadMissing(t *testing.T) {
	query := clmSetup(t)

	var posts []clmPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&clmPost{}).With("Comments", "User").OrderBy("id").Get(&posts))
	require.Len(t, posts, 2)

	logged, ctx := lazyWithQueryLog(t, query)
	require.NoError(t, logged.LoadMissing(&posts, "Comments.Parent.Revisions:revisions.comment_id", "User:id"))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 2, "Comments and User are already loaded; only Parent and Revisions must run")
	require.Len(t, posts[0].Comments, 3)
	assert.Nil(t, posts[0].Comments[0].Parent)
	if assert.NotNil(t, posts[0].Comments[1].Parent) {
		if assert.NotEmpty(t, posts[0].Comments[1].Parent.Revisions) {
			assert.Nil(t, posts[0].Comments[1].Parent.Revisions[0].ID, "id must not be hydrated when pruned to revisions.comment_id")
		}
	}
}

func TestEloquentCollectionLoadMissing_LoadMissingWithClosure(t *testing.T) {
	query := clmSetup(t)

	var posts []clmPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&clmPost{}).With("Comments").OrderBy("id").Get(&posts))
	require.Len(t, posts, 2)

	logged, ctx := lazyWithQueryLog(t, query)
	require.NoError(t, logged.LoadMissing(&posts, "Comments.Parent", func(q contractsorm.Query) contractsorm.Query {
		return q.Select("id")
	}))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 1)
	require.Len(t, posts[0].Comments, 3)
	assert.Nil(t, posts[0].Comments[0].Parent)
	if assert.NotNil(t, posts[0].Comments[1].Parent) {
		assert.Equal(t, uint64(1), posts[0].Comments[1].Parent.ID)
		assert.Nil(t, posts[0].Comments[1].Parent.PostID, "post_id must not be hydrated when closure selects only id")
	}
}

func TestEloquentCollectionLoadMissing_LoadMissingWithDuplicateRelationName(t *testing.T) {
	query := clmSetup(t)

	var posts []clmPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&clmPost{}).With("Comments").OrderBy("id").Get(&posts))
	require.Len(t, posts, 2)

	logged, ctx := lazyWithQueryLog(t, query)
	require.NoError(t, logged.LoadMissing(&posts, "Comments.Parent.Parent"))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 2)
	require.Len(t, posts[0].Comments, 3)
	assert.Nil(t, posts[0].Comments[0].Parent)
	if assert.NotNil(t, posts[0].Comments[1].Parent) {
		assert.Nil(t, posts[0].Comments[1].Parent.Parent)
	}
	if assert.NotNil(t, posts[0].Comments[2].Parent) {
		if assert.NotNil(t, posts[0].Comments[2].Parent.Parent) {
			assert.Equal(t, uint64(1), posts[0].Comments[2].Parent.Parent.ID)
		}
	}
}

func TestEloquentCollectionLoadMissing_LoadMissingWithoutInitialLoad(t *testing.T) {
	query := clmSetup(t)

	var user clmUser
	require.NoError(t, cloneRelationQuery(t, query).OrderBy("id").First(&user))
	require.NoError(t, cloneRelationQuery(t, query).LoadMissing(&user, "Posts.PostRelation.PostSubRelations.PostSubSubRelations"))

	require.Len(t, user.Posts, 2)
	assert.Nil(t, user.Posts[0].PostRelation)
	require.NotNil(t, user.Posts[1].PostRelation)
	require.Len(t, user.Posts[1].PostRelation.PostSubRelations, 1)
	require.NotNil(t, user.Posts[1].PostRelation.PostSubRelations[0])
	require.Len(t, user.Posts[1].PostRelation.PostSubRelations[0].PostSubSubRelations, 1)
	require.NotNil(t, user.Posts[1].PostRelation.PostSubRelations[0].PostSubSubRelations[0])
}

func TestEloquentCollectionLoadMissing_LoadMissingWithNestedArraySyntax(t *testing.T) {
	query := clmSetup(t)

	var posts []clmPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&clmPost{}).With("User").OrderBy("id").Get(&posts))
	require.Len(t, posts, 2)

	logged, ctx := lazyWithQueryLog(t, query)
	require.NoError(t, logged.LoadMissing(&posts, "User", map[string]any{
		"Comments": []string{"Parent"},
	}))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 2, "User is already loaded; Comments and Parent must each run 1 query")
	assert.NotNil(t, posts[0].User)
	if assert.NotEmpty(t, posts[0].Comments) {
		assert.Nil(t, posts[0].Comments[0].Parent)
		if len(posts[0].Comments) > 1 && assert.NotNil(t, posts[0].Comments[1].Parent) {
			assert.Equal(t, uint64(1), posts[0].Comments[1].Parent.ID)
		}
	}
}

func TestEloquentCollectionLoadMissing_LoadMissingWithMultipleDotNotationRelations(t *testing.T) {
	query := clmSetup(t)

	var posts []clmPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&clmPost{}).With("Comments").OrderBy("id").Get(&posts))
	require.Len(t, posts, 2)

	logged, ctx := lazyWithQueryLog(t, query)
	require.NoError(t, logged.LoadMissing(&posts, "Comments.Parent", "User.Posts"))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 3, "Comments is already loaded; Parent, User, and User.Posts must run 3 queries")
	if assert.NotEmpty(t, posts[0].Comments) && len(posts[0].Comments) > 1 {
		assert.NotNil(t, posts[0].Comments[1].Parent)
	}
	if assert.NotNil(t, posts[0].User) {
		assert.NotNil(t, posts[0].User.Posts)
		assert.Len(t, posts[0].User.Posts, 2)
	}
}

func TestEloquentCollectionLoadMissing_LoadMissingWithNestedArrayWithColon(t *testing.T) {
	query := clmSetup(t)

	var posts []clmPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&clmPost{}).With("Comments").OrderBy("id").Get(&posts))
	require.Len(t, posts, 2)

	logged, ctx := lazyWithQueryLog(t, query)
	require.NoError(t, logged.LoadMissing(&posts, "Comments", map[string]any{
		"Comments": []string{"Parent:id"},
	}))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 1)
	require.Len(t, posts[0].Comments, 3)
	assert.Nil(t, posts[0].Comments[0].Parent)
	if assert.NotNil(t, posts[0].Comments[1].Parent) {
		assert.Equal(t, uint64(1), posts[0].Comments[1].Parent.ID)
		assert.Nil(t, posts[0].Comments[1].Parent.PostID, "post_id must not be hydrated when pruned by Parent:id")
	}
}

func TestEloquentCollectionLoadMissing_LoadMissingWithNestedArray(t *testing.T) {
	query := clmSetup(t)

	var posts []*clmPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&clmPost{}).With("Comments").OrderBy("id").Get(&posts))
	require.Len(t, posts, 2)

	logged, ctx := lazyWithQueryLog(t, query)
	require.NoError(t, logged.LoadMissing(&posts, "Comments", map[string]any{
		"Comments": []string{"Parent"},
	}))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 1)
	require.Len(t, posts[0].Comments, 3)
	assert.Nil(t, posts[0].Comments[0].Parent)
	if assert.NotNil(t, posts[0].Comments[1].Parent) {
		assert.Equal(t, uint64(1), posts[0].Comments[1].Parent.ID)
	}
}

func TestEloquentCollectionLoadMissing_LoadMissingWithNestedArrayWithClosure(t *testing.T) {
	query := clmSetup(t)

	var posts []clmPost
	require.NoError(t, cloneRelationQuery(t, query).Model(&clmPost{}).With("Comments").OrderBy("id").Get(&posts))
	require.Len(t, posts, 2)

	logged, ctx := lazyWithQueryLog(t, query)
	require.NoError(t, logged.LoadMissing(&posts, "Comments", map[string]any{
		"Comments": map[string]any{
			"Parent": func(q contractsorm.Query) contractsorm.Query {
				return q.Select("id")
			},
		},
	}))

	logs := databasedb.GetQueryLog(ctx)
	assert.Len(t, logs, 1)
	require.Len(t, posts[0].Comments, 3)
	assert.Nil(t, posts[0].Comments[0].Parent)
	if assert.NotNil(t, posts[0].Comments[1].Parent) {
		assert.Equal(t, uint64(1), posts[0].Comments[1].Parent.ID)
		assert.Nil(t, posts[0].Comments[1].Parent.PostID, "post_id must not be hydrated when closure selects only id")
	}
}

func TestEloquentCollectionLoadMissing_LoadMissingWithMultipleNestedArrays(t *testing.T) {
	query := clmSetup(t)

	var users []*clmUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&clmUser{}).OrderBy("id").Get(&users))
	require.Len(t, users, 1)

	require.NoError(t, cloneRelationQuery(t, query).LoadMissing(&users, "Posts", map[string]any{
		"Posts": map[string]any{
			"PostRelation": map[string]any{
				"PostSubRelations": []string{"PostSubSubRelations"},
			},
		},
	}))

	user := users[0]
	require.Len(t, user.Posts, 2)
	assert.Nil(t, user.Posts[0].PostRelation)
	require.NotNil(t, user.Posts[1].PostRelation)
	require.Len(t, user.Posts[1].PostRelation.PostSubRelations, 1)
	require.NotNil(t, user.Posts[1].PostRelation.PostSubRelations[0])
	require.Len(t, user.Posts[1].PostRelation.PostSubRelations[0].PostSubSubRelations, 1)
	require.NotNil(t, user.Posts[1].PostRelation.PostSubRelations[0].PostSubSubRelations[0])
}

func TestEloquentCollectionLoadMissing_LoadMissingWithMultipleNestedArraysCombinedWithDotNotation(t *testing.T) {
	query := clmSetup(t)

	var users []clmUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&clmUser{}).OrderBy("id").Get(&users))
	require.Len(t, users, 1)

	require.NoError(t, cloneRelationQuery(t, query).LoadMissing(&users, "Posts", map[string]any{
		"Posts": map[string]any{
			"PostRelation": []string{"PostSubRelations.PostSubSubRelations"},
		},
	}))

	user := users[0]
	require.Len(t, user.Posts, 2)
	assert.Nil(t, user.Posts[0].PostRelation)
	require.NotNil(t, user.Posts[1].PostRelation)
	require.Len(t, user.Posts[1].PostRelation.PostSubRelations, 1)
	require.NotNil(t, user.Posts[1].PostRelation.PostSubRelations[0])
	require.Len(t, user.Posts[1].PostRelation.PostSubRelations[0].PostSubSubRelations, 1)
	require.NotNil(t, user.Posts[1].PostRelation.PostSubRelations[0].PostSubSubRelations[0])
}
