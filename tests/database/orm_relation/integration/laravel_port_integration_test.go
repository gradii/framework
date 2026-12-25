package integration

// This file ports Laravel's tests/Database/DatabaseEloquentIntegrationTest.php (12.x) onto the
// framework ORM: one Go test per applicable Laravel test method, named
// TestIntegration_<method without the test prefix>.

import (
	"context"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databasegorm "github.com/gradii/framework/database/gorm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	databasetypes "github.com/gradii/framework/database/types"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
	"github.com/gradii/framework/support/str"
)

// --- models --------------------------------------------------------------------

type integrationUser struct {
	ID        uint64           `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name      *string          `gorm:"column:name" db:"name"`
	Email     string           `gorm:"column:email" db:"email"`
	Birthday  *carbon.DateTime `gorm:"column:birthday" db:"birthday"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at" db:"created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at" db:"updated_at"`

	Friends        []*integrationUser     `gorm:"-"`
	Posts          []*integrationPost     `gorm:"-"`
	Post           *integrationPost       `gorm:"-"`
	PostWithPhotos *integrationPost       `gorm:"-"`
	Photos         []*integrationPhoto    `gorm:"-"`
	Pivot          integrationFriendPivot `gorm:"-"`
}

func (integrationUser) TableName() string { return "users" }

func (integrationUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Friends": contractsorm.Many2Many{Related: &integrationUser{}, Table: "friends", ForeignPivotKey: "user_id", RelatedPivotKey: "friend_id"},
		"FriendsOne": contractsorm.Many2Many{Related: &integrationUser{}, Table: "friends", ForeignPivotKey: "user_id", RelatedPivotKey: "friend_id", OnPivotQuery: func(q contractsorm.PivotQuery) contractsorm.PivotQuery {
			return q.Where("user_id", 1)
		}},
		"FriendsTwo": contractsorm.Many2Many{Related: &integrationUser{}, Table: "friends", ForeignPivotKey: "user_id", RelatedPivotKey: "friend_id", OnPivotQuery: func(q contractsorm.PivotQuery) contractsorm.PivotQuery {
			return q.Where("user_id", 2)
		}},
		"Posts":  contractsorm.HasMany{Related: &integrationPost{}, ForeignKey: "user_id"},
		"Post":   contractsorm.HasOne{Related: &integrationPost{}, ForeignKey: "user_id"},
		"Photos": contractsorm.MorphMany{Related: &integrationPhoto{}, Name: "imageable"},
		"PostWithPhotos": contractsorm.HasOne{
			Related:    &integrationPost{},
			ForeignKey: "user_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Join("photo", func(join contractsorm.EngineQuery) contractsorm.EngineQuery {
					return join.WhereColumn("photo.imageable_id", "post.id").
						Where("photo.imageable_type", "EloquentTestPost")
				})
			},
		},
		"integrationAchievements": contractsorm.Many2Many{Related: &integrationAchievement{}, Table: "eloquent_test_achievement_eloquent_test_user", ForeignPivotKey: "eloquent_test_user_id", RelatedPivotKey: "eloquent_test_achievement_id"},
	}
}

type integrationUniqueUser struct {
	ID         uint64           `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name       *string          `gorm:"column:name" db:"name"`
	ScreenName *string          `gorm:"column:screen_name" db:"screen_name"`
	Email      string           `gorm:"column:email" db:"email"`
	Birthday   *carbon.DateTime `gorm:"column:birthday" db:"birthday"`
	CreatedAt  *carbon.DateTime `gorm:"autoCreateTime;column:created_at" db:"created_at"`
	UpdatedAt  *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at" db:"updated_at"`
}

func (integrationUniqueUser) TableName() string { return "unique_users" }

type integrationAchievement struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Status *int64 `gorm:"column:status" db:"status"`
}

func (integrationAchievement) TableName() string { return "achievements" }

func (integrationAchievement) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"integrationUsers": contractsorm.Many2Many{Related: &integrationUser{}, Table: "eloquent_test_achievement_eloquent_test_user", ForeignPivotKey: "eloquent_test_achievement_id", RelatedPivotKey: "eloquent_test_user_id"},
	}
}

type integrationPost struct {
	ID        uint64           `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID    uint64           `gorm:"column:user_id" db:"user_id"`
	ParentID  uint64           `gorm:"column:parent_id" db:"parent_id"`
	Name      string           `gorm:"column:name" db:"name"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at" db:"created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at" db:"updated_at"`

	ChildPosts []*integrationPost  `gorm:"-"`
	ParentPost *integrationPost    `gorm:"-"`
	User       *integrationUser    `gorm:"-"`
	Photos     []*integrationPhoto `gorm:"-"`
	Tags       []*integrationTag   `gorm:"-"`
}

func (integrationPost) TableName() string { return "posts" }

func (integrationPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"ChildPosts": contractsorm.HasMany{Related: &integrationPost{}, ForeignKey: "parent_id"},
		"ParentPost": contractsorm.BelongsTo{Related: &integrationPost{}, ForeignKey: "parent_id"},
		"User":       contractsorm.BelongsTo{Related: &integrationUser{}, ForeignKey: "user_id"},
		"Photos":     contractsorm.MorphMany{Related: &integrationPhoto{}, Name: "imageable"},
		"Tags":       contractsorm.MorphToMany{Related: &integrationTag{}, Name: "taggable"},
	}
}

type integrationPhoto struct {
	ID            uint64           `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ImageableType string           `gorm:"column:imageable_type" db:"imageable_type"`
	ImageableID   uint64           `gorm:"column:imageable_id" db:"imageable_id"`
	Name          string           `gorm:"column:name" db:"name"`
	CreatedAt     *carbon.DateTime `gorm:"autoCreateTime;column:created_at" db:"created_at"`
	UpdatedAt     *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at" db:"updated_at"`

	Imageable any `gorm:"-"`
}

func (integrationPhoto) TableName() string { return "photos" }

func (integrationPhoto) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{"Imageable": contractsorm.MorphTo{Name: "imageable"}}
}

type integrationUserWithSpaceInColumnName struct {
	ID           uint64           `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name         *string          `gorm:"column:name" db:"name"`
	EmailAddress string           `gorm:"column:email address" db:"email address"`
	CreatedAt    *carbon.DateTime `gorm:"autoCreateTime;column:created_at" db:"created_at"`
	UpdatedAt    *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at" db:"updated_at"`
}

func (integrationUserWithSpaceInColumnName) TableName() string {
	return "users_with_space_in_column_name"
}

type integrationNonIncrementing struct {
	Name *string `gorm:"column:name" db:"name"`
}

func (integrationNonIncrementing) TableName() string { return "non_incrementing_users" }

type integrationNonIncrementingSecond struct {
	Name *string `gorm:"column:name" db:"name"`
}

func (integrationNonIncrementingSecond) TableName() string  { return "non_incrementing_users" }
func (integrationNonIncrementingSecond) Connection() string { return "second_connection" }

type integrationOrder struct {
	ID        uint64           `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ItemType  string           `gorm:"column:item_type" db:"item_type"`
	ItemID    uint64           `gorm:"column:item_id" db:"item_id"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at" db:"created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at" db:"updated_at"`

	Item any `gorm:"-"`
}

func (integrationOrder) TableName() string { return "test_orders" }

func (integrationOrder) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Item": contractsorm.MorphTo{Name: "item"},
	}
}

type integrationItem struct {
	ID        uint64           `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at" db:"created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at" db:"updated_at"`
}

func (integrationItem) TableName() string  { return "test_items" }
func (integrationItem) Connection() string { return "second_connection" }

type integrationZzIncr struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement"`
}

func (integrationZzIncr) TableName() string { return "zz_incr" }

type integrationZzIncrTs struct {
	ID        uint64           `gorm:"column:id;primaryKey;autoIncrement"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`
}

func (integrationZzIncrTs) TableName() string { return "zz_incr_ts" }

type integrationSoftUser struct {
	databaseorm.SoftDeletes

	ID        uint64           `gorm:"column:id;primaryKey;autoIncrement"`
	Name      *string          `gorm:"column:name"`
	Email     string           `gorm:"column:email"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`
}

func (integrationSoftUser) TableName() string { return "soft_deleted_users" }

type integrationScopeUser struct {
	ID    uint64             `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Email string             `gorm:"column:email" db:"email"`
	Posts []*integrationPost `gorm:"-"`
}

func (integrationScopeUser) TableName() string { return "users" }

func (integrationScopeUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{Related: &integrationPost{}, ForeignKey: "user_id"},
	}
}

func integrationScopeUserWithPosts(query contractsorm.Query[integrationScopeUser]) contractsorm.Query[integrationScopeUser] {
	return query.With("Posts")
}

// --- touching fixtures ---------------------------------------------------------

type integrationTouchingUser struct {
	databaseorm.Model

	Email string `gorm:"column:email" db:"email"`
}

func (integrationTouchingUser) TableName() string { return "users" }

type integrationTouchingPost struct {
	databaseorm.Model

	UserID uint64 `gorm:"column:user_id" db:"user_id"`
	Name   string `gorm:"column:name" db:"name"`

	User *integrationTouchingUser `gorm:"-"`
}

func (integrationTouchingPost) TableName() string { return "posts" }

func (integrationTouchingPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"User": contractsorm.BelongsTo{Related: &integrationTouchingUser{}, ForeignKey: "user_id", Touches: true},
	}
}

type integrationTouchingComment struct {
	databaseorm.Model

	PostID  uint64 `gorm:"column:post_id" db:"post_id"`
	Content string `gorm:"column:content" db:"content"`

	Post *integrationTouchingPost `gorm:"-"`
}

func (integrationTouchingComment) TableName() string { return "comments" }

func (integrationTouchingComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Post": contractsorm.BelongsTo{Related: &integrationTouchingPost{}, ForeignKey: "post_id", Touches: true},
	}
}

type integrationTouchingCategory struct {
	databaseorm.Model

	Name     string `gorm:"column:name" db:"name"`
	ParentID uint64 `gorm:"column:parent_id" db:"parent_id"`

	Parent   *integrationTouchingCategory   `gorm:"-"`
	Children []*integrationTouchingCategory `gorm:"-"`
}

func (integrationTouchingCategory) TableName() string { return "categories" }

func (integrationTouchingCategory) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Parent":   contractsorm.BelongsTo{Related: &integrationTouchingCategory{}, ForeignKey: "parent_id", Touches: true},
		"Children": contractsorm.HasMany{Related: &integrationTouchingCategory{}, ForeignKey: "parent_id", Touches: true},
	}
}

func integrationReloadTouching[T any](t *testing.T, tx *contractsorm.Tx, id uint) T {
	t.Helper()

	reloaded, err := tx.Query[T]().Where("id", id).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)

	return *reloaded
}

func integrationCategoryChildByID(t *testing.T, children []*integrationTouchingCategory, id uint) *integrationTouchingCategory {
	t.Helper()

	for _, child := range children {
		if child.ID == id {
			return child
		}
	}
	require.FailNow(t, "child not loaded", "no category with id %d", id)

	return nil
}

type integrationFriendPivot struct {
	UserID        uint64  `gorm:"column:user_id"`
	FriendID      uint64  `gorm:"column:friend_id"`
	FriendLevelID *uint64 `gorm:"column:friend_level_id"`

	Level  *integrationFriendLevel `gorm:"-"`
	Friend *integrationUser        `gorm:"-"`
}

func (integrationFriendPivot) TableName() string { return "friends" }

func (integrationFriendPivot) PivotKeys() []string { return []string{"user_id", "friend_id"} }

func (integrationFriendPivot) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Level":  contractsorm.BelongsTo{Related: &integrationFriendLevel{}, ForeignKey: "friend_level_id"},
		"Friend": contractsorm.BelongsTo{Related: &integrationUser{}, ForeignKey: "friend_id"},
	}
}

type integrationFriendLevel struct {
	ID    uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	Level string `gorm:"column:level"`
}

func (integrationFriendLevel) TableName() string { return "friend_levels" }

type integrationUserWithCustomFriendPivot struct {
	ID        uint64           `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name      *string          `gorm:"column:name" db:"name"`
	Email     string           `gorm:"column:email" db:"email"`
	Birthday  *carbon.DateTime `gorm:"column:birthday" db:"birthday"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at" db:"created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at" db:"updated_at"`

	Friends []*integrationUserWithCustomFriendPivot `gorm:"-"`
	Pivot   integrationFriendPivot                  `gorm:"-"`
}

func (integrationUserWithCustomFriendPivot) TableName() string { return "users" }

func (integrationUserWithCustomFriendPivot) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Friends": contractsorm.Many2Many{Related: &integrationUserWithCustomFriendPivot{}, Table: "friends", ForeignPivotKey: "user_id", RelatedPivotKey: "friend_id"},
	}
}

type integrationOmittingUser struct {
	ID    uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	Email string `gorm:"column:email"`
}

func (integrationOmittingUser) TableName() string { return "users" }

func integrationOmittingUserScope(q contractsorm.Query[integrationOmittingUser]) contractsorm.Query[integrationOmittingUser] {
	return q.Where("email", "!=", "taylorotwell@gmail.com")
}

type integrationTag struct {
	ID        uint64           `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name      string           `gorm:"column:name" db:"name"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at" db:"created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at" db:"updated_at"`

	Pivot integrationTagPivot `gorm:"-"`
}

func (integrationTag) TableName() string { return "tags" }

type integrationTagPivot struct {
	TaggableType string  `gorm:"column:taggable_type"`
	TaggableID   uint64  `gorm:"column:taggable_id"`
	TagID        uint64  `gorm:"column:tag_id"`
	Taxonomy     *string `gorm:"column:taxonomy"`
}

func (integrationTagPivot) TableName() string { return "taggables" }

func (integrationTagPivot) PivotKeys() []string {
	return []string{"taggable_type", "taggable_id", "tag_id"}
}

// --- helpers -------------------------------------------------------------------

func integrationMorphMap(t *testing.T) {
	t.Helper()

	morphmap.Reset()
	databaseorm.MorphMap(map[string]any{"user": &integrationUser{}, "post": &integrationPost{}})
	t.Cleanup(morphmap.Reset)
}

func integrationSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table users (id integer primary key autoincrement, name varchar null, email varchar not null, birthday datetime null, created_at datetime null, updated_at datetime null)`,
		`create table unique_users (id integer primary key autoincrement, name varchar null, screen_name varchar null, email varchar not null, birthday datetime null, created_at datetime null, updated_at datetime null)`,
		`create unique index unique_users_screen_name_unique on unique_users (screen_name)`,
		`create unique index unique_users_email_unique on unique_users (email)`,
		`create table posts (id integer primary key autoincrement, user_id integer not null, parent_id integer null, name varchar not null, created_at datetime null, updated_at datetime null)`,
		`create table photos (id integer primary key autoincrement, imageable_type varchar not null, imageable_id integer not null, name varchar not null, created_at datetime null, updated_at datetime null)`,
		`create table friends (user_id integer not null, friend_id integer not null, friend_level_id integer null)`,
		`create table soft_deleted_users (id integer primary key autoincrement, name varchar null, email varchar not null, created_at datetime null, updated_at datetime null, deleted_at datetime null)`,
		`create table comments (id integer primary key autoincrement, post_id integer not null, content varchar not null, created_at datetime null, updated_at datetime null)`,
		`create table categories (id integer primary key autoincrement, name varchar not null, parent_id integer null, created_at datetime null, updated_at datetime null)`,
		`create table users_with_space_in_column_name (id integer primary key autoincrement, name varchar null, "email address" varchar not null, created_at datetime null, updated_at datetime null)`,
		`create table non_incrementing_users (name varchar null)`,
		`create table zz_incr (id integer primary key autoincrement)`,
		`create table zz_incr_ts (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table friend_levels (id integer primary key autoincrement, level varchar not null)`,
		`create table tags (id integer primary key autoincrement, name varchar not null, created_at datetime null, updated_at datetime null)`,
		`create table taggables (tag_id integer not null, taggable_type varchar not null, taggable_id integer not null, taxonomy varchar null)`,
		`create table achievements (id integer primary key autoincrement, status integer null)`,
		`create table eloquent_test_achievement_eloquent_test_user (eloquent_test_achievement_id integer not null, eloquent_test_user_id integer not null)`,
		`create table with_json (id integer primary key autoincrement, json text default '[]')`,
		`create table users_having_uuids (id integer primary key autoincrement, uuid varchar not null, name varchar not null, role integer not null, role_string varchar not null)`,
	)
}

func integrationSeedUsers(t *testing.T, tx *contractsorm.Tx, rows ...map[string]any) {
	t.Helper()

	for _, row := range rows {
		require.NoError(t, cloneEngineQuery(t, tx).Model(&integrationUser{}).Create(row))
	}
}

func integrationCreateUser(t *testing.T, tx *contractsorm.Tx, email string) integrationUser {
	t.Helper()

	user := integrationUser{Email: email}
	require.NoError(t, tx.Query[integrationUser]().Create(&user))

	return user
}

func integrationDeref(name *string) string {
	if name == nil {
		return ""
	}

	return *name
}

func integrationCreateFriend(t *testing.T, tx *contractsorm.Tx, owner *integrationUser, email string) integrationUser {
	t.Helper()

	friend := integrationUser{Email: email}
	require.NoError(t, tx.Query[integrationUser]().Create(&friend))
	require.NoError(t, tx.Many2Many[integrationUser](owner, "Friends").Attach([]any{friend.ID}))

	return friend
}

func integrationSeedFriendsChain(t *testing.T, tx *contractsorm.Tx) (integrationUser, integrationUser, integrationUser) {
	t.Helper()

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	friend := integrationCreateFriend(t, tx, &user, "abigailotwell@gmail.com")
	other := integrationCreateFriend(t, tx, &friend, "foo@gmail.com")

	return user, friend, other
}

func integrationSeedPostChain(t *testing.T, tx *contractsorm.Tx) (integrationPost, integrationPost, integrationPost) {
	t.Helper()

	grand := integrationPost{Name: "Grandparent Post", UserID: 1}
	require.NoError(t, tx.Query[integrationPost]().Create(&grand))
	parent := integrationPost{Name: "Parent Post", ParentID: grand.ID, UserID: 2}
	require.NoError(t, tx.Query[integrationPost]().Create(&parent))
	child := integrationPost{Name: "Child Post", ParentID: parent.ID, UserID: 3}
	require.NoError(t, tx.Query[integrationPost]().Create(&child))

	return grand, parent, child
}

func integrationWithQueryLog(tx *contractsorm.Tx) (*contractsorm.Tx, context.Context) {
	ctx := databasedb.EnableQueryLog(context.Background())
	return tx.WithContext(ctx), ctx
}

var selfAliasPattern = regexp.MustCompile(`laravel_reserved_\d+`)

func normalizeSelfAlias(sql string) string {
	return selfAliasPattern.ReplaceAllString(sql, "laravel_reserved_0")
}

// --- ports, in corpus order -----------------------------------------------------

func TestIntegration_BasicModelRetrieval(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"id": 1, "email": "taylorotwell@gmail.com"},
		map[string]any{"id": 2, "email": "abigailotwell@gmail.com"},
	)

	count, err := tx.Query[integrationUser]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	exists, err := tx.Query[integrationUser]().Where("email", "taylorotwell@gmail.com").Exists()
	require.NoError(t, err)
	assert.True(t, exists)
	exists, err = tx.Query[integrationUser]().Where("email", "mohamed@laravel.com").Exists()
	require.NoError(t, err)
	assert.False(t, exists)

	model, err := tx.Query[integrationUser]().Where("email", "taylorotwell@gmail.com").First()
	require.NoError(t, err)
	require.NotNil(t, model)
	assert.Equal(t, "taylorotwell@gmail.com", model.Email)
	require.NoError(t, tx.Query[integrationUser]().Load(model, "Friends"))

	for _, id := range []uint64{1, 2} {
		found, err := tx.Query[integrationUser]().Find(id)
		require.NoError(t, err)
		require.NotNil(t, found)
		assert.Equal(t, id, found.ID)
	}
	missing, err := tx.Query[integrationUser]().Find(3)
	require.NoError(t, err)
	assert.Nil(t, missing)

	emptyFind, err := tx.Query[integrationUser]().FindMany([]any{})
	require.NoError(t, err)
	assert.Empty(t, emptyFind)
	twoFind, err := tx.Query[integrationUser]().FindMany([]any{1, 2, 3})
	require.NoError(t, err)
	require.Len(t, twoFind, 2)

	for row := range tx.Query[integrationUser]().Where("id", 1).Cursor() {
		require.NoError(t, row.Err())
		var m integrationUser
		require.NoError(t, row.Scan(&m))
		assert.Equal(t, uint64(1), m.ID)
	}
	for row := range cloneEngineQuery(t, tx).Table("users").Where("id", 1).Cursor() {
		require.NoError(t, row.Err())
		var record integrationUser
		require.NoError(t, row.Scan(&record))
		assert.Equal(t, uint64(1), record.ID)
	}
	for row := range cloneEngineQuery(t, tx).Raw("select * from users where id = ?", 1).Cursor() {
		require.NoError(t, row.Err())
		var record integrationUser
		require.NoError(t, row.Scan(&record))
		assert.Equal(t, uint64(1), record.ID)
	}
}

func TestIntegration_BasicModelCollectionRetrieval(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"id": 1, "email": "taylorotwell@gmail.com"},
		map[string]any{"id": 2, "email": "abigailotwell@gmail.com"},
	)

	models, err := tx.Query[integrationUser]().Oldest("id").Get()
	require.NoError(t, err)

	require.Len(t, models, 2)
	assert.Equal(t, "taylorotwell@gmail.com", models[0].Email)
	assert.Equal(t, "abigailotwell@gmail.com", models[1].Email)
}

func TestIntegration_PaginatedModelCollectionRetrieval(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"id": 1, "email": "taylorotwell@gmail.com"},
		map[string]any{"id": 2, "email": "abigailotwell@gmail.com"},
		map[string]any{"id": 3, "email": "foo@gmail.com"},
	)

	users, _, err := tx.Query[integrationUser]().Oldest("id").Paginate(1, 2)
	require.NoError(t, err)
	require.Len(t, users, 2)
	assert.Equal(t, "taylorotwell@gmail.com", users[0].Email)
	assert.Equal(t, "abigailotwell@gmail.com", users[1].Email)

	users, _, err = tx.Query[integrationUser]().Oldest("id").Paginate(2, 2)
	require.NoError(t, err)
	require.Len(t, users, 1)
	assert.Equal(t, "foo@gmail.com", users[0].Email)
}

func TestIntegration_PaginatedModelCollectionRetrievalUsingCallablePerPage(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"id": 1, "email": "taylorotwell@gmail.com"},
		map[string]any{"id": 2, "email": "abigailotwell@gmail.com"},
		map[string]any{"id": 3, "email": "foo@gmail.com"},
	)

	perPage := func() int {
		count, err := tx.Query[integrationUser]().Count()
		require.NoError(t, err)
		if count <= 3 {
			return 3
		}

		return 2
	}

	users, _, err := tx.Query[integrationUser]().Oldest("id").Paginate(1, perPage())
	require.NoError(t, err)
	require.Len(t, users, 3)
	assert.Equal(t, "taylorotwell@gmail.com", users[0].Email)
	assert.Equal(t, "abigailotwell@gmail.com", users[1].Email)
	assert.Equal(t, "foo@gmail.com", users[2].Email)

	users, _, err = tx.Query[integrationUser]().Oldest("id").Paginate(2, perPage())
	require.NoError(t, err)
	assert.Empty(t, users)

	require.NoError(t, tx.Query[integrationUser]().Create(&integrationUser{ID: 4, Email: "bar@gmail.com"}))

	users, _, err = tx.Query[integrationUser]().Oldest("id").Paginate(1, perPage())
	require.NoError(t, err)
	require.Len(t, users, 2)
	assert.Equal(t, "taylorotwell@gmail.com", users[0].Email)
	assert.Equal(t, "abigailotwell@gmail.com", users[1].Email)

	users, _, err = tx.Query[integrationUser]().Oldest("id").Paginate(2, perPage())
	require.NoError(t, err)
	require.Len(t, users, 2)
	assert.Equal(t, "foo@gmail.com", users[0].Email)
	assert.Equal(t, "bar@gmail.com", users[1].Email)
}

func TestIntegration_PaginatedModelCollectionRetrievalWhenNoElements(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	users, _, err := tx.Query[integrationUser]().Oldest("id").Paginate(1, 2)
	require.NoError(t, err)
	assert.Empty(t, users)

	users, _, err = tx.Query[integrationUser]().Oldest("id").Paginate(2, 2)
	require.NoError(t, err)
	assert.Empty(t, users)
}

func TestIntegration_PaginatedModelCollectionRetrievalWhenNoElementsAndDefaultPerPage(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	users, _, err := tx.Query[integrationUser]().Oldest("id").Paginate(1, 15)
	require.NoError(t, err)
	assert.Empty(t, users)
}

func TestIntegration_CountForPaginationWithGrouping(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"id": 1, "email": "taylorotwell@gmail.com"},
		map[string]any{"id": 2, "email": "abigailotwell@gmail.com"},
		map[string]any{"id": 3, "email": "foo@gmail.com"},
		map[string]any{"id": 4, "email": "foo@gmail.com"},
	)

	logged, ctx := integrationWithQueryLog(tx)
	grouped := logged.Query[integrationUser]().GroupBy("email")

	total, err := grouped.GetCountForPagination()
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `select count(*) as aggregate from (select * from "users" group by "email") as "aggregate_table"`, logs[0].Query)

	users, pageTotal, err := tx.Query[integrationUser]().GroupBy("email").Paginate(1, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(3), pageTotal)
	assert.Len(t, users, 2)
}

func TestIntegration_CountForPaginationWithGroupingAndSubSelects(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"id": 1, "email": "taylorotwell@gmail.com"},
		map[string]any{"id": 2, "email": "abigailotwell@gmail.com"},
		map[string]any{"id": 3, "email": "foo@gmail.com"},
		map[string]any{"id": 4, "email": "foo@gmail.com"},
	)

	user1, err := tx.Query[integrationUser]().Where("id", 1).First()
	require.NoError(t, err)
	require.NotNil(t, user1)
	integrationCreateFriend(t, tx, user1, "friend@gmail.com")

	runRelationSchema(t, tx,
		`alter table users add column friend_id integer null`,
		`alter table users add column user_id integer null`,
	)

	inner := tx.Query[integrationUser]().WhereColumn("friend_id", "user_id")
	assert.Equal(t, `select count(*) as aggregate from "users" where "friend_id" = "user_id"`, inner.ToSql().Count())

	logged, ctx := integrationWithQueryLog(tx)
	grouped := logged.Query[integrationUser]().
		Select("id").
		SelectRaw("(" + inner.ToSql().Count() + `) as "friends_count"`).
		GroupBy("email")

	total, err := grouped.GetCountForPagination()
	require.NoError(t, err)
	assert.Equal(t, int64(4), total)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `select count(*) as aggregate from (select "id", (select count(*) as aggregate from "users" where "friend_id" = "user_id") as "friends_count" from "users" group by "email") as "aggregate_table"`, logs[0].Query)
}

func TestIntegration_CursorPaginatedModelCollectionRetrieval(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"id": 1, "email": "taylorotwell@gmail.com"},
		map[string]any{"id": 2, "email": "abigailotwell@gmail.com"},
		map[string]any{"id": 3, "email": "foo@gmail.com"},
	)

	_, page, err := tx.Query[integrationUser]().Oldest("id").CursorPaginate(2, "")
	require.NoError(t, err)
	require.Len(t, page.Items, 2)
	assert.Equal(t, "taylorotwell@gmail.com", page.Items[0]["email"])
	assert.Equal(t, "abigailotwell@gmail.com", page.Items[1]["email"])
	assert.True(t, page.HasMorePages)
	assert.True(t, page.PreviousCursor != nil || page.HasMorePages)
	require.NotNil(t, page.NextCursor)

	next := *page.NextCursor
	_, page, err = tx.Query[integrationUser]().Oldest("id").CursorPaginate(2, next)
	require.NoError(t, err)
	require.Len(t, page.Items, 1)
	assert.Equal(t, "foo@gmail.com", page.Items[0]["email"])
	assert.False(t, page.HasMorePages)
	assert.True(t, page.PreviousCursor != nil || page.HasMorePages)
}

func TestIntegration_PreviousCursorPaginatedModelCollectionRetrieval(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"id": 1, "email": "taylorotwell@gmail.com"},
		map[string]any{"id": 2, "email": "abigailotwell@gmail.com"},
		map[string]any{"id": 3, "email": "foo@gmail.com"},
	)

	_, page1, err := tx.Query[integrationUser]().Oldest("id").CursorPaginate(2, "")
	require.NoError(t, err)
	require.Len(t, page1.Items, 2)
	require.NotNil(t, page1.NextCursor)

	_, page2, err := tx.Query[integrationUser]().Oldest("id").CursorPaginate(2, *page1.NextCursor)
	require.NoError(t, err)
	require.Len(t, page2.Items, 1)
	require.NotNil(t, page2.PreviousCursor)

	_, page3, err := tx.Query[integrationUser]().Oldest("id").CursorPaginate(2, *page2.PreviousCursor)
	require.NoError(t, err)
	require.Len(t, page3.Items, 2)
	assert.Equal(t, "taylorotwell@gmail.com", page3.Items[0]["email"])
	assert.Equal(t, "abigailotwell@gmail.com", page3.Items[1]["email"])
	assert.True(t, page3.HasMorePages)
	assert.True(t, page3.PreviousCursor != nil || page3.HasMorePages)
}

func TestIntegration_CursorPaginatedModelCollectionRetrievalWhenNoElements(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	_, page, err := tx.Query[integrationUser]().Oldest("id").CursorPaginate(2, "")
	require.NoError(t, err)
	assert.Empty(t, page.Items)

	_, page, err = tx.Query[integrationUser]().Oldest("id").CursorPaginate(2, "")
	require.NoError(t, err)
	assert.Empty(t, page.Items)
}

func TestIntegration_CursorPaginatedModelCollectionRetrievalWhenNoElementsAndDefaultPerPage(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	_, page, err := tx.Query[integrationUser]().Oldest("id").CursorPaginate(15, "")
	require.NoError(t, err)
	assert.Empty(t, page.Items)
}

func TestIntegration_FirstOrNew(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user1, err := tx.Query[integrationUser]().FirstOrNew(
		map[string]any{"name": "Dries Vints"},
		map[string]any{"name": "Nuno Maduro"},
	)
	require.NoError(t, err)
	require.NotNil(t, user1)

	assert.Equal(t, "Nuno Maduro", integrationDeref(user1.Name))
}

func TestIntegration_FirstOrCreate(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user1, err := tx.Query[integrationUser]().FirstOrCreate(map[string]any{"email": "taylorotwell@gmail.com"})
	require.NoError(t, err)
	require.NotNil(t, user1)
	assert.Equal(t, "taylorotwell@gmail.com", user1.Email)
	assert.Nil(t, user1.Name)

	user2, err := tx.Query[integrationUser]().FirstOrCreate(
		map[string]any{"email": "taylorotwell@gmail.com"},
		map[string]any{"name": "Taylor Otwell"},
	)
	require.NoError(t, err)
	require.NotNil(t, user2)
	assert.Equal(t, user1.ID, user2.ID)
	assert.Equal(t, "taylorotwell@gmail.com", user2.Email)
	assert.Nil(t, user2.Name)

	user3, err := tx.Query[integrationUser]().FirstOrCreate(
		map[string]any{"email": "abigailotwell@gmail.com"},
		map[string]any{"name": "Abigail Otwell"},
	)
	require.NoError(t, err)
	require.NotNil(t, user3)
	assert.NotEqual(t, user1.ID, user3.ID)
	assert.Equal(t, "abigailotwell@gmail.com", user3.Email)
	assert.Equal(t, "Abigail Otwell", integrationDeref(user3.Name))

	user4, err := tx.Query[integrationUser]().FirstOrCreate(
		map[string]any{"name": "Dries Vints"},
		map[string]any{"name": "Nuno Maduro", "email": "nuno@laravel.com"},
	)
	require.NoError(t, err)
	require.NotNil(t, user4)
	assert.Equal(t, "Nuno Maduro", integrationDeref(user4.Name))
}

func TestIntegration_CreateOrFirst(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user1, err := tx.Query[integrationUniqueUser]().CreateOrFirst(
		map[string]any{"email": "taylorotwell@gmail.com"},
	)
	require.NoError(t, err)
	require.NotNil(t, user1)
	assert.NotZero(t, user1.ID)
	assert.Equal(t, "taylorotwell@gmail.com", user1.Email)
	assert.Nil(t, user1.Name)

	user2, err := tx.Query[integrationUniqueUser]().CreateOrFirst(
		map[string]any{"email": "taylorotwell@gmail.com"},
		map[string]any{"name": "Taylor Otwell"},
	)
	require.NoError(t, err)
	require.NotNil(t, user2)
	assert.Equal(t, user1.ID, user2.ID)
	assert.Equal(t, "taylorotwell@gmail.com", user2.Email)
	assert.Nil(t, user2.Name)

	user3, err := tx.Query[integrationUniqueUser]().CreateOrFirst(
		map[string]any{"email": "abigailotwell@gmail.com"},
		map[string]any{"name": "Abigail Otwell"},
	)
	require.NoError(t, err)
	require.NotNil(t, user3)
	assert.NotEqual(t, user1.ID, user3.ID)
	assert.Equal(t, "abigailotwell@gmail.com", user3.Email)
	assert.Equal(t, "Abigail Otwell", integrationDeref(user3.Name))

	user4, err := tx.Query[integrationUniqueUser]().CreateOrFirst(
		map[string]any{"name": "Dries Vints"},
		map[string]any{"name": "Nuno Maduro", "email": "nuno@laravel.com"},
	)
	require.NoError(t, err)
	require.NotNil(t, user4)
	assert.Equal(t, "Nuno Maduro", integrationDeref(user4.Name))

	count, err := tx.Query[integrationUniqueUser]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(3), count, "oracle: three rows after the four calls")
}

func TestIntegration_CreateOrFirstNonAttributeFieldViolation(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	require.NoError(t, cloneEngineQuery(t, tx).Model(&integrationUniqueUser{}).Create(map[string]any{
		"email":       "taylorotwell+foo@gmail.com",
		"screen_name": "@taylorotwell",
	}))

	_, err := tx.Query[integrationUniqueUser]().CreateOrFirst(
		map[string]any{"email": "taylorotwell+bar@gmail.com"},
		map[string]any{"screen_name": "@taylorotwell"},
	)
	require.Error(t, err)
	assert.ErrorIs(t, err, errors.OrmUniqueConstraintViolation)
	assert.Contains(t, err.Error(), "screen_name", "the violation must name the non-attribute column")

	count, err := tx.Query[integrationUniqueUser]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count, "the rejected insert must not leave a row")
}

func TestIntegration_CreateOrFirstWithinTransaction(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user1 := integrationUniqueUser{Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationUniqueUser]().Create(&user1))

	subTx, err := tx.BeginTransaction()
	require.NoError(t, err)

	user2, err := subTx.Query[integrationUniqueUser]().CreateOrFirst(
		map[string]any{"email": "taylorotwell@gmail.com"},
		map[string]any{"name": "Taylor Otwell"},
	)
	require.NoError(t, err)
	require.NotNil(t, user2)
	assert.Equal(t, user1.ID, user2.ID)
	assert.Equal(t, "taylorotwell@gmail.com", user2.Email)
	assert.Nil(t, user2.Name)

	require.NoError(t, subTx.Commit())

	count, err := tx.Query[integrationUniqueUser]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestIntegration_UpdateOrCreate(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user1 := integrationCreateUser(t, tx, "taylorotwell@gmail.com")

	user2, err := tx.Query[integrationUser]().UpdateOrCreate(
		map[string]any{"email": "taylorotwell@gmail.com"},
		map[string]any{"name": "Taylor Otwell"},
	)
	require.NoError(t, err)
	require.NotNil(t, user2)
	assert.Equal(t, user1.ID, user2.ID)
	assert.Equal(t, "taylorotwell@gmail.com", user2.Email)
	assert.Equal(t, "Taylor Otwell", integrationDeref(user2.Name))

	user3, err := tx.Query[integrationUser]().UpdateOrCreate(
		map[string]any{"email": "themsaid@gmail.com"},
		map[string]any{"name": "Mohamed Said"},
	)
	require.NoError(t, err)
	require.NotNil(t, user3)
	assert.Equal(t, "Mohamed Said", integrationDeref(user3.Name))

	count, err := tx.Query[integrationUser]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
}

func TestIntegration_UpdateOrCreateOnDifferentConnection(t *testing.T) {
	defaultTx, secondTx := newMultiConnectionQueries(t)
	integrationSchema(t, defaultTx)
	integrationSchema(t, secondTx)

	integrationCreateUser(t, defaultTx, "taylorotwell@gmail.com")

	secondTaylor, err := secondTx.Query[integrationUser]().UpdateOrCreate(
		map[string]any{"email": "taylorotwell@gmail.com"},
		map[string]any{"name": "Taylor Otwell"},
	)
	require.NoError(t, err)
	require.NotNil(t, secondTaylor)
	assert.Equal(t, "taylorotwell@gmail.com", secondTaylor.Email)
	assert.Equal(t, "Taylor Otwell", integrationDeref(secondTaylor.Name))

	secondMohamed, err := secondTx.Query[integrationUser]().UpdateOrCreate(
		map[string]any{"email": "themsaid@gmail.com"},
		map[string]any{"name": "Mohamed Said"},
	)
	require.NoError(t, err)
	require.NotNil(t, secondMohamed)
	assert.Equal(t, "themsaid@gmail.com", secondMohamed.Email)
	assert.Equal(t, "Mohamed Said", integrationDeref(secondMohamed.Name))

	defaultCount, err := defaultTx.Query[integrationUser]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), defaultCount)

	secondCount, err := secondTx.Query[integrationUser]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), secondCount)
}

func TestIntegration_CheckAndCreateMethodsOnMultiConnections(t *testing.T) {
	defaultTx, secondTx := newMultiConnectionQueries(t)
	integrationSchema(t, defaultTx)
	integrationSchema(t, secondTx)

	require.NoError(t, defaultTx.Query[integrationUser]().Create(&integrationUser{ID: 1, Email: "taylorotwell@gmail.com"}))
	require.NoError(t, cloneEngineQuery(t, secondTx).Model(&integrationUser{}).Create(map[string]any{
		"id":    2,
		"email": "themsaid@gmail.com",
	}))

	findMiss, err := secondTx.Query[integrationUser]().WhereKey(1).FirstOrNew(nil)
	require.NoError(t, err)
	require.NotNil(t, findMiss)
	assert.Zero(t, findMiss.ID)
	assert.Empty(t, findMiss.Email)

	findHit, err := secondTx.Query[integrationUser]().WhereKey(2).FirstOrNew(nil)
	require.NoError(t, err)
	require.NotNil(t, findHit)
	assert.Equal(t, uint64(2), findHit.ID)
	assert.Equal(t, "themsaid@gmail.com", findHit.Email)

	firstNewMiss, err := secondTx.Query[integrationUser]().FirstOrNew(
		map[string]any{"email": "taylorotwell@gmail.com"},
	)
	require.NoError(t, err)
	require.NotNil(t, firstNewMiss)
	assert.Zero(t, firstNewMiss.ID)
	assert.Equal(t, "taylorotwell@gmail.com", firstNewMiss.Email)

	firstNewHit, err := secondTx.Query[integrationUser]().FirstOrNew(
		map[string]any{"email": "themsaid@gmail.com"},
	)
	require.NoError(t, err)
	require.NotNil(t, firstNewHit)
	assert.Equal(t, uint64(2), firstNewHit.ID)
	assert.Equal(t, "themsaid@gmail.com", firstNewHit.Email)

	secondCount, err := secondTx.Query[integrationUser]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), secondCount)

	createdOnSecond, err := secondTx.Query[integrationUser]().FirstOrCreate(
		map[string]any{"email": "taylorotwell@gmail.com"},
	)
	require.NoError(t, err)
	require.NotNil(t, createdOnSecond)
	assert.NotZero(t, createdOnSecond.ID)
	assert.NotEqual(t, uint64(1), createdOnSecond.ID)
	assert.Equal(t, "taylorotwell@gmail.com", createdOnSecond.Email)

	existingOnSecond, err := secondTx.Query[integrationUser]().FirstOrCreate(
		map[string]any{"email": "themsaid@gmail.com"},
	)
	require.NoError(t, err)
	require.NotNil(t, existingOnSecond)
	assert.Equal(t, uint64(2), existingOnSecond.ID)
	assert.Equal(t, "themsaid@gmail.com", existingOnSecond.Email)

	secondCount, err = secondTx.Query[integrationUser]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), secondCount)

	defaultCount, err := defaultTx.Query[integrationUser]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), defaultCount)
}

func TestIntegration_CreatingModelWithEmptyAttributes(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	zero := integrationNonIncrementing{}
	require.NoError(t, tx.Query[integrationNonIncrementing]().Create(&zero))

	require.NoError(t, cloneEngineQuery(t, tx).Model(&integrationNonIncrementing{}).Create(map[string]any{}))

	count, err := tx.Query[integrationNonIncrementing]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(0), count)
}

func TestIntegration_CreatingIncrementingModelWithEmptyAttributes(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	logged, ctx := integrationWithQueryLog(tx)

	zero := integrationZzIncr{}
	require.NoError(t, logged.Query[integrationZzIncr]().Create(&zero))
	assert.NotZero(t, zero.ID, "the generated key is read back from the default-values insert")

	require.NoError(t, cloneEngineQuery(t, logged).Model(&integrationZzIncr{}).Create(map[string]any{}))

	count, err := tx.Query[integrationZzIncr]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2)
	assert.Equal(t, `insert into "zz_incr" default values`, logs[0].Query)
	assert.Equal(t, `insert into "zz_incr" default values`, logs[1].Query)

	stamped := integrationZzIncrTs{}
	require.NoError(t, tx.Query[integrationZzIncrTs]().Create(&stamped))
	assert.NotZero(t, stamped.ID)
	assert.NotNil(t, stamped.CreatedAt)
	assert.NotNil(t, stamped.UpdatedAt)
}

func TestIntegration_CreatingIncrementingModelBatchWithEmptyAttributes(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	logged, ctx := integrationWithQueryLog(tx)

	batch := []integrationZzIncr{{}, {}}
	require.NoError(t, logged.Query[integrationZzIncr]().CreateMany(batch))

	assert.NotZero(t, batch[0].ID)
	assert.NotZero(t, batch[1].ID)
	assert.NotEqual(t, batch[0].ID, batch[1].ID, "each row's key is read back from its own insert")

	count, err := tx.Query[integrationZzIncr]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2)
	assert.Equal(t, `insert into "zz_incr" default values`, logs[0].Query)
	assert.Equal(t, `insert into "zz_incr" default values`, logs[1].Query)
}

func TestIntegration_Chunk(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPagedUsers(t, tx, 3)

	chunks := 0
	require.NoError(t, tx.Query[integrationUser]().OrderBy("id", "asc").Chunk(2, func(users []integrationUser, page int) error {
		switch page {
		case 1:
			require.Len(t, users, 2)
			assert.Equal(t, "First", integrationDeref(users[0].Name))
			assert.Equal(t, "Second", integrationDeref(users[1].Name))
		case 2:
			require.Len(t, users, 1)
			assert.Equal(t, "Third", integrationDeref(users[0].Name))
		default:
			t.Fatalf("chunk callback ran for unexpected page %d", page)
		}

		chunks++

		return nil
	}))
	assert.Equal(t, 2, chunks)
}

func TestIntegration_ChunksWithLimitsWhereLimitIsLessThanTotal(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPagedUsers(t, tx, 3)

	chunks := 0
	require.NoError(t, tx.Query[integrationUser]().OrderBy("id", "asc").Limit(2).Chunk(2, func(users []integrationUser, page int) error {
		assert.Equal(t, 1, page, "the corpus fails the callback on any page after the first")

		require.Len(t, users, 2)
		assert.Equal(t, "First", integrationDeref(users[0].Name))
		assert.Equal(t, "Second", integrationDeref(users[1].Name))

		chunks++

		return nil
	}))
	assert.Equal(t, 1, chunks)
}

func TestIntegration_ChunksWithLimitsWhereLimitIsMoreThanTotal(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPagedUsers(t, tx, 3)

	chunks := 0
	require.NoError(t, tx.Query[integrationUser]().OrderBy("id", "asc").Limit(10).Chunk(2, func(users []integrationUser, page int) error {
		switch page {
		case 1:
			require.Len(t, users, 2)
			assert.Equal(t, "First", integrationDeref(users[0].Name))
			assert.Equal(t, "Second", integrationDeref(users[1].Name))
		case 2:
			require.Len(t, users, 1)
			assert.Equal(t, "Third", integrationDeref(users[0].Name))
		default:
			t.Fatalf("chunk callback ran for unexpected page %d", page)
		}

		chunks++

		return nil
	}))
	assert.Equal(t, 2, chunks)
}

func TestIntegration_ChunksWithOffset(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPagedUsers(t, tx, 3)

	chunks := 0
	require.NoError(t, tx.Query[integrationUser]().OrderBy("id", "asc").Offset(1).Chunk(2, func(users []integrationUser, page int) error {
		assert.Equal(t, 1, page, "the corpus fails the callback on any page after the first")

		require.Len(t, users, 2)
		assert.Equal(t, "Second", integrationDeref(users[0].Name))
		assert.Equal(t, "Third", integrationDeref(users[1].Name))

		chunks++

		return nil
	}))
	assert.Equal(t, 1, chunks)
}

func TestIntegration_ChunksWithOffsetWhereMoreThanTotal(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPagedUsers(t, tx, 3)

	chunks := 0
	require.NoError(t, tx.Query[integrationUser]().OrderBy("id", "asc").Offset(3).Chunk(2, func([]integrationUser, int) error {
		chunks++

		return nil
	}))
	assert.Equal(t, 0, chunks)
}

func TestIntegration_ChunksWithLimitsAndOffsets(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPagedUsers(t, tx, 7)

	chunks := 0
	require.NoError(t, tx.Query[integrationUser]().OrderBy("id", "asc").Offset(2).Limit(3).Chunk(2, func(users []integrationUser, page int) error {
		switch page {
		case 1:
			require.Len(t, users, 2)
			assert.Equal(t, "Third", integrationDeref(users[0].Name))
			assert.Equal(t, "Fourth", integrationDeref(users[1].Name))
		case 2:
			require.Len(t, users, 1)
			assert.Equal(t, "Fifth", integrationDeref(users[0].Name))
		default:
			t.Fatalf("chunk callback ran for unexpected page %d", page)
		}

		chunks++

		return nil
	}))
	assert.Equal(t, 2, chunks)
}

func TestIntegration_ChunkByIdWithLimits(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPagedUsers(t, tx, 3)

	chunks := 0
	require.NoError(t, tx.Query[integrationUser]().Limit(2).ChunkById(2, func(users []integrationUser, page int) error {
		assert.Equal(t, 1, page, "the corpus fails the callback on any page after the first")

		require.Len(t, users, 2)
		assert.Equal(t, "First", integrationDeref(users[0].Name))
		assert.Equal(t, "Second", integrationDeref(users[1].Name))

		chunks++

		return nil
	}))
	assert.Equal(t, 1, chunks)
}

func TestIntegration_ChunkByIdWithOffsets(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPagedUsers(t, tx, 3)

	chunks := 0
	require.NoError(t, tx.Query[integrationUser]().Offset(1).ChunkById(2, func(users []integrationUser, page int) error {
		assert.Equal(t, 1, page, "the corpus fails the callback on any page after the first")

		require.Len(t, users, 2)
		assert.Equal(t, "Second", integrationDeref(users[0].Name))
		assert.Equal(t, "Third", integrationDeref(users[1].Name))

		chunks++

		return nil
	}))
	assert.Equal(t, 1, chunks)
}

func TestIntegration_ChunkByIdWithLimitsAndOffsets(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPagedUsers(t, tx, 7)

	chunks := 0
	require.NoError(t, tx.Query[integrationUser]().Offset(2).Limit(3).ChunkById(2, func(users []integrationUser, page int) error {
		switch page {
		case 1:
			require.Len(t, users, 2)
			assert.Equal(t, "Third", integrationDeref(users[0].Name))
			assert.Equal(t, "Fourth", integrationDeref(users[1].Name))
		case 2:
			require.Len(t, users, 1)
			assert.Equal(t, "Fifth", integrationDeref(users[0].Name))
		default:
			t.Fatalf("chunkById callback ran for unexpected page %d", page)
		}

		chunks++

		return nil
	}))
	assert.Equal(t, 2, chunks)
}

func TestIntegration_ChunkByIdWithNonIncrementingKey(t *testing.T) {
	defaultTx, secondTx := newMultiConnectionQueries(t)
	runRelationSchema(t, secondTx, `create table non_incrementing_users (name varchar null)`)

	for _, name := range []string{" First", " Second", " Third"} {
		require.NoError(t, cloneEngineQuery(t, defaultTx).Model(&integrationNonIncrementingSecond{}).Create(map[string]any{
			"name": name,
		}))
	}

	i := 0
	require.NoError(t, defaultTx.Query[integrationNonIncrementingSecond]().ChunkById(2, func(users []integrationNonIncrementingSecond, page int) error {
		if i == 0 {
			require.Len(t, users, 2)
			assert.Equal(t, " First", integrationDeref(users[0].Name))
			assert.Equal(t, " Second", integrationDeref(users[1].Name))
		} else {
			require.Len(t, users, 1)
			assert.Equal(t, " Third", integrationDeref(users[0].Name))
		}
		i++
		return nil
	}, "name"))
	assert.Equal(t, 2, i)
}

func TestIntegration_EachByIdWithNonIncrementingKey(t *testing.T) {
	defaultTx, secondTx := newMultiConnectionQueries(t)
	runRelationSchema(t, secondTx, `create table non_incrementing_users (name varchar null)`)

	for _, name := range []string{" First", " Second", " Third"} {
		require.NoError(t, cloneEngineQuery(t, defaultTx).Model(&integrationNonIncrementingSecond{}).Create(map[string]any{
			"name": name,
		}))
	}

	type seenEntry struct {
		name  string
		index int
	}
	var got []seenEntry
	require.NoError(t, defaultTx.Query[integrationNonIncrementingSecond]().EachById(2, func(user *integrationNonIncrementingSecond, index int) error {
		got = append(got, seenEntry{name: integrationDeref(user.Name), index: index})
		return nil
	}, "name"))
	assert.Equal(t, []seenEntry{
		{name: " First", index: 0},
		{name: " Second", index: 1},
		{name: " Third", index: 2},
	}, got)
}

func integrationSeedPagedUsers(t *testing.T, tx *contractsorm.Tx, n int) {
	t.Helper()

	names := []string{"First", "Second", "Third", "Fourth", "Fifth", "Sixth", "Seventh"}
	for i := 0; i < n; i++ {
		require.NoError(t, cloneEngineQuery(t, tx).Model(&integrationUser{}).Create(map[string]any{
			"name":  names[i],
			"email": names[i] + "@example.com",
		}))
	}
}

func TestIntegration_Pluck(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"id": 1, "email": "taylorotwell@gmail.com"},
		map[string]any{"id": 2, "email": "abigailotwell@gmail.com"},
	)

	emails, err := tx.Query[integrationUser]().Oldest("id").PluckValues[string]("users.email")
	require.NoError(t, err)
	assert.Equal(t, []string{"taylorotwell@gmail.com", "abigailotwell@gmail.com"}, emails)

	keyed, err := tx.Query[integrationUser]().Oldest("id").PluckMap[uint64, string]("users.email", "users.id")
	require.NoError(t, err)
	assert.Equal(t, map[uint64]string{1: "taylorotwell@gmail.com", 2: "abigailotwell@gmail.com"}, keyed)
}

func TestIntegration_PluckWithJoin(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user1 := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	user2 := integrationCreateUser(t, tx, "abigailotwell@gmail.com")

	firstPost := integrationPost{ID: 1, Name: "First post"}
	require.NoError(t, tx.HasMany[integrationPost](&user2, "Posts").Create(&firstPost))
	secondPost := integrationPost{ID: 2, Name: "Second post"}
	require.NoError(t, tx.HasMany[integrationPost](&user1, "Posts").Create(&secondPost))

	byPost, err := tx.Query[integrationUser]().Join("posts", "users.id", "=", "posts.user_id").PluckMap[uint64, string]("posts.name", "posts.id")
	require.NoError(t, err)
	assert.Equal(t, map[uint64]string{1: "First post", 2: "Second post"}, byPost)

	byUser, err := tx.Query[integrationUser]().Join("posts", "users.id", "=", "posts.user_id").PluckMap[uint64, string]("posts.name", "users.id")
	require.NoError(t, err)
	assert.Equal(t, map[uint64]string{2: "First post", 1: "Second post"}, byUser)

	byEmail, err := tx.Query[integrationUser]().Join("posts", "users.id", "=", "posts.user_id").PluckMap[string, string]("posts.name", "users.email AS user_email")
	require.NoError(t, err)
	assert.Equal(t, map[string]string{"abigailotwell@gmail.com": "First post", "taylorotwell@gmail.com": "Second post"}, byEmail)
}

func TestIntegration_PluckWithColumnNameContainingASpace(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	require.NoError(t, cloneEngineQuery(t, tx).Model(&integrationUserWithSpaceInColumnName{}).Create(map[string]any{"id": 1, "email address": "taylorotwell@gmail.com"}))
	require.NoError(t, cloneEngineQuery(t, tx).Model(&integrationUserWithSpaceInColumnName{}).Create(map[string]any{"id": 2, "email address": "abigailotwell@gmail.com"}))

	emails, err := tx.Query[integrationUserWithSpaceInColumnName]().Oldest("id").PluckValues[string]("users_with_space_in_column_name.email address")
	require.NoError(t, err)
	assert.Equal(t, []string{"taylorotwell@gmail.com", "abigailotwell@gmail.com"}, emails)

	keyed, err := tx.Query[integrationUserWithSpaceInColumnName]().Oldest("id").PluckMap[uint64, string]("email address", "id")
	require.NoError(t, err)
	assert.Equal(t, map[uint64]string{1: "taylorotwell@gmail.com", 2: "abigailotwell@gmail.com"}, keyed)
}

func TestIntegration_FindOrFail(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"id": 1, "email": "taylorotwell@gmail.com"},
		map[string]any{"id": 2, "email": "abigailotwell@gmail.com"},
	)

	single, err := tx.Query[integrationUser]().FindOrFail(1)
	require.NoError(t, err)
	require.NotNil(t, single)
	assert.Equal(t, "taylorotwell@gmail.com", single.Email)

	multiple, err := tx.Query[integrationUser]().FindManyOrFail([]any{1, 2})
	require.NoError(t, err)
	require.Len(t, multiple, 2)
	assert.Equal(t, uint64(1), multiple[0].ID)
	assert.Equal(t, uint64(2), multiple[1].ID)
}

func TestIntegration_FindOrFailWithSingleIdThrowsModelNotFoundException(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	_, err := tx.Query[integrationUser]().FindOrFail(1)
	require.Error(t, err)
	assert.ErrorIs(t, err, errors.OrmRecordNotFound)
}

func TestIntegration_FindOrFailWithMultipleIdsThrowsModelNotFoundException(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx, map[string]any{"id": 1, "email": "taylorotwell@gmail.com"})

	_, err := tx.Query[integrationUser]().FindManyOrFail([]any{1, 2, 3})
	require.Error(t, err)

	assert.Contains(t, err.Error(), "No query results for model [integration.integrationUser]")
	assert.Contains(t, err.Error(), "2, 3")
}

func TestIntegration_FindOrFailWithMultipleIdsUsingCollectionThrowsModelNotFoundException(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx, map[string]any{"id": 1, "email": "taylorotwell@gmail.com"})

	_, err := tx.Query[integrationUser]().FindManyOrFail([]any{1, 1, 2, 3})
	require.Error(t, err)

	assert.Contains(t, err.Error(), "No query results for model [integration.integrationUser]")
	assert.Contains(t, err.Error(), "2, 3")
}

func TestIntegration_OneToOneRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	post := integrationPost{Name: "First Post"}
	require.NoError(t, tx.HasOne[integrationPost](&user, "Post").Create(&post))

	require.NoError(t, tx.Query[integrationUser]().Load(&user, "Post"))
	require.NotNil(t, user.Post)
	loadedPost := user.Post
	require.NoError(t, tx.Query[integrationPost]().Load(loadedPost, "User"))
	loadedUser := loadedPost.User
	require.NotNil(t, loadedUser)

	assert.Equal(t, "taylorotwell@gmail.com", loadedUser.Email)
	assert.Equal(t, "First Post", loadedPost.Name)

	require.NoError(t, tx.Query[integrationUser]().Load(loadedUser, "Post"))
	require.NotNil(t, loadedUser.Post)
	assert.Equal(t, "First Post", loadedUser.Post.Name)
}

func TestIntegration_IssetLoadsInRelationshipIfItIsntLoadedAlready(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	post := integrationPost{Name: "First Post"}
	require.NoError(t, tx.HasOne[integrationPost](&user, "Post").Create(&post))

	require.NoError(t, tx.Query[integrationUser]().LoadMissing(&user, "Post"))
	require.NotNil(t, user.Post)
	assert.Equal(t, "First Post", user.Post.Name)
}

func TestIntegration_OneToManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	for _, name := range []string{"First Post", "Second Post"} {
		post := integrationPost{Name: name}
		require.NoError(t, tx.HasMany[integrationPost](&user, "Posts").Create(&post))
	}

	require.NoError(t, tx.Query[integrationUser]().Load(&user, "Posts"))
	require.Len(t, user.Posts, 2)

	post2, err := tx.HasMany[integrationPost](&user, "Posts").Where("name", "Second Post").First()
	require.NoError(t, err)
	require.NotNil(t, post2)
	assert.Equal(t, "Second Post", post2.Name)
	require.NoError(t, tx.Query[integrationPost]().Load(post2, "User"))
	require.NotNil(t, post2.User)
	assert.Equal(t, "taylorotwell@gmail.com", post2.User.Email)
}

func TestIntegration_BasicModelHydration(t *testing.T) {
	defaultTx, secondTx := newMultiConnectionQueries(t)
	integrationSchema(t, defaultTx)
	integrationSchema(t, secondTx)

	user1 := integrationUser{Email: "taylorotwell@gmail.com"}
	require.NoError(t, secondTx.Query[integrationUser]().Save(&user1))

	user2 := integrationUser{Email: "abigailotwell@gmail.com"}
	require.NoError(t, secondTx.Query[integrationUser]().Save(&user2))

	defaultCount, err := defaultTx.Query[integrationUser]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(0), defaultCount)

	models, err := secondTx.Query[integrationUser]().
		Raw("SELECT * FROM users WHERE email = ?", "abigailotwell@gmail.com").
		Get()
	require.NoError(t, err)

	require.Len(t, models, 1)
	assert.Equal(t, "abigailotwell@gmail.com", models[0].Email)
}

func TestIntegration_FirstOrNewOnHasOneRelationShip(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user1 := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	post1, err := tx.HasOne[integrationPost](&user1, "Post").FirstOrNew(
		map[string]any{"name": "First Post"}, map[string]any{"name": "New Post"})
	require.NoError(t, err)
	require.NotNil(t, post1)
	assert.Equal(t, "New Post", post1.Name)

	user2 := integrationCreateUser(t, tx, "abigailotwell@gmail.com")
	seeded := integrationPost{Name: "First Post"}
	require.NoError(t, tx.HasOne[integrationPost](&user2, "Post").Create(&seeded))

	post2, err := tx.HasOne[integrationPost](&user2, "Post").FirstOrNew(
		map[string]any{"name": "First Post"}, map[string]any{"name": "New Post"})
	require.NoError(t, err)
	require.NotNil(t, post2)
	assert.Equal(t, "First Post", post2.Name)
	assert.Equal(t, seeded.ID, post2.ID)
}

func TestIntegration_FirstOrCreateOnHasOneRelationShip(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user1 := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	post1, err := tx.HasOne[integrationPost](&user1, "Post").FirstOrCreate(
		map[string]any{"name": "First Post"}, map[string]any{"name": "New Post"})
	require.NoError(t, err)
	require.NotNil(t, post1)
	assert.Equal(t, "New Post", post1.Name)

	user2 := integrationCreateUser(t, tx, "abigailotwell@gmail.com")
	seeded := integrationPost{Name: "First Post"}
	require.NoError(t, tx.HasOne[integrationPost](&user2, "Post").Create(&seeded))

	post2, err := tx.HasOne[integrationPost](&user2, "Post").FirstOrCreate(
		map[string]any{"name": "First Post"}, map[string]any{"name": "New Post"})
	require.NoError(t, err)
	require.NotNil(t, post2)
	assert.Equal(t, "First Post", post2.Name)
	assert.Equal(t, seeded.ID, post2.ID)
}

func TestIntegration_HasOnSelfReferencingBelongsToManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	integrationCreateFriend(t, tx, &user, "abigailotwell@gmail.com")

	logged, ctx := integrationWithQueryLog(tx)

	results, err := logged.Query[integrationUser]().Has("Friends").Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "taylorotwell@gmail.com", results[0].Email)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `select * from "users" where exists (select * from "users" as "laravel_reserved_0" inner join "friends" on "laravel_reserved_0"."id" = "friends"."friend_id" where "users"."id" = "friends"."user_id")`, normalizeSelfAlias(logs[0].Query))
}

func TestIntegration_WhereHasOnSelfReferencingBelongsToManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	integrationCreateFriend(t, tx, &user, "abigailotwell@gmail.com")

	results, err := tx.Query[integrationUser]().WhereHasRel[integrationUser]("Friends", func(q contractsorm.Query[integrationUser]) contractsorm.Query[integrationUser] {
		return q.Where("email", "abigailotwell@gmail.com")
	}).Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "taylorotwell@gmail.com", results[0].Email)
}

func TestIntegration_WithWhereHasOnSelfReferencingBelongsToManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	integrationCreateFriend(t, tx, &user, "abigailotwell@gmail.com")

	results, err := tx.Query[integrationUser]().WithWhereHasRel[integrationUser]("Friends", func(q contractsorm.Query[integrationUser]) contractsorm.Query[integrationUser] {
		return q.Where("email", "abigailotwell@gmail.com")
	}).Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "taylorotwell@gmail.com", results[0].Email)
	require.Len(t, results[0].Friends, 1)
	assert.Equal(t, "abigailotwell@gmail.com", results[0].Friends[0].Email)
}

func TestIntegration_HasOnNestedSelfReferencingBelongsToManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedFriendsChain(t, tx)

	logged, ctx := integrationWithQueryLog(tx)

	results, err := logged.Query[integrationUser]().Has("Friends.Friends").Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "taylorotwell@gmail.com", results[0].Email)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `select * from "users" where exists (select * from "users" as "laravel_reserved_0" inner join "friends" on "laravel_reserved_0"."id" = "friends"."friend_id" where "users"."id" = "friends"."user_id" and exists (select * from "users" inner join "friends" on "users"."id" = "friends"."friend_id" where "laravel_reserved_0"."id" = "friends"."user_id"))`, normalizeSelfAlias(logs[0].Query))
}

func TestIntegration_WhereHasOnNestedSelfReferencingBelongsToManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedFriendsChain(t, tx)

	results, err := tx.Query[integrationUser]().WhereHasRel[integrationUser]("Friends.Friends", func(q contractsorm.Query[integrationUser]) contractsorm.Query[integrationUser] {
		return q.Where("email", "foo@gmail.com")
	}).Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "taylorotwell@gmail.com", results[0].Email)
}

func TestIntegration_WithWhereHasOnNestedSelfReferencingBelongsToManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedFriendsChain(t, tx)

	results, err := tx.Query[integrationUser]().WithWhereHasRel[integrationUser]("Friends.Friends", func(q contractsorm.Query[integrationUser]) contractsorm.Query[integrationUser] {
		return q.Where("email", "foo@gmail.com")
	}).Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "taylorotwell@gmail.com", results[0].Email)
	require.Len(t, results[0].Friends, 1)
	assert.Equal(t, "abigailotwell@gmail.com", results[0].Friends[0].Email)
	require.Len(t, results[0].Friends[0].Friends, 1)
	assert.Equal(t, "foo@gmail.com", results[0].Friends[0].Friends[0].Email)
}

func TestIntegration_HasOnSelfReferencingBelongsToManyRelationshipWithWherePivot(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	integrationCreateFriend(t, tx, &user, "abigailotwell@gmail.com")

	logged, ctx := integrationWithQueryLog(tx)

	results, err := logged.Query[integrationUser]().Has("FriendsOne").Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "taylorotwell@gmail.com", results[0].Email)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `select * from "users" where exists (select * from "users" as "laravel_reserved_0" inner join "friends" on "laravel_reserved_0"."id" = "friends"."friend_id" where "users"."id" = "friends"."user_id" and "friends"."user_id" = 1)`, normalizeSelfAlias(logs[0].Query))
}

func TestIntegration_HasOnNestedSelfReferencingBelongsToManyRelationshipWithWherePivot(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedFriendsChain(t, tx)

	logged, ctx := integrationWithQueryLog(tx)

	results, err := logged.Query[integrationUser]().Has("FriendsOne.FriendsTwo").Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "taylorotwell@gmail.com", results[0].Email)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `select * from "users" where exists (select * from "users" as "laravel_reserved_0" inner join "friends" on "laravel_reserved_0"."id" = "friends"."friend_id" where "users"."id" = "friends"."user_id" and exists (select * from "users" inner join "friends" on "users"."id" = "friends"."friend_id" where "laravel_reserved_0"."id" = "friends"."user_id" and "friends"."user_id" = 2) and "friends"."user_id" = 1)`, normalizeSelfAlias(logs[0].Query))
}

func TestIntegration_HasOnSelfReferencingBelongsToRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	parentPost := integrationPost{Name: "Parent Post", UserID: 1}
	require.NoError(t, tx.Query[integrationPost]().Create(&parentPost))
	require.NoError(t, tx.Query[integrationPost]().Create(&integrationPost{Name: "Child Post", ParentID: parentPost.ID, UserID: 2}))

	logged, ctx := integrationWithQueryLog(tx)

	results, err := logged.Query[integrationPost]().Has("ParentPost").Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "Child Post", results[0].Name)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `select * from "posts" where exists (select * from "posts" as "laravel_reserved_0" where "laravel_reserved_0"."id" = "posts"."parent_id")`, normalizeSelfAlias(logs[0].Query))
}

func TestIntegration_AggregatedValuesOfDatetimeField(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"id": 1, "email": "test1@test.test", "created_at": "2016-08-10 09:21:00", "updated_at": "2016-08-10 09:21:00"},
		map[string]any{"id": 2, "email": "test2@test.test", "created_at": "2016-08-01 12:00:00", "updated_at": "2016-08-01 12:00:00"},
	)

	var maxCreated, minCreated string
	require.NoError(t, tx.Query[integrationUser]().Max("created_at", &maxCreated))
	assert.Equal(t, "2016-08-10 09:21:00", maxCreated)
	require.NoError(t, tx.Query[integrationUser]().Min("created_at", &minCreated))
	assert.Equal(t, "2016-08-01 12:00:00", minCreated)
}

func TestIntegration_WhereHasOnSelfReferencingBelongsToRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	parentPost := integrationPost{Name: "Parent Post", UserID: 1}
	require.NoError(t, tx.Query[integrationPost]().Create(&parentPost))
	require.NoError(t, tx.Query[integrationPost]().Create(&integrationPost{Name: "Child Post", ParentID: parentPost.ID, UserID: 2}))

	results, err := tx.Query[integrationPost]().WhereHasRel[integrationPost]("ParentPost", func(q contractsorm.Query[integrationPost]) contractsorm.Query[integrationPost] {
		return q.Where("name", "Parent Post")
	}).Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "Child Post", results[0].Name)
}

func TestIntegration_WithWhereHasOnSelfReferencingBelongsToRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	parentPost := integrationPost{Name: "Parent Post", UserID: 1}
	require.NoError(t, tx.Query[integrationPost]().Create(&parentPost))
	require.NoError(t, tx.Query[integrationPost]().Create(&integrationPost{Name: "Child Post", ParentID: parentPost.ID, UserID: 2}))

	results, err := tx.Query[integrationPost]().WithWhereHasRel[integrationPost]("ParentPost", func(q contractsorm.Query[integrationPost]) contractsorm.Query[integrationPost] {
		return q.Where("name", "Parent Post")
	}).Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "Child Post", results[0].Name)
	require.NotNil(t, results[0].ParentPost)
	assert.Equal(t, "Parent Post", results[0].ParentPost.Name)
}

func TestIntegration_HasOnNestedSelfReferencingBelongsToRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPostChain(t, tx)

	results, err := tx.Query[integrationPost]().Has("ParentPost.ParentPost").Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "Child Post", results[0].Name)
}

func TestIntegration_WhereHasOnNestedSelfReferencingBelongsToRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPostChain(t, tx)

	results, err := tx.Query[integrationPost]().WhereHasRel[integrationPost]("ParentPost.ParentPost", func(q contractsorm.Query[integrationPost]) contractsorm.Query[integrationPost] {
		return q.Where("name", "Grandparent Post")
	}).Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "Child Post", results[0].Name)
}

func TestIntegration_WithWhereHasOnNestedSelfReferencingBelongsToRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPostChain(t, tx)

	results, err := tx.Query[integrationPost]().WithWhereHasRel[integrationPost]("ParentPost.ParentPost", func(q contractsorm.Query[integrationPost]) contractsorm.Query[integrationPost] {
		return q.Where("name", "Grandparent Post")
	}).Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "Child Post", results[0].Name)
	require.NotNil(t, results[0].ParentPost)
	assert.Equal(t, "Parent Post", results[0].ParentPost.Name)
	require.NotNil(t, results[0].ParentPost.ParentPost)
	assert.Equal(t, "Grandparent Post", results[0].ParentPost.ParentPost.Name)
}

func TestIntegration_HasOnSelfReferencingHasManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	parentPost := integrationPost{Name: "Parent Post", UserID: 1}
	require.NoError(t, tx.Query[integrationPost]().Create(&parentPost))
	require.NoError(t, tx.Query[integrationPost]().Create(&integrationPost{Name: "Child Post", ParentID: parentPost.ID, UserID: 2}))

	logged, ctx := integrationWithQueryLog(tx)

	results, err := logged.Query[integrationPost]().Has("ChildPosts").Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "Parent Post", results[0].Name)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `select * from "posts" where exists (select * from "posts" as "laravel_reserved_0" where "posts"."id" = "laravel_reserved_0"."parent_id")`, normalizeSelfAlias(logs[0].Query))
}

func TestIntegration_WhereHasOnSelfReferencingHasManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	parentPost := integrationPost{Name: "Parent Post", UserID: 1}
	require.NoError(t, tx.Query[integrationPost]().Create(&parentPost))
	require.NoError(t, tx.Query[integrationPost]().Create(&integrationPost{Name: "Child Post", ParentID: parentPost.ID, UserID: 2}))

	results, err := tx.Query[integrationPost]().WhereHasRel[integrationPost]("ChildPosts", func(q contractsorm.Query[integrationPost]) contractsorm.Query[integrationPost] {
		return q.Where("name", "Child Post")
	}).Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "Parent Post", results[0].Name)
}

func TestIntegration_WithWhereHasOnSelfReferencingHasManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	parentPost := integrationPost{Name: "Parent Post", UserID: 1}
	require.NoError(t, tx.Query[integrationPost]().Create(&parentPost))
	require.NoError(t, tx.Query[integrationPost]().Create(&integrationPost{Name: "Child Post", ParentID: parentPost.ID, UserID: 2}))

	results, err := tx.Query[integrationPost]().WithWhereHasRel[integrationPost]("ChildPosts", func(q contractsorm.Query[integrationPost]) contractsorm.Query[integrationPost] {
		return q.Where("name", "Child Post")
	}).Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "Parent Post", results[0].Name)
	require.Len(t, results[0].ChildPosts, 1)
	assert.Equal(t, "Child Post", results[0].ChildPosts[0].Name)
}

func TestIntegration_HasOnNestedSelfReferencingHasManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPostChain(t, tx)

	logged, ctx := integrationWithQueryLog(tx)

	results, err := logged.Query[integrationPost]().Has("ChildPosts.ChildPosts").Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "Grandparent Post", results[0].Name)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `select * from "posts" where exists (select * from "posts" as "laravel_reserved_0" where "posts"."id" = "laravel_reserved_0"."parent_id" and exists (select * from "posts" where "laravel_reserved_0"."id" = "posts"."parent_id"))`, normalizeSelfAlias(logs[0].Query))
}

func TestIntegration_WhereHasOnNestedSelfReferencingHasManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPostChain(t, tx)

	results, err := tx.Query[integrationPost]().WhereHasRel[integrationPost]("ChildPosts.ChildPosts", func(q contractsorm.Query[integrationPost]) contractsorm.Query[integrationPost] {
		return q.Where("name", "Child Post")
	}).Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "Grandparent Post", results[0].Name)
}

func TestIntegration_WithWhereHasOnNestedSelfReferencingHasManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedPostChain(t, tx)

	results, err := tx.Query[integrationPost]().WithWhereHasRel[integrationPost]("ChildPosts.ChildPosts", func(q contractsorm.Query[integrationPost]) contractsorm.Query[integrationPost] {
		return q.Where("name", "Child Post")
	}).Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, "Grandparent Post", results[0].Name)
	require.Len(t, results[0].ChildPosts, 1)
	assert.Equal(t, "Parent Post", results[0].ChildPosts[0].Name)
	require.Len(t, results[0].ChildPosts[0].ChildPosts, 1)
	assert.Equal(t, "Child Post", results[0].ChildPosts[0].ChildPosts[0].Name)
}

func TestIntegration_HasWithNonWhereBindings(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationUser{ID: 1, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationUser]().Create(&user))

	post := integrationPost{Name: "Post 2"}
	require.NoError(t, tx.HasMany[integrationPost](&user, "Posts").Create(&post))
	photo := integrationPhoto{Name: "photo.jpg"}
	require.NoError(t, tx.MorphMany[integrationPhoto](&post, "Photos").Create(&photo))

	q := tx.Query[integrationUser]().Has("PostWithPhotos")

	sqlStr := q.ToSql().Get()
	bindings := q.Unwrap().(*databasegorm.OrmBuilder).ToBase().GetBindings()
	assert.Equal(t, `select * from "users" where exists (select * from "posts" where "users"."id" = "posts"."user_id")`, sqlStr)
	assert.Equal(t, strings.Count(sqlStr, "?"), len(bindings))

	users, err := q.Get()
	require.NoError(t, err)
	require.Len(t, users, 1)
	assert.Equal(t, "taylorotwell@gmail.com", users[0].Email)
}

func TestIntegration_HasOnMorphToRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)
	integrationMorphMap(t)

	post := integrationPost{Name: "Morph Post", UserID: 1}
	require.NoError(t, tx.Query[integrationPost]().Create(&post))

	photo := integrationPhoto{Name: "Morph Photo"}
	require.NoError(t, tx.MorphMany[integrationPhoto](&post, "Photos").Create(&photo))

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	userPhoto := integrationPhoto{Name: "User Photo"}
	require.NoError(t, tx.MorphMany[integrationPhoto](&user, "Photos").Create(&userPhoto))
	dangling := integrationPhoto{Name: "Dangling Post Photo", ImageableType: "post", ImageableID: 99}
	require.NoError(t, tx.Query[integrationPhoto]().Create(&dangling))
	require.NoError(t, cloneEngineQuery(t, tx).Model(&integrationPhoto{}).Create(map[string]any{
		"name": "Blank Photo", "imageable_type": "", "imageable_id": 0,
	}))

	ctx := databasedb.EnableQueryLog(context.Background())

	photos, err := tx.WithContext(ctx).Query[integrationPhoto]().Has("Imageable").OrderBy("id").Get()
	require.NoError(t, err)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the distinct read and the statement")
	assert.Equal(t, `select distinct "imageable_type" from "photos"`, logs[0].Query)
	assert.Equal(t, `select * from "photos" where (("photos"."imageable_type" = 'post' and exists (select * from "posts" where "photos"."imageable_id" = "posts"."id")) or ("photos"."imageable_type" = 'user' and exists (select * from "users" where "photos"."imageable_id" = "users"."id"))) order by "id" asc`, logs[1].Query)

	require.Len(t, photos, 2)
	assert.Equal(t, "Morph Photo", photos[0].Name)
	assert.Equal(t, "User Photo", photos[1].Name)

	ctx = databasedb.EnableQueryLog(context.Background())
	missing, err := tx.WithContext(ctx).Query[integrationPhoto]().DoesntHave("Imageable").OrderBy("id").Get()
	require.NoError(t, err)

	logs = databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the distinct read and the statement")
	assert.Equal(t, `select * from "photos" where (("photos"."imageable_type" = 'post' and not exists (select * from "posts" where "photos"."imageable_id" = "posts"."id")) or ("photos"."imageable_type" = 'user' and not exists (select * from "users" where "photos"."imageable_id" = "users"."id")) or "photos"."imageable_type" is null) order by "id" asc`, logs[1].Query)

	require.Len(t, missing, 1)
	assert.Equal(t, "Dangling Post Photo", missing[0].Name)
}

func TestIntegration_BelongsToManyRelationshipModelsAreProperlyHydratedWithSoleQuery(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationUserWithCustomFriendPivot{Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationUserWithCustomFriendPivot]().Create(&user))

	friend := integrationUserWithCustomFriendPivot{Email: "abigailotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationUserWithCustomFriendPivot]().Create(&friend))
	require.NoError(t, tx.Many2Many[integrationUserWithCustomFriendPivot](&user, "Friends").Attach([]any{friend.ID}))

	friends, err := tx.Many2Many[integrationUserWithCustomFriendPivot](&user, "Friends").Get()
	require.NoError(t, err)
	require.Len(t, friends, 1)
	assert.Equal(t, user.ID, friends[0].Pivot.UserID)
	assert.Equal(t, friend.ID, friends[0].Pivot.FriendID)

	soleFriend, err := tx.Many2Many[integrationUserWithCustomFriendPivot](&user, "Friends").Where("email", "abigailotwell@gmail.com").Sole()
	require.NoError(t, err)
	require.NotNil(t, soleFriend)
	assert.Equal(t, user.ID, soleFriend.Pivot.UserID)
	assert.Equal(t, friend.ID, soleFriend.Pivot.FriendID)
}

func TestIntegration_BelongsToManyRelationshipMissingModelExceptionWithSoleQueryWorks(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")

	_, err := tx.Many2Many[integrationUser](&user, "Friends").Where("email", "abigailotwell@gmail.com").Sole()
	require.Error(t, err)
	assert.ErrorIs(t, err, errors.OrmRecordNotFound)
}

func TestIntegration_BelongsToManyRelationshipModelsAreProperlyHydratedOverChunkedRequest(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	friend := integrationCreateFriend(t, tx, &user, "abigailotwell@gmail.com")

	first, err := tx.Query[integrationUser]().First()
	require.NoError(t, err)
	require.NotNil(t, first)

	pages := 0
	require.NoError(t, tx.Many2Many[integrationUser](first, "Friends").Chunk(2, func(friends []integrationUser, page int) error {
		pages++
		require.Len(t, friends, 1)
		assert.Equal(t, "abigailotwell@gmail.com", friends[0].Email)
		assert.Equal(t, user.ID, friends[0].Pivot.UserID)
		assert.Equal(t, friend.ID, friends[0].Pivot.FriendID)

		return nil
	}))
	assert.Equal(t, 1, pages)
}

func TestIntegration_BelongsToManyRelationshipModelsAreProperlyHydratedOverEachRequest(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	friend := integrationCreateFriend(t, tx, &user, "abigailotwell@gmail.com")

	seen := 0
	require.NoError(t, tx.Many2Many[integrationUser](&user, "Friends").Each(func(results *integrationUser, index int) error {
		seen++
		assert.Equal(t, "abigailotwell@gmail.com", results.Email)
		assert.Equal(t, user.ID, results.Pivot.UserID)
		assert.Equal(t, friend.ID, results.Pivot.FriendID)

		return nil
	}))
	assert.Equal(t, 1, seen)
}

func TestIntegration_BelongsToManyRelationshipModelsAreProperlyHydratedOverCursorRequest(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	friend := integrationCreateFriend(t, tx, &user, "abigailotwell@gmail.com")

	seen := 0
	for row := range tx.Many2Many[integrationUser](&user, "Friends").Cursor() {
		require.NoError(t, row.Err())

		result := integrationUser{}
		require.NoError(t, row.Scan(&result))
		assert.Equal(t, "abigailotwell@gmail.com", result.Email)
		assert.Equal(t, user.ID, result.Pivot.UserID)
		assert.Equal(t, friend.ID, result.Pivot.FriendID)
		seen++
	}
	assert.Equal(t, 1, seen)
}

func TestIntegration_WhereAttachedTo(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"email": "user1@gmail.com"},
		map[string]any{"email": "user2@gmail.com"},
		map[string]any{"email": "user3@gmail.com"})
	seeded, err := tx.Query[integrationUser]().OrderBy("id").Get()
	require.NoError(t, err)
	require.Len(t, seeded, 3)
	user1, user2, user3 := seeded[0], seeded[1], seeded[2]

	status := int64(3)
	achievement1 := integrationAchievement{Status: &status}
	require.NoError(t, tx.Query[integrationAchievement]().Create(&achievement1))
	achievement2 := integrationAchievement{}
	require.NoError(t, tx.Query[integrationAchievement]().Create(&achievement2))
	achievement3 := integrationAchievement{}
	require.NoError(t, tx.Query[integrationAchievement]().Create(&achievement3))

	require.NoError(t, tx.Many2Many[integrationAchievement](&user1, "integrationAchievements").Attach([]any{achievement1.ID}))
	require.NoError(t, tx.Many2Many[integrationAchievement](&user2, "integrationAchievements").Attach([]any{achievement1.ID, achievement3.ID}))
	require.NoError(t, tx.Many2Many[integrationAchievement](&user3, "integrationAchievements").Attach([]any{achievement2.ID, achievement3.ID}))

	ctx := databasedb.EnableQueryLog(context.Background())

	attachedToAchievement1, err := tx.WithContext(ctx).Query[integrationUser]().WhereAttachedTo(&achievement1).Get()
	require.NoError(t, err)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `select * from "users" where exists (select * from "achievements" inner join "eloquent_test_achievement_eloquent_test_user" on "achievements"."id" = "eloquent_test_achievement_eloquent_test_user"."eloquent_test_achievement_id" where "users"."id" = "eloquent_test_achievement_eloquent_test_user"."eloquent_test_user_id" and "achievements"."id" in (1))`, logs[0].Query)

	require.Len(t, attachedToAchievement1, 2)
	assert.ElementsMatch(t, []uint64{user1.ID, user2.ID}, []uint64{attachedToAchievement1[0].ID, attachedToAchievement1[1].ID})

	ctx2 := databasedb.EnableQueryLog(context.Background())

	attachedToUsers, err := tx.WithContext(ctx2).Query[integrationAchievement]().WhereAttachedToCollection([]integrationUser{user1, user2}).Get()
	require.NoError(t, err)

	logs2 := databasedb.GetQueryLog(ctx2)
	require.Len(t, logs2, 1)
	assert.Equal(t, `select * from "achievements" where exists (select * from "users" inner join "eloquent_test_achievement_eloquent_test_user" on "users"."id" = "eloquent_test_achievement_eloquent_test_user"."eloquent_test_user_id" where "achievements"."id" = "eloquent_test_achievement_eloquent_test_user"."eloquent_test_achievement_id" and "users"."id" in (1, 2))`, logs2[0].Query)

	require.Len(t, attachedToUsers, 2)
	assert.ElementsMatch(t, []uint64{achievement1.ID, achievement3.ID}, []uint64{attachedToUsers[0].ID, attachedToUsers[1].ID})
}

func TestIntegration_BasicHasManyEagerLoading(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	post := integrationPost{Name: "First Post"}
	require.NoError(t, tx.HasMany[integrationPost](&user, "Posts").Create(&post))

	users, err := tx.Query[integrationUser]().With("Posts").Where("email", "taylorotwell@gmail.com").Get()
	require.NoError(t, err)
	require.Len(t, users, 1)
	require.NotNil(t, users[0].Posts)
	require.Len(t, users[0].Posts, 1)
	assert.Equal(t, "First Post", users[0].Posts[0].Name)

	posts, err := tx.Query[integrationPost]().With("User").Where("name", "First Post").Get()
	require.NoError(t, err)
	require.Len(t, posts, 1)
	require.NotNil(t, posts[0].User)
	assert.Equal(t, "taylorotwell@gmail.com", posts[0].User.Email)
}

func TestIntegration_BasicNestedSelfReferencingHasManyEagerLoading(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	post := integrationPost{Name: "First Post"}
	require.NoError(t, tx.HasMany[integrationPost](&user, "Posts").Create(&post))
	child := integrationPost{Name: "Child Post", UserID: user.ID}
	require.NoError(t, tx.HasMany[integrationPost](&post, "ChildPosts").Create(&child))

	users, err := tx.Query[integrationUser]().With("Posts.ChildPosts").Where("email", "taylorotwell@gmail.com").Get()
	require.NoError(t, err)
	require.Len(t, users, 1)
	require.Len(t, users[0].Posts, 2)
	first := users[0].Posts[0]
	require.NotNil(t, first)
	assert.Equal(t, "First Post", first.Name)
	require.NotNil(t, first.ChildPosts)
	require.Len(t, first.ChildPosts, 1)
	assert.Equal(t, "Child Post", first.ChildPosts[0].Name)

	posts, err := tx.Query[integrationPost]().With("ParentPost.User").Where("name", "Child Post").Get()
	require.NoError(t, err)
	require.Len(t, posts, 1)
	require.NotNil(t, posts[0].ParentPost)
	require.NotNil(t, posts[0].ParentPost.User)
	assert.Equal(t, "taylorotwell@gmail.com", posts[0].ParentPost.User.Email)
}

func TestIntegration_BasicMorphManyRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)
	integrationMorphMap(t)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	for _, name := range []string{"Avatar 1", "Avatar 2"} {
		photo := integrationPhoto{Name: name}
		require.NoError(t, tx.MorphMany[integrationPhoto](&user, "Photos").Create(&photo))
	}
	post := integrationPost{Name: "First Post"}
	require.NoError(t, tx.HasMany[integrationPost](&user, "Posts").Create(&post))
	for _, name := range []string{"Hero 1", "Hero 2"} {
		photo := integrationPhoto{Name: name}
		require.NoError(t, tx.MorphMany[integrationPhoto](&post, "Photos").Create(&photo))
	}

	require.NoError(t, tx.Query[integrationUser]().Load(&user, "Photos"))
	require.Len(t, user.Photos, 2)
	assert.Equal(t, "Avatar 1", user.Photos[0].Name)
	assert.Equal(t, "Avatar 2", user.Photos[1].Name)
	require.NoError(t, tx.Query[integrationPost]().Load(&post, "Photos"))
	require.Len(t, post.Photos, 2)
	assert.Equal(t, "Hero 1", post.Photos[0].Name)
	assert.Equal(t, "Hero 2", post.Photos[1].Name)

	photos, err := tx.Query[integrationPhoto]().OrderBy("name").Get()
	require.NoError(t, err)
	require.Len(t, photos, 4)
	for i := range photos {
		require.NoError(t, tx.Query[integrationPhoto]().Load(&photos[i], "Imageable"))
	}

	imageableUser, ok := photos[0].Imageable.(*integrationUser)
	require.True(t, ok, "photos[0]->imageable must be the user")
	imageablePost, ok := photos[2].Imageable.(*integrationPost)
	require.True(t, ok, "photos[2]->imageable must be the post")
	secondUser, ok := photos[1].Imageable.(*integrationUser)
	require.True(t, ok)
	assert.Equal(t, "taylorotwell@gmail.com", secondUser.Email)
	fourthPost, ok := photos[3].Imageable.(*integrationPost)
	require.True(t, ok)
	assert.Equal(t, "First Post", fourthPost.Name)
	assert.Equal(t, uint64(1), imageableUser.ID)
	assert.Equal(t, uint64(1), imageablePost.ID)
}

func TestIntegration_MorphMapIsUsedForCreatingAndFetchingThroughRelation(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)
	integrationMorphMap(t)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	for _, name := range []string{"Avatar 1", "Avatar 2"} {
		photo := integrationPhoto{Name: name}
		require.NoError(t, tx.MorphMany[integrationPhoto](&user, "Photos").Create(&photo))
	}
	post := integrationPost{Name: "First Post"}
	require.NoError(t, tx.HasMany[integrationPost](&user, "Posts").Create(&post))
	for _, name := range []string{"Hero 1", "Hero 2"} {
		photo := integrationPhoto{Name: name}
		require.NoError(t, tx.MorphMany[integrationPhoto](&post, "Photos").Create(&photo))
	}

	require.NoError(t, tx.Query[integrationUser]().Load(&user, "Photos"))
	require.Len(t, user.Photos, 2)
	assert.Equal(t, "Avatar 1", user.Photos[0].Name)
	assert.Equal(t, "Avatar 2", user.Photos[1].Name)
	require.NoError(t, tx.Query[integrationPost]().Load(&post, "Photos"))
	require.Len(t, post.Photos, 2)
	assert.Equal(t, "Hero 1", post.Photos[0].Name)
	assert.Equal(t, "Hero 2", post.Photos[1].Name)

	assert.Equal(t, "user", user.Photos[0].ImageableType)
	assert.Equal(t, "user", user.Photos[1].ImageableType)
	assert.Equal(t, "post", post.Photos[0].ImageableType)
	assert.Equal(t, "post", post.Photos[1].ImageableType)
}

func TestIntegration_MorphMapIsUsedWhenFetchingParent(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)
	integrationMorphMap(t)

	user := integrationCreateUser(t, tx, "taylorotwell@gmail.com")
	photo := integrationPhoto{Name: "Avatar 1"}
	require.NoError(t, tx.MorphMany[integrationPhoto](&user, "Photos").Create(&photo))

	first, err := tx.Query[integrationPhoto]().First()
	require.NoError(t, err)
	require.NotNil(t, first)
	assert.Equal(t, "user", first.ImageableType)

	require.NoError(t, tx.Query[integrationPhoto]().Load(first, "Imageable"))
	_, ok := first.Imageable.(*integrationUser)
	require.True(t, ok, "imageable must resolve to the user through the morph map")
}

func TestIntegration_MorphMapIsMergedByDefault(t *testing.T) {
	morphmap.Reset()
	t.Cleanup(morphmap.Reset)

	map1 := map[string]any{"user": &integrationUser{}}
	map2 := map[string]any{"post": &integrationPost{}}

	databaseorm.MorphMap(map1)
	databaseorm.MorphMap(map2)

	expected := map[string]reflect.Type{
		"user": reflect.TypeOf(integrationUser{}),
		"post": reflect.TypeOf(integrationPost{}),
	}
	assert.Equal(t, expected, morphmap.All())
}

func TestIntegration_MorphMapOverwritesCurrentMap(t *testing.T) {
	morphmap.Reset()
	t.Cleanup(morphmap.Reset)

	map1 := map[string]any{"user": &integrationUser{}}
	map2 := map[string]any{"post": &integrationPost{}}

	databaseorm.MorphMap(map1, false)
	assert.Equal(t, map[string]reflect.Type{"user": reflect.TypeOf(integrationUser{})}, morphmap.All())

	databaseorm.MorphMap(map2, false)
	assert.Equal(t, map[string]reflect.Type{"post": reflect.TypeOf(integrationPost{})}, morphmap.All())
}

func TestIntegration_EmptyMorphToRelationship(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)
	integrationMorphMap(t)

	photo := integrationPhoto{Name: "Morph Photo"}
	ctx := databasedb.EnableQueryLog(context.Background())

	require.NoError(t, tx.WithContext(ctx).Query[integrationPhoto]().Load(&photo, "Imageable"))
	assert.Nil(t, photo.Imageable)
	assert.Empty(t, databasedb.GetQueryLog(ctx), "a MorphTo load with no type reads nothing")

	require.NoError(t, cloneEngineQuery(t, tx).Model(&integrationPhoto{}).Create(map[string]any{
		"name": "Morph Photo", "imageable_type": "", "imageable_id": 0,
	}))
	savedPhoto, err := tx.Query[integrationPhoto]().Where("name", "Morph Photo").First()
	require.NoError(t, err)
	require.NotNil(t, savedPhoto)
	require.NotZero(t, savedPhoto.ID)

	ctx = databasedb.EnableQueryLog(context.Background())
	require.NoError(t, tx.WithContext(ctx).Query[integrationPhoto]().Load(savedPhoto, "Imageable"))
	assert.Nil(t, savedPhoto.Imageable)
	assert.Empty(t, databasedb.GetQueryLog(ctx), "a MorphTo load with an empty type reads nothing")
}

func TestIntegration_SaveOrFail(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	date := carbon.NewDateTime(carbon.Parse("1970-01-01"))
	post := integrationPost{UserID: 1, Name: "Post", CreatedAt: date, UpdatedAt: date}

	require.NoError(t, tx.Query[integrationPost]().Save(&post))

	count, err := tx.Query[integrationPost]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestIntegration_SaveOrFailWithDuplicatedEntry(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	date := carbon.NewDateTime(carbon.Parse("1970-01-01"))
	require.NoError(t, tx.Query[integrationPost]().Create(&integrationPost{
		ID: 1, UserID: 1, Name: "Post", CreatedAt: date, UpdatedAt: date,
	}))

	duplicate := integrationPost{ID: 1, UserID: 1, Name: "Post", CreatedAt: date, UpdatedAt: date}
	err := tx.Query[integrationPost]().Create(&duplicate)
	require.Error(t, err)

	assert.Contains(t, err.Error(), "UNIQUE constraint failed: posts.id")
}

func TestIntegration_MultiInsertsWithDifferentValues(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	date := carbon.NewDateTime(carbon.Parse("1970-01-01"))
	require.NoError(t, tx.Query[integrationPost]().CreateMany([]integrationPost{
		{UserID: 1, Name: "Post", CreatedAt: date, UpdatedAt: date},
		{UserID: 2, Name: "Post", CreatedAt: date, UpdatedAt: date},
	}))

	count, err := tx.Query[integrationPost]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
}

func TestIntegration_MultiInsertsWithSameValues(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	date := carbon.NewDateTime(carbon.Parse("1970-01-01"))
	require.NoError(t, tx.Query[integrationPost]().CreateMany([]integrationPost{
		{UserID: 1, Name: "Post", CreatedAt: date, UpdatedAt: date},
		{UserID: 1, Name: "Post", CreatedAt: date, UpdatedAt: date},
	}))

	count, err := tx.Query[integrationPost]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(2), count)
}

func TestIntegration_NestedTransactions(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylor@laravel.com")

	outer, err := tx.BeginTransaction()
	require.NoError(t, err)
	inner, err := outer.BeginTransaction()
	require.NoError(t, err)

	user.Email = "otwell@laravel.com"
	require.NoError(t, inner.Query[integrationUser]().Save(&user))
	require.NoError(t, inner.Rollback())

	fresh, err := outer.Query[integrationUser]().Where("id", user.ID).First()
	require.NoError(t, err)
	require.NotNil(t, fresh)
	assert.Equal(t, "taylor@laravel.com", fresh.Email)
	require.NoError(t, outer.Commit())
}

func TestIntegration_NestedTransactionsUsingSaveOrFailWillSucceed(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationCreateUser(t, tx, "taylor@laravel.com")

	subTx, err := tx.BeginTransaction()
	require.NoError(t, err)

	user.Email = "otwell@laravel.com"
	require.NoError(t, subTx.Query[integrationUser]().Save(&user))

	fresh, err := subTx.Query[integrationUser]().Where("id", user.ID).First()
	require.NoError(t, err)
	require.NotNil(t, fresh)
	assert.Equal(t, "otwell@laravel.com", fresh.Email)
	assert.Equal(t, uint64(1), fresh.ID)

	require.NoError(t, subTx.Commit())
}

func TestIntegration_RelationsArePreloadedInGlobalScope(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationScopeUser{Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationScopeUser]().Create(&user))

	post := integrationPost{Name: "My Post"}
	require.NoError(t, tx.HasMany[integrationPost](&user, "Posts").Create(&post))

	result, err := tx.Query[integrationScopeUser]().
		ApplyScope("with_posts", integrationScopeUserWithPosts).First()
	require.NoError(t, err)
	require.NotNil(t, result)
	require.Len(t, result.Posts, 1)
	assert.Equal(t, "My Post", result.Posts[0].Name)
}

func TestIntegration_ModelIgnoredByGlobalScopeCanBeRefreshed(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationOmittingUser{ID: 1, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationOmittingUser]().Create(&user))

	hidden, err := tx.Query[integrationOmittingUser]().
		ApplyScope("omit_taylor", integrationOmittingUserScope).Where("id", 1).First()
	require.NoError(t, err)
	assert.Nil(t, hidden)

	fresh, err := tx.Query[integrationOmittingUser]().Fresh(&user)
	require.NoError(t, err)
	require.NotNil(t, fresh)
	assert.Equal(t, uint64(1), fresh.ID)
	assert.Equal(t, "taylorotwell@gmail.com", fresh.Email)
}

func TestIntegration_TheSoftDeleteScopeCanBeRemovedFromARead(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	user := integrationSoftUser{ID: 1, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationSoftUser]().Create(&user))

	_, err := tx.Query[integrationSoftUser]().Delete(&user)
	require.NoError(t, err)

	hidden, err := tx.Query[integrationSoftUser]().Where("id", user.ID).First()
	require.NoError(t, err)
	assert.Nil(t, hidden)

	found, err := tx.Query[integrationSoftUser]().
		RemoveScope(contractsorm.SoftDeletingScope).Where("id", user.ID).First()
	require.NoError(t, err)
	require.NotNil(t, found)
	assert.NotZero(t, found.ID)
}

func TestIntegration_ForPageBeforeIdCorrectlyPaginates(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"id": 1, "email": "taylorotwell@gmail.com"},
		map[string]any{"id": 2, "email": "abigailotwell@gmail.com"},
	)

	users, err := tx.Query[integrationUser]().OrderByDesc("id").Where("id", "<", 2).Limit(15).Get()
	require.NoError(t, err)
	require.NotEmpty(t, users)
	assert.Equal(t, uint64(1), users[0].ID)

	users, err = tx.Query[integrationUser]().OrderByDesc("id").Where("id", "<", 2).Limit(15).Get()
	require.NoError(t, err)
	require.NotEmpty(t, users)
	assert.Equal(t, uint64(1), users[0].ID)
}

func TestIntegration_ForPageAfterIdCorrectlyPaginates(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	integrationSeedUsers(t, tx,
		map[string]any{"id": 1, "email": "taylorotwell@gmail.com"},
		map[string]any{"id": 2, "email": "abigailotwell@gmail.com"},
	)

	users, err := tx.Query[integrationUser]().OrderBy("id").Where("id", ">", 1).Limit(15).Get()
	require.NoError(t, err)
	require.NotEmpty(t, users)
	assert.Equal(t, uint64(2), users[0].ID)

	users, err = tx.Query[integrationUser]().OrderBy("id").Where("id", ">", 1).Limit(15).Get()
	require.NoError(t, err)
	require.NotEmpty(t, users)
	assert.Equal(t, uint64(2), users[0].ID)
}

func TestIntegration_MorphToRelationsAcrossDatabaseConnections(t *testing.T) {
	defaultTx, secondTx := newMultiConnectionQueries(t)
	runRelationSchema(t, defaultTx,
		`create table test_orders (id integer primary key autoincrement, item_type varchar not null, item_id integer not null, created_at datetime null, updated_at datetime null)`,
	)
	runRelationSchema(t, secondTx,
		`create table test_items (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
	)

	morphmap.Reset()
	databaseorm.MorphMap(map[string]any{"item": &integrationItem{}})
	t.Cleanup(morphmap.Reset)

	item := integrationItem{ID: 1}
	require.NoError(t, defaultTx.Query[integrationItem]().Create(&item))

	order := integrationOrder{ID: 1, ItemType: "item", ItemID: 1}
	require.NoError(t, defaultTx.Query[integrationOrder]().Create(&order))

	eagerOrder, err := defaultTx.Query[integrationOrder]().With("Item").First()
	require.NoError(t, err)
	require.NotNil(t, eagerOrder)
	eagerItem, ok := eagerOrder.Item.(*integrationItem)
	require.True(t, ok, "With('Item') must resolve integrationItem from second_connection")
	assert.Equal(t, uint64(1), eagerItem.ID)

	lazyOrder, err := defaultTx.Query[integrationOrder]().First()
	require.NoError(t, err)
	require.NotNil(t, lazyOrder)
	require.NoError(t, defaultTx.Query[integrationOrder]().Load(lazyOrder, "Item"))
	lazyItem, ok := lazyOrder.Item.(*integrationItem)
	require.True(t, ok, "Load(&order, 'Item') must resolve integrationItem from second_connection")
	assert.Equal(t, uint64(1), lazyItem.ID)

	relatedItem, err := defaultTx.MorphTo[integrationItem](lazyOrder, "Item").First()
	require.NoError(t, err)
	require.NotNil(t, relatedItem)
	assert.Equal(t, uint64(1), relatedItem.ID)
}

