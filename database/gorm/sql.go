package gorm

import (
	"database/sql/driver"
	"reflect"
	"strings"

	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/errors"
)

// This file compiles a query's conditions into SQL.
//
// The ORM used to hand its conditions to GORM and let GORM build the statement. That made GORM the
// only thing that knew what SQL the ORM produced. Compiling here instead puts the ORM on the
// framework's own query builder, which already owns the grammars, and leaves execution as the only
// thing still borrowed.

// compileMode selects which compile-time rewrites and grammar-mutation guards compileBuilder applies.
type compileMode uint8

const (
	compileModeSelect    compileMode = iota // SELECT with pivot/through read select rewrites
	compileModeRawSelect                    // SELECT without pivot/through read select rewrites (exists, cursor paginate, pagination count, aggregate)
	compileModeWrite                        // INSERT / UPDATE / DELETE / UPSERT
)

// compileSelect renders the query as a select statement.
//
// A raw statement is used as given: the caller wrote the whole thing, so none of the query's own
// clauses — including the soft-delete predicate — are applied to it.
func (r *OrmBuilder) compileSelect() (string, []any, error) {
	if r.query.State().RawSQLSet {
		if err := r.err(); err != nil {
			return "", nil, err
		}
		return r.query.State().RawSQL, r.query.GetBindings(), nil
	}

	builder, restore, err := r.compileBuilder(compileModeSelect, false)
	if err != nil {
		return "", nil, err
	}
	if restore != nil {
		defer restore()
	}

	sql, bindings := builder.ToSelectSQL()
	if err := builder.Error(); err != nil {
		return "", nil, err
	}

	return sql, bindings, nil
}

// compileExists renders the query as Laravel's exists() statement: the grammar's compileExists over
// the select, which is `select exists(<select>) as "exists"` for most dialects and SQL Server's own
// `select top 1 1 [exists] ...`. exists() is forwarded to the base query builder, so neither relation
// read wears its select rewrite here - the through read keeps the builder's own select list rather
// than the laravel_through_key alias, and the pivot read drops its alias list (oracle: exists() on a
// through relation compiles `select exists(select * from "tsd_posts" inner join "tsd_users" ...) as
// "exists"`). The query itself is left as it was. A raw statement is used as given.
func (r *OrmBuilder) compileExists() (string, []any, error) {
	if r.query.State().RawSQLSet {
		if err := r.err(); err != nil {
			return "", nil, err
		}
		return r.query.State().RawSQL, r.query.GetBindings(), nil
	}

	builder, restore, err := r.compileBuilder(compileModeRawSelect, false)
	if err != nil {
		return "", nil, err
	}
	if restore != nil {
		defer restore()
	}

	sql, bindings := builder.ToExistsSQL()
	if err := builder.Error(); err != nil {
		return "", nil, err
	}

	return sql, bindings, nil
}

// compileAggregate renders the query as an aggregate select, such as a count.
func (r *OrmBuilder) compileAggregate(function string, columns []any) (string, []any, error) {
	builder, _, err := r.compileBuilder(compileModeRawSelect, true)
	if err != nil {
		return "", nil, err
	}
	if builder.State().RawSQLSet {
		rawSQL := strings.TrimRight(strings.TrimSpace(builder.State().RawSQL), ";")
		rawBindings := builder.GetBindings()
		wrapped := builder.NewQuery()
		wrapped.FromRaw("("+rawSQL+") as "+builder.Grammar().Wrap("temp_table"), rawBindings)
		if function == "count" && len(columns) == 0 {
			columns = []any{"*"}
		}
		wrapped.SetAggregate(function, columns)
		sql, bindings := wrapped.ToSelectSQL()
		if err := wrapped.Error(); err != nil {
			return "", nil, err
		}

		return sql, bindings, nil
	}
	hasDerivedTable := len(builder.State().Unions) > 0 || len(builder.State().Havings) > 0
	if function == "count" {
		if hasDerivedTable {
			columns = []any{"*"}
		} else if len(columns) == 0 {
			columns = countColumnsFromSelects(builder.Selects())
		}
	}

	// Mirror Builder::aggregate() on the cloned query builder: with neither unions nor havings,
	// drop the select list and its bindings so a subselect binding cannot outnumber the placeholders
	// left in the SQL; with unions or havings, keep the full select list (including aliases
	// referenced by HAVING) inside the derived table and count(*) over temp_table.
	if !hasDerivedTable {
		builder.SetSelects(nil)
		if _, ok := builder.State().Bindings["select"]; ok {
			builder.State().Bindings["select"] = []any{}
		}
	}

	builder.SetAggregate(function, columns)

	sql, bindings := builder.ToSelectSQL()
	if err := builder.Error(); err != nil {
		return "", nil, err
	}

	return sql, bindings, nil
}

