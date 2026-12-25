package gorm

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/errors"
)

type sqAliasNode struct {
	ID       uint   `gorm:"column:id;primaryKey" db:"id"`
	ParentID *uint  `gorm:"column:parent_id" db:"parent_id"`
	Name     string `gorm:"column:name" db:"name"`
}

func (sqAliasNode) TableName() string { return "sq_nodes" }

func (sqAliasNode) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Parent": contractsorm.BelongsTo{
			Related:    &sqAliasNode{},
			ForeignKey: "parent_id",
			OwnerKey:   "id",
		},
		"Children": contractsorm.HasMany{
			Related:    &sqAliasNode{},
			ForeignKey: "parent_id",
			LocalKey:   "id",
		},
		"Friends": contractsorm.Many2Many{
			Related:         &sqAliasNode{},
			Table:           "sq_friendships",
			ForeignPivotKey: "user_id",
			RelatedPivotKey: "friend_id",
			ParentKey:       "id",
			RelatedKey:      "id",
		},
		"RootParentDirect": contractsorm.BelongsTo{
			Related:    &sqAliasNode{},
			ForeignKey: "parent_id",
			OwnerKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.WhereKey(1)
			},
		},
		"RootParentScoped": contractsorm.BelongsTo{
			Related:    &sqAliasNode{},
			ForeignKey: "parent_id",
			OwnerKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("only_root", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.WhereKey(1)
				})
			},
		},
		"InvalidOnQuery": contractsorm.HasMany{
			Related:    &sqAliasNode{},
			ForeignKey: "parent_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OrderBy("id", "invalid")
			},
		},
		"LatestBadScope": contractsorm.HasOne{
			Related:    &sqAliasNode{},
			ForeignKey: "parent_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OfMany("id", "MAX", func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.ApplyScope("bad", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
						return s.OrderBy("id", "invalid")
					})
				})
			},
		},
		"MorphItems": contractsorm.MorphMany{
			Related: &sqMorphItem{},
			Name:    "itemable",
		},
	}
}

type sqMorphItem struct {
	ID           uint   `gorm:"column:id;primaryKey" db:"id"`
	ItemableID   uint   `gorm:"column:itemable_id" db:"itemable_id"`
	ItemableType string `gorm:"column:itemable_type" db:"itemable_type"`
}

func (sqMorphItem) TableName() string { return "sq_morph_items" }

func (sqMorphItem) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Itemable": contractsorm.MorphTo{
			Name: "itemable",
		},
	}
}

