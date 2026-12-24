package orm_relation

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/errors"
)

// This file ports Laravel's tests/Database/DatabaseEloquentHasOneThroughOfManyTest.php (12.x) onto
// the framework ORM: one Go test per applicable Laravel test method, named
// TestHasOneThroughOfMany_<method without the test prefix>. The five tables mirror the corpus's
// createSchema(); rows are seeded through the ORM, and relations are loaded explicitly through
// OrmBuilder.Load — the harness's lazy-loading rule, since Go has no property-access magic.
//
// Laravel checks compiled SQL strings in some tests and behaviour in others. Every SQL expectation
// this file cites was measured with the oracle (.claude/laravel-oracle/oracle.php against
// illuminate/database v12.55.1), not recalled. PHP-only relation-object introspection tests and
// intentionally unported divergences where our ORM cannot produce Laravel's SQL or behaviour are
// omitted rather than weakened.
//
// # How our has-one-through of-many maps onto Laravel's
//
// Laravel attaches a one-of-many join (a grouped aggregate subquery) to every path that reads a
// hasOneThrough(...)->ofMany() relation: the relation's own query, WHERE-EXISTS subqueries and eager
// loads. The Go ORM renders the same join on all three: the read path joins the aggregate subquery
// over the through join (one nested level per declared column, the related key appended as MAX when
// missing — see oneOfManyJoin in database/gorm/eager_loader.go), the existence subqueries behind
// WhereHas / WithCount / WithExists carry it, and the eager loader constrains the through key inside
// the innermost subquery. The upstream tests omitted from this file are the ones whose assertion
// has no Go equivalent: relation-name introspection, the PHP-only accessors, and the composed SQL
// that joins a live relation’s single-parent constraint with an eager in-list — the builder exposes
// no live relation object; the eager reads those constraints belong to are asserted instead.

// --- models ------------------------------------------------------------------

// hasOneThroughOfManyUser ports HasOneThroughOfManyTestUser: only the id column is real; everything
// else is a relation destination or an aggregate alias destination, kept out of the table by gorm:"-".
type hasOneThroughOfManyUser struct {
	ID uint `gorm:"column:id;primaryKey;autoIncrement"`

	Intermediates                   []*hasOneThroughOfManyIntermediate `gorm:"-"`
	Logins                          []*hasOneThroughOfManyLogin        `gorm:"-"`
	LatestLogin                     *hasOneThroughOfManyLogin          `gorm:"-"`
	LatestLoginWithSoftDeletes      *hasOneThroughOfManySoftLogin      `gorm:"-"`
	LatestLoginWithShortcut         *hasOneThroughOfManyLogin          `gorm:"-"`
	LatestLoginWithInvalidAggregate *hasOneThroughOfManyLogin          `gorm:"-"`
	LatestLoginWithoutGlobalScope   *hasOneThroughOfManySoftLogin      `gorm:"-"`
	FirstLogin                      *hasOneThroughOfManyLogin          `gorm:"-"`
	LatestLoginWithFooState         *hasOneThroughOfManyLogin          `gorm:"-"`
	States                          []*hasOneThroughOfManyState        `gorm:"-"`
	FooState                        *hasOneThroughOfManyState          `gorm:"-"`
	LastUpdatedFooState             *hasOneThroughOfManyState          `gorm:"-"`
	Prices                          []*hasOneThroughOfManyPrice        `gorm:"-"`
	Price                           *hasOneThroughOfManyPrice          `gorm:"-"`
	PriceWithoutKeyInAggregates     *hasOneThroughOfManyPrice          `gorm:"-"`
	PriceWithShortcut               *hasOneThroughOfManyPrice          `gorm:"-"`
	PriceWithoutGlobalScope         *hasOneThroughOfManyPrice          `gorm:"-"`
	LatestUpdatedLatestCreatedState *hasOneThroughOfManyState          `gorm:"-"`
}

func (hasOneThroughOfManyUser) TableName() string { return "users" }

func (hasOneThroughOfManyUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Intermediates": contractsorm.HasMany{Related: &hasOneThroughOfManyIntermediate{}, ForeignKey: "user_id"},
		// logins(): through intermediates has logins — the plain shape of the corpus's
		// through('intermediates')->has('logins') chain.
		"Logins": contractsorm.HasManyThrough{Related: &hasOneThroughOfManyLogin{}, Through: &hasOneThroughOfManyIntermediate{}},
		// latest_login(): hasOneThrough(...)->ofMany(), the aggregate defaulting to id MAX.
		"LatestLogin": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManyLogin{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query { return q.OfMany("", "") },
		},
		// latest_login_with_soft_deletes(): the same shape over a soft-deleting model.
		"LatestLoginWithSoftDeletes": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManySoftLogin{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query { return q.OfMany("", "") },
		},
		// latest_login_with_shortcut(): logins()->one()->latestOfMany().
		"LatestLoginWithShortcut": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManyLogin{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query { return q.LatestOfMany() },
		},
		// latest_login_with_invalid_aggregate(): ofMany('id', 'count') — Laravel rejects 'count'.
		"LatestLoginWithInvalidAggregate": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManyLogin{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query { return q.OfMany("id", "count") },
		},
		// latest_login_without_global_scope(): RemoveScope() before LatestOfMany() drops both
		// mounted scopes and built-in SoftDeletingScope from the outer query and the inner
		// aggregate subquery.
		"LatestLoginWithoutGlobalScope": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManySoftLogin{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.ApplyScope("test", func(sq contractsorm.Query) contractsorm.Query {
					return sq.Where("logins.id", 0).OrderBy("logins.id")
				}).RemoveScope("test").RemoveScope(contractsorm.SoftDeletingScope).LatestOfMany()
			},
		},
		// first_login(): ofMany('id', 'min').
		"FirstLogin": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManyLogin{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query { return q.OfMany("id", "MIN") },
		},
		// latest_login_with_foo_state(): ofMany(['id' => 'max'], join states, where states.type=foo).
		"LatestLoginWithFooState": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManyLogin{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.OfManyColumns([]contractsorm.OfManyColumn{{Column: "id", Aggregate: "max"}}, func(sub contractsorm.Query) contractsorm.Query {
					return sub.Join("states", "states.intermediate_id", "=", "logins.intermediate_id").Where("states.type", "foo")
				})
			},
		},
		// states(): through($this->intermediates())->has(fn ($i) => $i->states()) — the nested through
		// chain reduces to the same two-key shape a plain HasManyThrough declares.
		"States": contractsorm.HasManyThrough{Related: &hasOneThroughOfManyState{}, Through: &hasOneThroughOfManyIntermediate{}},
		// foo_state(): ofMany(['id' => 'max'], where type=foo).
		"FooState": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManyState{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.OfManyColumns([]contractsorm.OfManyColumn{{Column: "id", Aggregate: "max"}}, func(sub contractsorm.Query) contractsorm.Query { return sub.Where("type", "foo") })
			},
		},
		// last_updated_foo_state(): ofMany(['updated_at' => 'max', 'id' => 'max'], where type=foo).
		"LastUpdatedFooState": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManyState{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.OfManyColumns([]contractsorm.OfManyColumn{{Column: "updated_at", Aggregate: "max"}, {Column: "id", Aggregate: "max"}}, func(sub contractsorm.Query) contractsorm.Query { return sub.Where("type", "foo") })
			},
		},
		// prices(): throughIntermediates()->hasPrices().
		"Prices": contractsorm.HasManyThrough{Related: &hasOneThroughOfManyPrice{}, Through: &hasOneThroughOfManyIntermediate{}},
		// price(): ofMany(['published_at' => 'max', 'id' => 'max'], where published_at < now()).
		"Price": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManyPrice{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.OfManyColumns([]contractsorm.OfManyColumn{{Column: "published_at", Aggregate: "max"}, {Column: "id", Aggregate: "max"}}, func(sub contractsorm.Query) contractsorm.Query { return sub.Where("published_at", "<", time.Now()) })
			},
		},
		// price_without_key_in_aggregates(): ofMany(['published_at' => 'MAX']) — Laravel adds the
		// key (id MAX) when the aggregate set omits it.
		"PriceWithoutKeyInAggregates": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManyPrice{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.OfManyColumns([]contractsorm.OfManyColumn{{Column: "published_at", Aggregate: "MAX"}})
			},
		},
		// price_with_shortcut(): latestOfMany(['published_at', 'id']).
		"PriceWithShortcut": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManyPrice{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query { return q.LatestOfMany("published_at", "id") },
		},
		// price_without_global_scope(): the multi-aggregate price() with RemoveScope before OfMany.
		"PriceWithoutGlobalScope": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManyPrice{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.RemoveScope(contractsorm.SoftDeletingScope).OfManyColumns([]contractsorm.OfManyColumn{{Column: "published_at", Aggregate: "max"}, {Column: "id", Aggregate: "max"}}, func(sub contractsorm.Query) contractsorm.Query { return sub.Where("published_at", "<", time.Now()) })
			},
		},
		// latest_updated_latest_created_state(): ofMany(['updated_at' => 'max', 'created_at' => 'max']) —
		// two columns distinct from the key, so the key is appended as MAX after them.
		"LatestUpdatedLatestCreatedState": contractsorm.HasOneThrough{
			Related: &hasOneThroughOfManyState{}, Through: &hasOneThroughOfManyIntermediate{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.OfManyColumns([]contractsorm.OfManyColumn{
					{Column: "updated_at", Aggregate: "max"},
					{Column: "created_at", Aggregate: "max"},
				})
			},
		},
	}
}

// hasOneThroughOfManyIntermediate ports HasOneThroughOfManyTestIntermediate, with its three HasMany
// destinations used for seeding.
type hasOneThroughOfManyIntermediate struct {
	ID     uint `gorm:"column:id;primaryKey;autoIncrement"`
	UserID uint `gorm:"column:user_id"`

	Logins []*hasOneThroughOfManyLogin `gorm:"-"`
	States []*hasOneThroughOfManyState `gorm:"-"`
	Prices []*hasOneThroughOfManyPrice `gorm:"-"`
}

func (hasOneThroughOfManyIntermediate) TableName() string { return "intermediates" }

