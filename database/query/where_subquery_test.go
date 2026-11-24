package query

import (
	"database/sql/driver"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/database/query/grammars"
	"github.com/gradii/framework/errors"
)

func TestWhereSub_ClosureReturningReplacementBuilder(t *testing.T) {
	replacement := newTestBuilder().Select("user_id").From("orders", "").Where("total", ">", 100)

	b := newTestBuilder().Select("*").From("users", "").
		Where("id", "=", func(*Builder) *Builder {
			return replacement
		})

	require.NoError(t, b.Error())
	sql, bindings := b.ToSelectSQL()
	assert.Equal(t, `select * from "users" where "id" = (select "user_id" from "orders" where "total" > ?)`, sql)
	assert.Equal(t, []any{100}, bindings)
}

func TestWhereIn_ClosureReturningReplacementBuilder(t *testing.T) {
	replacement := newTestBuilder().Select("user_id").From("orders", "").Where("status", "paid")

	b := newTestBuilder().Select("*").From("users", "").
		WhereIn("id", func(*Builder) *Builder {
			return replacement
		}, core.BooleanAnd, false)

	require.NoError(t, b.Error())
	sql, bindings := b.ToSelectSQL()
	assert.Equal(t, `select * from "users" where "id" in (select "user_id" from "orders" where "status" = ?)`, sql)
	assert.Equal(t, []any{"paid"}, bindings)
}

func TestWhereExists_ClosureReturningReplacementBuilder(t *testing.T) {
	replacement := newTestBuilder().Select(Raw("1")).From("orders", "").Where("status", "paid")

	b := newTestBuilder().Select("*").From("users", "").
		WhereExists(func(*Builder) *Builder {
			return replacement
		}, core.BooleanAnd, false)

	require.NoError(t, b.Error())
	sql, bindings := b.ToSelectSQL()
	assert.Equal(t, `select * from "users" where exists (select 1 from "orders" where "status" = ?)`, sql)
	assert.Equal(t, []any{"paid"}, bindings)
}

func TestSubquery_ErrorPropagation(t *testing.T) {
	t.Run("WhereSub closure error", func(t *testing.T) {
		b := newTestBuilder().Select("*").From("users", "").
			Where("id", "=", func(sub *Builder) *Builder {
				return sub.Select("id").From("orders", "").Where("x", ">", nil)
			})
		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QueryIllegalOperatorAndValue)
		assert.Empty(t, b.State().Wheres)
	})

	t.Run("WhereSub builder error", func(t *testing.T) {
		bad := newTestBuilder().Select("id").From("orders", "").Where("x", ">", nil)
		b := newTestBuilder().Select("*").From("users", "").Where("id", "=", bad)
		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QueryIllegalOperatorAndValue)
		assert.Empty(t, b.State().Wheres)
	})

	t.Run("WhereSub beforeQuery callback error", func(t *testing.T) {
		bad := newTestBuilder().Select("id").From("orders", "").BeforeQuery(func(sub *Builder) *Builder {
			return sub.OrderBy("id", "invalid")
		})
		b := newTestBuilder().Select("*").From("users", "").Where("id", "=", bad)
		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QueryOrderDirectionInvalid)
		assert.True(t, bad.HasBeforeQueryCallbacks(), "passed builder must remain unmutated")
	})

	t.Run("WhereIn closure error", func(t *testing.T) {
		b := newTestBuilder().Select("*").From("users", "").
			WhereIn("id", func(sub *Builder) *Builder {
				return sub.Select("id").From("orders", "").OrderBy("id", "invalid")
			}, core.BooleanAnd, false)
		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QueryOrderDirectionInvalid)
		assert.Empty(t, b.State().Wheres)
	})

	t.Run("WhereIn builder error", func(t *testing.T) {
		bad := newTestBuilder().Select("id").From("orders", "").OrderBy("id", "invalid")
		b := newTestBuilder().Select("*").From("users", "").WhereIn("id", bad, core.BooleanAnd, false)
		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QueryOrderDirectionInvalid)
		assert.Empty(t, b.State().Wheres)
	})

	t.Run("WhereExists closure error", func(t *testing.T) {
		b := newTestBuilder().Select("*").From("users", "").
			WhereExists(func(sub *Builder) *Builder {
				return sub.Select(Raw("1")).From("orders", "").Where("x", ">", nil)
			}, core.BooleanAnd, false)
		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QueryIllegalOperatorAndValue)
		assert.Empty(t, b.State().Wheres)
	})

	t.Run("WhereExists builder error", func(t *testing.T) {
		bad := newTestBuilder().Select(Raw("1")).From("orders", "").Where("x", ">", nil)
		b := newTestBuilder().Select("*").From("users", "").WhereExists(bad, core.BooleanAnd, false)
		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QueryIllegalOperatorAndValue)
		assert.Empty(t, b.State().Wheres)
	})

	t.Run("WhereNested propagates inner error", func(t *testing.T) {
		b := newTestBuilder().Select("*").From("users", "").
			WhereAll([]any{"a", "b"}, "=", func(sub *Builder) *Builder {
				return sub.Select("id").From("orders", "").Where("x", ">", nil)
			}, core.BooleanAnd)
		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QueryIllegalOperatorAndValue)
	})
}

