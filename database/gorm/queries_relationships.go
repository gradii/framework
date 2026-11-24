// Package gorm contains the GORM-backed implementation of the framework's database/orm contracts.
//
// Where the upstream framework has first-class Relation objects with `getRelationExistenceQuery` /
// `getRelationExistenceCountQuery` methods, GORM models its relationships through struct-tag
// metadata. The two are bridged here by relation.go's resolver: it inspects gorm.Schema and a
// model's optional ModelWithThroughRelations declaration, then produces a relationDescriptor
// that knows how to emit a correlated EXISTS / count subquery for any of HasOne, HasMany,
// BelongsTo, BelongsToMany, MorphOne, MorphMany, HasOneThrough or HasManyThrough.
package gorm

import (
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"unicode"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/gorm/relations"
	"github.com/gradii/framework/database/orm/morphmap"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/str"
)

// ---------------------------------------------------------------------------
// Public API: existence (has / whereHas / doesntHave / orWhereDoesntHave / ...)
//
// Each method writes a deferred where entry (deferredWhere carrying a relationExistence) at its call
// position in the query's where list, the way Laravel's addHasWhere appends the exists clause at call
// time; the subquery itself is built when the query is compiled to SQL, so the parent model from
// .Model() / dest can be resolved.
// ---------------------------------------------------------------------------

// Has adds a relationship count / exists condition to the query.
//
// args may include any combination of a RelationCallback (or func(Query) Query) for scoping the
// inner subquery, a string operator (defaults to ">="), and an int count (defaults to 1). For
// nested relations dot-notation is honoured: `Has("Books.Author")` is shorthand for
// `WhereHas("Books", q -> q.Has("Author"))`.
func (r *OrmBuilder) Has(relation string, args ...any) contractsorm.Query {
	return r.queueRelationExistence(relation, args, "and", false)
}

// OrHas adds a relationship count / exists condition to the query with an "or" conjunction.
func (r *OrmBuilder) OrHas(relation string, args ...any) contractsorm.Query {
	return r.queueRelationExistence(relation, args, "or", false)
}

// DoesntHave adds a relationship absence condition to the query.
// Equivalent to Has(rel, "<", 1).
func (r *OrmBuilder) DoesntHave(relation string, args ...any) contractsorm.Query {
	return r.queueRelationExistence(relation, args, "and", true)
}

// OrDoesntHave adds a relationship absence condition with an "or" conjunction.
func (r *OrmBuilder) OrDoesntHave(relation string, args ...any) contractsorm.Query {
	return r.queueRelationExistence(relation, args, "or", true)
}

// WhereHas adds a relationship count / exists condition to the query with where clauses.
// Functionally identical to Has - the rename merely makes call sites that always pass a callback
// read more naturally.
func (r *OrmBuilder) WhereHas(relation string, args ...any) contractsorm.Query {
	return r.queueRelationExistence(relation, args, "and", false)
}

// OrWhereHas adds a relationship count / exists condition with where clauses and an "or"
// conjunction.
func (r *OrmBuilder) OrWhereHas(relation string, args ...any) contractsorm.Query {
	return r.queueRelationExistence(relation, args, "or", false)
}

// WhereDoesntHave adds a relationship absence condition to the query with where clauses.
func (r *OrmBuilder) WhereDoesntHave(relation string, args ...any) contractsorm.Query {
	return r.queueRelationExistence(relation, args, "and", true)
}

// OrWhereDoesntHave adds a relationship absence condition with where clauses and an "or"
// conjunction.
func (r *OrmBuilder) OrWhereDoesntHave(relation string, args ...any) contractsorm.Query {
	return r.queueRelationExistence(relation, args, "or", true)
}

// HasMorph adds a polymorphic relationship count / exists condition to the query.
// types is a slice of model instances; the morph value used in the polymorphic type column is
// derived from each model's GORM-resolved table name. Pass []any{"*"} to resolve the values from
// the parent table instead — Laravel's hasMorph(['*']), whose types come from the distinct
// morph-type column read at compile time; Has / WhereHas / DoesntHave on a MorphTo take that path
// automatically, mirroring how Eloquent's has() delegates to hasMorph($relation, ['*']).
func (r *OrmBuilder) HasMorph(relation string, types []any, args ...any) contractsorm.Query {
	return r.queueMorphExistence(relation, types, args, "and", false)
}

// OrHasMorph adds a polymorphic relationship count / exists condition with an "or" conjunction.
func (r *OrmBuilder) OrHasMorph(relation string, types []any, args ...any) contractsorm.Query {
	return r.queueMorphExistence(relation, types, args, "or", false)
}

// DoesntHaveMorph adds a polymorphic relationship absence condition.
func (r *OrmBuilder) DoesntHaveMorph(relation string, types []any, args ...any) contractsorm.Query {
	return r.queueMorphExistence(relation, types, args, "and", true)
}

// OrDoesntHaveMorph adds a polymorphic relationship absence condition with an "or" conjunction.
func (r *OrmBuilder) OrDoesntHaveMorph(relation string, types []any, args ...any) contractsorm.Query {
	return r.queueMorphExistence(relation, types, args, "or", true)
}

// WhereHasMorph adds a polymorphic existence condition with where clauses; callbacks may be
// MorphRelationCallback for per-type scoping.
func (r *OrmBuilder) WhereHasMorph(relation string, types []any, args ...any) contractsorm.Query {
	return r.queueMorphExistence(relation, types, args, "and", false)
}

// OrWhereHasMorph adds a polymorphic existence condition with where clauses and an "or"
// conjunction.
func (r *OrmBuilder) OrWhereHasMorph(relation string, types []any, args ...any) contractsorm.Query {
	return r.queueMorphExistence(relation, types, args, "or", false)
}

// WhereDoesntHaveMorph adds a polymorphic absence condition with where clauses.
func (r *OrmBuilder) WhereDoesntHaveMorph(relation string, types []any, args ...any) contractsorm.Query {
	return r.queueMorphExistence(relation, types, args, "and", true)
}

// OrWhereDoesntHaveMorph adds a polymorphic absence condition with where clauses and an "or"
// conjunction.
func (r *OrmBuilder) OrWhereDoesntHaveMorph(relation string, types []any, args ...any) contractsorm.Query {
	return r.queueMorphExistence(relation, types, args, "or", true)
}

// ---------------------------------------------------------------------------
// Public API: attached-to (whereAttachedTo / orWhereAttachedTo / whereAttachedToCollection)
//
// Both port QueriesRelationships::whereAttachedTo: the relation's existence subquery is scoped
// with the given models' keys the way Builder::whereKey writes them - integer keys inlined
// through whereIntegerInRaw, other keys bound through whereIn.
// ---------------------------------------------------------------------------

// WhereAttachedTo constrains the query to the rows attached to the given model through a
// many-to-many relation. Mirrors whereAttachedTo($model, $relationshipName = null): the relation
// defaults to the plural camel form of the related model's type name and must resolve to a
// many-to-many relation.
func (r *OrmBuilder) WhereAttachedTo(related any, relation ...string) contractsorm.Query {
	return r.whereAttachedTo(related, relation, false)
}

// OrWhereAttachedTo is WhereAttachedTo with an "or" conjunction. Mirrors orWhereAttachedTo,
// which forwards to whereAttachedTo under Laravel's "or" boolean.
func (r *OrmBuilder) OrWhereAttachedTo(related any, relation ...string) contractsorm.Query {
	return r.whereAttachedTo(related, relation, true)
}

// WhereAttachedToCollection is WhereAttachedTo for a collection of models, mirroring
// whereAttachedTo called with a collection: every model's key joins the list the existence
// subquery matches against the related table's key.
func (r *OrmBuilder) WhereAttachedToCollection(related any, relation ...string) contractsorm.Query {
	return r.whereAttachedTo(related, relation, false)
}

func (r *OrmBuilder) whereAttachedTo(related any, relation []string, or bool) contractsorm.Query {
	models := relatedModels(related)
	if len(models) == 0 {
		return r.withError(errors.OrmWhereAttachedToEmpty)
	}

	parent := r.parentModel()
	if parent == nil {
		return r.withError(errors.OrmQueryInvalidModel.Args("nil"))
	}

	name := ""
	if len(relation) > 0 {
		name = relation[0]
	}
	if name == "" {
		name = str.Of(reflect.Indirect(reflect.ValueOf(models[0])).Type().Name()).Camel().Plural().String()
	}

	desc, err := relations.ResolveRelation(parent, name)
	if err != nil {
		return r.withError(err)
	}
	if desc.Kind != relKindMany2Many && desc.Kind != relKindMorphToMany {
		return r.withError(errors.OrmWhereAttachedToNotBelongsToMany.Args(name, modelName(parent)))
	}

	// The plucked column is the related model's own key name, the way $related->getKeyName()
	// reads it, and each key value is read through the model's schema.
	schema, err := parseSchema(desc.RelatedModel)
	if err != nil || len(schema.PrimaryFields) == 0 {
		return r.withError(errors.OrmQueryPrimaryKeyNotFound.Args(modelName(desc.RelatedModel)))
	}
	keyColumn := schema.PrimaryFields[0].DBName

	keys := make([]any, 0, len(models))
	for _, model := range models {
		key, err := readParentColumn(r, model, keyColumn)
		if err != nil {
			return r.withError(err)
		}
		keys = append(keys, key)
	}

	// Builder::whereKey inlines an integer key list through whereIntegerInRaw - the oracle's
	// `in (49)` carries no binding - and binds any other list through whereIn; the qualified
	// column is the related model's active qualifier (its self-join alias when the many-to-many
	// relation targets the parent's own table), as getQualifiedKeyName qualifies it.
	callback := func(query contractsorm.Query) contractsorm.Query {
		column := desc.RelatedTable + "." + keyColumn
		if inner, ok := query.(*OrmBuilder); ok {
			column = inner.tableQualifier(desc.RelatedTable) + "." + keyColumn
			if allIntegerKeys(keys) {
				inner.query.WhereIntegerInRaw(column, keys, core.BooleanAnd, false)

				return inner
			}
		}

		return query.WhereIn(column, keys)
	}

	// Laravel's whereAttachedTo hands its $boolean to has(), so the or form joins the
	// statement's wheres with the "or exists" clause the way OrHas renders it.
	if or {
		return r.OrHas(name, callback)
	}

	return r.Has(name, callback)
}

// ---------------------------------------------------------------------------
// Public API: aggregate sub-selects (withCount / withMax / withSum / ...)
//
// Mirrors Laravel's QueriesRelationships::withAggregate: resolves the relation against the query's
// model immediately, installs `from.*` when the select list is empty, compiles the correlated
// aggregate subquery, and appends it directly onto r.query.
// ---------------------------------------------------------------------------

// WithAggregate adds a sub-select to include an aggregate value for a relationship.
// fn must be one of: count, max, min, sum, avg, exists. column is a column name, a
// table-qualified name, "*", or a raw expression (database/query's Raw / Expression) - the
// string|Expression union Laravel's withAggregate accepts. relation may carry an "as" rename
// ("foo as foo_bar"): the rename becomes the select alias verbatim, otherwise the alias is the
// Str::snake derivation Laravel computes from name, function and column.
func (r *OrmBuilder) WithAggregate(relation string, column any, fn string, args ...any) contractsorm.Query {
	if r.conditions.err != nil || (r.query != nil && r.query.Error() != nil) {
		return r
	}
	if relation == "" {
		return r
	}

	return r.withAggregate(relation, "", column, fn, args)
}