func (hasOneThroughOfManyIntermediate) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Logins": contractsorm.HasMany{Related: &hasOneThroughOfManyLogin{}, ForeignKey: "intermediate_id"},
		"States": contractsorm.HasMany{Related: &hasOneThroughOfManyState{}, ForeignKey: "intermediate_id"},
		"Prices": contractsorm.HasMany{Related: &hasOneThroughOfManyPrice{}, ForeignKey: "intermediate_id"},
	}
}

// hasOneThroughOfManyLogin ports HasOneThroughOfManyTestLogin.
type hasOneThroughOfManyLogin struct {
	ID             uint `gorm:"column:id;primaryKey;autoIncrement"`
	IntermediateID uint `gorm:"column:intermediate_id"`
}

func (hasOneThroughOfManyLogin) TableName() string { return "logins" }

// hasOneThroughOfManySoftLogin ports HasOneThroughOfManyTestLoginWithSoftDeletes: the same table,
// carrying the framework's soft-delete field.
type hasOneThroughOfManySoftLogin struct {
	databaseorm.SoftDeletes

	ID             uint `gorm:"column:id;primaryKey;autoIncrement"`
	IntermediateID uint `gorm:"column:intermediate_id"`
}

func (hasOneThroughOfManySoftLogin) TableName() string { return "logins" }

// hasOneThroughOfManyState ports HasOneThroughOfManyTestState. The corpus gives it timestamps and
// fills created_at with now(); the sqlite driver hands datetime columns back as time.Time, so the
// port seeds time.Time values where a test needs them and leaves the zero value otherwise — no
// ported assertion reads the timestamps besides the explicit seeds.
type hasOneThroughOfManyState struct {
	ID             uint      `gorm:"column:id;primaryKey;autoIncrement"`
	State          string    `gorm:"column:state"`
	Type           string    `gorm:"column:type"`
	IntermediateID uint      `gorm:"column:intermediate_id"`
	CreatedAt      time.Time `gorm:"column:created_at"`
	UpdatedAt      time.Time `gorm:"column:updated_at"`
}

func (hasOneThroughOfManyState) TableName() string { return "states" }

// hasOneThroughOfManyPrice ports HasOneThroughOfManyTestPrice. The corpus casts published_at to a
// datetime; the sqlite driver hands datetime columns back as time.Time, and the port only ever
// compares row ids.
type hasOneThroughOfManyPrice struct {
	ID             uint      `gorm:"column:id;primaryKey;autoIncrement"`
	PublishedAt    time.Time `gorm:"column:published_at"`
	IntermediateID uint      `gorm:"column:intermediate_id"`
}

func (hasOneThroughOfManyPrice) TableName() string { return "prices" }

// hasOneThroughOfManyAggregateDest is the scan target for withCount / withExists reads: Laravel
// exposes latest_login_count / latest_login_exists / foo_state_exists as dynamic attributes on the
// user model, while a Go model's table columns are fixed — the alias destinations must live on a
// separate struct or every users insert would try to write the pseudo-columns.
type hasOneThroughOfManyAggregateDest struct {
	ID                uint `gorm:"column:id"`
	LatestLoginCount  int  `gorm:"column:latest_login_count"`
	LatestLoginExists bool `gorm:"column:latest_login_exists"`
	FooStateExists    bool `gorm:"column:foo_state_exists"`
}

// --- schema and seeding ------------------------------------------------------

// hasOneThroughOfManySchema mirrors the corpus's createSchema() in sqlite DDL.
func hasOneThroughOfManySchema(t *testing.T, query contractsorm.Query) {
	t.Helper()

	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement)`,
		`create table intermediates (id integer primary key autoincrement, user_id integer not null)`,
		`create table logins (id integer primary key autoincrement, intermediate_id integer not null, deleted_at datetime null)`,
		`create table states (id integer primary key autoincrement, state varchar not null, type varchar not null, intermediate_id integer not null, created_at datetime null, updated_at datetime null)`,
		`create table prices (id integer primary key autoincrement, published_at datetime not null, intermediate_id integer not null)`,
	)
}

// hasOneThroughOfManySeedUser creates a users row, like HasOneThroughOfManyTestUser::create().
func hasOneThroughOfManySeedUser(t *testing.T, query contractsorm.Query, id uint) hasOneThroughOfManyUser {
	t.Helper()

	// The corpus's users table carries only the auto-increment id, and the ORM compiles an
	// all-defaults struct insert as `insert into "users" () values ()`, which sqlite rejects
	// (Laravel compiles `default values`). The helper therefore writes the explicit id the
	// auto increment would assign; every assertion observes the same rows.
	user := hasOneThroughOfManyUser{ID: id}
	require.NoError(t, cloneRelationQuery(t, query).Model(&user).Create(map[string]any{"id": id}))

	return user
}

// hasOneThroughOfManySeedIntermediates ports factory()->hasIntermediates(count): count intermediate
// rows, each pointing at the user, created in order. The user's Intermediates slice is loaded after
// the creates, so intermediates[0] is the corpus's `intermediates->first()` and the last element is
// `intermediates->last()`.
func hasOneThroughOfManySeedIntermediates(t *testing.T, query contractsorm.Query, user *hasOneThroughOfManyUser, count int) []*hasOneThroughOfManyIntermediate {
	t.Helper()

	for i := 0; i < count; i++ {
		intermediate := hasOneThroughOfManyIntermediate{}
		require.NoError(t, cloneRelationQuery(t, query).Relation(user, "Intermediates").Create(&intermediate))
	}

	require.NoError(t, cloneRelationQuery(t, query).Load(user, "Intermediates"))
	require.Len(t, user.Intermediates, count)

	return user.Intermediates
}

// hasOneThroughOfManyCreateLogin ports $intermediate->logins()->create().
func hasOneThroughOfManyCreateLogin(t *testing.T, query contractsorm.Query, intermediate *hasOneThroughOfManyIntermediate) hasOneThroughOfManyLogin {
	t.Helper()

	login := hasOneThroughOfManyLogin{}
	require.NoError(t, cloneRelationQuery(t, query).Relation(intermediate, "Logins").Create(&login))

	return login
}

// hasOneThroughOfManyCreateState ports $intermediate->states()->create([...]).
func hasOneThroughOfManyCreateState(t *testing.T, query contractsorm.Query, intermediate *hasOneThroughOfManyIntermediate, state hasOneThroughOfManyState) hasOneThroughOfManyState {
	t.Helper()

	require.NoError(t, cloneRelationQuery(t, query).Relation(intermediate, "States").Create(&state))

	return state
}

// hasOneThroughOfManyCreatePrice ports $intermediate->prices()->create(['published_at' => ...]).
func hasOneThroughOfManyCreatePrice(t *testing.T, query contractsorm.Query, intermediate *hasOneThroughOfManyIntermediate, publishedAt time.Time) hasOneThroughOfManyPrice {
	t.Helper()

	price := hasOneThroughOfManyPrice{PublishedAt: publishedAt}
	require.NoError(t, cloneRelationQuery(t, query).Relation(intermediate, "Prices").Create(&price))

	return price
}

// --- ports of the corpus -----------------------------------------------------

func TestHasOneThroughOfMany_CorrectLatestOfManyQuery(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)

	// Laravel's HasOneOrManyThrough::prepareQueryBuilder appends `"intermediates"."user_id" as
	// "laravel_through_key"` onto `"logins".*` for every model-row read (get, first, find, eager
	// loads), measured with the oracle against illuminate/database v12.55.1:
	//   select "logins".*, "intermediates"."user_id" as "laravel_through_key" from "logins" inner
	//   join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" inner join (select
	//   MAX("logins"."id") as "id_aggregate", "intermediates"."user_id" from "logins" inner join
	//   "intermediates" on "intermediates"."id" = "logins"."intermediate_id" where
	//   "intermediates"."user_id" = ? group by "intermediates"."user_id") as "latest_login" on
	//   "latest_login"."id_aggregate" = "logins"."id" and "latest_login"."user_id" =
	//   "intermediates"."user_id" where "intermediates"."user_id" = ?
	// The Go form of $user->latest_login()->get() is Query.Related; ToSql().Get renders that
	// statement without executing it.
	statement := cloneRelationQuery(t, query).Related(&user, "LatestLogin").ToSql().Get(&hasOneThroughOfManyLogin{})
	assert.Equal(t, `select "logins".*, "intermediates"."user_id" as "laravel_through_key" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" inner join (select MAX("logins"."id") as "id_aggregate", "intermediates"."user_id" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" where "intermediates"."user_id" = ? group by "intermediates"."user_id") as "latest_login" on "latest_login"."id_aggregate" = "logins"."id" and "latest_login"."user_id" = "intermediates"."user_id" where "intermediates"."user_id" = ?`, statement)
}

func TestHasOneThroughOfMany_EagerLoadingAppliesConstraintsToInnerJoinSubQuery(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 1)
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	// Laravel pins $relation->getOneOfManySubQuery()->toSql() after addEagerConstraints([$user]);
	// the oracle prints
	//   select MAX("logins"."id") as "id_aggregate", "intermediates"."user_id" from "logins" inner
	//   join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" where
	//   "intermediates"."user_id" = ? and "intermediates"."user_id" in (1) group by
	//   "intermediates"."user_id"
	// — the aggregate subquery groups by the through foreign key and joins across the intermediate
	// table, carrying the live relation’s through-key constraint composed with the eager in-list.
	// The Go ORM has no addEagerConstraints probe (a live relation cannot take an eager in-list), so
	// the port runs the real eager read that constraint belongs to and asserts the statement the
	// loader emits, measured with the oracle for the same read (keys [1]): the in-list sits inside
	// the aggregate subquery, the outer query carries no constraint, and the select list includes
	// laravel_through_key.
	ctx := databasedb.EnableQueryLog(context.Background())
	withContext, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must support WithContext")

	found := []hasOneThroughOfManyUser{}
	require.NoError(t, withContext.WithContext(ctx).Model(&hasOneThroughOfManyUser{}).With("LatestLogin").Get(&found))
	require.Len(t, found, 1)
	require.NotNil(t, found[0].LatestLogin)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the main read and the single joined aggregate read")
	assert.Equal(t, `select "logins".*, "intermediates"."user_id" as "laravel_through_key" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" inner join (select MAX("logins"."id") as "id_aggregate", "intermediates"."user_id" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" where "intermediates"."user_id" in (1) group by "intermediates"."user_id") as "latest_login" on "latest_login"."id_aggregate" = "logins"."id" and "latest_login"."user_id" = "intermediates"."user_id"`, logs[1].Query)
}

