package global_scopes

// Round-10 (candidate 35) behavioural supplement to the corpus port in
// laravel_port_global_scopes_test.go: it is NOT a port of a Laravel test method, but a Go-side pin
// proving at real sqlite that a scope the RELATION carries reaches an eager read — the builder-local
// form of the related model's global scope, which Laravel applies to the eager child through
// applyScopes(). The relation mounts the scope on its own query (OnQuery), and the eager runner keeps
// it on the child. It reuses the corpus harness's schema and relation seeds.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
)

// eagerScopedRelated is the eager-read target in "table": it carries the related_id FK the HasMany
// resolves on and a column for the relation's mounted scope to filter.
type eagerScopedRelated struct {
	ID        uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	Active    int    `gorm:"column:active"`
	Foo       string `gorm:"column:foo"`
	RelatedID uint64 `gorm:"column:related_id"`
}

func (eagerScopedRelated) TableName() string { return "table" }

// eagerScopedOwner reads table2 and eager-loads "Related" from table; the relation mounts the
// ActiveScope (active = 1) beside the corpus's foo = "bar" constraint, so the eager child must blend
// both predicates.
type eagerScopedOwner struct {
	ID      uint64                `gorm:"column:id;primaryKey;autoIncrement"`
	Name    string                `gorm:"column:name"`
	Active  int                   `gorm:"column:active"`
	Bar     string                `gorm:"column:bar"`
	Related []*eagerScopedRelated `gorm:"-"`
}

func (eagerScopedOwner) TableName() string { return "table2" }

func (eagerScopedOwner) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Related": contractsorm.HasMany{
			Related:    &eagerScopedRelated{},
			ForeignKey: "related_id",
			OnQuery: contractsorm.Rel[eagerScopedRelated](func(q contractsorm.Query[eagerScopedRelated]) contractsorm.Query[eagerScopedRelated] {
				return q.Where("foo", "bar").ApplyScope("ActiveScope", globalScopesActiveScope[eagerScopedRelated])
			}),
		},
	}
}

func TestEagerGlobalScopes_RelatedModelScopeReachesEagerChild(t *testing.T) {
	tx := newRelationQuery(t)
	globalScopesSchema(t, tx)
	globalScopesSeedRelationRows(t, tx)

	owners, err := tx.Query[eagerScopedOwner]().With("Related").Get()
	require.NoError(t, err)

	byName := map[string]eagerScopedOwner{}
	for _, owner := range owners {
		byName[owner.Name] = owner
	}

	// Owner "a" carries two related rows with foo = "bar" - one active, one not. The related model's
	// ActiveScope must keep only the active one; without the scope on the eager child both load.
	require.Contains(t, byName, "a")
	require.Len(t, byName["a"].Related, 1, "the eager child must carry the relation's mounted ActiveScope")
	require.Equal(t, int(1), byName["a"].Related[0].Active)
}

type eagerNoPropCountry struct {
	ID          uint64             `gorm:"column:id;primaryKey;autoIncrement"`
	Name        string             `gorm:"column:name"`
	Users       []*eagerNoPropUser `gorm:"-"`
	Posts       []*eagerNoPropPost `gorm:"-"`
	UsersCount  int64              `gorm:"column:users_count;->"`
	UsersExists bool               `gorm:"column:users_exists;->"`
}

func (eagerNoPropCountry) TableName() string { return "enp_countries" }

func (eagerNoPropCountry) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Users": contractsorm.HasMany{
			Related:    &eagerNoPropUser{},
			ForeignKey: "country_id",
		},
		"Posts": contractsorm.HasManyThrough{
			Related:   &eagerNoPropPost{},
			Through:   &eagerNoPropUser{},
			FirstKey:  "country_id",
			SecondKey: "user_id",
			OnQuery: contractsorm.Rel[eagerNoPropPost](func(q contractsorm.Query[eagerNoPropPost]) contractsorm.Query[eagerNoPropPost] {
				return q.ApplyScope("published", func(q contractsorm.Query[eagerNoPropPost]) contractsorm.Query[eagerNoPropPost] {
					return q.Where("published", 1)
				})
			}),
		},
	}
}

