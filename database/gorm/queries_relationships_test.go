package gorm

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/errors"
)

// newRelQuery builds an OrmBuilder backed by a stub gorm.DB. The DB is non-functional but is enough for
// the queueing methods (Has / WhereHas / WithCount / With / ...) which only mutate the
// Conditions value and never execute SQL.
func newRelQuery(t *testing.T) *OrmBuilder {
	t.Helper()
	db := stubWriter(t)
	conditions := Conditions{}
	return newDialectQuery(context.Background(), nil, contractsdatabase.Config{}, db, nil, nil, nil, nil, &conditions, nil)
}

func toQuery(q contractsorm.Query) *OrmBuilder {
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
	cb := contractsorm.RelationCallback(func(query contractsorm.Query) contractsorm.Query { return query })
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
	cb := contractsorm.RelationCallback(func(q contractsorm.Query) contractsorm.Query { return q })
	tests := []struct {
		name        string
		invoke      func(*OrmBuilder) contractsorm.Query
		conjunction string
		operator    string
	}{
		{"WhereHas", func(q *OrmBuilder) contractsorm.Query { return q.WhereHas("Books", cb) }, "and", ">="},
		{"OrWhereHas", func(q *OrmBuilder) contractsorm.Query { return q.OrWhereHas("Books", cb) }, "or", ">="},
		{"WhereDoesntHave", func(q *OrmBuilder) contractsorm.Query { return q.WhereDoesntHave("Books", cb) }, "and", "<"},
		{"OrWhereDoesntHave", func(q *OrmBuilder) contractsorm.Query { return q.OrWhereDoesntHave("Books", cb) }, "or", "<"},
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
	assert.Error(t, got.conditions.err)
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
	mcb := contractsorm.MorphRelationCallback(func(q contractsorm.Query, _ string) contractsorm.Query { return q })
	tests := []struct {
		name        string
		invoke      func(*OrmBuilder) contractsorm.Query
		conjunction string
		operator    string
	}{
		{"OrHasMorph", func(q *OrmBuilder) contractsorm.Query { return q.OrHasMorph("X", []any{&relUser{}}) }, "or", ">="},
		{"DoesntHaveMorph", func(q *OrmBuilder) contractsorm.Query { return q.DoesntHaveMorph("X", []any{&relUser{}}) }, "and", "<"},
		{"OrDoesntHaveMorph", func(q *OrmBuilder) contractsorm.Query { return q.OrDoesntHaveMorph("X", []any{&relUser{}}) }, "or", "<"},
		{"WhereHasMorph", func(q *OrmBuilder) contractsorm.Query { return q.WhereHasMorph("X", []any{&relUser{}}, mcb) }, "and", ">="},
		{"OrWhereHasMorph", func(q *OrmBuilder) contractsorm.Query { return q.OrWhereHasMorph("X", []any{&relUser{}}, mcb) }, "or", ">="},
		{"WhereDoesntHaveMorph", func(q *OrmBuilder) contractsorm.Query { return q.WhereDoesntHaveMorph("X", []any{&relUser{}}) }, "and", "<"},
		{"OrWhereDoesntHaveMorph", func(q *OrmBuilder) contractsorm.Query { return q.OrWhereDoesntHaveMorph("X", []any{&relUser{}}) }, "or", "<"},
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
	q := newRelQuery(t)
	got := toQuery(q.HasMorph("X", nil))
	assert.True(t, errors.Is(got.conditions.err, errors.OrmRelationMorphTypesEmpty))
}

func TestHasMorphInvalidArgError(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.HasMorph("X", []any{&relUser{}}, 3.14))
	assert.Error(t, got.conditions.err)
}

// --- Aggregate / WithCount / WithExists eager sub-selects ------------------

func TestWithAggregate(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	got := toQuery(q.WithAggregate("Books", "id", "max"))
	assert.NoError(t, got.conditions.err)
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
	assert.True(t, errors.Is(got.conditions.err, errors.OrmQueryEmptyRelation))
	assert.Empty(t, got.query.State().Columns)
}

func TestWithAggregateInvalidFn(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.WithAggregate("Books", "*", "median"))
	assert.True(t, errors.Is(got.conditions.err, errors.OrmRelationInvalidAggregate))
}

