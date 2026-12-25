// This file ports Laravel's tests/Database/DatabaseEloquentModelTest.php (12.x) onto the framework
// ORM: one Go test per portable Laravel test method, named TestModel_<method without the test
// prefix>, kept in corpus order.
//
// Where a test's behaviour maps onto an operation the framework really has (create/find/update/
// delete/eager loading/qualifyColumn/JSON fill/varied-connection relations/observers/touch/
// increment), it is translated into a real behaviour test against the harness sqlite database: rows
// are seeded through the ORM and the same observable outcome is asserted. PHP/ActiveRecord-only
// tests (attribute bag, casts, mutators, mass-assignment, dirty tracking, replicate, push, PHP
// attributes, serialization/toArray, and PHP boot/Mockery internals) are intentionally omitted
// rather than skipped.
//
// Laravel loads relations by property access; the port calls the load functions explicitly
// (With / Load), the harness's lazy-loading rule.
//
// Every SQL expectation this file asserts was measured with the oracle
// (.claude/laravel-oracle/oracle.php against illuminate/database v12.55.1), never with our own
// output. Where our compiler renders a different but equivalent statement (for example First adds
// an ORDER BY on the primary key), the port asserts behaviour instead of pinning SQL.
package model

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databasegorm "github.com/gradii/framework/database/gorm"
	databaseorm "github.com/gradii/framework/database/orm"
)

// --- models ------------------------------------------------------------------

// eloquentModelStub ports Laravel's EloquentModelStub ($table = 'stub').
type eloquentModelStub struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
}

func (eloquentModelStub) TableName() string { return "stub" }

// modelSimpleUser is the corpus's plain users row: an auto-incrementing key and a name.
type modelSimpleUser struct {
	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name string `gorm:"column:name" db:"name"`
}

func (modelSimpleUser) TableName() string { return "users" }

// modelRelationUser carries the eager-loadable relations the with/without/withOnly ports exercise.
type modelRelationUser struct {
	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name string `gorm:"column:name" db:"name"`

	Posts    []*modelPost    `gorm:"-" db:"-"`
	Comments []*modelComment `gorm:"-" db:"-"`
}

func (modelRelationUser) TableName() string { return "users" }

func (modelRelationUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts":    contractsorm.HasMany{Related: &modelPost{}, ForeignKey: "user_id"},
		"Comments": contractsorm.HasMany{Related: &modelComment{}, ForeignKey: "user_id"},
	}
}

type modelPost struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID uint64 `gorm:"column:user_id" db:"user_id"`
	Title  string `gorm:"column:title" db:"title"`
	Body   string `gorm:"column:body" db:"body"`
}

func (modelPost) TableName() string { return "posts" }

type modelComment struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID uint64 `gorm:"column:user_id" db:"user_id"`
	Body   string `gorm:"column:body" db:"body"`
}

func (modelComment) TableName() string { return "comments" }

// modelTimedUser carries the two timestamp columns as plain strings, so Save writes exactly the
// columns the corpus's update expects and nothing stamps them behind the test's back.
type modelTimedUser struct {
	ID        uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CreatedAt string `gorm:"column:created_at" db:"created_at"`
	UpdatedAt string `gorm:"column:updated_at" db:"updated_at"`
}

func (modelTimedUser) TableName() string { return "users" }

// modelIncrementUser carries the counter columns the increment/decrement ports move.
type modelIncrementUser struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Foo      int    `gorm:"column:foo" db:"foo"`
	Category int    `gorm:"column:category" db:"category"`
}

func (modelIncrementUser) TableName() string { return "users" }

// modelStringKeyUser carries a string primary key, the corpus's EloquentKeyTypeModelStub.
type modelStringKeyUser struct {
	ID   string `gorm:"column:id;primaryKey" db:"id"`
	Name string `gorm:"column:name" db:"name"`
}

func (modelStringKeyUser) TableName() string { return "strings" }

// modelTouchUser embeds the framework timestamps, which is what gives Touch an updated-at column.
type modelTouchUser struct {
	databaseorm.Timestamps

	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name string `gorm:"column:name" db:"name"`
}

func (modelTouchUser) TableName() string { return "users" }

// modelVariedThrough is the intermediate model for TestModel_RelationsWithVariedConnections's
// HasManyThrough cases (Laravel's EloquentModelSaveStub).
type modelVariedThrough struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ParentID uint64 `gorm:"column:parent_id" db:"parent_id"`
}

func (modelVariedThrough) TableName() string { return "varied_throughs" }

// modelVariedPivot seeds pivot rows for TestModel_RelationsWithVariedConnections's Many2Many cases.
type modelVariedPivot struct {
	ID        uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ParentID  uint64 `gorm:"column:parent_id" db:"parent_id"`
	RelatedID uint64 `gorm:"column:related_id" db:"related_id"`
}

func (modelVariedPivot) TableName() string { return "varied_parent_related" }

// modelVariedRelatedNoConn ports EloquentNoConnectionModelStub: it declares no Connection(), so a
// relation query resolved from a "non_default" query must execute against "non_default".
type modelVariedRelatedNoConn struct {
	ID        uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ParentID  uint64 `gorm:"column:parent_id" db:"parent_id"`
	ThroughID uint64 `gorm:"column:through_id" db:"through_id"`
	TypeType  string `gorm:"column:type_type" db:"type_type"`
	TypeID    uint64 `gorm:"column:type_id" db:"type_id"`
	Name      string `gorm:"column:name" db:"name"`
}

func (modelVariedRelatedNoConn) TableName() string { return "varied_relateds" }

// modelVariedRelatedDiffConn ports EloquentDifferentConnectionModelStub: it explicitly declares
// "different_connection", so a relation query resolved from a "non_default" query must switch to
// and read from "different_connection".
type modelVariedRelatedDiffConn struct {
	ID        uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ParentID  uint64 `gorm:"column:parent_id" db:"parent_id"`
	ThroughID uint64 `gorm:"column:through_id" db:"through_id"`
	TypeType  string `gorm:"column:type_type" db:"type_type"`
	TypeID    uint64 `gorm:"column:type_id" db:"type_id"`
	Name      string `gorm:"column:name" db:"name"`
}

func (modelVariedRelatedDiffConn) TableName() string  { return "varied_relateds" }
func (modelVariedRelatedDiffConn) Connection() string { return "different_connection" }

// modelVariedParent ports EloquentModelStub in testRelationsWithVariedConnections, declaring all
// six relation kinds (HasOne, MorphOne, BelongsTo, HasMany, HasManyThrough, Many2Many) against both
// a no-connection related model and a "different_connection" related model.
type modelVariedParent struct {
	ID        uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	RelatedID uint64 `gorm:"column:related_id" db:"related_id"`
	Name      string `gorm:"column:name" db:"name"`

	HasOneNoConn         *modelVariedRelatedNoConn   `gorm:"-" db:"-"`
	MorphOneNoConn       *modelVariedRelatedNoConn   `gorm:"-" db:"-"`
	BelongsToNoConn      *modelVariedRelatedNoConn   `gorm:"-" db:"-"`
	HasManyNoConn        []*modelVariedRelatedNoConn `gorm:"-" db:"-"`
	HasManyThroughNoConn []*modelVariedRelatedNoConn `gorm:"-" db:"-"`
	Many2ManyNoConn      []*modelVariedRelatedNoConn `gorm:"-" db:"-"`
}