type eagerNoPropUser struct {
	ID        uint64                `gorm:"column:id;primaryKey;autoIncrement"`
	CountryID uint64                `gorm:"column:country_id"`
	Name      string                `gorm:"column:name"`
	DeletedAt databaseorm.DeletedAt `gorm:"column:deleted_at"`
}

func (eagerNoPropUser) TableName() string { return "enp_users" }

type eagerNoPropPost struct {
	ID        uint64                `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    uint64                `gorm:"column:user_id"`
	Name      string                `gorm:"column:name"`
	Published int                   `gorm:"column:published"`
	DeletedAt databaseorm.DeletedAt `gorm:"column:deleted_at"`
}

func (eagerNoPropPost) TableName() string { return "enp_posts" }

// TestEagerGlobalScopes_OuterBuilderScopeDoesNotPropagateToEagerOrThrough verifies at real sqlite
// that an outer builder's ApplyScope filters only the parent query and never leaks into plain eager
// With(...) or through eager With(...) child queries, even when parent and child share column names.
func TestEagerGlobalScopes_OuterBuilderScopeDoesNotPropagateToEagerOrThrough(t *testing.T) {
	t.Run("plain eager With", func(t *testing.T) {
		tx := newRelationQuery(t)
		globalScopesSchema(t, tx)
		globalScopesSeedRelationRows(t, tx)

		// Outer scope restricts table2 to active = 0 and name = "a" (table also has active, where
		// the matching related row has active = 1, and has no "bar" column). If the outer scope
		// leaked into the eager child, either the query would error on "bar" or drop active = 1 rows.
		owners, err := tx.Query[eagerScopedOwner]().
			ApplyScope("outer_only", func(q contractsorm.Query[eagerScopedOwner]) contractsorm.Query[eagerScopedOwner] {
				return q.Where("bar", "baz").Where("name", "a")
			}).
			With("Related").
			Get()
		require.NoError(t, err)
		require.Len(t, owners, 1)
		assert.Equal(t, "a", owners[0].Name)
		require.Len(t, owners[0].Related, 1)
		assert.Equal(t, int(1), owners[0].Related[0].Active)
	})

	t.Run("through eager With", func(t *testing.T) {
		tx := newRelationQuery(t)
		runRelationSchema(t, tx,
			`create table enp_countries (id integer primary key autoincrement, name text)`,
			`create table enp_users (id integer primary key autoincrement, country_id integer, name text, deleted_at datetime)`,
			`create table enp_posts (id integer primary key autoincrement, user_id integer, name text, published integer, deleted_at datetime)`,
		)

		us := &eagerNoPropCountry{Name: "US"}
		uk := &eagerNoPropCountry{Name: "UK"}
		require.NoError(t, tx.Query[eagerNoPropCountry]().Create(us))
		require.NoError(t, tx.Query[eagerNoPropCountry]().Create(uk))

		liveUser := &eagerNoPropUser{CountryID: us.ID, Name: "alice"}
		trashedUser := &eagerNoPropUser{CountryID: us.ID, Name: "bob"}
		require.NoError(t, tx.Query[eagerNoPropUser]().Create(liveUser))
		require.NoError(t, tx.Query[eagerNoPropUser]().Create(trashedUser))
		_, err := tx.Query[eagerNoPropUser]().Delete(trashedUser)
		require.NoError(t, err)

		pubPost := &eagerNoPropPost{UserID: liveUser.ID, Name: "post_one", Published: 1}
		draftPost := &eagerNoPropPost{UserID: liveUser.ID, Name: "post_draft", Published: 0}
		trashedPost := &eagerNoPropPost{UserID: liveUser.ID, Name: "post_trashed", Published: 1}
		trashedUserPost := &eagerNoPropPost{UserID: trashedUser.ID, Name: "post_deleted_parent", Published: 1}
		require.NoError(t, tx.Query[eagerNoPropPost]().Create(pubPost))
		require.NoError(t, tx.Query[eagerNoPropPost]().Create(draftPost))
		require.NoError(t, tx.Query[eagerNoPropPost]().Create(trashedPost))
		require.NoError(t, tx.Query[eagerNoPropPost]().Create(trashedUserPost))
		_, err = tx.Query[eagerNoPropPost]().Delete(trashedPost)
		require.NoError(t, err)

		// Outer scope constrains "name" = "US". Both enp_users and enp_posts also have a "name"
		// column with non-"US" values, so any scope leakage into the through eager queries would
		// drop pubPost or fail with an ambiguous column error.
		countries, err := tx.Query[eagerNoPropCountry]().
			ApplyScope("only_us", func(q contractsorm.Query[eagerNoPropCountry]) contractsorm.Query[eagerNoPropCountry] {
				return q.Where("name", "US")
			}).
			With("Posts").
			Get()
		require.NoError(t, err)
		require.Len(t, countries, 1)
		assert.Equal(t, "US", countries[0].Name)
		require.Len(t, countries[0].Posts, 1)
		assert.Equal(t, "post_one", countries[0].Posts[0].Name)
	})

	t.Run("WithCount, WithExists, and soft-deletable plain eager With callback", func(t *testing.T) {
		tx := newRelationQuery(t)
		runRelationSchema(t, tx,
			`create table enp_countries (id integer primary key autoincrement, name text)`,
			`create table enp_users (id integer primary key autoincrement, country_id integer, name text, deleted_at datetime)`,
		)

		us := &eagerNoPropCountry{Name: "US"}
		uk := &eagerNoPropCountry{Name: "UK"}
		require.NoError(t, tx.Query[eagerNoPropCountry]().Create(us))
		require.NoError(t, tx.Query[eagerNoPropCountry]().Create(uk))

		alice := &eagerNoPropUser{CountryID: us.ID, Name: "alice"}
		carol := &eagerNoPropUser{CountryID: us.ID, Name: "carol"}
		trashedAlice := &eagerNoPropUser{CountryID: us.ID, Name: "alice"}
		require.NoError(t, tx.Query[eagerNoPropUser]().Create(alice))
		require.NoError(t, tx.Query[eagerNoPropUser]().Create(carol))
		require.NoError(t, tx.Query[eagerNoPropUser]().Create(trashedAlice))
		_, err := tx.Query[eagerNoPropUser]().Delete(trashedAlice)
		require.NoError(t, err)

		// Outer scope constrains "name" = "US" while enp_users rows have name "alice"/"carol":
		// outer scope must not leak into WithCount, WithExists, or eager With("Users", ...), while
		// each subquery/eager callback's own ApplyScope and enp_users's SoftDeletingScope both apply.
		countries, err := tx.Query[eagerNoPropCountry]().
			ApplyScope("only_us", func(q contractsorm.Query[eagerNoPropCountry]) contractsorm.Query[eagerNoPropCountry] {
				return q.Where("name", "US")
			}).
			WithCountRel[eagerNoPropUser]("Users", "", func(q contractsorm.Query[eagerNoPropUser]) contractsorm.Query[eagerNoPropUser] {
			return q.ApplyScope("only_alice", func(q contractsorm.Query[eagerNoPropUser]) contractsorm.Query[eagerNoPropUser] {
				return q.Where("name", "alice")
			})
		}).
			WithExists("Users").
			WithRel[eagerNoPropUser]("Users", func(q contractsorm.Query[eagerNoPropUser]) contractsorm.Query[eagerNoPropUser] {
			return q.ApplyScope("only_alice", func(q contractsorm.Query[eagerNoPropUser]) contractsorm.Query[eagerNoPropUser] {
				return q.Where("name", "alice")
			})
		}).
			Get()
		require.NoError(t, err)
		require.Len(t, countries, 1)
		assert.Equal(t, "US", countries[0].Name)
		assert.Equal(t, int64(1), countries[0].UsersCount)
		assert.True(t, countries[0].UsersExists)
		require.Len(t, countries[0].Users, 1)
		assert.Equal(t, alice.ID, countries[0].Users[0].ID)
	})
}