// Self-relation existence and aggregate subqueries rename the inner table to laravel_reserved_N
// (Laravel's getRelationExistenceQueryForSelfRelation calls $query->getModel()->setTable($hash)).
// Shortcuts that qualify columns with the model's table — WhereKey, WhereKeyNot, Except,
// WithAttributes, WhereBelongsTo, WhereAttachedTo — must qualify with that alias rather than the
// original table name, otherwise SQL resolves the predicate against the outer row.
func TestSelfRelationSubquery_ColumnQualificationUsesSelfAlias(t *testing.T) {
	node := func() *OrmBuilder { return compiledQuery(t, &sqAliasNode{}) }
	root := &sqAliasNode{ID: 1}

	cases := []struct {
		name     string
		query    contractsorm.EngineQuery
		wantSQL  string
		wantArgs []any
	}{
		{
			name: "mounted scope WhereKey in WhereHas",
			query: node().WhereHas("Parent", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("k", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.WhereKey(1)
				})
			}),
			wantSQL:  `select * from "sq_nodes" where exists (select * from "sq_nodes" as "R" where "R"."id" = "sq_nodes"."parent_id" and "R"."id" = ?)`,
			wantArgs: []any{1},
		},
		{
			name: "mounted scope WhereKeyNot in WhereHas",
			query: node().WhereHas("Parent", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("k", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.WhereKeyNot(1)
				})
			}),
			wantSQL:  `select * from "sq_nodes" where exists (select * from "sq_nodes" as "R" where "R"."id" = "sq_nodes"."parent_id" and "R"."id" != ?)`,
			wantArgs: []any{1},
		},
		{
			name: "mounted scope nested Where closure WhereKey",
			query: node().WhereHas("Parent", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("k", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.Where(func(nested contractsorm.EngineQuery) contractsorm.EngineQuery {
						return nested.WhereKey(1)
					})
				})
			}),
			wantSQL:  `select * from "sq_nodes" where exists (select * from "sq_nodes" as "R" where "R"."id" = "sq_nodes"."parent_id" and ("R"."id" = ?))`,
			wantArgs: []any{1},
		},
		{
			name: "direct WhereKey in WhereHas callback",
			query: node().WhereHas("Parent", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.WhereKey(1)
			}),
			wantSQL:  `select * from "sq_nodes" where exists (select * from "sq_nodes" as "R" where "R"."id" = "sq_nodes"."parent_id" and "R"."id" = ?)`,
			wantArgs: []any{1},
		},
		{
			name: "mounted scope WithAttributes in WhereHas",
			query: node().WhereHas("Parent", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("k", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.WithAttributes("name", "root")
				})
			}),
			wantSQL:  `select * from "sq_nodes" where exists (select * from "sq_nodes" as "R" where "R"."id" = "sq_nodes"."parent_id" and "R"."name" = ?)`,
			wantArgs: []any{"root"},
		},
		{
			name: "direct WithAttributes in WhereHas callback",
			query: node().WhereHas("Parent", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.WithAttributes("name", "root")
			}),
			wantSQL:  `select * from "sq_nodes" where exists (select * from "sq_nodes" as "R" where "R"."id" = "sq_nodes"."parent_id" and "R"."name" = ?)`,
			wantArgs: []any{"root"},
		},
		{
			name: "WhereBelongsTo inside self WhereHas callback",
			query: node().WhereHas("Parent", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.WhereBelongsTo(root, "Parent")
			}),
			wantSQL:  `select * from "sq_nodes" where exists (select * from "sq_nodes" as "R" where "R"."id" = "sq_nodes"."parent_id" and "R"."parent_id" in (?))`,
			wantArgs: []any{uint(1)},
		},
		{
			name:     "OnQuery direct WhereKey in self WhereHas",
			query:    node().WhereHas("RootParentDirect"),
			wantSQL:  `select * from "sq_nodes" where exists (select * from "sq_nodes" as "R" where "R"."id" = "sq_nodes"."parent_id" and "R"."id" = ?)`,
			wantArgs: []any{1},
		},
		{
			name:     "OnQuery mounted scope WhereKey in self WhereHas",
			query:    node().WhereHas("RootParentScoped"),
			wantSQL:  `select * from "sq_nodes" where exists (select * from "sq_nodes" as "R" where "R"."id" = "sq_nodes"."parent_id" and "R"."id" = ?)`,
			wantArgs: []any{1},
		},
		{
			name:     "WhereAttachedTo on self Many2Many",
			query:    node().WhereAttachedTo(root, "Friends"),
			wantSQL:  `select * from "sq_nodes" where exists (select * from "sq_nodes" as "R" inner join "sq_friendships" on "R"."id" = "sq_friendships"."friend_id" where "sq_nodes"."id" = "sq_friendships"."user_id" and "R"."id" in (1))`,
			wantArgs: nil,
		},
		{
			name: "WithCount mounted scope WhereKey on self relation",
			query: node().WithCount(contractsorm.RelationCount{
				Name: "Parent",
				Callback: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
					return q.ApplyScope("k", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
						return s.WhereKey(1)
					})
				},
			}),
			wantSQL:  `select "sq_nodes".*, (select count(*) from "sq_nodes" as "R" where "R"."id" = "sq_nodes"."parent_id" and "R"."id" = ?) as "parent_count" from "sq_nodes"`,
			wantArgs: []any{1},
		},
		{
			name: "nested self WhereHas uses plain table at second level",
			query: node().WhereHas("Parent", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.WhereHas("Parent", func(gp contractsorm.EngineQuery) contractsorm.EngineQuery {
					return gp.WhereKey(1)
				})
			}),
			wantSQL:  `select * from "sq_nodes" where exists (select * from "sq_nodes" as "R" where "R"."id" = "sq_nodes"."parent_id" and exists (select * from "sq_nodes" where "R"."parent_id" = "sq_nodes"."id" and "sq_nodes"."id" = ?))`,
			wantArgs: []any{1},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			built := tc.query.(*OrmBuilder)
			sql, args, err := built.compileSelect()
			require.NoError(t, err)
			assert.Equal(t, tc.wantSQL, sacAlias.ReplaceAllString(sql, "R"))
			assert.Equal(t, tc.wantArgs, args)
		})
	}
}

