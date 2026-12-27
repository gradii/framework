package query

import (
	"database/sql"
	"database/sql/driver"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/database/query/grammars"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
)

type indexHintTestGrammar struct {
	*grammars.BaseGrammar
	mysql bool
}

func newIndexHintTestGrammar(mysql bool) *indexHintTestGrammar {
	base := grammars.NewBaseGrammar("")
	if mysql {
		base.SetValueWrapper(func(s string) string { return "`" + s + "`" })
	}
	g := &indexHintTestGrammar{BaseGrammar: base, mysql: mysql}
	g.Attach(g)
	return g
}

func (g *indexHintTestGrammar) CompileIndexHint(_ core.Query, hint *core.IndexHint) string {
	if g.mysql {
		switch hint.Type {
		case "hint":
			return "use index (" + hint.Index + ")"
		case "force":
			return "force index (" + hint.Index + ")"
		default:
			return "ignore index (" + hint.Index + ")"
		}
	}
	if hint.Type == "force" {
		return "indexed by " + hint.Index
	}
	return ""
}

func TestQ1_NullSafeEqualityOperatorRoutesToNullSafeEquals(t *testing.T) {
	cases := []struct {
		driver  string
		wrapper func(string) string
		want    string
	}{
		{"mysql", func(s string) string { return "`" + s + "`" }, "select * from `users` where `a` <=> ? or `b` <=> ?"},
		{"postgres", nil, `select * from "users" where "a" is not distinct from ? or "b" is not distinct from ?`},
		{"sqlite", nil, `select * from "users" where "a" is ? or "b" is ?`},
		{"sqlserver", func(s string) string { return "[" + s + "]" }, "select * from [users] where exists (select [a] intersect select ?) or exists (select [b] intersect select ?)"},
	}

	for _, tc := range cases {
		t.Run(tc.driver, func(t *testing.T) {
			g := grammars.NewBaseGrammar("")
			if tc.wrapper != nil {
				g.SetValueWrapper(tc.wrapper)
			}
			g.Attach(g)

			b := NewBuilder(g).RebindGrammar(g, nil, tc.driver).
				From("users", "").
				Where("a", "<=>", "foo").
				OrWhere("b", "<=>", 42)
			sqlStr, bindings := b.ToSelectSQL()
			require.NoError(t, b.Error())
			assert.Equal(t, tc.want, sqlStr)
			assert.Equal(t, []any{"foo", 42}, bindings)
		})
	}

	t.Run("subquery with <=> and WhereNullSafeEquals", func(t *testing.T) {
		g := grammars.NewBaseGrammar("")
		g.Attach(g)

		b := NewBuilder(g).RebindGrammar(g, nil, "postgres").
			From("users", "").
			Where("parent_id", "<=>", func(sub *Builder) *Builder {
				return sub.From("parents", "").Select("id").Where("code", "p1")
			}).
			WhereNullSafeEquals(func(sub *Builder) *Builder {
				return sub.From("roles", "").Select("id").Where("slug", "admin")
			}, 7, core.BooleanAnd)

		sqlStr, bindings := b.ToSelectSQL()
		require.NoError(t, b.Error())
		assert.Equal(t, `select * from "users" where "parent_id" is not distinct from (select "id" from "parents" where "code" = ?) and (select "id" from "roles" where "slug" = ?) is not distinct from ?`, sqlStr)
		assert.Equal(t, []any{"p1", "admin", 7}, bindings)
	})
}

func TestQ2_ToAggregateSQLPreservesBoundSelectExpressionBindings(t *testing.T) {
	g := grammars.NewBaseGrammar("")
	g.Attach(g)

	b := NewBuilder(g).From("users", "").
		SelectRaw("CASE WHEN score > ? THEN id END", []any{10}).
		Where("active", true)

	sqlStr, bindings := b.ToAggregateSQL(core.Aggregate{
		Function: "count",
		Columns:  []any{b.Selects()[0]},
	})
	require.NoError(t, b.Error())
	assert.Equal(t, `select count(CASE WHEN score > ? THEN id END) as aggregate from "users" where "active" = ?`, sqlStr)
	assert.Equal(t, []any{10, true}, bindings)

	// When counting "*", stale select bindings are still dropped.
	sqlAll, bindingsAll := b.ToAggregateSQL(core.Aggregate{
		Function: "count",
		Columns:  []any{"*"},
	})
	assert.Equal(t, `select count(*) as aggregate from "users" where "active" = ?`, sqlAll)
	assert.Equal(t, []any{true}, bindingsAll)
}

