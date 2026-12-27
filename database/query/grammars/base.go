package grammars

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/database/schema"
	"github.com/gradii/framework/errors"
)

// SelectComponents is Laravel's $selectComponents order. The grammar compiles in this order.
var SelectComponents = []string{
	"aggregate", "columns", "from", "indexHint", "joins", "wheres",
	"groups", "havings", "orders", "limit", "offset", "lock",
}

var leadingBoolean = regexp.MustCompile(`(?i)^(and|or) `)

// aliasedValueSeparator is Laravel wrapAliasedValue's preg_split('/\s+as\s+/i').
var aliasedValueSeparator = regexp.MustCompile(`(?i)\s+as\s+`)

// BaseGrammar implements the shared parts of Laravel's query grammar. Dialects embed it and
// override only the methods whose SQL differs. Go embedding does not dispatch virtually, so
// BaseGrammar keeps a self reference to the concrete dialect and routes shared logic through it.
type BaseGrammar struct {
	self   Grammar
	wrap   *schema.Wrap
	prefix string
	escape func(any, bool) string
}

// NewBaseGrammar creates the shared grammar. Call Attach with the concrete dialect afterwards.
func NewBaseGrammar(prefix string) *BaseGrammar {
	g := &BaseGrammar{wrap: schema.NewWrap(prefix), prefix: prefix}
	// The base quotes with double quotes, mirroring Grammar::wrapValue(). Dialects replace this
	// with their own wrapper, for example backticks for MySQL and brackets for SQL Server.
	g.wrap.SetValueWrapper(func(value string) string {
		if value == "*" {
			return value
		}
		return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
	})
	return g
}

// Attach wires the concrete dialect so shared implementations reach its overrides.
func (g *BaseGrammar) Attach(self Grammar) { g.self = self }

// dialect returns the concrete grammar, or the base when Attach was not called.
func (g *BaseGrammar) dialect() Grammar {
	if g.self != nil {
		return g.self
	}
	return g
}

// SetValueWrapper sets the dialect's identifier quoting.
func (g *BaseGrammar) SetValueWrapper(wrapper func(string) string) { g.wrap.SetValueWrapper(wrapper) }

// JsonFieldAndPath returns the quoted field and JSON path for an external dialect.
func (g *BaseGrammar) JsonFieldAndPath(value string) (string, string) {
	return g.wrap.JsonFieldAndPath(value)
}

// Prefix returns the table prefix.
func (g *BaseGrammar) Prefix() string { return g.prefix }

// --- wrapping and parameters ---

func (g *BaseGrammar) dialectHasQuestionOperator() bool {
	for _, op := range g.dialect().GetOperators() {
		if op == "?" {
			return true
		}
	}
	return false
}

func (g *BaseGrammar) isPostgresQuery(b core.Query) bool {
	if b != nil && core.CanonicalDialect(b.State().Driver) == core.DialectPostgres {
		return true
	}
	return g.dialectHasQuestionOperator()
}

func (g *BaseGrammar) renderExpressionValue(value any, forcePostgres bool) string {
	raw := core.ExpressionValue(value)
	if core.IsUnboundExpression(value) && (forcePostgres || g.dialectHasQuestionOperator()) {
		return core.EscapePostgresUnboundQuestionMarks(raw)
	}
	return raw
}

func (g *BaseGrammar) escapePostgresUnboundItems(b core.Query, items []any) []any {
	if !g.isPostgresQuery(b) || g.dialectHasQuestionOperator() {
		return items
	}
	var copied []any
	for i, item := range items {
		if core.IsUnboundExpression(item) {
			escaped := core.EscapePostgresUnboundQuestionMarks(core.ExpressionValue(item))
			if escaped != core.ExpressionValue(item) {
				if copied == nil {
					copied = append([]any(nil), items...)
				}
				copied[i] = core.Expression{Value: escaped, Unbound: true}
			}
		}
	}
	if copied != nil {
		return copied
	}
	return items
}

