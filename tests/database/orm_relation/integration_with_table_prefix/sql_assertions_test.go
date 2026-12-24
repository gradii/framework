package integration_with_table_prefix

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	"github.com/gradii/framework/support/carbon"
)

func enablePrefixQueryLog(t *testing.T, query contractsorm.Query) (context.Context, contractsorm.Query) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())
	withCtx, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must support WithContext")

	return ctx, withCtx.WithContext(ctx)
}

type sqlAssertPrefixUser struct {
	ID         uint                   `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Email      string                 `gorm:"column:email" db:"email"`
	CreatedAt  *carbon.DateTime       `gorm:"autoCreateTime;column:created_at" db:"created_at"`
	UpdatedAt  *carbon.DateTime       `gorm:"autoUpdateTime;column:updated_at" db:"updated_at"`
	PostsCount *int64                 `gorm:"column:posts_count;->" db:"posts_count"`
	Posts      []*sqlAssertPrefixPost `gorm:"-" db:"-"`
	Friends    []*sqlAssertPrefixUser `gorm:"-" db:"-"`
}

func (sqlAssertPrefixUser) TableName() string { return "users" }

func (sqlAssertPrefixUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{
			Related:    &sqlAssertPrefixPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
		"Friends": contractsorm.Many2Many{
			Related:         &sqlAssertPrefixUser{},
			Table:           "friends",
			ForeignPivotKey: "user_id",
			RelatedPivotKey: "friend_id",
			ParentKey:       "id",
			RelatedKey:      "id",
		},
	}
}

type sqlAssertPrefixPost struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID    uint             `gorm:"column:user_id" db:"user_id"`
	ParentID  *uint            `gorm:"column:parent_id" db:"parent_id"`
	Name      string           `gorm:"column:name" db:"name"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at" db:"created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at" db:"updated_at"`
}

func (sqlAssertPrefixPost) TableName() string { return "posts" }

type sqlAssertPrefixCountry struct {
	ID    uint                   `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name  string                 `gorm:"column:name" db:"name"`
	Posts []*sqlAssertPrefixPost `gorm:"-" db:"-"`
}

func (sqlAssertPrefixCountry) TableName() string { return "countries" }

func (sqlAssertPrefixCountry) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasManyThrough{
			Related:        &sqlAssertPrefixPost{},
			Through:        &sqlAssertPrefixAuthor{},
			FirstKey:       "country_id",
			SecondKey:      "user_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
		},
	}
}

type sqlAssertPrefixAuthor struct {
	ID        uint   `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CountryID uint   `gorm:"column:country_id" db:"country_id"`
	Email     string `gorm:"column:email" db:"email"`
}

func (sqlAssertPrefixAuthor) TableName() string { return "authors" }

func assertNoDoublePrefix(t *testing.T, logs []databasedb.QueryLog) {
	t.Helper()

	for i, entry := range logs {
		assert.NotContains(t, entry.Query, "prefix_prefix_", "log[%d] must never double-prefix tables or columns: %s", i, entry.Query)
	}
}

func TestIntegrationWithTablePrefixSQL_CreateUpdateDeleteSinglePrefix(t *testing.T) {
	query := newPrefixedRelationQuery(t)
	integrationWithTablePrefixSchema(t, query)

	frozen := carbon.Parse("2024-05-01 12:00:00")
	carbon.SetTestNow(frozen)
	t.Cleanup(func() { carbon.ClearTestNow() })

	ctx, logged := enablePrefixQueryLog(t, query)

	user := sqlAssertPrefixUser{Email: "taylor@laravel.com"}
	require.NoError(t, cloneRelationQuery(t, logged).Create(&user))
	require.Equal(t, uint(1), user.ID)

	post := sqlAssertPrefixPost{UserID: user.ID, Name: "First Post"}
	require.NoError(t, cloneRelationQuery(t, logged).Create(&post))
	require.Equal(t, uint(1), post.ID)

	later := carbon.Parse("2024-05-02 15:00:00")
	carbon.SetTestNow(later)

	_, err := cloneRelationQuery(t, logged).Model(&sqlAssertPrefixUser{}).
		Where("users.id", user.ID).
		Update("email", "otwell@laravel.com")
	require.NoError(t, err)

	_, err = cloneRelationQuery(t, logged).Model(&sqlAssertPrefixPost{}).
		Where("posts.id", post.ID).
		Delete()
	require.NoError(t, err)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 4)
	assertNoDoublePrefix(t, logs)

	assert.Equal(t,
		`insert into "prefix_users" ("created_at", "email", "updated_at") values ('2024-05-01 12:00:00', 'taylor@laravel.com', '2024-05-01 12:00:00')`,
		logs[0].Query,
	)
	assert.Equal(t,
		`insert into "prefix_posts" ("created_at", "name", "updated_at", "user_id") values ('2024-05-01 12:00:00', 'First Post', '2024-05-01 12:00:00', 1)`,
		logs[1].Query,
	)
	assert.Equal(t,
		`update "prefix_users" set "email" = 'otwell@laravel.com', "updated_at" = '2024-05-02 15:00:00' where "prefix_users"."id" = 1`,
		logs[2].Query,
	)
	assert.Equal(t,
		`delete from "prefix_posts" where "prefix_posts"."id" = 1`,
		logs[3].Query,
	)
}