func TestIntegration_EagerLoadedMorphToRelationsOnAnotherDatabaseConnection(t *testing.T) {
	defaultTx, secondTx := newMultiConnectionQueries(t)
	integrationSchema(t, defaultTx)
	integrationSchema(t, secondTx)
	integrationMorphMap(t)

	require.NoError(t, defaultTx.Query[integrationPost]().Create(&integrationPost{
		ID: 1, Name: "Default Connection Post", UserID: 1,
	}))
	require.NoError(t, defaultTx.Query[integrationPhoto]().Create(&integrationPhoto{
		ID: 1, ImageableType: "post", ImageableID: 1, Name: "Photo",
	}))

	require.NoError(t, secondTx.Query[integrationPost]().Create(&integrationPost{
		ID: 1, Name: "Second Connection Post", UserID: 1,
	}))
	require.NoError(t, secondTx.Query[integrationPhoto]().Create(&integrationPhoto{
		ID: 1, ImageableType: "post", ImageableID: 1, Name: "Photo",
	}))

	defaultPhoto, err := defaultTx.Query[integrationPhoto]().With("Imageable").First()
	require.NoError(t, err)
	require.NotNil(t, defaultPhoto)
	defaultConnectionPost, ok := defaultPhoto.Imageable.(*integrationPost)
	require.True(t, ok)
	assert.Equal(t, "Default Connection Post", defaultConnectionPost.Name)

	secondPhoto, err := secondTx.Query[integrationPhoto]().With("Imageable").First()
	require.NoError(t, err)
	require.NotNil(t, secondPhoto)
	secondConnectionPost, ok := secondPhoto.Imageable.(*integrationPost)
	require.True(t, ok)
	assert.Equal(t, "Second Connection Post", secondConnectionPost.Name)
}