func (g *BaseGrammar) escapePostgresUnboundTable(b core.Query, table any) any {
	if g.isPostgresQuery(b) && !g.dialectHasQuestionOperator() && core.IsUnboundExpression(table) {
		return core.Expression{
			Value:   core.EscapePostgresUnboundQuestionMarks(core.ExpressionValue(table)),
			Unbound: true,
		}
	}
	return table
}

// Wrap quotes a column or value. Mirrors Grammar::wrap(): an expression is taken as written, an
// aliased string is wrapped on both sides of its " as " connector — Laravel's wrapAliasedValue,
// which runs before the JSON-selector test — and anything else is quoted segment by segment.
func (g *BaseGrammar) Wrap(value any) string {
	if core.IsExpression(value) {
		return g.renderExpressionValue(value, false)
	}

	if s, ok := value.(string); ok {
		// Laravel's wrapAliasedValue splits the value on /\s+as\s+/i and wraps the first two
		// segments, re-emitting the connector as " as ": the split consumes the whole whitespace
		// run, and anything past a second connector is dropped (preg_split's third segment is
		// never wrapped). The stripos gate stays the literal " as ", so a tab-separated "as" is
		// not an alias.
		if strings.Contains(strings.ToLower(s), " as ") {
			if matches := aliasedValueSeparator.FindAllStringIndex(s, 2); len(matches) > 0 {
				alias := s[matches[0][1]:]
				if len(matches) > 1 {
					alias = s[matches[0][1]:matches[1][0]]
				}

				return g.Wrap(s[:matches[0][0]]) + " as " + g.WrapValue(alias)
			}
		}

		if g.dialect().IsJsonSelector(s) {
			return g.dialect().WrapJsonSelector(s)
		}
		return g.wrap.Column(s)
	}

	return fmt.Sprint(value)
}

// WrapTable quotes a table. Mirrors Grammar::wrapTable().
func (g *BaseGrammar) WrapTable(table any) string {
	if core.IsExpression(table) {
		return g.renderExpressionValue(table, false)
	}

	if s, ok := table.(string); ok {
		return g.wrap.Table(s)
	}

	return fmt.Sprint(table)
}

// GetValue returns an expression's raw SQL. Mirrors Grammar::getValue().
func (g *BaseGrammar) GetValue(expression core.Expression) string {
	return g.renderExpressionValue(expression, false)
}

// Parameter returns the placeholder for a value. Mirrors Grammar::parameter().
func (g *BaseGrammar) Parameter(value any) string {
	if core.IsExpression(value) {
		return g.renderExpressionValue(value, false)
	}

	return "?"
}

// Parameterize joins placeholders with a comma. Mirrors Grammar::parameterize().
func (g *BaseGrammar) Parameterize(values []any) string {
	parts := make([]string, len(values))
	for i, value := range values {
		parts[i] = g.dialect().Parameter(value)
	}

	return strings.Join(parts, ", ")
}

// Columnize joins wrapped columns with a comma. Mirrors Grammar::columnize().
func (g *BaseGrammar) Columnize(columns []any) string {
	parts := make([]string, len(columns))
	for i, column := range columns {
		parts[i] = g.dialect().Wrap(column)
	}

	return strings.Join(parts, ", ")
}

// WrapValue quotes a single identifier. Mirrors Grammar::wrapValue().
func (g *BaseGrammar) WrapValue(value string) string { return g.wrap.Value(value) }

// GetOperators returns dialect specific operators. The base adds none.
func (g *BaseGrammar) GetOperators() []string { return nil }

// GetBitwiseOperators returns dialect specific bitwise operators. The base adds none.
func (g *BaseGrammar) GetBitwiseOperators() []string { return nil }

// GetDateFormat returns the dialect date format. Mirrors Grammar::getDateFormat().
func (g *BaseGrammar) GetDateFormat() string { return "Y-m-d H:i:s" }

// IsJsonSelector reports whether a value is a JSON selector. Mirrors Grammar::isJsonSelector().
func (g *BaseGrammar) IsJsonSelector(value string) bool { return strings.Contains(value, "->") }