func (r *OrmBuilder) withAggregate(relation, explicitAlias string, column any, fn string, args []any) contractsorm.Query {
	if r.conditions.err != nil || (r.query != nil && r.query.Error() != nil) {
		return r
	}
	if !validAggregateFn(fn) {
		return r.withError(errors.OrmRelationInvalidAggregate.Args(fn))
	}
	columnValue, ok := aggregateColumnValue(column)
	if !ok {
		return r.withError(errors.OrmRelationInvalidArgument.Args(column))
	}
	cb, _, _, err := parseRelationArgs(args)
	if err != nil {
		return r.withError(err)
	}
	parent := r.parentModel()
	if parent == nil {
		return r.withError(errors.OrmQueryEmptyRelation)
	}
	if r.query == nil || r.queryGrammar == nil || r.query.Grammar() == nil {
		return r.withError(errors.DatabaseDialectComponentsMissing)
	}
	name, alias := parseAggregateRelationName(relation)
	if explicitAlias != "" {
		alias = explicitAlias
	}
	if alias == "" {
		alias = aggregateAlias(name, fn, columnValue)
	}
	desc, err := relations.ResolveRelation(parent, name)
	if err != nil {
		return r.withError(err)
	}
	eff, err := r.effectiveConnectionBuilder()
	if err != nil {
		return r.withError(err)
	}
	inner, err := eff.compileAggregateSubquery(desc, column, fn, cb)
	if err != nil {
		return r.withError(err)
	}
	if inner == nil {
		return r
	}
	if err := inner.Error(); err != nil {
		return r.withError(err)
	}

	var (
		existsSQL      string
		existsBindings []any
	)
	if fn == "exists" {
		existsSQL, existsBindings = inner.ToSelectSQL()
		if err := inner.Error(); err != nil {
			return r.withError(err)
		}
	}

	if len(r.query.State().Columns) == 0 {
		if table := r.aggregateFromTable(parent); table != "" {
			r.query.Select(table + ".*")
		}
	}

	if fn == "exists" {
		r.query.SelectRaw(existsSelectExpression(eff.dbConfig.Driver, existsSQL, eff.ident(alias)), existsBindings)
	} else if eff != r {
		prevSelectLen := len(eff.query.Selects())
		prevBindingLen := len(eff.query.State().Bindings["select"])
		eff.query.SelectSub(inner, alias)
		if err := eff.err(); err != nil {
			return r.withError(err)
		}
		for _, col := range eff.query.Selects()[prevSelectLen:] {
			r.query.SelectRaw(core.ExpressionValue(col), nil)
		}
		if added := eff.query.State().Bindings["select"][prevBindingLen:]; len(added) > 0 {
			_ = r.query.AddBinding(added, "select")
		}
	} else {
		r.query.SelectSub(inner, alias)
	}
	if err := r.query.Error(); err != nil {
		return r.withError(err)
	}

	return r
}

type aggregateRelationKey struct {
	name  string
	alias string
}

type withCountEntry struct {
	relation string
	alias    string
	callback contractsorm.RelationCallback
	invalid  bool
	rawArg   any
}

// WithCount adds sub-select queries to count the relations. Each entry may be either:
//   - a string ("Books", or "Books as book_total" for a rename) - emits `(SELECT COUNT(*) FROM ...) as books_count`
//   - a contractsorm.RelationCount struct for scoped counts and/or custom alias
//
// Repeated relation keys within a single variadic call are deduplicated in first-seen order
// (mirroring Laravel's parseWithRelations): a later entry with a callback overwrites the earlier
// callback, while a later bare name preserves an existing callback. Empty relation names are
// forwarded to ResolveRelation and rejected, matching Laravel's withCount([”, ...]).
func (r *OrmBuilder) WithCount(relations ...any) contractsorm.Query {
	if r.conditions.err != nil || (r.query != nil && r.query.Error() != nil) {
		return r
	}

	entries := make([]withCountEntry, 0, len(relations))
	seen := make(map[aggregateRelationKey]int, len(relations))
	for _, raw := range relations {
		switch v := raw.(type) {
		case string:
			name, parsedAlias := parseAggregateRelationName(v)
			key := aggregateRelationKey{name: name, alias: parsedAlias}
			if _, dup := seen[key]; !dup {
				seen[key] = len(entries)
				entries = append(entries, withCountEntry{relation: v})
			}
		case contractsorm.RelationCount:
			name, parsedAlias := parseAggregateRelationName(v.Name)
			alias := parsedAlias
			if v.Alias != "" {
				alias = v.Alias
			}
			key := aggregateRelationKey{name: name, alias: alias}
			if idx, dup := seen[key]; dup {
				entries[idx].relation = v.Name
				entries[idx].alias = v.Alias
				if v.Callback != nil {
					entries[idx].callback = v.Callback
				}
			} else {
				seen[key] = len(entries)
				entries = append(entries, withCountEntry{
					relation: v.Name,
					alias:    v.Alias,
					callback: v.Callback,
				})
			}
		default:
			entries = append(entries, withCountEntry{invalid: true, rawArg: raw})
		}
	}

	current := r
	for _, entry := range entries {
		if current.conditions.err != nil || (current.query != nil && current.query.Error() != nil) {
			return current
		}
		if entry.invalid {
			return current.withError(errors.OrmRelationInvalidArgument.Args(entry.rawArg))
		}
		var args []any
		if entry.callback != nil {
			args = []any{entry.callback}
		}
		next, ok := current.withAggregate(entry.relation, entry.alias, "*", "count", args).(*OrmBuilder)
		if !ok {
			return current
		}
		current = next
	}
	return current
}

// WithMax adds sub-select queries to include the max of the relation's column.
func (r *OrmBuilder) WithMax(relation string, column any, args ...any) contractsorm.Query {
	return r.WithAggregate(relation, column, "max", args...)
}

// WithMin adds sub-select queries to include the min of the relation's column.
func (r *OrmBuilder) WithMin(relation string, column any, args ...any) contractsorm.Query {
	return r.WithAggregate(relation, column, "min", args...)
}

// WithSum adds sub-select queries to include the sum of the relation's column.
func (r *OrmBuilder) WithSum(relation string, column any, args ...any) contractsorm.Query {
	return r.WithAggregate(relation, column, "sum", args...)
}

// WithAvg adds sub-select queries to include the average of the relation's column.
func (r *OrmBuilder) WithAvg(relation string, column any, args ...any) contractsorm.Query {
	return r.WithAggregate(relation, column, "avg", args...)
}

// WithExists adds sub-select queries to include the existence of related models -
// withExists($relation), which is withAggregate($relation, '*', 'exists'). The column is
// existsSelectExpression's: Laravel's `exists(select * ...) as alias` (0/1 on MySQL and SQLite, a
// native boolean on PostgreSQL), folded into a CASE 0/1 on SQL Server. Laravel casts the alias to
// bool, so a `bool` dest field is the one that reads it on every driver; an integer field cannot
// take PostgreSQL's boolean.
func (r *OrmBuilder) WithExists(relations ...string) contractsorm.Query {
	if r.conditions.err != nil || (r.query != nil && r.query.Error() != nil) {
		return r
	}

	seen := make(map[aggregateRelationKey]struct{}, len(relations))
	current := r
	for _, rel := range relations {
		if current.conditions.err != nil || (current.query != nil && current.query.Error() != nil) {
			return current
		}
		name, parsedAlias := parseAggregateRelationName(rel)
		key := aggregateRelationKey{name: name, alias: parsedAlias}
		if _, dup := seen[key]; dup {
			continue
		}
		seen[key] = struct{}{}
		next, ok := current.withAggregate(rel, "", "*", "exists", nil).(*OrmBuilder)
		if !ok {
			return current
		}
		current = next
	}
	return current
}

// ---------------------------------------------------------------------------
// Public API: eager loading (With / Without / WithOnly)
//
// These methods build up conditions.eagerLoad. The actual loader runs after the main query
// returns; see eager_loader.go for the execution side.
// ---------------------------------------------------------------------------

// With eagerly loads the given relationships using Goravel's own loader. Accepts the
// union of fedaco's with(...) shapes; see the orm.Query interface comment for the full grammar.
func (r *OrmBuilder) With(args ...any) contractsorm.Query {
	entries, err := relations.ParseEagerLoad(args)
	if err != nil {
		return r.withError(err)
	}
	conditions := r.conditions
	for _, e := range entries {
		conditions.eagerLoad = relations.MergeEagerLoadEntry(conditions.eagerLoad, e)
	}
	return r.setConditions(conditions)
}

// Without removes the named relations from the eager-load list. Mirrors fedaco's
// without(). Names must match exactly (including dot-paths, e.g. "Books.Author").
func (r *OrmBuilder) Without(relations ...string) contractsorm.Query {
	if len(relations) == 0 || len(r.conditions.eagerLoad) == 0 {
		return r
	}
	drop := make(map[string]struct{}, len(relations))
	for _, n := range relations {
		drop[n] = struct{}{}
	}
	conditions := r.conditions
	filtered := make([]eagerLoadEntry, 0, len(conditions.eagerLoad))
	for _, e := range conditions.eagerLoad {
		if _, omit := drop[e.Relation]; omit {
			continue
		}
		filtered = append(filtered, e)
	}
	conditions.eagerLoad = filtered
	return r.setConditions(conditions)
}

// WithOnly clears the eager-load list, then adds the given relations. Mirrors fedaco's
// withOnly(). Useful when a default-scoped query has eager loads you want to override.
func (r *OrmBuilder) WithOnly(args ...any) contractsorm.Query {
	conditions := r.conditions
	conditions.eagerLoad = nil
	return r.setConditions(conditions).With(args...)
}

// ---------------------------------------------------------------------------
// Internal: queueing
// ---------------------------------------------------------------------------

func (r *OrmBuilder) queueRelationExistence(relation string, args []any, conjunction string, doesntHave bool) contractsorm.Query {
	cb, op, count, err := parseRelationArgs(args)
	if err != nil {
		return r.withError(err)
	}
	if doesntHave {
		op = "<"
		count = 1
	}

	// Laravel appends the exists clause to the builder's wheres at call time, so the clause sits
	// between the wheres written before and after the call. The clause itself is rendered at compile
	// time, when the parent model is known, so the call writes a deferred entry at its position.
	r = r.flushWheres()
	r.deferWhere(existenceBoolean(conjunction), &deferredWhere{relation: relationExistence{
		relation: relation,
		operator: op,
		count:    count,
		callback: cb,
	}})

	return r
}

func (r *OrmBuilder) queueMorphExistence(relation string, types []any, args []any, conjunction string, doesntHave bool) contractsorm.Query {
	if len(types) == 0 {
		return r.withError(errors.OrmRelationMorphTypesEmpty)
	}

	// A lone "*" is Laravel's auto-discovery marker: hasMorph compares `$types === ['*']` and
	// reads the morph values from the parent table itself. The marker is consumed here; the values
	// are resolved when the clause compiles.
	morphAuto := false
	if marker, ok := types[0].(string); ok && marker == "*" && len(types) == 1 {
		morphAuto = true
		types = nil
	}

	cb, mcb, op, count, err := parseMorphRelationArgs(args)
	if err != nil {
		return r.withError(err)
	}
	if doesntHave {
		op = "<"
		count = 1
	}

	// As queueRelationExistence: the morph clause is appended to the statement's wheres at call time
	// in Laravel, so the call writes a deferred entry at its position.
	r = r.flushWheres()
	r.deferWhere(existenceBoolean(conjunction), &deferredWhere{relation: relationExistence{
		relation:      relation,
		operator:      op,
		count:         count,
		callback:      cb,
		morphTypes:    types,
		morphCallback: mcb,
		morphAuto:     morphAuto,
	}})

	return r
}

// existenceBoolean is the where boolean an existence call's conjunction writes.
func existenceBoolean(conjunction string) string {
	if conjunction == "or" {
		return core.BooleanOr
	}

	return core.BooleanAnd
}

// ---------------------------------------------------------------------------
// Internal: existence subquery construction
// ---------------------------------------------------------------------------

// compileExistenceSubquery builds the correlated inner SELECT for a relation as a framework
// builder. Callers render it with ToSelectSQL and inline the result, so no GORM statement carries
// the subquery. The builder is nil when the relation kind is unsupported. The second return value
// is the self-join alias when the relation reads the parent's own table (Laravel's
// laravel_reserved_N), empty otherwise: the aggregate path qualifies its column with it, the way
// getRelationHashedColumn reuses getRelationCountHash(false).
//
// The operator/count belong to the final segment of a dotted chain (Laravel's hasNested hands them
// to the last has() call); this entry point leaves them at the defaults the aggregate paths and the
// direct callers expect.
func (r *OrmBuilder) compileExistenceSubquery(desc *relationDescriptor, callback contractsorm.RelationCallback) (*querybuilder.Builder, string, error) {
	return r.compileExistenceSubqueryIn(desc, callback, desc.ParentTable, desc.ParentTable, ">=", 1)
}

// compileExistenceSubqueryIn renders one existence level with the enclosing query's table identity
// threaded in: parentFrom is the enclosing statement's from string ("posts", or
// "posts as laravel_reserved_0" once that level aliased itself) and parentQualifier the table name
// the correlation's parent side binds to. Laravel's self branches compare the related query's from
// against the parent query's from string (HasOneOrMany::getRelationExistenceQuery and
// BelongsToMany::getRelationExistenceQuery both do), so only a level whose table equals the
// enclosing from string is aliased - a nested level under an already-aliased parent compares
// against "table as hash" and keeps the plain name, correlating back to the enclosing alias.
//
// leafOperator/leafCount travel with the recursion and land on the final segment's clause, the way
// hasNested hands the caller's operator/count to the last has() call; every segment before the last
// stays a plain exists.
func (r *OrmBuilder) compileExistenceSubqueryIn(desc *relationDescriptor, callback contractsorm.RelationCallback, parentFrom, parentQualifier, leafOperator string, leafCount int) (*querybuilder.Builder, string, error) {
	return r.compileExistenceSubqueryWithSelect(desc, callback, parentFrom, parentQualifier, leafOperator, leafCount, nil)
}

