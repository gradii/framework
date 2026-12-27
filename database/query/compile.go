package query

import (
	"encoding/json"
	"strings"

	"github.com/gradii/framework/database/query/core"
)

// ToSelectSQL compiles a select statement and its bindings.
func (b *Builder) ToSelectSQL() (string, []any) {
	if b.grammar == nil {
		return "", nil
	}

	b.ApplyBeforeQueryCallbacks()

	return b.grammar.CompileSelect(b), b.GetBindings()
}

// ToInsertSQL compiles an insert statement and its bindings.
func (b *Builder) ToInsertSQL(values []map[string]any) (string, []any) {
	if b.grammar == nil {
		return "", nil
	}

	b.ApplyBeforeQueryCallbacks()

	return b.grammar.CompileInsert(b, values), CleanBindings(insertBindings(values, nil))
}

// ToInsertGetIdSQL compiles an insert that returns the generated id. The values may be an ordered
// InsertValues, which fixes the column order Laravel keeps for a single insertGetId record, or a
// []map[string]any, whose columns are ordered by name (the historic map-shaped behaviour).
func (b *Builder) ToInsertGetIdSQL(values any, sequence string) (string, []any) {
	if b.grammar == nil {
		return "", nil
	}

	b.ApplyBeforeQueryCallbacks()

	records, columns := insertGetIdRecords(values)
	if len(columns) > 0 {
		b.State().InsertColumns = columns
		defer func() { b.State().InsertColumns = nil }()
	}

	return b.grammar.CompileInsertGetId(b, records, sequence), CleanBindings(insertBindings(records, columns))
}

// insertGetIdRecords normalises the argument ToInsertGetIdSQL accepts into an ordered []map[string]any
// plus the column order CompileInsert should use. An InsertValues (an ordered record) fixes the column
// order; a []map[string]any leaves it nil, so CompileInsert and insertBindings fall back to sorting.
func insertGetIdRecords(values any) ([]map[string]any, []string) {
	switch v := values.(type) {
	case nil:
		return nil, nil
	case core.InsertValues:
		if len(v) == 0 {
			return nil, nil
		}

		record := make(map[string]any, len(v))
		columns := make([]string, 0, len(v))
		for _, pair := range v {
			record[pair.Column] = pair.Value
			columns = append(columns, pair.Column)
		}

		return []map[string]any{record}, columns
	case []map[string]any:
		return v, nil
	default:
		return nil, nil
	}
}

// ToInsertOrIgnoreSQL compiles an insert that ignores conflicts.
func (b *Builder) ToInsertOrIgnoreSQL(values []map[string]any) (string, []any) {
	if b.grammar == nil {
		return "", nil
	}

	b.ApplyBeforeQueryCallbacks()

	return b.grammar.CompileInsertOrIgnore(b, values), CleanBindings(insertBindings(values, nil))
}

// ToUpsertSQL compiles an upsert statement and its bindings.
func (b *Builder) ToUpsertSQL(values []map[string]any, uniqueBy []string, update []core.UpsertUpdate) (string, []any) {
	if b.grammar == nil {
		return "", nil
	}

	b.ApplyBeforeQueryCallbacks()

	bindings := insertBindings(values, nil)
	for _, item := range update {
		if item.Bound {
			bindings = append(bindings, item.Value)
		}
	}

	return b.grammar.CompileUpsert(b, values, uniqueBy, update), CleanBindings(bindings)
}

// ToUpdateSQL compiles an update statement and its bindings. The values may be an ordered UpdateValues
// (Laravel's update array, whose insertion order fixes the SET list) or a plain map[string]any, which is
// ordered by column name. The binding order matches the SQL: set values first, then the where clause,
// exactly as Grammar::prepareBindingsForUpdate produces.
func (b *Builder) ToUpdateSQL(values any) (string, []any) {
	if b.grammar == nil {
		return "", nil
	}

	b.ApplyBeforeQueryCallbacks()

	ordered, err := b.prepareUpdateValues(values)
	if err != nil {
		b.setError(err)
		return "", nil
	}
	compiled, contributions, err := b.resolveUpdateValues(ordered)
	if err != nil {
		b.setError(err)
		return "", nil
	}

	return b.grammar.CompileUpdate(b, compiled), CleanBindings(b.grammar.PrepareBindingsForUpdate(b.State().Bindings, contributions))
}

func (b *Builder) prepareUpdateValues(values any) (core.UpdateValues, error) {
	// Ordered updates belong to the caller. Normalizing a Valuer must not replace its entries in place.
	ordered := append(core.UpdateValues(nil), updateValuesFrom(values)...)
	for i, value := range ordered {
		if IsExpression(value.Value) {
			continue
		}
		if _, query := value.Value.(*Builder); query {
			continue
		}
		if b.grammar.IsJsonSelector(value.Column) {
			normalized, err := core.NormalizeJSONValue(CastBinding(value.Value))
			if err != nil {
				return nil, err
			}
			ordered[i].Value = normalized
		} else if core.IsArrayValue(value.Value) {
			if _, err := json.Marshal(value.Value); err != nil {
				return nil, err
			}
		}
	}
	return ordered, nil
}

