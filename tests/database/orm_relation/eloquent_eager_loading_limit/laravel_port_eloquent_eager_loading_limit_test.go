package eloquent_eager_loading_limit

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/support/carbon"
)

// This file ports Laravel's tests/Integration/Database/EloquentEagerLoadingLimitTest.php (12.x)
// onto the framework ORM: one Go test per Laravel test method, named
// TestEloquentEagerLoadingLimit_<method without the test prefix>, kept in corpus order.
//
// In Go, With constraint callbacks receive the wrapped relation object (which embeds Query):
// relation-level Limit(2) leads each callback chain so it hits the relation object's groupLimit
// branch (`row_number() over (partition by ...)`), before promoted builder methods (`Latest`,
// `Offset`) fold the window order and row bounds into the rewrite (the documented Go promotion
// rule in contracts/database/orm/relation_query.go). Hydrated Go models are typed structs with
// fixed columns, so the window rewrite's `laravel_row` / `@laravel_group` projection columns never
// leak onto the hydrated structs.

// --- models ------------------------------------------------------------------

// eagerLimitComment ports EloquentEagerLoadingLimitTest\Comment ($timestamps = false).
type eagerLimitComment struct {
	ID        uint64           `gorm:"column:id;primaryKey;autoIncrement"`
	PostID    uint64           `gorm:"column:post_id"`
	CreatedAt *carbon.DateTime `gorm:"column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"column:updated_at"`
}

func (eagerLimitComment) TableName() string { return "comments" }

// eagerLimitPost ports EloquentEagerLoadingLimitTest\Post.
type eagerLimitPost struct {
	databaseorm.Timestamps

	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	UserID uint64 `gorm:"column:user_id"`
}

func (eagerLimitPost) TableName() string { return "posts" }

// eagerLimitRole ports EloquentEagerLoadingLimitTest\Role.
type eagerLimitRole struct {
	databaseorm.Timestamps

	ID uint64 `gorm:"column:id;primaryKey;autoIncrement"`
}

func (eagerLimitRole) TableName() string { return "roles" }

// eagerLimitUser ports EloquentEagerLoadingLimitTest\User ($timestamps = false).
type eagerLimitUser struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement"`

	Comments []*eagerLimitComment `gorm:"-"`
	Posts    []*eagerLimitPost    `gorm:"-"`
	Roles    []*eagerLimitRole    `gorm:"-"`
}

func (eagerLimitUser) TableName() string { return "users" }

func (eagerLimitUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Comments": contractsorm.HasManyThrough{
			Related:        &eagerLimitComment{},
			Through:        &eagerLimitPost{},
			FirstKey:       "user_id",
			SecondKey:      "post_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
		},
		"Posts": contractsorm.HasMany{
			Related:    &eagerLimitPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
		"Roles": contractsorm.Many2Many{
			Related:         &eagerLimitRole{},
			Table:           "role_user",
			ForeignPivotKey: "user_id",
			RelatedPivotKey: "role_id",
			ParentKey:       "id",
			RelatedKey:      "id",
		},
	}
}

// --- schema and seeding ------------------------------------------------------

func eagerLimitTimestamp(value string) *carbon.DateTime {
	return carbon.NewDateTime(carbon.Parse(value))
}

