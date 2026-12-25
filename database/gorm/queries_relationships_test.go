package gorm

import (
	"context"
	"database/sql/driver"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/errors"
)

// newRelQuery builds an OrmBuilder backed by a stub writer. The DB is non-functional but is enough for
// the queueing methods (Has / WhereHas / WithCount / With / ...) which only mutate the builder
// state and never execute SQL.
func newRelQuery(t *testing.T) *OrmBuilder {
	t.Helper()
	db := stubWriter(t)
	return newDialectQuery(context.Background(), nil, contractsdatabase.Config{}, db, nil, nil, nil, nil, nil)
}

func toQuery(q contractsorm.EngineQuery) *OrmBuilder {
	return q.(*OrmBuilder)
}

// queuedRelation is one existence condition a query queued: the deferred entry's payload and the
// entry's where boolean as its conjunction.
type queuedRelation struct {
	relationExistence
	conjunction string
}

// queuedRelations reads the existence conditions a query queued from the deferred entries of its
// where list, in call order.
func queuedRelations(q *OrmBuilder) []queuedRelation {
	var out []queuedRelation
	for _, where := range q.query.State().Wheres {
		if payload, ok := where.Value.(*deferredWhere); ok && where.Type == core.WhereDeferredType && !payload.onlyTrashed && !payload.withoutTrashed {
			out = append(out, queuedRelation{relationExistence: payload.relation, conjunction: where.Boolean})
		}
	}

	return out
}

// --- Existence queueing ----------------------------------------------------

func TestHasQueueing(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.Has("Books"))
	assert.Len(t, queuedRelations(got), 1)
	rel := queuedRelations(got)[0]
	assert.Equal(t, "Books", rel.relation)
	assert.Equal(t, ">=", rel.operator)
	assert.Equal(t, 1, rel.count)
	assert.Equal(t, "and", rel.conjunction)
	assert.Nil(t, rel.callback)
}

func TestHasWithCallbackOpAndCount(t *testing.T) {
	q := newRelQuery(t)
	cb := contractsorm.RelationCallback(func(query contractsorm.EngineQuery) contractsorm.EngineQuery { return query })
	got := toQuery(q.Has("Books", cb, ">", 3))
	assert.Len(t, queuedRelations(got), 1)
	rel := queuedRelations(got)[0]
	assert.Equal(t, ">", rel.operator)
	assert.Equal(t, 3, rel.count)
	assert.NotNil(t, rel.callback)
}

func TestOrHasQueueing(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.OrHas("Books"))
	assert.Equal(t, "or", queuedRelations(got)[0].conjunction)
}

func TestDoesntHaveQueueing(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.DoesntHave("Books"))
	rel := queuedRelations(got)[0]
	assert.Equal(t, "<", rel.operator)
	assert.Equal(t, 1, rel.count)
	assert.Equal(t, "and", rel.conjunction)
}

func TestOrDoesntHaveQueueing(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.OrDoesntHave("Books"))
	assert.Equal(t, "or", queuedRelations(got)[0].conjunction)
	assert.Equal(t, "<", queuedRelations(got)[0].operator)
}

func TestWhereHasFamilyQueueing(t *testing.T) {
	cb := contractsorm.RelationCallback(func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q })
	tests := []struct {
		name        string
		invoke      func(*OrmBuilder) contractsorm.EngineQuery
		conjunction string
		operator    string
	}{
		{"WhereHas", func(q *OrmBuilder) contractsorm.EngineQuery { return q.WhereHas("Books", cb) }, "and", ">="},
		{"OrWhereHas", func(q *OrmBuilder) contractsorm.EngineQuery { return q.OrWhereHas("Books", cb) }, "or", ">="},
		{"WhereDoesntHave", func(q *OrmBuilder) contractsorm.EngineQuery { return q.WhereDoesntHave("Books", cb) }, "and", "<"},
		{"OrWhereDoesntHave", func(q *OrmBuilder) contractsorm.EngineQuery { return q.OrWhereDoesntHave("Books", cb) }, "or", "<"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			q := newRelQuery(t)
			got := toQuery(tc.invoke(q))
			assert.Len(t, queuedRelations(got), 1)
			assert.Equal(t, tc.conjunction, queuedRelations(got)[0].conjunction)
			assert.Equal(t, tc.operator, queuedRelations(got)[0].operator)
			assert.NotNil(t, queuedRelations(got)[0].callback)
		})
	}
}

