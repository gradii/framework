package core

import (
	"strconv"
	"strings"
)

// Dialect names, matching the values carried in database.Config.Driver.
const (
	DialectMySQL     = "mysql"
	DialectPostgres  = "postgres"
	DialectSqlite    = "sqlite"
	DialectSqlServer = "sqlserver"
)

// NormalizeDriver reduces a driver name to the lowercased, separator-free form
// used by dialect identification and grammar selection.
func NormalizeDriver(driver string) string {
	normalized := strings.ToLower(strings.TrimSpace(driver))
	return strings.NewReplacer(" ", "", "_", "", "-", "").Replace(normalized)
}

// CanonicalDialect maps a driver name onto the dialect string this package switches on.
//
// The four driver modules report their names capitalised and, for SQL Server, with a space
// ("PostgreSQL", "MySQL", "SQLite", "SQL Server"), while an application's config may carry either
// that name or the lowercase form. Matching therefore happens on a trimmed, lowercased name with
// the separators removed and the common aliases folded in. An unknown driver yields "".
func CanonicalDialect(driver string) string {
	switch NormalizeDriver(driver) {
	case "mysql", "mariadb":
		return DialectMySQL
	case "postgres", "postgresql", "pgsql", "pgx", "pq":
		return DialectPostgres
	case "sqlite", "sqlite3":
		return DialectSqlite
	case "sqlserver", "mssql", "sqlsrv":
		return DialectSqlServer
	default:
		return ""
	}
}

// ReplacePlaceholders rewrites the grammar's "?" placeholders into the dialect's own form.
//
// The grammars emit "?" for every dialect, exactly as Laravel does. Postgres needs "$1", "$2" and
// so on; SQL Server needs "@p1", "@p2" and so on (go-mssqldb's ordinal parameters); MySQL and
// SQLite take "?" as it stands and are returned unchanged.
//
// For PostgreSQL, scanning follows PostgreSQL's scan.l lexical rules:
//   - standard single-quoted strings ('...' with ” doubling; '\' is ordinary text),
//   - C-style escape strings (E'...' / e'...' with \' and \\ escapes),
//   - double-quoted identifiers ("..." with "" doubling; backtick ` is an operator char, not a quote),
//   - dollar-quoted string constants ($$...$$ and $tag$...$tag$),
//   - single-line comments (-- ...\n) and nested block comments (/* ... /* ... */ ... */),
//   - doubled "??" unescaping to a literal "?",
//   - multi-character "?" operators (@?, ?|, ?&, ?#, ?||, ?-|) preserved as operators,
//   - statements already carrying native $1..$N parameters outside lexical literals/comments pass
//     through without rewriting single "?" JSONB operators.
func ReplacePlaceholders(sql string, driver string) string {
	return ReplacePlaceholdersForBindings(sql, driver, -1)
}

// ReplacePlaceholdersForBindings behaves like ReplacePlaceholders, additionally using bindingCount
// (when >= 0) to avoid rewriting literal PostgreSQL "?" operators into "$1" when a statement carries
// zero bound parameters.
func ReplacePlaceholdersForBindings(sql string, driver string, bindingCount int) string {
	dialect := CanonicalDialect(driver)
	switch dialect {
	case DialectPostgres:
		return replacePostgresPlaceholders(sql, bindingCount)
	case DialectSqlServer:
		return replaceSqlServerPlaceholders(sql)
	default:
		return sql
	}
}

func replacePostgresPlaceholders(sql string, bindingCount int) string {
	passthroughSingleQuestion := bindingCount == 0 || HasNativePostgresPlaceholders(sql)

	var out strings.Builder
	out.Grow(len(sql) + 8)

	index := 0
	for i := 0; i < len(sql); {
		if end, ok := ScanLexicalRegion(sql, i, DialectPostgres); ok {
			out.WriteString(sql[i:end])
			i = end
			continue
		}

		if sql[i] != '?' {
			out.WriteByte(sql[i])
			i++
			continue
		}

		// Doubled "??" is an explicit escape for a literal "?" operator (e.g. JSONB "?", "?|", "?&", "@?").
		if i+1 < len(sql) && sql[i+1] == '?' {
			out.WriteByte('?')
			i += 2
			continue
		}

		// Multi-character PostgreSQL operators containing "?" (@?, ?|, ?&, ?#, ?||, ?-|) can never be
		// parameter placeholders; preserve them verbatim even when not escaped as "??".
		if IsPostgresMultiCharQuestionOperator(sql, i) || passthroughSingleQuestion {
			out.WriteByte('?')
			i++
			continue
		}

		index++
		out.WriteByte('$')
		out.WriteString(strconv.Itoa(index))
		i++
	}

	return out.String()
}

