package query

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gradii/framework/database/query/core"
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