func (r *OrmBuilder) compileExistenceSubqueryWithSelect(desc *relationDescriptor, callback contractsorm.RelationCallback, parentFrom, parentQualifier, leafOperator string, leafCount int, selectExprFn func(selfAlias string) string) (*querybuilder.Builder, string, error) {
	builder := r.subqueryBuilder(desc.RelatedTable)

	// A relation reading the parent's own table aliases the inner copy of the table, so the
	// correlation does not bind the subquery's table to itself. HasOneOrMany and BelongsToMany
	// branch on `$query->from == $parentQuery->from` and take the alias from
	// Relation::$selfJoinCount; the outer references keep the plain table name. Through relations
	// keep Laravel's through-specific self handling, which is not ported, so they never alias.
	selfAlias := ""
	relatedQualifier := desc.RelatedTable
	if existenceLevelAliases(desc.Kind) && desc.ParentTable != "" && desc.RelatedTable == parentFrom {
		selfAlias = nextSelfJoinAlias()
		relatedQualifier = selfAlias
		builder.From(desc.RelatedTable, selfAlias)
	}

	seedSelect := ""
	if selectExprFn != nil {
		seedSelect = selectExprFn(selfAlias)
	} else if desc.Nested == nil && !shouldUseExists(leafOperator, leafCount) {
		seedSelect = "count(*)"
	}
	if seedSelect != "" {
		setSubquerySelect(builder, seedSelect)
	}
	fromString := desc.RelatedTable
	if selfAlias != "" {
		fromString = desc.RelatedTable + " as " + selfAlias
	}
	if parentQualifier == "" {
		parentQualifier = desc.ParentTable
	}

	switch desc.Kind {
	case relKindHasOne, relKindHasMany, relKindMorphOne, relKindMorphMany:
		for _, ref := range desc.References {
			builder.WhereRaw(r.ident(parentQualifier, ref.PrimaryColumn)+" = "+r.ident(relatedQualifier, ref.ForeignColumn), nil, core.BooleanAnd)
		}
		if desc.Kind == relKindMorphOne || desc.Kind == relKindMorphMany {
			builder.WhereRaw(r.ident(relatedQualifier, desc.MorphTypeColumn)+" = ?", []any{desc.MorphValue}, core.BooleanAnd)
		}
	case relKindBelongsTo:
		// BelongsTo writes the parent's foreign key first ("parent"."foo_id" = "close"."id"); the
		// self form flips to the aliased owner key first, the order
		// BelongsTo::getRelationExistenceQueryForSelfRelation pins.
		for _, ref := range desc.References {
			if selfAlias != "" {
				builder.WhereRaw(r.ident(relatedQualifier, ref.PrimaryColumn)+" = "+r.ident(parentQualifier, ref.ForeignColumn), nil, core.BooleanAnd)
			} else {
				builder.WhereRaw(r.ident(parentQualifier, ref.ForeignColumn)+" = "+r.ident(relatedQualifier, ref.PrimaryColumn), nil, core.BooleanAnd)
			}
		}
	case relKindMany2Many, relKindMorphToMany:
		// The join reads the related table first, the operand order the oracle emits for the
		// relation existence join (`on "far"."id" = "user_role"."related_id"`).
		builder.JoinRaw(r.tableRef(desc.PivotTable)+" on "+
			r.ident(relatedQualifier, desc.PivotRelatedRef.PrimaryColumn)+" = "+
			r.ident(desc.PivotTable, desc.PivotRelatedRef.ForeignColumn), nil, "inner")
		builder.WhereRaw(r.ident(parentQualifier, desc.PivotParentRef.PrimaryColumn)+" = "+
			r.ident(desc.PivotTable, desc.PivotParentRef.ForeignColumn), nil, core.BooleanAnd)
		if desc.Kind == relKindMorphToMany {
			builder.WhereRaw(r.ident(desc.PivotTable, desc.MorphTypeColumn)+" = ?", []any{desc.MorphValue}, core.BooleanAnd)
		}
	case relKindHasOneThrough, relKindHasManyThrough:
		// The oracle renders the through side first ("rel_users"."id" = "rel_posts"."rel_user_id"),
		// the same order the through read join wears.
		builder.JoinRaw(r.tableRef(desc.ThroughTable)+" on "+
			r.ident(desc.ThroughTable, desc.SecondLocalKey)+" = "+
			r.ident(relatedQualifier, desc.SecondKey), nil, "inner")
		builder.WhereRaw(r.ident(parentQualifier, desc.LocalKey)+" = "+
			r.ident(desc.ThroughTable, desc.FirstKey), nil, core.BooleanAnd)
	default:
		return nil, "", errors.OrmRelationUnsupported.Args(desc.Name, desc.ParentTable, fmt.Sprintf("kind=%d", desc.Kind))
	}

	// The relation's default scope contributes its one-of-many JOIN at join position and its where
	// clauses after the caller's closure: Laravel merges the join inside getRelationExistenceQuery
	// but mergeConstraintsFrom appends the relation's own wheres after callScope has run the
	// closure, so the closure's clauses bind first.
	relationScoped, joinSQL, joinArgs, err := r.relationScopeQuery(desc, relatedQualifier, desc.RelatedModel, selfAlias, parentQualifier)
	if err != nil {
		return nil, "", err
	}
	if joinSQL != "" {
		builder.JoinRaw(joinSQL, joinArgs, "inner")
	}
	// The caller's closure binds at the leaf, the way hasNested hands it to the final has() call; an
	// intermediate level of a chained relation contributes the nested relation's clause instead.
	// Both sit in the callScope position Laravel gives them: hasNested runs the chain through the
	// closure callScope applies before addHasWhere merges the relation constraints and before
	// toBase applies the related model's scopes, so the nested clause leads the intermediate
	// model's own wheres, its global scopes and its soft-delete predicate. Like the closure, the
	// caller's operator/count ride down to the final segment: hasNested builds every earlier
	// segment as a plain whereHas, so only the leaf clause carries the count comparison.
	var callbackScoped *OrmBuilder
	if desc.Nested == nil {
		callbackScoped, err = r.applyRelationScope(builder, callback, relatedQualifier, desc.RelatedModel, selfAlias, seedSelect)
		if err != nil {
			return nil, "", err
		}
	} else {
		nested, _, err := r.compileExistenceSubqueryIn(desc.Nested, callback, fromString, relatedQualifier, leafOperator, leafCount)
		if err != nil {
			return nil, "", err
		}
		if nested != nil {
			operator, count := ">=", 1
			if desc.Nested.Nested == nil {
				operator, count = leafOperator, leafCount
			}
			if err := applyExistenceClause(builder, nested, operator, count, core.BooleanAnd); err != nil {
				return nil, "", err
			}
		}
	}
	if relationScoped != nil {
		appendWhereClauses(builder, relationScoped.query)
	}

	// The scopes and removals the relation's default query and the caller's closure recorded land
	// on one subquery layer so OnQuery mounts, callback mounts, and removals compose identically to
	// top-level builders.
	mountedScopes, removals := mergeSubqueryScopes(relationScoped, callbackScoped)

	// Built-in SoftDeletingScope runs first (unless removed or replaced by a mount under the same
	// name), then each builder-local scope mounted on this subquery layer, then the through
	// soft-delete predicate.
	if !mountsScopeName(mountedScopes, contractsorm.SoftDeletingScope) {
		r.applySubquerySoftDelete(builder, relatedQualifier, desc.RelatedModel, removals)
	}
	builder, removals, err = r.applySubqueryMountedScopes(builder, relatedQualifier, desc.RelatedModel, selfAlias, mountedScopes, removals)
	if err != nil {
		return nil, "", err
	}

	// A soft-deletable through model filters the through table inside the existence body too, after
	// the related predicate - performJoin adds its named scope to the existence subquery (oracle,
	// /tmp/r10/through_softdelete_probe.php N12/N13). A no-op for every non-through kind.
	if !mountsScopeName(mountedScopes, contractsorm.SoftDeletableHasManyThrough) {
		r.applySubqueryThroughSoftDelete(builder, desc.ThroughTable, desc.ThroughModel, removals)
	}

	// addHasWhere merges the relation query's own constraints - the wherePivot scopes - into the
	// existence query after the caller's closure ran, so the pivot filter binds last, after a
	// nested level's exists. Only pivot-scoped relations carry the callback.
	if desc.OnPivotQuery != nil {
		scoped := r.fresh()
		if returned, ok := applyOnPivotQueryToQuery(r.queryGrammar, scoped, desc).(*OrmBuilder); ok && returned != nil {
			scoped = returned
		}
		scoped = scoped.flushWheres()
		if scoped.conditions.err != nil {
			return nil, "", scoped.conditions.err
		}
		if err := scoped.query.Error(); err != nil {
			return nil, "", err
		}
		appendWhereClauses(builder, scoped.query)
	}

	// The body selects `*`, the shape Relation::getRelationExistenceQuery's `$columns = ['*']`
	// default renders; the aggregate paths overwrite the select with their own expression.
	return builder, selfAlias, nil
}

// existenceLevelAliases reports whether a relation kind takes Laravel's self-join alias when it
// reads the parent's own table: the HasOneOrMany family, BelongsTo and the many-to-many family do;
// the through family has its own self handling (aliasing the through table in one of its two
// cases) which this port does not model, so those levels keep the plain table name.
func existenceLevelAliases(kind relationKind) bool {
	switch kind {
	case relKindHasOne, relKindHasMany, relKindBelongsTo, relKindMorphOne, relKindMorphMany, relKindMany2Many, relKindMorphToMany:
		return true
	}

	return false
}

// compileMorphExistenceSubquery is the morph-specific variant. The morph_type column is pinned on the
// related table, inside the subquery, and the type comparison the caller needs lives in the subquery.
func (r *OrmBuilder) compileMorphExistenceSubquery(desc *relationDescriptor, morphValue string, callback contractsorm.RelationCallback, countSelect bool) (*querybuilder.Builder, error) {
	return r.compileMorphExistenceSubqueryIn(desc, morphValue, callback, countSelect, desc.ParentTable, desc.ParentTable)
}

func (r *OrmBuilder) compileMorphExistenceSubqueryIn(desc *relationDescriptor, morphValue string, callback contractsorm.RelationCallback, countSelect bool, parentFrom, parentQualifier string) (*querybuilder.Builder, error) {
	builder := r.subqueryBuilder(desc.RelatedTable)
	selfAlias := ""
	relatedQualifier := desc.RelatedTable
	if desc.ParentTable != "" && desc.RelatedTable == parentFrom {
		selfAlias = nextSelfJoinAlias()
		relatedQualifier = selfAlias
		builder.From(desc.RelatedTable, selfAlias)
	}
	if parentQualifier == "" {
		parentQualifier = desc.ParentTable
	}
	if countSelect {
		setSubquerySelect(builder, "count(*)")
	}
	for _, ref := range desc.References {
		builder.WhereRaw(r.ident(parentQualifier, ref.PrimaryColumn)+" = "+r.ident(relatedQualifier, ref.ForeignColumn), nil, core.BooleanAnd)
	}
	builder.WhereRaw(r.ident(relatedQualifier, desc.MorphTypeColumn)+" = ?", []any{morphValue}, core.BooleanAnd)
	relationScoped, joinSQL, joinArgs, err := r.relationScopeQuery(desc, relatedQualifier, desc.RelatedModel, selfAlias, parentQualifier)
	if err != nil {
		return nil, err
	}
	if joinSQL != "" {
		builder.JoinRaw(joinSQL, joinArgs, "inner")
	}
	seedSelect := ""
	if countSelect {
		seedSelect = "count(*)"
	}
	callbackScoped, err := r.applyRelationScope(builder, callback, relatedQualifier, desc.RelatedModel, selfAlias, seedSelect)
	if err != nil {
		return nil, err
	}
	if relationScoped != nil {
		appendWhereClauses(builder, relationScoped.query)
	}
	mountedScopes, removals := mergeSubqueryScopes(relationScoped, callbackScoped)
	if !mountsScopeName(mountedScopes, contractsorm.SoftDeletingScope) {
		r.applySubquerySoftDelete(builder, relatedQualifier, desc.RelatedModel, removals)
	}
	builder, _, err = r.applySubqueryMountedScopes(builder, relatedQualifier, desc.RelatedModel, selfAlias, mountedScopes, removals)
	if err != nil {
		return nil, err
	}

	return builder, nil
}