// PrepareBindingForJsonContains normalises a JSON contains binding. The base json-encodes the value,
// matching Grammar::prepareBindingForJsonContains(); SQLite and SQL Server override to pass scalars
// through unchanged.
func (g *BaseGrammar) PrepareBindingForJsonContains(value any) any {
	encoded, err := json.Marshal(value)
	if err != nil {
		return value
	}

	return string(encoded)
}

// PrepareWhereLikeBinding normalises a like binding. The base is an identity.
func (g *BaseGrammar) PrepareWhereLikeBinding(value string, caseSensitive bool) string { return value }

// PrepareBindingsForUpdate mirrors Grammar::prepareBindingsForUpdate().
func (g *BaseGrammar) PrepareBindingsForUpdate(bindings map[string][]any, values core.UpdateValues) []any {
	out := append([]any{}, bindings["join"]...)

	for _, value := range values {
		out = g.AppendUpdateValueBinding(out, value.Value)
	}

	for _, typ := range core.BindingTypes {
		if typ == "select" || typ == "join" {
			continue
		}
		out = append(out, bindings[typ]...)
	}

	return out
}

// AppendUpdateValueBinding appends one assignment's binding contribution to out. A subquery value
// contributes the bindings of its sub-select, spliced in at the assignment's position, which is what
// Grammar::prepareBindingsForUpdate()'s Arr::flatten does to the bindings closure Builder::update()
// stores for a query value.
func (g *BaseGrammar) AppendUpdateValueBinding(out []any, value any) []any {
	if sub, ok := value.(core.SubQueryBindings); ok {
		return append(out, sub.Values...)
	}

	return append(out, value)
}

// PrepareBindingsForDelete mirrors Grammar::prepareBindingsForDelete().
func (g *BaseGrammar) PrepareBindingsForDelete(bindings map[string][]any) []any {
	var out []any
	for _, typ := range core.BindingTypes {
		if typ == "select" {
			continue
		}
		out = append(out, bindings[typ]...)
	}

	return out
}

// --- select ---

// SelectComponents returns the clause order this dialect compiles in.
// Mirrors Grammar::$selectComponents.
func (g *BaseGrammar) SelectComponents() []string { return SelectComponents }

// CompileSelect compiles a select statement. Mirrors Grammar::compileSelect().
func (g *BaseGrammar) CompileSelect(b core.Query) string {
	if b.State().RawSQLSet {
		return b.State().RawSQL
	}

	d := g.dialect()

	if (len(b.State().Unions) > 0 || len(b.State().Havings) > 0) && b.State().Aggregate != nil {
		return d.CompileUnionAggregate(b)
	}

	// A "group limit" compiles to a different shape entirely: Laravel short-circuits to
	// compileGroupLimit before touching the normal component list. The Go builder mirrors
	// Laravel's isset($query->groupLimit) with the groupLimitSet presence flag.
	if b.State().GroupLimitSet {
		if b.State().Columns == nil {
			b.State().Columns = []any{"*"}
		}

		return d.CompileGroupLimit(b)
	}

	original := b.State().Columns
	if b.State().Columns == nil {
		b.State().Columns = []any{"*"}
	}

	sql := strings.TrimSpace(strings.Join(d.CompileComponents(b), " "))

	if len(b.State().Unions) > 0 {
		sql = d.WrapUnion(sql) + " " + d.CompileUnions(b)
	}

	b.State().Columns = original

	return sql
}

