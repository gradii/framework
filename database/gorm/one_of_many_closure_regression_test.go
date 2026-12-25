package gorm

import (
	"testing"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/errors"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// These regressions pin the OfMany closure review findings. SQL and bindings follow
// Illuminate Database v12.55.1 on SQLite; the matching execution tests live in
// tests/database/orm_relation/one_of_many_closure_regression_test.go.
type ofmClosureRegressionUser struct {
	ID uint
}

func (ofmClosureRegressionUser) TableName() string { return "u" }

func (ofmClosureRegressionUser) Relations() map[string]contractsorm.Relation {
	hasOne := func(constraint func(contractsorm.EngineQuery) contractsorm.EngineQuery) contractsorm.HasOne {
		return contractsorm.HasOne{
			Related: &ofmcPost{}, ForeignKey: "u_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OfMany("id", "max", constraint)
			},
		}
	}
	countCandidates := func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.SelectRaw("count(*) + ? as candidate_count", 10).
			Having("candidate_count > ?", 11).
			OrderBy("candidate_count", "desc")
	}
	countFilteredComments := func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.SelectRaw("? as closure_marker", 9).
			WithCount(contractsorm.RelationCount{
				Name: "Cms", Alias: "filtered_count",
				Callback: func(comments contractsorm.EngineQuery) contractsorm.EngineQuery {
					return comments.Where("cm.id", ">", 10)
				},
			}).Having("filtered_count > ?", 0)
	}

	return map[string]contractsorm.Relation{
		"Missing": hasOne(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.WhereHas("MissingRelation")
		}),
		"Invalid": hasOne(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.OfMany("id", "count")
		}),
		"Key": hasOne(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.WhereKey(uint(1))
		}),
		"Having": hasOne(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Having("max(p.id) > ?", 10)
		}),
		"ZeroLimit": hasOne(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Limit(0)
		}),
		"BuilderError": hasOne(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Having("p.id", ">", nil)
		}),
		"SelectHaving": hasOne(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.SelectRaw("count(*) as candidate_count").Having("candidate_count > ?", 1)
		}),
		"SelectHavingBound": hasOne(countCandidates),
		"SelectHavingMulti": contractsorm.HasOne{
			Related: &ofmcPost{}, ForeignKey: "u_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OfManyColumns([]contractsorm.OfManyColumn{
					{Column: "published_at", Aggregate: "max"},
					{Column: "id", Aggregate: "max"},
				}, countCandidates)
			},
		},
		"DeferredCount": hasOne(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.WithCount("Cms").Having("cms_count > ?", 0)
		}),
		"DeferredExists": hasOne(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.WithExists("Cms").Having("cms_exists = ?", true)
		}),
		"DeferredBoundCount": hasOne(countFilteredComments),
		"DeferredMultiCount": contractsorm.HasOne{
			Related: &ofmcPost{}, ForeignKey: "u_id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OfManyColumns([]contractsorm.OfManyColumn{
					{Column: "published_at", Aggregate: "max"},
					{Column: "id", Aggregate: "max"},
				}, countFilteredComments)
			},
		},
		"DeferredMissing": hasOne(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.WithCount("MissingRelation")
		}),
		"Through": contractsorm.HasOneThrough{
			Related: &ofmClosureRegressionPrice{}, Through: &ofmClosureRegressionMiddle{},
			FirstKey: "u_id", SecondKey: "mid_id", LocalKey: "id", SecondLocalKey: "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OfManyColumns([]contractsorm.OfManyColumn{
					{Column: "published_at", Aggregate: "max"},
					{Column: "id", Aggregate: "max"},
				}, func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.RemoveScope(contractsorm.SoftDeletableHasManyThrough)
				})
			},
		},
	}
}

type ofmClosureRegressionMiddle struct {
	ID  uint
	UID uint `gorm:"column:u_id"`
	databaseorm.SoftDeletes
}

func (ofmClosureRegressionMiddle) TableName() string { return "mid" }