// compileDelete renders the query as a delete statement.
//
// The rows are named by the query's destination or model when either carries a key, and a statement
// that would remove every row is refused rather than compiled. The query's scopes — mounted
// ApplyScope callbacks and built-in soft-delete scopes — are folded in first, so a scope's where is
// what the guard sees: GORM built the scopes onto the statement and then checked it, and a scoped
// delete is safe for the same reason an explicit one is. The guard reads the compiled where clause
// (hasWhereConditions), so the model's soft-delete predicate counts the same way.
func (r *OrmBuilder) compileDelete(dests ...any) (string, []any, error) {
	var dest any
	if len(dests) > 0 {
		dest = dests[0]
	}

	return r.compileDeleteWith(r.model, dest)
}

func (r *OrmBuilder) compileDeleteWith(origModel, dest any) (string, []any, error) {
	query := r.applyScopes()

	builder, _, err := query.compileBuilder(compileModeWrite, true)
	if err != nil {
		return "", nil, err
	}

	if !query.applyDeleteKeyWhere(builder, origModel, dest) && !query.hasWhereConditions(builder) {
		return "", nil, errors.OrmMissingWhereClause
	}

	sql, bindings := builder.ToDeleteSQL()
	if err := builder.Error(); err != nil {
		return "", nil, err
	}

	return sql, bindings, nil
}

// compileForceDelete renders a hard delete without applying any scopes — neither SoftDeletingScope
// nor any mounted ApplyScope nor SoftDeletableHasManyThrough — mirroring Laravel's
// Eloquent\Builder::forceDelete() (`return $this->query->delete()`). Explicit caller clauses already
// written on the query (including deferred OnlyTrashed / WhereHas entries) still render, and the
// receiver is left untouched.
func (r *OrmBuilder) compileForceDelete(dests ...any) (string, []any, error) {
	var dest any
	if len(dests) > 0 {
		dest = dests[0]
	}

	return r.compileForceDeleteWith(r.model, dest)
}

func (r *OrmBuilder) compileForceDeleteWith(origModel, dest any) (string, []any, error) {
	if err := r.err(); err != nil {
		return "", nil, err
	}

	builder := r.query.Clone()

	if err := r.applyTable(builder); err != nil {
		return "", nil, err
	}

	if err := r.resolveDeferredWheres(builder, r.deferredWhereScope()); err != nil {
		return "", nil, err
	}

	if !r.applyDeleteKeyWhere(builder, origModel, dest) && !r.hasWhereConditions(builder) {
		return "", nil, errors.OrmMissingWhereClause
	}

	sql, bindings := builder.ToDeleteSQL()
	if err := builder.Error(); err != nil {
		return "", nil, err
	}

	return sql, bindings, nil
}

// compileUpdate renders the query as an update statement for the given values.
func (r *OrmBuilder) compileUpdate(values map[string]any) (string, []any, error) {
	return r.compileUpdateScoped(values, r.model, nil, false)
}

// compileSoftDeleteUpdate renders the update a soft delete rewrites into, which is scoped the way a
// delete is rather than the way an update is.
func (r *OrmBuilder) compileSoftDeleteUpdate(values map[string]any, dests ...any) (string, []any, error) {
	var dest any
	if len(dests) > 0 {
		dest = dests[0]
	}

	return r.compileSoftDeleteUpdateWith(values, r.model, dest)
}

func (r *OrmBuilder) compileSoftDeleteUpdateWith(values map[string]any, origModel, dest any) (string, []any, error) {
	return r.compileUpdateScoped(values, origModel, dest, true)
}

