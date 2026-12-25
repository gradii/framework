package global_scopes

// This file ports Laravel's tests/Database/DatabaseEloquentGlobalScopesTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, named TestGlobalScopes_<method without the
// test prefix>.

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
)

// --- models ------------------------------------------------------------------

type globalScopesTestModel struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	Active int    `gorm:"column:active"`
}

func (globalScopesTestModel) TableName() string { return "table" }

type globalScopesClosureModel struct {
	ID            uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	Active        int    `gorm:"column:active"`
	Name          string `gorm:"column:name"`
	Approved      int    `gorm:"column:approved"`
	ShouldApprove int    `gorm:"column:should_approve"`
	Foo           string `gorm:"column:foo"`
	Bar           string `gorm:"column:bar"`
}

func (globalScopesClosureModel) TableName() string { return "table" }

// globalScopesClosureScopes mounts the two scopes EloquentClosureGlobalScopesTestModel registered —
// the bare orderBy-name closure, then 'active_scope' — on the query the test builds.
func globalScopesClosureScopes[T any](query contractsorm.Query[T]) contractsorm.Query[T] {
	return query.
		ApplyScope("order_by_name", func(query contractsorm.Query[T]) contractsorm.Query[T] { return query.OrderBy("name") }).
		ApplyScope("active_scope", func(query contractsorm.Query[T]) contractsorm.Query[T] { return query.Where("active", 1) })
}

// globalScopesActiveScope is the scope the corpus registers as ActiveScope on its own model (and as
// 'active_scope' through the closure/array registrations).
func globalScopesActiveScope[T any](query contractsorm.Query[T]) contractsorm.Query[T] {
	return query.Where("active", 1)
}

// globalScopesOrderByName is the bare orderBy('name') closure scope.
func globalScopesOrderByName[T any](query contractsorm.Query[T]) contractsorm.Query[T] {
	return query.OrderBy("name")
}

// ScopeApproved ports EloquentClosureGlobalScopesTestModel::scopeApproved.
func (globalScopesClosureModel) ScopeApproved(query contractsorm.Query[globalScopesClosureModel]) contractsorm.Query[globalScopesClosureModel] {
	return query.Where("approved", 1).OrWhere("should_approve", 0)
}

// ScopeOrApproved ports EloquentClosureGlobalScopesTestModel::scopeOrApproved, whose first where is
// an orWhere.
func (globalScopesClosureModel) ScopeOrApproved(query contractsorm.Query[globalScopesClosureModel]) contractsorm.Query[globalScopesClosureModel] {
	return query.OrWhere("approved", 1).OrWhere("should_approve", 0)
}

type globalScopesWithOrModel struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	Active   int    `gorm:"column:active"`
	Name     string `gorm:"column:name"`
	Email    string `gorm:"column:email"`
	Password string `gorm:"column:password"`
	Col1     string `gorm:"column:col1"`
	Col2     string `gorm:"column:col2"`
}

func (globalScopesWithOrModel) TableName() string { return "table" }

// globalScopesOrScopes mounts the four scopes EloquentClosureGlobalScopesWithOrTestModel registered,
// in registration order: 'or_scope' and the select closure (registered on the child), then
// order_by_name and active_scope (the parent's).
func globalScopesOrScopes(query contractsorm.Query[globalScopesWithOrModel]) contractsorm.Query[globalScopesWithOrModel] {
	return query.
		ApplyScope("or_scope", func(query contractsorm.Query[globalScopesWithOrModel]) contractsorm.Query[globalScopesWithOrModel] {
			return query.Where("email", "taylor@gmail.com").OrWhere("email", "someone@else.com")
		}).
		ApplyScope("select_email_password", func(query contractsorm.Query[globalScopesWithOrModel]) contractsorm.Query[globalScopesWithOrModel] {
			return query.Select("email", "password")
		}).
		ApplyScope("order_by_name", globalScopesOrderByName[globalScopesWithOrModel]).
		ApplyScope("active_scope", globalScopesActiveScope[globalScopesWithOrModel])
}