type ofmClosureRegressionPrice struct {
	ID          uint
	MiddleID    uint `gorm:"column:mid_id"`
	PublishedAt int
	databaseorm.SoftDeletes
}

func (ofmClosureRegressionPrice) TableName() string { return "p" }

// Exercise statement compilation through the public relationship APIs, not just
// oneOfManyJoin: callers must not discard its error and compile a plain relation.
func TestOfManyClosureRegression_ErrorPropagation(t *testing.T) {
	paths := []struct {
		name  string
		build func(contractsorm.EngineQuery, string) contractsorm.EngineQuery
	}{
		{"WhereHas", func(q contractsorm.EngineQuery, relation string) contractsorm.EngineQuery {
			return q.WhereHas(relation)
		}},
		{"WithCount", func(q contractsorm.EngineQuery, relation string) contractsorm.EngineQuery {
			return q.WithCount(relation)
		}},
		{"WithExists", func(q contractsorm.EngineQuery, relation string) contractsorm.EngineQuery {
			return q.WithExists(relation)
		}},
	}
	for _, failure := range []struct {
		relation string
		wantErr  error
		message  string
	}{
		{"Missing", errors.OrmRelationNotFound, "MissingRelation"},
		{"Invalid", errors.OrmRelationInvalidOfManyAggregate, "Invalid aggregate [count]"},
	} {
		for _, path := range paths {
			t.Run(failure.relation+"/"+path.name, func(t *testing.T) {
				built, ok := ormBuilderOf(path.build(newRelQueryWith(t, &ofmClosureRegressionUser{}), failure.relation))
				require.True(t, ok)

				for attempt := range 2 {
					statement, bindings, err := built.compileSelect()
					require.Error(t, err, "compile %d silently accepted the closure: SQL=%s bindings=%v", attempt+1, statement, bindings)
					assert.True(t, errors.Is(err, failure.wantErr), "unexpected error: %v", err)
					assert.ErrorContains(t, err, failure.message)
					assert.Empty(t, statement)
					assert.Empty(t, bindings)
				}
			})
		}
	}
}

func ofmClosureRegressionRead(t *testing.T, relation string, dest any) *OrmBuilder {
	t.Helper()

	query := newRelQueryWith(t, &ofmClosureRegressionUser{})
	built, ok := ormBuilderOf(query.Related(&ofmClosureRegressionUser{ID: 7}, relation))
	require.True(t, ok)

	return built.forTarget(dest)
}

func assertOfmClosureRegressionSQL(t *testing.T, built *OrmBuilder, wantSQL string, wantBindings []any) {
	t.Helper()

	// Reusing the same relation must preserve the closure's clauses and bindings.
	for attempt := range 2 {
		statement, bindings, err := built.compileSelect()
		require.NoError(t, err, "compile %d", attempt+1)
		assert.Equal(t, wantSQL, statement, "compile %d", attempt+1)
		assert.Equal(t, wantBindings, bindings, "compile %d", attempt+1)
	}
}

func TestOfManyClosureRegression_ModelContext(t *testing.T) {
	built := ofmClosureRegressionRead(t, "Key", &[]ofmcPost{})

	// ofMany(['id' => 'max'], fn ($q) => $q->whereKey(1)): the key belongs
	// to p, not to the outer u model, and must be qualified before joining.
	assertOfmClosureRegressionSQL(t, built,
		`select "p".* from "p" inner join (select max("p"."id") as "id_aggregate", "p"."u_id" from "p" where "p"."id" = ? and "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null group by "p"."u_id") as "key" on "key"."id_aggregate" = "p"."id" and "key"."u_id" = "p"."u_id" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null`,
		[]any{uint(1), uint(7), uint(7)},
	)
}