// compileUpdateScoped renders an update statement, scoping it by the query's model key.
func (r *OrmBuilder) compileUpdateScoped(values map[string]any, origModel, dest any, byDest bool) (string, []any, error) {
	query := r.applyScopes()

	builder, _, err := query.compileBuilder(compileModeWrite, true)
	if err != nil {
		return "", nil, err
	}

	var keyed bool
	if byDest {
		keyed = query.applyDeleteKeyWhere(builder, origModel, dest)
	} else {
		keyed = query.applyUpdateKeyWhere(builder, origModel, dest)
	}

	if !keyed && !query.hasWhereConditions(builder) {
		return "", nil, errors.OrmMissingWhereClause
	}

	sql, bindings := builder.ToUpdateSQL(values)
	if err := builder.Error(); err != nil {
		return "", nil, err
	}

	return sql, bindings, nil
}

// existsSelectExpression renders a withExists column. Laravel's withAggregate emits the same text on
// every grammar (QueriesRelationships.php:925-929, vendor v12.55.1):
//
//	sprintf('exists(%s) as %s', $query->toSql(), $this->getQuery()->grammar->wrap($alias))
//
// and casts the alias to bool. The oracle compiles that text for mysql, pgsql, sqlite and sqlsrv
// alike; it executes on MySQL and SQLite (an integer 0/1) and on PostgreSQL (a native boolean), so
// this port emits it for those dialects. T-SQL has no boolean scalar type: EXISTS is a predicate
// only and cannot stand in a select list, so Laravel's own text fails on SQL Server. There the
// predicate is folded into a 0/1 integer with CASE, the form that executes.
func existsSelectExpression(driver, subquery, alias string) string {
	if querybuilder.CanonicalDialect(driver) == querybuilder.DialectSqlServer {
		return "CASE WHEN EXISTS (" + subquery + ") THEN 1 ELSE 0 END AS " + alias
	}

	return "exists(" + subquery + ") as " + alias
}

// needsSelectRewrite reports whether compileSelect / compileChunkSelect will append pivot or
// through read columns to the builder.
func (r *OrmBuilder) needsSelectRewrite() bool {
	if r.pivotRead() != nil {
		return true
	}
	if th := r.throughRead(); th != nil && !th.suppressSelect {
		return true
	}

	return false
}

// compileMutatesBuilder reports whether compiling builder directly would mutate its clauses or
// callbacks in a way that cannot be undone cheaply after compilation.
func (r *OrmBuilder) compileMutatesBuilder(builder *querybuilder.Builder, isSelect bool) bool {
	if builder.HasBeforeQueryCallbacks() {
		return true
	}
	if isSelect {
		state := builder.State()
		if state.GroupLimitSet {
			return true
		}
		if state.Aggregate != nil && (len(state.Unions) > 0 || len(state.Havings) > 0) {
			return true
		}
		if querybuilder.CanonicalDialect(r.dbConfig.Driver) == querybuilder.DialectSqlServer &&
			state.Offset != nil && len(state.Orders) == 0 {
			return true
		}
	}

	return false
}

// compileBuilder prepares a querybuilder.Builder ready to render the current statement:
//   - If scopes, soft-delete, or deferred wheres are pending, it delegates once through
//     applyScopes() (which clones the builder once, matching Eloquent\Builder::applyScopes).
//   - If r is already an owned per-call clone and no compile-time clause rewrites are needed (and
//     forceClone is false), it runs on r.query directly with zero extra clones, restoring From via
//     the returned cleanup hook when applyTable had to populate it from the model schema.
//   - Otherwise (including on any unowned shared OrmBuilder) it clones r.query once and applies all
//     compile-time rewrites on that copy so concurrent callers never race on From or error state.
func (r *OrmBuilder) compileBuilder(mode compileMode, forceClone bool) (*querybuilder.Builder, func(), error) {
	if err := r.err(); err != nil {
		return nil, nil, err
	}

	if r.hasPendingScopes() {
		scoped := r.applyScopes()
		if err := scoped.err(); err != nil {
			return nil, nil, err
		}

		return scoped.compileBuilder(mode, forceClone)
	}

	needsDeferred := containsDeferredWhere(r.query.State().Wheres)
	needsRelSelect := mode == compileModeSelect && r.needsSelectRewrite()
	needsGrammarClone := r.compileMutatesBuilder(r.query, mode != compileModeWrite)

	if r.owned && !forceClone && !needsDeferred && !needsRelSelect && !needsGrammarClone {
		builder := r.query
		addedFrom := false
		if builder.State().From == nil && r.parentModel() != nil {
			if err := r.applyTable(builder); err != nil {
				return nil, nil, err
			}
			addedFrom = true
		}
		restore := func() {
			if addedFrom {
				builder.State().From = nil
			}
			builder.ClearError()
		}

		return builder, restore, nil
	}

	builder := r.query.Clone()

	if err := r.applyTable(builder); err != nil {
		return nil, nil, err
	}

	if needsDeferred {
		if err := r.resolveDeferredWheres(builder, r.deferredWhereScope()); err != nil {
			return nil, nil, err
		}
	}

	if mode == compileModeSelect {
		r.applyPivotReadSelect(builder)
		r.applyThroughReadSelect(builder)
	}

	return builder, nil, nil
}