func TestIntegration_BelongsToManyCustomPivot(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	example := func(id uint64, name, email string) integrationUserWithCustomFriendPivot {
		user := integrationUserWithCustomFriendPivot{ID: id, Name: &name, Email: email}
		require.NoError(t, tx.Query[integrationUserWithCustomFriendPivot]().Create(&user))

		return user
	}
	john := example(1, "John Doe", "johndoe@example.com")
	jane := example(2, "Jane Doe", "janedoe@example.com")
	jack := example(3, "Jack Doe", "jackdoe@example.com")
	jule := example(4, "Jule Doe", "juledoe@example.com")

	for _, level := range []integrationFriendLevel{
		{ID: 1, Level: "acquaintance"},
		{ID: 2, Level: "friend"},
		{ID: 3, Level: "bff"},
	} {
		level := level
		require.NoError(t, tx.Query[integrationFriendLevel]().Create(&level))
	}

	require.NoError(t, tx.Many2Many[integrationUserWithCustomFriendPivot](&john, "Friends").AttachWithPivot(map[any]map[string]any{
		jane.ID: {"friend_level_id": uint64(1)},
		jack.ID: {"friend_level_id": uint64(2)},
		jule.ID: {"friend_level_id": uint64(3)},
	}))

	johnWithFriends, err := tx.Query[integrationUserWithCustomFriendPivot]().Find(1)
	require.NoError(t, err)
	require.NotNil(t, johnWithFriends)
	require.NoError(t, tx.Query[integrationUserWithCustomFriendPivot]().Load(johnWithFriends, "Friends"))
	require.Len(t, johnWithFriends.Friends, 3)

	jackFriend := findCustomFriend(t, johnWithFriends.Friends, jack.ID)
	require.NoError(t, tx.Query[integrationFriendPivot]().Load(&jackFriend.Pivot, "Level"))
	require.NotNil(t, jackFriend.Pivot.Level)
	assert.Equal(t, "friend", jackFriend.Pivot.Level.Level)

	juleFriend := findCustomFriend(t, johnWithFriends.Friends, jule.ID)
	require.NoError(t, tx.Query[integrationFriendPivot]().Load(&juleFriend.Pivot, "Friend"))
	require.NotNil(t, juleFriend.Pivot.Friend)
	assert.Equal(t, "Jule Doe", integrationDeref(juleFriend.Pivot.Friend.Name))
}