// compileAggregateSubquery returns the framework builder for the inner SELECT of an aggregate. The
// select expression is withAggregate's (QueriesRelationships.php:876-887, vendor v12.55.1): the
// aggregate column - an Expression's raw value, or the wrapped column qualified with the related
// table ("*" kept bare) - inside the function call, and the bare aggregate column for exists:
//
//	$expression = $function === 'exists' ? $aggregateColumn : sprintf('%s(%s)', $function, $aggregateColumn);
//
// so withExists('foo') reads `exists(select * from ...)`.
func (r *OrmBuilder) compileAggregateSubquery(desc *relationDescriptor, column any, fn string, cb contractsorm.RelationCallback) (*querybuilder.Builder, error) {
	parentFrom, parentQualifier := desc.ParentTable, desc.ParentTable
	if alias := r.conditions.existenceAlias; alias != "" {
		parentFrom, parentQualifier = desc.ParentTable+" as "+alias, alias
	} else if from := r.aggregateFromTable(r.parentModel()); from != "" {
		parentFrom = from
	}

	var selectExpr string
	inner, _, err := r.compileExistenceSubqueryWithSelect(desc, cb, parentFrom, parentQualifier, ">=", 1, func(selfAlias string) string {
		selectExpr = r.aggregateSelectExpression(desc, column, fn, selfAlias)
		return selectExpr
	})
	if err != nil {
		return nil, err
	}
	if inner == nil {
		return nil, nil
	}

	// Mirrors Laravel's QueriesRelationships::withAggregate (lines 906-912): drop any orderings
	// (including those added by mounted scopes) and clamp multi-column selects back to column 0
	// while clearing select bindings so a SelectSub/SelectRaw binding never leaks to the outer query.
	// Because the subquery was seeded upfront with Expression(selectExpr), an explicit Select("*")
	// from a callback or mounted scope stays untouched as length-1 ["*"].
	state := inner.State()
	state.Orders = nil
	state.Bindings["order"] = []any{}
	if len(state.Columns) == 0 {
		setSubquerySelect(inner, selectExpr)
	} else if len(state.Columns) > 1 {
		state.Columns = state.Columns[:1]
		state.Bindings["select"] = []any{}
	}

	return inner, nil
}

func (r *OrmBuilder) aggregateSelectExpression(desc *relationDescriptor, column any, fn, selfAlias string) string {
	columnValue, _ := aggregateColumnValue(column)

	var aggregateColumn string
	if core.IsExpression(column) {
		// An Expression column is spliced verbatim: getValue($column).
		aggregateColumn = columnValue
	} else {
		aggregateColumn = "*"
		switch {
		case columnValue == "*" || columnValue == "":
			// The default "*" stands.
		case strings.Contains(columnValue, "."):
			// A qualified column is wrapped as-is; qualifyColumn leaves a dotted name alone, so a
			// pivot column like "user_role.price" keeps its own table.
			aggregateColumn = r.queryGrammar.Wrap(columnValue)
		case selfAlias != "":
			// The self-join's column wears the subquery alias, the way getRelationHashedColumn
			// prefixes getRelationCountHash(false) for a same-table column.
			aggregateColumn = r.ident(selfAlias, columnValue)
		default:
			aggregateColumn = r.ident(desc.RelatedTable, columnValue)
		}
	}

	if fn == "exists" {
		return aggregateColumn
	}
	return fmt.Sprintf("%s(%s)", fn, aggregateColumn)
}

// ---------------------------------------------------------------------------
// Internal: relation conditions on the compiled statement
// ---------------------------------------------------------------------------

// deferWhere writes one deferred where entry at the end of the query's where list, and its marker at
// the end of the "where" bindings - the place Laravel's whereNotNull / addWhereExistsQuery write the
// clause and its bindings at call time (see deferredWhere).
func (r *OrmBuilder) deferWhere(boolean string, payload *deferredWhere) {
	state := r.query.State()
	state.Wheres = append(state.Wheres, core.Where{Type: core.WhereDeferredType, Boolean: boolean, Value: payload})
	_ = r.query.AddBinding(payload, "where")
}

// deferredWhereScope is what the deferred entries of one where list render against: parent is the
// model an existence clause correlates to and an onlyTrashed predicate filters; trashedTable is the
// qualifier of that predicate, the parent's table when empty (an existence subquery names the
// related side's, which may be the self-join alias); existenceAlias is the enclosing existence
// level's self-join alias, which the existence clauses correlate to.
type deferredWhereScope struct {
	parent         any
	trashedTable   string
	existenceAlias string
}

// deferredWhereScope is the scope a query's own where list renders against: its model (or the
// destination's), and the self-join alias of the existence level its builder scopes.
func (r *OrmBuilder) deferredWhereScope() deferredWhereScope {
	return deferredWhereScope{parent: r.parentModel(), existenceAlias: r.conditions.existenceAlias}
}

// resolveDeferredWheres renders every deferred entry in builder's where list - nested groups
// included - now that the model is known, in place: an entry is replaced by the where(s) it renders
// and its marker binding by their bindings, or both are removed when it renders nothing (an
// onlyTrashed on a model without the framework's soft-delete type), and a nested group left with no
// where disappears, as AddNestedWhereQuery would not have added it. So the statement reads in call
// order, the way Laravel's single where list does.
//
// builder is always the statement's own copy (newBuilder's clone, withScopesApplied's clone, a
// subquery's fresh scope builder): its where list and bindings are replaced, never written through.
// A nested group's builder is shared with the query the copy was cloned from, so a group holding
// deferred entries is cloned before it is rewritten - compiling twice, or ToSql then running, leaves
// the persistent query as it was. The grammar never sees a deferred entry.
func (r *OrmBuilder) resolveDeferredWheres(builder *querybuilder.Builder, scope deferredWhereScope) error {
	state := builder.State()
	if !containsDeferredWhere(state.Wheres) {
		return nil
	}

	rendered := make(map[*deferredWhere]renderedDeferred)
	wheres, err := r.resolveDeferredList(builder, state.Wheres, scope, rendered)
	if err != nil {
		return err
	}

	state.Wheres = wheres
	state.Bindings["where"] = replaceDeferredMarkers(state.Bindings["where"], rendered)

	return nil
}

// resolveDeferredList renders the deferred entries of one where list, recursing into the nested
// groups that hold any, and records each entry's rendered bindings under its marker. A nested group
// renders against the enclosing scope unchanged - parent, alias and qualifier - as a where closure's
// builder shares the enclosing builder's model. Rendering errors inside a nested group are dropped with
// the group's scratch receiver, as the finished group's own query dropped them; the clause it could
// not render is simply absent.
func (r *OrmBuilder) resolveDeferredList(builder *querybuilder.Builder, wheres []core.Where, scope deferredWhereScope, rendered map[*deferredWhere]renderedDeferred) ([]core.Where, error) {
	out := make([]core.Where, 0, len(wheres))

	for _, where := range wheres {
		switch {
		case where.Type == core.WhereDeferredType:
			payload, ok := where.Value.(*deferredWhere)
			if !ok {
				continue
			}

			// One call renders once per statement, as Laravel runs a whereHas callback once at call
			// time: an entry reached a second time - the same pre-built query nested by two where
			// closures - reuses the first rendering, so its SQL and its bindings stay in step
			// (oracle, illuminate/database v12.55.1, real sqlite,
			// /Users/dog/.claude/jobs/013c27a0/tmp/r15d/oracle.php B3: both copies bind [1,1]).
			if done, ok := rendered[payload]; ok {
				out = append(out, done.wheres...)

				continue
			}

			// The entry renders onto a scratch builder of the same table, so its wheres and bindings
			// come back apart from the list being rebuilt.
			scratch := builder.ForNestedWhere()
			if err := r.renderDeferredWhere(scratch, payload, where.Boolean, payload.scopeFor(scope)); err != nil {
				return nil, err
			}

			out = append(out, scratch.State().Wheres...)
			rendered[payload] = renderedDeferred{
				wheres:   append([]core.Where(nil), scratch.State().Wheres...),
				bindings: append([]any(nil), scratch.State().Bindings["where"]...),
			}
		case where.Type == core.WhereNestedType && where.Query != nil && containsDeferredWhere(where.Query.State().Wheres):
			group, ok := where.Query.CloneForGrammar().(*querybuilder.Builder)
			if !ok {
				out = append(out, where)

				continue
			}

			sink := *r
			// A where closure's builder shares the enclosing builder's model instance, so its
			// onlyTrashed is qualified exactly like the enclosing one - inside a self-relation's
			// existence subquery that is the alias Laravel set on the model's table (oracle,
			// illuminate/database v12.55.1, real sqlite, /Users/dog/.claude/jobs/013c27a0/tmp/r15e/oracle2.php
			// F2c: `("laravel_reserved_0"."deleted_at" is not null)`).
			groupScope := scope
			groupWheres, err := sink.resolveDeferredList(group, group.State().Wheres, groupScope, rendered)
			if err != nil {
				return nil, err
			}
			if len(groupWheres) == 0 {
				continue
			}

			group.State().Wheres = groupWheres
			group.State().Bindings["where"] = replaceDeferredMarkers(group.State().Bindings["where"], rendered)
			where.Query = group
			if _, scopeGroup := where.Value.(scopeSliceGroup); scopeGroup && len(group.State().Bindings["where"]) == 0 {
				out = regroupScopeSlice(out, where, groupWheres)

				continue
			}
			out = append(out, where)
		default:
			out = append(out, where)
		}
	}

	return out, nil
}

// renderedDeferred is one deferred entry's rendering within a statement: the wheres it became and
// their bindings.
type renderedDeferred struct {
	wheres   []core.Where
	bindings []any
}

// scopeFor is the scope the entry renders against. The enclosing scope applies - with its qualifier
// and self-join alias - unless the entry carries a closure's own model (see deferredWhere.model) that
// addresses a different table, or the enclosing scope has no model at all; then the entry renders
// against its own model, as Laravel renders the clause on the builder it was called on. The tables
// are compared rather than the Go types, so a slice destination (&[]Node{}) or another type mapped to
// the same table keeps the enclosing alias.
func (p *deferredWhere) scopeFor(scope deferredWhereScope) deferredWhereScope {
	if p.model == nil {
		return scope
	}
	if scope.parent != nil && sameTable(p.model, scope.parent) {
		return scope
	}

	return deferredWhereScope{parent: p.model}
}

// sameTable reports whether two models resolve to the same table.
func sameTable(a, b any) bool {
	left, err := tableNameFor(a)
	if err != nil || left == "" {
		return false
	}
	right, err := tableNameFor(b)

	return err == nil && left == right
}

// stampClosureModel records a where closure's own model on the deferred entries of its where list
// that carry none yet, nested groups included. Only called when the closure set the model itself.
func stampClosureModel(wheres []core.Where, model any) {
	for _, where := range wheres {
		switch {
		case where.Type == core.WhereDeferredType:
			if payload, ok := where.Value.(*deferredWhere); ok && payload.model == nil {
				payload.model = model
			}
		case where.Type == core.WhereNestedType && where.Query != nil:
			if group, ok := where.Query.(*querybuilder.Builder); ok {
				stampClosureModel(group.State().Wheres, model)
			}
		}
	}
}

// scopeSliceGroup marks a nested where created by a scope regroup (groupWhereSliceForScopeIn) in the
// where's Value, which the grammar does not read for a nested where. Laravel decides that group from
// the clauses its slice actually wrote; a deferred entry that renders nothing (an onlyTrashed on a
// model without the framework soft-delete type, an empty closure group) is only known when the
// statement compiles, so the resolver re-decides a marked group on the statement's copy
// (regroupScopeSlice).
type scopeSliceGroup struct{}

// regroupScopeSlice applies groupWhereSliceForScope's rule to a scope slice after its deferred entries
// rendered: wrapped in one group, its boolean the slice's first, when the slice still holds an "or";
// appended flat otherwise. A scope group keeps its bindings in the parent's list, so flattening it
// moves no binding.
func regroupScopeSlice(out []core.Where, where core.Where, slice []core.Where) []core.Where {
	if !slices.ContainsFunc(slice, func(item core.Where) bool { return strings.Contains(item.Boolean, "or") }) {
		return append(out, slice...)
	}

	where.Boolean = strings.ReplaceAll(slice[0].Boolean, " not", "")

	return append(out, where)
}