func TestQ6_ExpressionTableSourcesUnwrapCleanly(t *testing.T) {
	assert.Equal(t, "u", grammars.TableAlias(Raw("users as u")))
	assert.Equal(t, "users", grammars.AliasOf(Raw("users")))

	g := grammars.NewBaseGrammar("")
	g.Attach(g)

	t.Run("AddSelect subselect with FromRaw unaliased and aliased", func(t *testing.T) {
		sub := NewBuilder(g).From("posts", "").Select("id").Limit(1)

		b1 := NewBuilder(g).FromRaw("users", nil).AddSelect(map[string]any{"latest_post": sub})
		assert.Equal(t, `select "users".*, (select "id" from "posts" limit 1) as "latest_post" from users`, b1.ToSQL())

		b2 := NewBuilder(g).FromRaw("users as u", nil).AddSelect(map[string]any{"latest_post": sub})
		assert.Equal(t, `select "u".*, (select "id" from "posts" limit 1) as "latest_post" from users as u`, b2.ToSQL())
	})

	t.Run("GetCountForPagination with grouped join and FromRaw", func(t *testing.T) {
		b := NewBuilder(g).
			FromRaw("users as u", nil).
			Join("posts", "posts.user_id", "=", "u.id", "inner", false).
			GroupBy("u.id")

		sqlStr, bindings := b.GetCountForPagination()
		require.NoError(t, b.Error())
		assert.Equal(t, `select count(*) as aggregate from (select "u".* from users as u inner join "posts" on "posts"."user_id" = "u"."id" group by "u"."id") as "aggregate_table"`, sqlStr)
		assert.Empty(t, bindings)
	})
}

func TestQ7_IndexHintValidation(t *testing.T) {
	t.Run("valid index names pass", func(t *testing.T) {
		mysqlG := newIndexHintTestGrammar(true)
		b := NewBuilder(mysqlG).From("users", "").UseIndex("idx_users_1, idx$2")
		assert.Equal(t, "select * from `users` use index (idx_users_1, idx$2)", b.ToSQL())
		assert.NoError(t, b.Error())

		sqliteG := newIndexHintTestGrammar(false)
		b2 := NewBuilder(sqliteG).From("users", "").ForceIndex("idx_users$1")
		assert.Equal(t, `select * from "users" indexed by idx_users$1`, b2.ToSQL())
		assert.NoError(t, b2.Error())
	})

	t.Run("invalid index names fail with QueryIndexNameInvalid", func(t *testing.T) {
		invalidNames := []string{
			"",
			"   ",
			"idx-hyphen",
			"idx space",
			"idx); drop table users --",
			"idx_1, ",
		}
		for _, bad := range invalidNames {
			mysqlG := newIndexHintTestGrammar(true)
			b := NewBuilder(mysqlG).From("users", "").UseIndex(bad)
			_ = b.ToSQL()
			assert.ErrorIs(t, b.Error(), errors.QueryIndexNameInvalid, "index=%q", bad)
		}

		// Dialects/modes that ignore an index hint (compiled == "") do not error, matching
		// Laravel's PostgresGrammar and SQLiteGrammar::compileIndexHint for non-force hints.
		sqliteG := newIndexHintTestGrammar(false)
		bIgnored := NewBuilder(sqliteG).From("users", "").UseIndex("idx-hyphen")
		assert.Equal(t, `select * from "users"`, bIgnored.ToSQL())
		assert.NoError(t, bIgnored.Error())

		// Non-MySQL force index rejects comma-separated index list.
		bList := NewBuilder(sqliteG).From("users", "").ForceIndex("idx_1, idx_2")
		_ = bList.ToSQL()
		assert.ErrorIs(t, bList.Error(), errors.QueryIndexNameInvalid)
	})
}

type customStdTime struct {
	t time.Time
}

func (c customStdTime) StdTime() time.Time { return c.t }