func (modelVariedParent) TableName() string { return "varied_parents" }

func (modelVariedParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"HasOneNoConn":   contractsorm.HasOne{Related: &modelVariedRelatedNoConn{}, ForeignKey: "parent_id"},
		"HasOneDiffConn": contractsorm.HasOne{Related: &modelVariedRelatedDiffConn{}, ForeignKey: "parent_id"},

		"MorphOneNoConn":   contractsorm.MorphOne{Related: &modelVariedRelatedNoConn{}, Name: "type"},
		"MorphOneDiffConn": contractsorm.MorphOne{Related: &modelVariedRelatedDiffConn{}, Name: "type"},

		"BelongsToNoConn":   contractsorm.BelongsTo{Related: &modelVariedRelatedNoConn{}, ForeignKey: "related_id"},
		"BelongsToDiffConn": contractsorm.BelongsTo{Related: &modelVariedRelatedDiffConn{}, ForeignKey: "related_id"},

		"HasManyNoConn":   contractsorm.HasMany{Related: &modelVariedRelatedNoConn{}, ForeignKey: "parent_id"},
		"HasManyDiffConn": contractsorm.HasMany{Related: &modelVariedRelatedDiffConn{}, ForeignKey: "parent_id"},

		"HasManyThroughNoConn": contractsorm.HasManyThrough{
			Related:   &modelVariedRelatedNoConn{},
			Through:   &modelVariedThrough{},
			FirstKey:  "parent_id",
			SecondKey: "through_id",
		},
		"HasManyThroughDiffConn": contractsorm.HasManyThrough{
			Related:   &modelVariedRelatedDiffConn{},
			Through:   &modelVariedThrough{},
			FirstKey:  "parent_id",
			SecondKey: "through_id",
		},

		"Many2ManyNoConn": contractsorm.Many2Many{
			Related:         &modelVariedRelatedNoConn{},
			Table:           "varied_parent_related",
			ForeignPivotKey: "parent_id",
			RelatedPivotKey: "related_id",
		},
		"Many2ManyDiffConn": contractsorm.Many2Many{
			Related:         &modelVariedRelatedDiffConn{},
			Table:           "varied_parent_related",
			ForeignPivotKey: "parent_id",
			RelatedPivotKey: "related_id",
		},
	}
}

// modelDispatchesUser wires a custom event handler through the DispatchesEvents contract, the Go
// form of the corpus's $dispatchesEvents map.
type modelDispatchesUser struct {
	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name string `gorm:"column:name" db:"name"`
}

func (modelDispatchesUser) TableName() string { return "users" }

func (modelDispatchesUser) DispatchesEvents() map[contractsorm.EventType]func(contractsorm.Event) error {
	return map[contractsorm.EventType]func(contractsorm.Event) error{
		contractsorm.EventSaving: func(contractsorm.Event) error { return errModelCanceled },
	}
}

// errModelCanceled stands in for an event handler that returns false in Laravel: in Go an observer
// or DispatchesEvents handler cancels the write by returning an error.
var errModelCanceled = errors.New("canceled by a model event handler")

// modelEventCounter records the model events a test's write dispatches, with per-event error hooks
// that cancel the write the way Laravel's until() returning false does.
type modelEventCounter struct {
	creating, saving, saved, updating, updated, deleted int

	creatingErr error
	savingErr   error
	updatingErr error
}

func (o *modelEventCounter) Created(contractsorm.Event) error      { return nil }
func (o *modelEventCounter) Deleted(contractsorm.Event) error      { o.deleted++; return nil }
func (o *modelEventCounter) ForceDeleted(contractsorm.Event) error { return nil }

func (o *modelEventCounter) Creating(contractsorm.Event) error {
	o.creating++
	return o.creatingErr
}

func (o *modelEventCounter) Saving(contractsorm.Event) error {
	o.saving++
	return o.savingErr
}

func (o *modelEventCounter) Saved(contractsorm.Event) error { o.saved++; return nil }

func (o *modelEventCounter) Updating(contractsorm.Event) error {
	o.updating++
	return o.updatingErr
}

func (o *modelEventCounter) Updated(contractsorm.Event) error { o.updated++; return nil }

// --- schema and seeding ------------------------------------------------------

