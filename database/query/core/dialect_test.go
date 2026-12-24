package core

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestReplacePlaceholders(t *testing.T) {
	tests := []struct {
		name   string
		driver string
		sql    string
		want   string
	}{
		{"mysql keeps question marks", "mysql", `where "id" = ? and "name" = ?`, `where "id" = ? and "name" = ?`},
		{"postgres numbers them", "postgres", `where "id" = ? and "name" = ?`, `where "id" = $1 and "name" = $2`},
		{"sqlite keeps question marks", "sqlite", `where "id" = ?`, `where "id" = ?`},
		{"postgres unescapes an adjacent doubled mark", "postgres", `where "data" ?? and "id" = ?`, `where "data" ? and "id" = $1`},
		{"sqlserver numbers them", "sqlserver", `where "id" = ? and "name" = ?`, `where "id" = @p1 and "name" = @p2`},
		{"sqlserver unescapes an adjacent doubled mark", "sqlserver", `where "data" ?? and "id" = ?`, `where "data" ? and "id" = @p1`},
		{"postgres leaves a mark inside a string literal", "postgres", `where "note" = '?' and "id" = ?`, `where "note" = '?' and "id" = $1`},
		{"sqlserver leaves a mark inside a string literal", "sqlserver", `where "note" = '?' and "id" = ?`, `where "note" = '?' and "id" = @p1`},
		{"postgres leaves a mark inside an escaped quote", "postgres", `where "note" = 'it''s ?' and "id" = ?`, `where "note" = 'it''s ?' and "id" = $1`},
		{"postgres leaves a mark inside a quoted identifier", "postgres", `where "we?rd" = ?`, `where "we?rd" = $1`},
		{"postgres standard string trailing backslash closes literal", "postgres", `where "path" = 'C:\' and "id" = ?`, `where "path" = 'C:\' and "id" = $1`},
		{"postgres E-string honors backslash escape", "postgres", `where "note" = E'it\'s ?' and "id" = ?`, `where "note" = E'it\'s ?' and "id" = $1`},
		{"postgres identifier ending in E before quote is not E-string", "postgres", `select CASE'C:\' when ? then ? end`, `select CASE'C:\' when $1 then $2 end`},
		{"sqlserver trailing backslash closes literal", "sqlserver", `where [path] = 'C:\' and [id] = ?`, `where [path] = 'C:\' and [id] = @p1`},
		{"sqlserver leaves a mark inside bracket identifier", "sqlserver", `select 1 as [active?] from [users] where [we?rd]]col?] = ?`, `select 1 as [active?] from [users] where [we?rd]]col?] = @p1`},
		{"no placeholders", "postgres", `select * from "users"`, `select * from "users"`},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			assert.Equal(t, test.want, ReplacePlaceholders(test.sql, test.driver))
		})
	}
}

func TestCanonicalDialect(t *testing.T) {
	tests := map[string]string{
		"postgres":    DialectPostgres,
		"PostgreSQL":  DialectPostgres,
		"postgresql":  DialectPostgres,
		"pgx":         DialectPostgres,
		"MySQL":       DialectMySQL,
		"mariadb":     DialectMySQL,
		"SQLite":      DialectSqlite,
		"SQL Server":  DialectSqlServer,
		"sqlserver":   DialectSqlServer,
		"mssql":       DialectSqlServer,
		" sql_server": DialectSqlServer,
		"unknown":     "",
		"":            "",
	}

	for driver, want := range tests {
		assert.Equal(t, want, CanonicalDialect(driver), driver)
	}
}

func TestReplacePlaceholdersWithDriverModuleNames(t *testing.T) {
	assert.Equal(t, `where "id" = $1`, ReplacePlaceholders(`where "id" = ?`, "PostgreSQL"))
	assert.Equal(t, `where "id" = ?`, ReplacePlaceholders(`where "id" = ?`, "MySQL"))
	assert.Equal(t, `where "id" = @p1`, ReplacePlaceholders(`where "id" = ?`, "SQL Server"))
}

