package eloquent_has_many_through

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/support/carbon"
	"github.com/gradii/framework/support/str"
)

// This file ports Laravel's tests/Integration/Database/EloquentHasManyThroughTest.php (12.x) onto
// the framework ORM: one Go test per applicable Laravel test method, in corpus order, named
// TestEloquentHasManyThrough_<method without the test prefix>, running against a real sqlite
// database.
//
// # Mapping notes & omitted PHP-only test
//
//   - testCanReplicateModelLoadedThroughHasManyThrough is omitted: Go model structs have no dynamic
//     attribute bag carrying `laravel_through_key` into an INSERT and no Model::replicate() method
//     (typed structs copy only their declared columns).
//   - Laravel's `$this->through($this->ownedTeams())->has(...)` fluent PendingHasThroughRelationship
//     builds a HasManyThrough instance equivalent to `hasManyThrough(...)`; Go declares relationships
//     declaratively in Relations() via contractsorm.HasManyThrough.
//   - Go structs do not carry Eloquent's `$exists` or `$wasRecentlyCreated` runtime flags: `$exists`
//     is observed via non-zero primary key + stored row count, and `$wasRecentlyCreated` is observed
//     via databasedb.EnableQueryLog (checking whether a successful INSERT executed vs a lookup hit or
//     unique-constraint catch re-read).

// --- models ------------------------------------------------------------------

// ehmtUser ports Illuminate\Tests\Integration\Database\EloquentHasManyThroughTest\User.
type ehmtUser struct {
	ID     uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Slug   *string `gorm:"column:slug" db:"slug"`
	TeamID *uint64 `gorm:"column:team_id" db:"team_id"`
	Name   string  `gorm:"column:name" db:"name"`

	TeamMates                []*ehmtUser                `gorm:"-" db:"-"`
	TeamMatesBySlug          []*ehmtUser                `gorm:"-" db:"-"`
	TeamMatesWithGlobalScope []*ehmtUserWithGlobalScope `gorm:"-" db:"-"`
	Team                     *ehmtTeam                  `gorm:"-" db:"-"`
	Articles                 []*ehmtArticle             `gorm:"-" db:"-"`
}

func (ehmtUser) TableName() string { return "users" }

func (ehmtUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"TeamMates": contractsorm.HasManyThrough{
			Related:   &ehmtUser{},
			Through:   &ehmtTeam{},
			FirstKey:  "owner_id",
			SecondKey: "team_id",
		},
		"TeamMatesBySlug": contractsorm.HasManyThrough{
			Related:   &ehmtUser{},
			Through:   &ehmtTeam{},
			FirstKey:  "owner_slug",
			SecondKey: "team_id",
			LocalKey:  "slug",
		},
		"TeamMatesWithGlobalScope": contractsorm.HasManyThrough{
			Related:   &ehmtUserWithGlobalScope{},
			Through:   &ehmtTeam{},
			FirstKey:  "owner_id",
			SecondKey: "team_id",
			OnQuery: contractsorm.Rel[ehmtUserWithGlobalScope](func(q contractsorm.Query[ehmtUserWithGlobalScope]) contractsorm.Query[ehmtUserWithGlobalScope] {
				return q.ApplyScope("select_users_id", func(q contractsorm.Query[ehmtUserWithGlobalScope]) contractsorm.Query[ehmtUserWithGlobalScope] {
					return q.Select("users.id")
				})
			}),
		},
		"Team": contractsorm.BelongsTo{
			Related:    &ehmtTeam{},
			ForeignKey: "team_id",
		},
		"Articles": contractsorm.HasMany{
			Related:    &ehmtArticle{},
			ForeignKey: "user_id",
		},
	}
}

// ehmtUserWithGlobalScope ports UserWithGlobalScope (`select('users.id')`), capturing the
// through-read's aliased `laravel_through_key` alongside `id` while proving unselected `name` /
// `slug` / `team_id` columns remain unhydrated.
type ehmtUserWithGlobalScope struct {
	ID                uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Slug              *string `gorm:"column:slug" db:"slug"`
	TeamID            *uint64 `gorm:"column:team_id" db:"team_id"`
	Name              string  `gorm:"column:name" db:"name"`
	LaravelThroughKey *uint64 `gorm:"column:laravel_through_key" db:"laravel_through_key"`
}