// newBuilder builds an isolated query builder carrying everything the conditions describe.
func (r *OrmBuilder) newBuilder() (*querybuilder.Builder, error) {
	builder, _, err := r.compileBuilder(compileModeRawSelect, true)

	return builder, err
}

func isASCIIWhitespace(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\v' || b == '\f'
}

// stripTableAlias strips a top-level case-insensitive " as <alias>" suffix from a declared table
// name so INSERT and join-less single-row PK UPDATE/DELETE statements address the bare target
// table without SQL syntax errors on dialects that forbid table aliases there.
func stripTableAlias(table string) string {
	trimmed := strings.TrimSpace(table)
	if trimmed == "" || strings.HasPrefix(trimmed, "(") {
		return table
	}
	depth := 0
	for i := 0; i+4 <= len(trimmed); i++ {
		switch trimmed[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 && isASCIIWhitespace(trimmed[i]) &&
				(trimmed[i+1] == 'a' || trimmed[i+1] == 'A') &&
				(trimmed[i+2] == 's' || trimmed[i+2] == 'S') &&
				isASCIIWhitespace(trimmed[i+3]) {
				return strings.TrimSpace(trimmed[:i])
			}
		}
	}

	return table
}

// equalModelValue compares two model values safely without panicking when a value-struct model
// contains uncomparable fields (such as slices or maps).
func equalModelValue(a, b any) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	ta, tb := reflect.TypeOf(a), reflect.TypeOf(b)
	if ta != tb {
		return false
	}
	if ta.Comparable() {
		return a == b
	}

	return reflect.DeepEqual(a, b)
}

func declaredTableQualifier(declared string) string {
	declared = strings.TrimSpace(declared)
	if declared == "" {
		return ""
	}
	depth := 0
	lastAs := -1
	lower := strings.ToLower(declared)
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
		rest := strings.TrimSpace(declared[lastAs+4:])
		if fields := strings.Fields(rest); len(fields) > 0 {
			return strings.Trim(fields[0], "`\"[]")
		}
		return ""
	}
	if strings.HasPrefix(declared, "(") {
		return ""
	}
	if fields := strings.Fields(declared); len(fields) > 1 {
		return strings.Trim(fields[len(fields)-1], "`\"[]")
	}

	return strings.Trim(declared, "`\"[]")
}

func (r *OrmBuilder) effectiveTableQualifier(model any) (string, error) {
	if r.existenceAlias != "" {
		return r.existenceAlias, nil
	}
	if q := declaredTableQualifier(r.declaredTable()); q != "" {
		return q, nil
	}
	if model == nil {
		return "", nil
	}

	return tableNameFor(model)
}

// appendSoftDeletePredicate writes the model's soft-delete predicate onto a compiled builder through
// the builder's own WhereNull, so the grammar renders Laravel's compileWhereNull output ("is null",
// lowercase).
func (r *OrmBuilder) appendSoftDeletePredicate(builder *querybuilder.Builder) error {
	model := r.parentModel()
	if model == nil {
		return nil
	}

	column, ok := softDeleteColumn(model)
	if !ok {
		return nil
	}

	table, err := r.effectiveTableQualifier(model)
	if err != nil || table == "" {
		return err
	}

	builder.WhereNull(table+"."+column, core.BooleanAnd, false)

	return nil
}