func TestHasInvalidArgErrorPropagated(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.Has("Books", 1.23))
	// invalid arg path returns a fresh query carrying an error on its instance.
	assert.Error(t, got.err())
}

// --- Morph queueing --------------------------------------------------------

func TestHasMorphQueueing(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.HasMorph("Houseable", []any{&relUser{}}))
	assert.Len(t, queuedRelations(got), 1)
	rel := queuedRelations(got)[0]
	assert.Equal(t, "Houseable", rel.relation)
	assert.Len(t, rel.morphTypes, 1)
}

func TestHasMorphAutoDiscoveryQueueing(t *testing.T) {
	// A lone "*" marks auto-discovery (Laravel compares `$types === ['*']`): the clause stores
	// the marker instead of model instances, and the values are read from the parent table at
	// compile time.
	q := newRelQuery(t)
	got := toQuery(q.HasMorph("Houseable", []any{"*"}))
	assert.Len(t, queuedRelations(got), 1)
	rel := queuedRelations(got)[0]
	assert.True(t, rel.morphAuto)
	assert.Empty(t, rel.morphTypes)
}

func TestMorphFamilyQueueing(t *testing.T) {
	mcb := contractsorm.MorphRelationCallback(func(q contractsorm.EngineQuery, _ string) contractsorm.EngineQuery { return q })
	tests := []struct {
		name        string
		invoke      func(*OrmBuilder) contractsorm.EngineQuery
		conjunction string
		operator    string
	}{
		{"OrHasMorph", func(q *OrmBuilder) contractsorm.EngineQuery { return q.OrHasMorph("X", []any{&relUser{}}) }, "or", ">="},
		{"DoesntHaveMorph", func(q *OrmBuilder) contractsorm.EngineQuery { return q.DoesntHaveMorph("X", []any{&relUser{}}) }, "and", "<"},
		{"OrDoesntHaveMorph", func(q *OrmBuilder) contractsorm.EngineQuery { return q.OrDoesntHaveMorph("X", []any{&relUser{}}) }, "or", "<"},
		{"WhereHasMorph", func(q *OrmBuilder) contractsorm.EngineQuery { return q.WhereHasMorph("X", []any{&relUser{}}, mcb) }, "and", ">="},
		{"OrWhereHasMorph", func(q *OrmBuilder) contractsorm.EngineQuery { return q.OrWhereHasMorph("X", []any{&relUser{}}, mcb) }, "or", ">="},
		{"WhereDoesntHaveMorph", func(q *OrmBuilder) contractsorm.EngineQuery { return q.WhereDoesntHaveMorph("X", []any{&relUser{}}) }, "and", "<"},
		{"OrWhereDoesntHaveMorph", func(q *OrmBuilder) contractsorm.EngineQuery { return q.OrWhereDoesntHaveMorph("X", []any{&relUser{}}) }, "or", "<"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			q := newRelQuery(t)
			got := toQuery(tc.invoke(q))
			assert.Len(t, queuedRelations(got), 1)
			assert.Equal(t, tc.conjunction, queuedRelations(got)[0].conjunction)
			assert.Equal(t, tc.operator, queuedRelations(got)[0].operator)
		})
	}
}

func TestHasMorphEmptyTypesError(t *testing.T) {
	// Mirror QueriesRelationships::hasMorph (QueriesRelationships.php:250-272): relation resolution
	// runs first, and an empty types list (`nil` or `[]any{}`) compiles `where 0 <operator> <count>`.
	hasQuery := toQuery(newRelQueryWith(t, &morphImage{}).HasMorph("Imageable", nil))
	sqlStr, bindings, err := hasQuery.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, `select * from "morph_images" where 0 >= ?`, sqlStr)
	assert.Equal(t, []any{1}, bindings)

	doesntHaveQuery := toQuery(newRelQueryWith(t, &morphImage{}).DoesntHaveMorph("Imageable", []any{}))
	sqlStr, bindings, err = doesntHaveQuery.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, `select * from "morph_images" where 0 < ?`, sqlStr)
	assert.Equal(t, []any{1}, bindings)

	invalidRelQuery := toQuery(newRelQueryWith(t, &morphImage{}).HasMorph("Nonexistent", nil))
	_, _, err = invalidRelQuery.compileSelect()
	require.Error(t, err)
}