// resolveUpdateValues splits the update assignments so a query-valued assignment compiles as a
// parenthesised subquery while its bindings travel as a binding contribution. Mirrors the mapping
// Builder::update() performs before compileUpdate()/prepareBindingsForUpdate(): a value that is a
// Builder becomes Expression("(subSql)") carrying the sub-select's bindings, and every other value is
// carried unchanged. Only a *Builder is resolved, matching Laravel's `instanceof Builder` guard.
func (b *Builder) resolveUpdateValues(ordered core.UpdateValues) (core.UpdateValues, core.UpdateValues, error) {
	compiled := make(core.UpdateValues, len(ordered))
	contributions := make(core.UpdateValues, len(ordered))

	for i, value := range ordered {
		compiled[i] = value
		contributions[i] = value

		if query, ok := value.Value.(*Builder); ok {
			sql, bindings, err := b.parseSub(query)
			if err != nil {
				return nil, nil, err
			}
			compiled[i] = core.UpdateValue{Column: value.Column, Value: Expression{Value: "(" + sql + ")"}}
			contributions[i] = core.UpdateValue{Column: value.Column, Value: core.SubQueryBindings{Values: bindings}}
		}
	}

	return compiled, contributions, nil
}

// ToDeleteSQL compiles a delete statement and its bindings.
func (b *Builder) ToDeleteSQL() (string, []any) {
	if b.grammar == nil {
		return "", nil
	}

	b.ApplyBeforeQueryCallbacks()

	return b.grammar.CompileDelete(b), b.grammar.PrepareBindingsForDelete(b.State().Bindings)
}

// ToExistsSQL compiles an exists statement and its bindings.
func (b *Builder) ToExistsSQL() (string, []any) {
	if b.grammar == nil {
		return "", nil
	}

	b.ApplyBeforeQueryCallbacks()

	return b.grammar.CompileExists(b), b.GetBindings()
}

// ToAggregateSQL compiles an aggregate select and its bindings. The aggregate is applied to a copy
// so the builder itself is left unchanged.
//
// The copy mirrors what Laravel's aggregate() does before it compiles:
//
//	$this->cloneWithout($this->unions || $this->havings ? [] : ['columns'])
//	     ->cloneWithoutBindings($this->unions || $this->havings ? [] : ['select'])
//	     ->setAggregate($function, $columns)
//	     ->get($columns);
//
// Without unions or havings the select list is dropped and, with it, the select bindings: the
// compiled aggregate selects no columns of its own (compileColumns is skipped whenever an aggregate
// is set), so a subselect that contributed a "select" binding no longer has a placeholder in the
// SQL and must not hand its value to the executor. With unions or havings the select list survives
// inside the derived table, so its bindings must survive with it.
//
// setAggregate() also drops the orders and their bindings when the query has no groups, which is
// why an aggregate over an ordered query compiles without an order by clause.
func (b *Builder) ToAggregateSQL(aggregate core.Aggregate) (string, []any) {
	if b.grammar == nil {
		return "", nil
	}

	clone := b.Clone()
	if len(clone.State().Unions) == 0 && len(clone.State().Havings) == 0 {
		preserveSelectBindings := false
		if len(clone.State().Bindings["select"]) > 0 {
			for _, col := range aggregate.Columns {
				if IsExpression(col) && (!core.IsUnboundExpression(col) || strings.Contains(core.GetValueString(col), "?")) {
					preserveSelectBindings = true
					break
				}
			}
		}
		clone.State().Columns = nil
		if !preserveSelectBindings {
			if _, ok := clone.State().Bindings["select"]; ok {
				clone.State().Bindings["select"] = []any{}
			}
		}
	}

	clone.State().Aggregate = &aggregate

	if len(clone.State().Groups) == 0 {
		clone.State().Orders = nil
		if _, ok := clone.State().Bindings["order"]; ok {
			clone.State().Bindings["order"] = []any{}
		}
	}

	return b.compileClonedSelect(clone)
}

func (b *Builder) compileClonedSelect(clone *Builder) (string, []any) {
	statement, bindings := clone.ToSelectSQL()
	if err := clone.Error(); err != nil {
		b.setError(err)
	}
	return statement, bindings
}

// clearBindings empties the named binding slots in place on an already-cloned builder.
func (b *Builder) clearBindings(types ...string) {
	for _, t := range types {
		if _, ok := b.State().Bindings[t]; ok {
			b.State().Bindings[t] = []any{}
		}
	}
}