func TestIntegrationWithTablePrefixSQL_PivotThroughJoinsWhereHasAndWithCount(t *testing.T) {
	query := newPrefixedRelationQuery(t)
	integrationWithTablePrefixSchema(t, query)
	runRelationSchema(t, query,
		`create table "prefix_countries" ("id" integer primary key autoincrement not null, "name" varchar not null)`,
		`create table "prefix_authors" ("id" integer primary key autoincrement not null, "country_id" integer not null, "email" varchar not null)`,
	)

	u1 := sqlAssertPrefixUser{Email: "u1@example.com"}
	u2 := sqlAssertPrefixUser{Email: "u2@example.com"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&u1))
	require.NoError(t, cloneRelationQuery(t, query).Create(&u2))

	p1 := sqlAssertPrefixPost{UserID: u1.ID, Name: "Prefixed Post"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&p1))

	require.NoError(t, cloneRelationQuery(t, query).Table("friends").Create(map[string]any{
		"user_id":   u1.ID,
		"friend_id": u2.ID,
	}))

	country := sqlAssertPrefixCountry{Name: "USA"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&country))
	author := sqlAssertPrefixAuthor{CountryID: country.ID, Email: "u1@example.com"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&author))

	// 1. WhereHas + WithCount on prefixed tables (preview + execution).
	whereHasWithCount := cloneRelationQuery(t, query).Model(&sqlAssertPrefixUser{}).
		WithCount("Posts").
		WhereHas("Posts", func(q contractsorm.Query) contractsorm.Query {
			return q.Where("posts.name", "Prefixed Post")
		}).
		OrderBy("users.id")

	expectedWhereHasToSQL := `select "prefix_users".*, ` +
		`(select count(*) from "prefix_posts" where "prefix_users"."id" = "prefix_posts"."user_id") as "posts_count" ` +
		`from "prefix_users" where exists (` +
		`select * from "prefix_posts" where "prefix_users"."id" = "prefix_posts"."user_id" and "prefix_posts"."name" = ?` +
		`) order by "prefix_users"."id" asc`
	assert.Equal(t, expectedWhereHasToSQL, whereHasWithCount.ToSql().Get(&[]sqlAssertPrefixUser{}))

	ctx1, logged1 := enablePrefixQueryLog(t, query)
	var users []sqlAssertPrefixUser
	require.NoError(t, logged1.Model(&sqlAssertPrefixUser{}).
		WithCount("Posts").
		WhereHas("Posts", func(q contractsorm.Query) contractsorm.Query {
			return q.Where("posts.name", "Prefixed Post")
		}).
		With("Friends").
		OrderBy("users.id").
		Get(&users))

	require.Len(t, users, 1)
	require.NotNil(t, users[0].PostsCount)
	assert.Equal(t, int64(1), *users[0].PostsCount)
	require.Len(t, users[0].Friends, 1)
	assert.Equal(t, u2.ID, users[0].Friends[0].ID)

	logs1 := databasedb.GetQueryLog(ctx1)
	require.Len(t, logs1, 2)
	assertNoDoublePrefix(t, logs1)
	assert.Equal(t,
		`select "prefix_users".*, (select count(*) from "prefix_posts" where "prefix_users"."id" = "prefix_posts"."user_id") as "posts_count" from "prefix_users" where exists (select * from "prefix_posts" where "prefix_users"."id" = "prefix_posts"."user_id" and "prefix_posts"."name" = 'Prefixed Post') order by "prefix_users"."id" asc`,
		logs1[0].Query,
	)
	assert.Equal(t,
		`select "prefix_users".*, "prefix_friends"."user_id" as "pivot_user_id", "prefix_friends"."friend_id" as "pivot_friend_id" from "prefix_users" inner join "prefix_friends" ON "prefix_friends"."friend_id" = "prefix_users"."id" where "prefix_friends"."user_id" in (1)`,
		logs1[1].Query,
	)

	// 2. HasManyThrough across prefixed tables (`prefix_countries` -> `prefix_authors` -> `prefix_posts`).
	ctx2, logged2 := enablePrefixQueryLog(t, query)
	var countries []sqlAssertPrefixCountry
	require.NoError(t, logged2.Model(&sqlAssertPrefixCountry{}).With("Posts").Get(&countries))
	require.Len(t, countries, 1)
	require.Len(t, countries[0].Posts, 1)
	assert.Equal(t, "Prefixed Post", countries[0].Posts[0].Name)

	logs2 := databasedb.GetQueryLog(ctx2)
	require.Len(t, logs2, 2)
	assertNoDoublePrefix(t, logs2)
	assert.Equal(t, `select * from "prefix_countries"`, logs2[0].Query)
	assert.Equal(t,
		`select "prefix_posts".*, "prefix_authors"."country_id" as "laravel_through_key" from "prefix_posts" inner join "prefix_authors" on "prefix_authors"."id" = "prefix_posts"."user_id" where "prefix_authors"."country_id" in (1)`,
		logs2[1].Query,
	)
}
