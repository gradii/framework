package grammars

import (
	"fmt"
	"strings"

	"github.com/gradii/framework/database/query/core"
)

// CompileWheres mirrors Grammar::compileWheres().
func (g *BaseGrammar) CompileWheres(b core.Query) string {
	if len(b.State().Wheres) == 0 {
		return ""
	}

	d := g.dialect()
	parts := make([]string, 0, len(b.State().Wheres))

	for _, where := range b.State().Wheres {
		parts = append(parts, where.Boolean+" "+d.CompileWhere(b, where))
	}

	conjunction := "where"
	if b.State().IsJoinClause {
		conjunction = "on"
	}

	return conjunction + " " + removeLeadingBoolean(strings.Join(parts, " "))
}

// CompileWhere dispatches on the descriptor type. Mirrors Grammar::compileWheresToArray(), which
// builds the method name as "where{$where['type']}".
func (g *BaseGrammar) CompileWhere(b core.Query, where core.Where) string {
	d := g.dialect()

	switch where.Type {
	case core.WhereRawType:
		return d.WhereRaw(b, where)
	case core.WhereBasic:
		return d.WhereBasic(b, where)
	case core.WhereNullSafeEqualsType:
		return g.compileWhereNullSafeEquals(b, where)
	case core.WhereBitwise:
		return d.WhereBitwise(b, where)
	case core.WhereLikeType:
		return d.WhereLike(b, where)
	case core.WhereInType:
		return d.WhereIn(b, where)
	case core.WhereNotInType:
		return d.WhereNotIn(b, where)
	case core.WhereInRawType:
		return d.WhereInRaw(b, where)
	case core.WhereNotInRawType:
		return d.WhereNotInRaw(b, where)
	case core.WhereNullType:
		return d.WhereNull(b, where)
	case core.WhereNotNullType:
		return d.WhereNotNull(b, where)
	case core.WhereBetweenType:
		return d.WhereBetween(b, where)
	case core.WhereBetweenColsType:
		return d.WhereBetweenColumns(b, where)
	case core.WhereValueBetweenType:
		return d.WhereValueBetween(b, where)
	case core.WhereDateType:
		return d.WhereDate(b, where)
	case core.WhereTimeType:
		return d.WhereTime(b, where)
	case core.WhereDayType:
		return d.WhereDay(b, where)
	case core.WhereMonthType:
		return d.WhereMonth(b, where)
	case core.WhereYearType:
		return d.WhereYear(b, where)
	case core.WhereColumnType:
		return d.WhereColumn(b, where)
	case core.WhereNestedType:
		return d.WhereNested(b, where)
	case core.WhereSubType:
		return d.WhereSub(b, where)
	case core.WhereExistsType:
		return d.WhereExists(b, where)
	case core.WhereNotExistsType:
		return d.WhereNotExists(b, where)
	case core.WhereRowValuesType:
		return d.WhereRowValues(b, where)
	case core.WhereJsonBoolean:
		return d.WhereJsonBoolean(b, where)
	case core.WhereJsonContainsType:
		return d.WhereJsonContains(b, where)
	case core.WhereJsonOverlapsType:
		return d.WhereJsonOverlaps(b, where)
	case core.WhereJsonContainsKeyType:
		return d.WhereJsonContainsKey(b, where)
	case core.WhereJsonLengthType:
		return d.WhereJsonLength(b, where)
	case core.WhereFullTextType:
		return d.WhereFullText(b, where)
	case core.WhereExpressionType:
		return d.WhereExpression(b, where)
	default:
		return ""
	}
}

// WhereRaw mirrors Grammar::whereRaw().
func (g *BaseGrammar) WhereRaw(b core.Query, where core.Where) string {
	var raw string
	if core.IsExpression(where.SQL) {
		raw = core.ExpressionValue(where.SQL)
	} else {
		raw = fmt.Sprint(where.SQL)
	}
	if where.Unbound && g.isPostgresQuery(b) {
		return core.EscapePostgresUnboundQuestionMarks(raw)
	}

	return raw
}

// WhereBasic mirrors Grammar::whereBasic().
func (g *BaseGrammar) WhereBasic(b core.Query, where core.Where) string {
	value := g.dialect().Parameter(where.Value)
	operator := strings.ReplaceAll(where.Operator, "?", "??")

	return g.dialect().Wrap(where.Column) + " " + operator + " " + value
}