func TestReplacePlaceholders_PostgresScanLexicalRules(t *testing.T) {
	tests := []struct {
		name         string
		driver       string
		sql          string
		bindingCount int
		want         string
	}{
		{
			name:         "dollar-quoted $$...$$ with odd single quote and question mark",
			driver:       "postgres",
			sql:          `select $$it's a ? literal$$, "id" from "users" where "id" = ?`,
			bindingCount: -1,
			want:         `select $$it's a ? literal$$, "id" from "users" where "id" = $1`,
		},
		{
			name:         "tagged dollar-quoted $tag$...$tag$ with nested $$ and $1 text",
			driver:       "postgres",
			sql:          `select $body$ select $$inner ?$$ where note = 'it's $1' $body$ from "users" where "id" = ?`,
			bindingCount: -1,
			want:         `select $body$ select $$inner ?$$ where note = 'it's $1' $body$ from "users" where "id" = $1`,
		},
		{
			name:         "single-line comment with apostrophe and question mark",
			driver:       "postgres",
			sql:          "select * from \"users\" -- check user's status?\nwhere \"id\" = ? and \"active\" = ?",
			bindingCount: -1,
			want:         "select * from \"users\" -- check user's status?\nwhere \"id\" = $1 and \"active\" = $2",
		},
		{
			name:         "nested block comments /* ... /* ... */ ... */ in postgres",
			driver:       "postgres",
			sql:          `select /* outer ? /* inner 'it's ?' */ still comment ? */ * from "users" where "id" = ?`,
			bindingCount: -1,
			want:         `select /* outer ? /* inner 'it's ?' */ still comment ? */ * from "users" where "id" = $1`,
		},
		{
			name:         "nested block comments and line comments in sqlserver",
			driver:       "sqlserver",
			sql:          "select /* outer ? /* inner 'it's ?' */ ? */ * from [users] -- user's row?\nwhere [id] = ?",
			bindingCount: -1,
			want:         "select /* outer ? /* inner 'it's ?' */ ? */ * from [users] -- user's row?\nwhere [id] = @p1",
		},
		{
			name:         "backtick is an operator char in postgres not an unclosed quote",
			driver:       "postgres",
			sql:          "select \"a\" ` \"b\" from \"users\" where \"id\" = ?",
			bindingCount: -1,
			want:         "select \"a\" ` \"b\" from \"users\" where \"id\" = $1",
		},
		{
			name:         "multi-char postgres ? operators without ?? escaping (@?, ?|, ?&, ?#, ?||, ?-|)",
			driver:       "postgres",
			sql:          `where "data" @? ? and "data" ?| array[?, ?] and "data" ?& ?::text[] and "box1" ?# "box2" and "l1" ?|| "l2" and "l1" ?-| "l2" and "id" = ?`,
			bindingCount: -1,
			want:         `where "data" @? $1 and "data" ?| array[$2, $3] and "data" ?& $4::text[] and "box1" ?# "box2" and "l1" ?|| "l2" and "l1" ?-| "l2" and "id" = $5`,
		},
		{
			name:         "spaceless arithmetic and comparison placeholders still rebind cleanly",
			driver:       "postgres",
			sql:          `select ?+1, ?-1, ?*2, ?::int from "users" where "id"=? and "age">=?`,
			bindingCount: -1,
			want:         `select $1+1, $2-1, $3*2, $4::int from "users" where "id"=$5 and "age">=$6`,
		},
		{
			name:         "native $1..$N parameters passthrough without corrupting single ? JSONB operator",
			driver:       "postgres",
			sql:          `select * from "users" where "data" ? 'email' and "data" ? $1 and "id" = $2`,
			bindingCount: 2,
			want:         `select * from "users" where "data" ? 'email' and "data" ? $1 and "id" = $2`,
		},
		{
			name:         "native $1..$N passthrough still unescapes explicit ??",
			driver:       "postgres",
			sql:          `select * from "users" where "data" ?? $1 and "id" = $2`,
			bindingCount: 2,
			want:         `select * from "users" where "data" ? $1 and "id" = $2`,
		},
		{
			name:         "identifier containing $1 (price$1) is not mistaken for native $1 parameter",
			driver:       "postgres",
			sql:          `select price$1 from "items" where "id" = ?`,
			bindingCount: 1,
			want:         `select price$1 from "items" where "id" = $1`,
		},
		{
			name:         "zero-binding statement preserves single ? JSONB operator and unescapes ??",
			driver:       "postgres",
			sql:          `select * from "users" where "data" ? 'email' and "meta" ?? 'role'`,
			bindingCount: 0,
			want:         `select * from "users" where "data" ? 'email' and "meta" ? 'role'`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			assert.Equal(t, tc.want, ReplacePlaceholdersForBindings(tc.sql, tc.driver, tc.bindingCount))
		})
	}
}

func TestEscapePostgresUnboundQuestionMarks_IdempotentAndLexicalAware(t *testing.T) {
	raw := "/* comment ? 'x' */ \"data\" ? 'email' and \"data\" ?? 'role' and \"data\" ?| array['a'] and \"data\" @? '$.x' and $$it's ?$$ = 'y'"
	once := EscapePostgresUnboundQuestionMarks(raw)
	want := "/* comment ? 'x' */ \"data\" ?? 'email' and \"data\" ?? 'role' and \"data\" ?| array['a'] and \"data\" @? '$.x' and $$it's ?$$ = 'y'"
	assert.Equal(t, want, once)
	assert.Equal(t, want, EscapePostgresUnboundQuestionMarks(once), "escaping unbound question marks must be idempotent")
}
