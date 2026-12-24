package db

import (
	"strconv"
	"strings"

	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	dbdriver "github.com/gradii/framework/database/driver"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
)

// Expr is a raw SQL fragment. It is an alias for the query builder's Expression, so the two names
// denote the same type: callers of this package need not import the builder directly, and a value
// built under either name is accepted everywhere an Expression is - by the builder's IsExpression
// and ExpressionValue type switches and by renderLiteral's interpolation switch alike.
type Expr = querybuilder.Expression

// Raw creates a raw SQL fragment.
//
// Laravel's DB::raw() takes only a string, with bindings supplied separately by whereRaw and
// friends. Goravel's Raw also accepts arguments, so they are rendered into the fragment here; a
// caller that needs parameterisation should use WhereRaw with its bindings instead.
func Raw(expr string, args ...any) any {
	if len(args) == 0 {
		return querybuilder.Raw(expr)
	}

	return querybuilder.Raw(interpolate(expr, args))
}

// explainWithDriver uses the same scalar escaping as DB.Escape, then substitutes the
// placeholders already prepared for database/sql. Expressions prevent a second quoting pass.
func explainWithDriver(statement string, bindings []any, driver string, dialects ...contractsdriver.Dialect) (string, error) {
	var dialect contractsdriver.Dialect
	if len(dialects) > 0 {
		dialect = dialects[0]
	}
	escaped := make([]any, len(bindings))
	for i, value := range bindings {
		switch scalar := value.(type) {
		case bool:
			value = 0
			if scalar {
				value = 1
			}
		}
		_, binary := value.([]byte)
		literal, err := dbdriver.EscapeWithDialect(dialect, driver, value, binary)
		if err != nil {
			return "", err
		}
		escaped[i] = querybuilder.Raw(literal)
	}
	return interpolateWithDialect(statement, escaped, core.CanonicalDialect(driver)), nil
}

// interpolate replaces each placeholder with a literal rendering of the argument.
func interpolate(expr string, args []any) string {
	return interpolateWithDialect(expr, args, "")
}

func interpolateWithDialect(expr string, args []any, dialect string) string {
	if len(args) == 0 {
		return expr
	}

	if prefix := numberedPlaceholderPrefix(expr, dialect); prefix != "" {
		return interpolateNumbered(expr, args, prefix)
	}

	var out strings.Builder
	index := 0
	for i := 0; i < len(expr); {
		if end, ok := core.ScanLexicalRegion(expr, i, dialect); ok {
			out.WriteString(expr[i:end])
			i = end
			continue
		}

		char := expr[i]
		if char == '?' && i+1 < len(expr) && expr[i+1] == '?' {
			out.WriteString("??")
			i += 2
			continue
		}
		if char == '?' && dialect == core.DialectPostgres && core.IsPostgresMultiCharQuestionOperator(expr, i) {
			out.WriteByte('?')
			i++
			continue
		}
		if char == '?' && index < len(args) {
			out.WriteString(renderLiteral(args[index]))
			index++
			i++
			continue
		}

		out.WriteByte(char)
		i++
	}

	return out.String()
}

// numberedPlaceholderPrefix reports the numbered placeholder form expr carries: "$" for PostgreSQL,
// "@p" for SQL Server (go-mssqldb), or "" for positional "?".
//
// Scanning shares core.ScanLexicalRegion so quoted strings, E'...', dollar-quoted strings ($$...$$
// and $tag$...$tag$), quoted identifiers, and SQL comments (-- and nested /* ... */) never trigger
// false-positive numbered placeholder detection.
func numberedPlaceholderPrefix(expr string, dialect string) string {
	switch dialect {
	case core.DialectPostgres:
		if core.HasNativePostgresPlaceholders(expr) {
			return "$"
		}
		return ""
	case core.DialectSqlServer:
		for i := 0; i < len(expr); {
			if end, ok := core.ScanLexicalRegion(expr, i, core.DialectSqlServer); ok {
				i = end
				continue
			}
			if core.IsSqlServerParameterTokenAt(expr, i) {
				return "@p"
			}
			i++
		}
		return ""
	case core.DialectMySQL, core.DialectSqlite:
		return ""
	}

	sawDollarInBracket := false
	for i := 0; i < len(expr); {
		// When dialect is unspecified (e.g. db.Explain), [...] could be either PostgreSQL ARRAY[$1, $2]
		// or a SQL Server bracketed identifier [cost$1] / [@p1]. Record $N inside [...] tentatively and
		// keep scanning so a top-level @pN on SQL Server still wins.
		if expr[i] == '[' {
			j := i + 1
			for j < len(expr) {
				if expr[j] == ']' {
					if j+1 < len(expr) && expr[j+1] == ']' {
						j += 2
						continue
					}
					j++
					break
				}
				if end, ok := core.ScanLexicalRegion(expr, j, core.DialectPostgres); ok {
					j = end
					continue
				}
				if core.IsPostgresParameterTokenAt(expr, j) {
					sawDollarInBracket = true
				}
				j++
			}
			i = j
			continue
		}

		if expr[i] == '`' {
			end, _ := core.ScanLexicalRegion(expr, i, "")
			i = end
			continue
		}

		// Both numbered placeholder dialects (PostgreSQL $N and SQL Server @pN) follow standard SQL
		// string quoting ('C:\' closes at the second quote; only PostgreSQL E'...' uses backslash escapes).
		if end, ok := core.ScanLexicalRegion(expr, i, core.DialectPostgres); ok {
			i = end
			continue
		}

		if core.IsPostgresParameterTokenAt(expr, i) {
			return "$"
		}
		if core.IsSqlServerParameterTokenAt(expr, i) {
			return "@p"
		}
		i++
	}

	if sawDollarInBracket {
		return "$"
	}

	return ""
}

func isDigit(char byte) bool {
	return char >= '0' && char <= '9'
}

// interpolateNumbered renders "$<n>" or "@p<n>" placeholders by their 1-based ordinal while leaving
// literals, identifiers, dollar-quoted strings, and SQL comments untouched.
func interpolateNumbered(expr string, args []any, prefix string) string {
	dialect := core.DialectPostgres
	if prefix == "@p" {
		dialect = core.DialectSqlServer
	}

	var out strings.Builder
	for i := 0; i < len(expr); {
		if end, ok := core.ScanLexicalRegion(expr, i, dialect); ok {
			out.WriteString(expr[i:end])
			i = end
			continue
		}

		matched := false
		if prefix == "$" {
			matched = core.IsPostgresParameterTokenAt(expr, i)
		} else {
			matched = core.IsSqlServerParameterTokenAt(expr, i)
		}
		if !matched {
			out.WriteByte(expr[i])
			i++
			continue
		}

		end := i + len(prefix)
		for end < len(expr) && isDigit(expr[end]) {
			end++
		}

		number, err := strconv.Atoi(expr[i+len(prefix) : end])
		if err != nil || number < 1 || number > len(args) {
			out.WriteString(expr[i:end])
			i = end
			continue
		}

		out.WriteString(renderLiteral(args[number-1]))
		i = end
	}

	return out.String()
}

// renderLiteral shares the SQL preview value formatter with query grammars.
func renderLiteral(value any) string { return core.RenderLiteral(value) }