// WhereBitwise mirrors Grammar::whereBitwise(), which delegates to whereBasic.
func (g *BaseGrammar) WhereBitwise(b core.Query, where core.Where) string {
	return g.dialect().WhereBasic(b, where)
}

// WhereLike mirrors Grammar::whereLike().
func (g *BaseGrammar) WhereLike(b core.Query, where core.Where) string {
	if where.CaseSensitive {
		b.SetError(errCaseSensitiveLikeNotSupported)
		return ""
	}

	operator := "like"
	if where.Not {
		operator = "not like"
	}

	basic := where
	basic.Operator = operator

	return g.dialect().WhereBasic(b, basic)
}

// WhereIn mirrors Grammar::whereIn().
func (g *BaseGrammar) WhereIn(b core.Query, where core.Where) string {
	if len(where.Values) > 0 {
		return g.dialect().Wrap(where.Column) + " in (" + g.dialect().Parameterize(where.Values) + ")"
	}

	return "0 = 1"
}

// WhereNotIn mirrors Grammar::whereNotIn().
func (g *BaseGrammar) WhereNotIn(b core.Query, where core.Where) string {
	if len(where.Values) > 0 {
		return g.dialect().Wrap(where.Column) + " not in (" + g.dialect().Parameterize(where.Values) + ")"
	}

	return "1 = 1"
}

// WhereInRaw mirrors Grammar::whereInRaw().
func (g *BaseGrammar) WhereInRaw(b core.Query, where core.Where) string {
	if len(where.Values) > 0 {
		return g.dialect().Wrap(where.Column) + " in (" + core.JoinAny(where.Values) + ")"
	}

	return "0 = 1"
}

// WhereNotInRaw mirrors Grammar::whereNotInRaw().
func (g *BaseGrammar) WhereNotInRaw(b core.Query, where core.Where) string {
	if len(where.Values) > 0 {
		return g.dialect().Wrap(where.Column) + " not in (" + core.JoinAny(where.Values) + ")"
	}

	return "1 = 1"
}

// WhereNull mirrors Grammar::whereNull().
func (g *BaseGrammar) WhereNull(b core.Query, where core.Where) string {
	return g.dialect().Wrap(where.Column) + " is null"
}

// WhereNotNull mirrors Grammar::whereNotNull().
func (g *BaseGrammar) WhereNotNull(b core.Query, where core.Where) string {
	return g.dialect().Wrap(where.Column) + " is not null"
}

// WhereBetween mirrors Grammar::whereBetween().
func (g *BaseGrammar) WhereBetween(b core.Query, where core.Where) string {
	between := "between"
	if where.Not {
		between = "not between"
	}

	min, max := core.FirstAndLast(where.Values)

	return g.dialect().Wrap(where.Column) + " " + between + " " + g.dialect().Parameter(min) + " and " + g.dialect().Parameter(max)
}

// WhereBetweenColumns mirrors Grammar::whereBetweenColumns().
func (g *BaseGrammar) WhereBetweenColumns(b core.Query, where core.Where) string {
	between := "between"
	if where.Not {
		between = "not between"
	}

	min, max := core.FirstAndLast(where.Values)

	return g.dialect().Wrap(where.Column) + " " + between + " " + g.dialect().Wrap(min) + " and " + g.dialect().Wrap(max)
}

// WhereValueBetween mirrors Grammar::whereValueBetween().
func (g *BaseGrammar) WhereValueBetween(b core.Query, where core.Where) string {
	between := "between"
	if where.Not {
		between = "not between"
	}

	min, max := core.FirstAndLast(where.Columns)

	return g.dialect().Parameter(where.Value) + " " + between + " " + g.dialect().Wrap(min) + " and " + g.dialect().Wrap(max)
}

// dateBasedWhere mirrors Grammar::dateBasedWhere().
func (g *BaseGrammar) dateBasedWhere(typ string, where core.Where) string {
	return typ + "(" + g.dialect().Wrap(where.Column) + ") " + where.Operator + " " + g.dialect().Parameter(where.Value)
}

// WhereDate mirrors Grammar::whereDate().
func (g *BaseGrammar) WhereDate(b core.Query, where core.Where) string {
	return g.dateBasedWhere("date", where)
}