// CompileComponents compiles each set component in Laravel's fixed order.
// Mirrors Grammar::compileComponents().
func (g *BaseGrammar) CompileComponents(b core.Query) []string {
	d := g.dialect()
	order := d.SelectComponents()
	out := make([]string, 0, len(order))

	for _, component := range order {
		var compiled string

		switch component {
		case "aggregate":
			if b.State().Aggregate == nil {
				continue
			}
			compiled = d.CompileAggregate(b, *b.State().Aggregate)
		case "columns":
			if b.State().Columns == nil {
				continue
			}
			compiled = d.CompileColumns(b, b.State().Columns)
		case "from":
			if b.State().From == nil {
				continue
			}
			compiled = d.CompileFrom(b, b.State().From)
		case "indexHint":
			hint := b.State().IndexHint
			if hint == nil {
				continue
			}
			compiled = d.CompileIndexHint(b, hint)
			if b.Error() != nil {
				return nil
			}
			if compiled != "" && !ValidIndexHintName(hint.Index, d.Wrap("a") == "`a`") {
				b.SetError(errors.QueryIndexNameInvalid)
				return nil
			}
		case "joins":
			if len(b.State().Joins) == 0 {
				continue
			}
			compiled = d.CompileJoins(b, b.State().Joins)
		case "wheres":
			if len(b.State().Wheres) == 0 {
				continue
			}
			compiled = d.CompileWheres(b)
		case "groups":
			if len(b.State().Groups) == 0 {
				continue
			}
			compiled = d.CompileGroups(b, b.State().Groups)
		case "havings":
			if len(b.State().Havings) == 0 {
				continue
			}
			compiled = d.CompileHavings(b)
		case "orders":
			if len(b.State().Orders) == 0 {
				continue
			}
			compiled = d.CompileOrders(b, b.State().Orders)
		case "limit":
			if b.State().Limit == nil {
				continue
			}
			compiled = d.CompileLimit(b, b.State().Limit)
		case "offset":
			if b.State().Offset == nil {
				continue
			}
			compiled = d.CompileOffset(b, b.State().Offset)
		case "lock":
			if b.State().Lock == nil {
				continue
			}
			compiled = d.CompileLock(b, b.State().Lock)
		}

		if compiled != "" {
			out = append(out, compiled)
		}
	}

	return out
}

// CompileAggregate mirrors Grammar::compileAggregate().
func (g *BaseGrammar) CompileAggregate(b core.Query, aggregate core.Aggregate) string {
	column := g.dialect().Columnize(aggregate.Columns)

	if len(b.State().DistinctColumns) > 0 {
		column = "distinct " + g.dialect().Columnize(b.State().DistinctColumns)
	} else if b.State().Distinct && column != "*" {
		column = "distinct " + column
	}

	return "select " + aggregate.Function + "(" + column + ") as aggregate"
}

// CompileColumns mirrors Grammar::compileColumns().
func (g *BaseGrammar) CompileColumns(b core.Query, columns []any) string {
	if b.State().Aggregate != nil {
		return ""
	}

	selectClause := "select "
	if b.State().Distinct {
		selectClause = "select distinct "
	}

	return selectClause + g.dialect().Columnize(g.escapePostgresUnboundItems(b, columns))
}

// CompileFrom mirrors Grammar::compileFrom().
func (g *BaseGrammar) CompileFrom(b core.Query, table any) string {
	return "from " + g.dialect().WrapTable(g.escapePostgresUnboundTable(b, table))
}

// CompileIndexHint is dialect specific. The base compiles nothing.
func (g *BaseGrammar) CompileIndexHint(b core.Query, hint *core.IndexHint) string { return "" }

var indexHintNamePattern = regexp.MustCompile(`^[a-zA-Z0-9_$]+$`)

// ValidIndexHintName validates an index hint name against Laravel's /^[a-zA-Z0-9_$]+$/ guard.
// When allowList is true (MySQL), comma-separated trimmed index names are permitted.
func ValidIndexHintName(index string, allowList bool) bool {
	if !allowList {
		return indexHintNamePattern.MatchString(index)
	}
	parts := strings.Split(index, ",")
	for _, part := range parts {
		if !indexHintNamePattern.MatchString(strings.TrimSpace(part)) {
			return false
		}
	}
	return len(parts) > 0
}