type customNullTime sql.NullTime

func TestQ8_FormatDatePartValueSupportsAllTimeAndCarbonWrappers(t *testing.T) {
	std := time.Date(2024, 5, 6, 13, 14, 15, 0, time.UTC)
	c := carbon.Parse("2024-05-06 13:14:15")

	dtPtr := carbon.NewDateTime(c)
	dPtr := carbon.NewDate(c)
	tmPtr := carbon.NewTime(c)
	tsPtr := carbon.NewTimestamp(c)
	dtMilliPtr := carbon.NewDateTimeMilli(c)
	cust := customStdTime{t: std}
	validNullTime := customNullTime{Time: std, Valid: true}

	inputs := []struct {
		name  string
		value any
	}{
		{"time.Time", std},
		{"*time.Time", &std},
		{"*carbon.Carbon", c},
		{"carbon.Carbon", *c},
		{"*carbon.DateTime", dtPtr},
		{"carbon.DateTime", *dtPtr},
		{"*carbon.DateTimeMilli", dtMilliPtr},
		{"*carbon.Date", dPtr},
		{"carbon.Date", *dPtr},
		{"*carbon.Time", tmPtr},
		{"carbon.Time", *tmPtr},
		{"*carbon.Timestamp", tsPtr},
		{"carbon.Timestamp", *tsPtr},
		{"StdTime value", cust},
		{"StdTime ptr", &cust},
		{"sql.NullTime wrapper", validNullTime},
	}

	for _, in := range inputs {
		t.Run(in.name, func(t *testing.T) {
			b := newTestBuilder().From("users", "").
				WhereDate("created_at", in.value).
				WhereTime("created_at", in.value).
				WhereDay("created_at", in.value).
				WhereMonth("created_at", in.value).
				WhereYear("created_at", in.value)

			require.NoError(t, b.Error())
			assert.Equal(t, []any{"2024-05-06", "13:14:15", "06", "05", "2024"}, b.GetBindings())
		})
	}

	t.Run("typed nil date pointers normalize to nil", func(t *testing.T) {
		var nilTime *time.Time
		var nilDT *carbon.DateTime
		var zeroDT carbon.DateTime
		invalidNullTime := customNullTime{Valid: false}

		b := newTestBuilder().From("users", "").
			WhereDate("a", nilTime).
			WhereDate("b", nilDT).
			WhereDate("c", zeroDT).
			WhereDate("d", invalidNullTime)
		require.NoError(t, b.Error())
		assert.Equal(t, []any{nil, nil, nil, nil}, b.GetBindings())

		bIllegal := newTestBuilder().From("users", "").WhereDate("a", ">", nilDT)
		assert.ErrorIs(t, bIllegal.Error(), errors.QueryIllegalOperatorAndValue)
	})
}

type valuerSlice []int

func (v valuerSlice) Value() (driver.Value, error) { return "1,2", nil }

func TestQ9_3_FlattenValueHandlesTypedSlicesAndPreservesBytesAndValuers(t *testing.T) {
	assert.Equal(t, 1, FlattenValue([]int{1, 2}))
	assert.Equal(t, "a", FlattenValue([]string{"a", "b"}))
	assert.Equal(t, 7, FlattenValue([2]int{7, 8}))
	assert.Equal(t, 9, FlattenValue([][]int{{}, {9, 10}}))
	assert.Nil(t, FlattenValue([]int{}))
	assert.Nil(t, FlattenValue([][]string{{}}))

	rawBytes := []byte("binary")
	assert.Equal(t, rawBytes, FlattenValue(rawBytes))
	byteArr := [4]byte{1, 2, 3, 4}
	assert.Equal(t, byteArr, FlattenValue(byteArr))
	vs := valuerSlice{1, 2}
	assert.Equal(t, vs, FlattenValue(vs))

	b := newTestBuilder().From("users", "").
		Where("id", "=", []int{11, 22}).
		WhereJsonLength("tags", "=", []int{3, 4}).
		GroupBy("id").
		Having("total", "=", []string{"100", "200"})

	require.NoError(t, b.Error())
	assert.Equal(t, []any{11, 3, "100"}, b.GetBindings())
}