func TestHasOneThroughOfMany_EagerLoadingAppliesConstraintsToQuery(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 1)
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	// Laravel pins the relation query’s SQL after addEagerConstraints([$user]); the oracle prints the
	// testCorrectLatestOfManyQuery SQL with the subquery additionally constrained by
	//   "intermediates"."user_id" in (1)
	// — the live relation’s through-key constraint composed with the eager in-list, which no Go
	// chain produces (the builder exposes no live relation object). The port asserts the eager read
	// the constraint belongs to: the query-level statement the loader emits, measured with the
	// oracle for the same read (keys [1]), with the in-list inside the aggregate subquery, no
	// constraint on the outer query, and laravel_through_key in the select list.
	ctx := databasedb.EnableQueryLog(context.Background())
	withContext, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must support WithContext")

	found := []hasOneThroughOfManyUser{}
	require.NoError(t, withContext.WithContext(ctx).Model(&hasOneThroughOfManyUser{}).With("LatestLogin").Get(&found))
	require.Len(t, found, 1)
	require.NotNil(t, found[0].LatestLogin)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the main read and the single joined aggregate read")
	assert.Equal(t, `select "logins".*, "intermediates"."user_id" as "laravel_through_key" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" inner join (select MAX("logins"."id") as "id_aggregate", "intermediates"."user_id" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" where "intermediates"."user_id" in (1) group by "intermediates"."user_id") as "latest_login" on "latest_login"."id_aggregate" = "logins"."id" and "latest_login"."user_id" = "intermediates"."user_id"`, logs[1].Query)
}

func TestHasOneThroughOfMany_GlobalScopeIsNotAppliedWhenRelationIsDefinedWithoutGlobalScope(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 1)
	live := hasOneThroughOfManySoftLogin{IntermediateID: intermediates[0].ID}
	require.NoError(t, cloneRelationQuery(t, query).Create(&live))
	deletedLatest := hasOneThroughOfManySoftLogin{IntermediateID: intermediates[0].ID}
	require.NoError(t, cloneRelationQuery(t, query).Create(&deletedLatest))
	_, err := cloneRelationQuery(t, query).Delete(&deletedLatest)
	require.NoError(t, err)

	ctx := databasedb.EnableQueryLog(context.Background())
	withContext, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must support WithContext")

	var found []hasOneThroughOfManyUser
	require.NoError(t, withContext.WithContext(ctx).Model(&hasOneThroughOfManyUser{}).With("LatestLoginWithoutGlobalScope").Get(&found))
	require.Len(t, found, 1)
	require.NotNil(t, found[0].LatestLoginWithoutGlobalScope)
	assert.Equal(t, deletedLatest.ID, found[0].LatestLoginWithoutGlobalScope.ID,
		"removing scopes before LatestOfMany must include the soft-deleted newest login")

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the main read and the single joined aggregate read")
	assert.Equal(t, `select "logins".*, "intermediates"."user_id" as "laravel_through_key" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" inner join (select MAX("logins"."id") as "id_aggregate", "intermediates"."user_id" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" where "intermediates"."user_id" in (1) group by "intermediates"."user_id") as "latest_login_without_global_scope" on "latest_login_without_global_scope"."id_aggregate" = "logins"."id" and "latest_login_without_global_scope"."user_id" = "intermediates"."user_id"`, logs[1].Query)
}

func TestHasOneThroughOfMany_GlobalScopeIsNotAppliedWhenRelationIsDefinedWithoutGlobalScopeWithComplexQuery(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)

	// Laravel pins price_without_global_scope() over the nested aggregate joins with no surviving
	// orderBy and the closure's own where inside every level; ToSql().Get renders the model-row
	// read select list with laravel_through_key appended.
	statement := cloneRelationQuery(t, query).Related(&user, "PriceWithoutGlobalScope").ToSql().Get(&hasOneThroughOfManyPrice{})
	assert.Equal(t, `select "prices".*, "intermediates"."user_id" as "laravel_through_key" from "prices" inner join "intermediates" on "intermediates"."id" = "prices"."intermediate_id" inner join (select max("prices"."id") as "id_aggregate", min("prices"."published_at") as "published_at_aggregate", "intermediates"."user_id" from "prices" inner join "intermediates" on "intermediates"."id" = "prices"."intermediate_id" inner join (select max("prices"."published_at") as "published_at_aggregate", "intermediates"."user_id" from "prices" inner join "intermediates" on "intermediates"."id" = "prices"."intermediate_id" where "published_at" < ? and "intermediates"."user_id" = ? group by "intermediates"."user_id") as "price_without_global_scope" on "price_without_global_scope"."published_at_aggregate" = "prices"."published_at" and "price_without_global_scope"."user_id" = "intermediates"."user_id" where "published_at" < ? group by "intermediates"."user_id") as "price_without_global_scope" on "price_without_global_scope"."id_aggregate" = "prices"."id" and "price_without_global_scope"."published_at_aggregate" = "prices"."published_at" and "price_without_global_scope"."user_id" = "intermediates"."user_id" where "intermediates"."user_id" = ?`, statement)
}

func TestHasOneThroughOfMany_QualifyingSubSelectColumn(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	// Laravel: $user = HasOneThroughOfManyTestUser::make(); (unsaved parent instance).
	user := hasOneThroughOfManyUser{}

	relation, ok := cloneRelationQuery(t, query).Related(&user, "LatestLogin").(interface {
		QualifySubSelectColumn(column string) string
	})
	require.True(t, ok, "LatestLogin relation must expose QualifySubSelectColumn")
	assert.Equal(t, "latest_login.id", relation.QualifySubSelectColumn("id"))
	assert.Equal(t, "latest_login.id", relation.QualifySubSelectColumn("logins.id"))
}

func TestHasOneThroughOfMany_ItFailsWhenUsingInvalidAggregate(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)
	user := hasOneThroughOfManySeedUser(t, query, 1)
	hasOneThroughOfManySeedIntermediates(t, query, &user, 1)

	// Oracle: constructing the relation throws InvalidArgumentException with the message below
	// (ofMany('id', 'count') — 'count' is not MIN/MAX). The Go ORM rejects the same aggregate: the
	// deferred error surfaces when the relation query is compiled, and Load is this harness's form
	// of the $user->latest_login_with_invalid_aggregate() accessor call.
	err := cloneRelationQuery(t, query).Load(&user, "LatestLoginWithInvalidAggregate")
	require.Error(t, err)
	assert.ErrorIs(t, err, errors.OrmRelationInvalidOfManyAggregate)
	assert.ErrorContains(t, err, "Invalid aggregate [count] used within ofMany relation. Available aggregates: MIN, MAX")
}

func TestHasOneThroughOfMany_ItGetsCorrectResults(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[1]) // the previous login: the relation must skip it
	latestLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "LatestLogin"))
	require.NotNil(t, user.LatestLogin)
	assert.Equal(t, latestLogin.ID, user.LatestLogin.ID)
}

func TestHasOneThroughOfMany_ItGetsCorrectResultsUsingShortcutMethod(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[1])
	latestLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "LatestLoginWithShortcut"))
	require.NotNil(t, user.LatestLoginWithShortcut)
	assert.Equal(t, latestLogin.ID, user.LatestLoginWithShortcut.ID)
}

func TestHasOneThroughOfMany_ItGetsCorrectResultsUsingShortcutReceivingMultipleColumnsMethod(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	_ = hasOneThroughOfManyCreatePrice(t, query, intermediates[1], time.Date(2021, 5, 1, 0, 0, 0, 0, time.UTC))
	price := hasOneThroughOfManyCreatePrice(t, query, intermediates[0], time.Date(2021, 5, 1, 0, 0, 0, 0, time.UTC))

	// Laravel resolves the tied published_at values through latestOfMany(['published_at', 'id']):
	// max(published_at), then the id tie-break => the price on the first intermediate, the one
	// created last.
	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "PriceWithShortcut"))
	require.NotNil(t, user.PriceWithShortcut)
	assert.Equal(t, price.ID, user.PriceWithShortcut.ID)
}

func TestHasOneThroughOfMany_KeyIsAddedToAggregatesWhenMissing(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	_ = hasOneThroughOfManyCreatePrice(t, query, intermediates[1], time.Date(2021, 5, 1, 0, 0, 0, 0, time.UTC))
	price := hasOneThroughOfManyCreatePrice(t, query, intermediates[0], time.Date(2021, 5, 1, 0, 0, 0, 0, time.UTC))

	// Laravel adds the key (id MAX) to the aggregate set when the declared aggregates omit it, so
	// the tied published_at values resolve to the highest id on the first intermediate — the price
	// created last.
	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "PriceWithoutKeyInAggregates"))
	require.NotNil(t, user.PriceWithoutKeyInAggregates)
	assert.Equal(t, price.ID, user.PriceWithoutKeyInAggregates.ID)
}

func TestHasOneThroughOfMany_ItGetsWithConstraintsCorrectResults(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	previousLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[1])
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	// Laravel: $user->latest_login()->whereKey($previousLogin)->getResults() is null — the
	// one-of-many join leaves only the latest login for the constraint to match.
	found := hasOneThroughOfManyLogin{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "LatestLogin").WhereKey(previousLogin.ID).First(&found))
	assert.Zero(t, found.ID)
}

func TestHasOneThroughOfMany_ItEagerLoadsCorrectModels(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[1])
	latestLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	// Laravel: with('latest_login')->first(). The port reads through Get: First(&struct) with an
	// eager load leaves its single-row cursor open while retrieved() runs the eager query, which
	// deadlocks on the harness's one-connection pool, while Get drains its cursor before the eager
	// query runs. The observable is the same — the one user row, with the relation attached.
	found := []hasOneThroughOfManyUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyUser{}).With("LatestLogin").Get(&found))
	require.Len(t, found, 1)

	// Laravel asserts relationLoaded('latest_login'); in Go the eager load shows as the field
	// being populated by the query.
	require.NotNil(t, found[0].LatestLogin)
	assert.Equal(t, latestLogin.ID, found[0].LatestLogin.ID)
}