// CompileJoins mirrors Grammar::compileJoins().
func (g *BaseGrammar) CompileJoins(b core.Query, joins []core.Join) string {
	d := g.dialect()
	parts := make([]string, 0, len(joins))

	for _, join := range joins {
		table := d.WrapTable(g.escapePostgresUnboundTable(b, join.JoinTable()))

		if len(join.State().Joins) > 0 {
			table = "(" + table + " " + d.CompileJoins(join, join.State().Joins) + ")"
		}

		if join.IsLateral() {
			compiled := d.CompileJoinLateral(join, table)
			if compiled == "" {
				// The dialect refused, as Grammar::compileJoinLateral throws a RuntimeException there.
				// The port records the refusal on the query instead of panicking.
				b.SetError(errLateralJoinNotSupported)
				continue
			}

			parts = append(parts, compiled)
			continue
		}

		parts = append(parts, strings.TrimSpace(join.JoinType()+" join "+table+" "+d.CompileWheres(join)))
	}

	return strings.Join(parts, " ")
}

// CompileGroups mirrors Grammar::compileGroups().
func (g *BaseGrammar) CompileGroups(b core.Query, groups []any) string {
	return "group by " + g.dialect().Columnize(g.escapePostgresUnboundItems(b, groups))
}

// CompileHavings mirrors Grammar::compileHavings().
func (g *BaseGrammar) CompileHavings(b core.Query) string {
	d := g.dialect()
	parts := make([]string, 0, len(b.State().Havings))

	for _, having := range b.State().Havings {
		parts = append(parts, having.Boolean+" "+d.CompileHaving(b, having))
	}

	return "having " + removeLeadingBoolean(strings.Join(parts, " "))
}

// CompileHaving mirrors Grammar::compileHaving().
func (g *BaseGrammar) CompileHaving(b core.Query, having core.Having) string {
	switch having.Type {
	case core.HavingRawType:
		raw := fmt.Sprint(having.SQL)
		if having.Unbound && g.isPostgresQuery(b) {
			return core.EscapePostgresUnboundQuestionMarks(raw)
		}
		return raw
	case core.HavingBetweenType:
		return g.compileHavingBetween(having)
	case core.HavingNullType:
		return g.dialect().Wrap(having.Column) + " is null"
	case core.HavingNotNullType:
		return g.dialect().Wrap(having.Column) + " is not null"
	case core.HavingExpressionType:
		if expr, ok := having.Column.(core.Expression); ok {
			return g.dialect().GetValue(expr)
		}
		return fmt.Sprint(having.Column)
	case core.HavingNestedType:
		if having.Query == nil {
			return ""
		}
		return "(" + strings.TrimPrefix(g.dialect().CompileHavings(having.Query), "having ") + ")"
	default:
		return g.dialect().Wrap(having.Column) + " " + having.Operator + " " + g.dialect().Parameter(having.Value)
	}
}

func (g *BaseGrammar) compileHavingBetween(having core.Having) string {
	between := "between"
	if having.Not {
		between = "not between"
	}

	min, max := core.FirstAndLast(having.Values)

	return g.dialect().Wrap(having.Column) + " " + between + " " + g.dialect().Parameter(min) + " and " + g.dialect().Parameter(max)
}

// CompileOrders mirrors Grammar::compileOrders().
func (g *BaseGrammar) CompileOrders(b core.Query, orders []core.Order) string {
	if len(orders) == 0 {
		return ""
	}

	parts := make([]string, 0, len(orders))
	for _, order := range orders {
		if order.SQL != nil || order.Type == core.OrderRawType {
			raw := core.GetValueString(order.SQL)
			if order.Unbound && g.isPostgresQuery(b) {
				raw = core.EscapePostgresUnboundQuestionMarks(raw)
			}
			parts = append(parts, raw)
			continue
		}
		parts = append(parts, g.dialect().Wrap(order.Column)+" "+order.Direction)
	}

	return "order by " + strings.Join(parts, ", ")
}

// CompileLimit mirrors Grammar::compileLimit().
func (g *BaseGrammar) CompileLimit(b core.Query, limit *int) string {
	if limit == nil {
		return ""
	}

	return "limit " + strconv.Itoa(*limit)
}