func findCustomFriend(t *testing.T, friends []*integrationUserWithCustomFriendPivot, id uint64) *integrationUserWithCustomFriendPivot {
	t.Helper()

	for _, friend := range friends {
		if friend.ID == id {
			return friend
		}
	}

	t.Fatalf("friend %d not loaded", id)

	return nil
}

func TestIntegration_IsAfterRetrievingTheSameModel(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	saved := integrationCreateUser(t, tx, "taylorotwell@gmail.com")

	retrieved, err := tx.Query[integrationUser]().Find(saved.ID)
	require.NoError(t, err)
	require.NotNil(t, retrieved)

	assert.Equal(t, saved.ID, retrieved.ID)
}

func TestIntegration_FreshMethodOnModel(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	now := carbon.Now()
	carbon.SetTestNow(now)
	t.Cleanup(carbon.ClearTestNow)

	storedUser1 := integrationUser{ID: 1, Email: "taylorotwell@gmail.com", Birthday: carbon.NewDateTime(now)}
	require.NoError(t, tx.Query[integrationUser]().Create(&storedUser1))
	_, err := tx.Exec("update users set email = 'dev@mathieutu.ovh', name = 'Mathieu TUDISCO' where id = 1")
	require.NoError(t, err)

	freshStoredUser1, err := tx.Query[integrationUser]().Fresh(&storedUser1)
	require.NoError(t, err)
	require.NotNil(t, freshStoredUser1)
	assert.Equal(t, "taylorotwell@gmail.com", storedUser1.Email)
	assert.Equal(t, "dev@mathieutu.ovh", freshStoredUser1.Email)
	assert.Equal(t, "Mathieu TUDISCO", integrationDeref(freshStoredUser1.Name))
	require.NotNil(t, freshStoredUser1.Birthday)
	assert.Equal(t, now.ToDateTimeString(), freshStoredUser1.Birthday.ToDateTimeString())
	require.NotNil(t, freshStoredUser1.CreatedAt)
	require.NotNil(t, freshStoredUser1.UpdatedAt)
	assert.Equal(t, now.ToDateTimeString(), freshStoredUser1.CreatedAt.ToDateTimeString())
	assert.Equal(t, now.ToDateTimeString(), freshStoredUser1.UpdatedAt.ToDateTimeString())

	storedUser2 := integrationUser{ID: 2, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationUser]().Create(&storedUser2))
	_, err = tx.Exec("update users set email = 'dev@mathieutu.ovh' where id = 2")
	require.NoError(t, err)

	freshStoredUser2, err := tx.Query[integrationUser]().Fresh(&storedUser2)
	require.NoError(t, err)
	require.NotNil(t, freshStoredUser2)
	assert.Equal(t, "dev@mathieutu.ovh", freshStoredUser2.Email)
	assert.Nil(t, freshStoredUser2.Name, "the corpus's fresh snapshot has name null")

	notStoredUser := integrationUser{ID: 3, Email: "taylorotwell@gmail.com"}
	freshNotStoredUser, err := tx.Query[integrationUser]().Fresh(&notStoredUser)
	require.NoError(t, err)
	assert.Nil(t, freshNotStoredUser)
}