func TestHasMorphInvalidArgError(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.HasMorph("X", []any{&relUser{}}, 3.14))
	assert.Error(t, got.err())
}

// --- Aggregate / WithCount / WithExists eager sub-selects ------------------

func TestWithAggregate(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	got := toQuery(q.WithAggregate("Books", "id", "max"))
	assert.NoError(t, got.err())
	cols := got.query.State().Columns
	assert.Len(t, cols, 2)
	assert.Equal(t, "rel_users.*", cols[0])

	sql, bindings, err := got.compileSelect()
	assert.NoError(t, err)
	assert.Equal(t, `select "rel_users".*, (select max("rel_books"."id") from "rel_books" where "rel_users"."id" = "rel_books"."user_id") as "books_max_id" from "rel_users"`, sql)
	assert.Empty(t, bindings)
}

func TestWithAggregateMissingModel(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.WithAggregate("Books", "id", "max"))
	assert.True(t, errors.Is(got.err(), errors.OrmQueryEmptyRelation))
	assert.Empty(t, got.query.State().Columns)
}

func TestWithAggregateInvalidFn(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.WithAggregate("Books", "*", "median"))
	assert.True(t, errors.Is(got.err(), errors.OrmRelationInvalidAggregate))
}

func TestWithAggregateInvalidArg(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.WithAggregate("Books", "*", "count", 3.14))
	assert.True(t, errors.Is(got.err(), errors.OrmRelationInvalidArgument))
}

func TestWithCountStringAndStruct(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	cb := contractsorm.RelationCallback(func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q.Where("name", "admin") })
	got := toQuery(q.WithCount("Books", contractsorm.RelationCount{Name: "Roles", Alias: "rcount", Callback: cb}))
	assert.NoError(t, got.err())
	assert.Len(t, got.query.State().Columns, 3)
	assert.Equal(t, "rel_users.*", got.query.State().Columns[0])

	sql, bindings, err := got.compileSelect()
	assert.NoError(t, err)
	assert.Equal(t,
		`select "rel_users".*, (select count(*) from "rel_books" where "rel_users"."id" = "rel_books"."user_id") as "books_count", (select count(*) from "rel_roles" inner join "rel_user_roles" on "rel_roles"."id" = "rel_user_roles"."rel_role_id" where "rel_users"."id" = "rel_user_roles"."rel_user_id" and "name" = ?) as "rcount" from "rel_users"`,
		sql,
	)
	assert.Equal(t, []any{"admin"}, bindings)
}

func TestWithCountInvalidArg(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.WithCount(123))
	assert.True(t, errors.Is(got.err(), errors.OrmRelationInvalidArgument))
}

func TestWithMaxMinSumAvg(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	got := toQuery(q.WithMax("Books", "id"))
	got = toQuery(got.WithMin("Books", "id"))
	got = toQuery(got.WithSum("Books", "id"))
	got = toQuery(got.WithAvg("Books", "id"))
	assert.NoError(t, got.err())
	assert.Len(t, got.query.State().Columns, 5)
	assert.Equal(t, "rel_users.*", got.query.State().Columns[0])

	sql, bindings, err := got.compileSelect()
	assert.NoError(t, err)
	assert.Equal(t,
		`select "rel_users".*, (select max("rel_books"."id") from "rel_books" where "rel_users"."id" = "rel_books"."user_id") as "books_max_id", (select min("rel_books"."id") from "rel_books" where "rel_users"."id" = "rel_books"."user_id") as "books_min_id", (select sum("rel_books"."id") from "rel_books" where "rel_users"."id" = "rel_books"."user_id") as "books_sum_id", (select avg("rel_books"."id") from "rel_books" where "rel_users"."id" = "rel_books"."user_id") as "books_avg_id" from "rel_users"`,
		sql,
	)
	assert.Empty(t, bindings)
}