// WhereTime mirrors Grammar::whereTime().
func (g *BaseGrammar) WhereTime(b core.Query, where core.Where) string {
	return g.dateBasedWhere("time", where)
}

// WhereDay mirrors Grammar::whereDay().
func (g *BaseGrammar) WhereDay(b core.Query, where core.Where) string {
	return g.dateBasedWhere("day", where)
}

// WhereMonth mirrors Grammar::whereMonth().
func (g *BaseGrammar) WhereMonth(b core.Query, where core.Where) string {
	return g.dateBasedWhere("month", where)
}

// WhereYear mirrors Grammar::whereYear().
func (g *BaseGrammar) WhereYear(b core.Query, where core.Where) string {
	return g.dateBasedWhere("year", where)
}

// WhereColumn mirrors Grammar::whereColumn().
func (g *BaseGrammar) WhereColumn(b core.Query, where core.Where) string {
	return g.dialect().Wrap(where.First) + " " + where.Operator + " " + g.dialect().Wrap(where.Second)
}

// WhereNested mirrors Grammar::whereNested(). The child compiles to "where ..." or "on ...", so the
// leading keyword is stripped by its length.
func (g *BaseGrammar) WhereNested(b core.Query, where core.Where) string {
	if where.Query == nil {
		return ""
	}

	compiled := g.dialect().CompileWheres(where.Query)
	if err := where.Query.Error(); err != nil {
		b.SetError(err)
	}

	offset := 6
	if where.Query.State().IsJoinClause {
		offset = 3
	}

	if len(compiled) <= offset {
		return "(" + compiled + ")"
	}

	return "(" + compiled[offset:] + ")"
}

// compileWhereNullSafeEquals mirrors Grammar/MySqlGrammar/SQLiteGrammar/SqlServerGrammar::whereNullSafeEquals().
func (g *BaseGrammar) compileWhereNullSafeEquals(b core.Query, where core.Where) string {
	d := g.dialect()
	if custom, ok := d.(interface {
		WhereNullSafeEquals(core.Query, core.Where) string
	}); ok {
		return custom.WhereNullSafeEquals(b, where)
	}

	dialect := ""
	typeName := strings.ToLower(fmt.Sprintf("%T", d))
	switch {
	case strings.Contains(typeName, "mysql"):
		dialect = core.DialectMySQL
	case strings.Contains(typeName, "sqlite"):
		dialect = core.DialectSqlite
	case strings.Contains(typeName, "sqlserver"):
		dialect = core.DialectSqlServer
	case strings.Contains(typeName, "postgres"):
		dialect = core.DialectPostgres
	}
	if dialect == "" {
		switch d.Wrap("a") {
		case "`a`":
			dialect = core.DialectMySQL
		case "[a]":
			dialect = core.DialectSqlServer
		}
	}
	if dialect == "" {
		if dp, ok := b.(interface{ Driver() string }); ok {
			dialect = core.CanonicalDialect(dp.Driver())
		}
	}

	col := d.Wrap(where.Column)
	param := d.Parameter(where.Value)
	switch dialect {
	case core.DialectMySQL:
		return col + " <=> " + param
	case core.DialectSqlite:
		return col + " is " + param
	case core.DialectSqlServer:
		return "exists (select " + col + " intersect select " + param + ")"
	default:
		return col + " is not distinct from " + param
	}
}

// compileSubquerySelect compiles a nested subquery without mutating shared subquery state across
// outer Builder.Clone() copies, propagating any subquery compilation error to b.
func (g *BaseGrammar) compileSubquerySelect(b core.Query, sub core.Query) string {
	if sub == nil {
		return ""
	}
	target := sub
	state := sub.State()
	if state.GroupLimitSet ||
		(state.Aggregate != nil && (len(state.Unions) > 0 || len(state.Havings) > 0)) ||
		(state.Offset != nil && len(state.Orders) == 0) {
		target = sub.CloneForGrammar()
	}

	compiled := g.dialect().CompileSelect(target)
	if err := target.Error(); err != nil {
		b.SetError(err)
	}

	return compiled
}