// GetCountForPagination compiles the count statement a paginator runs to learn how many rows a page
// is drawn from. It mirrors the compiler half of Builder::getCountForPagination, i.e.
// Builder::runPaginationCountQuery: the count is built on a clone, so the receiver's own clauses and
// bindings survive untouched, and it returns the compiled SQL and its bindings rather than an int
// because this builder has no execution side.
//
// With neither groups nor havings the count runs directly against the table, dropping the select
// list, the orders and the limit/offset (and the matching select and order bindings) so the statement
// is a plain "select count(...) as aggregate from ...". With unions the count wraps the union in a
// derived table named "temp_table", dropping only the union orders, limit and offset so the union
// itself survives. A grouped or having query is counted by wrapping the grouped select as a derived
// table named "aggregate_table" and counting its rows, which is what makes grouped pagination count
// groups rather than rows.
func (b *Builder) GetCountForPagination(columns ...any) (string, []any) {
	if b.grammar == nil {
		return "", nil
	}

	if len(columns) == 0 {
		columns = []any{"*"}
	}

	if len(b.State().Groups) > 0 || len(b.State().Havings) > 0 {
		clone := b.CloneWithout("orders", "limit", "offset")
		clone.clearBindings("order")

		if clone.State().Columns == nil && len(b.State().Joins) > 0 {
			clone.Select(fromWildcard(clone.State().From))
		}

		query := b.NewQuery()
		query.From(Expression{Value: "(" + clone.ToSQL() + ") as " + b.grammar.Wrap("aggregate_table")}, "")
		if err := clone.Error(); err != nil {
			b.setError(err)
			return "", nil
		}
		query.MergeBindings(clone)
		query.SetAggregate("count", b.withoutSelectAliases(columns))

		return b.compileClonedSelect(query)
	}

	var without, withoutBindings []string
	if len(b.State().Unions) > 0 {
		without = []string{"unionOrders", "unionLimit", "unionOffset"}
		withoutBindings = []string{"unionOrder"}
	} else {
		without = []string{"columns", "orders", "limit", "offset"}
		withoutBindings = []string{"select", "order"}
	}

	clone := b.CloneWithout(without...)
	clone.clearBindings(withoutBindings...)
	clone.SetAggregate("count", b.withoutSelectAliases(columns))

	return b.compileClonedSelect(clone)
}

// withoutSelectAliases strips a trailing " as <alias>" from each string column so a count can wrap
// the underlying column. Mirrors Builder::withoutSelectAliases().
func (b *Builder) withoutSelectAliases(columns []any) []any {
	out := make([]any, len(columns))
	for i, column := range columns {
		if s, ok := column.(string); ok {
			if pos := strings.Index(strings.ToLower(s), " as "); pos != -1 {
				out[i] = s[:pos]
				continue
			}
		}
		out[i] = column
	}

	return out
}

// ToTruncateSQL compiles the truncate statements. SQLite needs two.
func (b *Builder) ToTruncateSQL() []core.Statement {
	if b.grammar == nil {
		return nil
	}

	b.ApplyBeforeQueryCallbacks()

	return b.grammar.CompileTruncate(b)
}

// insertBindings returns the values of every record in the column order CompileInsert uses. A nil
// columns means a map-shaped insert, whose columns come from the first record's sorted keys (Go maps
// are unordered); an ordered insertGetId passes its recorded columns so the bindings match its SQL.
func insertBindings(values []map[string]any, columns []string) []any {
	if len(values) == 0 {
		return nil
	}

	if columns == nil {
		columns = core.SortedKeys(values[0])
	}

	out := make([]any, 0, len(values)*len(columns))

	for _, record := range values {
		for _, column := range columns {
			out = append(out, record[column])
		}
	}

	return out
}

// ToInsertUsingSQL compiles the insert-using statement InsertUsing recorded and returns it with its
// bindings. It mirrors what Laravel hands to affectingStatement —
// grammar.compileInsertUsing(columns, sql) with cleanBindings(bindings). No dialect overrides
// compileInsertUsing: MySql, SQLite and Postgres each build their ignore variant on top of it in
// their own entry points rather than here.
func (b *Builder) ToInsertUsingSQL() (string, []any) {
	if b.grammar == nil || !b.insertUsingSet {
		return "", nil
	}

	b.ApplyBeforeQueryCallbacks()

	return b.grammar.CompileInsertUsing(b, b.insertUsingColumns, b.insertUsingSQL), b.insertUsingBindings
}

// ToInsertOrIgnoreUsingSQL compiles the insert-or-ignore-using statement InsertOrIgnoreUsing recorded
// and returns it with its bindings. It mirrors what Laravel hands to affectingStatement —
// grammar.compileInsertOrIgnoreUsing(columns, sql) with cleanBindings(bindings) — so the base and
// SqlServer grammars refuse and record errInsertIgnoreNotSupported, surfaced through Builder.Error().
func (b *Builder) ToInsertOrIgnoreUsingSQL() (string, []any) {
	if b.grammar == nil || !b.insertUsingSet {
		return "", nil
	}

	b.ApplyBeforeQueryCallbacks()

	return b.grammar.CompileInsertOrIgnoreUsing(b, b.insertUsingColumns, b.insertUsingSQL), b.insertUsingBindings
}