type globalScopesWithRelationModel struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	Name   string `gorm:"column:name"`
	Active int    `gorm:"column:active"`
	Bar    string `gorm:"column:bar"`
}

func (globalScopesWithRelationModel) TableName() string { return "table2" }

// globalScopesRelationScopes mounts the two scopes EloquentGlobalScopesWithRelationModel registered:
// order_by_name, then active_scope.
func globalScopesRelationScopes(query contractsorm.Query[globalScopesWithRelationModel]) contractsorm.Query[globalScopesWithRelationModel] {
	return query.
		ApplyScope("order_by_name", globalScopesOrderByName[globalScopesWithRelationModel]).
		ApplyScope("active_scope", globalScopesActiveScope[globalScopesWithRelationModel])
}

func (globalScopesWithRelationModel) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Related": contractsorm.HasMany{
			Related:    &globalScopesTestModel{},
			ForeignKey: "related_id",
			OnQuery: contractsorm.Rel[globalScopesTestModel](func(query contractsorm.Query[globalScopesTestModel]) contractsorm.Query[globalScopesTestModel] {
				return query.Where("foo", "bar").ApplyScope("ActiveScope", globalScopesActiveScope[globalScopesTestModel])
			}),
		},
	}
}

// --- schema and seeding ------------------------------------------------------

func globalScopesSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table "table" (id integer primary key autoincrement, "active" integer not null default 0, "name" text not null default '', "email" text not null default '', "password" text not null default '', "approved" integer not null default 0, "should_approve" integer not null default 0, "foo" text not null default '', "bar" text not null default '', "col1" text not null default '', "col2" text not null default '', "related_id" integer null)`,
		`create table "table2" (id integer primary key autoincrement, "name" text not null default '', "active" integer not null default 0, "bar" text not null default '')`,
	)
}

func globalScopesSeedRows(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	for _, row := range []globalScopesClosureModel{
		{Active: 0, Name: "b"},
		{Active: 1, Name: "a"},
		{Active: 1, Name: "c"},
	} {
		row := row
		require.NoError(t, tx.Query[globalScopesClosureModel]().Create(&row))
	}
}

func globalScopesNames(rows []globalScopesClosureModel) []string {
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row.Name)
	}

	return names
}

func globalScopesOrSeedRows(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	for _, row := range []globalScopesWithOrModel{
		{Active: 1, Name: "a", Email: "taylor@gmail.com", Col1: "val1"},
		{Active: 1, Name: "b", Email: "someone@else.com", Col2: "val2"},
		{Active: 1, Name: "c", Email: "taylor@gmail.com"},
		{Active: 0, Name: "d", Email: "taylor@gmail.com", Col1: "val1", Col2: "val2"},
	} {
		row := row
		require.NoError(t, tx.Query[globalScopesWithOrModel]().Create(&row))
	}
}

func globalScopesOrEmails(rows []globalScopesWithOrModel) []string {
	emails := make([]string, 0, len(rows))
	for _, row := range rows {
		emails = append(emails, row.Email)
	}

	return emails
}

func globalScopesApprovedSeedRows(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	for _, row := range []globalScopesClosureModel{
		{Name: "r1", Foo: "foo", Approved: 1, ShouldApprove: 1},
		{Name: "r2", Bar: "bar", Approved: 1, ShouldApprove: 1},
		{Name: "r3", Foo: "foo", Approved: 0, ShouldApprove: 1},
		{Name: "r4", Approved: 1, ShouldApprove: 0},
		{Name: "r5", Approved: 0, ShouldApprove: 1},
	} {
		row := row
		require.NoError(t, tx.Query[globalScopesClosureModel]().Create(&row))
	}
}

// --- ports of the corpus -----------------------------------------------------

func TestGlobalScopes_GlobalScopeIsApplied(t *testing.T) {
	tx := newRelationQuery(t)
	globalScopesSchema(t, tx)
	globalScopesSeedRows(t, tx)

	scoped := func(q contractsorm.Query[globalScopesTestModel]) contractsorm.Query[globalScopesTestModel] {
		return q.ApplyScope("ActiveScope", globalScopesActiveScope[globalScopesTestModel])
	}
	assert.Equal(t, `select * from "table" where "active" = ?`, scoped(tx.Query[globalScopesTestModel]()).ToSql().Get())

	got, err := scoped(tx.Query[globalScopesTestModel]()).Get()
	require.NoError(t, err)
	require.Len(t, got, 2)
	for _, row := range got {
		assert.Equal(t, 1, row.Active)
	}
}

func TestGlobalScopes_GlobalScopeCanBeRemoved(t *testing.T) {
	tx := newRelationQuery(t)
	globalScopesSchema(t, tx)
	globalScopesSeedRows(t, tx)

	scoped := func(q contractsorm.Query[globalScopesTestModel]) contractsorm.Query[globalScopesTestModel] {
		return q.ApplyScope("ActiveScope", globalScopesActiveScope[globalScopesTestModel]).RemoveScope("ActiveScope")
	}
	assert.Equal(t, `select * from "table"`, scoped(tx.Query[globalScopesTestModel]()).ToSql().Get())

	got, err := scoped(tx.Query[globalScopesTestModel]()).Get()
	require.NoError(t, err)
	assert.Len(t, got, 3)
}

func TestGlobalScopes_ClosureGlobalScopeIsApplied(t *testing.T) {
	tx := newRelationQuery(t)
	globalScopesSchema(t, tx)
	globalScopesSeedRows(t, tx)

	scoped := func(q contractsorm.Query[globalScopesClosureModel]) contractsorm.Query[globalScopesClosureModel] {
		return globalScopesClosureScopes(q)
	}
	assert.Equal(t, `select * from "table" where "active" = ? order by "name" asc`, scoped(tx.Query[globalScopesClosureModel]()).ToSql().Get())

	got, err := scoped(tx.Query[globalScopesClosureModel]()).Get()
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "c"}, globalScopesNames(got))
}

func TestGlobalScopes_ClosureGlobalScopeCanBeRemoved(t *testing.T) {
	tx := newRelationQuery(t)
	globalScopesSchema(t, tx)
	globalScopesSeedRows(t, tx)

	scoped := func(q contractsorm.Query[globalScopesClosureModel]) contractsorm.Query[globalScopesClosureModel] {
		return globalScopesClosureScopes(q).RemoveScope("active_scope")
	}
	assert.Equal(t, `select * from "table" order by "name" asc`, scoped(tx.Query[globalScopesClosureModel]()).ToSql().Get())

	got, err := scoped(tx.Query[globalScopesClosureModel]()).Get()
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b", "c"}, globalScopesNames(got))
}

func TestGlobalScopes_GlobalScopeCanBeRemovedAfterTheQueryIsExecuted(t *testing.T) {
	tx := newRelationQuery(t)
	globalScopesSchema(t, tx)
	globalScopesSeedRows(t, tx)

	q := globalScopesClosureScopes(tx.Query[globalScopesClosureModel]())

	assert.Equal(t, `select * from "table" where "active" = ? order by "name" asc`, q.ToSql().Get())

	q = q.RemoveScope("active_scope")
	assert.Equal(t, `select * from "table" order by "name" asc`, q.ToSql().Get())

	got, err := q.Get()
	require.NoError(t, err)
	assert.Equal(t, []string{"a", "b", "c"}, globalScopesNames(got))
}

func TestGlobalScopes_AllGlobalScopesCanBeRemoved(t *testing.T) {
	tx := newRelationQuery(t)
	globalScopesSchema(t, tx)
	globalScopesSeedRows(t, tx)

	unscoped := func(q contractsorm.Query[globalScopesClosureModel]) contractsorm.Query[globalScopesClosureModel] {
		return globalScopesClosureScopes(q).RemoveScope("order_by_name").RemoveScope("active_scope")
	}
	assert.Equal(t, `select * from "table"`, unscoped(tx.Query[globalScopesClosureModel]()).ToSql().Get())
	assert.Equal(t, `select * from "table"`, unscoped(tx.Query[globalScopesClosureModel]()).ToSql().Get())

	got, err := unscoped(tx.Query[globalScopesClosureModel]()).Get()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"a", "b", "c"}, globalScopesNames(got))
}

func TestGlobalScopes_AllGlobalScopesCanBeRemovedExceptSpecified(t *testing.T) {
	tx := newRelationQuery(t)
	globalScopesSchema(t, tx)
	globalScopesSeedRows(t, tx)

	scoped := func(q contractsorm.Query[globalScopesClosureModel]) contractsorm.Query[globalScopesClosureModel] {
		return globalScopesClosureScopes(q).RemoveScope("order_by_name")
	}
	assert.Equal(t, `select * from "table" where "active" = ?`, scoped(tx.Query[globalScopesClosureModel]()).ToSql().Get())
	assert.Equal(t, `select * from "table" where "active" = ?`, scoped(tx.Query[globalScopesClosureModel]()).ToSql().Get())

	got, err := scoped(tx.Query[globalScopesClosureModel]()).Get()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"a", "c"}, globalScopesNames(got))
}

func TestGlobalScopes_GlobalScopesWithOrWhereConditionsAreNested(t *testing.T) {
	tx := newRelationQuery(t)
	globalScopesSchema(t, tx)
	globalScopesOrSeedRows(t, tx)

	scoped := globalScopesOrScopes(tx.Query[globalScopesWithOrModel]())
	assert.Equal(t, `select "email", "password" from "table" where ("email" = ? or "email" = ?) and "active" = ? order by "name" asc`, scoped.ToSql().Get())

	got, err := globalScopesOrScopes(tx.Query[globalScopesWithOrModel]()).Get()
	require.NoError(t, err)
	assert.Equal(t, []string{"taylor@gmail.com", "someone@else.com", "taylor@gmail.com"}, globalScopesOrEmails(got))

	chained := globalScopesOrScopes(tx.Query[globalScopesWithOrModel]()).Where("col1", "val1").OrWhere("col2", "val2")
	assert.Equal(t, `select "email", "password" from "table" where ("col1" = ? or "col2" = ?) and ("email" = ? or "email" = ?) and "active" = ? order by "name" asc`, chained.ToSql().Get())

	got, err = globalScopesOrScopes(tx.Query[globalScopesWithOrModel]()).Where("col1", "val1").OrWhere("col2", "val2").Get()
	require.NoError(t, err)
	assert.Equal(t, []string{"taylor@gmail.com", "someone@else.com"}, globalScopesOrEmails(got))
}

func TestGlobalScopes_RegularScopesWithOrWhereConditionsAreNested(t *testing.T) {
	tx := newRelationQuery(t)
	globalScopesSchema(t, tx)
	globalScopesApprovedSeedRows(t, tx)

	chained := tx.Query[globalScopesClosureModel]().Where("foo", "foo").OrWhere("bar", "bar").Scopes(globalScopesClosureModel{}.ScopeApproved)
	assert.Equal(t, `select * from "table" where ("foo" = ? or "bar" = ?) and ("approved" = ? or "should_approve" = ?)`, chained.ToSql().Get())

	got, err := tx.Query[globalScopesClosureModel]().Where("foo", "foo").OrWhere("bar", "bar").Scopes(globalScopesClosureModel{}.ScopeApproved).Get()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"r1", "r2"}, globalScopesNames(got))
}

func TestGlobalScopes_ScopesStartingWithOrBooleanArePreserved(t *testing.T) {
	tx := newRelationQuery(t)
	globalScopesSchema(t, tx)
	globalScopesApprovedSeedRows(t, tx)

	chained := tx.Query[globalScopesClosureModel]().Where("foo", "foo").OrWhere("bar", "bar").Scopes(globalScopesClosureModel{}.ScopeOrApproved)
	assert.Equal(t, `select * from "table" where ("foo" = ? or "bar" = ?) or ("approved" = ? or "should_approve" = ?)`, chained.ToSql().Get())

	got, err := tx.Query[globalScopesClosureModel]().Where("foo", "foo").OrWhere("bar", "bar").Scopes(globalScopesClosureModel{}.ScopeOrApproved).Get()
	require.NoError(t, err)
	assert.ElementsMatch(t, []string{"r1", "r2", "r3", "r4"}, globalScopesNames(got))
}

func TestGlobalScopes_HasQueryWhereBothModelsHaveGlobalScopes(t *testing.T) {
	tx := newRelationQuery(t)
	globalScopesSchema(t, tx)
	globalScopesSeedRows(t, tx)
	globalScopesSeedRelationRows(t, tx)

	scoped := func(q contractsorm.Query[globalScopesWithRelationModel]) contractsorm.Query[globalScopesWithRelationModel] {
		return globalScopesRelationScopes(q)
	}
	assert.Equal(t, `select * from "table2" where exists (select * from "table" where "table2"."id" = "table"."related_id" and "foo" = ? and "active" = ?) and "bar" = ? and "active" = ? order by "name" asc`, scoped(tx.Query[globalScopesWithRelationModel]()).Has("Related").Where("bar", "baz").ToSql().Get())

	got, err := scoped(tx.Query[globalScopesWithRelationModel]()).Has("Related").Where("bar", "baz").Get()
	require.NoError(t, err)
	require.Len(t, got, 2)
	assert.Equal(t, []string{"a", "c"}, globalScopesRelationNames(got))
}

type globalScopesRelationSeedRow struct {
	ID        uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	Active    int    `gorm:"column:active"`
	Foo       string `gorm:"column:foo"`
	RelatedID uint64 `gorm:"column:related_id"`
}

func (globalScopesRelationSeedRow) TableName() string { return "table" }

func globalScopesSeedRelationRows(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	c := &globalScopesWithRelationModel{Name: "c", Active: 1, Bar: "baz"}
	require.NoError(t, tx.Query[globalScopesWithRelationModel]().Create(c))

	a := &globalScopesWithRelationModel{Name: "a", Active: 1, Bar: "baz"}
	require.NoError(t, tx.Query[globalScopesWithRelationModel]().Create(a))

	b := &globalScopesWithRelationModel{Name: "b", Active: 1, Bar: "other"}
	require.NoError(t, tx.Query[globalScopesWithRelationModel]().Create(b))

	d := &globalScopesWithRelationModel{Name: "d", Active: 0, Bar: "baz"}
	require.NoError(t, tx.Query[globalScopesWithRelationModel]().Create(d))

	for _, row := range []globalScopesRelationSeedRow{
		{RelatedID: c.ID, Foo: "bar", Active: 1},
		{RelatedID: a.ID, Foo: "bar", Active: 1},
		{RelatedID: a.ID, Foo: "nope", Active: 1},
		{RelatedID: a.ID, Foo: "bar", Active: 0},
		{RelatedID: b.ID, Foo: "bar", Active: 1},
		{RelatedID: d.ID, Foo: "bar", Active: 1},
	} {
		row := row
		require.NoError(t, tx.Query[globalScopesRelationSeedRow]().Create(&row))
	}
}

func globalScopesRelationNames(rows []globalScopesWithRelationModel) []string {
	names := make([]string, 0, len(rows))
	for _, row := range rows {
		names = append(names, row.Name)
	}

	return names
}