func TestWithExists(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	got := toQuery(q.WithExists("Books", "Roles"))
	assert.NoError(t, got.err())
	assert.Len(t, got.query.State().Columns, 3)
	assert.Equal(t, "rel_users.*", got.query.State().Columns[0])

	sql, bindings, err := got.compileSelect()
	assert.NoError(t, err)
	assert.Equal(t,
		`select "rel_users".*, exists(select * from "rel_books" where "rel_users"."id" = "rel_books"."user_id") as "books_exists", exists(select * from "rel_roles" inner join "rel_user_roles" on "rel_roles"."id" = "rel_user_roles"."rel_role_id" where "rel_users"."id" = "rel_user_roles"."rel_user_id") as "roles_exists" from "rel_users"`,
		sql,
	)
	assert.Empty(t, bindings)
}

// --- Eager-load queueing ---------------------------------------------------

func TestWithQueueing(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.With("Books", "Roles"))
	assert.Len(t, got.eagerLoad, 2)
	assert.Equal(t, "Books", got.eagerLoad[0].Relation)
	assert.Equal(t, "Roles", got.eagerLoad[1].Relation)
}

func TestWithInvalidArg(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.With(3.14))
	assert.True(t, errors.Is(got.err(), errors.OrmEagerLoadInvalidArgument))
}

func TestWithout(t *testing.T) {
	q := newRelQuery(t)
	q1 := toQuery(q.With("Books", "Roles", "Logo"))
	q2 := toQuery(q1.Without("Roles"))
	assert.Len(t, q2.eagerLoad, 2)
	for _, e := range q2.eagerLoad {
		assert.NotEqual(t, "Roles", e.Relation)
	}
}

func TestWithoutNoOps(t *testing.T) {
	q := newRelQuery(t)
	// no eager loads queued -> returns same query
	q1 := q.Without("Books")
	assert.Same(t, q, q1.(*OrmBuilder))

	// no relation names -> returns same query
	q2 := toQuery(q.With("Books"))
	q3 := q2.Without()
	assert.Same(t, q2, q3.(*OrmBuilder))
}

func TestWithOnly(t *testing.T) {
	q := newRelQuery(t)
	q1 := toQuery(q.With("Books", "Roles"))
	q2 := toQuery(q1.WithOnly("Logo"))
	assert.Len(t, q2.eagerLoad, 1)
	assert.Equal(t, "Logo", q2.eagerLoad[0].Relation)
}

// --- Pure helpers ---------------------------------------------------------

func TestParseRelationArgsAllShapes(t *testing.T) {
	cb := contractsorm.RelationCallback(func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q })
	cases := []struct {
		name  string
		args  []any
		op    string
		count int
		hasCb bool
	}{
		{"empty", nil, ">=", 1, false},
		{"callback", []any{cb}, ">=", 1, true},
		{"callback as func", []any{func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q }}, ">=", 1, true},
		{"op only", []any{">"}, ">", 1, false},
		{"op + count", []any{">", 5}, ">", 5, false},
		{"int64 count", []any{int64(2)}, ">=", 2, false},
		{"nil arg ignored", []any{nil, "<"}, "<", 1, false},
		{"callback + op + count", []any{cb, ">=", 3}, ">=", 3, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotCb, op, count, err := parseRelationArgs(tc.args)
			assert.NoError(t, err)
			assert.Equal(t, tc.op, op)
			assert.Equal(t, tc.count, count)
			assert.Equal(t, tc.hasCb, gotCb != nil)
		})
	}
}

func TestParseRelationArgsInvalid(t *testing.T) {
	_, _, _, err := parseRelationArgs([]any{3.14})
	assert.True(t, errors.Is(err, errors.OrmRelationInvalidArgument))
}

func TestParseMorphRelationArgs(t *testing.T) {
	cb := contractsorm.RelationCallback(func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q })
	mcb := contractsorm.MorphRelationCallback(func(q contractsorm.EngineQuery, _ string) contractsorm.EngineQuery { return q })

	gotCb, gotMcb, op, count, err := parseMorphRelationArgs([]any{cb, ">", 3})
	assert.NoError(t, err)
	assert.NotNil(t, gotCb)
	assert.Nil(t, gotMcb)
	assert.Equal(t, ">", op)
	assert.Equal(t, 3, count)

	gotCb, gotMcb, _, _, err = parseMorphRelationArgs([]any{mcb})
	assert.NoError(t, err)
	assert.Nil(t, gotCb)
	assert.NotNil(t, gotMcb)

	gotCb, gotMcb, _, _, err = parseMorphRelationArgs([]any{func(q contractsorm.EngineQuery, _ string) contractsorm.EngineQuery { return q }})
	assert.NoError(t, err)
	assert.Nil(t, gotCb)
	assert.NotNil(t, gotMcb)

	gotCb, _, _, _, err = parseMorphRelationArgs([]any{func(q contractsorm.EngineQuery) contractsorm.EngineQuery { return q }})
	assert.NoError(t, err)
	assert.NotNil(t, gotCb)

	_, _, _, _, err = parseMorphRelationArgs([]any{nil, int64(7), "="})
	assert.NoError(t, err)

	_, _, _, _, err = parseMorphRelationArgs([]any{3.14})
	assert.True(t, errors.Is(err, errors.OrmRelationInvalidArgument))
}

