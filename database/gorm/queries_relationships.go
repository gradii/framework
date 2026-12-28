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
	"unicode"

	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedriver "github.com/gradii/framework/database/driver"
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
func (r *OrmBuilder) Has(relation string, args ...any) contractsorm.EngineQuery {
	return r.queueRelationExistence(relation, args, "and", false)
}

// OrHas adds a relationship count / exists condition to the query with an "or" conjunction.
func (r *OrmBuilder) OrHas(relation string, args ...any) contractsorm.EngineQuery {
	return r.queueRelationExistence(relation, args, "or", false)
}

// DoesntHave adds a relationship absence condition to the query.
// Equivalent to Has(rel, "<", 1).
func (r *OrmBuilder) DoesntHave(relation string, args ...any) contractsorm.EngineQuery {
	return r.queueRelationExistence(relation, args, "and", true)
}

// OrDoesntHave adds a relationship absence condition with an "or" conjunction.
func (r *OrmBuilder) OrDoesntHave(relation string, args ...any) contractsorm.EngineQuery {
	return r.queueRelationExistence(relation, args, "or", true)
}

// WhereHas adds a relationship count / exists condition to the query with where clauses.
// Functionally identical to Has - the rename merely makes call sites that always pass a callback
// read more naturally.
func (r *OrmBuilder) WhereHas(relation string, args ...any) contractsorm.EngineQuery {
	return r.queueRelationExistence(relation, args, "and", false)
}

// OrWhereHas adds a relationship count / exists condition with where clauses and an "or"
// conjunction.
func (r *OrmBuilder) OrWhereHas(relation string, args ...any) contractsorm.EngineQuery {
	return r.queueRelationExistence(relation, args, "or", false)
}

// WhereDoesntHave adds a relationship absence condition to the query with where clauses.
func (r *OrmBuilder) WhereDoesntHave(relation string, args ...any) contractsorm.EngineQuery {
	return r.queueRelationExistence(relation, args, "and", true)
}

// OrWhereDoesntHave adds a relationship absence condition with where clauses and an "or"
// conjunction.
func (r *OrmBuilder) OrWhereDoesntHave(relation string, args ...any) contractsorm.EngineQuery {
	return r.queueRelationExistence(relation, args, "or", true)
}

// HasMorph adds a polymorphic relationship count / exists condition to the query.
// types is a slice of model instances; the morph value used in the polymorphic type column is
// derived from each model's GORM-resolved table name. Pass []any{"*"} to resolve the values from
// the parent table instead — Laravel's hasMorph(['*']), whose types come from the distinct
// morph-type column read at compile time; Has / WhereHas / DoesntHave on a MorphTo take that path
// automatically, mirroring how Eloquent's has() delegates to hasMorph($relation, ['*']).
func (r *OrmBuilder) HasMorph(relation string, types []any, args ...any) contractsorm.EngineQuery {
	return r.queueMorphExistence(relation, types, args, "and", false)
}

// OrHasMorph adds a polymorphic relationship count / exists condition with an "or" conjunction.
func (r *OrmBuilder) OrHasMorph(relation string, types []any, args ...any) contractsorm.EngineQuery {
	return r.queueMorphExistence(relation, types, args, "or", false)
}

// DoesntHaveMorph adds a polymorphic relationship absence condition.
func (r *OrmBuilder) DoesntHaveMorph(relation string, types []any, args ...any) contractsorm.EngineQuery {
	return r.queueMorphExistence(relation, types, args, "and", true)
}

// OrDoesntHaveMorph adds a polymorphic relationship absence condition with an "or" conjunction.
func (r *OrmBuilder) OrDoesntHaveMorph(relation string, types []any, args ...any) contractsorm.EngineQuery {
	return r.queueMorphExistence(relation, types, args, "or", true)
}

// WhereHasMorph adds a polymorphic existence condition with where clauses; callbacks may be
// MorphRelationCallback for per-type scoping.
func (r *OrmBuilder) WhereHasMorph(relation string, types []any, args ...any) contractsorm.EngineQuery {
	return r.queueMorphExistence(relation, types, args, "and", false)
}

// OrWhereHasMorph adds a polymorphic existence condition with where clauses and an "or"
// conjunction.
func (r *OrmBuilder) OrWhereHasMorph(relation string, types []any, args ...any) contractsorm.EngineQuery {
	return r.queueMorphExistence(relation, types, args, "or", false)
}

// WhereDoesntHaveMorph adds a polymorphic absence condition with where clauses.
func (r *OrmBuilder) WhereDoesntHaveMorph(relation string, types []any, args ...any) contractsorm.EngineQuery {
	return r.queueMorphExistence(relation, types, args, "and", true)
}