func TestIntegration_UpdatingChildModelTouchesParent(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()

	user := integrationTouchingUser{Model: databaseorm.Model{ID: 1}, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationTouchingUser]().Create(&user))

	createLogged, createCtx := integrationWithQueryLog(tx)

	post := integrationTouchingPost{Model: databaseorm.Model{ID: 1}, UserID: 1, Name: "Parent Post"}
	require.NoError(t, createLogged.Query[integrationTouchingPost]().Create(&post))

	createLogs := databasedb.GetQueryLog(createCtx)
	require.Len(t, createLogs, 3)
	assert.Contains(t, createLogs[0].Query, `insert into "posts"`)
	assert.Contains(t, createLogs[1].Query, `update "users" set "updated_at" =`)
	assert.Contains(t, createLogs[1].Query, `where "users"."id" = 1`)
	assert.Contains(t, createLogs[2].Query, `select * from "users" where "users"."id" = 1 limit 1`)

	require.NotNil(t, user.UpdatedAt)
	require.NotNil(t, post.UpdatedAt)
	assert.Equal(t, before.ToDateString(), user.UpdatedAt.ToDateString())
	assert.Equal(t, before.ToDateString(), post.UpdatedAt.ToDateString())

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	updateLogged, updateCtx := integrationWithQueryLog(tx)
	_, err := updateLogged.Query[integrationTouchingPost]().Model(&post).Update(map[string]any{"name": "Updated"})
	require.NoError(t, err)

	logs := databasedb.GetQueryLog(updateCtx)
	require.Len(t, logs, 2)
	assert.Contains(t, logs[0].Query, `update "posts" set "name" =`)
	assert.Contains(t, logs[1].Query, `update "users" set "updated_at" =`)
	assert.Contains(t, logs[1].Query, `where "users"."id" = 1`)

	reloadedPost := integrationReloadTouching[integrationTouchingPost](t, tx, 1)
	require.NotNil(t, reloadedPost.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedPost.UpdatedAt.ToDateTimeString(), "It is not touching model own timestamps.")

	reloadedUser := integrationReloadTouching[integrationTouchingUser](t, tx, 1)
	require.NotNil(t, reloadedUser.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedUser.UpdatedAt.ToDateTimeString(), "It is not touching models related timestamps.")
}