func TestSubquery_PassedBuilderUnmutatedWithBeforeQueryCallbacks(t *testing.T) {
	newSubWithCallback := func() *Builder {
		return newTestBuilder().Select("user_id").From("orders", "").
			BeforeQuery(func(q *Builder) *Builder {
				return q.Where("active", true)
			})
	}

	t.Run("WhereSub", func(t *testing.T) {
		sub := newSubWithCallback()
		b1 := newTestBuilder().Select("*").From("users", "").Where("id", "=", sub)
		require.NoError(t, b1.Error())
		assert.True(t, sub.HasBeforeQueryCallbacks(), "beforeQuery callback must not be drained from passed builder")
		assert.Empty(t, sub.State().Wheres, "wheres must not be mutated on passed builder")
		assert.Empty(t, sub.GetBindings(), "bindings must not be mutated on passed builder")

		sql1, bindings1 := b1.ToSelectSQL()
		assert.Equal(t, `select * from "users" where "id" = (select "user_id" from "orders" where "active" = ?)`, sql1)
		assert.Equal(t, []any{true}, bindings1)

		// Reusing the same passed builder a second time must produce identical SQL and bindings.
		b2 := newTestBuilder().Select("*").From("users", "").Where("id", "=", sub)
		require.NoError(t, b2.Error())
		sql2, bindings2 := b2.ToSelectSQL()
		assert.Equal(t, sql1, sql2)
		assert.Equal(t, bindings1, bindings2)
	})

	t.Run("WhereIn", func(t *testing.T) {
		sub := newSubWithCallback()
		b1 := newTestBuilder().Select("*").From("users", "").WhereIn("id", sub, core.BooleanAnd, false)
		require.NoError(t, b1.Error())
		assert.True(t, sub.HasBeforeQueryCallbacks())
		assert.Empty(t, sub.State().Wheres)
		assert.Empty(t, sub.GetBindings())

		sql1, bindings1 := b1.ToSelectSQL()
		assert.Equal(t, `select * from "users" where "id" in (select "user_id" from "orders" where "active" = ?)`, sql1)
		assert.Equal(t, []any{true}, bindings1)

		b2 := newTestBuilder().Select("*").From("users", "").WhereIn("id", sub, core.BooleanAnd, false)
		require.NoError(t, b2.Error())
		sql2, bindings2 := b2.ToSelectSQL()
		assert.Equal(t, sql1, sql2)
		assert.Equal(t, bindings1, bindings2)
	})

	t.Run("WhereExists", func(t *testing.T) {
		sub := newSubWithCallback()
		b1 := newTestBuilder().Select("*").From("users", "").WhereExists(sub, core.BooleanAnd, false)
		require.NoError(t, b1.Error())
		assert.True(t, sub.HasBeforeQueryCallbacks())
		assert.Empty(t, sub.State().Wheres)
		assert.Empty(t, sub.GetBindings())

		sql1, bindings1 := b1.ToSelectSQL()
		assert.Equal(t, `select * from "users" where exists (select "user_id" from "orders" where "active" = ?)`, sql1)
		assert.Equal(t, []any{true}, bindings1)
	})
}

func TestSubquery_TypedNilGuards(t *testing.T) {
	var nilBuilder *Builder
	var nilFn func(*Builder) *Builder

	t.Run("WhereSub typed-nil builder", func(t *testing.T) {
		b := newTestBuilder().Select("*").From("users", "").WhereSub("id", "=", nilBuilder, core.BooleanAnd)
		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QuerySubqueryTypeInvalid)
	})

	t.Run("WhereSub typed-nil func", func(t *testing.T) {
		b := newTestBuilder().Select("*").From("users", "").WhereSub("id", "=", nilFn, core.BooleanAnd)
		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QuerySubqueryTypeInvalid)
	})

	t.Run("WhereIn typed-nil builder", func(t *testing.T) {
		b := newTestBuilder().Select("*").From("users", "").WhereIn("id", nilBuilder, core.BooleanAnd, false)
		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QuerySubqueryTypeInvalid)
	})

	t.Run("WhereIn typed-nil func", func(t *testing.T) {
		b := newTestBuilder().Select("*").From("users", "").WhereIn("id", nilFn, core.BooleanAnd, false)
		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QuerySubqueryTypeInvalid)
	})
}