// eloquentEagerLoadingLimitSetup ports afterRefreshingDatabase(): creates the five tables and
// seeds two users, six posts, six comments, six roles, and six role_user pivot rows.
func eloquentEagerLoadingLimitSetup(t *testing.T, query *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement)`,
		`create table posts (id integer primary key autoincrement, user_id integer not null, created_at datetime, updated_at datetime)`,
		`create table comments (id integer primary key autoincrement, post_id integer not null, created_at datetime, updated_at datetime)`,
		`create table roles (id integer primary key autoincrement, created_at datetime, updated_at datetime)`,
		`create table role_user (role_id integer not null, user_id integer not null)`,
	)

	// User::create(); User::create(); (id-only table: spell out ids so SQLite receives column values).
	require.NoError(t, query.Query[eagerLimitUser]().Create(&eagerLimitUser{ID: 1}))
	require.NoError(t, query.Query[eagerLimitUser]().Create(&eagerLimitUser{ID: 2}))

	posts := []eagerLimitPost{
		{UserID: 1, Timestamps: databaseorm.Timestamps{CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:01")}},
		{UserID: 1, Timestamps: databaseorm.Timestamps{CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:02")}},
		{UserID: 1, Timestamps: databaseorm.Timestamps{CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:03")}},
		{UserID: 2, Timestamps: databaseorm.Timestamps{CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:04")}},
		{UserID: 2, Timestamps: databaseorm.Timestamps{CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:05")}},
		{UserID: 2, Timestamps: databaseorm.Timestamps{CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:06")}},
	}
	for i := range posts {
		require.NoError(t, query.Query[eagerLimitPost]().Create(&posts[i]))
	}

	comments := []eagerLimitComment{
		{PostID: 1, CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:01")},
		{PostID: 2, CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:02")},
		{PostID: 3, CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:03")},
		{PostID: 4, CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:04")},
		{PostID: 5, CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:05")},
		{PostID: 6, CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:06")},
	}
	for i := range comments {
		require.NoError(t, query.Query[eagerLimitComment]().Create(&comments[i]))
	}

	roles := []eagerLimitRole{
		{Timestamps: databaseorm.Timestamps{CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:01")}},
		{Timestamps: databaseorm.Timestamps{CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:02")}},
		{Timestamps: databaseorm.Timestamps{CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:03")}},
		{Timestamps: databaseorm.Timestamps{CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:04")}},
		{Timestamps: databaseorm.Timestamps{CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:05")}},
		{Timestamps: databaseorm.Timestamps{CreatedAt: eagerLimitTimestamp("2024-01-01 00:00:06")}},
	}
	for i := range roles {
		require.NoError(t, query.Query[eagerLimitRole]().Create(&roles[i]))
	}

	pivotRows := []map[string]any{
		{"role_id": 1, "user_id": 1},
		{"role_id": 2, "user_id": 1},
		{"role_id": 3, "user_id": 1},
		{"role_id": 4, "user_id": 2},
		{"role_id": 5, "user_id": 2},
		{"role_id": 6, "user_id": 2},
	}
	for _, row := range pivotRows {
		require.NoError(t, cloneEngineQuery(t, query).Table("role_user").Create(row))
	}
}

func pluckRoleIDs(roles []*eagerLimitRole) []uint64 {
	ids := make([]uint64, len(roles))
	for i, role := range roles {
		ids[i] = role.ID
	}
	return ids
}

func pluckPostIDs(posts []*eagerLimitPost) []uint64 {
	ids := make([]uint64, len(posts))
	for i, post := range posts {
		ids[i] = post.ID
	}
	return ids
}

func pluckCommentIDs(comments []*eagerLimitComment) []uint64 {
	ids := make([]uint64, len(comments))
	for i, comment := range comments {
		ids[i] = comment.ID
	}
	return ids
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentEagerLoadingLimit_BelongsToMany(t *testing.T) {
	query := newRelationQuery(t)
	eloquentEagerLoadingLimitSetup(t, query)

	users, err := query.Query[eagerLimitUser]().
		WithRel[eagerLimitRole]("Roles", func(q contractsorm.Query[eagerLimitRole]) contractsorm.Query[eagerLimitRole] {
			return q.Limit(2).Latest()
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	require.Len(t, users, 2)
	assert.Equal(t, []uint64{3, 2}, pluckRoleIDs(users[0].Roles))
	assert.Equal(t, []uint64{6, 5}, pluckRoleIDs(users[1].Roles))
}

func TestEloquentEagerLoadingLimit_BelongsToManyWithOffset(t *testing.T) {
	query := newRelationQuery(t)
	eloquentEagerLoadingLimitSetup(t, query)

	users, err := query.Query[eagerLimitUser]().
		WithRel[eagerLimitRole]("Roles", func(q contractsorm.Query[eagerLimitRole]) contractsorm.Query[eagerLimitRole] {
			return q.Limit(2).Offset(1).Latest()
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	require.Len(t, users, 2)
	assert.Equal(t, []uint64{2, 1}, pluckRoleIDs(users[0].Roles))
	assert.Equal(t, []uint64{5, 4}, pluckRoleIDs(users[1].Roles))
}

func TestEloquentEagerLoadingLimit_HasMany(t *testing.T) {
	query := newRelationQuery(t)
	eloquentEagerLoadingLimitSetup(t, query)

	users, err := query.Query[eagerLimitUser]().
		WithRel[eagerLimitPost]("Posts", func(q contractsorm.Query[eagerLimitPost]) contractsorm.Query[eagerLimitPost] {
			return q.Limit(2).Latest()
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	require.Len(t, users, 2)
	assert.Equal(t, []uint64{3, 2}, pluckPostIDs(users[0].Posts))
	assert.Equal(t, []uint64{6, 5}, pluckPostIDs(users[1].Posts))
}

func TestEloquentEagerLoadingLimit_HasManyWithOffset(t *testing.T) {
	query := newRelationQuery(t)
	eloquentEagerLoadingLimitSetup(t, query)

	users, err := query.Query[eagerLimitUser]().
		WithRel[eagerLimitPost]("Posts", func(q contractsorm.Query[eagerLimitPost]) contractsorm.Query[eagerLimitPost] {
			return q.Limit(2).Offset(1).Latest()
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	require.Len(t, users, 2)
	assert.Equal(t, []uint64{2, 1}, pluckPostIDs(users[0].Posts))
	assert.Equal(t, []uint64{5, 4}, pluckPostIDs(users[1].Posts))
}

func TestEloquentEagerLoadingLimit_HasManyThrough(t *testing.T) {
	query := newRelationQuery(t)
	eloquentEagerLoadingLimitSetup(t, query)

	users, err := query.Query[eagerLimitUser]().
		WithRel[eagerLimitComment]("Comments", func(q contractsorm.Query[eagerLimitComment]) contractsorm.Query[eagerLimitComment] {
			return q.Limit(2).Latest("comments.created_at")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	require.Len(t, users, 2)
	assert.Equal(t, []uint64{3, 2}, pluckCommentIDs(users[0].Comments))
	assert.Equal(t, []uint64{6, 5}, pluckCommentIDs(users[1].Comments))
}

func TestEloquentEagerLoadingLimit_HasManyThroughWithOffset(t *testing.T) {
	query := newRelationQuery(t)
	eloquentEagerLoadingLimitSetup(t, query)

	users, err := query.Query[eagerLimitUser]().
		WithRel[eagerLimitComment]("Comments", func(q contractsorm.Query[eagerLimitComment]) contractsorm.Query[eagerLimitComment] {
			return q.Limit(2).Offset(1).Latest("comments.created_at")
		}).
		OrderBy("id").
		Get()
	require.NoError(t, err)

	require.Len(t, users, 2)
	assert.Equal(t, []uint64{2, 1}, pluckCommentIDs(users[0].Comments))
	assert.Equal(t, []uint64{5, 4}, pluckCommentIDs(users[1].Comments))
}