func TestShouldUseExists(t *testing.T) {
	cases := []struct {
		op    string
		count int
		want  bool
	}{
		{">=", 1, true},
		{"<", 1, true},
		{">=", 2, false},
		{"<", 2, false},
		{"=", 1, false},
		{">", 1, false},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, shouldUseExists(tc.op, tc.count), "op=%s count=%d", tc.op, tc.count)
	}
}

func TestValidAggregateFn(t *testing.T) {
	for _, fn := range []string{"count", "max", "min", "sum", "avg", "exists"} {
		assert.True(t, validAggregateFn(fn), fn)
	}
	for _, fn := range []string{"", "median", "stddev"} {
		assert.False(t, validAggregateFn(fn), fn)
	}
}

func TestAggregateAlias(t *testing.T) {
	cases := []struct {
		relation string
		fn       string
		col      string
		want     string
	}{
		{"Books", "count", "*", "books_count"},
		{"Books", "count", "", "books_count"},
		{"Books.Author", "count", "*", "books_author_count"},
		{"BooksAuthor", "max", "id", "books_author_max_id"},
		{"books_author", "sum", "price", "books_author_sum_price"},
		{"foo", "min", "price - discount", "foo_min_price_discount"},
		{"childFoos", "min", "created_at", "child_foos_min_created_at"},
		{"foo", "sum", "TIMESTAMPDIFF(SECOND, `created_at`, `updated_at`)", "foo_sum_timestampdiffsecond_created_at_updated_at"},
	}
	for _, tc := range cases {
		assert.Equal(t, tc.want, aggregateAlias(tc.relation, tc.fn, tc.col))
	}
}

func TestParseAggregateRelationName(t *testing.T) {
	name, alias := parseAggregateRelationName("foo as foo_bar")
	assert.Equal(t, "foo", name)
	assert.Equal(t, "foo_bar", alias)

	name, alias = parseAggregateRelationName("Books")
	assert.Equal(t, "Books", name)
	assert.Empty(t, alias)
}

func TestParentTable(t *testing.T) {
	q := newRelQuery(t)
	tbl := q.parentTable(&relUser{})
	assert.Equal(t, "rel_users", tbl)
	// invalid model returns ""
	assert.Equal(t, "", q.parentTable("not-a-model"))
}

func TestParentModelFromConditions(t *testing.T) {
	q := newRelQuery(t)
	q.model = &relUser{}
	assert.NotNil(t, q.parentModel())

	q2 := newRelQuery(t).forTarget(&[]relUser{})
	assert.NotNil(t, q2.parentModel())

	q3 := newRelQuery(t)
	assert.Nil(t, q3.parentModel())
}

// fresh() is the child a loader or a callback starts from: it addresses the same connection and
// transaction but carries none of the parent's clauses.
func TestFresh(t *testing.T) {
	q := newRelQuery(t)
	fresh := q.fresh()

	assert.NotNil(t, fresh)
	assert.Equal(t, q.writer, fresh.writer)
	assert.Equal(t, q.tx, fresh.tx)
	assert.Nil(t, fresh.model)
}

// --- renderHasNested / MorphTo dotted existence parity ---------------------

type qrNestedParent struct {
	ID        uint64 `gorm:"column:id;primaryKey"`
	FooID     uint64 `gorm:"column:foo_id"`
	MorphType string `gorm:"column:morph_type"`
	MorphID   uint64 `gorm:"column:morph_id"`
}

func (qrNestedParent) TableName() string { return "qr_parents" }