// replaceDeferredMarkers rebuilds a "where" binding list with every deferred entry's marker replaced,
// in place, by the bindings the entry rendered (none when it rendered nothing).
func replaceDeferredMarkers(bindings []any, rendered map[*deferredWhere]renderedDeferred) []any {
	out := make([]any, 0, len(bindings))
	for _, binding := range bindings {
		if marker, ok := binding.(*deferredWhere); ok {
			out = append(out, rendered[marker].bindings...)

			continue
		}

		out = append(out, binding)
	}

	return out
}

// containsDeferredWhere reports whether a where list holds a deferred entry, directly or inside a
// nested group.
func containsDeferredWhere(wheres []core.Where) bool {
	for _, where := range wheres {
		if where.Type == core.WhereDeferredType {
			return true
		}
		if where.Type == core.WhereNestedType && where.Query != nil && containsDeferredWhere(where.Query.State().Wheres) {
			return true
		}
	}

	return false
}

// renderDeferredWhere renders one deferred entry onto builder: an onlyTrashed / withoutTrashed
// call's predicate, or an existence clause with the entry's boolean.
func (r *OrmBuilder) renderDeferredWhere(builder *querybuilder.Builder, payload *deferredWhere, boolean string, scope deferredWhereScope) error {
	if payload.onlyTrashed {
		return renderTrashedWhere(builder, boolean, scope, true)
	}
	if payload.withoutTrashed {
		return renderTrashedWhere(builder, boolean, scope, false)
	}

	return r.renderRelationExistence(builder, payload.relation, boolean, scope)
}

// renderTrashedWhere writes OnlyTrashed's "is not null" (not=true) or WithoutTrashed's "is null"
// (not=false) predicate where Laravel's onlyTrashed / withoutTrashed macros write them: each macro
// removes SoftDeletingScope and calls whereNotNull / whereNull on the builder at call time, so the
// predicate sits at the call's position and nothing is regrouped (no scope is applied for it). Each
// call writes its own predicate, as each macro call does. A model without the framework's
// soft-delete type renders nothing.
//
// Oracle (illuminate/database v12.55.1, real sqlite, under
// /Users/dog/.claude/jobs/013c27a0/tmp/r15-probes/r15-r14-mutants/: probe2.out P8, probe3.out
// R1-R4): where->onlyTrashed->where->onlyTrashed compiles `"email" = ? and "deleted_at" is not null
// and "id" = ? and "deleted_at" is not null`; whereHas->onlyTrashed compiles `exists (...) and
// "deleted_at" is not null`, onlyTrashed->whereHas compiles `"deleted_at" is not null and exists
// (...)`.
func renderTrashedWhere(builder *querybuilder.Builder, boolean string, scope deferredWhereScope, not bool) error {
	if scope.parent == nil {
		return nil
	}

	column, ok := softDeleteColumn(scope.parent)
	if !ok {
		return nil
	}

	table := scope.trashedTable
	if table == "" {
		var err error
		if table, err = tableNameFor(scope.parent); err != nil || table == "" {
			return err
		}
	}

	builder.WhereNull(table+"."+column, boolean, not)

	return nil
}

// renderRelationExistence renders one relation existence condition onto builder.
//
// The correlated subquery is assembled by the framework builder and rendered to the SQL and bindings
// the statement carries, so what is decided here is only the clause: the same EXISTS optimisation,
// negation and conjunction the GORM path hands over, and for the polymorphic variants the same set of
// per-type clauses joined into one group.
func (r *OrmBuilder) renderRelationExistence(builder *querybuilder.Builder, item relationExistence, boolean string, scope deferredWhereScope) error {
	parent := scope.parent
	if parent == nil {
		return errors.OrmQueryEmptyRelation
	}

	if item.morphAuto || len(item.morphTypes) > 0 {
		return r.applyMorphRelation(builder, parent, item, boolean, scope)
	}

	desc, err := relations.ResolveRelation(parent, item.relation)
	if err != nil {
		return err
	}

	if desc.Kind == relKindMorphTo {
		// Laravel's has() on a MorphTo delegates to hasMorph($relation, ['*'], ...): the morph values
		// are read from the parent table itself rather than from model instances, so the clause
		// resolves its types through the auto path.
		item.morphAuto = true

		return r.applyMorphRelation(builder, parent, item, boolean, scope)
	}

	// hasNested always renders the first segment as a plain exists - not exists for the doesntHave
	// shape (operator "<", count 1) - and hands the caller's operator/count to the final segment, so
	// a dotted chain keeps its count comparison on the leaf.
	leafOperator, leafCount := item.operator, item.count
	outerOperator, outerCount := item.operator, item.count
	if desc.Nested != nil {
		outerOperator, outerCount = ">=", 1
		if item.operator == "<" && item.count == 1 {
			outerOperator = "<"
			leafOperator, leafCount = ">=", 1
		}
	}

	// A builder that is itself a self-aliased existence level - a whereHas callback's query inside
	// getRelationExistenceQueryForSelfRelation, whose model's table was renamed to the alias -
	// correlates its own existence clauses to the alias, and its from string is the aliased one, so a
	// same-table relation under it does not alias again (`$parentQuery->getQuery()->from` is
	// "<table> as <alias>"). A where closure inside such a level writes onto that level's query, so
	// its existence clauses correlate to the alias as well (oracle
	// /Users/dog/.claude/jobs/013c27a0/tmp/r15bgate-probes/selfnest.php P3).
	parentFrom, parentQualifier := desc.ParentTable, desc.ParentTable
	if alias := scope.existenceAlias; alias != "" {
		parentFrom, parentQualifier = desc.ParentTable+" as "+alias, alias
	}

	inner, _, err := r.compileExistenceSubqueryIn(desc, item.callback, parentFrom, parentQualifier, leafOperator, leafCount)
	if err != nil {
		return err
	}
	if inner == nil {
		return nil
	}

	return applyExistenceClause(builder, inner, outerOperator, outerCount, boolean)
}

// applyMorphRelation adds a polymorphic existence condition. Each requested type is a table of its
// own, so the types contribute one alternative each to a single group, which the condition's
// conjunction then attaches to the query: every type after the first is joined with "or", the shape
// Laravel's hasMorph renders with one orWhere closure per type.
//
// A `['*']` condition (morphAuto) resolves its types first — hasMorph reads the parent table's
// distinct morph-type values at call time, keeping the non-empty ones — and reports a relation kind
// other than MorphTo as unsupported, because Eloquent's auto-discovery builds per-type belongs-to
// queries, which only a MorphTo can feed.
func (r *OrmBuilder) applyMorphRelation(builder *querybuilder.Builder, parent any, item relationExistence, boolean string, scope deferredWhereScope) error {
	desc, err := relations.ResolveRelation(parent, item.relation)
	if err != nil {
		return err
	}

	parentFrom, parentQualifier := desc.ParentTable, desc.ParentTable
	if alias := scope.existenceAlias; alias != "" {
		parentFrom, parentQualifier = desc.ParentTable+" as "+alias, alias
	}

	if item.morphAuto {
		return r.applyAutoMorphRelation(builder, parent, desc, item, boolean, parentFrom, parentQualifier)
	}

	switch desc.Kind {
	case relKindMorphOne, relKindMorphMany, relKindMorphTo:
	default:
		return errors.OrmRelationUnsupported.Args(item.relation, fmt.Sprintf("%T", parent), "morph (must be polymorphic relation)")
	}

	// Strict morph mode pre-flight: Laravel's hasMorph resolves every requested type with
	// (new $type)->getMorphClass() while the per-type orWhere closures are built — the where()
	// closure runs synchronously (QueriesRelationships.php:289) — so an unmapped type raises
	// ClassMorphViolationException at call time. The clause builder below runs inside WhereNested,
	// which cannot return an error, and its per-type skip stays the lax GORM-path parity for
	// types whose table does not resolve; the strict failure is raised here, where it can leave
	// the function. While strict mode is off resolveMorphValue never fails and this loop changes
	// nothing.
	for _, typeModel := range item.morphTypes {
		if relatedTable, err := tableNameFor(typeModel); err == nil {
			if _, err := relations.ResolveMorphValue(typeModel, relatedTable); err != nil {
				return err
			}
		}
	}

	var altErr error
	builder.WhereNested(func(group *querybuilder.Builder) *querybuilder.Builder {
		altErr = r.addMorphAlternatives(group, desc, item, item.morphTypes, parentFrom, parentQualifier)

		return group
	}, boolean)

	return altErr
}

// applyAutoMorphRelation adds the `types = ['*']` form: the morph values are read from the parent
// table itself instead of coming from model instances. Every value resolves through the morph map —
// the port has no class strings to instantiate — and a value the map does not know is reported with
// OrmMorphTypeUnknown, where Laravel would fail constructing the class the stored value names.
func (r *OrmBuilder) applyAutoMorphRelation(builder *querybuilder.Builder, parent any, desc *relationDescriptor, item relationExistence, boolean string, parentFrom, parentQualifier string) error {
	if desc.Kind != relKindMorphTo {
		return errors.OrmRelationUnsupported.Args(item.relation, fmt.Sprintf("%T", parent), `auto morph discovery ("*") requires a MorphTo relation`)
	}

	aliases, err := r.distinctMorphTypes(parent, desc)
	if err != nil {
		return err
	}

	// An empty type list degenerates to `where 0 <operator> <count>` on the outer query — the
	// hasMorph branch that keeps has() over a table with no morph values from matching anything
	// (oracle: `select * from "photos" where 0 >= ?`, binding 1).
	if len(aliases) == 0 {
		applySimpleWhere(builder, querybuilder.Expression{Value: "0"}, []any{item.operator, item.count}, boolean)

		return nil
	}

	samples := make([]any, 0, len(aliases))
	for _, alias := range aliases {
		sample := morphmap.Find(alias)
		if sample == nil {
			return errors.OrmMorphTypeUnknown.Args(alias)
		}

		samples = append(samples, sample)
	}

	if parentQualifier == "" {
		parentQualifier = desc.ParentTable
	}

	var altErr error
	builder.WhereNested(func(group *querybuilder.Builder) *querybuilder.Builder {
		altErr = r.addMorphAlternatives(group, desc, item, samples, parentFrom, parentQualifier)
		if altErr != nil {
			return group
		}

		// The negated forms carry Laravel's null-morph alternative: without it a row that stores no
		// morph type at all could never match a "not having the relation" condition (oracle:
		// `or "photos"."imageable_type" is null`).
		if morphNullApplies(item.operator, item.count) {
			// The column is written the way a caller writes one — unquoted, table-qualified — because
			// the compiler quotes each segment itself; an already-quoted name would be quoted again.
			group.WhereNull(parentQualifier+"."+desc.MorphTypeColumn, core.BooleanOr, false)
		}

		return group
	}, boolean)

	return altErr
}

// addMorphAlternatives adds one set of clauses per type to the group, joining every type after the
// first with an "or" conjunction. A type the lax path cannot resolve contributes nothing rather
// than failing the query, which is what the GORM path does: it skips the type and keeps the
// others. An unmapped model under strict mode never reaches this skip — applyMorphRelation's
// pre-flight has already raised the class violation. Subquery/callback compilation errors for a
// resolved type propagate back to the caller rather than being swallowed.
func (r *OrmBuilder) addMorphAlternatives(group *querybuilder.Builder, desc *relationDescriptor, item relationExistence, types []any, parentFrom, parentQualifier string) error {
	first := true
	for _, typeModel := range types {
		relatedTable, err := tableNameFor(typeModel)
		if err != nil {
			continue
		}

		morphValue, err := relations.ResolveMorphValue(typeModel, relatedTable)
		if err != nil {
			continue
		}

		typeBoolean := core.BooleanOr
		if first {
			typeBoolean = core.BooleanAnd
		}

		if err := r.applyMorphTypeClause(group, desc, typeModel, relatedTable, morphValue, item, typeBoolean, parentFrom, parentQualifier); err != nil {
			return err
		}

		first = false
	}

	return nil
}

// morphNullApplies mirrors hasMorph's `$checkMorphNull` for the auto-discovery form: the negated
// comparisons are the ones that add `or <morph type> is null`.
func morphNullApplies(operator string, count int) bool {
	switch operator {
	case "<":
		return count >= 1
	case "<=":
		return count >= 0
	case "=":
		return count == 0
	case "!=":
		return count >= 1
	}

	return false
}