// CompileOffset mirrors Grammar::compileOffset().
func (g *BaseGrammar) CompileOffset(b core.Query, offset *int) string {
	if offset == nil {
		return ""
	}

	return "offset " + strconv.Itoa(*offset)
}

// CompileLock mirrors Grammar::compileLock().
func (g *BaseGrammar) CompileLock(b core.Query, value any) string {
	if s, ok := value.(string); ok {
		return s
	}

	// The boolean shortcuts — lockForUpdate() and sharedLock() — resolve here, which is what Laravel's
	// base grammar does; a dialect that spells the clauses differently overrides this.
	if locked, ok := value.(bool); ok {
		if locked {
			return "for update"
		}

		return "lock in share mode"
	}

	return ""
}

// CompileRandom mirrors Grammar::compileRandom().
func (g *BaseGrammar) CompileRandom(seed any) string { return "RANDOM()" }

// CompileRowNumber mirrors Grammar::compileRowNumber(), used by the group limit rewrite.
func (g *BaseGrammar) CompileRowNumber(partition string, orders string) string {
	over := strings.TrimSpace("partition by " + g.dialect().Wrap(partition) + " " + orders)

	return ", row_number() over (" + over + ") as " + g.dialect().Wrap("laravel_row")
}

// CompileGroupLimit mirrors Grammar::compileGroupLimit().
func (g *BaseGrammar) CompileGroupLimit(b core.Query) string {
	d := g.dialect()

	selectBindings := append(append([]any{}, b.State().Bindings["select"]...), b.State().Bindings["order"]...)
	_ = b.SetBindings(selectBindings, "select")
	_ = b.SetBindings(nil, "order")

	limit := b.State().GroupLimit
	offset := b.State().Offset
	if offset != nil {
		limit += *offset
		b.State().Offset = nil
	}

	components := d.CompileComponents(b)

	orders := d.CompileOrders(b, b.State().Orders)
	columns := ""
	for i, component := range components {
		if strings.HasPrefix(component, "select ") {
			columns = component
			components = append(components[:i], components[i+1:]...)
			break
		}
	}

	// The orders moved into the row_number() window: Laravel unsets the compiled component
	// (`unset($components['orders'])`) so the derived table carries no order of its own and the
	// outer statement orders by laravel_row alone.
	for i, component := range components {
		if strings.HasPrefix(component, "order by ") {
			components = append(components[:i], components[i+1:]...)
			break
		}
	}

	sql := strings.Join(append([]string{columns + d.CompileRowNumber(b.State().GroupLimitColumn, orders)}, components...), " ")

	table := d.Wrap("laravel_table")
	row := d.Wrap("laravel_row")

	sql = "select * from (" + sql + ") as " + table + " where " + row + " <= " + strconv.Itoa(limit)
	if offset != nil {
		sql += " and " + row + " > " + strconv.Itoa(*offset)
	}

	return sql + " order by " + row
}

// CompileLegacyGroupLimit is only implemented by MySQL.
func (g *BaseGrammar) CompileLegacyGroupLimit(b core.Query) string {
	return g.dialect().CompileGroupLimit(b)
}

// UseLegacyGroupLimit reports whether the dialect needs the legacy group limit rewrite.
func (g *BaseGrammar) UseLegacyGroupLimit(b core.Query) bool { return false }

// CompileInsertOrIgnoreUsing mirrors Grammar::compileInsertOrIgnoreUsing(). The base refuses.
func (g *BaseGrammar) CompileInsertOrIgnoreUsing(b core.Query, columns []any, sql string) string {
	b.SetError(errInsertIgnoreNotSupported)
	return ""
}

// CompileJoinLateral mirrors Grammar::compileJoinLateral(). The base does not support lateral joins
// and compiles nothing; CompileJoins records errLateralJoinNotSupported, mirroring the
// RuntimeException the base throws.
func (g *BaseGrammar) CompileJoinLateral(join core.Join, expression string) string {
	return ""
}