func (qrNestedParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Foo":   contractsorm.BelongsTo{Related: &qrNestedFoo{}, ForeignKey: "foo_id", OwnerKey: "id"},
		"Morph": contractsorm.MorphTo{Name: "morph", TypeColumn: "morph_type", IDColumn: "morph_id"},
	}
}

type qrNestedFoo struct {
	ID        uint64 `gorm:"column:id;primaryKey"`
	MorphType string `gorm:"column:morph_type"`
	MorphID   uint64 `gorm:"column:morph_id"`
}

func (qrNestedFoo) TableName() string { return "qr_foos" }

func (qrNestedFoo) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Morph": contractsorm.MorphTo{Name: "morph", TypeColumn: "morph_type", IDColumn: "morph_id"},
		"Bar":   contractsorm.HasMany{Related: &qrNestedBaz{}, ForeignKey: "foo_id"},
	}
}

type qrMorphTypeA struct {
	ID uint64 `gorm:"column:id;primaryKey"`
}

func (qrMorphTypeA) TableName() string { return "qr_type_as" }

func (qrMorphTypeA) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Baz": contractsorm.HasMany{Related: &qrNestedBaz{}, ForeignKey: "type_a_id"},
	}
}

type qrMorphTypeB struct {
	ID uint64 `gorm:"column:id;primaryKey"`
}

func (qrMorphTypeB) TableName() string { return "qr_type_bs" }

func (qrMorphTypeB) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Baz": contractsorm.HasMany{Related: &qrNestedBaz{}, ForeignKey: "type_b_id"},
	}
}

type qrNestedBaz struct {
	ID      uint64 `gorm:"column:id;primaryKey"`
	FooID   uint64 `gorm:"column:foo_id"`
	TypeAID uint64 `gorm:"column:type_a_id"`
	TypeBID uint64 `gorm:"column:type_b_id"`
	Title   string `gorm:"column:title"`
}

func (qrNestedBaz) TableName() string { return "qr_bazs" }

func (qrNestedBaz) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Bam": contractsorm.HasMany{Related: &qrNestedBam{}, ForeignKey: "baz_id"},
	}
}

type qrNestedBam struct {
	ID    uint64 `gorm:"column:id;primaryKey"`
	BazID uint64 `gorm:"column:baz_id"`
	Code  string `gorm:"column:code"`
}

func (qrNestedBam) TableName() string { return "qr_bams" }

func registerQrMorphTypes(t *testing.T) {
	t.Helper()
	morphmap.Reset()
	t.Cleanup(morphmap.Reset)
	morphmap.Register(map[string]any{
		"type_a": &qrMorphTypeA{},
		"type_b": &qrMorphTypeB{},
	})
}

