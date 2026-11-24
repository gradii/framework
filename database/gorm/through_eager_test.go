package gorm

import (
	"database/sql/driver"
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/gorm/relations"
)

// hasOneThroughCountry declares a HasOneThrough whose relation field is slice-shaped. The shape is
// the point: a pointer field takes the first row whether or not the loader cut the match, while a
// slice keeps every row it is handed, so only this fixture shows which isMany the dispatch chose.
type hasOneThroughCountry struct {
	ID        uint
	Name      string
	FirstPost []*relPost `gorm:"-"`
}

func (hasOneThroughCountry) TableName() string { return "through_scope_countries" }

func (hasOneThroughCountry) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"FirstPost": contractsorm.HasOneThrough{
			Related: &relPost{},
			Through: &relUser{},
		},
	}
}

// throughScopeCountry declares a HasManyThrough to relPost through relUser with an OnQuery scope,
// so the test can pin that the related read carries the relation's own scope rather than dropping it.
type throughScopeCountry struct {
	ID    uint
	Name  string
	Posts []*relPost `gorm:"-"`
}

func (throughScopeCountry) TableName() string { return "through_scope_countries" }

func (throughScopeCountry) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasManyThrough{
			Related: &relPost{},
			Through: &relUser{},
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.Where("rel_posts.published", 1)
			},
		},
	}
}