// OrWhereDoesntHaveMorph adds a polymorphic absence condition with where clauses and an "or"
// conjunction.
func (r *OrmBuilder) OrWhereDoesntHaveMorph(relation string, types []any, args ...any) contractsorm.EngineQuery {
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
func (r *OrmBuilder) WhereAttachedTo(related any, relation ...string) contractsorm.EngineQuery {
	return r.whereAttachedTo(related, relation, false)
}

// OrWhereAttachedTo is WhereAttachedTo with an "or" conjunction. Mirrors orWhereAttachedTo,
// which forwards to whereAttachedTo under Laravel's "or" boolean.
func (r *OrmBuilder) OrWhereAttachedTo(related any, relation ...string) contractsorm.EngineQuery {
	return r.whereAttachedTo(related, relation, true)
}

// WhereAttachedToCollection is WhereAttachedTo for a collection of models, mirroring
// whereAttachedTo called with a collection: every model's key joins the list the existence
// subquery matches against the related table's key.
func (r *OrmBuilder) WhereAttachedToCollection(related any, relation ...string) contractsorm.EngineQuery {
	return r.whereAttachedTo(related, relation, false)
}

func (r *OrmBuilder) whereAttachedTo(related any, relation []string, or bool) contractsorm.EngineQuery {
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
	var (
		desc *relationDescriptor
		err  error
	)
	if name == "" {
		typeName := reflect.Indirect(reflect.ValueOf(models[0])).Type().Name()
		name = str.Of(typeName).Studly().Plural().String()
		desc, err = relations.ResolveRelation(parent, name)
		if err != nil && errors.Is(err, errors.OrmRelationNotFound) {
			if camelName := str.Of(typeName).Camel().Plural().String(); camelName != name {
				if fallbackDesc, fallbackErr := relations.ResolveRelation(parent, camelName); fallbackErr == nil {
					name = camelName
					desc = fallbackDesc
					err = nil
				}
			}
		}
	} else {
		desc, err = relations.ResolveRelation(parent, name)
	}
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
	callback := func(query contractsorm.EngineQuery) contractsorm.EngineQuery {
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
func (r *OrmBuilder) WithAggregate(relation string, column any, fn string, args ...any) contractsorm.EngineQuery {
	if r.err() != nil {
		return r
	}
	if relation == "" {
		return r
	}

	return r.withAggregate(relation, "", column, fn, args)
}

func (r *OrmBuilder) withAggregate(relation, explicitAlias string, column any, fn string, args []any) contractsorm.EngineQuery {
	if r.err() != nil {
		return r
	}
	if !validAggregateFn(fn) {
		return r.withError(errors.OrmRelationInvalidAggregate.Args(fn))
	}
	columnValue, ok := aggregateColumnValue(column)
	if !ok {
		return r.withError(errors.OrmRelationInvalidArgument.Args(column))
	}
	if fn == "" && (columnValue == "" || columnValue == "*") {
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
	counter := r.selfJoinCounter
	localCount := r.selfJoinCount
	if counter == nil {
		counter = &localCount
	}
	effWithCounter := *eff
	effWithCounter.selfJoinCounter = counter
	inner, err := (&effWithCounter).compileAggregateSubquery(desc, column, fn, cb)
	if err != nil {
		return r.withError(err)
	}
	if r.selfJoinCounter == nil {
		r.selfJoinCount = localCount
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
		subSQL         string
		subBindings    []any
	)
	if fn == "exists" {
		existsSQL, existsBindings = inner.ToSelectSQL()
		if err := inner.Error(); err != nil {
			return r.withError(err)
		}
	} else {
		if fn == "" {
			inner.Limit(1)
		}
		var subErr error
		subSQL, subBindings, subErr = eff.query.CreateSub(inner)
		if subErr != nil {
			return r.withError(subErr)
		}
		if err := eff.err(); err != nil {
			return r.withError(err)
		}
	}

	if len(r.query.State().Columns) == 0 {
		if table := r.aggregateSelectTable(parent); table != "" {
			r.query.Select(table + ".*")
		}
	}

	if fn == "exists" {
		r.query.SelectRaw(existsSelectExpression(eff.dbConfig.Driver, existsSQL, eff.ident(alias)), existsBindings)
	} else {
		r.query.SelectRaw("("+subSQL+") as "+eff.query.Grammar().Wrap(alias), subBindings)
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
func (r *OrmBuilder) WithCount(relations ...any) contractsorm.EngineQuery {
	if r.err() != nil {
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
		if current.err() != nil {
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
func (r *OrmBuilder) WithMax(relation string, column any, args ...any) contractsorm.EngineQuery {
	return r.WithAggregate(relation, column, "max", args...)
}

// WithMin adds sub-select queries to include the min of the relation's column.
func (r *OrmBuilder) WithMin(relation string, column any, args ...any) contractsorm.EngineQuery {
	return r.WithAggregate(relation, column, "min", args...)
}

// WithSum adds sub-select queries to include the sum of the relation's column.
func (r *OrmBuilder) WithSum(relation string, column any, args ...any) contractsorm.EngineQuery {
	return r.WithAggregate(relation, column, "sum", args...)
}

// WithAvg adds sub-select queries to include the average of the relation's column.
func (r *OrmBuilder) WithAvg(relation string, column any, args ...any) contractsorm.EngineQuery {
	return r.WithAggregate(relation, column, "avg", args...)
}

// WithExists adds sub-select queries to include the existence of related models -
// withExists($relation), which is withAggregate($relation, '*', 'exists'). The column is
// existsSelectExpression's: Laravel's `exists(select * ...) as alias` (0/1 on MySQL and SQLite, a
// native boolean on PostgreSQL), folded into a CASE 0/1 on SQL Server. Laravel casts the alias to
// bool, so a `bool` dest field is the one that reads it on every driver; an integer field cannot
// take PostgreSQL's boolean.
func (r *OrmBuilder) WithExists(relations ...string) contractsorm.EngineQuery {
	if r.err() != nil {
		return r
	}

	seen := make(map[aggregateRelationKey]struct{}, len(relations))
	current := r
	for _, rel := range relations {
		if current.err() != nil {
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
func (r *OrmBuilder) With(args ...any) contractsorm.EngineQuery {
	entries, err := relations.ParseEagerLoad(args)
	if err != nil {
		return r.withError(err)
	}
	for _, e := range entries {
		r.eagerLoad = relations.MergeEagerLoadEntry(r.eagerLoad, e)
	}
	return r
}

func (r *OrmBuilder) Without(relations ...string) contractsorm.EngineQuery {
	if len(relations) == 0 || len(r.eagerLoad) == 0 {
		return r
	}
	drop := make(map[string]struct{}, len(relations))
	for _, n := range relations {
		drop[n] = struct{}{}
	}
	filtered := make([]eagerLoadEntry, 0, len(r.eagerLoad))
	for _, e := range r.eagerLoad {
		if _, omit := drop[e.Relation]; omit {
			continue
		}
		filtered = append(filtered, e)
	}
	r.eagerLoad = filtered
	return r
}

func (r *OrmBuilder) WithOnly(args ...any) contractsorm.EngineQuery {
	r.eagerLoad = nil
	return r.With(args...)
}

// ---------------------------------------------------------------------------
// Internal: queueing
// ---------------------------------------------------------------------------

func (r *OrmBuilder) queueRelationExistence(relation string, args []any, conjunction string, doesntHave bool) contractsorm.EngineQuery {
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
	r.deferWhere(existenceBoolean(conjunction), &deferredWhere{relation: relationExistence{
		relation: relation,
		operator: op,
		count:    count,
		callback: cb,
	}})

	return r
}

func (r *OrmBuilder) queueMorphExistence(relation string, types []any, args []any, conjunction string, doesntHave bool) contractsorm.EngineQuery {
	// A lone "*" is Laravel's auto-discovery marker: hasMorph compares `$types === ['*']` and
	// reads the morph values from the parent table itself. The marker is consumed here; the values
	// are resolved when the clause compiles.
	morphAuto := false
	if len(types) == 1 {
		if marker, ok := types[0].(string); ok && marker == "*" {
			morphAuto = true
			types = nil
		}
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
	r.deferWhere(existenceBoolean(conjunction), &deferredWhere{relation: relationExistence{
		relation:      relation,
		operator:      op,
		count:         count,
		callback:      cb,
		morphTypes:    types,
		morphCallback: mcb,
		morphAuto:     morphAuto,
		morphExplicit: true,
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
	r = r.withSelfJoinCounter()
	subR := r.subqueryContext(desc.RelatedModel)
	throughR := subR
	if desc.ThroughModel != nil {
		throughR = subR.subqueryContext(desc.ThroughModel)
	}
	builder := subR.subqueryBuilder(desc.RelatedTable)

	// A relation reading the parent's own table aliases the inner copy of the table, so the
	// correlation does not bind the subquery's table to itself.
	selfAlias := ""
	relatedQualifier := desc.RelatedTable
	if existenceLevelAliases(desc.Kind) && (desc.ParentTable != "" || parentFrom != "") && desc.RelatedTable != "" && desc.RelatedTable == parentFrom && subR.dbConfig.Connection == r.dbConfig.Connection && subR.dbConfig.Prefix == r.dbConfig.Prefix {
		selfAlias = subR.nextSelfJoinAlias()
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

	throughQualifier := desc.ThroughTable

	switch desc.Kind {
	case relKindHasOne, relKindHasMany, relKindMorphOne, relKindMorphMany:
		for _, ref := range desc.References {
			builder.WhereRaw(r.ident(parentQualifier, ref.PrimaryColumn)+" = "+subR.ident(relatedQualifier, ref.ForeignColumn), nil, core.BooleanAnd)
		}
		if desc.Kind == relKindMorphOne || desc.Kind == relKindMorphMany {
			builder.WhereRaw(subR.ident(relatedQualifier, desc.MorphTypeColumn)+" = ?", []any{desc.MorphValue}, core.BooleanAnd)
		}
	case relKindBelongsTo:
		for _, ref := range desc.References {
			if selfAlias != "" {
				builder.WhereRaw(subR.ident(relatedQualifier, ref.PrimaryColumn)+" = "+r.ident(parentQualifier, ref.ForeignColumn), nil, core.BooleanAnd)
			} else {
				builder.WhereRaw(r.ident(parentQualifier, ref.ForeignColumn)+" = "+subR.ident(relatedQualifier, ref.PrimaryColumn), nil, core.BooleanAnd)
			}
		}
	case relKindMany2Many, relKindMorphToMany:
		builder.JoinRaw(subR.tableRef(desc.PivotTable)+" on "+
			subR.ident(relatedQualifier, desc.PivotRelatedRef.PrimaryColumn)+" = "+
			subR.ident(desc.PivotTable, desc.PivotRelatedRef.ForeignColumn), nil, "inner")
		builder.WhereRaw(r.ident(parentQualifier, desc.PivotParentRef.PrimaryColumn)+" = "+
			subR.ident(desc.PivotTable, desc.PivotParentRef.ForeignColumn), nil, core.BooleanAnd)
		if desc.Kind == relKindMorphToMany {
			builder.WhereRaw(subR.ident(desc.PivotTable, desc.MorphTypeColumn)+" = ?", []any{desc.MorphValue}, core.BooleanAnd)
		}
	case relKindHasOneThrough, relKindHasManyThrough:
		joinTarget := throughR.tableRef(desc.ThroughTable)
		if selfAlias == "" && (desc.ParentTable != "" || parentFrom != "") && desc.ThroughTable != "" && desc.ThroughTable == parentFrom && throughR.dbConfig.Connection == r.dbConfig.Connection && throughR.dbConfig.Prefix == r.dbConfig.Prefix {
			throughAlias := throughR.nextSelfJoinAlias()
			throughQualifier = throughAlias
			joinTarget = throughR.tableRef(desc.ThroughTable + " as " + throughAlias)
		}
		builder.JoinRaw(joinTarget+" on "+
			throughR.ident(throughQualifier, desc.SecondLocalKey)+" = "+
			subR.ident(relatedQualifier, desc.SecondKey), nil, "inner")
		builder.WhereRaw(r.ident(parentQualifier, desc.LocalKey)+" = "+
			throughR.ident(throughQualifier, desc.FirstKey), nil, core.BooleanAnd)
	default:
		return nil, "", errors.OrmRelationUnsupported.Args(desc.Name, desc.ParentTable, fmt.Sprintf("kind=%d", desc.Kind))
	}

	relationScoped, joinSQL, joinArgs, err := subR.relationScopeQuery(desc, relatedQualifier, desc.RelatedModel, selfAlias, parentQualifier, throughQualifier)
	if err != nil {
		return nil, "", err
	}
	if joinSQL != "" {
		builder.JoinRaw(joinSQL, joinArgs, "inner")
	}

	var callbackScoped *OrmBuilder
	if desc.Nested == nil {
		callbackScoped, err = subR.applyRelationScope(builder, callback, relatedQualifier, desc.RelatedModel, selfAlias, seedSelect)
		if err != nil {
			return nil, "", err
		}
	} else {
		nested, _, err := subR.compileExistenceSubqueryIn(desc.Nested, callback, fromString, relatedQualifier, leafOperator, leafCount)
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

	mountedScopes, removals := mergeSubqueryScopes(relationScoped, callbackScoped)

	if !mountsScopeName(mountedScopes, contractsorm.SoftDeletingScope) {
		subR.applySubquerySoftDelete(builder, relatedQualifier, desc.RelatedModel, removals)
	}
	builder, removals, err = subR.applySubqueryMountedScopes(builder, relatedQualifier, desc.RelatedModel, selfAlias, mountedScopes, removals)
	if err != nil {
		return nil, "", err
	}

	if !mountsScopeName(mountedScopes, contractsorm.SoftDeletableHasManyThrough) {
		throughR.applySubqueryThroughSoftDelete(builder, throughQualifier, desc.ThroughModel, removals)
	}

	if desc.OnPivotQuery != nil {
		scoped := subR.fresh()
		if returned, ok := applyOnPivotQueryToQuery(subR.queryGrammar, scoped, desc).(*OrmBuilder); ok && returned != nil {
			scoped = returned
		}
		if err := scoped.err(); err != nil {
			return nil, "", err
		}
		appendWhereClauses(builder, scoped.query)
	}

	return builder, selfAlias, nil
}

// existenceLevelAliases reports whether a relation kind takes Laravel's self-join alias when its
// related table matches the enclosing parent query's from string: the HasOneOrMany family,
// BelongsTo, the many-to-many family, and the through family's self-relation branch
// (HasOneOrManyThrough::getRelationExistenceQueryForSelfRelation) all alias the related table.
func existenceLevelAliases(kind relationKind) bool {
	switch kind {
	case relKindHasOne, relKindHasMany, relKindBelongsTo, relKindMorphOne, relKindMorphMany,
		relKindMany2Many, relKindMorphToMany, relKindHasOneThrough, relKindHasManyThrough:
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
	r = r.withSelfJoinCounter()
	subR := r.subqueryContext(desc.RelatedModel)
	builder := subR.subqueryBuilder(desc.RelatedTable)
	selfAlias := ""
	relatedQualifier := desc.RelatedTable
	if (desc.ParentTable != "" || parentFrom != "") && desc.RelatedTable != "" && desc.RelatedTable == parentFrom && subR.dbConfig.Connection == r.dbConfig.Connection && subR.dbConfig.Prefix == r.dbConfig.Prefix {
		selfAlias = subR.nextSelfJoinAlias()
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
		builder.WhereRaw(r.ident(parentQualifier, ref.PrimaryColumn)+" = "+subR.ident(relatedQualifier, ref.ForeignColumn), nil, core.BooleanAnd)
	}
	builder.WhereRaw(subR.ident(relatedQualifier, desc.MorphTypeColumn)+" = ?", []any{morphValue}, core.BooleanAnd)
	relationScoped, joinSQL, joinArgs, err := subR.relationScopeQuery(desc, relatedQualifier, desc.RelatedModel, selfAlias, parentQualifier)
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
	callbackScoped, err := subR.applyRelationScope(builder, callback, relatedQualifier, desc.RelatedModel, selfAlias, seedSelect)
	if err != nil {
		return nil, err
	}
	if relationScoped != nil {
		appendWhereClauses(builder, relationScoped.query)
	}
	mountedScopes, removals := mergeSubqueryScopes(relationScoped, callbackScoped)
	if !mountsScopeName(mountedScopes, contractsorm.SoftDeletingScope) {
		subR.applySubquerySoftDelete(builder, relatedQualifier, desc.RelatedModel, removals)
	}
	builder, _, err = subR.applySubqueryMountedScopes(builder, relatedQualifier, desc.RelatedModel, selfAlias, mountedScopes, removals)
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
	r = r.withSelfJoinCounter()
	parentFrom, parentQualifier := desc.ParentTable, desc.ParentTable
	if alias := r.existenceAlias; alias != "" {
		parentFrom, parentQualifier = desc.ParentTable+" as "+alias, alias
	} else if declared := r.declaredTable(); declared != "" {
		parentFrom = declared
		if q := declaredTableQualifier(declared); q != "" {
			parentQualifier = q
		}
	}

	subR := r.subqueryContext(desc.RelatedModel)
	var selectExpr string
	inner, _, err := r.compileExistenceSubqueryWithSelect(desc, cb, parentFrom, parentQualifier, ">=", 1, func(selfAlias string) string {
		selectExpr = subR.aggregateSelectExpression(desc, column, fn, selfAlias)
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

	if fn == "exists" || fn == "" {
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
	declaredTable  string
	existenceAlias string
}

// deferredWhereScope is the scope a query's own where list renders against: its model (or the
// destination's), and the self-join alias of the existence level its builder scopes.
func (r *OrmBuilder) deferredWhereScope() deferredWhereScope {
	scope := deferredWhereScope{parent: r.parentModel(), existenceAlias: r.existenceAlias}
	if r.existenceAlias != "" {
		scope.trashedTable = r.existenceAlias
	} else if declared := r.declaredTable(); declared != "" {
		scope.declaredTable = declared
		if q := declaredTableQualifier(declared); q != "" {
			scope.trashedTable = q
		}
	}

	return scope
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

	r = r.withSelfJoinCounter()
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
	if scope.parent == nil {
		next := scope
		next.parent = p.model
		return next
	}
	if sameTable(p.model, scope.parent) {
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

	if item.morphAuto || item.morphExplicit || len(item.morphTypes) > 0 {
		return r.applyMorphRelation(builder, parent, item, boolean, scope)
	}

	if strings.Contains(item.relation, ".") {
		return r.renderHasNested(builder, parent, item, boolean, scope)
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
	} else if scope.declaredTable != "" {
		parentFrom = scope.declaredTable
		if q := declaredTableQualifier(scope.declaredTable); q != "" {
			parentQualifier = q
		}
	}

	inner, _, err := r.compileExistenceSubqueryIn(desc, item.callback, parentFrom, parentQualifier, item.operator, item.count)
	if err != nil {
		return err
	}
	if inner == nil {
		return nil
	}

	return applyExistenceClause(builder, inner, item.operator, item.count, boolean)
}

// renderHasNested mirrors Laravel's QueriesRelationships::hasNested (QueriesRelationships.php:88-118):
// every dotted path ("foo.bar", "morph.baz", "morph.baz.bam", "foo.morph", "foo.morph.baz", ...)
// expands recursively into outer whereHas levels (or a negated outer has when doesntHave is `< 1`)
// with the caller's callback, operator and count bound at the final segment.
//
// Each recursive closure indexes an immutable slice of the remaining segments rather than mutating a
// shared slice across calls, so a MorphTo level that invokes its callback once per morph type
// re-runs the full remaining chain cleanly for every count (avoiding PHP's $count === 1 reset guard).
func (r *OrmBuilder) renderHasNested(builder *querybuilder.Builder, parent any, item relationExistence, boolean string, scope deferredWhereScope) error {
	segments := strings.Split(item.relation, ".")
	if slices.Contains(segments, "") {
		_, err := relations.ResolveRelation(parent, "")
		return err
	}

	doesntHave := item.operator == "<" && item.count == 1
	outerOp := ">="
	if doesntHave {
		outerOp = "<"
	}
	leafOp, leafCount := item.operator, item.count
	if doesntHave {
		leafOp, leafCount = ">=", 1
	}
	leafCb := item.callback

	var buildClosure func(rem []string) contractsorm.RelationCallback
	buildClosure = func(rem []string) contractsorm.RelationCallback {
		if len(rem) > 1 {
			head := rem[0]
			next := buildClosure(rem[1:])
			return func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.WhereHas(head, next)
			}
		}
		leaf := rem[0]
		return func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			args := make([]any, 0, 3)
			if leafCb != nil {
				args = append(args, leafCb)
			}
			args = append(args, leafOp, leafCount)
			return q.Has(leaf, args...)
		}
	}

	return r.renderRelationExistence(builder, relationExistence{
		relation: segments[0],
		operator: outerOp,
		count:    1,
		callback: buildClosure(segments[1:]),
	}, boolean, scope)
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
	} else if scope.declaredTable != "" {
		parentFrom = scope.declaredTable
		if q := declaredTableQualifier(scope.declaredTable); q != "" {
			parentQualifier = q
		}
	}

	if item.morphAuto {
		return r.applyAutoMorphRelation(builder, parent, desc, item, boolean, parentFrom, parentQualifier, scope.declaredTable)
	}

	switch desc.Kind {
	case relKindMorphOne, relKindMorphMany, relKindMorphTo:
	default:
		return errors.OrmRelationUnsupported.Args(item.relation, fmt.Sprintf("%T", parent), "morph (must be polymorphic relation)")
	}

	if len(item.morphTypes) == 0 {
		applySimpleWhere(builder, querybuilder.Expression{Value: "0"}, []any{item.operator, item.count}, boolean)

		return nil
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
func (r *OrmBuilder) applyAutoMorphRelation(builder *querybuilder.Builder, parent any, desc *relationDescriptor, item relationExistence, boolean string, parentFrom, parentQualifier, declaredTable string) error {
	if desc.Kind != relKindMorphTo {
		return errors.OrmRelationUnsupported.Args(item.relation, fmt.Sprintf("%T", parent), `auto morph discovery ("*") requires a MorphTo relation`)
	}

	aliases, err := r.distinctMorphTypes(parent, desc, declaredTable)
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
func (r *OrmBuilder) distinctMorphTypes(parent any, desc *relationDescriptor, declaredTable string) ([]string, error) {
	values := []any{}
	baseQuery := r.fresh()
	if err := r.err(); err != nil {
		baseQuery.withError(err)
	}
	if equalModelValue(parent, r.parentModel()) {
		baseQuery.explicitConnection = r.explicitConnection
	}
	var base contractsorm.EngineQuery = baseQuery
	if parent != nil {
		base = baseQuery.Model(parent).(*OrmBuilder).bindConnection()
	}
	if declaredTable != "" {
		base = base.Table(declaredTable)
	}
	read := base.RemoveScope(contractsorm.SoftDeletingScope).WithTrashed().Distinct(desc.MorphTypeColumn)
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
		callback = func(query contractsorm.EngineQuery) contractsorm.EngineQuery {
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
	r = r.withSelfJoinCounter()
	ownerKey := desc.MorphOwnerKey
	if ownerKey == "" {
		ownerKey = primaryKeyColumnOrDefault(relatedModel, "id")
	}

	subR := r.subqueryContext(relatedModel)
	builder := subR.subqueryBuilder(relatedTable)
	selfAlias := ""
	relatedQualifier := relatedTable
	if (desc.ParentTable != "" || parentFrom != "") && relatedTable != "" && relatedTable == parentFrom && subR.dbConfig.Connection == r.dbConfig.Connection && subR.dbConfig.Prefix == r.dbConfig.Prefix {
		selfAlias = subR.nextSelfJoinAlias()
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
		builder.WhereRaw(subR.ident(relatedQualifier, ownerKey)+" = "+r.ident(parentQualifier, desc.MorphIDColumn), nil, core.BooleanAnd)
	} else {
		builder.WhereRaw(r.ident(parentQualifier, desc.MorphIDColumn)+" = "+subR.ident(relatedQualifier, ownerKey), nil, core.BooleanAnd)
	}

	relationScoped, joinSQL, joinArgs, err := subR.relationScopeQuery(desc, relatedQualifier, relatedModel, selfAlias, parentQualifier)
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
	callbackScoped, err := subR.applyRelationScope(builder, callback, relatedQualifier, relatedModel, selfAlias, seedSelect)
	if err != nil {
		return nil, err
	}
	if relationScoped != nil {
		appendWhereClauses(builder, relationScoped.query)
	}
	mountedScopes, removals := mergeSubqueryScopes(relationScoped, callbackScoped)
	if !mountsScopeName(mountedScopes, contractsorm.SoftDeletingScope) {
		subR.applySubquerySoftDelete(builder, relatedQualifier, relatedModel, removals)
	}
	builder, _, err = subR.applySubqueryMountedScopes(builder, relatedQualifier, relatedModel, selfAlias, mountedScopes, removals)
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
	names []string
}

func (s subqueryScopeRemovals) removes(name string) bool {
	return slices.Contains(s.names, name)
}

func scopeRemovalsOf(scoped *OrmBuilder) subqueryScopeRemovals {
	if scoped == nil {
		return subqueryScopeRemovals{}
	}

	return subqueryScopeRemovals{
		names: append([]string(nil), scoped.removedScopes...),
	}
}

func (s subqueryScopeRemovals) merge(other subqueryScopeRemovals) subqueryScopeRemovals {
	s.names = append(s.names, other.names...)

	return s
}

func (r *OrmBuilder) applySubquerySoftDelete(builder *querybuilder.Builder, table string, model any, removals subqueryScopeRemovals) {
	if !usesFrameworkSoftDeleteModel(model) {
		return
	}

	column, ok := softDeleteColumn(model)
	if !ok {
		return
	}

	if removals.removes(contractsorm.SoftDeletingScope) {
		return
	}

	subWrap := r.fresh()
	subWrap.query = builder
	subWrap.callScope(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		q.(*OrmBuilder).query.WhereNull(table+"."+column, core.BooleanAnd, false)
		return q
	})
}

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

	subWrap := r.fresh()
	subWrap.query = builder
	subWrap.callScope(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		q.(*OrmBuilder).query.WhereNull(table+"."+column, core.BooleanAnd, false)
		return q
	})
}

func mergeSubqueryScopes(relationScoped, callbackScoped *OrmBuilder) ([]mountedScope, subqueryScopeRemovals) {
	var baseScopes []mountedScope
	if relationScoped != nil {
		baseScopes = relationScoped.scopes
	}

	return mergeMountedScopes(baseScopes, scopeRemovalsOf(relationScoped), callbackScoped)
}

func mergeMountedScopes(baseScopes []mountedScope, baseRemovals subqueryScopeRemovals, overlay *OrmBuilder) ([]mountedScope, subqueryScopeRemovals) {
	removals := subqueryScopeRemovals{
		names: append([]string(nil), baseRemovals.names...),
	}
	scopes := append([]mountedScope(nil), baseScopes...)
	if overlay != nil {
		cbRemovals := scopeRemovalsOf(overlay)
		removals = removals.merge(cbRemovals)
		for _, name := range cbRemovals.names {
			scopes = removeMountedScope(scopes, name)
		}
		for _, mounted := range overlay.scopes {
			if mounted.remounted {
				scopes = removeMountedScope(scopes, mounted.name)
			}
			scopes = setMountedScope(scopes, mounted.name, mounted.scope, mounted.remounted)
			removals.names = dropScopeName(removals.names, mounted.name)
		}
	}

	return scopes, removals
}

func (r *OrmBuilder) applySubqueryMountedScopes(builder *querybuilder.Builder, table string, relatedModel any, selfAlias string, scopes []mountedScope, removals subqueryScopeRemovals) (*querybuilder.Builder, subqueryScopeRemovals, error) {
	if len(scopes) == 0 {
		return builder, removals, nil
	}

	if len(builder.State().Columns) == 0 {
		builder.Select("*")
	}

	subQuery := r.fresh()
	subQuery.query = builder
	subQuery.model = relatedModel
	subQuery.existenceAlias = selfAlias
	subQuery.scopes = append([]mountedScope(nil), scopes...)
	subQuery.removedScopes = append([]string(nil), removals.names...)
	subQuery.scopesApplied = true

	for _, mounted := range scopes {
		if subQuery.scopeRemoved(mounted.name) {
			continue
		}

		var scopeErr error
		subQuery = subQuery.callScope(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			raw := mounted.scope(q)
			returned, ok := ormBuilderOf(raw)
			if !ok || returned == nil || returned.query == nil {
				if err := builderErrOf(raw); err != nil {
					q.(*OrmBuilder).withError(err)
				}
				returned = q.(*OrmBuilder)
			} else if returned != q.(*OrmBuilder) {
				returned = returned.cloneInternal()
			}
			if err := returned.err(); err != nil {
				scopeErr = err
				return returned
			}
			if err := returned.resolveDeferredWheres(returned.query, deferredWhereScope{
				parent:         relatedModel,
				trashedTable:   table,
				existenceAlias: selfAlias,
			}); err != nil {
				scopeErr = err
			}
			return returned
		})
		if scopeErr != nil {
			return nil, subqueryScopeRemovals{}, scopeErr
		}
		if err := subQuery.err(); err != nil {
			return nil, subqueryScopeRemovals{}, err
		}
	}

	updatedRemovals := subqueryScopeRemovals{
		names: append([]string(nil), subQuery.removedScopes...),
	}

	return subQuery.query, updatedRemovals, nil
}

// subqueryContext returns an OrmBuilder carrying relatedModel's declared connection grammar and
// table prefix when relatedModel targets a different connection in r.config, falling back to a
// config-derived grammar clone when no live driver pool is open (for example during in-Transaction
// or compile-only unit tests).
func (r *OrmBuilder) subqueryContext(relatedModel any) *OrmBuilder {
	if r == nil || relatedModel == nil {
		return r
	}
	conn := declaredConnectionName(relatedModel)
	if conn == "" || conn == r.dbConfig.Connection || r.config == nil {
		return r
	}
	if !r.InTransaction() {
		if rel, ok := r.relatedQuery(relatedModel).(*OrmBuilder); ok && rel != nil && rel.err() == nil && rel.dbConfig.Connection == conn {
			rel.selfJoinCounter = r.selfJoinCounter
			return rel
		}
	}
	if r.queries != nil {
		if cached, ok := r.queries[conn]; ok && cached != nil && cached.queryGrammar != nil {
			shallow := *r
			shallow.dbConfig = cached.dbConfig
			shallow.components = cached.components
			shallow.queryGrammar = cached.queryGrammar

			return &shallow
		}
	}
	prefix := r.config.GetString("database.connections." + conn + ".prefix")
	driverName := r.config.GetString("database.connections." + conn + ".driver")
	if driverName == "" {
		driverName = r.dbConfig.Driver
	}
	if prefix == r.dbConfig.Prefix && driverName == r.dbConfig.Driver {
		return r
	}
	var dialect contractsdriver.Dialect
	if driverName == r.dbConfig.Driver {
		dialect = r.components.Dialect
	}
	components, err := databasedriver.ResolveQueryComponents(dialect, contractsdriver.GrammarOptions{
		Driver: driverName,
		Prefix: prefix,
	})
	if err != nil || components.Grammar == nil {
		grammar, _ := querybuilder.NewGrammar(driverName, prefix)
		if grammar == nil {
			return r
		}
		components = databasedriver.QueryComponents{
			Grammar:   grammar,
			Processor: querybuilder.NewProcessor(driverName),
			Options: contractsdriver.GrammarOptions{
				Driver: driverName,
				Prefix: prefix,
			},
		}
	}
	shallow := *r
	shallow.dbConfig.Connection = conn
	shallow.dbConfig.Driver = driverName
	shallow.dbConfig.Prefix = prefix
	shallow.components = components
	shallow.queryGrammar = components.Grammar

	return &shallow
}

// subqueryBuilder starts a framework builder for a correlated subquery over table.
//
// The name is bare, like every table name the ORM holds, and goes in through tableRef so the
// grammar renders it with the dialect quoting and the connection prefix exactly once.
func (r *OrmBuilder) subqueryBuilder(table string) *querybuilder.Builder {
	builder := querybuilder.NewBuilder(r.queryGrammar)
	builder.SetDriver(r.dbConfig.Driver)
	builder.From(table, "")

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

	scoped := r.fresh()
	if seedSelect != "" {
		setSubquerySelect(scoped.query, seedSelect)
	} else {
		scoped.query.Select("*")
	}
	scoped.model = model
	scoped.existenceAlias = selfAlias
	ret := callback(scoped)
	if returned, ok := ormBuilderOf(ret); ok && returned != nil {
		scoped = returned
	} else if err := builderErrOf(ret); err != nil {
		scoped.withError(err)
	}

	if err := scoped.err(); err != nil {
		return nil, err
	}
	if scoped.existenceAlias == "" {
		scoped.existenceAlias = selfAlias
	}
	if err := finishSubqueryScope(scoped, table, model); err != nil {
		return nil, err
	}

	subWrap := r.fresh()
	subWrap.query = builder
	subWrap.callScope(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		appendRelationScopeClauses(q.(*OrmBuilder).query, scoped.query)
		return q
	})

	return scoped, nil
}

func (r *OrmBuilder) relationScopeQuery(desc *relationDescriptor, table string, model any, selfAlias string, forbiddenAliases ...string) (*OrmBuilder, string, []any, error) {
	if desc.OnQuery == nil {
		return nil, "", nil, nil
	}

	scoped := r.fresh()
	scoped.model = model
	scoped.existenceAlias = selfAlias
	ret := desc.OnQuery(scoped)
	if returned, ok := ormBuilderOf(ret); ok && returned != nil {
		scoped = returned
	} else if err := builderErrOf(ret); err != nil {
		scoped.withError(err)
	}

	if err := scoped.err(); err != nil {
		return nil, "", nil, err
	}
	if scoped.existenceAlias == "" {
		scoped.existenceAlias = selfAlias
	}

	if cfg := scoped.oneOfMany(); cfg != nil {
		forbidden := make([]string, 0, len(forbiddenAliases)+1)
		if table != "" {
			forbidden = append(forbidden, table)
		}
		forbidden = append(forbidden, forbiddenAliases...)
		join, args, err := r.oneOfManyJoin(scoped, desc, cfg, nil, false, forbidden...)
		if err != nil {
			return nil, "", nil, err
		}
		if join != "" {
			if err := scoped.err(); err != nil {
				return nil, "", nil, err
			}
			if err := finishSubqueryScope(scoped, table, model); err != nil {
				return nil, "", nil, err
			}

			return scoped, join, args, nil
		}
	}

	if err := scoped.err(); err != nil {
		return nil, "", nil, err
	}
	if err := finishSubqueryScope(scoped, table, model); err != nil {
		return nil, "", nil, err
	}

	return scoped, "", nil, nil
}

func finishSubqueryScope(scoped *OrmBuilder, table string, model any) error {
	var declared string
	if scoped.existenceAlias == "" {
		declared = scoped.declaredTable()
	}
	return scoped.resolveDeferredWheres(scoped.query, deferredWhereScope{
		parent:         model,
		trashedTable:   table,
		declaredTable:  declared,
		existenceAlias: scoped.existenceAlias,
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
	if r.model != nil {
		return r.model
	}

	return r.targetModel
}

func (r *OrmBuilder) resolveModel(dest any) any {
	if r.model != nil {
		return r.model
	}
	if dest != nil {
		if m, err := modelToStruct(dest); err == nil && m != nil {
			return m
		}
	}

	return r.targetModel
}

func (r *OrmBuilder) parentTable(parent any) string {
	if t, err := tableNameFor(parent); err == nil {
		return t
	}
	return ""
}

// aggregateSelectTable returns the table or alias qualifier used when withAggregate installs
// `<qualifier>.*` on a query with no explicit columns.
func (r *OrmBuilder) aggregateSelectTable(parent any) string {
	if r.existenceAlias != "" {
		return r.existenceAlias
	}
	if declared := r.declaredTable(); declared != "" {
		if q := declaredTableQualifier(declared); q != "" {
			return q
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
		case func(contractsorm.EngineQuery) contractsorm.EngineQuery:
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
		case func(contractsorm.EngineQuery, string) contractsorm.EngineQuery:
			mcb = contractsorm.MorphRelationCallback(v)
		case contractsorm.RelationCallback:
			cb = v
		case func(contractsorm.EngineQuery) contractsorm.EngineQuery:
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
	case "", "count", "max", "min", "sum", "avg", "exists":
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

// withSelfJoinCounter binds a per-tree self-join alias counter on a shallow copy of r when one is
// not already active, so every top-level statement numbers its self-referencing subqueries
// deterministically starting from laravel_reserved_0 (continuing after any call-time WithAggregate
// subselects already compiled onto r) without a process-wide atomic counter.
func (r *OrmBuilder) withSelfJoinCounter() *OrmBuilder {
	if r == nil || r.selfJoinCounter != nil {
		return r
	}
	count := r.selfJoinCount
	cp := *r
	cp.selfJoinCounter = &count
	return &cp
}

// nextSelfJoinAlias hands out the next alias within the active compilation tree, starting from
// laravel_reserved_0 per top-level statement.
func (r *OrmBuilder) nextSelfJoinAlias() string {
	if r != nil && r.selfJoinCounter != nil {
		idx := *r.selfJoinCounter
		*r.selfJoinCounter = idx + 1
		return fmt.Sprintf("laravel_reserved_%d", idx)
	}
	if r != nil {
		idx := r.selfJoinCount
		r.selfJoinCount = idx + 1
		return fmt.Sprintf("laravel_reserved_%d", idx)
	}
	return "laravel_reserved_0"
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