func replaceSqlServerPlaceholders(sql string) string {
	var out strings.Builder
	out.Grow(len(sql) + 8)

	index := 0
	for i := 0; i < len(sql); {
		if end, ok := ScanLexicalRegion(sql, i, DialectSqlServer); ok {
			out.WriteString(sql[i:end])
			i = end
			continue
		}

		if sql[i] != '?' {
			out.WriteByte(sql[i])
			i++
			continue
		}

		if i+1 < len(sql) && sql[i+1] == '?' {
			out.WriteByte('?')
			i += 2
			continue
		}

		index++
		out.WriteString("@p")
		out.WriteString(strconv.Itoa(index))
		i++
	}

	return out.String()
}

// EscapePostgresUnboundQuestionMarks protects standalone "?" operators (such as JSONB "?") inside a
// zero-binding raw SQL clause by doubling them to "??" outside strings, identifiers, dollar-quotes,
// and comments. Already-escaped "??" and multi-character operators (@?, ?|, ?&, ?#, ?||, ?-|) are
// left untouched, making this function idempotent.
func EscapePostgresUnboundQuestionMarks(sql string) string {
	if !strings.Contains(sql, "?") {
		return sql
	}

	var out strings.Builder
	out.Grow(len(sql) + 4)

	for i := 0; i < len(sql); {
		if end, ok := ScanLexicalRegion(sql, i, DialectPostgres); ok {
			out.WriteString(sql[i:end])
			i = end
			continue
		}

		if sql[i] != '?' {
			out.WriteByte(sql[i])
			i++
			continue
		}

		if i+1 < len(sql) && sql[i+1] == '?' {
			out.WriteString("??")
			i += 2
			continue
		}

		if IsPostgresMultiCharQuestionOperator(sql, i) {
			out.WriteByte('?')
			i++
			continue
		}

		out.WriteString("??")
		i++
	}

	return out.String()
}

// HasNativePostgresPlaceholders reports whether sql already contains a PostgreSQL positional
// parameter ($1, $2, ...) outside strings, quoted identifiers, dollar-quoted strings, and comments.
// An identifier containing "$" after its first character (such as col$1) is not a parameter.
func HasNativePostgresPlaceholders(sql string) bool {
	if !strings.Contains(sql, "$") {
		return false
	}

	for i := 0; i < len(sql); {
		if end, ok := ScanLexicalRegion(sql, i, DialectPostgres); ok {
			i = end
			continue
		}

		if IsPostgresParameterTokenAt(sql, i) {
			return true
		}
		i++
	}

	return false
}

// IsPostgresParameterTokenAt reports whether sql[i:] begins a PostgreSQL positional parameter token
// ($1, $2, ...) rather than a dollar-quoted tag or the tail of an identifier like price$1.
func IsPostgresParameterTokenAt(sql string, i int) bool {
	if sql[i] != '$' || i+1 >= len(sql) || !isASCIIDigit(sql[i+1]) {
		return false
	}
	if i > 0 && isPostgresIdentCont(sql[i-1]) {
		return false
	}
	return true
}

// IsSqlServerParameterTokenAt reports whether sql[i:] begins a SQL Server ordinal parameter (@p1, @p2, ...).
func IsSqlServerParameterTokenAt(sql string, i int) bool {
	if sql[i] != '@' || i+2 >= len(sql) || sql[i+1] != 'p' || !isASCIIDigit(sql[i+2]) {
		return false
	}
	if i > 0 && isPostgresIdentCont(sql[i-1]) {
		return false
	}
	return true
}

// IsPostgresMultiCharQuestionOperator reports whether sql[i] (where sql[i] == '?' and sql[i+1] != '?')
// is part of an unambiguous multi-character PostgreSQL operator (@?, ?|, ?&, ?#, ?||, ?-|).
func IsPostgresMultiCharQuestionOperator(sql string, i int) bool {
	if i > 0 && sql[i-1] == '@' {
		return true
	}
	if i+1 < len(sql) {
		switch sql[i+1] {
		case '|', '&', '#':
			return true
		case '-':
			if i+2 < len(sql) && sql[i+2] == '|' {
				return true
			}
		}
	}
	return false
}