func TestWithAggregateInvalidArg(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.WithAggregate("Books", "*", "count", 3.14))
	assert.True(t, errors.Is(got.conditions.err, errors.OrmRelationInvalidArgument))
}

func TestWithCountStringAndStruct(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	cb := contractsorm.RelationCallback(func(q contractsorm.Query) contractsorm.Query { return q.Where("name", "admin") })
	got := toQuery(q.WithCount("Books", contractsorm.RelationCount{Name: "Roles", Alias: "rcount", Callback: cb}))
	assert.NoError(t, got.conditions.err)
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
	assert.True(t, errors.Is(got.conditions.err, errors.OrmRelationInvalidArgument))
}

func TestWithMaxMinSumAvg(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	got := toQuery(q.WithMax("Books", "id"))
	got = toQuery(got.WithMin("Books", "id"))
	got = toQuery(got.WithSum("Books", "id"))
	got = toQuery(got.WithAvg("Books", "id"))
	assert.NoError(t, got.conditions.err)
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
	assert.NoError(t, got.conditions.err)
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
	assert.Len(t, got.conditions.eagerLoad, 2)
	assert.Equal(t, "Books", got.conditions.eagerLoad[0].Relation)
	assert.Equal(t, "Roles", got.conditions.eagerLoad[1].Relation)
}

func TestWithInvalidArg(t *testing.T) {
	q := newRelQuery(t)
	got := toQuery(q.With(3.14))
	assert.True(t, errors.Is(got.conditions.err, errors.OrmEagerLoadInvalidArgument))
}

func TestWithout(t *testing.T) {
	q := newRelQuery(t)
	q1 := toQuery(q.With("Books", "Roles", "Logo"))
	q2 := toQuery(q1.Without("Roles"))
	assert.Len(t, q2.conditions.eagerLoad, 2)
	for _, e := range q2.conditions.eagerLoad {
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
	assert.Len(t, q2.conditions.eagerLoad, 1)
	assert.Equal(t, "Logo", q2.conditions.eagerLoad[0].Relation)
}

// --- Pure helpers ---------------------------------------------------------

func TestParseRelationArgsAllShapes(t *testing.T) {
	cb := contractsorm.RelationCallback(func(q contractsorm.Query) contractsorm.Query { return q })
	cases := []struct {
		name  string
		args  []any
		op    string
		count int
		hasCb bool
	}{
		{"empty", nil, ">=", 1, false},
		{"callback", []any{cb}, ">=", 1, true},
		{"callback as func", []any{func(q contractsorm.Query) contractsorm.Query { return q }}, ">=", 1, true},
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
	cb := contractsorm.RelationCallback(func(q contractsorm.Query) contractsorm.Query { return q })
	mcb := contractsorm.MorphRelationCallback(func(q contractsorm.Query, _ string) contractsorm.Query { return q })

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

	gotCb, gotMcb, _, _, err = parseMorphRelationArgs([]any{func(q contractsorm.Query, _ string) contractsorm.Query { return q }})
	assert.NoError(t, err)
	assert.Nil(t, gotCb)
	assert.NotNil(t, gotMcb)

	gotCb, _, _, _, err = parseMorphRelationArgs([]any{func(q contractsorm.Query) contractsorm.Query { return q }})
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
	q.conditions.model = &relUser{}
	assert.NotNil(t, q.parentModel())

	q2 := newRelQuery(t)
	q2.conditions.dest = &[]relUser{}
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
	assert.Nil(t, fresh.conditions.model)
	assert.Nil(t, fresh.conditions.dest)
}
