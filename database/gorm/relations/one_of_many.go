package relations

import (
	"cmp"
	"strings"

	"github.com/gradii/framework/support/str"
)

// qualifyOneOfManySubSelectColumn returns column qualified with the one-of-many aggregate
// subselect's join alias — Eloquent's CanBeOneOfMany::qualifySubSelectColumn
// (CanBeOneOfMany.php:289-292, `$this->getRelationName().'.'.last(explode('.', $column))`).
// Any table prefix on column is stripped via lastColumnSegment, and the subselect alias mirrors
// database/gorm's oneOfManyAlias: snake_case of the relation name, with "_of_many" appended while
// it collides with the related or through table.
func qualifyOneOfManySubSelectColumn(r *relationQuery, column string) string {
	alias := oneOfManySubSelectAlias(cmp.Or(r.info.Name, r.name), r.info.RelatedTable, r.info.ThroughTable)

	return alias + "." + lastColumnSegment(column)
}

func oneOfManySubSelectAlias(name, relatedTable, throughTable string) string {
	alias := str.Of(name).Snake().String()
	if alias == "" {
		alias = "of_many"
	}
	for oneOfManyAliasCollides(alias, relatedTable, throughTable) {
		alias += "_of_many"
	}

	return alias
}

func oneOfManyAliasCollides(alias string, tables ...string) bool {
	for _, table := range tables {
		if name := unqualifiedTableName(table); name != "" && strings.EqualFold(alias, name) {
			return true
		}
	}

	return false
}

func unqualifiedTableName(table string) string {
	table = strings.TrimSpace(table)
	if table == "" {
		return ""
	}

	depth := 0
	lastAs := -1
	lower := strings.ToLower(table)
	for i := 0; i < len(lower); i++ {
		switch lower[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 && i+4 <= len(lower) && lower[i:i+4] == " as " {
				lastAs = i
			}
		}
	}
	if lastAs >= 0 {
		rest := strings.TrimSpace(table[lastAs+4:])
		if fields := strings.Fields(rest); len(fields) > 0 {
			return trimSQLIdentifierQuotes(fields[0])
		}

		return ""
	}
	if strings.HasPrefix(table, "(") {
		return ""
	}
	if fields := strings.Fields(table); len(fields) > 0 {
		table = fields[0]
	}
	if idx := strings.LastIndex(table, "."); idx >= 0 {
		table = strings.TrimSpace(table[idx+1:])
	}

	return trimSQLIdentifierQuotes(table)
}

func trimSQLIdentifierQuotes(ident string) string {
	return strings.Trim(strings.TrimSpace(ident), "`\"[]")
}