// ScanLexicalRegion checks whether sql[i] opens a quoted string literal, quoted identifier,
// dollar-quoted string, or SQL comment under dialect's lexical rules, returning the exclusive end
// offset of that region when matched.
//
// An empty dialect ("") enables generic display/Raw rules: backslash escapes in '...' / "...",
// backtick identifiers, bracket identifiers, dollar-quoted strings, and SQL comments.
func ScanLexicalRegion(sql string, i int, dialect string) (int, bool) {
	char := sql[i]

	switch char {
	case '\'':
		backslashEscapes := false
		switch dialect {
		case DialectPostgres:
			backslashEscapes = IsPostgresEscapeStringPrefix(sql, i)
		case DialectSqlServer, DialectSqlite:
			backslashEscapes = false
		default:
			backslashEscapes = true
		}
		return scanDelimitedQuote(sql, i, '\'', backslashEscapes), true

	case '"':
		backslashEscapes := dialect == "" || dialect == DialectMySQL
		return scanDelimitedQuote(sql, i, '"', backslashEscapes), true

	case '`':
		// In PostgreSQL scan.l, backtick is an operator character rather than an identifier quote;
		// in SQL Server, identifiers use [...] or "...".
		if dialect == DialectPostgres || dialect == DialectSqlServer {
			return i, false
		}
		return scanDelimitedQuote(sql, i, '`', false), true

	case '[':
		// In PostgreSQL, [...] is ARRAY[...] constructor or subscript syntax, never an identifier.
		if dialect == DialectSqlServer || dialect == "" {
			return scanDelimitedQuote(sql, i, ']', false), true
		}
		return i, false

	case '$':
		if dialect == DialectPostgres || dialect == "" {
			if delim, ok := matchPostgresDollarQuoteDelimiter(sql, i); ok {
				bodyStart := i + len(delim)
				if closeOffset := strings.Index(sql[bodyStart:], delim); closeOffset >= 0 {
					return bodyStart + closeOffset + len(delim), true
				}
				return len(sql), true
			}
		}
		return i, false

	case '-':
		if i+1 < len(sql) && sql[i+1] == '-' {
			// MySQL requires whitespace or control character (or EOF) after "--", whereas standard
			// SQL (Postgres, SQL Server, SQLite) treats "--" unconditionally as a line comment.
			if dialect == DialectMySQL && i+2 < len(sql) && sql[i+2] > ' ' {
				return i, false
			}
			j := i + 2
			for j < len(sql) && sql[j] != '\n' {
				j++
			}
			if j < len(sql) {
				j++
			}
			return j, true
		}
		return i, false

	case '/':
		if i+1 < len(sql) && sql[i+1] == '*' {
			return scanBlockComment(sql, i, dialect == DialectPostgres || dialect == DialectSqlServer || dialect == ""), true
		}
		return i, false
	}

	return i, false
}

func scanDelimitedQuote(sql string, openIdx int, closeChar byte, backslashEscapes bool) int {
	for j := openIdx + 1; j < len(sql); j++ {
		c := sql[j]
		if backslashEscapes && c == '\\' && j+1 < len(sql) {
			j++
			continue
		}
		if c == closeChar {
			if j+1 < len(sql) && sql[j+1] == closeChar {
				j++
				continue
			}
			return j + 1
		}
	}
	return len(sql)
}

func scanBlockComment(sql string, openIdx int, allowNested bool) int {
	depth := 1
	j := openIdx + 2
	for j < len(sql) {
		if allowNested && sql[j] == '/' && j+1 < len(sql) && sql[j+1] == '*' {
			depth++
			j += 2
			continue
		}
		if sql[j] == '*' && j+1 < len(sql) && sql[j+1] == '/' {
			depth--
			j += 2
			if depth == 0 {
				return j
			}
			continue
		}
		j++
	}
	return len(sql)
}

// matchPostgresDollarQuoteDelimiter matches PostgreSQL scan.l's dolqdelim:
//
//	dolq_start   [A-Za-z\200-\377_]
//	dolq_cont    [A-Za-z\200-\377_0-9]
//	dolqdelim    \$({dolq_start}{dolq_cont}*)?\$
//
// Because dolq_start excludes digits, positional parameters like $1 or $1 + $2 never match.
func matchPostgresDollarQuoteDelimiter(sql string, i int) (string, bool) {
	if i+1 >= len(sql) || sql[i] != '$' {
		return "", false
	}
	if i > 0 && isPostgresIdentCont(sql[i-1]) {
		return "", false
	}
	if sql[i+1] == '$' {
		return "$$", true
	}
	if !isPostgresDollarTagStart(sql[i+1]) {
		return "", false
	}
	k := i + 2
	for k < len(sql) && isPostgresDollarTagCont(sql[k]) {
		k++
	}
	if k < len(sql) && sql[k] == '$' {
		return sql[i : k+1], true
	}
	return "", false
}

// IsPostgresEscapeStringPrefix reports whether the single quote at sql[quoteIdx] is immediately
// preceded by a standalone E/e token (PostgreSQL's E'...' C-style escape string literal).
func IsPostgresEscapeStringPrefix(sql string, quoteIdx int) bool {
	if quoteIdx == 0 {
		return false
	}
	prev := sql[quoteIdx-1]
	if prev != 'E' && prev != 'e' {
		return false
	}
	if quoteIdx == 1 {
		return true
	}
	return !isPostgresIdentCont(sql[quoteIdx-2])
}

func isASCIIDigit(char byte) bool {
	return char >= '0' && char <= '9'
}

func isPostgresDollarTagStart(char byte) bool {
	return (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || char == '_' || char >= 0x80
}

func isPostgresDollarTagCont(char byte) bool {
	return isPostgresDollarTagStart(char) || isASCIIDigit(char)
}

func isPostgresIdentCont(char byte) bool {
	return isPostgresDollarTagCont(char) || char == '$'
}