// applyTable points the builder at the query's table when it was not named directly: a table named
// through Table() is already the from clause the clone carries, and only a query without one derives
// it from the model.
func (r *OrmBuilder) applyTable(builder *querybuilder.Builder) error {
	if builder.State().From != nil {
		return nil
	}

	model := r.parentModel()
	if model == nil {
		return nil
	}

	table, err := tableNameFor(model)
	if err != nil {
		return err
	}
	builder.From(table, "")

	return nil
}

// applySingleWhere writes one internally recorded condition onto a builder in the shape the ORM
// records it: a raw fragment with its bindings, a column with its value, or the "col in ?"
// shorthand. addWhere routes the pivot chain's conditions through it at call time; the declared
// where methods write straight to the query builder when they are called, the way Eloquent's do.
func (r *OrmBuilder) applySingleWhere(builder *querybuilder.Builder, item contractsdriver.Where, boolean string) {
	applyWhereShape(builder, item.Query, item.Args, boolean, item.IsNot)
}

// applyWhereShape applies one condition to the builder in the shape the ORM records internally: a
// raw fragment with its bindings, a column with its value, a slice standing for an IN list, or a
// string carrying a slice for the "col in ?" shorthand Find's conditions and the pivot chain queue.
// The declared where methods do not pass through here; they write to the inner builder directly, and
// raw SQL has its own entry point in WhereRaw.
func applyWhereShape(builder *querybuilder.Builder, query any, args []any, boolean string, not bool) {
	if column, ok := query.(string); ok {
		applyRawOrColumnWhere(builder, column, args, boolean, not)

		return
	}

	applySimpleWhere(builder, query, args, boolean)
}

// applyRawOrColumnWhere routes a string condition: a fragment carrying a placeholder is rendered raw
// (the shape Builder::whereRaw takes), a bare fragment with no bindings likewise, and anything else
// is a column with its value.
func applyRawOrColumnWhere(builder *querybuilder.Builder, column string, args []any, boolean string, not bool) {
	switch {
	case len(args) == 0:
		builder.WhereRaw(column, nil, boolean)
	case len(args) == 1 && isSlice(args[0]) && !isBinaryKey(args[0]) && containsPlaceholder(column):
		// A raw fragment whose one placeholder is fed a slice is the ORM's "col in ?" shorthand,
		// which the pivot chain and Find's conditions queue. The builder expands the slice into one
		// placeholder per value, wrapped in parentheses; binding the slice whole leaves one
		// placeholder against N bindings, and the database rejects the statement.
		//
		// A binary key ([]byte or [N]byte) is not a list: isSlice also matches it, but a caller binds
		// bytes to the fragment's placeholder as one binary value, so it must keep the single
		// placeholder and fall through to WhereRaw below. Laravel renders the same fragment with one
		// placeholder, because a PHP string (its only byte-string type) is a single value (oracle.php).
		expanded, bindings := expandPlaceholderSlice(column, args[0])
		builder.WhereRaw(expanded, bindings, boolean)
	case containsPlaceholder(column):
		builder.WhereRaw(column, args, boolean)
	case len(args) == 1 && isSlice(args[0]) && !isBinaryKey(args[0]):
		builder.WhereIn(column, args[0], boolean, not)
	default:
		applySimpleWhere(builder, column, args, boolean)
	}
}

// applySimpleWhere routes a (column, value) condition to the builder method that carries
// the connector's boolean. applySingleWhere computes the boolean for every other shape; the
// default (column, value) form used to be handed straight to builder.Where, which is always
// "and", so an OrWhere rendered as "and" and its clause could never match. Mirrors the
// facade's addSimpleWhere.
func applySimpleWhere(builder *querybuilder.Builder, query any, args []any, boolean string) {
	switch boolean {
	case core.BooleanOr:
		builder.OrWhere(query, args...)
	case core.BooleanAndNot:
		builder.WhereNot(query, args...)
	case core.BooleanOrNot:
		builder.OrWhereNot(query, args...)
	default:
		builder.Where(query, args...)
	}
}