func TestSubquery_PriorErrorDoesNotAppendMalformedClause(t *testing.T) {
	badSub := newTestBuilder().Select("id").From("orders", "").OrderBy("id", "invalid")

	t.Run("WhereIn after prior builder error keeps first error and appends no clause", func(t *testing.T) {
		b := newTestBuilder().Select("*").From("users", "").
			OrderBy("id", "invalid").
			WhereIn("id", func(sub *Builder) *Builder {
				return sub.Select("id").From("orders", "").Where("x", ">", nil)
			}, core.BooleanAnd, false)

		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QueryOrderDirectionInvalid)
		assert.Empty(t, b.State().Wheres)
		sql, bindings := b.ToSelectSQL()
		assert.Equal(t, `select * from "users"`, sql)
		assert.Empty(t, bindings)
	})

	t.Run("LHS Where subquery after prior builder error skips RHS closure and appends no clause", func(t *testing.T) {
		rhsRan := false
		b := newTestBuilder().Select("*").From("users", "").
			Where("x", ">", nil).
			Where(badSub, "=", func(sub *Builder) *Builder {
				rhsRan = true
				return sub.Select("id").From("items", "").Where("k", "v")
			})

		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QueryIllegalOperatorAndValue)
		assert.False(t, rhsRan, "RHS closure must not run when LHS subquery fails")
		assert.Empty(t, b.State().Wheres)
		assert.Empty(t, b.GetBindings())
	})

	t.Run("InsertUsing after prior builder error does not record malformed descriptor", func(t *testing.T) {
		b := newTestBuilder().From("users", "").
			OrderBy("id", "invalid").
			InsertUsing([]any{"id"}, badSub)

		require.Error(t, b.Error())
		assert.ErrorIs(t, b.Error(), errors.QueryOrderDirectionInvalid)
		sql, bindings := b.ToInsertUsingSQL()
		assert.Empty(t, sql)
		assert.Empty(t, bindings)
	})
}

func TestWhereExists_InvalidAndNilQueryGuards(t *testing.T) {
	var nilFn func(*Builder) *Builder
	var nilB *Builder

	cases := []struct {
		name string
		call func(*Builder) *Builder
	}{
		{"WhereExists nil func", func(b *Builder) *Builder { return b.WhereExists(nilFn, core.BooleanAnd, false) }},
		{"WhereExists nil builder", func(b *Builder) *Builder { return b.WhereExists(nilB, core.BooleanAnd, false) }},
		{"OrWhereExists untyped nil", func(b *Builder) *Builder { return b.OrWhereExists(nil) }},
		{"WhereNotExists invalid string", func(b *Builder) *Builder { return b.WhereNotExists("invalid", core.BooleanAnd) }},
		{"OrWhereNotExists invalid int", func(b *Builder) *Builder { return b.OrWhereNotExists(123) }},
		{"AddWhereExistsQuery nil", func(b *Builder) *Builder { return b.AddWhereExistsQuery(nil, core.BooleanAnd, false) }},
		{"AddWhereExistsQuery nil not", func(b *Builder) *Builder { return b.AddWhereExistsQuery(nil, core.BooleanAnd, true) }},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b := tc.call(newTestBuilder().Select("*").From("users", ""))
			require.Error(t, b.Error())
			assert.ErrorIs(t, b.Error(), errors.QuerySubqueryTypeInvalid)
			assert.Empty(t, b.State().Wheres)
			assert.NotPanics(t, func() {
				_, _ = b.ToSelectSQL()
			})
		})
	}
}