func TestHasOneThroughOfMany_ItJoinsOtherTableInSubQuery(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "LatestLoginWithFooState"))
	assert.Nil(t, user.LatestLoginWithFooState)

	// Laravel unsets the relation and reads the property again; every Load re-reads, so the second
	// Load is the re-read.
	_ = hasOneThroughOfManyCreateState(t, query, intermediates[0], hasOneThroughOfManyState{Type: "foo", State: "draft"})

	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "LatestLoginWithFooState"))
	assert.NotNil(t, user.LatestLoginWithFooState)
}

func TestHasOneThroughOfMany_HasNested(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	previousLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[0])
	latestLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[1])

	found, err := cloneRelationQuery(t, query).Model(&hasOneThroughOfManyUser{}).WhereHas("LatestLogin", func(q contractsorm.Query) contractsorm.Query {
		return q.Where("logins.id", latestLogin.ID)
	}).Exists()
	require.NoError(t, err)
	assert.True(t, found)

	found, err = cloneRelationQuery(t, query).Model(&hasOneThroughOfManyUser{}).WhereHas("LatestLogin", func(q contractsorm.Query) contractsorm.Query {
		return q.Where("logins.id", previousLogin.ID)
	}).Exists()
	require.NoError(t, err)
	assert.False(t, found)
}

func TestHasOneThroughOfMany_WithHasNested(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	previousLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[0])
	latestLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[1])

	// Laravel: withWhereHas('latest_login', id = latest)->first() matches and loads the relation.
	found := []hasOneThroughOfManyUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyUser{}).WithWhereHas("LatestLogin", func(q contractsorm.Query) contractsorm.Query {
		return q.Where("logins.id", latestLogin.ID)
	}).Get(&found))
	require.Len(t, found, 1)
	require.NotNil(t, found[0].LatestLogin)
	assert.Equal(t, latestLogin.ID, found[0].LatestLogin.ID)

	// Laravel: withWhereHas('latest_login', id = previous)->exists() is false.
	exists, err := cloneRelationQuery(t, query).Model(&hasOneThroughOfManyUser{}).WithWhereHas("LatestLogin", func(q contractsorm.Query) contractsorm.Query {
		return q.Where("logins.id", previousLogin.ID)
	}).Exists()
	require.NoError(t, err)
	assert.False(t, exists)
}

func TestHasOneThroughOfMany_HasCount(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[1])
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	// Laravel: withCount('latest_login')->first()->latest_login_count is 1 — the count subquery
	// counts the one-of-many rows.
	found := hasOneThroughOfManyAggregateDest{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyUser{}).WithCount("LatestLogin").First(&found))
	assert.Equal(t, 1, found.LatestLoginCount)
}

func TestHasOneThroughOfMany_Exists(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	previousLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[1])
	latestLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	exists, err := cloneRelationQuery(t, query).Related(&user, "LatestLogin").WhereKey(previousLogin.ID).Exists()
	require.NoError(t, err)
	assert.False(t, exists)

	exists, err = cloneRelationQuery(t, query).Related(&user, "LatestLogin").WhereKey(latestLogin.ID).Exists()
	require.NoError(t, err)
	assert.True(t, exists)
}

func TestHasOneThroughOfMany_IsMethod(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	login := hasOneThroughOfManyCreateLogin(t, query, intermediates[1])
	second := hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	// Laravel: $relation->is($model) compares the relation result's key with the model's key; the
	// port loads the relation (a fresh read per call) and compares the loaded model's key.
	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "LatestLogin"))
	require.NotNil(t, user.LatestLogin)
	assert.NotEqual(t, login.ID, user.LatestLogin.ID)

	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "LatestLogin"))
	require.NotNil(t, user.LatestLogin)
	assert.Equal(t, second.ID, user.LatestLogin.ID)
}

func TestHasOneThroughOfMany_IsNotMethod(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	login := hasOneThroughOfManyCreateLogin(t, query, intermediates[1])
	second := hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	// Laravel: isNot($model) is the negation of is($model), so the same two key comparisons.
	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "LatestLogin"))
	require.NotNil(t, user.LatestLogin)
	assert.NotEqual(t, login.ID, user.LatestLogin.ID)

	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "LatestLogin"))
	require.NotNil(t, user.LatestLogin)
	assert.Equal(t, second.ID, user.LatestLogin.ID)
}

func TestHasOneThroughOfMany_Get(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	previousLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[1])
	latestLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	logins := []hasOneThroughOfManyLogin{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "LatestLogin").Get(&logins))
	require.Len(t, logins, 1)
	assert.Equal(t, latestLogin.ID, logins[0].ID)

	logins = []hasOneThroughOfManyLogin{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "LatestLogin").WhereKey(previousLogin.ID).Get(&logins))
	assert.Empty(t, logins)
}

func TestHasOneThroughOfMany_Count(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[1])
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	count, err := cloneRelationQuery(t, query).Related(&user, "LatestLogin").Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)
}

func TestHasOneThroughOfMany_Aggregate(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	firstLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[0])
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[1])

	// Laravel re-reads the user (first()) and lazy-loads first_login.
	found := hasOneThroughOfManyUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&found).First(&found))
	require.NoError(t, cloneRelationQuery(t, query).Load(&found, "FirstLogin"))

	require.NotNil(t, found.FirstLogin)
	assert.Equal(t, firstLogin.ID, found.FirstLogin.ID)
}

func TestHasOneThroughOfMany_JoinConstraints(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	_ = hasOneThroughOfManyCreateState(t, query, intermediates[1], hasOneThroughOfManyState{Type: "foo", State: "draft"})
	currentForState := hasOneThroughOfManyCreateState(t, query, intermediates[0], hasOneThroughOfManyState{Type: "foo", State: "active"})
	_ = hasOneThroughOfManyCreateState(t, query, intermediates[0], hasOneThroughOfManyState{Type: "bar", State: "baz"})

	found := hasOneThroughOfManyUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&found).First(&found))
	require.NoError(t, cloneRelationQuery(t, query).Load(&found, "FooState"))

	require.NotNil(t, found.FooState)
	assert.Equal(t, currentForState.ID, found.FooState.ID)
}

func TestHasOneThroughOfMany_MultipleAggregates(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
	_ = hasOneThroughOfManyCreatePrice(t, query, intermediates[1], time.Date(2021, 5, 1, 0, 0, 0, 0, time.UTC))
	price := hasOneThroughOfManyCreatePrice(t, query, intermediates[0], time.Date(2021, 5, 1, 0, 0, 0, 0, time.UTC))

	// Laravel's price() aggregates max(published_at) then max(id) over the user's prices with
	// published_at < now(); the tied published_at values resolve to the highest id — the price
	// created last, on the first intermediate.
	found := hasOneThroughOfManyUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&found).First(&found))
	require.NoError(t, cloneRelationQuery(t, query).Load(&found, "Price"))

	require.NotNil(t, found.Price)
	assert.Equal(t, price.ID, found.Price.ID)
}

func TestHasOneThroughOfMany_EagerLoadingWithMultipleAggregates(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user1 := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates1 := hasOneThroughOfManySeedIntermediates(t, query, &user1, 2)
	user2 := hasOneThroughOfManySeedUser(t, query, 2)
	intermediates2 := hasOneThroughOfManySeedIntermediates(t, query, &user2, 2)

	_ = hasOneThroughOfManyCreatePrice(t, query, intermediates1[1], time.Date(2021, 5, 1, 0, 0, 0, 0, time.UTC))
	user1Price := hasOneThroughOfManyCreatePrice(t, query, intermediates1[0], time.Date(2021, 5, 1, 0, 0, 0, 0, time.UTC))
	_ = hasOneThroughOfManyCreatePrice(t, query, intermediates1[0], time.Date(2021, 4, 1, 0, 0, 0, 0, time.UTC))

	user2Price := hasOneThroughOfManyCreatePrice(t, query, intermediates2[1], time.Date(2021, 5, 1, 0, 0, 0, 0, time.UTC))
	_ = hasOneThroughOfManyCreatePrice(t, query, intermediates2[0], time.Date(2021, 4, 1, 0, 0, 0, 0, time.UTC))

	// Laravel: with('price')->get(); each user's two-aggregate join resolves to max(published_at)
	// with the id tie-break, so user2 gets the 2021-05-01 price on its last intermediate (id 4)
	// rather than the first price in through-row order (id 5).
	users := []hasOneThroughOfManyUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyUser{}).With("Price").Get(&users))
	require.Len(t, users, 2)

	require.NotNil(t, users[0].Price)
	assert.Equal(t, user1Price.ID, users[0].Price.ID)
	require.NotNil(t, users[1].Price)
	assert.Equal(t, user2Price.ID, users[1].Price.ID)
}

func TestHasOneThroughOfMany_WithExists(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 1)

	found := hasOneThroughOfManyAggregateDest{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyUser{}).WithExists("LatestLogin").First(&found))
	assert.False(t, found.LatestLoginExists)

	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyUser{}).WithExists("LatestLogin").First(&found))
	assert.True(t, found.LatestLoginExists)
}

func TestHasOneThroughOfMany_WithExistsWithConstraintsInJoinSubSelect(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 1)

	found := hasOneThroughOfManyAggregateDest{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyUser{}).WithExists("FooState").First(&found))
	assert.False(t, found.FooStateExists)

	_ = hasOneThroughOfManyCreateState(t, query, intermediates[0], hasOneThroughOfManyState{Type: "foo", State: "bar"})

	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyUser{}).WithExists("FooState").First(&found))
	assert.True(t, found.FooStateExists)
}

func TestHasOneThroughOfMany_WithSoftDeletes(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 1)
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[0])

	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "LatestLoginWithSoftDeletes"))
	assert.NotNil(t, user.LatestLoginWithSoftDeletes)
}

func TestHasOneThroughOfMany_WithConstraintNotInAggregate(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)

	_ = hasOneThroughOfManyCreateState(t, query, intermediates[1], hasOneThroughOfManyState{
		Type: "foo", State: "bar", UpdatedAt: time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	newFoo := hasOneThroughOfManyCreateState(t, query, intermediates[0], hasOneThroughOfManyState{
		Type: "foo", State: "active", UpdatedAt: time.Date(2021, 1, 1, 12, 0, 0, 0, time.UTC),
	})
	_ = hasOneThroughOfManyCreateState(t, query, intermediates[0], hasOneThroughOfManyState{
		Type: "bar", State: "active", UpdatedAt: time.Date(2021, 1, 1, 12, 0, 0, 0, time.UTC),
	})

	// Laravel aggregates max(updated_at) then max(id) over the type=foo states: the latest
	// updated_at picks newFoo, and the id tie-break cannot change that.
	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "LastUpdatedFooState"))
	require.NotNil(t, user.LastUpdatedFooState)
	assert.Equal(t, newFoo.ID, user.LastUpdatedFooState.ID)
}