func (ehmtUserWithGlobalScope) TableName() string { return "users" }

// ehmtTeam ports Illuminate\Tests\Integration\Database\EloquentHasManyThroughTest\Team.
type ehmtTeam struct {
	ID        uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	OwnerID   *uint64 `gorm:"column:owner_id" db:"owner_id"`
	OwnerSlug *string `gorm:"column:owner_slug" db:"owner_slug"`

	Members       []*ehmtUser    `gorm:"-" db:"-"`
	Articles      []*ehmtArticle `gorm:"-" db:"-"`
	LatestArticle *ehmtArticle   `gorm:"-" db:"-"`
}

func (ehmtTeam) TableName() string { return "teams" }

func (ehmtTeam) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Members": contractsorm.HasMany{
			Related:    &ehmtUser{},
			ForeignKey: "team_id",
		},
		"Articles": contractsorm.HasManyThrough{
			Related:   &ehmtArticle{},
			Through:   &ehmtUser{},
			FirstKey:  "team_id",
			SecondKey: "user_id",
		},
		"LatestArticle": contractsorm.HasOneThrough{
			Related:   &ehmtArticle{},
			Through:   &ehmtUser{},
			FirstKey:  "team_id",
			SecondKey: "user_id",
			OnQuery: contractsorm.Rel[ehmtArticle](func(q contractsorm.Query[ehmtArticle]) contractsorm.Query[ehmtArticle] {
				return q.Latest()
			}),
		},
	}
}

// ehmtCategory ports Illuminate\Tests\Integration\Database\EloquentHasManyThroughTest\Category.
type ehmtCategory struct {
	databaseorm.SoftDeletes
	ID       uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ParentID *uint64 `gorm:"column:parent_id" db:"parent_id"`

	SubProducts []*ehmtProduct `gorm:"-" db:"-"`
}

func (ehmtCategory) TableName() string { return "categories" }

func (ehmtCategory) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"SubProducts": contractsorm.HasManyThrough{
			Related:   &ehmtProduct{},
			Through:   &ehmtCategory{},
			FirstKey:  "parent_id",
			SecondKey: "category_id",
		},
	}
}

// ehmtProduct ports Illuminate\Tests\Integration\Database\EloquentHasManyThroughTest\Product.
type ehmtProduct struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CategoryID uint64 `gorm:"column:category_id" db:"category_id"`
}

func (ehmtProduct) TableName() string { return "products" }

// ehmtArticle ports Illuminate\Tests\Integration\Database\EloquentHasManyThroughTest\Article.
type ehmtArticle struct {
	databaseorm.Timestamps
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID uint64 `gorm:"column:user_id" db:"user_id"`
	Title  string `gorm:"column:title" db:"title"`

	User *ehmtUser `gorm:"-" db:"-"`
}

func (ehmtArticle) TableName() string { return "articles" }

func (ehmtArticle) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"User": contractsorm.BelongsTo{
			Related:    &ehmtUser{},
			ForeignKey: "user_id",
		},
	}
}

// --- helpers & schema --------------------------------------------------------