func TestOfManyClosureRegression_AggregateClauses(t *testing.T) {
	for _, test := range []struct {
		relation string
		sql      string
		bindings []any
	}{
		{
			// ofMany(['id' => 'max'], fn ($q) => $q->havingRaw('max(p.id) > ?', [10])).
			relation: "Having",
			sql:      `select "p".* from "p" inner join (select max("p"."id") as "id_aggregate", "p"."u_id" from "p" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null group by "p"."u_id" having max(p.id) > ?) as "having" on "having"."id_aggregate" = "p"."id" and "having"."u_id" = "p"."u_id" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null`,
			bindings: []any{uint(7), 10, uint(7)},
		},
		{
			// ofMany(['id' => 'max'], fn ($q) => $q->limit(0)).
			relation: "ZeroLimit",
			sql:      `select "p".* from "p" inner join (select max("p"."id") as "id_aggregate", "p"."u_id" from "p" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null group by "p"."u_id" limit 0) as "zero_limit" on "zero_limit"."id_aggregate" = "p"."id" and "zero_limit"."u_id" = "p"."u_id" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null`,
			bindings: []any{uint(7), uint(7)},
		},
	} {
		t.Run(test.relation, func(t *testing.T) {
			built := ofmClosureRegressionRead(t, test.relation, &[]ofmcPost{})
			assertOfmClosureRegressionSQL(t, built, test.sql, test.bindings)
		})
	}
}

func TestOfManyClosureRegression_ThroughScopeRemoval(t *testing.T) {
	built := ofmClosureRegressionRead(t, "Through", &[]ofmClosureRegressionPrice{})

	// ofMany(['published_at' => 'max', 'id' => 'max'], fn ($q) =>
	//     $q->withoutGlobalScope('SoftDeletableHasManyThrough')).
	// Laravel reinstalls the through scope when it reapplies constraints to the
	// innermost subquery. The id tie-breaker honors the removal; the outer relation
	// still excludes deleted intermediates. Removing it from every level is wrong too.
	assertOfmClosureRegressionSQL(t, built,
		`select "p".*, "mid"."u_id" as "laravel_through_key" from "p" inner join "mid" on "mid"."id" = "p"."mid_id" inner join (select max("p"."id") as "id_aggregate", min("p"."published_at") as "published_at_aggregate", "mid"."u_id" from "p" inner join "mid" on "mid"."id" = "p"."mid_id" inner join (select max("p"."published_at") as "published_at_aggregate", "mid"."u_id" from "p" inner join "mid" on "mid"."id" = "p"."mid_id" where "mid"."u_id" = ? and "p"."deleted_at" is null and "mid"."deleted_at" is null group by "mid"."u_id") as "through" on "through"."published_at_aggregate" = "p"."published_at" and "through"."u_id" = "mid"."u_id" where "p"."deleted_at" is null group by "mid"."u_id") as "through" on "through"."id_aggregate" = "p"."id" and "through"."published_at_aggregate" = "p"."published_at" and "through"."u_id" = "mid"."u_id" where "mid"."u_id" = ? and "p"."deleted_at" is null and "mid"."deleted_at" is null`,
		[]any{uint(7), uint(7)},
	)
}

// HAVING validation belongs to the underlying query builder. Its error must reach
// the caller just like the ORM-level errors covered by ErrorPropagation above.
func TestOfManyClosureRegression_QueryBuilderError(t *testing.T) {
	for _, path := range []struct {
		name  string
		build func(contractsorm.EngineQuery) contractsorm.EngineQuery
	}{
		{"Plain", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Model(&ofmcPost{}).Having("p.id", ">", nil)
		}},
		{"Related", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Related(&ofmClosureRegressionUser{ID: 7}, "BuilderError")
		}},
		{"WhereHas", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.WhereHas("BuilderError")
		}},
		{"WithCount", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.WithCount("BuilderError")
		}},
		{"WithExists", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.WithExists("BuilderError")
		}},
	} {
		t.Run(path.name, func(t *testing.T) {
			built, ok := ormBuilderOf(path.build(newRelQueryWith(t, &ofmClosureRegressionUser{})))
			require.True(t, ok)

			for attempt := range 2 {
				statement, bindings, err := built.compileSelect()
				require.Error(t, err, "compile %d accepted invalid HAVING: SQL=%s bindings=%v", attempt+1, statement, bindings)
				assert.True(t, errors.Is(err, errors.QueryIllegalOperatorAndValue), "unexpected error: %v", err)
				assert.Empty(t, statement)
				assert.Empty(t, bindings)
			}
		})
	}
}