func TestHasNested_MorphToDottedChainsAcrossMultipleMorphTypes(t *testing.T) {
	registerQrMorphTypes(t)

	orGroupedCb := func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.Where("title", "alpha").OrWhere("title", "beta")
	}

	cases := []struct {
		name     string
		table    string
		build    func(contractsorm.EngineQuery) contractsorm.EngineQuery
		sql      string
		bindings []any
	}{
		{
			name:  "Has morph.baz across multiple morph types",
			table: `from "qr_parents"`,
			build: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Has("Morph.Baz")
			},
			sql:      `select * from "qr_parents" where (("qr_parents"."morph_type" = ? and exists (select * from "qr_type_as" where "qr_parents"."morph_id" = "qr_type_as"."id" and exists (select * from "qr_bazs" where "qr_type_as"."id" = "qr_bazs"."type_a_id"))) or ("qr_parents"."morph_type" = ? and exists (select * from "qr_type_bs" where "qr_parents"."morph_id" = "qr_type_bs"."id" and exists (select * from "qr_bazs" where "qr_type_bs"."id" = "qr_bazs"."type_b_id"))))`,
			bindings: []any{"type_a", "type_b"},
		},
		{
			name:  "Has morph.baz.bam across multiple morph types",
			table: `from "qr_parents"`,
			build: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Has("Morph.Baz.Bam")
			},
			sql:      `select * from "qr_parents" where (("qr_parents"."morph_type" = ? and exists (select * from "qr_type_as" where "qr_parents"."morph_id" = "qr_type_as"."id" and exists (select * from "qr_bazs" where "qr_type_as"."id" = "qr_bazs"."type_a_id" and exists (select * from "qr_bams" where "qr_bazs"."id" = "qr_bams"."baz_id")))) or ("qr_parents"."morph_type" = ? and exists (select * from "qr_type_bs" where "qr_parents"."morph_id" = "qr_type_bs"."id" and exists (select * from "qr_bazs" where "qr_type_bs"."id" = "qr_bazs"."type_b_id" and exists (select * from "qr_bams" where "qr_bazs"."id" = "qr_bams"."baz_id")))))`,
			bindings: []any{"type_a", "type_b"},
		},
		{
			name:  "Has morph.baz >= 2 across multiple morph types without slice mutation bug",
			table: `from "qr_parents"`,
			build: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Has("Morph.Baz", ">=", 2)
			},
			sql:      `select * from "qr_parents" where (("qr_parents"."morph_type" = ? and exists (select * from "qr_type_as" where "qr_parents"."morph_id" = "qr_type_as"."id" and (select count(*) from "qr_bazs" where "qr_type_as"."id" = "qr_bazs"."type_a_id") >= 2)) or ("qr_parents"."morph_type" = ? and exists (select * from "qr_type_bs" where "qr_parents"."morph_id" = "qr_type_bs"."id" and (select count(*) from "qr_bazs" where "qr_type_bs"."id" = "qr_bazs"."type_b_id") >= 2)))`,
			bindings: []any{"type_a", "type_b"},
		},
		{
			name:  "Has morph.baz.bam >= 2 across multiple morph types",
			table: `from "qr_parents"`,
			build: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Has("Morph.Baz.Bam", ">=", 2)
			},
			sql:      `select * from "qr_parents" where (("qr_parents"."morph_type" = ? and exists (select * from "qr_type_as" where "qr_parents"."morph_id" = "qr_type_as"."id" and exists (select * from "qr_bazs" where "qr_type_as"."id" = "qr_bazs"."type_a_id" and (select count(*) from "qr_bams" where "qr_bazs"."id" = "qr_bams"."baz_id") >= 2))) or ("qr_parents"."morph_type" = ? and exists (select * from "qr_type_bs" where "qr_parents"."morph_id" = "qr_type_bs"."id" and exists (select * from "qr_bazs" where "qr_type_bs"."id" = "qr_bazs"."type_b_id" and (select count(*) from "qr_bams" where "qr_bazs"."id" = "qr_bams"."baz_id") >= 2))))`,
			bindings: []any{"type_a", "type_b"},
		},
		{
			name:  "DoesntHave morph.baz negates outer morph alternatives and keeps null fallback",
			table: `from "qr_parents"`,
			build: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.DoesntHave("Morph.Baz")
			},
			sql:      `select * from "qr_parents" where (("qr_parents"."morph_type" = ? and not exists (select * from "qr_type_as" where "qr_parents"."morph_id" = "qr_type_as"."id" and exists (select * from "qr_bazs" where "qr_type_as"."id" = "qr_bazs"."type_a_id"))) or ("qr_parents"."morph_type" = ? and not exists (select * from "qr_type_bs" where "qr_parents"."morph_id" = "qr_type_bs"."id" and exists (select * from "qr_bazs" where "qr_type_bs"."id" = "qr_bazs"."type_b_id"))) or "qr_parents"."morph_type" is null)`,
			bindings: []any{"type_a", "type_b"},
		},
		{
			name:  "Has foo.morph auto-discovers morph types on intermediate model",
			table: `from "qr_foos"`,
			build: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Has("Foo.Morph")
			},
			sql:      `select * from "qr_parents" where exists (select * from "qr_foos" where "qr_parents"."foo_id" = "qr_foos"."id" and (("qr_foos"."morph_type" = ? and exists (select * from "qr_type_as" where "qr_foos"."morph_id" = "qr_type_as"."id")) or ("qr_foos"."morph_type" = ? and exists (select * from "qr_type_bs" where "qr_foos"."morph_id" = "qr_type_bs"."id"))))`,
			bindings: []any{"type_a", "type_b"},
		},
		{
			name:  "DoesntHave foo.morph.baz negates outer foo while keeping inner morph positive",
			table: `from "qr_foos"`,
			build: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.DoesntHave("Foo.Morph.Baz")
			},
			sql:      `select * from "qr_parents" where not exists (select * from "qr_foos" where "qr_parents"."foo_id" = "qr_foos"."id" and (("qr_foos"."morph_type" = ? and exists (select * from "qr_type_as" where "qr_foos"."morph_id" = "qr_type_as"."id" and exists (select * from "qr_bazs" where "qr_type_as"."id" = "qr_bazs"."type_a_id"))) or ("qr_foos"."morph_type" = ? and exists (select * from "qr_type_bs" where "qr_foos"."morph_id" = "qr_type_bs"."id" and exists (select * from "qr_bazs" where "qr_type_bs"."id" = "qr_bazs"."type_b_id")))))`,
			bindings: []any{"type_a", "type_b"},
		},
		{
			name:  "WhereHas morph.baz groups OrWhere inside leaf callback per morph type",
			table: `from "qr_parents"`,
			build: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.WhereHas("Morph.Baz", orGroupedCb)
			},
			sql:      `select * from "qr_parents" where (("qr_parents"."morph_type" = ? and exists (select * from "qr_type_as" where "qr_parents"."morph_id" = "qr_type_as"."id" and exists (select * from "qr_bazs" where "qr_type_as"."id" = "qr_bazs"."type_a_id" and ("title" = ? or "title" = ?)))) or ("qr_parents"."morph_type" = ? and exists (select * from "qr_type_bs" where "qr_parents"."morph_id" = "qr_type_bs"."id" and exists (select * from "qr_bazs" where "qr_type_bs"."id" = "qr_bazs"."type_b_id" and ("title" = ? or "title" = ?)))))`,
			bindings: []any{"type_a", "alpha", "beta", "type_b", "alpha", "beta"},
		},
		{
			name:  "OrHas morph.baz preserves outer or conjunction",
			table: `from "qr_parents"`,
			build: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.Where("id", 7).OrHas("Morph.Baz")
			},
			sql:      `select * from "qr_parents" where "id" = ? or (("qr_parents"."morph_type" = ? and exists (select * from "qr_type_as" where "qr_parents"."morph_id" = "qr_type_as"."id" and exists (select * from "qr_bazs" where "qr_type_as"."id" = "qr_bazs"."type_a_id"))) or ("qr_parents"."morph_type" = ? and exists (select * from "qr_type_bs" where "qr_parents"."morph_id" = "qr_type_bs"."id" and exists (select * from "qr_bazs" where "qr_type_bs"."id" = "qr_bazs"."type_b_id"))))`,
			bindings: []any{7, "type_a", "type_b"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			q, recorder := newRecordingRelQuery(t, &qrNestedParent{})
			recorder.returnRows(tc.table, []string{"morph_type"},
				[]driver.Value{"type_a"},
				[]driver.Value{"type_b"},
			)

			built := toQuery(tc.build(q))
			for range 2 {
				sql, bindings, err := built.compileSelect()
				require.NoError(t, err)
				assert.Equal(t, tc.sql, sql)
				assert.Equal(t, tc.bindings, bindings)
			}
		})
	}
}