func TestHasOneThroughOfMany_ItGetsCorrectResultUsingAtLeastTwoAggregatesDistinctFromId(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)

	expectedState := hasOneThroughOfManyCreateState(t, query, intermediates[1], hasOneThroughOfManyState{
		State: "state", Type: "type",
		CreatedAt: time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2023, 1, 3, 0, 0, 0, 0, time.UTC),
	})
	_ = hasOneThroughOfManyCreateState(t, query, intermediates[0], hasOneThroughOfManyState{
		State: "state", Type: "type",
		CreatedAt: time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC),
		UpdatedAt: time.Date(2023, 1, 2, 0, 0, 0, 0, time.UTC),
	})

	// ofMany(['updated_at' => 'max', 'created_at' => 'max']) needs the nested two-aggregate join
	// the oracle compiles (with the key appended as MAX); max(updated_at) picks the state on the
	// last intermediate.
	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "LatestUpdatedLatestCreatedState"))
	require.NotNil(t, user.LatestUpdatedLatestCreatedState)
	assert.Equal(t, expectedState.ID, user.LatestUpdatedLatestCreatedState.ID)
}

// --- Phase 2.1 & 2.3 SQLite integration tests --------------------------------

type hasOneThroughOfManySoftUser struct {
	ID          uint                             `gorm:"column:id;primaryKey;autoIncrement"`
	LatestLogin *hasOneThroughOfManySoftLoginRow `gorm:"-"`
}

func (hasOneThroughOfManySoftUser) TableName() string { return "hot_sd_users" }

func (hasOneThroughOfManySoftUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"LatestLogin": contractsorm.HasOneThrough{
			Related:        &hasOneThroughOfManySoftLoginRow{},
			Through:        &hasOneThroughOfManySoftIntermediate{},
			FirstKey:       "user_id",
			SecondKey:      "intermediate_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
			OnQuery:        func(q contractsorm.Query) contractsorm.Query { return q.LatestOfMany() },
		},
	}
}

type hasOneThroughOfManySoftIntermediate struct {
	databaseorm.SoftDeletes

	ID     uint `gorm:"column:id;primaryKey;autoIncrement"`
	UserID uint `gorm:"column:user_id"`
}

func (hasOneThroughOfManySoftIntermediate) TableName() string { return "hot_sd_intermediates" }

type hasOneThroughOfManySoftLoginRow struct {
	databaseorm.SoftDeletes

	ID             uint   `gorm:"column:id;primaryKey;autoIncrement"`
	IntermediateID uint   `gorm:"column:intermediate_id"`
	Label          string `gorm:"column:label"`
}

func (hasOneThroughOfManySoftLoginRow) TableName() string { return "hot_sd_logins" }

// hasOneThroughOfManyCollisionUser declares a HasOneThrough relation whose Relations() key matches
// its through table ("intermediates"), proving oneOfManyAlias appends "_of_many" so SQLite executes
// and hydrates without a duplicate-table or ambiguous-column error.
type hasOneThroughOfManyCollisionUser struct {
	ID            uint                      `gorm:"column:id;primaryKey;autoIncrement"`
	Intermediates *hasOneThroughOfManyLogin `gorm:"-"`
}

func (hasOneThroughOfManyCollisionUser) TableName() string { return "users" }

func (hasOneThroughOfManyCollisionUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Intermediates": contractsorm.HasOneThrough{
			Related:        &hasOneThroughOfManyLogin{},
			Through:        &hasOneThroughOfManyIntermediate{},
			FirstKey:       "user_id",
			SecondKey:      "intermediate_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
			OnQuery:        func(q contractsorm.Query) contractsorm.Query { return q.LatestOfMany() },
		},
	}
}