func TestOfManyClosureRegression_SelectClauses(t *testing.T) {
	// Laravel's closure appends these expressions to the aggregate's select list.
	// The HAVING and ORDER BY aliases must resolve inside the same subquery, and
	// select bindings precede join/where/having bindings at each aggregate level.
	for _, test := range []struct {
		relation string
		sql      string
		bindings []any
	}{
		{
			relation: "SelectHaving",
			sql:      `select "p".* from "p" inner join (select max("p"."id") as "id_aggregate", "p"."u_id", count(*) as candidate_count from "p" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null group by "p"."u_id" having candidate_count > ?) as "select_having" on "select_having"."id_aggregate" = "p"."id" and "select_having"."u_id" = "p"."u_id" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null`,
			bindings: []any{uint(7), 1, uint(7)},
		},
		{
			relation: "SelectHavingBound",
			sql:      `select "p".* from "p" inner join (select max("p"."id") as "id_aggregate", "p"."u_id", count(*) + ? as candidate_count from "p" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null group by "p"."u_id" having candidate_count > ? order by "candidate_count" desc) as "select_having_bound" on "select_having_bound"."id_aggregate" = "p"."id" and "select_having_bound"."u_id" = "p"."u_id" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null`,
			bindings: []any{10, uint(7), 11, uint(7)},
		},
		{
			relation: "SelectHavingMulti",
			sql:      `select "p".* from "p" inner join (select max("p"."id") as "id_aggregate", min("p"."published_at") as "published_at_aggregate", "p"."u_id", count(*) + ? as candidate_count from "p" inner join (select max("p"."published_at") as "published_at_aggregate", "p"."u_id", count(*) + ? as candidate_count from "p" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null group by "p"."u_id" having candidate_count > ? order by "candidate_count" desc) as "select_having_multi" on "select_having_multi"."published_at_aggregate" = "p"."published_at" and "select_having_multi"."u_id" = "p"."u_id" where "p"."deleted_at" is null group by "p"."u_id" having candidate_count > ? order by "candidate_count" desc) as "select_having_multi" on "select_having_multi"."id_aggregate" = "p"."id" and "select_having_multi"."published_at_aggregate" = "p"."published_at" and "select_having_multi"."u_id" = "p"."u_id" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null`,
			bindings: []any{10, 10, uint(7), 11, 11, uint(7)},
		},
	} {
		t.Run(test.relation, func(t *testing.T) {
			built := ofmClosureRegressionRead(t, test.relation, &[]ofmcPost{})
			assertOfmClosureRegressionSQL(t, built, test.sql, test.bindings)
		})
	}
}