// Errors raised inside subquery callbacks, mounted scopes, OnQuery, OfMany scopes, morph existence
// subqueries, and nested where closures must propagate out of statement compilation (matching
// Laravel, which throws immediately when building the subquery) without poisoning the caller's
// query handle.
func TestSubqueryAndClosureErrors_PropagateOnCompile(t *testing.T) {
	node := func() *OrmBuilder { return compiledQuery(t, &sqAliasNode{}) }
	morph := func() *OrmBuilder { return compiledQuery(t, &sqMorphItem{}) }

	cases := []struct {
		name    string
		query   contractsorm.EngineQuery
		wantErr error
	}{
		{
			name: "WithCount mounted scope OrderBy invalid",
			query: node().WithCount(contractsorm.RelationCount{
				Name: "Children",
				Callback: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
					return q.ApplyScope("bad", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
						return s.OrderBy("id", "invalid")
					})
				},
			}),
			wantErr: errors.QueryOrderDirectionInvalid,
		},
		{
			name: "WithCount direct callback OrderBy invalid",
			query: node().WithCount(contractsorm.RelationCount{
				Name: "Children",
				Callback: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
					return q.OrderBy("id", "invalid")
				},
			}),
			wantErr: errors.QueryOrderDirectionInvalid,
		},
		{
			name: "WithCount mounted scope missing nested relation",
			query: node().WithCount(contractsorm.RelationCount{
				Name: "Children",
				Callback: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
					return q.ApplyScope("bad", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
						return s.WhereHas("Nope")
					})
				},
			}),
			wantErr: errors.OrmRelationNotFound,
		},
		{
			name: "WhereHas mounted scope OrderBy invalid",
			query: node().WhereHas("Children", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("bad", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.OrderBy("id", "invalid")
				})
			}),
			wantErr: errors.QueryOrderDirectionInvalid,
		},
		{
			name: "WhereHas direct callback OrderBy invalid",
			query: node().WhereHas("Children", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.OrderBy("id", "invalid")
			}),
			wantErr: errors.QueryOrderDirectionInvalid,
		},
		{
			name: "WhereHasMorph mounted scope OrderBy invalid (MorphMany)",
			query: node().WhereHasMorph("MorphItems", []any{&sqAliasNode{}}, func(q contractsorm.EngineQuery, _ string) contractsorm.EngineQuery {
				return q.ApplyScope("bad", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.OrderBy("id", "invalid")
				})
			}),
			wantErr: errors.QueryOrderDirectionInvalid,
		},
		{
			name: "WhereHasMorph mounted scope OrderBy invalid (MorphTo)",
			query: morph().WhereHasMorph("Itemable", []any{&sqAliasNode{}}, func(q contractsorm.EngineQuery, _ string) contractsorm.EngineQuery {
				return q.ApplyScope("bad", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.OrderBy("id", "invalid")
				})
			}),
			wantErr: errors.QueryOrderDirectionInvalid,
		},
		{
			name:    "OnQuery OrderBy invalid in WhereHas",
			query:   node().WhereHas("InvalidOnQuery"),
			wantErr: errors.QueryOrderDirectionInvalid,
		},
		{
			name:    "OnQuery OrderBy invalid in WithCount",
			query:   node().WithCount("InvalidOnQuery"),
			wantErr: errors.QueryOrderDirectionInvalid,
		},
		{
			name:    "OfMany closure mounted scope OrderBy invalid",
			query:   node().WhereHas("LatestBadScope"),
			wantErr: errors.QueryOrderDirectionInvalid,
		},
		{
			name: "nested Where closure OrderBy invalid",
			query: node().Where(func(nested contractsorm.EngineQuery) contractsorm.EngineQuery {
				return nested.OrderBy("id", "invalid")
			}),
			wantErr: errors.QueryOrderDirectionInvalid,
		},
		{
			name: "nested Where closure OrderBy invalid inside WithCount scope",
			query: node().WithCount(contractsorm.RelationCount{
				Name: "Children",
				Callback: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
					return q.ApplyScope("bad", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
						return s.Where(func(nested contractsorm.EngineQuery) contractsorm.EngineQuery {
							return nested.OrderBy("id", "invalid")
						})
					})
				},
			}),
			wantErr: errors.QueryOrderDirectionInvalid,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			built := tc.query.(*OrmBuilder)
			_, _, err := built.compileSelect()
			require.Error(t, err)
			assert.ErrorIs(t, err, tc.wantErr)
		})
	}

	t.Run("deferred subquery scope error does not poison outer query conditions.err", func(t *testing.T) {
		q := node().WhereHas("Children", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.ApplyScope("bad", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
				return s.OrderBy("id", "invalid")
			})
		}).(*OrmBuilder)

		_, _, err := q.compileSelect()
		require.ErrorIs(t, err, errors.QueryOrderDirectionInvalid)
		assert.NoError(t, q.err(), "subquery compilation errors must not mutate the outer query")

		// Eager WithCount on a clone records the error on the clone without poisoning the base query.
		base := node()
		cloned := base.Clone().WithCount(contractsorm.RelationCount{
			Name: "Children",
			Callback: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.ApplyScope("bad", func(s contractsorm.EngineQuery) contractsorm.EngineQuery {
					return s.OrderBy("id", "invalid")
				})
			},
		}).(*OrmBuilder)
		_, _, err = cloned.compileSelect()
		require.ErrorIs(t, err, errors.QueryOrderDirectionInvalid)
		assert.NoError(t, base.err(), "eager WithCount error on clone must not poison base query")
	})
}