func TestIntegration_MultiLevelTouchingWorks(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()

	user := integrationTouchingUser{Model: databaseorm.Model{ID: 1}, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationTouchingUser]().Create(&user))
	post := integrationTouchingPost{Model: databaseorm.Model{ID: 1}, UserID: 1, Name: "Parent Post"}
	require.NoError(t, tx.Query[integrationTouchingPost]().Create(&post))

	require.NotNil(t, user.UpdatedAt)
	require.NotNil(t, post.UpdatedAt)
	assert.Equal(t, before.ToDateString(), user.UpdatedAt.ToDateString())
	assert.Equal(t, before.ToDateString(), post.UpdatedAt.ToDateString())

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	require.NoError(t, tx.Query[integrationTouchingComment]().Create(&integrationTouchingComment{PostID: 1, Content: "Comment content"}))

	reloadedPost := integrationReloadTouching[integrationTouchingPost](t, tx, 1)
	require.NotNil(t, reloadedPost.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedPost.UpdatedAt.ToDateTimeString(), "It is not touching models related timestamps.")

	reloadedUser := integrationReloadTouching[integrationTouchingUser](t, tx, 1)
	require.NotNil(t, reloadedUser.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedUser.UpdatedAt.ToDateTimeString(), "It is not touching models related timestamps.")
}

func TestIntegration_DeletingChildModelTouchesParentTimestamps(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()

	user := integrationTouchingUser{Model: databaseorm.Model{ID: 1}, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationTouchingUser]().Create(&user))
	post := integrationTouchingPost{Model: databaseorm.Model{ID: 1}, UserID: 1, Name: "Parent Post"}
	require.NoError(t, tx.Query[integrationTouchingPost]().Create(&post))

	require.NotNil(t, user.UpdatedAt)
	require.NotNil(t, post.UpdatedAt)
	assert.Equal(t, before.ToDateString(), user.UpdatedAt.ToDateString())
	assert.Equal(t, before.ToDateString(), post.UpdatedAt.ToDateString())

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	res, err := tx.Query[integrationTouchingPost]().Delete(&post)
	require.NoError(t, err)
	assert.EqualValues(t, 1, res.RowsAffected)

	reloadedUser := integrationReloadTouching[integrationTouchingUser](t, tx, 1)
	require.NotNil(t, reloadedUser.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedUser.UpdatedAt.ToDateTimeString(), "It is not touching models related timestamps.")
}

func TestIntegration_TouchingChildModelUpdatesParentsTimestamps(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()

	user := integrationTouchingUser{Model: databaseorm.Model{ID: 1}, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationTouchingUser]().Create(&user))
	post := integrationTouchingPost{Model: databaseorm.Model{ID: 1}, UserID: 1, Name: "Parent Post"}
	require.NoError(t, tx.Query[integrationTouchingPost]().Create(&post))

	require.NotNil(t, user.UpdatedAt)
	require.NotNil(t, post.UpdatedAt)
	assert.Equal(t, before.ToDateString(), user.UpdatedAt.ToDateString())
	assert.Equal(t, before.ToDateString(), post.UpdatedAt.ToDateString())

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	_, err := tx.Query[integrationTouchingPost]().Model(&post).Touch()
	require.NoError(t, err)

	reloadedPost := integrationReloadTouching[integrationTouchingPost](t, tx, 1)
	require.NotNil(t, reloadedPost.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedPost.UpdatedAt.ToDateTimeString(), "It is not touching model own timestamps.")

	reloadedUser := integrationReloadTouching[integrationTouchingUser](t, tx, 1)
	require.NotNil(t, reloadedUser.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedUser.UpdatedAt.ToDateTimeString(), "It is not touching models related timestamps.")
}

func TestIntegration_TouchingChildModelRespectsParentNoTouching(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()

	user := integrationTouchingUser{Model: databaseorm.Model{ID: 1}, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationTouchingUser]().Create(&user))
	post := integrationTouchingPost{Model: databaseorm.Model{ID: 1}, UserID: 1, Name: "Parent Post"}
	require.NoError(t, tx.Query[integrationTouchingPost]().Create(&post))

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	require.NoError(t, databaseorm.WithoutTouchingOn([]any{&integrationTouchingUser{}}, func() error {
		_, err := tx.Query[integrationTouchingPost]().Model(&post).Touch()
		return err
	}))

	reloadedPost := integrationReloadTouching[integrationTouchingPost](t, tx, 1)
	require.NotNil(t, reloadedPost.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedPost.UpdatedAt.ToDateTimeString(), "It is not touching model own timestamps in withoutTouching scope.")

	reloadedUser := integrationReloadTouching[integrationTouchingUser](t, tx, 1)
	require.NotNil(t, reloadedUser.UpdatedAt)
	assert.Equal(t, before.ToDateString(), reloadedUser.UpdatedAt.ToDateString(), "It is touching model own timestamps in withoutTouching scope, when it should not.")
}

func TestIntegration_UpdatingChildPostRespectsNoTouchingDefinition(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()

	user := integrationTouchingUser{Model: databaseorm.Model{ID: 1}, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationTouchingUser]().Create(&user))
	post := integrationTouchingPost{Model: databaseorm.Model{ID: 1}, UserID: 1, Name: "Parent Post"}
	require.NoError(t, tx.Query[integrationTouchingPost]().Create(&post))

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	require.NoError(t, databaseorm.WithoutTouchingOn([]any{&integrationTouchingUser{}}, func() error {
		_, err := tx.Query[integrationTouchingPost]().Model(&post).Update(map[string]any{"name": "Updated"})
		return err
	}))

	reloadedPost := integrationReloadTouching[integrationTouchingPost](t, tx, 1)
	require.NotNil(t, reloadedPost.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedPost.UpdatedAt.ToDateTimeString(), "It is not touching model own timestamps when it should.")

	reloadedUser := integrationReloadTouching[integrationTouchingUser](t, tx, 1)
	require.NotNil(t, reloadedUser.UpdatedAt)
	assert.Equal(t, before.ToDateString(), reloadedUser.UpdatedAt.ToDateString(), "It is touching models relationships when it should be disabled.")
}

func TestIntegration_UpdatingModelInTheDisabledScopeTouchesItsOwnTimestamps(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()

	user := integrationTouchingUser{Model: databaseorm.Model{ID: 1}, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationTouchingUser]().Create(&user))
	post := integrationTouchingPost{Model: databaseorm.Model{ID: 1}, UserID: 1, Name: "Parent Post"}
	require.NoError(t, tx.Query[integrationTouchingPost]().Create(&post))

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	require.NoError(t, databaseorm.WithoutTouching(func() error {
		_, err := tx.Query[integrationTouchingPost]().Model(&post).Update(map[string]any{"name": "Updated"})
		return err
	}))

	reloadedPost := integrationReloadTouching[integrationTouchingPost](t, tx, 1)
	require.NotNil(t, reloadedPost.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedPost.UpdatedAt.ToDateTimeString(), "It is touching models when it should be disabled.")

	reloadedUser := integrationReloadTouching[integrationTouchingUser](t, tx, 1)
	require.NotNil(t, reloadedUser.UpdatedAt)
	assert.Equal(t, before.ToDateString(), reloadedUser.UpdatedAt.ToDateString(), "It is touching models when it should be disabled.")
}

func TestIntegration_DeletingChildModelRespectsTheNoTouchingRule(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()

	user := integrationTouchingUser{Model: databaseorm.Model{ID: 1}, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationTouchingUser]().Create(&user))
	post := integrationTouchingPost{Model: databaseorm.Model{ID: 1}, UserID: 1, Name: "Parent Post"}
	require.NoError(t, tx.Query[integrationTouchingPost]().Create(&post))

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	require.NoError(t, databaseorm.WithoutTouchingOn([]any{&integrationTouchingUser{}}, func() error {
		_, err := tx.Query[integrationTouchingPost]().Delete(&post)
		return err
	}))

	reloadedUser := integrationReloadTouching[integrationTouchingUser](t, tx, 1)
	require.NotNil(t, reloadedUser.UpdatedAt)
	assert.Equal(t, before.ToDateString(), reloadedUser.UpdatedAt.ToDateString(), "It is touching models when it should be disabled.")
}

func TestIntegration_RespectedMultiLevelTouchingChain(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()

	user := integrationTouchingUser{Model: databaseorm.Model{ID: 1}, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationTouchingUser]().Create(&user))
	post := integrationTouchingPost{Model: databaseorm.Model{ID: 1}, UserID: 1, Name: "Parent Post"}
	require.NoError(t, tx.Query[integrationTouchingPost]().Create(&post))

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	require.NoError(t, databaseorm.WithoutTouchingOn([]any{&integrationTouchingUser{}}, func() error {
		return tx.Query[integrationTouchingComment]().Create(&integrationTouchingComment{PostID: 1, Content: "Comment content"})
	}))

	reloadedPost := integrationReloadTouching[integrationTouchingPost](t, tx, 1)
	require.NotNil(t, reloadedPost.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedPost.UpdatedAt.ToDateTimeString(), "It is touching models when it should be disabled.")

	reloadedUser := integrationReloadTouching[integrationTouchingUser](t, tx, 1)
	require.NotNil(t, reloadedUser.UpdatedAt)
	assert.Equal(t, before.ToDateString(), reloadedUser.UpdatedAt.ToDateString(), "It is touching models when it should be disabled.")
}

func TestIntegration_TouchesGreatParentEvenWhenParentIsInNoTouchScope(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()

	user := integrationTouchingUser{Model: databaseorm.Model{ID: 1}, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationTouchingUser]().Create(&user))
	post := integrationTouchingPost{Model: databaseorm.Model{ID: 1}, UserID: 1, Name: "Parent Post"}
	require.NoError(t, tx.Query[integrationTouchingPost]().Create(&post))

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	require.NoError(t, databaseorm.WithoutTouchingOn([]any{&integrationTouchingPost{}}, func() error {
		return tx.Query[integrationTouchingComment]().Create(&integrationTouchingComment{PostID: 1, Content: "Comment content"})
	}))

	reloadedPost := integrationReloadTouching[integrationTouchingPost](t, tx, 1)
	require.NotNil(t, reloadedPost.UpdatedAt)
	assert.Equal(t, before.ToDateString(), reloadedPost.UpdatedAt.ToDateString(), "It is touching models when it should be disabled.")

	reloadedUser := integrationReloadTouching[integrationTouchingUser](t, tx, 1)
	require.NotNil(t, reloadedUser.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedUser.UpdatedAt.ToDateTimeString(), "It is touching models when it should be disabled.")
}

func TestIntegration_CanNestCallsOfNoTouching(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()

	user := integrationTouchingUser{Model: databaseorm.Model{ID: 1}, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationTouchingUser]().Create(&user))
	post := integrationTouchingPost{Model: databaseorm.Model{ID: 1}, UserID: 1, Name: "Parent Post"}
	require.NoError(t, tx.Query[integrationTouchingPost]().Create(&post))

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	require.NoError(t, databaseorm.WithoutTouchingOn([]any{&integrationTouchingUser{}}, func() error {
		return databaseorm.WithoutTouchingOn([]any{&integrationTouchingPost{}}, func() error {
			return tx.Query[integrationTouchingComment]().Create(&integrationTouchingComment{PostID: 1, Content: "Comment content"})
		})
	}))

	reloadedPost := integrationReloadTouching[integrationTouchingPost](t, tx, 1)
	require.NotNil(t, reloadedPost.UpdatedAt)
	assert.Equal(t, before.ToDateString(), reloadedPost.UpdatedAt.ToDateString(), "It is touching models when it should be disabled.")

	reloadedUser := integrationReloadTouching[integrationTouchingUser](t, tx, 1)
	require.NotNil(t, reloadedUser.UpdatedAt)
	assert.Equal(t, before.ToDateString(), reloadedUser.UpdatedAt.ToDateString(), "It is touching models when it should be disabled.")
}

func TestIntegration_CanPassArrayOfModelsToIgnore(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()

	user := integrationTouchingUser{Model: databaseorm.Model{ID: 1}, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationTouchingUser]().Create(&user))
	post := integrationTouchingPost{Model: databaseorm.Model{ID: 1}, UserID: 1, Name: "Parent Post"}
	require.NoError(t, tx.Query[integrationTouchingPost]().Create(&post))

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	require.NoError(t, databaseorm.WithoutTouchingOn([]any{&integrationTouchingUser{}, &integrationTouchingPost{}}, func() error {
		return tx.Query[integrationTouchingComment]().Create(&integrationTouchingComment{PostID: 1, Content: "Comment content"})
	}))

	reloadedPost := integrationReloadTouching[integrationTouchingPost](t, tx, 1)
	require.NotNil(t, reloadedPost.UpdatedAt)
	assert.Equal(t, before.ToDateString(), reloadedPost.UpdatedAt.ToDateString(), "It is touching models when it should be disabled.")

	reloadedUser := integrationReloadTouching[integrationTouchingUser](t, tx, 1)
	require.NotNil(t, reloadedUser.UpdatedAt)
	assert.Equal(t, before.ToDateString(), reloadedUser.UpdatedAt.ToDateString(), "It is touching models when it should be disabled.")
}

func TestIntegration_WhenBaseModelIsIgnoredAllChildModelsAreIgnored(t *testing.T) {
	assert.False(t, databaseorm.IsIgnoringTouch(&databaseorm.Model{}))
	assert.False(t, databaseorm.IsIgnoringTouch(&integrationTouchingUser{}))

	require.NoError(t, databaseorm.WithoutTouching(func() error {
		assert.True(t, databaseorm.IsIgnoringTouch(&databaseorm.Model{}))
		assert.True(t, databaseorm.IsIgnoringTouch(&integrationTouchingUser{}))

		return nil
	}))

	assert.False(t, databaseorm.IsIgnoringTouch(&integrationTouchingUser{}))
	assert.False(t, databaseorm.IsIgnoringTouch(&databaseorm.Model{}))
}