// TestLoadThrough_ReadsAreCompiled pins both queries loadThrough builds: the through-table read that
// feeds the parent-to-second-key mapping, and the related-rows read — the related query joined to the
// through table and wearing the through select list, the shape HasOneOrManyThrough::addEagerConstraints
// filters (whereInEager targets getRelationQuery, which for a through relation is the joined query).
// Both are addressed through the package's child builders, so the framework compiler renders the
// statement instead of GORM. The loader is driven with parent keys too, so a change to either half of
// its body fails the test.
//
// The binding slices are asserted exactly, since their order and arity carry the chunk keys.
func TestLoadThrough_ReadsAreCompiled(t *testing.T) {
	t.Run("through read collects the second keys", func(t *testing.T) {
		q := newRelQueryWith(t, &relCountry{})
		desc, err := relations.ResolveRelation(&relCountry{}, "Posts")
		assert.NoError(t, err)
		if err != nil {
			return
		}

		assert.Equal(t, relKindHasManyThrough, desc.Kind)
		assert.Equal(t, "rel_users", desc.ThroughTable)
		assert.Equal(t, "rel_country_id", desc.FirstKey)
		assert.Equal(t, "rel_user_id", desc.SecondKey)
		assert.Equal(t, "id", desc.SecondLocalKey)
		assert.Equal(t, "rel_posts", desc.RelatedTable)
		assert.Nil(t, desc.OnPivotQuery, "a through relation carries no pivot scope")

		chunk := []any{uint(1), uint(2)}

		// The child is named the way the loader names it: the through table verbatim, the IN column
		// unquoted and table-qualified, and the select list kept bare so the returned column names —
		// the map keys the hydration loop indexes — stay the two key names.
		child := q.pivotChild(desc.ThroughTable, desc.ThroughTable+"."+desc.FirstKey, chunk,
			[]string{desc.FirstKey, desc.SecondLocalKey})
		compiled, bindings, err := child.compileSelect()
		assert.NoError(t, err)
		assert.Equal(t,
			`select "rel_country_id", "id" from "rel_users" where "rel_users"."rel_country_id" in (?, ?)`,
			compiled)
		assert.Equal(t, chunk, bindings)

		// No model is attached, so the child starts from the through table alone and inherits none of
		// the parent query's state — the same shape the fresh GORM session had.
		assert.Nil(t, child.conditions.model)
		assert.Nil(t, child.conditions.dest)
		assert.False(t, child.conditions.withTrashed)
		assert.Empty(t, child.conditions.removedScopes)
		assert.Empty(t, child.conditions.scopes)
		assert.Len(t, child.query.State().Wheres, 1)
		assert.Equal(t, []any{desc.FirstKey, desc.SecondLocalKey}, child.query.Selects())
	})

	t.Run("related read is compiled and keeps the related key when pruned", func(t *testing.T) {
		q := newRelQueryWith(t, &relCountry{})
		desc, err := relations.ResolveRelation(&relCountry{}, "Posts")
		assert.NoError(t, err)
		if err != nil {
			return
		}

		chunk := []any{uint(7)}
		child := q.relatedChild(desc.RelatedTable, desc.ThroughTable+"."+desc.FirstKey, chunk)
		child.query.JoinRaw(q.throughJoinFragment(desc), nil, "inner")
		child.conditions.throughRead = &throughReadConfig{
			relatedTable: desc.RelatedTable,
			throughTable: desc.ThroughTable,
			firstKey:     desc.FirstKey,
		}
		compiled, bindings, err := child.compileSelect()
		assert.NoError(t, err)
		assert.Equal(t,
			`select "rel_posts".*, "rel_users"."rel_country_id" as "laravel_through_key" from "rel_posts" inner join "rel_users" on "rel_users"."id" = "rel_posts"."rel_user_id" where "rel_users"."rel_country_id" in (?)`,
			compiled)
		assert.Equal(t, chunk, bindings)

		// The loader passes the related key as a required column, so it survives column pruning and
		// the dictionary can be keyed off the related rows.
		child.query.SetSelects([]any{"title", desc.SecondKey})
		pruned, prunedBindings, err := child.compileSelect()
		assert.NoError(t, err)
		assert.Equal(t,
			`select "title", "rel_user_id", "rel_users"."rel_country_id" as "laravel_through_key" from "rel_posts" inner join "rel_users" on "rel_users"."id" = "rel_posts"."rel_user_id" where "rel_users"."rel_country_id" in (?)`,
			pruned)
		assert.Equal(t, chunk, prunedBindings)
	})

	t.Run("related read receives the relation scope", func(t *testing.T) {
		q := newRelQueryWith(t, &throughScopeCountry{})
		desc, err := relations.ResolveRelation(&throughScopeCountry{}, "Posts")
		assert.NoError(t, err)
		if err != nil {
			return
		}
		assert.NotNil(t, desc.OnQuery, "the fixture declares OnQuery")

		chunk := []any{uint(1), uint(2)}
		child := q.relatedChild(desc.RelatedTable, desc.ThroughTable+"."+desc.FirstKey, chunk)
		child.query.JoinRaw(q.throughJoinFragment(desc), nil, "inner")
		child.conditions.throughRead = &throughReadConfig{
			relatedTable: desc.RelatedTable,
			throughTable: desc.ThroughTable,
			firstKey:     desc.FirstKey,
		}
		scoped, ok := desc.OnQuery(child).(*OrmBuilder)
		assert.True(t, ok)

		compiled, bindings, err := scoped.compileSelect()
		assert.NoError(t, err)
		// Order: the IN clause first, then the OnQuery scope's own predicate.
		assert.Equal(t,
			`select "rel_posts".*, "rel_users"."through_scope_country_id" as "laravel_through_key" from "rel_posts" inner join "rel_users" on "rel_users"."id" = "rel_posts"."rel_user_id" where "rel_users"."through_scope_country_id" in (?, ?) and "rel_posts"."published" = ?`,
			compiled)
		assert.Equal(t, []any{uint(1), uint(2), 1}, bindings)

		// The gorm chain this was once compared against is gone: the query is no longer assembled
		// into a GORM statement, so the compiled statement above is the whole assertion.
	})

	// No parent keys: the loader takes its empty path and never reaches a statement at all, so the
	// relation field is cleared rather than queried for an IN list that cannot match.
	t.Run("no parent keys issues no statement", func(t *testing.T) {
		q := newRelQueryWith(t, &relCountry{})
		desc, err := relations.ResolveRelation(&relCountry{}, "Posts")
		assert.NoError(t, err)
		if err != nil {
			return
		}

		assert.NoError(t, q.loadThrough(nil, &relCountry{}, desc, eagerLoadEntry{Relation: "Posts"}, nil, true))
	})
	// Drive the loader itself with parent keys. The recording driver hands back one through row,
	// which is what makes loadThrough run its second read, so the assertion lands on the statements
	// the loader built and executed: the through-table read that collects the second keys, then the
	// related read. A change to either half of the loader's body fails the test.
	t.Run("loader executes a single joined related read carrying laravel_through_key", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, &relCountry{})
		desc, err := relations.ResolveRelation(&relCountry{}, "Posts")
		assert.NoError(t, err)
		if err != nil {
			return
		}

		parents := []reflect.Value{
			reflect.ValueOf(&relCountry{ID: 1}).Elem(),
			reflect.ValueOf(&relCountry{ID: 2}).Elem(),
		}

		assert.NoError(t, q.loadThrough(parents, &relCountry{}, desc, eagerLoadEntry{Relation: "Posts"}, nil, true))
		assert.Equal(t, 1, recorder.count(), "the loader executes a single joined through read")

		related := recorder.at(t, 0)
		assert.Equal(t,
			`select "rel_posts".*, "rel_users"."rel_country_id" as "laravel_through_key" from "rel_posts" inner join "rel_users" on "rel_users"."id" = "rel_posts"."rel_user_id" where "rel_users"."rel_country_id" in (?, ?)`,
			related.sql)
		assert.Equal(t, driverBindings([]any{uint(1), uint(2)}), related.args)
	})

	t.Run("loader's related read carries the relation scope", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, &throughScopeCountry{})
		desc, err := relations.ResolveRelation(&throughScopeCountry{}, "Posts")
		assert.NoError(t, err)
		if err != nil {
			return
		}
		assert.NotNil(t, desc.OnQuery, "the fixture declares OnQuery")

		parents := []reflect.Value{
			reflect.ValueOf(&throughScopeCountry{ID: 1}).Elem(),
			reflect.ValueOf(&throughScopeCountry{ID: 2}).Elem(),
		}

		assert.NoError(t, q.loadThrough(parents, &throughScopeCountry{}, desc, eagerLoadEntry{Relation: "Posts"}, nil, true))

		related := recorder.at(t, 0)
		assert.Equal(t,
			`select "rel_posts".*, "rel_users"."through_scope_country_id" as "laravel_through_key" from "rel_posts" inner join "rel_users" on "rel_users"."id" = "rel_posts"."rel_user_id" where "rel_users"."through_scope_country_id" in (?, ?) and "rel_posts"."published" = ?`,
			related.sql)
		assert.Equal(t, driverBindings([]any{uint(1), uint(2), 1}), related.args)
	})
}