// distinctMorphTypes reads the MorphTo relation's distinct morph-type values from the parent table,
// the way hasMorph(['*']) plucks `$this->model->newModelQuery()->distinct()->pluck($type)` and drops
// the empty values. The read runs on the receiver's connection while the clause is compiled, and it
// is deliberately unscoped: newModelQuery registers no global scopes and no soft-delete filter, so
// trashed or scope-excluded parents still contribute their types, exactly as they do in Laravel.
func (r *OrmBuilder) distinctMorphTypes(parent any, desc *relationDescriptor) ([]string, error) {
	values := []any{}
	read := r.relatedQuery(parent).RemoveScope(contractsorm.SoftDeletingScope).WithTrashed().Distinct(desc.MorphTypeColumn)
	if err := read.Pluck(desc.MorphTypeColumn, &values); err != nil {
		return nil, err
	}

	aliases := make([]string, 0, len(values))
	for _, value := range values {
		if alias := morphTypeToString(value); alias != "" {
			aliases = append(aliases, alias)
		}
	}

	return aliases, nil
}

// applyMorphTypeClause adds the clauses one requested type contributes to the group, joined to the
// earlier alternatives with typeBoolean.
//
// The type is pinned inside the subquery for the outbound kinds, whose morph column lives on the
// related table. For the inverse kind the pair lives in a group of its own — Laravel wraps each type
// in an orWhere closure — so it reads `(<type> = ? and exists (...))`, the shape the oracle pins for
// `has('imageable')` over photos.
func (r *OrmBuilder) applyMorphTypeClause(builder *querybuilder.Builder, desc *relationDescriptor, typeModel any, relatedTable, morphValue string, item relationExistence, typeBoolean string, parentFrom, parentQualifier string) error {
	callback := item.callback
	if item.morphCallback != nil {
		morphCallback := item.morphCallback
		callback = func(query contractsorm.Query) contractsorm.Query {
			return morphCallback(query, morphValue)
		}
	}

	if parentQualifier == "" {
		parentQualifier = desc.ParentTable
	}

	countSelect := !shouldUseExists(item.operator, item.count)

	if desc.Kind == relKindMorphTo {
		inner, err := r.compileMorphToExistenceSubquery(desc, relatedTable, typeModel, callback, countSelect, parentFrom, parentQualifier)
		if err != nil {
			return err
		}

		var clauseErr error
		builder.WhereNested(func(pair *querybuilder.Builder) *querybuilder.Builder {
			pair.WhereRaw(r.ident(parentQualifier, desc.MorphTypeColumn)+" = ?", []any{morphValue}, core.BooleanAnd)

			clauseErr = applyExistenceClause(pair, inner, item.operator, item.count, core.BooleanAnd)

			return pair
		}, typeBoolean)

		return clauseErr
	}

	inner, err := r.compileMorphExistenceSubqueryIn(desc, morphValue, callback, countSelect, parentFrom, parentQualifier)
	if err != nil {
		return err
	}

	return applyExistenceClause(builder, inner, item.operator, item.count, typeBoolean)
}

// compileMorphToExistenceSubquery builds the belongs-to-shaped inner query an inverse polymorphic
// condition correlates against one of its types: the parent's morph id against that type's own key,
// the operand order Laravel's per-type BelongsTo writes (flipping to the aliased owner key first on
// self-referential targets, matching BelongsTo::getRelationExistenceQueryForSelfRelation).
func (r *OrmBuilder) compileMorphToExistenceSubquery(desc *relationDescriptor, relatedTable string, relatedModel any, callback contractsorm.RelationCallback, countSelect bool, parentFrom, parentQualifier string) (*querybuilder.Builder, error) {
	ownerKey := desc.MorphOwnerKey
	if ownerKey == "" {
		ownerKey = "id"
	}

	builder := r.subqueryBuilder(relatedTable)
	selfAlias := ""
	relatedQualifier := relatedTable
	if desc.ParentTable != "" && relatedTable == parentFrom {
		selfAlias = nextSelfJoinAlias()
		relatedQualifier = selfAlias
		builder.From(relatedTable, selfAlias)
	}
	if parentQualifier == "" {
		parentQualifier = desc.ParentTable
	}
	if countSelect {
		setSubquerySelect(builder, "count(*)")
	}
	if selfAlias != "" {
		builder.WhereRaw(r.ident(relatedQualifier, ownerKey)+" = "+r.ident(parentQualifier, desc.MorphIDColumn), nil, core.BooleanAnd)
	} else {
		builder.WhereRaw(r.ident(parentQualifier, desc.MorphIDColumn)+" = "+r.ident(relatedQualifier, ownerKey), nil, core.BooleanAnd)
	}

	relationScoped, joinSQL, joinArgs, err := r.relationScopeQuery(desc, relatedQualifier, relatedModel, selfAlias, parentQualifier)
	if err != nil {
		return nil, err
	}
	if joinSQL != "" {
		builder.JoinRaw(joinSQL, joinArgs, "inner")
	}
	seedSelect := ""
	if countSelect {
		seedSelect = "count(*)"
	}
	callbackScoped, err := r.applyRelationScope(builder, callback, relatedQualifier, relatedModel, selfAlias, seedSelect)
	if err != nil {
		return nil, err
	}
	if relationScoped != nil {
		appendWhereClauses(builder, relationScoped.query)
	}
	mountedScopes, removals := mergeSubqueryScopes(relationScoped, callbackScoped)
	if !mountsScopeName(mountedScopes, contractsorm.SoftDeletingScope) {
		r.applySubquerySoftDelete(builder, relatedQualifier, relatedModel, removals)
	}
	builder, _, err = r.applySubqueryMountedScopes(builder, relatedQualifier, relatedModel, selfAlias, mountedScopes, removals)
	if err != nil {
		return nil, err
	}

	return builder, nil
}

// applyExistenceClause adds one existence clause, or the count comparison that stands in for it when
// EXISTS is not the matching shape. The subquery is rendered from the framework builder, so no GORM
// statement carries it.
func applyExistenceClause(builder *querybuilder.Builder, inner *querybuilder.Builder, operator string, count int, boolean string) error {
	if shouldUseExists(operator, count) {
		subquery, bindings := inner.ToSelectSQL()
		if err := inner.Error(); err != nil {
			return err
		}
		builder.WhereRaw(existenceKeyword(operator, count)+" ("+subquery+")", bindings, boolean)

		return nil
	}

	if len(inner.State().Columns) == 0 {
		setSubquerySelect(inner, "count(*)")
	}
	subquery, bindings := inner.ToSelectSQL()
	if err := inner.Error(); err != nil {
		return err
	}
	_ = builder.AddBinding(bindings, "where")
	// The count is inlined as a raw expression, the way Laravel's addWhereCountQuery writes
	// new Expression($count) for a numeric count, and the comparison goes through the builder's
	// where path so the operator is validated: an unknown operator is swapped for "=" and bound as
	// the value, discarding the count, the handling Builder::where() gives both. Concatenating the
	// comparison put a caller string into the statement verbatim.
	applySimpleWhere(builder, querybuilder.Expression{Value: "(" + subquery + ")"},
		[]any{operator, querybuilder.Expression{Value: strconv.Itoa(count)}}, boolean)

	return nil
}