func TestOfManyClosureRegression_DeferredSelectAggregates(t *testing.T) {
	// WithCount/WithExists are eager ORM aggregate sub-select expressions appended onto
	// the aggregate subquery's seeded select list without injecting a second p.* selection.
	// These statements and bindings match Illuminate Database v12.55.1 on SQLite.
	for _, test := range []struct {
		relation string
		sql      string
		bindings []any
	}{
		{
			relation: "DeferredCount",
			sql:      `select "p".* from "p" inner join (select max("p"."id") as "id_aggregate", "p"."u_id", (select count(*) from "cm" where "p"."id" = "cm"."p_id") as "cms_count" from "p" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null group by "p"."u_id" having cms_count > ?) as "deferred_count" on "deferred_count"."id_aggregate" = "p"."id" and "deferred_count"."u_id" = "p"."u_id" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null`,
			bindings: []any{uint(7), 0, uint(7)},
		},
		{
			relation: "DeferredExists",
			sql:      `select "p".* from "p" inner join (select max("p"."id") as "id_aggregate", "p"."u_id", exists(select * from "cm" where "p"."id" = "cm"."p_id") as "cms_exists" from "p" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null group by "p"."u_id" having cms_exists = ?) as "deferred_exists" on "deferred_exists"."id_aggregate" = "p"."id" and "deferred_exists"."u_id" = "p"."u_id" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null`,
			bindings: []any{uint(7), true, uint(7)},
		},
		{
			// Keep a pre-existing SelectRaw and bind the count callback's predicate
			// before the aggregate's where/having and the outer relation's key.
			relation: "DeferredBoundCount",
			sql:      `select "p".* from "p" inner join (select max("p"."id") as "id_aggregate", "p"."u_id", ? as closure_marker, (select count(*) from "cm" where "p"."id" = "cm"."p_id" and "cm"."id" > ?) as "filtered_count" from "p" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null group by "p"."u_id" having filtered_count > ?) as "deferred_bound_count" on "deferred_bound_count"."id_aggregate" = "p"."id" and "deferred_bound_count"."u_id" = "p"."u_id" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null`,
			bindings: []any{9, 10, uint(7), 0, uint(7)},
		},
		{
			// Both aggregate levels need their own correlated count and bindings.
			relation: "DeferredMultiCount",
			sql:      `select "p".* from "p" inner join (select max("p"."id") as "id_aggregate", min("p"."published_at") as "published_at_aggregate", "p"."u_id", ? as closure_marker, (select count(*) from "cm" where "p"."id" = "cm"."p_id" and "cm"."id" > ?) as "filtered_count" from "p" inner join (select max("p"."published_at") as "published_at_aggregate", "p"."u_id", ? as closure_marker, (select count(*) from "cm" where "p"."id" = "cm"."p_id" and "cm"."id" > ?) as "filtered_count" from "p" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null group by "p"."u_id" having filtered_count > ?) as "deferred_multi_count" on "deferred_multi_count"."published_at_aggregate" = "p"."published_at" and "deferred_multi_count"."u_id" = "p"."u_id" where "p"."deleted_at" is null group by "p"."u_id" having filtered_count > ?) as "deferred_multi_count" on "deferred_multi_count"."id_aggregate" = "p"."id" and "deferred_multi_count"."published_at_aggregate" = "p"."published_at" and "deferred_multi_count"."u_id" = "p"."u_id" where "p"."u_id" = ? and "p"."u_id" is not null and "p"."deleted_at" is null`,
			bindings: []any{9, 10, 9, 10, uint(7), 0, 0, uint(7)},
		},
	} {
		t.Run(test.relation, func(t *testing.T) {
			built := ofmClosureRegressionRead(t, test.relation, &[]ofmcPost{})
			assertOfmClosureRegressionSQL(t, built, test.sql, test.bindings)
		})
	}
}

func TestOfManyClosureRegression_DeferredSelectErrors(t *testing.T) {
	for _, path := range []struct {
		name  string
		build func(contractsorm.EngineQuery) contractsorm.EngineQuery
	}{
		{"Plain", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Model(&ofmcPost{}).WithCount("MissingRelation")
		}},
		{"Related", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Related(&ofmClosureRegressionUser{ID: 7}, "DeferredMissing")
		}},
		{"WhereHas", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.WhereHas("DeferredMissing")
		}},
		{"WithCount", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.WithCount("DeferredMissing")
		}},
		{"WithExists", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.WithExists("DeferredMissing")
		}},
	} {
		t.Run(path.name, func(t *testing.T) {
			built, ok := ormBuilderOf(path.build(newRelQueryWith(t, &ofmClosureRegressionUser{})))
			require.True(t, ok)

			for attempt := range 2 {
				statement, bindings, err := built.compileSelect()
				require.Error(t, err, "compile %d ignored a missing relation in WithCount: SQL=%s bindings=%v", attempt+1, statement, bindings)
				assert.True(t, errors.Is(err, errors.OrmRelationNotFound), "unexpected error: %v", err)
				assert.ErrorContains(t, err, "MissingRelation")
				assert.Empty(t, statement)
				assert.Empty(t, bindings)
			}
		})
	}
}