// CompileJsonValueCast mirrors Grammar::compileJsonValueCast(). The base is an identity.
func (g *BaseGrammar) CompileJsonValueCast(value string) string { return value }

// WrapUnion mirrors Grammar::wrapUnion().
func (g *BaseGrammar) WrapUnion(sql string) string { return "(" + sql + ")" }

// CompileUnions mirrors Grammar::compileUnions(), respecting dialect component order (e.g. SQL
// Server's OFFSET ... ROWS FETCH NEXT ... ROWS ONLY where offset precedes limit and CompileLimit
// inspects State().Offset).
func (g *BaseGrammar) CompileUnions(b core.Query) string {
	d := g.dialect()
	var out strings.Builder

	state := b.State()
	for _, union := range state.Unions {
		if union.All {
			out.WriteString(" union all ")
		} else {
			out.WriteString(" union ")
		}

		if union.Query != nil {
			out.WriteString(d.WrapUnion(union.Query.ToSQL()))
		}
	}

	if len(state.UnionOrders) > 0 {
		if orders := d.CompileOrders(b, state.UnionOrders); orders != "" {
			out.WriteString(" " + orders)
		}
	}

	if state.UnionLimit != nil || state.UnionOffset != nil {
		prevLimit, prevOffset := state.Limit, state.Offset
		if state.Limit == nil {
			state.Limit = state.UnionLimit
		}
		if state.Offset == nil {
			state.Offset = state.UnionOffset
		}

		offsetBeforeLimit := false
		for _, component := range d.SelectComponents() {
			if component == "offset" {
				offsetBeforeLimit = true
				break
			}
			if component == "limit" {
				break
			}
		}

		appendLimit := func() {
			if state.UnionLimit != nil {
				if compiled := d.CompileLimit(b, state.UnionLimit); compiled != "" {
					out.WriteString(" " + compiled)
				}
			}
		}
		appendOffset := func() {
			if state.UnionOffset != nil {
				if compiled := d.CompileOffset(b, state.UnionOffset); compiled != "" {
					out.WriteString(" " + compiled)
				}
			}
		}

		if offsetBeforeLimit {
			appendOffset()
			appendLimit()
		} else {
			appendLimit()
			appendOffset()
		}

		state.Limit, state.Offset = prevLimit, prevOffset
	}

	return strings.TrimLeft(out.String(), " ")
}

// CompileUnionAggregate mirrors Grammar::compileUnionAggregate().
func (g *BaseGrammar) CompileUnionAggregate(b core.Query) string {
	sql := g.dialect().CompileAggregate(b, *b.State().Aggregate)
	b.State().Aggregate = nil

	return sql + " from (" + g.dialect().CompileSelect(b) + ") as " + g.dialect().WrapTable("temp_table")
}

// CompileExists mirrors Grammar::compileExists().
func (g *BaseGrammar) CompileExists(b core.Query) string {
	return "select exists(" + g.dialect().CompileSelect(b) + ") as " + g.dialect().Wrap("exists")
}

// --- JSON, dialect specific. The base refuses, exactly as Laravel does, by returning an empty
// fragment; the where compiler records the capability error.

func (g *BaseGrammar) WrapJsonSelector(value string) string { return "" }

func (g *BaseGrammar) WrapJsonBooleanSelector(value string) string {
	return g.dialect().WrapJsonSelector(value)
}

func (g *BaseGrammar) WrapJsonBooleanValue(value string) string { return value }

func (g *BaseGrammar) CompileJsonContains(column string, value string) string { return "" }

func (g *BaseGrammar) CompileJsonContainsKey(column string) string { return "" }

func (g *BaseGrammar) CompileJsonLength(column string, operator string, value string) string {
	return ""
}

func (g *BaseGrammar) CompileJsonOverlaps(column string, value string) string { return "" }

func (g *BaseGrammar) CompileJsonUpdateColumn(key string, value any) string {
	return g.dialect().Wrap(key) + " = " + g.dialect().Parameter(value)
}