func TestHasOneThroughOfMany_ThroughReadSelectSQLAndHydration(t *testing.T) {
	t.Run("direct Related Get, First, and explicit Select+Get emit laravel_through_key and hydrate", func(t *testing.T) {
		query := newRelationQuery(t)
		hasOneThroughOfManySchema(t, query)

		user := hasOneThroughOfManySeedUser(t, query, 1)
		intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
		_ = hasOneThroughOfManyCreateLogin(t, query, intermediates[0])
		latestLogin := hasOneThroughOfManyCreateLogin(t, query, intermediates[1])

		_ = hasOneThroughOfManyCreateState(t, query, intermediates[0], hasOneThroughOfManyState{Type: "foo", State: "draft"})
		latestFooState := hasOneThroughOfManyCreateState(t, query, intermediates[1], hasOneThroughOfManyState{Type: "foo", State: "active"})
		_ = hasOneThroughOfManyCreateState(t, query, intermediates[1], hasOneThroughOfManyState{Type: "bar", State: "ignored"})

		// Direct Related().Get
		ctxGet := databasedb.EnableQueryLog(context.Background())
		qGet, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
		require.True(t, ok)

		var logins []hasOneThroughOfManyLogin
		require.NoError(t, qGet.WithContext(ctxGet).Related(&user, "LatestLogin").Get(&logins))
		require.Len(t, logins, 1)
		assert.Equal(t, latestLogin.ID, logins[0].ID)
		assert.Equal(t, intermediates[1].ID, logins[0].IntermediateID)

		getLogs := databasedb.GetQueryLog(ctxGet)
		require.Len(t, getLogs, 1)
		assert.Equal(t, `select "logins".*, "intermediates"."user_id" as "laravel_through_key" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" inner join (select MAX("logins"."id") as "id_aggregate", "intermediates"."user_id" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" where "intermediates"."user_id" = 1 group by "intermediates"."user_id") as "latest_login" on "latest_login"."id_aggregate" = "logins"."id" and "latest_login"."user_id" = "intermediates"."user_id" where "intermediates"."user_id" = 1`, getLogs[0].Query)

		// Direct Related().First
		ctxFirst := databasedb.EnableQueryLog(context.Background())
		qFirst, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
		require.True(t, ok)

		var firstLogin hasOneThroughOfManyLogin
		require.NoError(t, qFirst.WithContext(ctxFirst).Related(&user, "LatestLogin").First(&firstLogin))
		assert.Equal(t, latestLogin.ID, firstLogin.ID)
		assert.Equal(t, intermediates[1].ID, firstLogin.IntermediateID)

		firstLogs := databasedb.GetQueryLog(ctxFirst)
		require.Len(t, firstLogs, 1)
		assert.Equal(t, `select "logins".*, "intermediates"."user_id" as "laravel_through_key" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" inner join (select MAX("logins"."id") as "id_aggregate", "intermediates"."user_id" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" where "intermediates"."user_id" = 1 group by "intermediates"."user_id") as "latest_login" on "latest_login"."id_aggregate" = "logins"."id" and "latest_login"."user_id" = "intermediates"."user_id" where "intermediates"."user_id" = 1 limit 1`, firstLogs[0].Query)

		// Direct Related().Select(...).Get
		ctxSelect := databasedb.EnableQueryLog(context.Background())
		qSelect, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
		require.True(t, ok)

		var states []hasOneThroughOfManyState
		require.NoError(t, qSelect.WithContext(ctxSelect).Related(&user, "FooState").Select("states.id", "states.state").Get(&states))
		require.Len(t, states, 1)
		assert.Equal(t, latestFooState.ID, states[0].ID)
		assert.Equal(t, "active", states[0].State)
		assert.Empty(t, states[0].Type, "unselected column should remain zero")

		selectLogs := databasedb.GetQueryLog(ctxSelect)
		require.Len(t, selectLogs, 1)
		assert.Equal(t, `select "states"."id", "states"."state", "intermediates"."user_id" as "laravel_through_key" from "states" inner join "intermediates" on "intermediates"."id" = "states"."intermediate_id" inner join (select max("states"."id") as "id_aggregate", "intermediates"."user_id" from "states" inner join "intermediates" on "intermediates"."id" = "states"."intermediate_id" where "type" = 'foo' and "intermediates"."user_id" = 1 group by "intermediates"."user_id") as "foo_state" on "foo_state"."id_aggregate" = "states"."id" and "foo_state"."user_id" = "intermediates"."user_id" where "intermediates"."user_id" = 1`, selectLogs[0].Query)
	})

	t.Run("eager With LatestLogin and multi-column OfManyColumns emit laravel_through_key and hydrate", func(t *testing.T) {
		query := newRelationQuery(t)
		hasOneThroughOfManySchema(t, query)

		user1 := hasOneThroughOfManySeedUser(t, query, 1)
		intermediates1 := hasOneThroughOfManySeedIntermediates(t, query, &user1, 2)
		user2 := hasOneThroughOfManySeedUser(t, query, 2)
		intermediates2 := hasOneThroughOfManySeedIntermediates(t, query, &user2, 2)

		_ = hasOneThroughOfManyCreateLogin(t, query, intermediates1[0])
		u1Latest := hasOneThroughOfManyCreateLogin(t, query, intermediates1[1])
		_ = hasOneThroughOfManyCreateLogin(t, query, intermediates2[1])
		u2Latest := hasOneThroughOfManyCreateLogin(t, query, intermediates2[0])

		_ = hasOneThroughOfManyCreateState(t, query, intermediates1[0], hasOneThroughOfManyState{
			Type: "t", State: "older",
			CreatedAt: time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC),
			UpdatedAt: time.Date(2023, 1, 2, 0, 0, 0, 0, time.UTC),
		})
		u1State := hasOneThroughOfManyCreateState(t, query, intermediates1[1], hasOneThroughOfManyState{
			Type: "t", State: "winner-u1",
			CreatedAt: time.Date(2023, 1, 2, 0, 0, 0, 0, time.UTC),
			UpdatedAt: time.Date(2023, 1, 3, 0, 0, 0, 0, time.UTC),
		})
		u2State := hasOneThroughOfManyCreateState(t, query, intermediates2[1], hasOneThroughOfManyState{
			Type: "t", State: "winner-u2",
			CreatedAt: time.Date(2023, 1, 2, 0, 0, 0, 0, time.UTC),
			UpdatedAt: time.Date(2023, 1, 3, 0, 0, 0, 0, time.UTC),
		})
		_ = hasOneThroughOfManyCreateState(t, query, intermediates2[0], hasOneThroughOfManyState{
			Type: "t", State: "older-created",
			CreatedAt: time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC),
			UpdatedAt: time.Date(2023, 1, 3, 0, 0, 0, 0, time.UTC),
		})

		// Eager With("LatestLogin")
		ctxLogin := databasedb.EnableQueryLog(context.Background())
		qLogin, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
		require.True(t, ok)

		var users []hasOneThroughOfManyUser
		require.NoError(t, qLogin.WithContext(ctxLogin).Model(&hasOneThroughOfManyUser{}).With("LatestLogin").Get(&users))
		require.Len(t, users, 2)
		require.NotNil(t, users[0].LatestLogin)
		assert.Equal(t, u1Latest.ID, users[0].LatestLogin.ID)
		require.NotNil(t, users[1].LatestLogin)
		assert.Equal(t, u2Latest.ID, users[1].LatestLogin.ID)

		loginLogs := databasedb.GetQueryLog(ctxLogin)
		require.Len(t, loginLogs, 2)
		assert.Equal(t, `select "logins".*, "intermediates"."user_id" as "laravel_through_key" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" inner join (select MAX("logins"."id") as "id_aggregate", "intermediates"."user_id" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" where "intermediates"."user_id" in (1, 2) group by "intermediates"."user_id") as "latest_login" on "latest_login"."id_aggregate" = "logins"."id" and "latest_login"."user_id" = "intermediates"."user_id"`, loginLogs[1].Query)

		// Eager With("LatestUpdatedLatestCreatedState") — multi-column OfManyColumns
		ctxState := databasedb.EnableQueryLog(context.Background())
		qState, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
		require.True(t, ok)

		var usersWithState []hasOneThroughOfManyUser
		require.NoError(t, qState.WithContext(ctxState).Model(&hasOneThroughOfManyUser{}).With("LatestUpdatedLatestCreatedState").Get(&usersWithState))
		require.Len(t, usersWithState, 2)
		require.NotNil(t, usersWithState[0].LatestUpdatedLatestCreatedState)
		assert.Equal(t, u1State.ID, usersWithState[0].LatestUpdatedLatestCreatedState.ID)
		assert.Equal(t, "winner-u1", usersWithState[0].LatestUpdatedLatestCreatedState.State)
		require.NotNil(t, usersWithState[1].LatestUpdatedLatestCreatedState)
		assert.Equal(t, u2State.ID, usersWithState[1].LatestUpdatedLatestCreatedState.ID)
		assert.Equal(t, "winner-u2", usersWithState[1].LatestUpdatedLatestCreatedState.State)

		stateLogs := databasedb.GetQueryLog(ctxState)
		require.Len(t, stateLogs, 2)
		assert.Equal(t, `select "states".*, "intermediates"."user_id" as "laravel_through_key" from "states" inner join "intermediates" on "intermediates"."id" = "states"."intermediate_id" inner join (select MAX("states"."id") as "id_aggregate", min("states"."created_at") as "created_at_aggregate", min("states"."updated_at") as "updated_at_aggregate", "intermediates"."user_id" from "states" inner join "intermediates" on "intermediates"."id" = "states"."intermediate_id" inner join (select max("states"."created_at") as "created_at_aggregate", min("states"."updated_at") as "updated_at_aggregate", "intermediates"."user_id" from "states" inner join "intermediates" on "intermediates"."id" = "states"."intermediate_id" inner join (select max("states"."updated_at") as "updated_at_aggregate", "intermediates"."user_id" from "states" inner join "intermediates" on "intermediates"."id" = "states"."intermediate_id" where "intermediates"."user_id" in (1, 2) group by "intermediates"."user_id") as "latest_updated_latest_created_state" on "latest_updated_latest_created_state"."updated_at_aggregate" = "states"."updated_at" and "latest_updated_latest_created_state"."user_id" = "intermediates"."user_id" group by "intermediates"."user_id") as "latest_updated_latest_created_state" on "latest_updated_latest_created_state"."created_at_aggregate" = "states"."created_at" and "latest_updated_latest_created_state"."updated_at_aggregate" = "states"."updated_at" and "latest_updated_latest_created_state"."user_id" = "intermediates"."user_id" group by "intermediates"."user_id") as "latest_updated_latest_created_state" on "latest_updated_latest_created_state"."id_aggregate" = "states"."id" and "latest_updated_latest_created_state"."created_at_aggregate" = "states"."created_at" and "latest_updated_latest_created_state"."updated_at_aggregate" = "states"."updated_at" and "latest_updated_latest_created_state"."user_id" = "intermediates"."user_id"`, stateLogs[1].Query)
	})

	t.Run("soft-deletable through and related models filter deleted rows and emit laravel_through_key", func(t *testing.T) {
		query := newRelationQuery(t)
		runRelationSchema(t, query,
			`create table hot_sd_users (id integer primary key autoincrement)`,
			`create table hot_sd_intermediates (id integer primary key autoincrement, user_id integer not null, deleted_at datetime null)`,
			`create table hot_sd_logins (id integer primary key autoincrement, intermediate_id integer not null, label varchar not null, deleted_at datetime null)`,
		)

		_, err := cloneRelationQuery(t, query).Exec(`insert into hot_sd_users (id) values (1)`)
		require.NoError(t, err)
		_, err = cloneRelationQuery(t, query).Exec(`insert into hot_sd_intermediates (id, user_id, deleted_at) values (1, 1, null), (2, 1, '2026-01-01 00:00:00')`)
		require.NoError(t, err)
		_, err = cloneRelationQuery(t, query).Exec(`insert into hot_sd_logins (id, intermediate_id, label, deleted_at) values (1, 1, 'active-keep', null), (2, 1, 'deleted-login', '2026-01-01 00:00:00'), (3, 2, 'deleted-through', null)`)
		require.NoError(t, err)

		// Direct Related().Get
		ctxDirect := databasedb.EnableQueryLog(context.Background())
		qDirect, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
		require.True(t, ok)

		user := hasOneThroughOfManySoftUser{ID: 1}
		var logins []hasOneThroughOfManySoftLoginRow
		require.NoError(t, qDirect.WithContext(ctxDirect).Related(&user, "LatestLogin").Get(&logins))
		require.Len(t, logins, 1)
		assert.Equal(t, uint(1), logins[0].ID)
		assert.Equal(t, "active-keep", logins[0].Label)

		directLogs := databasedb.GetQueryLog(ctxDirect)
		require.Len(t, directLogs, 1)
		assert.Equal(t, `select "hot_sd_logins".*, "hot_sd_intermediates"."user_id" as "laravel_through_key" from "hot_sd_logins" inner join "hot_sd_intermediates" on "hot_sd_intermediates"."id" = "hot_sd_logins"."intermediate_id" inner join (select MAX("hot_sd_logins"."id") as "id_aggregate", "hot_sd_intermediates"."user_id" from "hot_sd_logins" inner join "hot_sd_intermediates" on "hot_sd_intermediates"."id" = "hot_sd_logins"."intermediate_id" where "hot_sd_intermediates"."user_id" = 1 and "hot_sd_logins"."deleted_at" is null and "hot_sd_intermediates"."deleted_at" is null group by "hot_sd_intermediates"."user_id") as "latest_login" on "latest_login"."id_aggregate" = "hot_sd_logins"."id" and "latest_login"."user_id" = "hot_sd_intermediates"."user_id" where "hot_sd_intermediates"."user_id" = 1 and "hot_sd_logins"."deleted_at" is null and "hot_sd_intermediates"."deleted_at" is null`, directLogs[0].Query)

		// Eager With("LatestLogin")
		ctxEager := databasedb.EnableQueryLog(context.Background())
		qEager, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
		require.True(t, ok)

		var users []hasOneThroughOfManySoftUser
		require.NoError(t, qEager.WithContext(ctxEager).Model(&hasOneThroughOfManySoftUser{}).With("LatestLogin").Get(&users))
		require.Len(t, users, 1)
		require.NotNil(t, users[0].LatestLogin)
		assert.Equal(t, uint(1), users[0].LatestLogin.ID)
		assert.Equal(t, "active-keep", users[0].LatestLogin.Label)

		eagerLogs := databasedb.GetQueryLog(ctxEager)
		require.Len(t, eagerLogs, 2)
		assert.Equal(t, `select "hot_sd_logins".*, "hot_sd_intermediates"."user_id" as "laravel_through_key" from "hot_sd_logins" inner join "hot_sd_intermediates" on "hot_sd_intermediates"."id" = "hot_sd_logins"."intermediate_id" inner join (select MAX("hot_sd_logins"."id") as "id_aggregate", "hot_sd_intermediates"."user_id" from "hot_sd_logins" inner join "hot_sd_intermediates" on "hot_sd_intermediates"."id" = "hot_sd_logins"."intermediate_id" where "hot_sd_intermediates"."user_id" in (1) and "hot_sd_logins"."deleted_at" is null and "hot_sd_intermediates"."deleted_at" is null group by "hot_sd_intermediates"."user_id") as "latest_login" on "latest_login"."id_aggregate" = "hot_sd_logins"."id" and "latest_login"."user_id" = "hot_sd_intermediates"."user_id" where "hot_sd_logins"."deleted_at" is null and "hot_sd_intermediates"."deleted_at" is null`, eagerLogs[1].Query)
	})

	t.Run("scalar Pluck, Value, ValueOrFail, and Exists omit laravel_through_key", func(t *testing.T) {
		query := newRelationQuery(t)
		hasOneThroughOfManySchema(t, query)

		user := hasOneThroughOfManySeedUser(t, query, 1)
		intermediates := hasOneThroughOfManySeedIntermediates(t, query, &user, 2)
		_ = hasOneThroughOfManyCreateState(t, query, intermediates[0], hasOneThroughOfManyState{Type: "foo", State: "draft"})
		_ = hasOneThroughOfManyCreateState(t, query, intermediates[1], hasOneThroughOfManyState{Type: "foo", State: "active"})

		const fooStateBase = `select "states".* from "states" inner join "intermediates" on "intermediates"."id" = "states"."intermediate_id" inner join (select max("states"."id") as "id_aggregate", "intermediates"."user_id" from "states" inner join "intermediates" on "intermediates"."id" = "states"."intermediate_id" where "type" = 'foo' and "intermediates"."user_id" = 1 group by "intermediates"."user_id") as "foo_state" on "foo_state"."id_aggregate" = "states"."id" and "foo_state"."user_id" = "intermediates"."user_id" where "intermediates"."user_id" = 1`

		// Pluck
		ctxPluck := databasedb.EnableQueryLog(context.Background())
		qPluck, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
		require.True(t, ok)

		var plucked []string
		require.NoError(t, qPluck.WithContext(ctxPluck).Related(&user, "FooState").Pluck("state", &plucked))
		assert.Equal(t, []string{"active"}, plucked)
		pluckLogs := databasedb.GetQueryLog(ctxPluck)
		require.Len(t, pluckLogs, 1)
		assert.Equal(t, fooStateBase, pluckLogs[0].Query)
		assert.NotContains(t, pluckLogs[0].Query, "laravel_through_key")

		// Value
		ctxValue := databasedb.EnableQueryLog(context.Background())
		qValue, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
		require.True(t, ok)

		var val string
		require.NoError(t, qValue.WithContext(ctxValue).Related(&user, "FooState").Value("state", &val))
		assert.Equal(t, "active", val)
		valueLogs := databasedb.GetQueryLog(ctxValue)
		require.Len(t, valueLogs, 1)
		assert.Equal(t, fooStateBase+` limit 1`, valueLogs[0].Query)
		assert.NotContains(t, valueLogs[0].Query, "laravel_through_key")

		// ValueOrFail
		ctxValueOrFail := databasedb.EnableQueryLog(context.Background())
		qValueOrFail, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
		require.True(t, ok)

		var valOrFail string
		require.NoError(t, qValueOrFail.WithContext(ctxValueOrFail).Related(&user, "FooState").ValueOrFail("state", &valOrFail))
		assert.Equal(t, "active", valOrFail)
		valueOrFailLogs := databasedb.GetQueryLog(ctxValueOrFail)
		require.Len(t, valueOrFailLogs, 1)
		assert.Equal(t, fooStateBase+` limit 1`, valueOrFailLogs[0].Query)
		assert.NotContains(t, valueOrFailLogs[0].Query, "laravel_through_key")

		// Exists
		ctxExists := databasedb.EnableQueryLog(context.Background())
		qExists, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
		require.True(t, ok)

		exists, err := qExists.WithContext(ctxExists).Related(&user, "FooState").Exists()
		require.NoError(t, err)
		assert.True(t, exists)
		existsLogs := databasedb.GetQueryLog(ctxExists)
		require.Len(t, existsLogs, 1)
		assert.Equal(t, `select exists(`+fooStateBase+`) as "exists"`, existsLogs[0].Query)
		assert.NotContains(t, existsLogs[0].Query, "laravel_through_key")
	})
}