// existenceKeyword names the clause an existence condition becomes, negated when the condition asked
// for the rows without the relation.
func existenceKeyword(operator string, count int) string {
	if operator == "<" && count == 1 {
		return "not exists"
	}

	return "exists"
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

// relatedChild returns a child query addressing one table and matching a column against a list of
// values. It is the shape every eager loader builds per chunk: the constraint goes straight onto the
// child's builder, the way Eloquent's addEagerConstraints writes it, so it keeps its place ahead of
// anything a relation scope or callback adds.
//
// The column is named the way a caller writes one — unquoted, with a dot separating a table from its
// column — because the compiler quotes each segment. A name that arrived already quoted would be
// quoted again and the statement would not run.
func (r *OrmBuilder) relatedChild(table string, column string, values []any) *OrmBuilder {
	// The child starts from no conditions of its own, as the fresh session it replaced did. Inheriting
	// the receiver's would carry the parent query's where clause into the child and narrow it to the
	// rows the parent matched.
	child := r.fresh()
	child.query.From(table, "")

	child.query.WhereIn(column, values, core.BooleanAnd, false)

	return child
}

// subqueryScopeRemovals carries the scope-removal state a relation's default query (OnQuery) and
// the caller's existence/count closure leave on the subquery builder, so the related model's
// built-in soft-delete predicate and the subquery's mounted scopes honour it the way Laravel's
// subquery builder does. Laravel runs the closure on the subquery (Builder::has -> callScope) and
// merges the relation's own removals (addHasWhere -> mergeConstraintsFrom ->
// withoutGlobalScopes($from->removedScopes())), so both sets land on one builder and every deferred
// scope is applied on top of them: a name recorded by RemoveScope drops exactly that scope, and
// WithTrashed() and OnlyTrashed() drop SoftDeletingScope - OnlyTrashed's own "is not null" is a
// where its call wrote, a deferred entry rendered at the call's position by finishSubqueryScope,
// not a scope.
type subqueryScopeRemovals struct {
	names          []string
	withTrashed    bool
	withoutTrashed bool
	onlyTrashed    bool
}

// removes reports whether the named scope was removed via RemoveScope.
func (s subqueryScopeRemovals) removes(name string) bool {
	return slices.Contains(s.names, name)
}

// scopeRemovalsOf collects the removal state a relation callback or OnQuery left on its scoped
// builder. A nil builder (no callback, no default query) removes nothing.
func scopeRemovalsOf(scoped *OrmBuilder) subqueryScopeRemovals {
	if scoped == nil {
		return subqueryScopeRemovals{}
	}

	return subqueryScopeRemovals{
		names:          append([]string(nil), scoped.conditions.removedScopes...),
		withTrashed:    scoped.conditions.withTrashed,
		withoutTrashed: scoped.conditions.withoutTrashed,
		onlyTrashed:    scoped.conditions.onlyTrashed,
	}
}

// merge folds other's removals into s - the closure's and the relation default's sets both apply to
// one subquery builder in Laravel, so a name from either removes the scope and a trashed flag from
// either governs the soft-delete predicate.
func (s subqueryScopeRemovals) merge(other subqueryScopeRemovals) subqueryScopeRemovals {
	s.names = append(s.names, other.names...)
	s.withTrashed = s.withTrashed || other.withTrashed
	s.withoutTrashed = s.withoutTrashed || other.withoutTrashed
	s.onlyTrashed = s.onlyTrashed || other.onlyTrashed

	return s
}

// applySubquerySoftDelete adds the related model's "not soft deleted" predicate inside an existence
// subquery. Laravel applies the related model's SoftDeletingScope to the subquery, and the compiled
// relation read (applySoftDelete) already filters deleted rows, so without this an existence check
// would match a parent whose only related rows are soft-deleted. Only the framework's own soft-delete
// type is handled: a related model still declaring gorm.DeletedAt is left to GORM, exactly as on every
// other compiled path.
func (r *OrmBuilder) applySubquerySoftDelete(builder *querybuilder.Builder, table string, model any, removals subqueryScopeRemovals) {
	if !usesFrameworkSoftDeleteModel(model) {
		return
	}

	column, ok := softDeleteColumn(model)
	if !ok {
		return
	}

	// The built-in soft-delete predicate is governed by WithTrashed() / WithoutTrashed() /
	// OnlyTrashed() and RemoveScope(SoftDeletingScope) on the relation's default query or the
	// caller's closure, just as applySoftDelete governs the main-path predicate: each of them drops
	// it. WithoutTrashed / OnlyTrashed mirror Laravel's macros, which remove the scope and write
	// their whereNull / whereNotNull where called; finishSubqueryScope rendered those predicates
	// among the closure's / relation's own wheres, so nothing is written for them here.
	if removals.onlyTrashed || removals.withoutTrashed || removals.withTrashed || removals.removes(contractsorm.SoftDeletingScope) {
		return
	}

	// A structured where, so the grammar compiles Laravel's lowercase "is null" through
	// compileWhereNull instead of rendering a raw fragment's own casing.
	builder.WhereNull(table+"."+column, core.BooleanAnd, false)
}

// applySubqueryThroughSoftDelete adds a soft-deletable through model's "not soft deleted" predicate
// inside an existence subquery. Laravel registers it as the named "SoftDeletableHasManyThrough"
// global scope (HasOneOrManyThrough::performJoin), so - exactly as on the main path
// (applyThroughSoftDelete) - removing that name via RemoveScope / WithTrashedParents drops
// it, while a withTrashed()/onlyTrashed() or a SoftDeletingScope removal leaves it in place: those
// target the related model's scope alone. Oracle (illuminate/database v12.55.1, real sqlite,
// /tmp/g13b_v/probeC.php): the whereHas body carries `... and "tc_posts"."deleted_at" is null and
// "tc_users"."deleted_at" is null`; withoutGlobalScopes() drops both, a
// withoutGlobalScope('SoftDeletableHasManyThrough') drops only the through predicate, and
// withTrashed()/withoutGlobalScope(SoftDeletingScope) keep it.
func (r *OrmBuilder) applySubqueryThroughSoftDelete(builder *querybuilder.Builder, table string, model any, removals subqueryScopeRemovals) {
	if !usesFrameworkSoftDeleteModel(model) {
		return
	}

	column, ok := softDeleteColumn(model)
	if !ok {
		return
	}

	if removals.removes(contractsorm.SoftDeletableHasManyThrough) {
		return
	}

	builder.WhereNull(table+"."+column, core.BooleanAnd, false)
}

// mergeSubqueryScopes combines the builder-local scopes and removals recorded on a relation's
// default query (OnQuery) and the caller's existence/aggregate callback for one subquery layer.
// OnQuery runs first, so the callback's RemoveScope drops a scope OnQuery mounted, and the
// callback's ApplyScope replaces or appends to OnQuery's mounts and clears any earlier removal of
// that name.
func mergeSubqueryScopes(relationScoped, callbackScoped *OrmBuilder) ([]mountedScope, subqueryScopeRemovals) {
	var baseScopes []mountedScope
	if relationScoped != nil {
		baseScopes = relationScoped.conditions.scopes
	}

	return mergeMountedScopes(baseScopes, scopeRemovalsOf(relationScoped), callbackScoped)
}

// mergeMountedScopes folds an overlay builder's removals and mounted scopes on top of a snapshotted
// base scope list and removal set, returning fresh slices so callers can safely reuse the base
// across multiple aggregate levels.
func mergeMountedScopes(baseScopes []mountedScope, baseRemovals subqueryScopeRemovals, overlay *OrmBuilder) ([]mountedScope, subqueryScopeRemovals) {
	removals := subqueryScopeRemovals{
		names:          append([]string(nil), baseRemovals.names...),
		withTrashed:    baseRemovals.withTrashed,
		withoutTrashed: baseRemovals.withoutTrashed,
		onlyTrashed:    baseRemovals.onlyTrashed,
	}
	scopes := append([]mountedScope(nil), baseScopes...)
	if overlay != nil {
		cbRemovals := scopeRemovalsOf(overlay)
		removals = removals.merge(cbRemovals)
		for _, name := range cbRemovals.names {
			scopes = removeMountedScope(scopes, name)
		}
		for _, mounted := range overlay.conditions.scopes {
			if mounted.remounted {
				scopes = removeMountedScope(scopes, mounted.name)
			}
			scopes = setMountedScope(scopes, mounted.name, mounted.scope, mounted.remounted)
			removals.names = dropScopeName(removals.names, mounted.name)
		}
	}

	return scopes, removals
}

// applySubqueryMountedScopes runs the builder-local scopes mounted on this subquery layer directly
// against builder, in mount order, after the built-in soft-delete predicate. Each scope runs on an
// OrmBuilder wrapping builder with relatedModel and selfAlias so its wheres, deferred OnlyTrashed /
// WhereHas entries, and boolean regrouping (addNewWheresWithinGroup) all operate on the full
// subquery builder with no incremental where-slice copying.
func (r *OrmBuilder) applySubqueryMountedScopes(builder *querybuilder.Builder, table string, relatedModel any, selfAlias string, scopes []mountedScope, removals subqueryScopeRemovals) (*querybuilder.Builder, subqueryScopeRemovals, error) {
	if len(scopes) == 0 {
		return builder, removals, nil
	}

	if len(builder.State().Columns) == 0 {
		builder.Select("*")
	}

	subQuery := r.fresh()
	subQuery.query = builder
	subQuery.conditions.model = relatedModel
	subQuery.conditions.existenceAlias = selfAlias
	subQuery.conditions.scopes = append([]mountedScope(nil), scopes...)
	subQuery.conditions.removedScopes = append([]string(nil), removals.names...)
	subQuery.conditions.withTrashed = removals.withTrashed
	subQuery.conditions.withoutTrashed = removals.withoutTrashed
	subQuery.conditions.onlyTrashed = removals.onlyTrashed
	subQuery.conditions.scopesApplied = true
	subQuery.conditions.softDeleteScopeApplied = true

	for _, mounted := range scopes {
		if subQuery.scopeRemoved(mounted.name) {
			continue
		}

		originalWhereCount := len(subQuery.query.State().Wheres)

		token := new(byte)
		subQuery.scopeLineage = token
		subQuery.owned = false
		raw := mounted.scope(subQuery)
		subQuery.owned = true

		baseWhereCount := originalWhereCount
		if returned, ok := ormBuilderOf(raw); ok && returned != nil && returned.query != nil {
			if returned == subQuery || returned.scopeLineage == token {
				returned.scopeLineage = nil
			} else {
				baseWhereCount = 0
			}
			subQuery.scopeLineage = nil
			if !returned.owned {
				returned = returned.cloneOwned()
			}
			subQuery = returned
		} else {
			subQuery.scopeLineage = nil
		}

		subQuery = subQuery.flushWheres()
		if subQuery.conditions.err != nil {
			return nil, subqueryScopeRemovals{}, subQuery.conditions.err
		}
		if err := subQuery.query.Error(); err != nil {
			return nil, subqueryScopeRemovals{}, err
		}
		if err := subQuery.resolveDeferredWheres(subQuery.query, deferredWhereScope{
			parent:         relatedModel,
			trashedTable:   table,
			existenceAlias: selfAlias,
		}); err != nil {
			return nil, subqueryScopeRemovals{}, err
		}

		if len(subQuery.query.State().Wheres) > baseWhereCount {
			subQuery.addNewWheresWithinGroup(baseWhereCount)
		}
	}

	updatedRemovals := subqueryScopeRemovals{
		names:          append([]string(nil), subQuery.conditions.removedScopes...),
		withTrashed:    subQuery.conditions.withTrashed,
		withoutTrashed: subQuery.conditions.withoutTrashed,
		onlyTrashed:    subQuery.conditions.onlyTrashed,
	}

	return subQuery.query, updatedRemovals, nil
}

// subqueryBuilder starts a framework builder for a correlated subquery over table.
//
// The name is bare, like every table name the ORM holds, and goes in through tableRef so the
// grammar renders it with the dialect quoting and the connection prefix exactly once.
func (r *OrmBuilder) subqueryBuilder(table string) *querybuilder.Builder {
	builder := querybuilder.NewBuilder(r.queryGrammar)
	builder.SetDriver(r.dbConfig.Driver)
	builder.FromRaw(r.tableRef(table), nil)

	return builder
}

// setSubquerySelect replaces a subquery's select list with a raw expression. The builder's Select
// would quote the expression, so a raw one is used instead.
func setSubquerySelect(builder *querybuilder.Builder, expression string) {
	builder.Select(querybuilder.Expression{Value: expression})
}

// applyRelationScope runs a relation callback and carries its joins, where conditions, group-by
// clauses, having clauses, and modified select expressions onto the subquery builder, in order
// after the correlation wheres. Laravel runs the callback through callScope, which regroups the
// subquery's wheres around the clauses the callback added, so an or-chain the callback leaves
// becomes its own nested group instead of leaking past the correlation; the same regroup is
// applied here. Ordering/limit clauses the callback sets (OrderBy, Limit, Offset) are deliberately
// not carried: Laravel emits them inside the subquery, but SQL Server rejects ORDER BY in a
// subquery, and relation_sql_test.go pins the difference.
//
// table and model are the related side the subquery reads (table is the self-join alias when the
// level aliased itself): the clauses the callback deferred - its withoutTrashed/onlyTrashed
// predicates, the existence clauses and where-closure groups it wrote - are finished against the
// related model (finishSubqueryScope) before the clauses are carried over. selfAlias is the alias
// the level gave the related table ("" when it did not alias): the callback's builder is that
// aliased query, so the existence clauses it wrote correlate to the alias (finishSubqueryScope).
func (r *OrmBuilder) applyRelationScope(builder *querybuilder.Builder, callback contractsorm.RelationCallback, table string, model any, selfAlias string, seedSelect string) (*OrmBuilder, error) {
	if callback == nil {
		return nil, nil
	}

	originalWhereCount := len(builder.State().Wheres)

	scoped := r.fresh()
	if seedSelect != "" {
		setSubquerySelect(scoped.query, seedSelect)
	} else {
		scoped.query.Select("*")
	}
	scoped.conditions.model = model
	scoped.conditions.existenceAlias = selfAlias
	if returned, ok := ormBuilderOf(callback(scoped)); ok && returned != nil {
		scoped = returned
	}

	scoped = scoped.flushWheres()
	if scoped.conditions.err != nil {
		return nil, scoped.conditions.err
	}
	if err := scoped.query.Error(); err != nil {
		return nil, err
	}
	if scoped.conditions.existenceAlias == "" {
		scoped.conditions.existenceAlias = selfAlias
	}
	if err := finishSubqueryScope(scoped, table, model); err != nil {
		return nil, err
	}

	appendRelationScopeClauses(builder, scoped.query)

	if len(builder.State().Wheres) > originalWhereCount {
		addNewWheresWithinGroupIn(builder, originalWhereCount)
	}

	return scoped, nil
}

// applyOneOfManyRelationScope applies a relation's default scope to an existence subquery. A plain
// scope contributes its where clauses, as before. A one-of-many relation instead joins the
// aggregate subquery Laravel's ofMany builds — with the relation's of-many closure constraints
// inside it — so the existence check is evaluated against the one-of-many rows, the way
// HasOne::getRelationExistenceQuery merges the join before the exists runs.
// relationScopeQuery resolves a relation's default scope without applying it: the returned query
// holds the where clauses the caller appends after its own callback, and the join string (with its
// bindings) is the one-of-many JOIN Laravel's ofMany installs, which the caller applies at join
// position. The split mirrors Laravel: HasOne::getRelationExistenceQuery merges the of-many join
// into the existence query, while mergeConstraintsFrom appends the relation's own wheres after the
// caller's closure has run.
//
// table and model name the related side, as for applyRelationScope: an onlyTrashed the relation's
// default query called writes the related model's "is not null" among its wheres at its call
// position (Laravel's macro writes it on the relation query, and mergeConstraintsFrom carries it
// with the relation's other wheres). Every condition the relation query carries stays on the
// existence query, before or after OfMany; only the closures OfMany was given constrain the
// aggregate subquery (oracle, illuminate/database v12.55.1, real sqlite, /Users/dog/.claude/jobs/013c27a0/tmp/ofm/closure_probe.php s7
// WHEREHAS).
func (r *OrmBuilder) relationScopeQuery(desc *relationDescriptor, table string, model any, selfAlias string, forbiddenAliases ...string) (*OrmBuilder, string, []any, error) {
	if desc.OnQuery == nil {
		return nil, "", nil, nil
	}

	scoped := r.fresh()
	scoped.conditions.model = model
	scoped.conditions.existenceAlias = selfAlias
	if returned, ok := desc.OnQuery(scoped).(*OrmBuilder); ok && returned != nil {
		scoped = returned
	}

	if scoped.conditions.err != nil {
		return nil, "", nil, scoped.conditions.err
	}
	if err := scoped.query.Error(); err != nil {
		return nil, "", nil, err
	}
	if scoped.conditions.existenceAlias == "" {
		scoped.conditions.existenceAlias = selfAlias
	}

	if scoped.conditions.oneOfMany != nil {
		forbidden := make([]string, 0, len(forbiddenAliases)+1)
		if table != "" {
			forbidden = append(forbidden, table)
		}
		forbidden = append(forbidden, forbiddenAliases...)
		join, args, err := r.oneOfManyJoin(scoped, desc, scoped.conditions.oneOfMany, nil, false, forbidden...)
		if err != nil {
			// A failing ofMany closure must fail the statement: falling through would run the plain
			// existence check over every related row.
			return nil, "", nil, err
		}
		if join != "" {
			// The relation query's own conditions stay on the existence query; the closures OfMany
			// was given constrain the aggregate subquery the join builder rendered.
			scoped = scoped.flushWheres()
			if scoped.conditions.err != nil {
				return nil, "", nil, scoped.conditions.err
			}
			if err := scoped.query.Error(); err != nil {
				return nil, "", nil, err
			}
			if err := finishSubqueryScope(scoped, table, model); err != nil {
				return nil, "", nil, err
			}

			return scoped, join, args, nil
		}
	}

	scoped = scoped.flushWheres()
	if scoped.conditions.err != nil {
		return nil, "", nil, scoped.conditions.err
	}
	if err := scoped.query.Error(); err != nil {
		return nil, "", nil, err
	}
	if err := finishSubqueryScope(scoped, table, model); err != nil {
		return nil, "", nil, err
	}

	return scoped, "", nil, nil
}

// finishSubqueryScope renders what a relation scope or caller closure deferred on its own builder,
// against the related side the subquery reads: each onlyTrashed predicate, existence clause and
// where-closure group's entries, in place at its call position (resolveDeferredWheres, with the
// related model as their parent and table as the onlyTrashed qualifier). Laravel wrote all of them
// onto the subquery builder at call time - a whereHas inside a whereHas
// callback correlates its own exists to the related table - so they lead the related model's
// deferred scopes, which follow in the subquery. Oracle (illuminate/database v12.55.1, real sqlite,
// /Users/dog/.claude/jobs/013c27a0/tmp/r15b-probes/oracle_sub.php S1-S5): whereHas('mids', fn => whereHas('leaves')) compiles `exists
// (select * from "rel_deep_mids" where "rel_deep_owners"."id" = "rel_deep_mids"."owner_id" and
// exists (select * from "rel_deep_leaves" where "rel_deep_mids"."id" = "rel_deep_leaves"."mid_id" and
// "rel_deep_leaves"."deleted_at" is null) and "rel_deep_mids"."deleted_at" is null and "active" =
// ?)`, and a where closure's onlyTrashed there writes `("id" = ? and "rel_deep_mids"."deleted_at" is
// not null)` while the subquery keeps its own "is null" - the closure's builder is the one whose
// scope the macro removed.
//
// The scoped builder is a fresh query with no model of its own, so the related side is named
// explicitly: table is the qualifier the subquery reads the related model under (the self-join alias
// when the level aliased itself, as Laravel's getQualifiedDeletedAtColumn does after
// getRelationExistenceQueryForSelfRelation renamed the model's table), model the related model, and
// each onlyTrashed call writes its own predicate (oracle, illuminate/database v12.55.1, real sqlite,
// /Users/dog/.claude/jobs/013c27a0/tmp/r15b-probes/oracle.php X1, X4, X5, X6, O6, O8:
// whereHas('posts', fn => where('id', 1)->onlyTrashed()->where('id', 2)) compiles `exists (select *
// from "sd_posts" where "sd_users"."id" = "sd_posts"."sd_user_id" and "id" = ? and
// "sd_posts"."deleted_at" is not null and "id" = ?)`).
func finishSubqueryScope(scoped *OrmBuilder, table string, model any) error {
	return scoped.resolveDeferredWheres(scoped.query, deferredWhereScope{
		parent:         model,
		trashedTable:   table,
		existenceAlias: scoped.conditions.existenceAlias,
	})
}

// appendRelationScopeClauses moves a relation callback's distinct flag, joins, wheres, group-by,
// having, and any modified select columns (plus their bindings) onto the existence subquery builder.
// Ordering and limit/offset clauses are intentionally left out so subqueries remain portable across
// dialects including SQL Server.
func appendRelationScopeClauses(dst, src *querybuilder.Builder) {
	from, to := src.State(), dst.State()

	if from.Distinct {
		to.Distinct = true
		to.DistinctColumns = append([]any(nil), from.DistinctColumns...)
	}
	defaultWildcard := len(from.Columns) == 1 && from.Columns[0] == "*" && len(from.Bindings["select"]) == 0
	if len(from.Columns) > 0 && (!defaultWildcard || len(to.Columns) > 0) {
		to.Columns = append([]any(nil), from.Columns...)
		to.Bindings["select"] = []any{}
		if len(from.Bindings["select"]) > 0 {
			_ = dst.AddBinding(from.Bindings["select"], "select")
		}
	}
	if len(from.Joins) > 0 {
		to.Joins = append(to.Joins, from.Joins...)
		if len(from.Bindings["join"]) > 0 {
			_ = dst.AddBinding(from.Bindings["join"], "join")
		}
	}
	appendWhereClauses(dst, src)
	if len(from.Groups) > 0 {
		to.Groups = append(to.Groups, from.Groups...)
		if len(from.Bindings["groupBy"]) > 0 {
			_ = dst.AddBinding(from.Bindings["groupBy"], "groupBy")
		}
	}
	if len(from.Havings) > 0 {
		to.Havings = append(to.Havings, from.Havings...)
		if len(from.Bindings["having"]) > 0 {
			_ = dst.AddBinding(from.Bindings["having"], "having")
		}
	}
}

// appendWhereClauses moves a child query's where clauses onto the subquery builder, bindings
// included, so they keep their place after the clauses already on it.
func appendWhereClauses(dst, src *querybuilder.Builder) {
	if len(src.State().Wheres) == 0 {
		return
	}

	dst.State().Wheres = append(dst.State().Wheres, src.State().Wheres...)
	_ = dst.AddBinding(src.State().Bindings["where"], "where")
}

func (r *OrmBuilder) parentModel() any {
	if r.conditions.model != nil {
		return r.conditions.model
	}
	if r.conditions.dest != nil {
		if m, err := modelToStruct(r.conditions.dest); err == nil && m != nil {
			return m
		}
	}
	// The statement's model is not consulted: it is only ever set from conditions.model, which the
	// branches above already read.
	return nil
}

func (r *OrmBuilder) parentTable(parent any) string {
	if t, err := tableNameFor(parent); err == nil {
		return t
	}
	return ""
}

// aggregateFromTable returns the FROM table name used when withAggregate installs `from.*` on a
// query with no explicit columns, mirroring Laravel's `$this->query->from.'.*'`.
func (r *OrmBuilder) aggregateFromTable(parent any) string {
	if r.query != nil {
		if from, ok := r.query.State().From.(string); ok && from != "" {
			return from
		}
	}

	return r.parentTable(parent)
}

// parseRelationArgs unpacks variadic args of unknown order/length into (callback, op, count).
//
// Acceptable shapes (any combination):
//   - (callback)
//   - (callback, op)
//   - (callback, op, count)
//   - (op)
//   - (op, count)
//
// Defaults: op = ">=", count = 1.
func parseRelationArgs(args []any) (contractsorm.RelationCallback, string, int, error) {
	op := ">="
	count := 1
	var cb contractsorm.RelationCallback

	for _, arg := range args {
		switch v := arg.(type) {
		case nil:
			continue
		case contractsorm.RelationCallback:
			cb = v
		case func(contractsorm.Query) contractsorm.Query:
			cb = contractsorm.RelationCallback(v)
		case string:
			op = v
		case int:
			count = v
		case int64:
			count = int(v)
		default:
			return nil, op, count, errors.OrmRelationInvalidArgument.Args(v)
		}
	}
	return cb, op, count, nil
}

// parseMorphRelationArgs is a variant that also accepts MorphRelationCallback.
func parseMorphRelationArgs(args []any) (contractsorm.RelationCallback, contractsorm.MorphRelationCallback, string, int, error) {
	op := ">="
	count := 1
	var cb contractsorm.RelationCallback
	var mcb contractsorm.MorphRelationCallback

	for _, arg := range args {
		switch v := arg.(type) {
		case nil:
			continue
		case contractsorm.MorphRelationCallback:
			mcb = v
		case func(contractsorm.Query, string) contractsorm.Query:
			mcb = contractsorm.MorphRelationCallback(v)
		case contractsorm.RelationCallback:
			cb = v
		case func(contractsorm.Query) contractsorm.Query:
			cb = contractsorm.RelationCallback(v)
		case string:
			op = v
		case int:
			count = v
		case int64:
			count = int(v)
		default:
			return nil, nil, op, count, errors.OrmRelationInvalidArgument.Args(v)
		}
	}
	return cb, mcb, op, count, nil
}

// shouldUseExists is the standard optimisation: comparisons of the form ">= 1" or "< 1" can be
// emitted as cheaper EXISTS / NOT EXISTS instead of a full COUNT(*) sub-select.
func shouldUseExists(op string, count int) bool {
	return (op == ">=" || op == "<") && count == 1
}

func validAggregateFn(fn string) bool {
	switch fn {
	case "count", "max", "min", "sum", "avg", "exists":
		return true
	}
	return false
}

// parseAggregateRelationName splits a withAggregate relation string on the "as" rename Laravel
// parses: "foo as foo_bar" yields ("foo", "foo_bar"); anything else keeps the whole string as the
// relation and reports no alias. Mirrors withAggregate's explode(' ') and Str::lower check.
func parseAggregateRelationName(relation string) (name, alias string) {
	segments := strings.Split(relation, " ")
	if len(segments) == 3 && strings.EqualFold(segments[1], "as") {
		return segments[0], segments[2]
	}

	return relation, ""
}

// aggregateColumnValue returns the string value of an aggregate column and whether the column was
// acceptable: a string is returned as written, an expression (database/query's Raw / Expression)
// contributes its raw SQL - the value Grammar::getValue reads. Mirrors the string|Expression union
// of withAggregate's $column.
func aggregateColumnValue(column any) (string, bool) {
	if value, ok := column.(string); ok {
		return value, true
	}
	if core.IsExpression(column) {
		return core.ExpressionValue(column), true
	}

	return "", false
}

// selfJoinAliasCount names the aliased copies of a table that self-referencing subqueries read.
// Laravel's Relation::$selfJoinCount is a process-wide static; the same numbering is reproduced
// here, so the Nth self-join compiled in a process aliases laravel_reserved_(N-1) - the first is
// laravel_reserved_0. Tests that assert the alias normalise the index, as Laravel's own corpus
// tests do.
var selfJoinAliasCount atomic.Int64

// nextSelfJoinAlias hands out the next alias. The post-increment matches
// Relation::getRelationCountHash(): the first alias a process hands out is laravel_reserved_0.
func nextSelfJoinAlias() string {
	return fmt.Sprintf("laravel_reserved_%d", selfJoinAliasCount.Add(1)-1)
}

// aggregateAlias derives the select alias for an aggregate without an explicit rename, byte for
// byte the way withAggregate computes it:
//
//	Str::snake(preg_replace('/[^[:alnum:][:space:]_]/u', '', sprintf('%s %s %s',
//	    $name, $function, strtolower($grammar->getValue($column)))))
//
// so min(price - discount) over "foo" aliases as "foo_min_price_discount" and no punctuation from
// an expression column can leak into the column name.
func aggregateAlias(name, fn, column string) string {
	stripped := make([]rune, 0, len(name)+len(fn)+len(column)+2)
	for _, char := range fmt.Sprintf("%s %s %s", name, fn, phpLower(column)) {
		if unicode.IsLetter(char) || unicode.IsDigit(char) || unicode.IsSpace(char) || char == '_' {
			stripped = append(stripped, char)
		}
	}

	return laravelSnake(string(stripped))
}

// phpLower lowercases the way PHP's strtolower does: ASCII letters only, every other rune left
// alone.
func phpLower(value string) string {
	return strings.Map(func(char rune) rune {
		if char >= 'A' && char <= 'Z' {
			return char + ('a' - 'A')
		}

		return char
	}, value)
}

// laravelSnake mirrors Str::snake's transformation for an alias input: the first letter of every
// whitespace-separated word is uppercased, the whitespace is removed, a delimiter is inserted
// before every interior capital, and the result is lowercased - the sequence that turns
// "foo min price  discount" into "foo_min_price_discount" and
// "foo sum timestampdiffsecond created_at updated_at" into
// "foo_sum_timestampdiffsecond_created_at_updated_at". Str::snake's ctype_lower fast path is not
// needed here: an alias input always contains the sprintf's spaces.
func laravelSnake(value string) string {
	upper := []rune(value)
	atWordStart := true
	for index, char := range upper {
		if atWordStart && unicode.IsLetter(char) {
			upper[index] = unicode.ToUpper(char)
			atWordStart = false

			continue
		}

		atWordStart = isPHPSpace(char)
	}

	joined := make([]rune, 0, len(upper))
	for _, char := range upper {
		if !isPHPSpace(char) {
			joined = append(joined, char)
		}
	}

	var builder strings.Builder
	builder.Grow(len(joined))
	for index, char := range joined {
		if index > 0 && char >= 'A' && char <= 'Z' {
			builder.WriteRune('_')
		}
		builder.WriteRune(char)
	}

	return strings.ToLower(builder.String())
}

// isPHPSpace reports whether a rune is one of the characters PHP's ucwords treats as a word
// separator and \s matches: space, tab, newline, carriage return, form feed, vertical tab.
func isPHPSpace(char rune) bool {
	switch char {
	case ' ', '\t', '\n', '\r', '\f', '\v':
		return true
	}

	return false
}

// Sanity: ensure *Query satisfies contractsorm.QueryWithRelations at compile time.
var _ contractsorm.QueryWithRelations = (*OrmBuilder)(nil)