func TestHasNested_MalformedDottedPathsErrorEvenOnEmptyMorphTable(t *testing.T) {
	registerQrMorphTypes(t)

	malformed := []string{
		"Foo.",
		"Morph.",
		".Foo",
		"Foo..Bar",
		"Morph..Baz",
		".",
		"",
	}

	for _, path := range malformed {
		t.Run("path="+path, func(t *testing.T) {
			// No canned rows are registered on recorder, so any morph-type pluck sees an empty table.
			q, recorder := newRecordingRelQuery(t, &qrNestedParent{})
			built := toQuery(q.Has(path))

			_, _, err := built.compileSelect()
			require.Error(t, err)
			assert.True(t, errors.Is(err, errors.OrmQueryEmptyRelation), "expected OrmQueryEmptyRelation for %q, got %v", path, err)
			assert.Equal(t, 0, recorder.count(), "malformed relation path %q must fail before querying distinct morph types", path)
		})
	}

	// Contrast: a well-formed dotted morph path on an empty morph table emits Laravel's `where 0 >= ?`.
	q, _ := newRecordingRelQuery(t, &qrNestedParent{})
	sql, bindings, err := toQuery(q.Has("Morph.Baz")).compileSelect()
	require.NoError(t, err)
	assert.Equal(t, `select * from "qr_parents" where 0 >= ?`, sql)
	assert.Equal(t, []any{1}, bindings)
}