func TestHasOneThroughOfMany_ThroughTableCollisionExecutesAndHydrates(t *testing.T) {
	query := newRelationQuery(t)
	hasOneThroughOfManySchema(t, query)

	user1 := hasOneThroughOfManySeedUser(t, query, 1)
	intermediates1 := hasOneThroughOfManySeedIntermediates(t, query, &user1, 2)
	user2 := hasOneThroughOfManySeedUser(t, query, 2)
	intermediates2 := hasOneThroughOfManySeedIntermediates(t, query, &user2, 2)

	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates1[0])
	u1Latest := hasOneThroughOfManyCreateLogin(t, query, intermediates1[1])
	_ = hasOneThroughOfManyCreateLogin(t, query, intermediates2[0])
	u2Latest := hasOneThroughOfManyCreateLogin(t, query, intermediates2[1])

	// Direct Related() read on a relation named "Intermediates" (colliding with the through table)
	ctxDirect := databasedb.EnableQueryLog(context.Background())
	qDirect, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok)

	collisionUser1 := hasOneThroughOfManyCollisionUser{ID: user1.ID}
	var directLogin hasOneThroughOfManyLogin
	require.NoError(t, qDirect.WithContext(ctxDirect).Related(&collisionUser1, "Intermediates").First(&directLogin))
	assert.Equal(t, u1Latest.ID, directLogin.ID)
	assert.Equal(t, intermediates1[1].ID, directLogin.IntermediateID)

	directLogs := databasedb.GetQueryLog(ctxDirect)
	require.Len(t, directLogs, 1)
	assert.Equal(t, `select "logins".*, "intermediates"."user_id" as "laravel_through_key" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" inner join (select MAX("logins"."id") as "id_aggregate", "intermediates"."user_id" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" where "intermediates"."user_id" = 1 group by "intermediates"."user_id") as "intermediates_of_many" on "intermediates_of_many"."id_aggregate" = "logins"."id" and "intermediates_of_many"."user_id" = "intermediates"."user_id" where "intermediates"."user_id" = 1 limit 1`, directLogs[0].Query)

	// Eager With("Intermediates") across both users
	ctxEager := databasedb.EnableQueryLog(context.Background())
	qEager, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok)

	var users []hasOneThroughOfManyCollisionUser
	require.NoError(t, qEager.WithContext(ctxEager).Model(&hasOneThroughOfManyCollisionUser{}).With("Intermediates").Get(&users))
	require.Len(t, users, 2)
	require.NotNil(t, users[0].Intermediates)
	assert.Equal(t, u1Latest.ID, users[0].Intermediates.ID)
	assert.Equal(t, intermediates1[1].ID, users[0].Intermediates.IntermediateID)
	require.NotNil(t, users[1].Intermediates)
	assert.Equal(t, u2Latest.ID, users[1].Intermediates.ID)
	assert.Equal(t, intermediates2[1].ID, users[1].Intermediates.IntermediateID)

	eagerLogs := databasedb.GetQueryLog(ctxEager)
	require.Len(t, eagerLogs, 2)
	assert.Equal(t, `select "logins".*, "intermediates"."user_id" as "laravel_through_key" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" inner join (select MAX("logins"."id") as "id_aggregate", "intermediates"."user_id" from "logins" inner join "intermediates" on "intermediates"."id" = "logins"."intermediate_id" where "intermediates"."user_id" in (1, 2) group by "intermediates"."user_id") as "intermediates_of_many" on "intermediates_of_many"."id_aggregate" = "logins"."id" and "intermediates_of_many"."user_id" = "intermediates"."user_id"`, eagerLogs[1].Query)
}

// --- alias collision edge-case fixtures and SQLite execution tests -----------

type hasOneThroughOfManyMixedCaseIntermediate struct {
	ID     uint `gorm:"column:id;primaryKey;autoIncrement"`
	UserID uint `gorm:"column:user_id"`
}

func (hasOneThroughOfManyMixedCaseIntermediate) TableName() string { return "Intermediates" }

type hasOneThroughOfManyMixedCaseUser struct {
	ID            uint                      `gorm:"column:id;primaryKey;autoIncrement"`
	Intermediates *hasOneThroughOfManyLogin `gorm:"-"`
}

func (hasOneThroughOfManyMixedCaseUser) TableName() string { return "users" }

func (hasOneThroughOfManyMixedCaseUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Intermediates": contractsorm.HasOneThrough{
			Related:        &hasOneThroughOfManyLogin{},
			Through:        &hasOneThroughOfManyMixedCaseIntermediate{},
			FirstKey:       "user_id",
			SecondKey:      "intermediate_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
			OnQuery:        func(q contractsorm.Query) contractsorm.Query { return q.LatestOfMany() },
		},
	}
}

type hasOneThroughOfManyChainedMid struct {
	ID     uint `gorm:"column:id;primaryKey;autoIncrement"`
	UserID uint `gorm:"column:user_id"`
}

func (hasOneThroughOfManyChainedMid) TableName() string { return "items_of_many" }

type hasOneThroughOfManyChainedItem struct {
	ID    uint `gorm:"column:id;primaryKey;autoIncrement"`
	MidID uint `gorm:"column:mid_id"`
}

func (hasOneThroughOfManyChainedItem) TableName() string { return "items" }

type hasOneThroughOfManyChainedUser struct {
	ID    uint                            `gorm:"column:id;primaryKey;autoIncrement"`
	Items *hasOneThroughOfManyChainedItem `gorm:"-"`
}

func (hasOneThroughOfManyChainedUser) TableName() string { return "users" }

func (hasOneThroughOfManyChainedUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Items": contractsorm.HasOneThrough{
			Related:        &hasOneThroughOfManyChainedItem{},
			Through:        &hasOneThroughOfManyChainedMid{},
			FirstKey:       "user_id",
			SecondKey:      "mid_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
			OnQuery:        func(q contractsorm.Query) contractsorm.Query { return q.LatestOfMany() },
		},
	}
}

type hasOneThroughOfManyEmptyNameMid struct {
	ID     uint `gorm:"column:id;primaryKey;autoIncrement"`
	UserID uint `gorm:"column:user_id"`
}

func (hasOneThroughOfManyEmptyNameMid) TableName() string { return "of_many" }

type hasOneThroughOfManyEmptyNameUser struct {
	ID uint `gorm:"column:id;primaryKey;autoIncrement"`
}

func (hasOneThroughOfManyEmptyNameUser) TableName() string { return "users" }

func (hasOneThroughOfManyEmptyNameUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"_": contractsorm.HasOneThrough{
			Related:        &hasOneThroughOfManyLogin{},
			Through:        &hasOneThroughOfManyEmptyNameMid{},
			FirstKey:       "user_id",
			SecondKey:      "intermediate_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
			OnQuery:        func(q contractsorm.Query) contractsorm.Query { return q.LatestOfMany() },
		},
	}
}

type hasOneThroughOfManyParentShadowMid struct {
	ID     uint `gorm:"column:id;primaryKey;autoIncrement"`
	UserID uint `gorm:"column:user_id"`
}

func (hasOneThroughOfManyParentShadowMid) TableName() string { return "mids" }

type hasOneThroughOfManyParentShadowLogin struct {
	ID     uint `gorm:"column:id;primaryKey;autoIncrement"`
	MidID  uint `gorm:"column:mid_id"`
	UserID uint `gorm:"column:user_id"`
}

func (hasOneThroughOfManyParentShadowLogin) TableName() string { return "lgs" }

type hasOneThroughOfManyParentShadowUser struct {
	UserID uint                                  `gorm:"column:user_id;primaryKey"`
	Users  *hasOneThroughOfManyParentShadowLogin `gorm:"-"`
}