func TestWhereIn_RejectsNonSliceNonQueryableValues(t *testing.T) {
	invalidValues := []struct {
		name string
		val  any
	}{
		{"bare int", 123},
		{"raw sql string", "select id from items"},
		{"wrong closure signature", func() {}},
		{"map", map[string]any{"a": 1}},
		{"struct", struct{}{}},
		{"bool", true},
	}

	for _, tc := range invalidValues {
		t.Run(tc.name, func(t *testing.T) {
			b := newTestBuilder().Select("*").From("users", "").WhereIn("id", tc.val, core.BooleanAnd, false)
			require.Error(t, b.Error())
			assert.ErrorIs(t, b.Error(), errors.QueryWhereInValuesInvalid)
			assert.Empty(t, b.State().Wheres)
		})
	}

	t.Run("array and typed slice remain valid", func(t *testing.T) {
		b := newTestBuilder().Select("*").From("users", "").
			WhereIn("id", [2]int{1, 2}, core.BooleanAnd, false).
			OrWhereIn("code", []string{"a", "b"})
		require.NoError(t, b.Error())
		sql, bindings := b.ToSelectSQL()
		assert.Equal(t, `select * from "users" where "id" in (?, ?) or "code" in (?, ?)`, sql)
		assert.Equal(t, []any{1, 2, "a", "b"}, bindings)
	})

	t.Run("byte slices, json.RawMessage, and driver.Valuer slices are rejected as scalars", func(t *testing.T) {
		type namedBytes []uint8
		for _, tc := range []struct {
			name string
			val  any
		}{
			{"[]byte", []byte("abc")},
			{"empty []byte", []byte{}},
			{"json.RawMessage", json.RawMessage(`"x"`)},
			{"named []uint8", namedBytes{1, 2}},
			{"driver.Valuer slice", valuerIntSlice{1, 2, 3}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				b := newTestBuilder().Select("*").From("users", "").WhereIn("token", tc.val, core.BooleanAnd, false)
				require.Error(t, b.Error())
				assert.ErrorIs(t, b.Error(), errors.QueryWhereInValuesInvalid)
				assert.Empty(t, b.State().Wheres)
			})
		}

		// A []any containing []byte elements remains a valid IN list of binary values.
		b := newTestBuilder().Select("*").From("users", "").WhereIn("token", []any{[]byte("abc")}, core.BooleanAnd, false)
		require.NoError(t, b.Error())
		sql, bindings := b.ToSelectSQL()
		assert.Equal(t, `select * from "users" where "token" in (?)`, sql)
		assert.Equal(t, []any{[]byte("abc")}, bindings)
	})
}

func TestAddWhere_BuilderWithNilOperatorRejected(t *testing.T) {
	liveSub := newTestBuilder().Select("id").From("orders", "")
	var nilBuilder *Builder

	for _, tc := range []struct {
		name string
		call func(*Builder) *Builder
	}{
		{"1-arg live builder", func(b *Builder) *Builder { return b.Where(liveSub) }},
		{"3-arg live builder nil operator", func(b *Builder) *Builder { return b.Where(liveSub, nil, nil) }},
		{"1-arg typed-nil builder", func(b *Builder) *Builder { return b.Where(nilBuilder) }},
		{"3-arg typed-nil builder nil operator", func(b *Builder) *Builder { return b.Where(nilBuilder, nil, nil) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := tc.call(newTestBuilder().Select("*").From("users", ""))
			require.Error(t, b.Error())
			assert.ErrorIs(t, b.Error(), errors.QuerySubqueryTypeInvalid)
			assert.Empty(t, b.State().Wheres)
		})
	}
}

type valuerIntSlice []int

func (v valuerIntSlice) Value() (driver.Value, error) {
	return "1,2,3", nil
}

type updateFromStubGrammar struct {
	*grammars.BaseGrammar
}

func (g *updateFromStubGrammar) CompileUpdateFrom(b GrammarQuery, values core.UpdateValues) string {
	return g.CompileUpdate(b, values)
}

func (g *updateFromStubGrammar) PrepareBindingsForUpdateFrom(bindings map[string][]any, values core.UpdateValues) []any {
	return g.PrepareBindingsForUpdate(bindings, values)
}

func TestWhereNested_ReturnedExternalBuilderIsIsolatedFromLaterMutation(t *testing.T) {
	shared := newTestBuilder().Where("status", "active")
	outer := newTestBuilder().Select("*").From("users", "").
		Where(func(*Builder) *Builder { return shared })

	shared.Where("role", "admin")

	sql, bindings := outer.ToSelectSQL()
	assert.Equal(t, `select * from "users" where ("status" = ?)`, sql)
	assert.Equal(t, []any{"active"}, bindings)

	directShared := newTestBuilder().Where("tier", 1)
	directOuter := newTestBuilder().Select("*").From("users", "").AddNestedWhereQuery(directShared, core.BooleanAnd)
	directShared.Where("tier", 2)

	sql2, bindings2 := directOuter.ToSelectSQL()
	assert.Equal(t, `select * from "users" where ("tier" = ?)`, sql2)
	assert.Equal(t, []any{1}, bindings2)
}