// expandPlaceholderSlice rewrites the fragment's first binding placeholder into one placeholder per
// element of the slice, as the GORM-backed builder expanded a slice argument. The placeholders are
// wrapped in parentheses unless the replaced placeholder already sits just inside one, so both
// "col in ?" and "col in (?)" render a valid IN list. A placeholder-less fragment, or a value that is
// not a slice, is returned unchanged.
func expandPlaceholderSlice(query string, value any) (string, []any) {
	values, ok := sliceValues(value)
	if !ok {
		return query, []any{value}
	}

	index := strings.IndexByte(query, '?')
	if index < 0 {
		return query, values
	}

	placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(values)), ", ")
	if index > 0 && query[index-1] == '(' {
		return query[:index] + placeholders + query[index+1:], values
	}

	return query[:index] + "(" + placeholders + ")" + query[index+1:], values
}

// isBinaryKey reports whether value is a byte slice ([]byte) or byte array ([N]byte, e.g. uuid.UUID).
// Binary keys bind one binary value to a placeholder rather than expanding into a list of values, even
// though isSlice matches both slices and arrays. Pointer and interface indirection is peeled first so
// a *[]byte or *[16]byte behaves like its target.
func isBinaryKey(value any) bool {
	reflected := reflect.ValueOf(value)
	if !reflected.IsValid() {
		return false
	}
	for reflected.Kind() == reflect.Pointer || reflected.Kind() == reflect.Interface {
		if reflected.IsNil() {
			return false
		}
		reflected = reflected.Elem()
	}
	if reflected.Kind() != reflect.Slice && reflected.Kind() != reflect.Array {
		return false
	}

	return reflected.Type().Elem().Kind() == reflect.Uint8
}

// normalizeBinaryKeyValue preserves []byte and driver.Valuer values (such as google/uuid.UUID) as-is,
// while converting raw [N]byte arrays that do not implement driver.Valuer into []byte so database/query
// and database/sql bind them as a single binary parameter rather than flattening or rejecting an array.
func normalizeBinaryKeyValue(value any) any {
	if value == nil {
		return nil
	}
	rv := reflect.ValueOf(value)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if !rv.IsValid() || rv.IsNil() {
			return nil
		}
		rv = rv.Elem()
	}
	if !rv.IsValid() {
		return nil
	}
	if valuer, ok := rv.Interface().(driver.Valuer); ok {
		return valuer
	}
	if reflect.PointerTo(rv.Type()).Implements(valuerInterface) {
		addr := reflect.New(rv.Type())
		addr.Elem().Set(rv)
		return addr.Interface()
	}
	if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() == reflect.Uint8 {
		return rv.Bytes()
	}
	if rv.Kind() == reflect.Array && rv.Type().Elem().Kind() == reflect.Uint8 {
		buf := make([]byte, rv.Len())
		reflect.Copy(reflect.ValueOf(buf), rv)
		return buf
	}
	return value
}

// containsPlaceholder reports whether a raw fragment carries a binding placeholder.
func containsPlaceholder(query string) bool {
	for _, char := range query {
		if char == '?' {
			return true
		}
	}

	return false
}

// applyInSliceGroup compiles an IN or NOT IN condition whose value is a slice for the WhereAll /
// WhereAny / WhereNone family: one WhereIn per column, joined by inner and wrapped in one nested
// group carrying group. Mirrors database/db's expandInGroup, and the empty list keeps the grammar's
// "0 = 1" (matches nothing) and "1 = 1" (matches everything) constants. It reports false when the
// condition is not an IN against a slice, so the caller falls back to the family's builder method.
func applyInSliceGroup(builder *querybuilder.Builder, columns []string, operator, value any, inner, group string) bool {
	if !isInOperator(operator) {
		return false
	}
	values, ok := sliceValues(value)
	if !ok {
		return false
	}

	not := isNotInOperator(operator)
	builder.WhereNested(func(b *querybuilder.Builder) *querybuilder.Builder {
		for _, column := range columns {
			b.WhereIn(column, values, inner, not)
		}

		return b
	}, group)

	return true
}

// toStrings converts a string slice to []any for the builder.
func toStrings(values []string) []any {
	out := make([]any, len(values))
	for i, value := range values {
		out[i] = value
	}

	return out
}