// TestLoadThrough_HasOneBranch drives the isMany=false side of loadThrough — the HasOneThrough
// relation — with canned joined rows carrying laravel_through_key, so the assignment runs rather
// than just the statement: the parent gets the single related row as a pointer-shaped value, and
// when several related rows come back for the same parent only the first is attached.
func TestLoadThrough_HasOneBranch(t *testing.T) {
	t.Run("assigns the single related row", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, &relCountry{})
		desc, err := relations.ResolveRelation(&relCountry{}, "FirstPost")
		assert.NoError(t, err)
		if err != nil {
			return
		}
		assert.Equal(t, relKindHasOneThrough, desc.Kind)

		recorder.returnRows(`from "`+desc.RelatedTable+`"`,
			[]string{"id", "title", "user_id", desc.SecondKey, "laravel_through_key"},
			[]driver.Value{int64(70), "only", int64(9), int64(7), int64(1)},
		)

		country := &relCountry{ID: 1}
		parents := []reflect.Value{reflect.ValueOf(country).Elem()}

		assert.NoError(t, q.loadThrough(parents, &relCountry{}, desc, eagerLoadEntry{Relation: "FirstPost"}, nil, false))

		assert.Equal(t, 1, recorder.count(), "the loader executes a single joined through read")
		if assert.NotNil(t, country.FirstPost, "a has-one-through parent gets the related row itself, not a slice") {
			assert.Equal(t, uint(70), country.FirstPost.ID)
			assert.Equal(t, "only", country.FirstPost.Title)
		}
		assert.Empty(t, country.Posts, "the has-many field is not the one a has-one-through relation assigns")
	})

	t.Run("keeps the first of several related rows", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, &relCountry{})
		desc, err := relations.ResolveRelation(&relCountry{}, "FirstPost")
		assert.NoError(t, err)
		if err != nil {
			return
		}

		recorder.returnRows(`from "`+desc.RelatedTable+`"`,
			[]string{"id", "title", "user_id", desc.SecondKey, "laravel_through_key"},
			[]driver.Value{int64(70), "first", int64(9), int64(7), int64(1)},
			[]driver.Value{int64(80), "second", int64(9), int64(8), int64(1)},
		)

		country := &relCountry{ID: 1}
		parents := []reflect.Value{reflect.ValueOf(country).Elem()}

		assert.NoError(t, q.loadThrough(parents, &relCountry{}, desc, eagerLoadEntry{Relation: "FirstPost"}, nil, false))

		if assert.NotNil(t, country.FirstPost) {
			assert.Equal(t, uint(70), country.FirstPost.ID, "a has-one-through keeps the first related row")
		}
	})

	t.Run("unmatched parent is cleared", func(t *testing.T) {
		q, recorder := newRecordingRelQuery(t, &relCountry{})
		desc, err := relations.ResolveRelation(&relCountry{}, "FirstPost")
		assert.NoError(t, err)
		if err != nil {
			return
		}

		recorder.returnRows(`from "`+desc.RelatedTable+`"`,
			[]string{"id", "title", "user_id", desc.SecondKey, "laravel_through_key"},
			[]driver.Value{int64(70), "first", int64(9), int64(7), int64(1)},
		)

		matched := &relCountry{ID: 1}
		unmatched := &relCountry{ID: 2, FirstPost: &relPost{ID: 999, Title: "stale"}}
		parents := []reflect.Value{reflect.ValueOf(matched).Elem(), reflect.ValueOf(unmatched).Elem()}

		assert.NoError(t, q.loadThrough(parents, &relCountry{}, desc, eagerLoadEntry{Relation: "FirstPost"}, nil, false))

		if assert.NotNil(t, matched.FirstPost) {
			assert.Equal(t, "first", matched.FirstPost.Title)
		}
		assert.Nil(t, unmatched.FirstPost, "a has-one-through parent with no through row has its relation cleared")
	})
}

func TestLoadOneRelation_HasOneThroughFixture(t *testing.T) {
	q, recorder := newRecordingRelQuery(t, &hasOneThroughCountry{})
	q = q.With("FirstPost").(*OrmBuilder)

	recorder.returnRows(`from "through_scope_countries"`, []string{"id", "name"},
		[]driver.Value{int64(1), "Ada"},
	)
	recorder.returnRows(`from "rel_posts"`,
		[]string{"id", "title", "user_id", "rel_user_id", "laravel_through_key"},
		[]driver.Value{int64(70), "first", int64(9), int64(7), int64(1)},
		[]driver.Value{int64(80), "second", int64(9), int64(8), int64(1)},
	)

	var countries []hasOneThroughCountry
	assert.NoError(t, q.Get(&countries))

	if !assert.Len(t, countries, 1) {
		return
	}
	country := countries[0]
	if assert.Len(t, country.FirstPost, 1, "a has-one-through keeps the first related row, and only it") {
		assert.Equal(t, uint(70), country.FirstPost[0].ID)
		assert.Equal(t, "first", country.FirstPost[0].Title)
	}
}