func ehmtSetup(t *testing.T) *contractsorm.Tx {
	t.Helper()

	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table users (id integer primary key autoincrement, slug varchar null, team_id integer null, name varchar not null)`,
		`create table teams (id integer primary key autoincrement, owner_id integer null, owner_slug varchar null)`,
		`create table categories (id integer primary key autoincrement, parent_id integer null, deleted_at datetime null)`,
		`create table products (id integer primary key autoincrement, category_id integer not null)`,
		`create table articles (id integer primary key autoincrement, user_id integer not null, title varchar not null unique, created_at datetime null, updated_at datetime null)`,
	)

	return tx
}

func ehmtStringPtr(s string) *string { return &s }

func ehmtUserIs(a, b *ehmtUser) bool {
	return a != nil && b != nil && a.ID != 0 && a.ID == b.ID && a.TableName() == b.TableName()
}

func ehmtTeamIs(a, b *ehmtTeam) bool {
	return a != nil && b != nil && a.ID != 0 && a.ID == b.ID && a.TableName() == b.TableName()
}

func ehmtArticleIs(a, b *ehmtArticle) bool {
	return a != nil && b != nil && a.ID != 0 && a.ID == b.ID && a.TableName() == b.TableName()
}

func ehmtWithQueryLog(t *testing.T, tx *contractsorm.Tx) (*contractsorm.Tx, context.Context) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())

	return tx.WithContext(ctx), ctx
}

// ehmtWasRecentlyCreated inspects the query log of a FirstOrCreate / CreateOrFirst call: true when
// an INSERT statement ran without a trailing fallback SELECT re-read.
func ehmtWasRecentlyCreated(ctx context.Context) bool {
	logs := databasedb.GetQueryLog(ctx)
	if len(logs) == 0 {
		return false
	}
	last := strings.ToLower(strings.TrimSpace(logs[len(logs)-1].Query))
	return strings.HasPrefix(last, "insert ")
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentHasManyThrough_BasicCreateAndRetrieve(t *testing.T) {
	tx := ehmtSetup(t)

	user := ehmtUser{Name: str.Random(16)}
	require.NoError(t, tx.Query[ehmtUser]().Create(&user))

	team1 := ehmtTeam{OwnerID: &user.ID}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team1))
	team2 := ehmtTeam{OwnerID: &user.ID}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team2))

	mate1 := ehmtUser{Name: "John", TeamID: &team1.ID}
	require.NoError(t, tx.Query[ehmtUser]().Create(&mate1))
	mate2 := ehmtUser{Name: "Jack", TeamID: &team2.ID, Slug: nil}
	require.NoError(t, tx.Query[ehmtUser]().Create(&mate2))

	unrelated := ehmtUser{Name: str.Random(16)}
	require.NoError(t, tx.Query[ehmtUser]().Create(&unrelated))

	require.NoError(t, tx.Query[ehmtUser]().Load(&user, "TeamMates"))
	mateIDs := make([]uint64, len(user.TeamMates))
	for i, m := range user.TeamMates {
		mateIDs[i] = m.ID
	}
	assert.Equal(t, []uint64{mate1.ID, mate2.ID}, mateIDs)

	hasIDs, err := tx.Query[ehmtUser]().Has("TeamMates").PluckValues[uint64]("id")
	require.NoError(t, err)
	assert.Equal(t, []uint64{user.ID}, hasIDs)

	loggedFirst, ctxFirst := ehmtWithQueryLog(t, tx)
	firstResult, err := loggedFirst.HasManyThrough[ehmtUser](&user, "TeamMates").First()
	require.NoError(t, err)
	require.NotNil(t, firstResult)
	require.NoError(t, tx.Query[ehmtUser]().Refresh(&mate1))
	assert.Equal(t, mate1.ID, firstResult.ID)
	assert.Equal(t, mate1.Name, firstResult.Name)
	assert.Equal(t, mate1.TeamID, firstResult.TeamID)
	assert.Equal(t, mate1.Slug, firstResult.Slug)
	firstLogs := databasedb.GetQueryLog(ctxFirst)
	require.Len(t, firstLogs, 1)
	assert.Contains(t, firstLogs[0].Query, `as "laravel_through_key"`)

	loggedWhere, ctxWhere := ehmtWithQueryLog(t, tx)
	jackResult, err := loggedWhere.HasManyThrough[ehmtUser](&user, "TeamMates").Where("name", "Jack").First()
	require.NoError(t, err)
	require.NotNil(t, jackResult)
	require.NoError(t, tx.Query[ehmtUser]().Refresh(&mate2))
	assert.Equal(t, mate2.ID, jackResult.ID)
	assert.Equal(t, mate2.Name, jackResult.Name)
	assert.Equal(t, mate2.TeamID, jackResult.TeamID)
	assert.Equal(t, mate2.Slug, jackResult.Slug)
	whereLogs := databasedb.GetQueryLog(ctxWhere)
	require.Len(t, whereLogs, 1)
	assert.Contains(t, whereLogs[0].Query, `as "laravel_through_key"`)
}

func TestEloquentHasManyThrough_GlobalScopeColumns(t *testing.T) {
	tx := ehmtSetup(t)

	user := ehmtUser{Name: str.Random(16)}
	require.NoError(t, tx.Query[ehmtUser]().Create(&user))

	team1 := ehmtTeam{OwnerID: &user.ID}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team1))

	mate := ehmtUser{Name: str.Random(16), TeamID: &team1.ID}
	require.NoError(t, tx.Query[ehmtUser]().Create(&mate))

	require.NoError(t, tx.Query[ehmtUser]().Load(&user, "TeamMatesWithGlobalScope"))
	require.Len(t, user.TeamMatesWithGlobalScope, 1)
	assert.Equal(t, uint64(2), user.TeamMatesWithGlobalScope[0].ID)
	require.NotNil(t, user.TeamMatesWithGlobalScope[0].LaravelThroughKey)
	assert.Equal(t, uint64(1), *user.TeamMatesWithGlobalScope[0].LaravelThroughKey)
	assert.Empty(t, user.TeamMatesWithGlobalScope[0].Name)
	assert.Nil(t, user.TeamMatesWithGlobalScope[0].TeamID)
}

func TestEloquentHasManyThrough_HasSelf(t *testing.T) {
	tx := ehmtSetup(t)

	user := ehmtUser{Name: str.Random(16)}
	require.NoError(t, tx.Query[ehmtUser]().Create(&user))

	team := ehmtTeam{OwnerID: &user.ID}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team))

	mate := ehmtUser{Name: str.Random(16), TeamID: &team.ID}
	require.NoError(t, tx.Query[ehmtUser]().Create(&mate))

	users, err := tx.Query[ehmtUser]().Has("TeamMates").Get()
	require.NoError(t, err)
	assert.Len(t, users, 1)
}

func TestEloquentHasManyThrough_HasSelfCustomOwnerKey(t *testing.T) {
	tx := ehmtSetup(t)

	slug := str.Random(16)
	user := ehmtUser{Slug: &slug, Name: str.Random(16)}
	require.NoError(t, tx.Query[ehmtUser]().Create(&user))

	team := ehmtTeam{OwnerSlug: user.Slug}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team))

	mate := ehmtUser{Name: str.Random(16), TeamID: &team.ID}
	require.NoError(t, tx.Query[ehmtUser]().Create(&mate))

	users, err := tx.Query[ehmtUser]().Has("TeamMatesBySlug").Get()
	require.NoError(t, err)
	assert.Len(t, users, 1)
}

func TestEloquentHasManyThrough_HasSameParentAndThroughParentTable(t *testing.T) {
	tx := ehmtSetup(t)

	cat1 := ehmtCategory{}
	require.NoError(t, tx.Query[ehmtCategory]().Create(&cat1))
	cat2 := ehmtCategory{}
	require.NoError(t, tx.Query[ehmtCategory]().Create(&cat2))

	cat3 := ehmtCategory{ParentID: &cat1.ID}
	require.NoError(t, tx.Query[ehmtCategory]().Create(&cat3))

	cat4 := ehmtCategory{ParentID: &cat2.ID}
	require.NoError(t, tx.Query[ehmtCategory]().Create(&cat4))
	_, err := tx.Query[ehmtCategory]().Delete(&cat4)
	require.NoError(t, err)

	prod1 := ehmtProduct{CategoryID: cat3.ID}
	require.NoError(t, tx.Query[ehmtProduct]().Create(&prod1))
	prod2 := ehmtProduct{CategoryID: cat4.ID}
	require.NoError(t, tx.Query[ehmtProduct]().Create(&prod2))

	categories, err := tx.Query[ehmtCategory]().Has("SubProducts").Get()
	require.NoError(t, err)

	ids := make([]uint64, len(categories))
	for i, c := range categories {
		ids[i] = c.ID
	}
	assert.Equal(t, []uint64{1}, ids)
}

func TestEloquentHasManyThrough_FirstOrNewOnMissingRecord(t *testing.T) {
	tx := ehmtSetup(t)

	taylor := ehmtUser{Name: "Taylor", Slug: ehmtStringPtr("taylor")}
	require.NoError(t, tx.Query[ehmtUser]().Create(&taylor))
	team := ehmtTeam{OwnerID: &taylor.ID}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team))

	user1, err := tx.HasManyThrough[ehmtUser](&taylor, "TeamMates").FirstOrNew(
		map[string]any{"slug": "tony"},
		map[string]any{"name": "Tony", "team_id": team.ID},
	)
	require.NoError(t, err)
	require.NotNil(t, user1)

	assert.Zero(t, user1.ID)
	require.NotNil(t, user1.TeamID)
	assert.Equal(t, team.ID, *user1.TeamID)
	require.NotNil(t, user1.Slug)
	assert.Equal(t, "tony", *user1.Slug)
	assert.Equal(t, "Tony", user1.Name)

	count, err := tx.Query[ehmtUser]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, 1, count)
}

func TestEloquentHasManyThrough_FirstOrNewWhenRecordExists(t *testing.T) {
	tx := ehmtSetup(t)

	taylor := ehmtUser{Name: "Taylor", Slug: ehmtStringPtr("taylor")}
	require.NoError(t, tx.Query[ehmtUser]().Create(&taylor))
	team := ehmtTeam{OwnerID: &taylor.ID}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team))

	existingTony := ehmtUser{Name: "Tony Messias", Slug: ehmtStringPtr("tony")}
	require.NoError(t, tx.HasMany[ehmtUser](&team, "Members").Create(&existingTony))

	newTony, err := tx.HasManyThrough[ehmtUser](&taylor, "TeamMates").FirstOrNew(
		map[string]any{"slug": "tony"},
		map[string]any{"name": "Tony", "team_id": team.ID},
	)
	require.NoError(t, err)
	require.NotNil(t, newTony)

	assert.NotZero(t, newTony.ID)
	require.NotNil(t, newTony.TeamID)
	assert.Equal(t, team.ID, *newTony.TeamID)
	require.NotNil(t, newTony.Slug)
	assert.Equal(t, "tony", *newTony.Slug)
	assert.Equal(t, "Tony Messias", newTony.Name)

	assert.True(t, ehmtUserIs(&existingTony, newTony))
	require.NoError(t, tx.Query[ehmtUser]().Refresh(&existingTony))
	require.NotNil(t, existingTony.Slug)
	assert.Equal(t, "tony", *existingTony.Slug)
	assert.Equal(t, "Tony Messias", existingTony.Name)
}

func TestEloquentHasManyThrough_FirstOrCreateWhenModelDoesntExist(t *testing.T) {
	tx := ehmtSetup(t)

	owner := ehmtUser{Name: "Taylor"}
	require.NoError(t, tx.Query[ehmtUser]().Create(&owner))
	team := ehmtTeam{OwnerID: &owner.ID}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team))

	logged, ctx := ehmtWithQueryLog(t, tx)
	mate, err := logged.HasManyThrough[ehmtUser](&owner, "TeamMates").FirstOrCreate(
		map[string]any{"slug": "adam"},
		map[string]any{"name": "Adam"},
	)
	require.NoError(t, err)
	require.NotNil(t, mate)

	assert.True(t, ehmtWasRecentlyCreated(ctx))
	assert.NotZero(t, mate.ID)
	assert.Nil(t, mate.TeamID)
	assert.Equal(t, "Adam", mate.Name)
	require.NotNil(t, mate.Slug)
	assert.Equal(t, "adam", *mate.Slug)
}

func TestEloquentHasManyThrough_FirstOrCreateWhenModelExists(t *testing.T) {
	tx := ehmtSetup(t)

	owner := ehmtUser{Name: "Taylor"}
	require.NoError(t, tx.Query[ehmtUser]().Create(&owner))
	team := ehmtTeam{OwnerID: &owner.ID}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team))

	seeded := ehmtUser{Slug: ehmtStringPtr("adam"), Name: "Adam Wathan"}
	require.NoError(t, tx.HasMany[ehmtUser](&team, "Members").Create(&seeded))

	logged, ctx := ehmtWithQueryLog(t, tx)
	mate, err := logged.HasManyThrough[ehmtUser](&owner, "TeamMates").FirstOrCreate(
		map[string]any{"slug": "adam"},
		map[string]any{"name": "Adam"},
	)
	require.NoError(t, err)
	require.NotNil(t, mate)

	assert.False(t, ehmtWasRecentlyCreated(ctx))
	require.NotNil(t, mate.TeamID)
	require.NoError(t, tx.Query[ehmtUser]().Load(mate, "Team"))
	assert.True(t, ehmtTeamIs(&team, mate.Team))
	assert.Equal(t, "Adam Wathan", mate.Name)
	require.NotNil(t, mate.Slug)
	assert.Equal(t, "adam", *mate.Slug)
}

func TestEloquentHasManyThrough_FirstOrCreateRegressionIssue(t *testing.T) {
	tx := ehmtSetup(t)

	team1 := ehmtTeam{}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team1))
	team2 := ehmtTeam{}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team2))

	jane := ehmtUser{Name: "Jane", Slug: ehmtStringPtr("jane")}
	require.NoError(t, tx.HasMany[ehmtUser](&team2, "Members").Create(&jane))
	john := ehmtUser{Name: "John", Slug: ehmtStringPtr("john")}
	require.NoError(t, tx.HasMany[ehmtUser](&team1, "Members").Create(&john))

	taylor := ehmtUser{Name: "Taylor"}
	require.NoError(t, tx.Query[ehmtUser]().Create(&taylor))
	_, err := tx.Query[ehmtTeam]().Where("id", team1.ID).Update("owner_id", taylor.ID)
	require.NoError(t, err)

	logged, ctx := ehmtWithQueryLog(t, tx)
	newJohn, err := logged.HasManyThrough[ehmtUser](&taylor, "TeamMates").FirstOrCreate(
		map[string]any{"slug": "john"},
		map[string]any{"name": "John Doe"},
	)
	require.NoError(t, err)
	require.NotNil(t, newJohn)

	assert.False(t, ehmtWasRecentlyCreated(ctx))
	assert.True(t, ehmtUserIs(&john, newJohn))
	require.NoError(t, tx.Query[ehmtUser]().Refresh(newJohn))
	require.NotNil(t, newJohn.Slug)
	assert.Equal(t, "john", *newJohn.Slug)
	assert.Equal(t, "John", newJohn.Name)

	require.NoError(t, tx.Query[ehmtUser]().Refresh(&john))
	require.NotNil(t, john.Slug)
	assert.Equal(t, "john", *john.Slug)
	assert.Equal(t, "John", john.Name)

	require.NoError(t, tx.Query[ehmtUser]().Refresh(&jane))
	require.NotNil(t, jane.Slug)
	assert.Equal(t, "jane", *jane.Slug)
	assert.Equal(t, "Jane", jane.Name)
}

func TestEloquentHasManyThrough_CreateOrFirstWhenRecordDoesntExist(t *testing.T) {
	tx := ehmtSetup(t)

	team := ehmtTeam{}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team))
	tony := ehmtUser{Name: "Tony"}
	require.NoError(t, tx.HasMany[ehmtUser](&team, "Members").Create(&tony))

	logged, ctx := ehmtWithQueryLog(t, tx)
	article, err := logged.HasManyThrough[ehmtArticle](&team, "Articles").CreateOrFirst(
		map[string]any{"title": "Laravel Forever"},
		map[string]any{"user_id": tony.ID},
	)
	require.NoError(t, err)
	require.NotNil(t, article)

	assert.True(t, ehmtWasRecentlyCreated(ctx))
	assert.Equal(t, "Laravel Forever", article.Title)
	require.NoError(t, tx.Query[ehmtArticle]().Load(article, "User"))
	assert.True(t, ehmtUserIs(&tony, article.User))
}

func TestEloquentHasManyThrough_CreateOrFirstWhenRecordExists(t *testing.T) {
	tx := ehmtSetup(t)

	team := ehmtTeam{}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team))
	taylor := ehmtUser{Name: "Taylor"}
	require.NoError(t, tx.HasMany[ehmtUser](&team, "Members").Create(&taylor))
	tony := ehmtUser{Name: "Tony"}
	require.NoError(t, tx.HasMany[ehmtUser](&team, "Members").Create(&tony))

	existingArticle := ehmtArticle{Title: "Laravel Forever"}
	require.NoError(t, tx.HasMany[ehmtArticle](&taylor, "Articles").Create(&existingArticle))

	logged, ctx := ehmtWithQueryLog(t, tx)
	newArticle, err := logged.HasManyThrough[ehmtArticle](&team, "Articles").CreateOrFirst(
		map[string]any{"title": "Laravel Forever"},
		map[string]any{"user_id": tony.ID},
	)
	require.NoError(t, err)
	require.NotNil(t, newArticle)

	assert.False(t, ehmtWasRecentlyCreated(ctx))
	assert.Equal(t, "Laravel Forever", newArticle.Title)
	require.NoError(t, tx.Query[ehmtArticle]().Load(newArticle, "User"))
	assert.True(t, ehmtUserIs(&taylor, newArticle.User))
	assert.True(t, ehmtArticleIs(&existingArticle, newArticle))
}

func TestEloquentHasManyThrough_CreateOrFirstWhenRecordExistsInTransaction(t *testing.T) {
	tx := ehmtSetup(t)

	team := ehmtTeam{}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team))
	taylor := ehmtUser{Name: "Taylor"}
	require.NoError(t, tx.HasMany[ehmtUser](&team, "Members").Create(&taylor))
	tony := ehmtUser{Name: "Tony"}
	require.NoError(t, tx.HasMany[ehmtUser](&team, "Members").Create(&tony))

	existingArticle := ehmtArticle{Title: "Laravel Forever"}
	require.NoError(t, tx.HasMany[ehmtArticle](&taylor, "Articles").Create(&existingArticle))

	logged, ctx := ehmtWithQueryLog(t, tx)
	subTx, err := logged.BeginTransaction()
	require.NoError(t, err)

	newArticle, err := subTx.HasManyThrough[ehmtArticle](&team, "Articles").CreateOrFirst(
		map[string]any{"title": "Laravel Forever"},
		map[string]any{"user_id": tony.ID},
	)
	require.NoError(t, err)
	require.NotNil(t, newArticle)
	wasCreated := ehmtWasRecentlyCreated(ctx)
	require.NoError(t, subTx.Commit())

	assert.False(t, wasCreated)
	assert.Equal(t, "Laravel Forever", newArticle.Title)
	require.NoError(t, tx.Query[ehmtArticle]().Load(newArticle, "User"))
	assert.True(t, ehmtUserIs(&taylor, newArticle.User))
	assert.True(t, ehmtArticleIs(&existingArticle, newArticle))
}

func TestEloquentHasManyThrough_CreateOrFirstRegressionIssue(t *testing.T) {
	tx := ehmtSetup(t)

	team1 := ehmtTeam{}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team1))

	taylor := ehmtUser{Name: "Taylor"}
	require.NoError(t, tx.HasMany[ehmtUser](&team1, "Members").Create(&taylor))
	tony := ehmtUser{Name: "Tony"}
	require.NoError(t, tx.HasMany[ehmtUser](&team1, "Members").Create(&tony))

	existingTonyArticle := ehmtArticle{Title: "The New createOrFirst Method"}
	require.NoError(t, tx.HasMany[ehmtArticle](&tony, "Articles").Create(&existingTonyArticle))
	existingTaylorArticle := ehmtArticle{Title: "Laravel Forever"}
	require.NoError(t, tx.HasMany[ehmtArticle](&taylor, "Articles").Create(&existingTaylorArticle))

	logged, ctx := ehmtWithQueryLog(t, tx)
	newArticle, err := logged.HasManyThrough[ehmtArticle](&team1, "Articles").CreateOrFirst(
		map[string]any{"title": "Laravel Forever"},
		map[string]any{"user_id": tony.ID},
	)
	require.NoError(t, err)
	require.NotNil(t, newArticle)

	assert.False(t, ehmtWasRecentlyCreated(ctx))
	assert.True(t, ehmtArticleIs(&existingTaylorArticle, newArticle))
	require.NoError(t, tx.Query[ehmtArticle]().Refresh(newArticle))
	assert.Equal(t, "Laravel Forever", newArticle.Title)
	require.NoError(t, tx.Query[ehmtArticle]().Load(newArticle, "User"))
	assert.True(t, ehmtUserIs(&taylor, newArticle.User))

	require.NoError(t, tx.Query[ehmtArticle]().Refresh(&existingTaylorArticle))
	assert.Equal(t, "Laravel Forever", existingTaylorArticle.Title)
	require.NoError(t, tx.Query[ehmtArticle]().Refresh(&existingTonyArticle))
	assert.Equal(t, "The New createOrFirst Method", existingTonyArticle.Title)
	require.NoError(t, tx.Query[ehmtArticle]().Load(&existingTonyArticle, "User"))
	assert.True(t, ehmtUserIs(&tony, existingTonyArticle.User))
}

func TestEloquentHasManyThrough_UpdateOrCreateAffectingWrongModelsRegression(t *testing.T) {
	tx := ehmtSetup(t)

	team1 := ehmtTeam{}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team1))
	team2 := ehmtTeam{}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team2))

	// Jane's ID matches team1's ID (1) to trigger the regression scenario where a through join's
	// intermediate table ID would clobber the related model's ID if columns were unselected.
	jane := ehmtUser{Name: "Jane", Slug: ehmtStringPtr("jane-slug"), TeamID: &team2.ID}
	require.NoError(t, tx.Query[ehmtUser]().Create(&jane))
	john := ehmtUser{Name: "John", Slug: ehmtStringPtr("john-slug"), TeamID: &team1.ID}
	require.NoError(t, tx.Query[ehmtUser]().Create(&john))

	taylor := ehmtUser{Name: "Taylor"}
	require.NoError(t, tx.Query[ehmtUser]().Create(&taylor))
	_, err := tx.Query[ehmtTeam]().Where("id", team1.ID).Update("owner_id", taylor.ID)
	require.NoError(t, err)

	assert.Equal(t, uint64(2), john.ID)
	assert.Equal(t, uint64(1), jane.ID)

	require.NoError(t, tx.Query[ehmtUser]().Refresh(&john))
	require.NoError(t, tx.Query[ehmtUser]().Refresh(&jane))
	assert.Equal(t, uint64(2), john.ID)
	assert.Equal(t, uint64(1), jane.ID)
	require.NotNil(t, john.Slug)
	require.NotNil(t, jane.Slug)
	assert.Equal(t, "john-slug", *john.Slug)
	assert.Equal(t, "jane-slug", *jane.Slug)

	updated, err := tx.HasManyThrough[ehmtUser](&taylor, "TeamMates").UpdateOrCreate(
		map[string]any{"name": "John"},
		map[string]any{"slug": "john-doe"},
	)
	require.NoError(t, err)
	require.NotNil(t, updated)

	freshJohn, err := tx.Query[ehmtUser]().Fresh(&john)
	require.NoError(t, err)
	require.NotNil(t, freshJohn)
	require.NotNil(t, freshJohn.Slug)
	assert.Equal(t, "john-doe", *freshJohn.Slug)

	freshJane, err := tx.Query[ehmtUser]().Fresh(&jane)
	require.NoError(t, err)
	require.NotNil(t, freshJane)
	require.NotNil(t, freshJane.Slug)
	assert.Equal(t, "jane-slug", *freshJane.Slug)
}

func TestEloquentHasManyThrough_One(t *testing.T) {
	tx := ehmtSetup(t)

	team := ehmtTeam{}
	require.NoError(t, tx.Query[ehmtTeam]().Create(&team))

	user := ehmtUser{TeamID: &team.ID, Name: str.Random(16)}
	require.NoError(t, tx.Query[ehmtUser]().Create(&user))

	now := carbon.Now()
	older := ehmtArticle{
		UserID:     user.ID,
		Title:      str.Random(16),
		Timestamps: databaseorm.Timestamps{CreatedAt: carbon.NewDateTime(now.SubDay())},
	}
	require.NoError(t, tx.Query[ehmtArticle]().Create(&older))

	latestArticle := ehmtArticle{
		UserID:     user.ID,
		Title:      str.Random(16),
		Timestamps: databaseorm.Timestamps{CreatedAt: carbon.NewDateTime(now)},
	}
	require.NoError(t, tx.Query[ehmtArticle]().Create(&latestArticle))

	// Exercise HasManyThroughQuery.One() chained with Latest(), mirroring
	// `$this->articles()->one()->latest()`, as well as eager/lazy loading LatestArticle.
	viaOne, err := tx.HasManyThrough[ehmtArticle](&team, "Articles").One().Latest().GetResults()
	require.NoError(t, err)
	require.NotNil(t, viaOne)
	assert.Equal(t, latestArticle.ID, viaOne.ID)

	require.NoError(t, tx.Query[ehmtTeam]().Load(&team, "LatestArticle"))
	require.NotNil(t, team.LatestArticle)
	assert.Equal(t, latestArticle.ID, team.LatestArticle.ID)
}