func (hasOneThroughOfManyParentShadowUser) TableName() string { return "users" }

func (hasOneThroughOfManyParentShadowUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Users": contractsorm.HasOneThrough{
			Related:        &hasOneThroughOfManyParentShadowLogin{},
			Through:        &hasOneThroughOfManyParentShadowMid{},
			FirstKey:       "user_id",
			SecondKey:      "mid_id",
			LocalKey:       "user_id",
			SecondLocalKey: "id",
			OnQuery:        func(q contractsorm.Query) contractsorm.Query { return q.LatestOfMany() },
		},
	}
}

type hasOneThroughOfManyParentShadowAggDest struct {
	UserID      uint `gorm:"column:user_id"`
	UsersCount  int  `gorm:"column:users_count"`
	UsersExists bool `gorm:"column:users_exists"`
}

type hasOneThroughOfManyParentShadowIDUser struct {
	ID    uint                                  `gorm:"column:id;primaryKey"`
	Users *hasOneThroughOfManyParentShadowLogin `gorm:"-"`
}

func (hasOneThroughOfManyParentShadowIDUser) TableName() string { return "users" }

func (hasOneThroughOfManyParentShadowIDUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Users": contractsorm.HasOneThrough{
			Related:        &hasOneThroughOfManyParentShadowLogin{},
			Through:        &hasOneThroughOfManyParentShadowMid{},
			FirstKey:       "user_id",
			SecondKey:      "mid_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
			OnQuery:        func(q contractsorm.Query) contractsorm.Query { return q.LatestOfMany() },
		},
	}
}

type hasOneOfManyParentShadowUser struct {
	UserID uint                                  `gorm:"column:user_id;primaryKey"`
	Users  *hasOneThroughOfManyParentShadowLogin `gorm:"-"`
}

func (hasOneOfManyParentShadowUser) TableName() string { return "users" }

func (hasOneOfManyParentShadowUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Users": contractsorm.HasOne{
			Related:    &hasOneThroughOfManyParentShadowLogin{},
			ForeignKey: "user_id",
			LocalKey:   "user_id",
			OnQuery:    func(q contractsorm.Query) contractsorm.Query { return q.LatestOfMany() },
		},
	}
}

func TestHasOneThroughOfMany_MixedCaseThroughTableCollisionExecutes(t *testing.T) {
	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement)`,
		`create table "Intermediates" (id integer primary key autoincrement, user_id integer not null)`,
		`create table logins (id integer primary key autoincrement, intermediate_id integer not null)`,
	)

	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyMixedCaseUser{}).Create(map[string]any{"id": 1}))
	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyMixedCaseIntermediate{}).Create(map[string]any{"id": 10, "user_id": 1}))
	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyMixedCaseIntermediate{}).Create(map[string]any{"id": 11, "user_id": 1}))
	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyLogin{}).Create(map[string]any{"id": 100, "intermediate_id": 10}))
	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyLogin{}).Create(map[string]any{"id": 101, "intermediate_id": 11}))

	u := hasOneThroughOfManyMixedCaseUser{ID: 1}
	var direct hasOneThroughOfManyLogin
	require.NoError(t, cloneRelationQuery(t, query).Related(&u, "Intermediates").First(&direct))
	assert.Equal(t, uint(101), direct.ID)
	assert.Equal(t, uint(11), direct.IntermediateID)

	var eager []hasOneThroughOfManyMixedCaseUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyMixedCaseUser{}).With("Intermediates").Get(&eager))
	require.Len(t, eager, 1)
	require.NotNil(t, eager[0].Intermediates)
	assert.Equal(t, uint(101), eager[0].Intermediates.ID)

	var filtered []hasOneThroughOfManyMixedCaseUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyMixedCaseUser{}).WhereHas("Intermediates").Get(&filtered))
	require.Len(t, filtered, 1)
	assert.Equal(t, uint(1), filtered[0].ID)
}

func TestHasOneThroughOfMany_ChainedAndEmptyAliasCollisionsExecute(t *testing.T) {
	t.Run("chained related and through collision disambiguates twice", func(t *testing.T) {
		query := newRelationQuery(t)
		runRelationSchema(t, query,
			`create table users (id integer primary key autoincrement)`,
			`create table items_of_many (id integer primary key autoincrement, user_id integer not null)`,
			`create table items (id integer primary key autoincrement, mid_id integer not null)`,
		)

		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyChainedUser{}).Create(map[string]any{"id": 1}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyChainedMid{}).Create(map[string]any{"id": 10, "user_id": 1}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyChainedItem{}).Create(map[string]any{"id": 200, "mid_id": 10}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyChainedItem{}).Create(map[string]any{"id": 201, "mid_id": 10}))

		u := hasOneThroughOfManyChainedUser{ID: 1}
		var direct hasOneThroughOfManyChainedItem
		require.NoError(t, cloneRelationQuery(t, query).Related(&u, "Items").First(&direct))
		assert.Equal(t, uint(201), direct.ID)

		var eager []hasOneThroughOfManyChainedUser
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyChainedUser{}).With("Items").Get(&eager))
		require.Len(t, eager, 1)
		require.NotNil(t, eager[0].Items)
		assert.Equal(t, uint(201), eager[0].Items.ID)
	})

	t.Run("delimiter-only relation name falling back to of_many disambiguates against through table of_many", func(t *testing.T) {
		query := newRelationQuery(t)
		runRelationSchema(t, query,
			`create table users (id integer primary key autoincrement)`,
			`create table of_many (id integer primary key autoincrement, user_id integer not null)`,
			`create table logins (id integer primary key autoincrement, intermediate_id integer not null)`,
		)

		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyEmptyNameUser{}).Create(map[string]any{"id": 1}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyEmptyNameMid{}).Create(map[string]any{"id": 10, "user_id": 1}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyLogin{}).Create(map[string]any{"id": 300, "intermediate_id": 10}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyLogin{}).Create(map[string]any{"id": 301, "intermediate_id": 10}))

		u := hasOneThroughOfManyEmptyNameUser{ID: 1}
		var direct hasOneThroughOfManyLogin
		require.NoError(t, cloneRelationQuery(t, query).Related(&u, "_").First(&direct))
		assert.Equal(t, uint(301), direct.ID)
	})
}

func TestHasOneThroughOfMany_ParentTableCollisionInExistenceAndAggregates(t *testing.T) {
	t.Run("HasOneThrough WhereHas WithCount WithExists with same-named local key do not shadow outer parent", func(t *testing.T) {
		query := newRelationQuery(t)
		runRelationSchema(t, query,
			`create table users (user_id integer primary key)`,
			`create table mids (id integer primary key autoincrement, user_id integer not null)`,
			`create table lgs (id integer primary key autoincrement, mid_id integer not null, user_id integer not null default 0)`,
		)

		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyParentShadowUser{}).Create(map[string]any{"user_id": 1}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyParentShadowUser{}).Create(map[string]any{"user_id": 2}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyParentShadowMid{}).Create(map[string]any{"id": 10, "user_id": 1}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyParentShadowLogin{}).Create(map[string]any{"id": 100, "mid_id": 10, "user_id": 1}))

		var hasUsers []hasOneThroughOfManyParentShadowUser
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyParentShadowUser{}).WhereHas("Users").OrderBy("user_id").Get(&hasUsers))
		require.Len(t, hasUsers, 1)
		assert.Equal(t, uint(1), hasUsers[0].UserID)

		var doesntHaveUsers []hasOneThroughOfManyParentShadowUser
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyParentShadowUser{}).WhereDoesntHave("Users").OrderBy("user_id").Get(&doesntHaveUsers))
		require.Len(t, doesntHaveUsers, 1)
		assert.Equal(t, uint(2), doesntHaveUsers[0].UserID)

		var agg []hasOneThroughOfManyParentShadowAggDest
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyParentShadowUser{}).WithCount("Users").WithExists("Users").OrderBy("user_id").Get(&agg))
		require.Len(t, agg, 2)
		assert.Equal(t, uint(1), agg[0].UserID)
		assert.Equal(t, 1, agg[0].UsersCount)
		assert.True(t, agg[0].UsersExists)
		assert.Equal(t, uint(2), agg[1].UserID)
		assert.Equal(t, 0, agg[1].UsersCount)
		assert.False(t, agg[1].UsersExists)
	})

	t.Run("HasOneThrough WhereHas with standard id local key executes without column shadowing error", func(t *testing.T) {
		query := newRelationQuery(t)
		runRelationSchema(t, query,
			`create table users (id integer primary key)`,
			`create table mids (id integer primary key autoincrement, user_id integer not null)`,
			`create table lgs (id integer primary key autoincrement, mid_id integer not null, user_id integer not null default 0)`,
		)

		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyParentShadowIDUser{}).Create(map[string]any{"id": 1}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyParentShadowIDUser{}).Create(map[string]any{"id": 2}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyParentShadowMid{}).Create(map[string]any{"id": 10, "user_id": 1}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyParentShadowLogin{}).Create(map[string]any{"id": 100, "mid_id": 10, "user_id": 1}))

		var hasUsers []hasOneThroughOfManyParentShadowIDUser
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyParentShadowIDUser{}).WhereHas("Users").OrderBy("id").Get(&hasUsers))
		require.Len(t, hasUsers, 1)
		assert.Equal(t, uint(1), hasUsers[0].ID)
	})

	t.Run("HasOne WhereHas with relation name matching parent table does not shadow outer parent", func(t *testing.T) {
		query := newRelationQuery(t)
		runRelationSchema(t, query,
			`create table users (user_id integer primary key)`,
			`create table lgs (id integer primary key autoincrement, mid_id integer not null default 0, user_id integer not null)`,
		)

		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneOfManyParentShadowUser{}).Create(map[string]any{"user_id": 1}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneOfManyParentShadowUser{}).Create(map[string]any{"user_id": 2}))
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneThroughOfManyParentShadowLogin{}).Create(map[string]any{"id": 100, "mid_id": 0, "user_id": 1}))

		var hasUsers []hasOneOfManyParentShadowUser
		require.NoError(t, cloneRelationQuery(t, query).Model(&hasOneOfManyParentShadowUser{}).WhereHas("Users").OrderBy("user_id").Get(&hasUsers))
		require.Len(t, hasUsers, 1)
		assert.Equal(t, uint(1), hasUsers[0].UserID)
	})
}
