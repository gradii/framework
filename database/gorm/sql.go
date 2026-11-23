package gorm

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/gorm/relations"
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
	if raw := r.conditions.raw; raw != nil {
		if r.conditions.err != nil {
			return "", nil, r.conditions.err
		}
		if err := r.query.Error(); err != nil {
			return "", nil, err
		}
		return fmt.Sprint(raw.query), raw.args, nil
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
	if raw := r.conditions.raw; raw != nil {
		if r.conditions.err != nil {
			return "", nil, r.conditions.err
		}
		if err := r.query.Error(); err != nil {
			return "", nil, err
		}
		return fmt.Sprint(raw.query), raw.args, nil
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

	// Mirror Builder::aggregate() in place on the single owned clone: with neither unions nor
	// havings, drop the select list and its bindings so a subselect binding cannot outnumber the
	// placeholders left in the SQL; with unions or havings, keep the select list inside the derived
	// table (trimming a single aliased string column for Count so the outer count column matches).
	if len(builder.State().Unions) == 0 && len(builder.State().Havings) == 0 {
		builder.SetSelects(nil)
		if _, ok := builder.State().Bindings["select"]; ok {
			builder.State().Bindings["select"] = []any{}
		}
	} else if function == "count" {
		selected := selectStringColumns(builder.Selects())
		if len(selected) == 1 {
			if fields := strings.Fields(selected[0]); len(fields) > 1 {
				builder.SetSelects([]any{fields[0]})
			}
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
func (r *OrmBuilder) compileDelete() (string, []any, error) {
	query := r.withScopesApplied()
	hadDeferredConstraint := holdsDeferredConstraint(query.query.State().Wheres)

	builder, _, err := query.compileBuilder(compileModeWrite, true)
	if err != nil {
		return "", nil, err
	}

	if !query.applyDeleteKeyWhere(builder) && !query.hasWhereConditions(builder, hadDeferredConstraint) {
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
func (r *OrmBuilder) compileForceDelete() (string, []any, error) {
	if r.conditions.err != nil {
		return "", nil, r.conditions.err
	}
	if err := r.query.Error(); err != nil {
		return "", nil, err
	}

	hadDeferredConstraint := holdsDeferredConstraint(r.query.State().Wheres)

	builder := r.query
	if !r.owned {
		builder = r.query.Clone()
	}

	if err := r.applyTable(builder); err != nil {
		return "", nil, err
	}

	if err := r.resolveDeferredWheres(builder, r.deferredWhereScope()); err != nil {
		return "", nil, err
	}

	if !r.applyDeleteKeyWhere(builder) && !r.hasWhereConditions(builder, hadDeferredConstraint) {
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
	return r.compileUpdateScoped(values, false)
}

// compileSoftDeleteUpdate renders the update a soft delete rewrites into, which is scoped the way a
// delete is rather than the way an update is.
func (r *OrmBuilder) compileSoftDeleteUpdate(values map[string]any) (string, []any, error) {
	return r.compileUpdateScoped(values, true)
}

// compileUpdateScoped renders an update statement, scoping it by the query's model key.
//
// A soft delete scopes by the destination's key instead, because Delete(&user) names the row through
// its destination rather than through Model(). Whichever applies joins the where clause last, after
// the caller's conditions and the soft-delete predicate, which is the order GORM built it in. A
// statement that would write every row is refused rather than compiled.
//
// The query's scopes — the caller's own and the model's global ones — are folded in before the guard,
// as they are for a delete, so a scope's where satisfies it, and so does the model's soft-delete
// predicate: the guard reads the compiled where clause (hasWhereConditions), which is how Laravel's
// `User::query()->increment('id')` updates the live rows alone. Only a statement whose where clause
// would be empty is refused.
func (r *OrmBuilder) compileUpdateScoped(values map[string]any, byDest bool) (string, []any, error) {
	query := r.withScopesApplied()
	hadDeferredConstraint := holdsDeferredConstraint(query.query.State().Wheres)

	builder, _, err := query.compileBuilder(compileModeWrite, true)
	if err != nil {
		return "", nil, err
	}

	keyed := query.applyUpdateKeyWhere(builder)
	if byDest {
		keyed = query.applyDeleteKeyWhere(builder) || keyed
	}

	if !keyed && !query.hasWhereConditions(builder, hadDeferredConstraint) {
		return "", nil, errors.OrmMissingWhereClause
	}

	sql, bindings := builder.ToUpdateSQL(values)
	if err := builder.Error(); err != nil {
		return "", nil, err
	}

	return sql, bindings, nil
}

// hasDeferredSelect reports whether a select list holds a deferred parent-wildcard or aggregate
// subselect marker waiting to be resolved at compile time.
func hasDeferredSelect(columns []any) bool {
	for _, col := range columns {
		switch col.(type) {
		case deferredParentSelect, *deferredSelectSub:
			return true
		}
	}
	return false
}

// applySelectSubAggregates resolves queued WithCount / WithMax / WithExists and similar aggregate
// sub-selects onto builder.
//
// When WithAggregate queued markers directly into builder.State().Columns and
// builder.State().Bindings["select"], each marker (including deferredParentSelect for `<table>.*`)
// is replaced in place so column order and select-binding order match interleaved SelectSub /
// SelectRaw calls — mirroring Laravel's withAggregate(). Each alias is the one fixed when the
// sub-select was queued - a "rel as alias" rename, the explicit alias of a
// contractsorm.RelationCount, or aggregateAlias' Str::snake derivation - so the column comes back
// under the name the caller expects and the connector renders lowercase `as`, the way
// Builder::selectSub emits it.
func (r *OrmBuilder) applySelectSubAggregates(builder *querybuilder.Builder) error {
	state := builder.State()
	hasMarkers := hasDeferredSelect(state.Columns)
	if len(r.conditions.selectSubs) == 0 && !hasMarkers {
		return nil
	}

	parent := r.parentModel()
	if parent == nil {
		return errors.OrmQueryEmptyRelation
	}

	renderedCols := make(map[int]querybuilder.Expression, len(r.conditions.selectSubs))
	renderedBindings := make(map[int][]any, len(r.conditions.selectSubs))
	renderedPresent := make(map[int]bool, len(r.conditions.selectSubs))

	for i, sub := range r.conditions.selectSubs {
		desc, err := relations.ResolveRelation(parent, sub.relation)
		if err != nil {
			return err
		}

		inner, err := r.compileAggregateSubquery(desc, sub)
		if err != nil {
			return err
		}
		if inner == nil {
			continue
		}

		subquery, bindings := inner.ToSelectSQL()
		if err := inner.Error(); err != nil {
			return err
		}

		alias := sub.alias
		if alias == "" {
			columnValue, _ := aggregateColumnValue(sub.column)
			alias = aggregateAlias(sub.relation, sub.function, columnValue)
		}

		expr := "(" + subquery + ") as " + r.ident(alias)
		if sub.function == "exists" {
			expr = existsSelectExpression(r.dbConfig.Driver, subquery, r.ident(alias))
		}
		renderedCols[i] = querybuilder.Expression{Value: expr}
		renderedBindings[i] = bindings
		renderedPresent[i] = true
	}

	if hasMarkers {
		resolvedIdx := make(map[int]bool, len(r.conditions.selectSubs))
		outCols := make([]any, 0, len(state.Columns))
		for _, col := range state.Columns {
			switch marker := col.(type) {
			case deferredParentSelect:
				if table := r.parentTable(parent); table != "" {
					outCols = append(outCols, querybuilder.Expression{Value: r.ident(table, "*")})
				}
			case *deferredSelectSub:
				resolvedIdx[marker.index] = true
				if renderedPresent[marker.index] {
					outCols = append(outCols, renderedCols[marker.index])
				}
			default:
				outCols = append(outCols, col)
			}
		}
		state.Columns = outCols

		inBindings := state.Bindings["select"]
		outBindings := make([]any, 0, len(inBindings))
		for _, b := range inBindings {
			if marker, ok := b.(*deferredSelectSub); ok {
				if renderedPresent[marker.index] {
					outBindings = append(outBindings, renderedBindings[marker.index]...)
				}
				continue
			}
			outBindings = append(outBindings, b)
		}
		state.Bindings["select"] = outBindings

		for i := range r.conditions.selectSubs {
			if resolvedIdx[i] || !renderedPresent[i] {
				continue
			}
			builder.SelectRaw(renderedCols[i].Value, renderedBindings[i])
		}
	} else {
		if len(builder.Selects()) == 0 {
			if table := r.parentTable(parent); table != "" {
				builder.SelectRaw(r.ident(table, "*"), nil)
			}
		}
		for i := range r.conditions.selectSubs {
			if !renderedPresent[i] {
				continue
			}
			builder.SelectRaw(renderedCols[i].Value, renderedBindings[i])
		}
	}

	if builder == r.query {
		r.conditions.selectSubs = nil
	}

	return nil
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

// needsThroughSoftDelete reports whether applyThroughSoftDelete will append a predicate.
func (r *OrmBuilder) needsThroughSoftDelete() bool {
	if r.conditions.throughSoftDeleteColumn == "" {
		return false
	}

	return !r.scopeRemoved(contractsorm.SoftDeletableHasManyThrough) &&
		!mountsScopeName(r.conditions.scopes, contractsorm.SoftDeletableHasManyThrough)
}

// needsSelectRewrite reports whether compileSelect / compileChunkSelect will append pivot or
// through read columns to the builder.
func (r *OrmBuilder) needsSelectRewrite() bool {
	return r.conditions.pivotRead != nil || r.conditions.throughRead != nil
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
//     withScopesApplied() (which produces a single owned copy).
//   - If r is already owned, it mutates r.query directly with zero additional clones.
//   - If r is not owned and no compile-time clause rewrites are needed (and forceClone is false),
//     it runs on r.query directly with zero clones, restoring From via the returned cleanup hook
//     when applyTable had to populate it from the model schema.
//   - Otherwise it clones r.query once and applies all compile-time rewrites on that copy.
func (r *OrmBuilder) compileBuilder(mode compileMode, forceClone bool) (*querybuilder.Builder, func(), error) {
	if r.conditions.err != nil {
		return nil, nil, r.conditions.err
	}
	if err := r.query.Error(); err != nil {
		return nil, nil, err
	}

	if r.hasPendingScopes() {
		scoped := r.withScopesApplied()
		if scoped.conditions.err != nil {
			return nil, nil, scoped.conditions.err
		}

		return scoped.compileBuilder(mode, forceClone)
	}

	needsSelectSubs := len(r.conditions.selectSubs) > 0 || hasDeferredSelect(r.query.State().Columns)
	needsDeferred := containsDeferredWhere(r.query.State().Wheres)
	needsThroughSD := r.needsThroughSoftDelete()
	needsRelSelect := mode == compileModeSelect && r.needsSelectRewrite()
	needsGrammarClone := r.compileMutatesBuilder(r.query, mode != compileModeWrite)

	builder := r.query
	if !r.owned {
		if forceClone || needsSelectSubs || needsDeferred || needsThroughSD || needsRelSelect || needsGrammarClone {
			builder = r.query.Clone()
		} else {
			var restore func()
			if builder.State().From == nil && r.parentModel() != nil {
				if err := r.applyTable(builder); err != nil {
					return nil, nil, err
				}
				restore = func() {
					builder.State().From = nil
				}
			}

			return builder, restore, nil
		}
	}

	if err := r.applyTable(builder); err != nil {
		return nil, nil, err
	}

	if needsSelectSubs {
		if err := r.applySelectSubAggregates(builder); err != nil {
			return nil, nil, err
		}
	}

	// The deferred entries still in the where list - the ones a user scope wrote, regrouped with
	// that scope's wheres - render in place now; the ones the caller wrote were rendered by
	// withScopesApplied, before the soft-delete predicate it composed as the first applied scope.
	if needsDeferred {
		if err := r.resolveDeferredWheres(builder, r.deferredWhereScope()); err != nil {
			return nil, nil, err
		}
	}

	// A through read filters a soft-deletable through model too, its predicate after the related
	// model's - Laravel applies the related SoftDeletingScope first, then the named through scope.
	if needsThroughSD {
		r.applyThroughSoftDelete(builder)
	}

	if mode == compileModeSelect {
		// A many-to-many relation read wears its own select list — the related columns plus the pivot
		// columns aliased pivot_<column> — the way BelongsToMany::shouldSelect gives get()/first()/
		// sole()/find()/cursor() theirs (and prepareQueryBuilder gives chunk()/each()/lazy()).
		r.applyPivotReadSelect(builder)

		// A through relation read wears its own select list — the related columns plus the
		// laravel_through_key alias — the way HasOneOrManyThrough::shouldSelect gives get()/first()/
		// cursor()/find() theirs.
		r.applyThroughReadSelect(builder)
	}

	return builder, nil, nil
}

// newBuilder builds an isolated query builder carrying everything the conditions describe.
func (r *OrmBuilder) newBuilder() (*querybuilder.Builder, error) {
	builder, _, err := r.compileBuilder(compileModeRawSelect, true)

	return builder, err
}

// applySoftDelete adds the model's default soft-delete predicate when the statement is not unscoped,
// composed as Laravel's first applied scope (withScopesApplied calls it before any user scope, and
// the wheres before it are regrouped when they carry an or); OnlyTrashed's "is not null" is a
// deferred where entry rendered at its call position instead (renderOnlyTrashed). The
// predicate is written as a structured where so the grammar compiles it through compileWhereNull -
// the same lowercase path Laravel's SoftDeletingScope::apply uses - instead of as a raw fragment.
//
// The predicate is the port's twin of the named SoftDeletingScope Laravel registers
// (contractsorm.SoftDeletingScope): removing that scope by name (RemoveScope(
// contractsorm.SoftDeletingScope)) drops it exactly as Laravel's
// withoutGlobalScope(SoftDeletingScope::class) does. WithTrashed drops it as well - Laravel's
// withTrashed macro is withoutGlobalScope(SoftDeletingScope), the same removal. OnlyTrashed keeps
// its "is not null": Laravel's onlyTrashed macro removes the scope and THEN adds whereNotNull, so
// that explicit predicate survives a named removal and overrides WithTrashed when both are set.
//
// Oracle (illuminate/database v12.55.1, real sqlite, /tmp/r12/scope_removal_probe.php §B/§C): the
// default read compiles `... where "sr_users"."deleted_at" is null and "email" = ?`;
// withoutGlobalScope(SoftDeletingScope::class) compiles `... where "email" = ?`;
// withoutGlobalScopes() compiles `select * from "sr_users"`; onlyTrashed() compiles `... where
// "sr_users"."deleted_at" is not null and "email" = ?`; and withoutGlobalScope(SoftDeletingScope)
// combined with onlyTrashed() keeps the `is not null`.
func (r *OrmBuilder) applySoftDelete(builder *querybuilder.Builder) error {
	if r.conditions.withTrashed && !r.conditions.withoutTrashed && !r.conditions.onlyTrashed {
		return nil
	}

	if !r.usesFrameworkSoftDelete() {
		return nil
	}

	// The default predicate is the named scope's: a removal of that name (or of every scope) drops
	// it. WithoutTrashed's "is null" and OnlyTrashed's "is not null" are explicit predicates added
	// after removing the scope, so they are kept even when the name is removed.
	if !r.conditions.withoutTrashed && !r.conditions.onlyTrashed && r.scopeRemoved(contractsorm.SoftDeletingScope) {
		return nil
	}

	// withoutTrashed's and onlyTrashed's predicates are not scopes: their deferred entries rendered
	// them at their call positions.
	if r.conditions.withoutTrashed || r.conditions.onlyTrashed {
		return nil
	}

	// The default predicate is SoftDeletingScope applied through Eloquent's callScope: the wheres
	// written before it and the predicate are each rebuilt as their own slice
	// (addNewWheresWithinGroup), so a user or-chain is wrapped in one group before the predicate is
	// and-ed on.
	originalWhereCount := len(builder.State().Wheres)
	if err := r.appendSoftDeletePredicate(builder); err != nil {
		return err
	}
	if len(builder.State().Wheres) > originalWhereCount {
		addNewWheresWithinGroupIn(builder, originalWhereCount)
	}

	return nil
}

// scopeRemoved reports whether the query removed the named scope via RemoveScope (or an internal
// unscoped write). It is the single gate the two built-in soft-delete predicates and mounted scopes
// consult.
func (r *OrmBuilder) scopeRemoved(name string) bool {
	return slices.Contains(r.conditions.removedScopes, name)
}

// appendSoftDeletePredicate writes the model's soft-delete predicate onto a compiled builder through
// the builder's own WhereNull, so the grammar renders Laravel's compileWhereNull output ("is null",
// lowercase). The compiled reads use it for the default predicate (applySoftDelete); OnlyTrashed's
// "is not null" renders from its deferred entry (renderOnlyTrashed).
func (r *OrmBuilder) appendSoftDeletePredicate(builder *querybuilder.Builder) error {
	model := r.parentModel()
	if model == nil {
		return nil
	}

	column, ok := softDeleteColumn(model)
	if !ok {
		return nil
	}

	table, err := tableNameFor(model)
	if err != nil || table == "" {
		return err
	}

	builder.WhereNull(table+"."+column, core.BooleanAnd, false)

	return nil
}

// applyThroughSoftDelete appends the through model's soft-delete predicate to a through relation
// read: Laravel's HasOneOrManyThrough::performJoin registers a named "SoftDeletableHasManyThrough"
// global scope - a whereNull on the through table's deleted-at column - whenever the through model
// uses SoftDeletes, so the through table is filtered exactly like the related table. It runs after
// applySoftDelete so the related predicate precedes the through one, the order Laravel compiles
// (the related SoftDeletingScope registers before the named through scope).
//
// The predicate is the port's twin of that named scope (contractsorm.SoftDeletableHasManyThrough):
// removing the name - directly through RemoveScope(contractsorm.SoftDeletableHasManyThrough) or
// through the relation's WithTrashedParents, the through-side switch Laravel exposes - drops it. It
// is NOT lifted by WithTrashed / OnlyTrashed, which target the related SoftDeletingScope alone. It
// keys off the query's through soft-delete fields, NOT the throughRead config, so a read that
// suppresses the relation's select-list alias (pluck / value / exists) still carries the predicate -
// Laravel registers it as a global scope on the relation's builder, independent of the select list.
// Only a HasOneThrough / HasManyThrough read with a soft-deletable through model is affected.
//
// Oracle (illuminate/database v12.55.1, real sqlite, /tmp/r12/scope_removal_probe3.php §E/§F2): the
// through read compiles `... where "sr_users"."country_id" = ? and "sr_posts"."deleted_at" is null
// and "sr_users"."deleted_at" is null`; withTrashedParents() (== withoutGlobalScope(
// 'SoftDeletableHasManyThrough')) drops only the through predicate; withTrashed()/onlyTrashed keep
// it; and withoutGlobalScopes() drops both.
func (r *OrmBuilder) applyThroughSoftDelete(builder *querybuilder.Builder) {
	if r.conditions.throughSoftDeleteColumn == "" {
		return
	}

	// As for the model's own predicate: a mount under the through soft-delete name replaces the
	// predicate the framework would add for the relation's through model.
	if r.scopeRemoved(contractsorm.SoftDeletableHasManyThrough) || mountsScopeName(r.conditions.scopes, contractsorm.SoftDeletableHasManyThrough) {
		return
	}

	// A structured where, so the grammar compiles Laravel's lowercase "is null" through
	// compileWhereNull instead of a raw fragment's own casing.
	// It is a named scope applied through callScope as well, so the wheres before it are regrouped
	// when they carry an or (addNewWheresWithinGroup).
	originalWhereCount := len(builder.State().Wheres)
	builder.WhereNull(r.conditions.throughSoftDeleteTable+"."+r.conditions.throughSoftDeleteColumn, core.BooleanAnd, false)
	addNewWheresWithinGroupIn(builder, originalWhereCount)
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
	case len(args) == 1 && isSlice(args[0]) && !isByteSlice(args[0]) && containsPlaceholder(column):
		// A raw fragment whose one placeholder is fed a slice is the ORM's "col in ?" shorthand,
		// which the pivot chain and Find's conditions queue. The builder expands the slice into one
		// placeholder per value, wrapped in parentheses; binding the slice whole leaves one
		// placeholder against N bindings, and the database rejects the statement.
		//
		// A byte slice is not a list: isSlice also matches []byte, but a caller binds bytes to the
		// fragment's placeholder as one binary value, so it must keep the single placeholder and
		// fall through to WhereRaw below. Laravel renders the same fragment with one placeholder,
		// because a PHP string (its only byte-string type) is a single value (oracle.php).
		expanded, bindings := expandPlaceholderSlice(column, args[0])
		builder.WhereRaw(expanded, bindings, boolean)
	case containsPlaceholder(column):
		builder.WhereRaw(column, args, boolean)
	case len(args) == 1 && isSlice(args[0]) && !isByteSlice(args[0]):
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

// isByteSlice reports whether value is a byte slice or byte array. []byte is how a caller binds one
// binary value to a placeholder, so it is a value rather than a list to expand, even though isSlice
// also matches it. Pointer and interface indirection is peeled the same way sliceValues peels it, so a
// *[]byte behaves like its target.
func isByteSlice(value any) bool {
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