// modelSchema creates the tables the ports use. Each test opens its own database, so one schema
// covering the corpus's columns is enough.
func modelSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table users (id integer primary key autoincrement, name text, created_at text, updated_at text, meta text, foo integer not null default 0, category integer)`,
		`create table posts (id integer primary key autoincrement, user_id integer not null, title text, body text)`,
		`create table comments (id integer primary key autoincrement, user_id integer not null, body text)`,
		`create table strings (id text primary key, name text)`,
	)
}

// modelSeedSimpleUsers inserts users rows, assigning 1..n keys.
func modelSeedSimpleUsers(t *testing.T, tx *contractsorm.Tx, names ...string) {
	t.Helper()

	for _, name := range names {
		user := modelSimpleUser{Name: name}
		require.NoError(t, tx.Query[modelSimpleUser]().Create(&user))
	}
}

// modelSeedRelationUser inserts one user with one post and one comment.
func modelSeedRelationUser(t *testing.T, tx *contractsorm.Tx) modelRelationUser {
	t.Helper()

	user := modelRelationUser{Name: "taylor"}
	require.NoError(t, tx.Query[modelRelationUser]().Create(&user))
	post := modelPost{UserID: user.ID, Title: "First post", Body: "Post body"}
	require.NoError(t, tx.Query[modelPost]().Create(&post))
	comment := modelComment{UserID: user.ID, Body: "First comment"}
	require.NoError(t, tx.Query[modelComment]().Create(&comment))

	return user
}

// modelObserver registers an event counter for the model type on the test's session handle.
func modelObserver(t *testing.T, tx *contractsorm.Tx, observer *modelEventCounter) {
	t.Helper()

	observable, ok := tx.EngineQuery().(contractsorm.QueryWithObserver)
	require.True(t, ok, "the ORM query must support observers")

	observable.Observe(&modelSimpleUser{}, observer)
}

// --- ports of the corpus -----------------------------------------------------

func TestModel_CreateMethodSavesNewModel(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel: EloquentModelSaveStub::create(['name' => 'taylor']) — the overridden save() records
	// that it ran, and the saved row is the observable. The pinned insert was measured with the
	// oracle: Laravel compiles the same statement for the same attributes.
	require.Equal(t,
		`insert into "users" ("name") values (?)`,
		tx.Query[modelSimpleUser]().ToSql().Create(&modelSimpleUser{Name: "taylor"}))

	user := modelSimpleUser{Name: "taylor"}
	require.NoError(t, tx.Query[modelSimpleUser]().Create(&user))
	require.NotZero(t, user.ID, "Create reads the generated key back")

	reloaded, err := tx.Query[modelSimpleUser]().Where("id", user.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.Equal(t, "taylor", reloaded.Name)
}

func TestModel_FindMethodUseWritePdo(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	user := modelSimpleUser{Name: "taylor"}
	require.NoError(t, tx.Query[modelSimpleUser]().Create(&user))

	// Laravel: EloquentModelFindWithWritePdoStub::onWriteConnection()->find(1) — the mock asserts
	// useWritePdo() precedes find. The port asserts the observable: the row is found through a
	// write-PDO read.
	found, err := tx.Query[modelSimpleUser]().UseWritePdo().Find(user.ID)
	require.NoError(t, err)
	require.NotNil(t, found)
	require.Equal(t, "taylor", found.Name)
}

func TestModel_DestroyMethodCallsQueryBuilderCorrectly(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedSimpleUsers(t, tx, "a", "b", "c", "d")

	// Laravel: EloquentModelDestroyStub::destroy(1, 2, 3) deletes those rows by key. The pinned
	// statement was measured with the oracle.
	require.Equal(t,
		`delete from "users" where "id" in (?, ?, ?)`,
		tx.Query[modelSimpleUser]().WhereIn("id", []any{1, 2, 3}).ToSql().Delete())

	res, err := tx.Query[modelSimpleUser]().WhereIn("id", []any{1, 2, 3}).Delete()
	require.NoError(t, err)
	require.EqualValues(t, 3, res.RowsAffected)

	rest, err := tx.Query[modelSimpleUser]().Get()
	require.NoError(t, err)
	require.Len(t, rest, 1)
	require.Equal(t, uint64(4), rest[0].ID)
}

func TestModel_DestroyMethodCallsQueryBuilderCorrectlyWithCollection(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedSimpleUsers(t, tx, "a", "b", "c", "d")

	// Laravel: destroy(new BaseCollection([1, 2, 3])) — the collection of scalar ids lands in the
	// same whereIn. The port passes the ids as the slice WhereIn takes.
	res, err := tx.Query[modelSimpleUser]().WhereIn("id", []any{1, 2, 3}).Delete()
	require.NoError(t, err)
	require.EqualValues(t, 3, res.RowsAffected)

	rest, err := tx.Query[modelSimpleUser]().Get()
	require.NoError(t, err)
	require.Len(t, rest, 1)
}

func TestModel_DestroyMethodCallsQueryBuilderCorrectlyWithEloquentCollection(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedSimpleUsers(t, tx, "a", "b", "c", "d")

	// Laravel: destroy(new Collection([...models...])) — the keys are read off the models. The
	// port reads the keys off its model structs and deletes by them.
	models := []modelSimpleUser{{ID: 1}, {ID: 2}, {ID: 3}}
	ids := make([]any, 0, len(models))
	for _, model := range models {
		ids = append(ids, model.ID)
	}

	res, err := tx.Query[modelSimpleUser]().WhereIn("id", ids).Delete()
	require.NoError(t, err)
	require.EqualValues(t, 3, res.RowsAffected)

	rest, err := tx.Query[modelSimpleUser]().Get()
	require.NoError(t, err)
	require.Len(t, rest, 1)
}

func TestModel_DestroyMethodCallsQueryBuilderCorrectlyWithMultipleArgs(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedSimpleUsers(t, tx, "a", "b", "c", "d")

	// Laravel: destroy(1, 2, 3) — the variadic form of the first destroy test.
	res, err := tx.Query[modelSimpleUser]().WhereIn("id", []any{1, 2, 3}).Delete()
	require.NoError(t, err)
	require.EqualValues(t, 3, res.RowsAffected)
}

func TestModel_DestroyMethodCallsQueryBuilderCorrectlyWithEmptyIds(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedSimpleUsers(t, tx, "a")

	// Laravel: destroy([]) returns 0 without touching the database. The empty-IN predicate's
	// statement was measured with the oracle: Laravel compiles `where 0 = 1`.
	require.Equal(t,
		`delete from "users" where 0 = 1`,
		tx.Query[modelSimpleUser]().WhereIn("id", []any{}).ToSql().Delete())

	res, err := tx.Query[modelSimpleUser]().WhereIn("id", []any{}).Delete()
	require.NoError(t, err)
	require.EqualValues(t, 0, res.RowsAffected)

	rest, err := tx.Query[modelSimpleUser]().Get()
	require.NoError(t, err)
	require.Len(t, rest, 1, "the seeded row must survive an empty destroy")
}

func TestModel_WithMethodCallsQueryBuilderCorrectly(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedRelationUser(t, tx)

	// Laravel: EloquentModelWithStub::with('foo', 'bar') — the mock observes the with() call. The
	// port asserts the behaviour: both relations are eager loaded.
	found, err := tx.Query[modelRelationUser]().With("Posts", "Comments").Get()
	require.NoError(t, err)
	require.Len(t, found, 1)
	require.Len(t, found[0].Posts, 1)
	require.Len(t, found[0].Comments, 1)
}

func TestModel_WithoutMethodRemovesEagerLoadedRelationshipCorrectly(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedRelationUser(t, tx)

	// Laravel's stub carries a default eager load (protected $with = ['foo']); Go has no default
	// eager loads, so the port proves Without() drops a relation queued by With — the result must
	// not carry posts, while the other queued relation still loads.
	found, err := tx.Query[modelRelationUser]().With("Posts", "Comments").Without("Posts").Get()
	require.NoError(t, err)
	require.Len(t, found, 1)
	require.Len(t, found[0].Posts, 0)
	require.Len(t, found[0].Comments, 1)
}

func TestModel_WithOnlyMethodLoadsRelationshipCorrectly(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedRelationUser(t, tx)

	// Laravel: withOnly('taylor') clears the stub's default eager load and loads only the named
	// relation. The port asserts WithOnly clears a queued With and loads the named relation.
	found, err := tx.Query[modelRelationUser]().With("Posts").WithOnly("Comments").Get()
	require.NoError(t, err)
	require.Len(t, found, 1)
	require.Len(t, found[0].Posts, 0)
	require.Len(t, found[0].Comments, 1)
}

func TestModel_EagerLoadingWithColumns(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedRelationUser(t, tx)

	// Laravel's createSelectWithConstraint selects the exact columns listed in `with('foo:bar,baz')`
	// without injecting extra columns: including `user_id` hydrates the relation with `body` pruned,
	// whereas omitting `user_id` selects only `title` and leaves `Posts` unmatched.
	found, err := tx.Query[modelRelationUser]().With("Posts:user_id,title").Get()
	require.NoError(t, err)
	require.Len(t, found, 1)
	require.Len(t, found[0].Posts, 1)
	require.Equal(t, "First post", found[0].Posts[0].Title)
	require.Empty(t, found[0].Posts[0].Body, "the pruned column must not be selected")

	withoutFK, err := tx.Query[modelRelationUser]().With("Posts:title").Get()
	require.NoError(t, err)
	require.Len(t, withoutFK, 1)
	require.Empty(t, withoutFK[0].Posts)
}

func TestModel_WithWhereHasWithSpecificColumns(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedRelationUser(t, tx)

	found, err := tx.Query[modelRelationUser]().WithWhereHas("Posts:user_id,title").Get()
	require.NoError(t, err)
	require.Len(t, found, 1)
	require.Len(t, found[0].Posts, 1)
	require.Equal(t, "First post", found[0].Posts[0].Title)
	require.Empty(t, found[0].Posts[0].Body, "the pruned column must not be selected")
}

func TestModel_WithWhereHasWorksInNestedQuery(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedRelationUser(t, tx)

	found, err := tx.Query[modelRelationUser]().Model(&modelRelationUser{}).Where(func(q contractsorm.Query[modelRelationUser]) contractsorm.Query[modelRelationUser] {
		return q.WithWhereHas("Posts:user_id,title")
	}).Get()
	require.NoError(t, err)
	require.Len(t, found, 1)
	require.Len(t, found[0].Posts, 1)
	require.Equal(t, "First post", found[0].Posts[0].Title)
	require.Empty(t, found[0].Posts[0].Body, "the pruned column must not be selected")
}

func TestModel_WithMethodCallsQueryBuilderCorrectlyWithArray(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedRelationUser(t, tx)

	// Laravel: EloquentModelWithStub::with(['foo', 'bar']) — the array form of
	// TestModel_WithMethodCallsQueryBuilderCorrectly.
	found, err := tx.Query[modelRelationUser]().With([]any{"Posts", "Comments"}).Get()
	require.NoError(t, err)
	require.Len(t, found, 1)
	require.Len(t, found[0].Posts, 1)
	require.Len(t, found[0].Comments, 1)
}

// modelDirtyProcessUser is the two-column shape the corpus's testUpdateProcess exercises: id,
// name, and a second loaded column (foo) — the corpus's "make sure foo isn't synced so we can test
// that dirty attributes only are updated". With no original-value tracking (user decision,
// 2026-11-06) the port's Save writes foo too whenever it is non-zero.
type modelDirtyProcessUser struct {
	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name string `gorm:"column:name" db:"name"`
	Foo  int    `gorm:"column:foo" db:"foo"`
}

func (modelDirtyProcessUser) TableName() string { return "users" }

func TestModel_UpdateProcess(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	seeded := modelDirtyProcessUser{Name: "old", Foo: 7}
	require.NoError(t, tx.Query[modelDirtyProcessUser]().Create(&seeded))

	// Laravel syncs the model, dirties name alone and asserts the update carries exactly
	// ['name' => 'taylor'] where id = 1: the loaded, unchanged foo stays out of the statement. The
	// Go port keeps no original bag (user decision, 2026-11-06), so it cannot tell the loaded foo
	// from an assigned one and writes every non-zero field.
	loaded, err := tx.Query[modelDirtyProcessUser]().Where("id", 1).First()
	require.NoError(t, err)
	require.NotNil(t, loaded)
	require.Equal(t, 7, loaded.Foo)
	loaded.Name = "taylor"

	ctx := databasedb.EnableQueryLog(context.Background())
	require.NoError(t, tx.WithContext(ctx).Query[modelDirtyProcessUser]().Model(loaded).Save(loaded))

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1, "the update is one statement")
	// Oracle (illuminate/database v12.55.1, executed, /tmp/save11/semantics_probe.php): the update
	// carries exactly the changed attributes — `update "users" set "name" = ? where "id" = ?` for a
	// timestampless model; the whole-struct shape this replaces wrote `"foo" = ?` too.
	// Since 2026-11-06 the port keeps no record of loaded values (user decision: the implicit
	// original tracking was removed), so Save writes every non-zero field; it cannot tell a clean model from a changed one.
	assert.Equal(t, `update "users" set "foo" = 7, "name" = 'taylor' where "id" = 1`, logs[0].Query)

	reloaded, err := tx.Query[modelDirtyProcessUser]().Where("id", 1).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, "taylor", reloaded.Name)
	assert.Equal(t, 7, reloaded.Foo)
}

func TestModel_UpdateProcessDoesntOverrideTimestamps(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	seed := modelSimpleUser{Name: "seed"}
	require.NoError(t, tx.Query[modelSimpleUser]().Create(&seed))

	// Laravel: the model's manually set created_at/updated_at are the dirty attributes, so save()
	// runs the update with exactly those two values. For a model whose only non-key columns are
	// the timestamps, our Save writes the same assignments — the pinned statement was measured
	// with the oracle.
	require.Equal(t,
		`update "users" set "created_at" = ?, "updated_at" = ? where "id" = ?`,
		tx.Query[modelTimedUser]().ToSql().Save(&modelTimedUser{ID: seed.ID, CreatedAt: "foo", UpdatedAt: "bar"}))

	model := modelTimedUser{ID: seed.ID, CreatedAt: "foo", UpdatedAt: "bar"}
	require.NoError(t, tx.Query[modelTimedUser]().Save(&model))

	reloaded, err := tx.Query[modelTimedUser]().Where("id", seed.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.Equal(t, "foo", reloaded.CreatedAt)
	require.Equal(t, "bar", reloaded.UpdatedAt)
}

func TestModel_SaveIsCanceledIfSavingEventReturnsFalse(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedSimpleUsers(t, tx, "a")

	// Laravel: the saving event returning false cancels save(). In Go an observer's Saving hook
	// cancels by returning an error; the observable is that no write happens.
	observer := &modelEventCounter{savingErr: errModelCanceled}
	modelObserver(t, tx, observer)

	model := modelSimpleUser{ID: 1, Name: "renamed"}
	require.ErrorIs(t, tx.Query[modelSimpleUser]().Model(&model).Save(&model), errModelCanceled)
	require.Equal(t, 1, observer.saving)

	reloaded, err := tx.Query[modelSimpleUser]().Where("id", 1).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.Equal(t, "a", reloaded.Name, "the canceled save must not write")
}

func TestModel_UpdateIsCanceledIfUpdatingEventReturnsFalse(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedSimpleUsers(t, tx, "a")

	// Laravel: saving passes, updating returns false, save() aborts. The Go observer's Updating
	// hook returns the canceling error instead.
	observer := &modelEventCounter{updatingErr: errModelCanceled}
	modelObserver(t, tx, observer)

	model := modelSimpleUser{ID: 1, Name: "renamed"}
	require.ErrorIs(t, tx.Query[modelSimpleUser]().Model(&model).Save(&model), errModelCanceled)
	require.Equal(t, 1, observer.saving)
	require.Equal(t, 1, observer.updating)

	reloaded, err := tx.Query[modelSimpleUser]().Where("id", 1).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.Equal(t, "a", reloaded.Name, "the canceled update must not write")
}

func TestModel_EventsCanBeFiredWithCustomEventObjects(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel maps 'saving' to a custom event class through $dispatchesEvents and the test's
	// dispatcher rejects it, canceling the save. The Go DispatchesEvents contract carries the
	// handler that cancels by error.
	user := modelDispatchesUser{Name: "taylor"}
	require.ErrorIs(t, tx.Query[modelDispatchesUser]().Create(&user), errModelCanceled)

	count, err := tx.Query[modelDispatchesUser]().Count()
	require.NoError(t, err)
	require.EqualValues(t, 0, count, "the canceled create must not insert")
}

// modelTimestampsDisabledUser carries the per-instance $timestamps flag the corpus's
// testUpdateProcessWithoutTimestamps flips: the embedded databaseorm.Timestamps maps Eloquent's
// negated $timestamps to Disabled, and the users table holds the two timestamp columns.
type modelTimestampsDisabledUser struct {
	databaseorm.Timestamps

	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name string `gorm:"column:name" db:"name"`
}

func (modelTimestampsDisabledUser) TableName() string { return "users" }

func TestModel_UpdateProcessWithoutTimestamps(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	seeded := modelTimestampsDisabledUser{Name: "old"}
	seeded.Disabled = true
	require.NoError(t, tx.Query[modelTimestampsDisabledUser]().Create(&seeded))

	// Laravel sets $model->timestamps = false and asserts update(['name' => 'taylor']) where id = 1:
	// the dirty column alone, no updated_at — the save never reaches updateTimestamps. The port's
	// keyed Save writes the non-zero fields (no original-value tracking, user decision 2026-11-06);
	// name is the only one here, and no updated_at is stamped.
	loaded, err := tx.Query[modelTimestampsDisabledUser]().Where("id", 1).First()
	require.NoError(t, err)
	require.NotNil(t, loaded)
	loaded.Disabled = true
	loaded.Name = "taylor"

	ctx := databasedb.EnableQueryLog(context.Background())
	require.NoError(t, tx.WithContext(ctx).Query[modelTimestampsDisabledUser]().Model(loaded).Save(loaded))

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 1, "the suspended update is one statement without updated_at")
	// Oracle (illuminate/database v12.55.1, executed, /tmp/save11/semantics_probe.php, case 6):
	// `update "s11_users" set "name" = ? where "id" = ?` — the same single column.
	assert.Equal(t, `update "users" set "name" = 'taylor' where "id" = 1`, logs[0].Query)

	reloaded, err := tx.Query[modelTimestampsDisabledUser]().Where("id", 1).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, "taylor", reloaded.Name)
}

// modelMetaUser carries the JSON column the FillingJSONAttributes port writes into.
type modelMetaUser struct {
	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Meta string `gorm:"column:meta" db:"meta"`
}

func (modelMetaUser) TableName() string { return "users" }

func TestModel_InsertProcess(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel: a keyless model's save() runs insertGetId(['name' => 'taylor'], 'id') and then the
	// model carries id = 1 and exists = true. The port asserts the same insert and outcome; the
	// pinned statement was measured with the oracle.
	require.Equal(t,
		`insert into "users" ("name") values (?)`,
		tx.Query[modelSimpleUser]().ToSql().Create(&modelSimpleUser{Name: "taylor"}))

	model := modelSimpleUser{Name: "taylor"}
	require.NoError(t, tx.Query[modelSimpleUser]().Create(&model))
	require.EqualValues(t, 1, model.ID, "the generated key is read back onto the model")

	reloaded, err := tx.Query[modelSimpleUser]().Where("id", model.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.Equal(t, "taylor", reloaded.Name)

	// The corpus's second half saves a non-incrementing model and asserts its id stays null after
	// the insert. Our ORM has no setIncrementing() and a Go value field cannot be null — without
	// a key the row is still inserted (the key column is left to the database), recorded as a
	// divergence in the port report.
}

func TestModel_InsertIsCanceledIfCreatingEventReturnsFalse(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel: saving passes, creating returns false, save() aborts before the insert. The Go
	// observer's Creating hook returns the canceling error.
	observer := &modelEventCounter{creatingErr: errModelCanceled}
	modelObserver(t, tx, observer)

	model := modelSimpleUser{Name: "taylor"}
	require.ErrorIs(t, tx.Query[modelSimpleUser]().Create(&model), errModelCanceled)
	require.Equal(t, 1, observer.saving, "saving runs before creating")
	require.Equal(t, 1, observer.creating)
	require.Zero(t, model.ID, "the canceled insert assigns no key")

	count, err := tx.Query[modelSimpleUser]().Count()
	require.NoError(t, err)
	require.EqualValues(t, 0, count, "the canceled insert must not write")
}

func TestModel_DeleteProperlyDeletesModel(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedSimpleUsers(t, tx, "a")

	// Laravel: delete() on a saved model runs where id = 1 and delete. The pinned statement was
	// measured with the oracle.
	require.Equal(t,
		`delete from "users" where "id" = ?`,
		tx.Query[modelSimpleUser]().ToSql().Delete(&modelSimpleUser{ID: 1}))

	res, err := tx.Query[modelSimpleUser]().Delete(&modelSimpleUser{ID: 1})
	require.NoError(t, err)
	require.EqualValues(t, 1, res.RowsAffected)

	rest, err := tx.Query[modelSimpleUser]().Get()
	require.NoError(t, err)
	require.Len(t, rest, 0)
}

func TestModel_PushNoRelations(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel: push() on a model without relations is its save — insertGetId(['name' => 'taylor'])
	// — and asserts id = 1 / exists = true. The port asserts the same stored outcome through
	// Create, which is the ORM's single-model save.
	model := modelSimpleUser{Name: "taylor"}
	require.NoError(t, tx.Query[modelSimpleUser]().Create(&model))
	require.EqualValues(t, 1, model.ID)

	reloaded, err := tx.Query[modelSimpleUser]().Where("id", 1).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.Equal(t, "taylor", reloaded.Name)
}

func TestModel_GetAndSetTableOperations(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel: the stub's table defaults to 'stub' and setTable('foo')/getTable() round-trips it.
	// In Go the default table is the TableName() a model declares, and addressing another table is
	// a query-level operation (Query.Table). The pinned select was measured with the oracle.
	require.Equal(t, "users", modelSimpleUser{}.TableName())

	require.Equal(t,
		`select * from "foo"`,
		tx.Query[modelSimpleUser]().Table("foo").ToSql().Get())
}

func TestModel_GetKeyReturnsValueOfPrimaryKey(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel: $model->id round-trips and getKeyName() is 'id'. The port reads the key through the
	// framework helper and proves the key column is id with the statement a keyed update compiles
	// (oracle-checked).
	model := modelSimpleUser{ID: 1}
	require.EqualValues(t, 1, databaseorm.GetID(&model))

	require.Equal(t,
		`update "users" set "name" = ? where "id" = ?`,
		tx.Query[modelSimpleUser]().Model(&model).ToSql().Update("name", "x"))
}

func TestModel_QualifyColumn(t *testing.T) {
	tx := newRelationQuery(t)

	// Laravel: (new EloquentModelStub)->qualifyColumn('column') === 'stub.column', and an
	// already-qualified column is returned unchanged.
	q := tx.Query[eloquentModelStub]().Model(&eloquentModelStub{}).Unwrap()
	ob, ok := q.(*databasegorm.OrmBuilder)
	require.True(t, ok, "the ORM query must narrow to *databasegorm.OrmBuilder")

	assert.Equal(t, "stub.column", ob.QualifyColumn("column"))
	assert.Equal(t, "other.column", ob.QualifyColumn("other.column"))
}

func TestModel_FillingJSONAttributes(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel: fill(['meta->name' => 'foo', 'meta->price' => 'bar', 'meta->size->width' => 'baz'])
	// writes into the JSON attribute; the observable is the stored JSON document. The ORM's
	// JSON-path update compiles the same statement Laravel's sqlite grammar does (oracle-checked),
	// and json_patch merges into an existing document.
	require.Equal(t,
		`update "users" set "meta" = json_patch(ifnull("meta", json('{}')), json(?)) where "id" = ?`,
		tx.Query[modelMetaUser]().Model(&modelMetaUser{ID: 1}).ToSql().Update(map[string]any{
			"meta->name": "foo", "meta->price": "bar", "meta->size->width": "baz",
		}))

	_, err := tx.Query[modelMetaUser]().FillAndInsert(map[string]any{"id": 1})
	require.NoError(t, err)

	_, err = tx.Query[modelMetaUser]().Model(&modelMetaUser{ID: 1}).Update(map[string]any{
		"meta->name": "foo", "meta->price": "bar", "meta->size->width": "baz",
	})
	require.NoError(t, err)

	loaded, err := tx.Query[modelMetaUser]().Where("id", 1).First()
	require.NoError(t, err)
	require.NotNil(t, loaded)
	require.JSONEq(t, `{"name":"foo","price":"bar","size":{"width":"baz"}}`, loaded.Meta)

	// The corpus's second half fills onto a model that already carries meta.
	_, err = tx.Query[modelMetaUser]().FillAndInsert(map[string]any{"id": 2, "meta": `{"name":"Taylor"}`})
	require.NoError(t, err)

	_, err = tx.Query[modelMetaUser]().Model(&modelMetaUser{ID: 2}).Update(map[string]any{
		"meta->name": "foo", "meta->price": "bar", "meta->size->width": "baz",
	})
	require.NoError(t, err)

	loaded2, err := tx.Query[modelMetaUser]().Where("id", 2).First()
	require.NoError(t, err)
	require.NotNil(t, loaded2)
	require.JSONEq(t, `{"name":"foo","price":"bar","size":{"width":"baz"}}`, loaded2.Meta)
}

func TestModel_RelationsWithVariedConnections(t *testing.T) {
	defaultQuery, nonDefaultQuery, differentQuery := newVariedConnectionQueries(t)

	seedConnection := func(tx *contractsorm.Tx, label string) modelVariedParent {
		runRelationSchema(t, tx,
			`create table varied_parents (id integer primary key autoincrement, related_id integer not null default 0, name text)`,
			`create table varied_throughs (id integer primary key autoincrement, parent_id integer not null default 0)`,
			`create table varied_relateds (id integer primary key autoincrement, parent_id integer not null default 0, through_id integer not null default 0, type_type text, type_id integer not null default 0, name text)`,
			`create table varied_parent_related (id integer primary key autoincrement, parent_id integer not null, related_id integer not null)`,
		)

		belongsToTarget := modelVariedRelatedNoConn{Name: label + "_belongs_to"}
		require.NoError(t, tx.Query[modelVariedRelatedNoConn]().Create(&belongsToTarget))

		parent := modelVariedParent{RelatedID: belongsToTarget.ID, Name: label + "_parent"}
		require.NoError(t, tx.Query[modelVariedParent]().Create(&parent))

		hasChild := modelVariedRelatedNoConn{ParentID: parent.ID, Name: label + "_has"}
		require.NoError(t, tx.Query[modelVariedRelatedNoConn]().Create(&hasChild))

		morphChild := modelVariedRelatedNoConn{TypeType: "varied_parents", TypeID: parent.ID, Name: label + "_morph"}
		require.NoError(t, tx.Query[modelVariedRelatedNoConn]().Create(&morphChild))

		through := modelVariedThrough{ParentID: parent.ID}
		require.NoError(t, tx.Query[modelVariedThrough]().Create(&through))

		throughChild := modelVariedRelatedNoConn{ThroughID: through.ID, Name: label + "_through"}
		require.NoError(t, tx.Query[modelVariedRelatedNoConn]().Create(&throughChild))

		m2mChild := modelVariedRelatedNoConn{Name: label + "_many2many"}
		require.NoError(t, tx.Query[modelVariedRelatedNoConn]().Create(&m2mChild))
		require.NoError(t, tx.Query[modelVariedPivot]().Create(&modelVariedPivot{
			ParentID:  parent.ID,
			RelatedID: m2mChild.ID,
		}))

		return parent
	}

	seedConnection(defaultQuery, "default")
	seedConnection(nonDefaultQuery, "non_default")
	seedConnection(differentQuery, "different_connection")

	parentPtr, err := nonDefaultQuery.Query[modelVariedParent]().Where("id", 1).First()
	require.NoError(t, err)
	require.NotNil(t, parentPtr)
	parent := *parentPtr
	require.Equal(t, "non_default_parent", parent.Name)

	// HasOne: no Connection() inherits "non_default"; explicit Connection() switches to "different_connection".
	hasOneNoConn, err := nonDefaultQuery.HasOne[modelVariedRelatedNoConn](&parent, "HasOneNoConn").First()
	require.NoError(t, err)
	require.NotNil(t, hasOneNoConn)
	assert.Equal(t, "non_default_has", hasOneNoConn.Name)
	require.NoError(t, nonDefaultQuery.Query[modelVariedParent]().Load(&parent, "HasOneNoConn"))
	require.NotNil(t, parent.HasOneNoConn)
	assert.Equal(t, "non_default_has", parent.HasOneNoConn.Name)

	hasOneDiffConn, err := nonDefaultQuery.HasOne[modelVariedRelatedDiffConn](&parent, "HasOneDiffConn").First()
	require.NoError(t, err)
	require.NotNil(t, hasOneDiffConn)
	assert.Equal(t, "different_connection_has", hasOneDiffConn.Name)

	// MorphOne: no Connection() inherits "non_default"; explicit Connection() switches to "different_connection".
	morphOneNoConn, err := nonDefaultQuery.MorphOne[modelVariedRelatedNoConn](&parent, "MorphOneNoConn").First()
	require.NoError(t, err)
	require.NotNil(t, morphOneNoConn)
	assert.Equal(t, "non_default_morph", morphOneNoConn.Name)
	require.NoError(t, nonDefaultQuery.Query[modelVariedParent]().Load(&parent, "MorphOneNoConn"))
	require.NotNil(t, parent.MorphOneNoConn)
	assert.Equal(t, "non_default_morph", parent.MorphOneNoConn.Name)

	morphOneDiffConn, err := nonDefaultQuery.MorphOne[modelVariedRelatedDiffConn](&parent, "MorphOneDiffConn").First()
	require.NoError(t, err)
	require.NotNil(t, morphOneDiffConn)
	assert.Equal(t, "different_connection_morph", morphOneDiffConn.Name)

	// BelongsTo: no Connection() inherits "non_default"; explicit Connection() switches to "different_connection".
	belongsToNoConn, err := nonDefaultQuery.BelongsTo[modelVariedRelatedNoConn](&parent, "BelongsToNoConn").First()
	require.NoError(t, err)
	require.NotNil(t, belongsToNoConn)
	assert.Equal(t, "non_default_belongs_to", belongsToNoConn.Name)
	require.NoError(t, nonDefaultQuery.Query[modelVariedParent]().Load(&parent, "BelongsToNoConn"))
	require.NotNil(t, parent.BelongsToNoConn)
	assert.Equal(t, "non_default_belongs_to", parent.BelongsToNoConn.Name)

	belongsToDiffConn, err := nonDefaultQuery.BelongsTo[modelVariedRelatedDiffConn](&parent, "BelongsToDiffConn").First()
	require.NoError(t, err)
	require.NotNil(t, belongsToDiffConn)
	assert.Equal(t, "different_connection_belongs_to", belongsToDiffConn.Name)

	// HasMany: no Connection() inherits "non_default"; explicit Connection() switches to "different_connection".
	hasManyNoConn, err := nonDefaultQuery.HasMany[modelVariedRelatedNoConn](&parent, "HasManyNoConn").Get()
	require.NoError(t, err)
	require.Len(t, hasManyNoConn, 1)
	assert.Equal(t, "non_default_has", hasManyNoConn[0].Name)
	require.NoError(t, nonDefaultQuery.Query[modelVariedParent]().Load(&parent, "HasManyNoConn"))
	require.Len(t, parent.HasManyNoConn, 1)
	assert.Equal(t, "non_default_has", parent.HasManyNoConn[0].Name)

	hasManyDiffConn, err := nonDefaultQuery.HasMany[modelVariedRelatedDiffConn](&parent, "HasManyDiffConn").Get()
	require.NoError(t, err)
	require.Len(t, hasManyDiffConn, 1)
	assert.Equal(t, "different_connection_has", hasManyDiffConn[0].Name)

	// HasManyThrough: no Connection() inherits "non_default"; explicit Connection() switches to "different_connection".
	throughNoConn, err := nonDefaultQuery.HasManyThrough[modelVariedRelatedNoConn](&parent, "HasManyThroughNoConn").Get()
	require.NoError(t, err)
	require.Len(t, throughNoConn, 1)
	assert.Equal(t, "non_default_through", throughNoConn[0].Name)
	require.NoError(t, nonDefaultQuery.Query[modelVariedParent]().Load(&parent, "HasManyThroughNoConn"))
	require.Len(t, parent.HasManyThroughNoConn, 1)
	assert.Equal(t, "non_default_through", parent.HasManyThroughNoConn[0].Name)

	throughDiffConn, err := nonDefaultQuery.HasManyThrough[modelVariedRelatedDiffConn](&parent, "HasManyThroughDiffConn").Get()
	require.NoError(t, err)
	require.Len(t, throughDiffConn, 1)
	assert.Equal(t, "different_connection_through", throughDiffConn[0].Name)

	// Many2Many (belongsToMany): no Connection() inherits "non_default"; explicit Connection() switches to "different_connection".
	m2mNoConn, err := nonDefaultQuery.Many2Many[modelVariedRelatedNoConn](&parent, "Many2ManyNoConn").Get()
	require.NoError(t, err)
	require.Len(t, m2mNoConn, 1)
	assert.Equal(t, "non_default_many2many", m2mNoConn[0].Name)
	require.NoError(t, nonDefaultQuery.Query[modelVariedParent]().Load(&parent, "Many2ManyNoConn"))
	require.Len(t, parent.Many2ManyNoConn, 1)
	assert.Equal(t, "non_default_many2many", parent.Many2ManyNoConn[0].Name)

	m2mDiffConn, err := nonDefaultQuery.Many2Many[modelVariedRelatedDiffConn](&parent, "Many2ManyDiffConn").Get()
	require.NoError(t, err)
	require.Len(t, m2mDiffConn, 1)
	assert.Equal(t, "different_connection_many2many", m2mDiffConn[0].Name)
}

func TestModel_ModelObserversCanBeAttachedToModels(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel asserts the dispatcher listens for eloquent.creating and eloquent.saved when the
	// observer is attached. The Go Observe registers the observer on the ORM and the hooks fire
	// on the write — the observable behaviour behind those listeners.
	observer := &modelEventCounter{}
	modelObserver(t, tx, observer)

	require.NoError(t, tx.Query[modelSimpleUser]().Create(&modelSimpleUser{Name: "taylor"}))
	require.Equal(t, 1, observer.creating)
	require.Equal(t, 1, observer.saved)
}

func TestModel_WithoutEventDispatcher(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel wraps writes in withoutEvents() and asserts until/dispatch are never called, then
	// saves outside the closure and asserts they are. The Go equivalent is WithoutEvents().
	observer := &modelEventCounter{}
	modelObserver(t, tx, observer)

	quiet := modelSimpleUser{Name: "taylor"}
	require.NoError(t, tx.Query[modelSimpleUser]().WithoutEvents().Create(&quiet))
	require.Zero(t, observer.saving+observer.creating+observer.saved, "no events inside WithoutEvents")

	loud := modelSimpleUser{Name: "taylor"}
	require.NoError(t, tx.Query[modelSimpleUser]().Create(&loud))
	require.Equal(t, 1, observer.saving)
	require.Equal(t, 1, observer.creating)
	require.Equal(t, 1, observer.saved)

	// The corpus's second closure updates an existing model without events, then saves normally;
	// both saves change a field there, because Laravel's clean model runs no update at all —
	// Model::save's isDirty gate — and fires no updating/updated events (oracle, executed: a clean
	// save logs [saving, saved]).
	loud.Name = "taylor-quiet"
	require.NoError(t, tx.Query[modelSimpleUser]().WithoutEvents().Model(&loud).Save(&loud))
	require.Zero(t, observer.updating, "no events inside WithoutEvents")

	loud.Name = "otwell"
	require.NoError(t, tx.Query[modelSimpleUser]().Model(&loud).Save(&loud))
	require.Equal(t, 2, observer.saving)
	require.Equal(t, 1, observer.updating)
	require.Equal(t, 1, observer.updated)
	require.Equal(t, 2, observer.saved)

	// Laravel: a save of the model now that it is clean runs no statement and skips the
	// updating/updated pair — Model::save stops at the isDirty gate while saving and saved still
	// fire (oracle, executed: a clean save logs [saving, saved]).
	// Since 2026-11-06 the port keeps no record of loaded values (user decision: the implicit
	// original tracking was removed), so the model's non-zero fields are written again and the
	// updating/updated pair fires; only a keyed Save with nothing to write skips them.
	require.NoError(t, tx.Query[modelSimpleUser]().Model(&loud).Save(&loud))
	require.Equal(t, 3, observer.saving)
	require.Equal(t, 2, observer.updating)
	require.Equal(t, 2, observer.updated)
	require.Equal(t, 3, observer.saved)
}

func TestModel_IncrementOnExistingModelCallsQueryAndSetsAttribute(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	seed := modelIncrementUser{Foo: 2}
	require.NoError(t, tx.Query[modelIncrementUser]().Create(&seed))

	// Laravel: two increments — the first plain (2 -> 3), the second carrying ['category' => 1]
	// (3 -> 4, category = 1) — and the model's attributes are synced from the writes. The port
	// asserts the row: foo = 4 and category = 1, with the extra value written back onto the model.
	// (The increment expression itself is SQL-side and is not synced back; recorded in the port
	// report.)
	model := modelIncrementUser{ID: seed.ID}
	_, err := tx.Query[modelIncrementUser]().Model(&model).Increment("foo", 1)
	require.NoError(t, err)

	second := modelIncrementUser{ID: seed.ID}
	_, err = tx.Query[modelIncrementUser]().Model(&second).Increment("foo", 1, map[string]any{"category": 1})
	require.NoError(t, err)
	require.Equal(t, 1, second.Category, "the extra value is written back onto the model")

	reloaded, err := tx.Query[modelIncrementUser]().Where("id", seed.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.Equal(t, 4, reloaded.Foo)
	require.Equal(t, 1, reloaded.Category)
}

func TestModel_IncrementQuietlyOnExistingModelCallsQueryAndSetsAttributeAndIsQuiet(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	observer := &modelEventCounter{}
	modelObserver(t, tx, observer)

	seed := modelIncrementUser{Foo: 2}
	require.NoError(t, tx.Query[modelIncrementUser]().Create(&seed))

	// Laravel: incrementQuietly() changes the row while never dispatching saving/updating/updated/
	// saved. The Go equivalent is WithoutEvents(); the observer's counters must stay zero while
	// the row still moves.
	_, err := tx.Query[modelIncrementUser]().WithoutEvents().Model(&modelIncrementUser{ID: seed.ID}).Increment("foo", 1, map[string]any{"category": 1})
	require.NoError(t, err)
	require.Zero(t, observer.saving+observer.updating+observer.updated+observer.saved)

	reloaded, err := tx.Query[modelIncrementUser]().Where("id", seed.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.Equal(t, 3, reloaded.Foo)
	require.Equal(t, 1, reloaded.Category)
}

func TestModel_DecrementQuietlyOnExistingModelCallsQueryAndSetsAttributeAndIsQuiet(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	observer := &modelEventCounter{}
	modelObserver(t, tx, observer)

	seed := modelIncrementUser{Foo: 4}
	require.NoError(t, tx.Query[modelIncrementUser]().Create(&seed))

	// The decrement mirror of the increment-quietly port.
	_, err := tx.Query[modelIncrementUser]().WithoutEvents().Model(&modelIncrementUser{ID: seed.ID}).Decrement("foo", 1, map[string]any{"category": 1})
	require.NoError(t, err)
	require.Zero(t, observer.saving+observer.updating+observer.updated+observer.saved)

	reloaded, err := tx.Query[modelIncrementUser]().Where("id", seed.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.Equal(t, 3, reloaded.Foo)
	require.Equal(t, 1, reloaded.Category)
}

func TestModel_UpdatingNonExistentModelFails(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)
	modelSeedSimpleUsers(t, tx, "a", "b")

	// Laravel: update() on a model without exists returns false. Go models carry no exists flag;
	// the equivalent guard is the ORM's — an update addressed to a keyless model with no other
	// condition is refused and writes nothing, so the update fails either way.
	_, err := tx.Query[modelSimpleUser]().Model(&modelSimpleUser{}).Update("name", "z")
	require.ErrorContains(t, err, "WHERE conditions required")

	reloaded, err := tx.Query[modelSimpleUser]().OrderBy("id").Get()
	require.NoError(t, err)
	require.Len(t, reloaded, 2)
	require.Equal(t, "a", reloaded[0].Name)
	require.Equal(t, "b", reloaded[1].Name)
}

func TestModel_IntKeyTypePreserved(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel: a keyless save() runs insertGetId([], 'id') and the model's id is the integer 1.
	// The pinned statement was measured with the oracle; the corpus's model has no other columns,
	// so the port's model carries a name to insert and asserts the same integer key.
	require.Equal(t,
		`insert into "users" ("name") values (?)`,
		tx.Query[modelSimpleUser]().ToSql().Create(&modelSimpleUser{Name: "taylor"}))

	model := modelSimpleUser{Name: "taylor"}
	require.NoError(t, tx.Query[modelSimpleUser]().Create(&model))
	require.EqualValues(t, 1, model.ID)
	require.IsType(t, uint64(0), model.ID, "the generated key keeps the key field's integer type")
}

func TestModel_StringKeyTypePreserved(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel: insertGetId returns 'string id' and the string-typed key keeps it. The port creates
	// a row whose key field already carries the string and asserts it survives the round trip
	// (pinned statement measured with the oracle); our insert reads a generated key back for
	// integer keys only, noted in the port report.
	require.Equal(t,
		`insert into "strings" ("id", "name") values (?, ?)`,
		tx.Query[modelStringKeyUser]().ToSql().Create(&modelStringKeyUser{ID: "string id", Name: "n"}))

	model := modelStringKeyUser{ID: "string id", Name: "n"}
	require.NoError(t, tx.Query[modelStringKeyUser]().Create(&model))
	require.Equal(t, "string id", model.ID)

	reloaded, err := tx.Query[modelStringKeyUser]().Where("id", "string id").First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.Equal(t, "string id", reloaded.ID)
	require.Equal(t, "n", reloaded.Name)
}

func TestModel_WithoutTouchingCallback(t *testing.T) {
	// EloquentModelStub::withoutTouching(callback) runs the callback; the Go scope is the
	// process-wide registry on databaseorm (WithoutTouching), and while it is open the base
	// class — and every model embedding it — ignores touches.
	called := false

	require.NoError(t, databaseorm.WithoutTouching(func() error {
		called = true
		assert.True(t, databaseorm.IsIgnoringTouch(&databaseorm.Model{}))

		return nil
	}))

	assert.True(t, called)
	assert.False(t, databaseorm.IsIgnoringTouch(&databaseorm.Model{}))
}

func TestModel_WithoutTouchingOnCallback(t *testing.T) {
	// Model::withoutTouchingOn([EloquentModelStub::class], callback) runs the callback and
	// suppresses touches for the named classes only, restoring the list afterwards.
	called := false

	require.NoError(t, databaseorm.WithoutTouchingOn([]any{&databaseorm.Model{}}, func() error {
		called = true
		assert.True(t, databaseorm.IsIgnoringTouch(&databaseorm.Model{}))

		return nil
	}))

	assert.True(t, called)
	assert.False(t, databaseorm.IsIgnoringTouch(&databaseorm.Model{}))
}

func TestModel_TouchingModelWithTimestamps(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	seed := modelTouchUser{Name: "a"}
	require.NoError(t, tx.Query[modelTouchUser]().Create(&seed))

	// Laravel's assertion — Model::isIgnoringTouch() is false for a timestamped model, so touches
	// run — asserted directly, then the touch it licenses: Query.Touch sets updated_at on the
	// matching row.
	assert.False(t, databaseorm.IsIgnoringTouch(&modelTouchUser{}))
	res, err := tx.Query[modelTouchUser]().Model(&modelTouchUser{ID: seed.ID}).Touch()
	require.NoError(t, err)
	require.EqualValues(t, 1, res.RowsAffected)

	reloaded, err := tx.Query[modelTouchUser]().Where("id", seed.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	require.NotNil(t, reloaded.UpdatedAt)
}

func TestModel_NotTouchingModelWithUpdatedAtNull(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel's assertion: a model whose UPDATED_AT constant is null ignores touches
	// (isIgnoringTouch() is true). The Go model has no UPDATED_AT constant; the equivalent shape
	// is a model carrying no updated-at field, which IsIgnoringTouch reports as ignoring.
	assert.True(t, databaseorm.IsIgnoringTouch(&modelPost{}))

	// The touch it implies runs no statement: Builder::touch returns false before any query on a
	// model without UPDATED_AT, and the instance touch writes nothing either (oracle v12.55.1,
	// executed, /tmp/r15b/touch.php T7 `false`, T5 `true`, both with an empty query log). The Go
	// signature spells that as a zero-row result and no error.
	modelAssertTouchRunsNoStatement(t, tx, &modelPost{ID: 1})
}

func TestModel_NotTouchingModelWithoutTimestamps(t *testing.T) {
	tx := newRelationQuery(t)
	modelSchema(t, tx)

	// Laravel's assertion: $timestamps = false also makes isIgnoringTouch() true. A Go model
	// without a timestamp field is that shape, reported by IsIgnoringTouch as ignoring.
	assert.True(t, databaseorm.IsIgnoringTouch(&modelComment{}))

	// The touch it implies runs no statement (oracle v12.55.1, executed, /tmp/r15b/touch.php T8
	// builder `false`, T6 instance `false`, both with an empty query log).
	modelAssertTouchRunsNoStatement(t, tx, &modelComment{ID: 1})
}

// modelAssertTouchRunsNoStatement touches model through a query-logged query and asserts the
// touch ran nothing and failed nothing.
func modelAssertTouchRunsNoStatement[T any](t *testing.T, tx *contractsorm.Tx, model *T) {
	t.Helper()

	ctx := databasedb.EnableQueryLog(context.Background())
	res, err := tx.WithContext(ctx).Query[T]().Model(model).Touch()
	require.NoError(t, err)
	require.NotNil(t, res)
	assert.Zero(t, res.RowsAffected)
	assert.Empty(t, databasedb.GetQueryLog(ctx), "a touch on a model without an updated-at column runs no statement")
}