func TestSelectSub_NilGrammarBuilderInheritsOuterOrErrors(t *testing.T) {
	grammarlessSub := NewBuilder(nil).From("posts", "").Select("title").Where("id", 5)
	outer := newTestBuilder().From("users", "").Select("id").SelectSub(grammarlessSub, "post_title")
	require.NoError(t, outer.Error())

	sql, bindings := outer.ToSelectSQL()
	assert.Equal(t, `select "id", (select "title" from "posts" where "id" = ?) as "post_title" from "users"`, sql)
	assert.Equal(t, []any{5}, bindings)

	grammarlessOuter := NewBuilder(nil).From("users", "").SelectSub(grammarlessSub, "post_title")
	require.ErrorIs(t, grammarlessOuter.Error(), errors.DatabaseDialectComponentsMissing)
}

func TestToUpdateSQL_AbortsWhenSubqueryValueFails(t *testing.T) {
	badSub := newTestBuilder().From("scores", "").WhereIn("id", "not-a-slice", core.BooleanAnd, false)
	require.Error(t, badSub.Error())

	upd := newTestBuilder().From("users", "").Where("id", 1)
	sql, bindings := upd.ToUpdateSQL(map[string]any{"score": badSub})
	assert.Equal(t, "", sql)
	assert.Nil(t, bindings)
	assert.ErrorIs(t, upd.Error(), errors.QueryWhereInValuesInvalid)

	ug := &updateFromStubGrammar{BaseGrammar: grammars.NewBaseGrammar("")}
	ug.Attach(ug)
	updFrom := NewBuilder(ug).RebindGrammar(ug, nil, "postgres").From("users", "").Where("id", 1)
	sqlFrom, bindingsFrom := updFrom.ToUpdateFromSQL(map[string]any{"score": badSub})
	assert.Equal(t, "", sqlFrom)
	assert.Nil(t, bindingsFrom)
	assert.ErrorIs(t, updFrom.Error(), errors.QueryWhereInValuesInvalid)
}

func TestWhereSubAndExists_RepeatedCompilationPreservesMutatingSubqueries(t *testing.T) {
	t.Run("GroupLimit with Offset inside WhereExists", func(t *testing.T) {
		sub := newTestBuilder().Select("*").From("posts", "").OrderBy("id", "asc").Offset(2)
		sub.State().GroupLimit = 5
		sub.State().GroupLimitSet = true
		sub.State().GroupLimitColumn = "user_id"

		outer := newTestBuilder().Select("*").From("users", "").WhereExists(sub, core.BooleanAnd, false)
		cloned := outer.Clone()

		sql1, b1 := cloned.ToSelectSQL()
		sql2, b2 := outer.ToSelectSQL()
		assert.Equal(t, sql1, sql2)
		assert.Equal(t, b1, b2)
		assert.Contains(t, sql2, `"laravel_row" > 2`)
	})

	t.Run("Having with Aggregate inside WhereSub", func(t *testing.T) {
		sub := newTestBuilder().Select("user_id").From("posts", "").GroupBy("user_id").Having("user_id", ">", 10)
		sub.SetAggregate("count", []any{"*"})

		outer := newTestBuilder().Select("*").From("users", "").Where("post_groups", "=", sub)
		cloned := outer.Clone()

		sql1, b1 := cloned.ToSelectSQL()
		sql2, b2 := outer.ToSelectSQL()
		assert.Equal(t, sql1, sql2)
		assert.Equal(t, b1, b2)
		assert.Contains(t, sql2, `as "temp_table"`)
	})
}

func TestWhereNullSafeEquals_AllDialects(t *testing.T) {
	cases := []struct {
		driver  string
		wrapper func(string) string
		want    string
	}{
		{"mysql", func(s string) string { return "`" + s + "`" }, "select * from `comments` where `type` <=> ? or `type` <=> ?"},
		{"postgres", nil, `select * from "comments" where "type" is not distinct from ? or "type" is not distinct from ?`},
		{"sqlite", nil, `select * from "comments" where "type" is ? or "type" is ?`},
		{"sqlserver", func(s string) string { return "[" + s + "]" }, "select * from [comments] where exists (select [type] intersect select ?) or exists (select [type] intersect select ?)"},
	}

	for _, tc := range cases {
		t.Run(tc.driver, func(t *testing.T) {
			g := grammars.NewBaseGrammar("")
			if tc.wrapper != nil {
				g.SetValueWrapper(tc.wrapper)
			}
			g.Attach(g)
			b := NewBuilder(g).RebindGrammar(g, nil, tc.driver).From("comments", "").
				WhereNullSafeEquals("type", "posts", core.BooleanAnd).
				OrWhereNullSafeEquals("type", "videos")
			sql, bindings := b.ToSelectSQL()
			assert.Equal(t, tc.want, sql)
			assert.Equal(t, []any{"posts", "videos"}, bindings)
		})
	}
}