// WhereSub mirrors Grammar::whereSub().
func (g *BaseGrammar) WhereSub(b core.Query, where core.Where) string {
	if where.Query == nil {
		return ""
	}

	compiled := g.compileSubquerySelect(b, where.Query)

	return g.dialect().Wrap(where.Column) + " " + where.Operator + " (" + compiled + ")"
}

// WhereExists mirrors Grammar::whereExists().
func (g *BaseGrammar) WhereExists(b core.Query, where core.Where) string {
	if where.Query == nil {
		return ""
	}

	compiled := g.compileSubquerySelect(b, where.Query)

	return "exists (" + compiled + ")"
}

// WhereNotExists mirrors Grammar::whereNotExists().
func (g *BaseGrammar) WhereNotExists(b core.Query, where core.Where) string {
	if where.Query == nil {
		return ""
	}

	compiled := g.compileSubquerySelect(b, where.Query)

	return "not exists (" + compiled + ")"
}

// WhereRowValues mirrors Grammar::whereRowValues().
func (g *BaseGrammar) WhereRowValues(b core.Query, where core.Where) string {
	return "(" + g.dialect().Columnize(where.Columns) + ") " + where.Operator + " (" + g.dialect().Parameterize(where.Values) + ")"
}

// WhereJsonBoolean mirrors Grammar::whereJsonBoolean(). The base grammar has no JSON selector of its
// own, so wrapping the column comes back empty; Laravel's base grammar throws "this database engine
// does not support JSON operations" there, and the port records the same capability error on the
// builder, exactly as the JSON contains, key and length compilers do.
func (g *BaseGrammar) WhereJsonBoolean(b core.Query, where core.Where) string {
	column := g.dialect().WrapJsonBooleanSelector(core.GetValueString(where.Column))
	if column == "" {
		b.SetError(errJsonSelectorNotSupported)
		return ""
	}

	value := g.dialect().WrapJsonBooleanValue(g.dialect().Parameter(where.Value))

	return column + " " + where.Operator + " " + value
}

// WhereJsonContains mirrors Grammar::whereJsonContains().
func (g *BaseGrammar) WhereJsonContains(b core.Query, where core.Where) string {
	compiled := g.dialect().CompileJsonContains(core.GetValueString(where.Column), g.dialect().Parameter(where.Value))
	if compiled == "" {
		b.SetError(errJsonContainsNotSupported)
		return ""
	}

	not := ""
	if where.Not {
		not = "not "
	}

	return not + compiled
}

// WhereJsonOverlaps mirrors Grammar::whereJsonOverlaps().
func (g *BaseGrammar) WhereJsonOverlaps(b core.Query, where core.Where) string {
	compiled := g.dialect().CompileJsonOverlaps(core.GetValueString(where.Column), g.dialect().Parameter(where.Value))
	if compiled == "" {
		b.SetError(errJsonOverlapsNotSupported)
		return ""
	}

	not := ""
	if where.Not {
		not = "not "
	}

	return not + compiled
}

// WhereJsonContainsKey mirrors Grammar::whereJsonContainsKey().
func (g *BaseGrammar) WhereJsonContainsKey(b core.Query, where core.Where) string {
	compiled := g.dialect().CompileJsonContainsKey(core.GetValueString(where.Column))
	if compiled == "" {
		b.SetError(errJsonContainsKeyNotSupported)
		return ""
	}

	not := ""
	if where.Not {
		not = "not "
	}

	return not + compiled
}

// WhereJsonLength mirrors Grammar::whereJsonLength().
func (g *BaseGrammar) WhereJsonLength(b core.Query, where core.Where) string {
	compiled := g.dialect().CompileJsonLength(core.GetValueString(where.Column), where.Operator, g.dialect().Parameter(where.Value))
	if compiled == "" {
		b.SetError(errJsonLengthNotSupported)
		return ""
	}

	return compiled
}

// WhereFullText mirrors Grammar::whereFullText(). The base refuses.
func (g *BaseGrammar) WhereFullText(b core.Query, where core.Where) string {
	b.SetError(errFullTextNotSupported)
	return ""
}

// WhereExpression mirrors Grammar::whereExpression().
func (g *BaseGrammar) WhereExpression(b core.Query, where core.Where) string {
	if expr, ok := where.Column.(core.Expression); ok {
		return g.dialect().GetValue(expr)
	}

	return fmt.Sprint(where.Column)
}