func TestIntegration_ChildModelsAreIgnored(t *testing.T) {
	assert.False(t, databaseorm.IsIgnoringTouch(&databaseorm.Model{}))
	assert.False(t, databaseorm.IsIgnoringTouch(&integrationTouchingUser{}))
	assert.False(t, databaseorm.IsIgnoringTouch(&integrationTouchingPost{}))

	require.NoError(t, databaseorm.WithoutTouchingOn([]any{&integrationTouchingUser{}}, func() error {
		assert.False(t, databaseorm.IsIgnoringTouch(&databaseorm.Model{}))
		assert.False(t, databaseorm.IsIgnoringTouch(&integrationTouchingPost{}))
		assert.True(t, databaseorm.IsIgnoringTouch(&integrationTouchingUser{}))

		return nil
	}))

	assert.False(t, databaseorm.IsIgnoringTouch(&integrationTouchingPost{}))
	assert.False(t, databaseorm.IsIgnoringTouch(&integrationTouchingUser{}))
	assert.False(t, databaseorm.IsIgnoringTouch(&databaseorm.Model{}))
}

func TestIntegration_PivotsCanBeRefreshed(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	for _, level := range []integrationFriendLevel{
		{ID: 1, Level: "acquaintance"},
		{ID: 2, Level: "friend"},
	} {
		level := level
		require.NoError(t, tx.Query[integrationFriendLevel]().Create(&level))
	}

	user := integrationUser{ID: 1, Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationUser]().Create(&user))

	friend := integrationUser{ID: 2, Email: "abigailotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationUser]().Create(&friend))
	require.NoError(t, tx.Many2Many[integrationUser](&user, "Friends").AttachWithPivot(map[any]map[string]any{
		friend.ID: {"friend_level_id": uint64(1)},
	}))

	require.NoError(t, tx.Query[integrationUser]().Load(&user, "Friends"))
	require.Len(t, user.Friends, 1)
	pivot := user.Friends[0].Pivot
	require.NotNil(t, pivot.FriendLevelID)
	assert.Equal(t, uint64(1), *pivot.FriendLevelID)

	_, err := tx.Exec("update friends set friend_level_id = 2 where user_id = 1 and friend_id = 2")
	require.NoError(t, err)

	freshPivot, err := tx.Query[integrationFriendPivot]().Fresh(&pivot)
	require.NoError(t, err)
	require.NotNil(t, freshPivot)
	require.NotNil(t, freshPivot.FriendLevelID)
	assert.Equal(t, uint64(2), *freshPivot.FriendLevelID)

	require.NoError(t, tx.Query[integrationFriendPivot]().Refresh(&pivot))
	require.NotNil(t, pivot.FriendLevelID)
	assert.Equal(t, uint64(2), *pivot.FriendLevelID)
}

func TestIntegration_MorphPivotsCanBeRefreshed(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)
	integrationMorphMap(t)

	post := integrationPost{Name: "MorphToMany Post", UserID: 1}
	require.NoError(t, tx.Query[integrationPost]().Create(&post))

	tag := integrationTag{ID: 1, Name: "News"}
	require.NoError(t, tx.MorphToMany[integrationTag](&post, "Tags").Create(&tag))

	require.NoError(t, tx.Query[integrationPost]().Load(&post, "Tags"))
	require.Len(t, post.Tags, 1)
	pivot := post.Tags[0].Pivot
	assert.Equal(t, "post", pivot.TaggableType)
	assert.Equal(t, post.ID, pivot.TaggableID)
	assert.Equal(t, tag.ID, pivot.TagID)

	_, err := tx.Exec("update taggables set taxonomy = 'primary' where taggable_type = 'post' and taggable_id = 1 and tag_id = 1")
	require.NoError(t, err)

	freshPivot, err := tx.Query[integrationTagPivot]().Fresh(&pivot)
	require.NoError(t, err)
	require.NotNil(t, freshPivot)
	require.NotNil(t, freshPivot.Taxonomy)
	assert.Equal(t, "primary", *freshPivot.Taxonomy)

	require.NoError(t, tx.Query[integrationTagPivot]().Refresh(&pivot))
	require.NotNil(t, pivot.Taxonomy)
	assert.Equal(t, "primary", *pivot.Taxonomy)
}

func TestIntegration_TouchingChaperonedChildModelUpdatesParentTimestamps(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()

	one := integrationTouchingCategory{Model: databaseorm.Model{ID: 1}, Name: "One"}
	require.NoError(t, tx.Query[integrationTouchingCategory]().Create(&one))

	two := integrationTouchingCategory{Model: databaseorm.Model{ID: 2}, Name: "Two"}
	require.NoError(t, tx.HasMany[integrationTouchingCategory](&one, "Children").Create(&two))

	require.NotNil(t, one.UpdatedAt)
	require.NotNil(t, two.UpdatedAt)
	assert.Equal(t, before.ToDateString(), one.UpdatedAt.ToDateString())
	assert.Equal(t, before.ToDateString(), two.UpdatedAt.ToDateString())

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	_, err := tx.Query[integrationTouchingCategory]().Model(&two).Touch()
	require.NoError(t, err)

	reloadedTwo := integrationReloadTouching[integrationTouchingCategory](t, tx, 2)
	require.NotNil(t, reloadedTwo.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedTwo.UpdatedAt.ToDateTimeString(), "It is not touching model own timestamps.")

	reloadedOne := integrationReloadTouching[integrationTouchingCategory](t, tx, 1)
	require.NotNil(t, reloadedOne.UpdatedAt)
	assert.Equal(t, future.ToDateTimeString(), reloadedOne.UpdatedAt.ToDateTimeString(), "It is not touching chaperoned models related timestamps.")
}

func TestIntegration_TouchingBiDirectionalChaperonedModelUpdatesAllRelatedTimestamps(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	before := carbon.Now()
	stamp := databaseorm.Timestamps{CreatedAt: carbon.NewDateTime(before), UpdatedAt: carbon.NewDateTime(before)}

	require.NoError(t, tx.Query[integrationTouchingCategory]().CreateMany([]integrationTouchingCategory{
		{Model: databaseorm.Model{ID: 1, Timestamps: stamp}, Name: "One"},
		{Model: databaseorm.Model{ID: 2, Timestamps: stamp}, Name: "Two", ParentID: 1},
		{Model: databaseorm.Model{ID: 3, Timestamps: stamp}, Name: "Three", ParentID: 1},
		{Model: databaseorm.Model{ID: 4, Timestamps: stamp}, Name: "Four", ParentID: 2},
	}))

	one := integrationReloadTouching[integrationTouchingCategory](t, tx, 1)
	require.NoError(t, tx.Query[integrationTouchingCategory]().Load(&one, "Children"))
	require.Len(t, one.Children, 2)
	two := integrationCategoryChildByID(t, one.Children, 2)
	three := integrationCategoryChildByID(t, one.Children, 3)
	require.NoError(t, tx.Query[integrationTouchingCategory]().Load(two, "Children"))
	require.Len(t, two.Children, 1)
	four := two.Children[0]

	for _, model := range []*integrationTouchingCategory{&one, two, three, four} {
		require.NotNil(t, model.UpdatedAt)
		assert.Equal(t, before.ToDateString(), model.UpdatedAt.ToDateString())
	}

	future := before.Copy().AddDays(3)
	carbon.SetTestNow(future)
	t.Cleanup(carbon.ClearTestNow)

	_, err := tx.Query[integrationTouchingCategory]().Model(&one).Touch()
	require.NoError(t, err)

	for _, id := range []uint{1, 2, 3, 4} {
		reloaded := integrationReloadTouching[integrationTouchingCategory](t, tx, id)
		require.NotNil(t, reloaded.UpdatedAt)
		assert.Equal(t, future.ToDateTimeString(), reloaded.UpdatedAt.ToDateTimeString(), "It is not touching related models timestamps.")
	}
}

type integrationIntBackedRole int

const (
	integrationIntRoleUser  integrationIntBackedRole = 1
	integrationIntRoleAdmin integrationIntBackedRole = 3
)

type integrationStringBackedRole string

const (
	integrationStringRoleUser  integrationStringBackedRole = "user"
	integrationStringRoleAdmin integrationStringBackedRole = "admin"
)

type integrationWithJSON struct {
	databaseorm.Timestamps
	ID   int64                 `gorm:"column:id;primaryKey;autoIncrement"`
	JSON databasetypes.JSONMap `gorm:"column:json;type:json"`
}

func (integrationWithJSON) TableName() string    { return "with_json" }
func (integrationWithJSON) UsesTimestamps() bool { return false }

type integrationModelWithUniqueStringIds struct {
	databaseorm.HasUuids
	databaseorm.Timestamps
	ID         int64                       `gorm:"column:id;primaryKey;autoIncrement"`
	UUID       string                      `gorm:"column:uuid"`
	Name       string                      `gorm:"column:name"`
	Role       integrationIntBackedRole    `gorm:"column:role"`
	RoleString integrationStringBackedRole `gorm:"column:role_string"`
}

func (integrationModelWithUniqueStringIds) TableName() string    { return "users_having_uuids" }
func (integrationModelWithUniqueStringIds) UsesTimestamps() bool { return false }
func (integrationModelWithUniqueStringIds) UniqueIds() []string  { return []string{"uuid"} }
func (integrationModelWithUniqueStringIds) DefaultAttributes() map[string]any {
	return map[string]any{
		"role":        integrationIntRoleUser,
		"role_string": integrationStringRoleUser,
	}
}

func TestIntegration_CanFillAndInsert(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	carbon.SetTestNow(carbon.Parse("2025-03-15T07:32:00Z"))
	t.Cleanup(carbon.ClearTestNow)

	loggedTx, ctx := integrationWithQueryLog(tx)
	res, err := loggedTx.Query[integrationUser]().FillAndInsert([]map[string]any{
		{"email": "taylor@laravel.com", "birthday": nil},
		{"email": "nuno@laravel.com", "birthday": carbon.Parse("1980-01-01")},
		{"email": "tim@laravel.com", "birthday": "1987-11-01", "created_at": "2025-01-02T02:00:55", "updated_at": carbon.Parse("2025-02-19T11:41:13")},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(3), res.RowsAffected)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1)
	assert.Equal(t, `insert into "users" ("birthday", "created_at", "email", "updated_at") values (NULL, '2025-03-15 07:32:00', 'taylor@laravel.com', '2025-03-15 07:32:00'), ('1980-01-01 00:00:00', '2025-03-15 07:32:00', 'nuno@laravel.com', '2025-03-15 07:32:00'), ('1987-11-01 00:00:00', '2025-01-02 02:00:55', 'tim@laravel.com', '2025-02-19 11:41:13')`, logs[0].Query)

	users, err := tx.Query[integrationUser]().OrderBy("id").Get()
	require.NoError(t, err)
	require.Len(t, users, 3)

	for _, user := range users[:2] {
		require.NotNil(t, user.CreatedAt)
		require.NotNil(t, user.UpdatedAt)
		assert.Equal(t, "2025-03-15 07:32:00", user.CreatedAt.ToDateTimeString())
		assert.Equal(t, "2025-03-15 07:32:00", user.UpdatedAt.ToDateTimeString())
	}

	var tim *integrationUser
	for i := range users {
		if users[i].Email == "tim@laravel.com" {
			tim = &users[i]
			break
		}
	}
	require.NotNil(t, tim)
	require.NotNil(t, tim.CreatedAt)
	require.NotNil(t, tim.UpdatedAt)
	assert.Equal(t, "2025-01-02 02:00:55", tim.CreatedAt.ToDateTimeString())
	assert.Equal(t, "2025-02-19 11:41:13", tim.UpdatedAt.ToDateTimeString())

	assert.Nil(t, users[0].Birthday)
	require.NotNil(t, users[1].Birthday)
	assert.Equal(t, "1980-01-01", users[1].Birthday.ToDateString())
	require.NotNil(t, users[2].Birthday)
	assert.Equal(t, "1987-11-01", users[2].Birthday.ToDateString())

	loggedTx, ctx = integrationWithQueryLog(tx)
	type albumObj struct {
		Album       string `json:"album"`
		ReleaseDate string `json:"release_date"`
	}
	jsonRes, err := loggedTx.Query[integrationWithJSON]().FillAndInsert([]map[string]any{
		{"id": 1, "json": map[string]any{"album": "Keep It Like a Secret", "release_date": "1999-02-02"}},
		{"id": 2, "json": albumObj{Album: "You In Reverse", ReleaseDate: "2006-04-11"}},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(2), jsonRes.RowsAffected)
	require.Len(t, databasedb.GetQueryLog(ctx), 1)

	testsWithJSON, err := tx.Query[integrationWithJSON]().OrderBy("id").Get()
	require.NoError(t, err)
	require.Len(t, testsWithJSON, 2)
	for _, row := range testsWithJSON {
		assert.Contains(t, row.JSON, "album")
	}
	assert.Equal(t, "Keep It Like a Secret", testsWithJSON[0].JSON["album"])
	assert.Equal(t, "You In Reverse", testsWithJSON[1].JSON["album"])
}

func TestIntegration_CanFillAndInsertWithUniqueStringIds(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	t.Cleanup(str.CreateUuidsNormally)
	str.CreateUuidsUsingSequence([]string{
		"00000000-0000-7000-0000-000000000000",
		"11111111-0000-7000-0000-000000000000",
		"22222222-0000-7000-0000-000000000000",
	})

	res, err := tx.Query[integrationModelWithUniqueStringIds]().FillAndInsert([]map[string]any{
		{"name": "Taylor", "role": integrationIntRoleAdmin, "role_string": integrationStringRoleAdmin},
		{"name": "Nuno", "role": 3, "role_string": "admin"},
		{"name": "Dries", "uuid": "bbbb0000-0000-7000-0000-000000000000"},
		{"name": "Chris"},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(4), res.RowsAffected)

	models, err := tx.Query[integrationModelWithUniqueStringIds]().OrderBy("id").Get()
	require.NoError(t, err)
	require.Len(t, models, 4)

	byName := make(map[string]integrationModelWithUniqueStringIds, len(models))
	for _, m := range models {
		byName[m.Name] = m
	}

	taylor := byName["Taylor"]
	assert.Equal(t, integrationIntRoleAdmin, taylor.Role)
	assert.Equal(t, integrationStringRoleAdmin, taylor.RoleString)
	assert.Equal(t, "00000000-0000-7000-0000-000000000000", taylor.UUID)

	nuno := byName["Nuno"]
	assert.Equal(t, integrationIntRoleAdmin, nuno.Role)
	assert.Equal(t, integrationStringRoleAdmin, nuno.RoleString)
	assert.Equal(t, "11111111-0000-7000-0000-000000000000", nuno.UUID)

	dries := byName["Dries"]
	assert.Equal(t, integrationIntRoleUser, dries.Role)
	assert.Equal(t, integrationStringRoleUser, dries.RoleString)
	assert.Equal(t, "bbbb0000-0000-7000-0000-000000000000", dries.UUID)

	chris := byName["Chris"]
	assert.Equal(t, integrationIntRoleUser, chris.Role)
	assert.Equal(t, integrationStringRoleUser, chris.RoleString)
	assert.Equal(t, "22222222-0000-7000-0000-000000000000", chris.UUID)
}

func TestIntegration_FillAndInsertOrIgnore(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	t.Cleanup(str.CreateUuidsNormally)
	str.CreateUuidsUsingSequence([]string{
		"00000000-0000-7000-0000-000000000000",
		"11111111-0000-7000-0000-000000000000",
		"22222222-0000-7000-0000-000000000000",
	})

	res1, err := tx.Query[integrationModelWithUniqueStringIds]().FillAndInsertOrIgnore([]map[string]any{
		{"id": 1, "name": "Taylor", "role": integrationIntRoleAdmin, "role_string": integrationStringRoleAdmin},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), res1.RowsAffected)

	res2, err := tx.Query[integrationModelWithUniqueStringIds]().FillAndInsertOrIgnore([]map[string]any{
		{"id": 1, "name": "Taylor", "role": integrationIntRoleAdmin, "role_string": integrationStringRoleAdmin},
		{"id": 2, "name": "Nuno"},
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), res2.RowsAffected)

	models, err := tx.Query[integrationModelWithUniqueStringIds]().OrderBy("id").Get()
	require.NoError(t, err)
	require.Len(t, models, 2)
	assert.Equal(t, "Taylor", models[0].Name)
	assert.Equal(t, "00000000-0000-7000-0000-000000000000", models[0].UUID)
	assert.Equal(t, "Nuno", models[1].Name)
	assert.Equal(t, "22222222-0000-7000-0000-000000000000", models[1].UUID)
	assert.Equal(t, integrationIntRoleUser, models[1].Role)
}

func TestIntegration_FillAndInsertGetId(t *testing.T) {
	tx := newRelationQuery(t)
	integrationSchema(t, tx)

	t.Cleanup(str.CreateUuidsNormally)
	str.CreateUuidsUsingSequence([]string{
		"00000000-0000-7000-0000-000000000000",
	})

	loggedTx, ctx := integrationWithQueryLog(tx)
	newID, err := loggedTx.Query[integrationModelWithUniqueStringIds]().FillAndInsertGetId(map[string]any{
		"name":        "Taylor",
		"role":        integrationIntRoleAdmin,
		"role_string": integrationStringRoleAdmin,
	})
	require.NoError(t, err)
	assert.Equal(t, int64(1), newID)
	require.Len(t, databasedb.GetQueryLog(ctx), 1)

	sole, err := tx.Query[integrationModelWithUniqueStringIds]().Sole()
	require.NoError(t, err)
	require.NotNil(t, sole)
	assert.Equal(t, newID, sole.ID)
	assert.Equal(t, "00000000-0000-7000-0000-000000000000", sole.UUID)
}
