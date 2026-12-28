package orm

import (
	"context"
	"database/sql"
	"reflect"

	"github.com/gradii/framework/contracts/database/db"
	"github.com/gradii/framework/errors"
)

// RelationResolver is satisfied by Engine, EngineQuery, RelationQuery, and Query[T], and is
// returned by (*Orm).Resolver() and (*Tx).Resolver(), allowing the standalone generic relation
// constructors (RelatedOf, HasOneOf, HasManyOf, BelongsToOf, BelongsToManyOf, etc.) to work
// uniformly across Engine, session/transaction handles, queries, and mock resolvers.
type RelationResolver interface {
	Related(parent any, name string) RelationQuery
}

// Kind-specific generic type aliases so callers can name the exact relation kind in signatures
// while sharing the underlying strongly-typed relation builder implementations.
type (
	Many2ManyQuery[R any]     = BelongsToManyQuery[R]
	MorphOneQuery[R any]      = HasOneQuery[R]
	MorphManyQuery[R any]     = HasManyQuery[R]
	MorphToQuery[R any]       = BelongsToQuery[R]
	MorphToManyQuery[R any]   = BelongsToManyQuery[R]
	MorphedByManyQuery[R any] = BelongsToManyQuery[R]
)

// relationChain provides the shared fluent query builder and read methods for every typed relation
// builder, returning Self on every chaining call so relation-specific methods (Create with FK
// stamping, WherePivot, WithDefault, WithTrashedParents, GetResults) remain available in any order.
type relationChain[R any, Self any] struct {
	rel  RelationQuery
	wrap func(next EngineQuery) Self
}

func (c relationChain[R, Self]) safeRel() RelationQuery {
	if c.rel == nil {
		return newErrRelationQuery(errors.OrmInstanceNotInitialized, nil, "")
	}

	return c.rel
}

func (c relationChain[R, Self]) wrapNext(next EngineQuery) Self {
	if c.wrap == nil {
		var zero Self
		return zero
	}

	return c.wrap(next)
}

func (c relationChain[R, Self]) nonStructRelError(targetType reflect.Type, relation string) Self {
	var parent any
	if c.rel != nil {
		parent = c.rel.GetParent()
	}
	return c.wrapNext(newErrRelationQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()), parent, relation))
}

func (c relationChain[R, Self]) modelQuery() Query[R] {
	return Query[R]{query: c.safeRel()}
}

// Query converts this typed relation builder into a general Query[R].
func (c relationChain[R, Self]) Query() Query[R] {
	return c.modelQuery()
}

// Unwrap returns the underlying untyped RelationQuery.
func (c relationChain[R, Self]) Unwrap() RelationQuery {
	return c.safeRel()
}

// UnwrapBuilder allows database/gorm to accept typed relation queries directly as subqueries in
// WhereIn, WhereNotIn, SelectSub, Where, and WherePivotIn.
func (c relationChain[R, Self]) UnwrapBuilder() EngineQuery {
	return c.safeRel()
}

// Clone returns an independent copy of this typed relation builder, preserving its relation wrapper.
func (c relationChain[R, Self]) Clone() Self {
	raw := c.safeRel()
	if cloner, ok := raw.(QueryWithClone); ok {
		return c.wrapNext(cloner.Clone())
	}
	if unwrapper, ok := raw.(interface{ UnwrapBuilder() EngineQuery }); ok {
		if inner := unwrapper.UnwrapBuilder(); inner != nil {
			if cloner, ok := inner.(QueryWithClone); ok {
				return c.wrapNext(cloner.Clone())
			}
		}
	}

	return c.wrapNext(raw)
}

func (c relationChain[R, Self]) cloneRaw() RelationQuery {
	raw := c.safeRel()
	if ic, ok := raw.(interface{ InternalClone() EngineQuery }); ok {
		return rewrapRelationQuery(raw, ic.InternalClone())
	}
	if unwrapper, ok := raw.(interface{ UnwrapBuilder() EngineQuery }); ok {
		if inner := unwrapper.UnwrapBuilder(); inner != nil {
			if ic, ok := inner.(interface{ InternalClone() EngineQuery }); ok {
				return rewrapRelationQuery(raw, ic.InternalClone())
			}
			if cloner, ok := inner.(QueryWithClone); ok {
				return rewrapRelationQuery(raw, cloner.Clone())
			}
		}
	}
	if cloner, ok := raw.(QueryWithClone); ok {
		return rewrapRelationQuery(raw, cloner.Clone())
	}

	return raw
}

// WithContext returns a copy of this typed relation builder bound to ctx.
func (c relationChain[R, Self]) WithContext(ctx context.Context) Self {
	raw := c.safeRel()
	if qwc, ok := raw.(QueryWithContext); ok {
		return c.wrapNext(qwc.WithContext(ctx))
	}
	if unwrapper, ok := raw.(interface{ UnwrapBuilder() EngineQuery }); ok {
		if inner := unwrapper.UnwrapBuilder(); inner != nil {
			if qwc, ok := inner.(QueryWithContext); ok {
				return c.wrapNext(qwc.WithContext(ctx))
			}
		}
	}

	return c.wrapNext(raw)
}

// Observe returns an isolated copy of this typed relation builder with observer registered for
// related model R, leaving c untouched.
func (c relationChain[R, Self]) Observe(observer Observer) Self {
	if observer == nil {
		return c.wrapNext(c.safeRel())
	}
	next := c.cloneRaw()
	if qwo, ok := next.(QueryWithObserver); ok {
		qwo.Observe(new(R), observer)
		return c.wrapNext(next)
	}
	if unwrapper, ok := next.(interface{ UnwrapBuilder() EngineQuery }); ok {
		if inner, ok := unwrapper.UnwrapBuilder().(QueryWithObserver); ok {
			inner.Observe(new(R), observer)
			return c.wrapNext(next)
		}
	}

	return c.wrapNext(next)
}

// --- Connection, Context & Transaction State ----------------------------------------------------

func (c relationChain[R, Self]) Context() context.Context {
	return c.safeRel().Context()
}

func (c relationChain[R, Self]) DB() (*sql.DB, error) {
	return c.safeRel().DB()
}

func (c relationChain[R, Self]) Driver() string {
	return c.safeRel().Driver()
}

func (c relationChain[R, Self]) InTransaction() bool {
	return c.safeRel().InTransaction()
}

// --- Shared Relation Metadata & Mutations -------------------------------------------------------

func (c relationChain[R, Self]) Is(model *R) bool {
	if model == nil {
		return c.safeRel().Is(nil)
	}
	return c.safeRel().Is(model)
}

func (c relationChain[R, Self]) IsNot(model *R) bool {
	if model == nil {
		return c.safeRel().IsNot(nil)
	}
	return c.safeRel().IsNot(model)
}

func (c relationChain[R, Self]) RawUpdate(attrs map[string]any) (*db.Result, error) {
	return c.safeRel().RawUpdate(attrs)
}

func (c relationChain[R, Self]) Touch(column ...string) (*db.Result, error) {
	return c.safeRel().Touch(column...)
}

func (c relationChain[R, Self]) GetParent() any {
	return c.safeRel().GetParent()
}

func (c relationChain[R, Self]) GetRelated() *R {
	raw := c.safeRel().GetRelated()
	switch typed := raw.(type) {
	case *R:
		return typed
	case R:
		cp := typed
		return &cp
	default:
		return nil
	}
}

func (c relationChain[R, Self]) GetQualifiedParentKeyName() string {
	return c.safeRel().GetQualifiedParentKeyName()
}

func (c relationChain[R, Self]) CreatedAt() string {
	return c.safeRel().CreatedAt()
}

func (c relationChain[R, Self]) UpdatedAt() string {
	return c.safeRel().UpdatedAt()
}

// --- Shared Typed Reads, Pagination, Aggregates & Bulk Updates/Deletes --------------------------

func (c relationChain[R, Self]) First() (*R, error) {
	return c.modelQuery().First()
}

func (c relationChain[R, Self]) FirstOr(callback func() (*R, error)) (*R, error) {
	return c.modelQuery().FirstOr(callback)
}

func (c relationChain[R, Self]) FirstOrFail() (*R, error) {
	return c.modelQuery().FirstOrFail()
}

func (c relationChain[R, Self]) Sole() (*R, error) {
	return c.modelQuery().Sole()
}

func (c relationChain[R, Self]) Find(conds ...any) (*R, error) {
	return c.modelQuery().Find(conds...)
}

func (c relationChain[R, Self]) FindOr(id any, callback func() (*R, error)) (*R, error) {
	return c.modelQuery().FindOr(id, callback)
}

func (c relationChain[R, Self]) FindOrFail(conds ...any) (*R, error) {
	return c.modelQuery().FindOrFail(conds...)
}

func (c relationChain[R, Self]) Fresh(model *R, with ...string) (*R, error) {
	return c.modelQuery().Fresh(model, with...)
}

func (c relationChain[R, Self]) Refresh(model *R) error {
	return c.modelQuery().Refresh(model)
}

func (c relationChain[R, Self]) Get(columns ...any) ([]R, error) {
	return c.modelQuery().Get(columns...)
}

func (c relationChain[R, Self]) FindMany(ids []any, columns ...any) ([]R, error) {
	return c.modelQuery().FindMany(ids, columns...)
}

func (c relationChain[R, Self]) FindManyOr(ids []any, callback func() ([]R, error)) ([]R, error) {
	return c.modelQuery().FindManyOr(ids, callback)
}

func (c relationChain[R, Self]) FindManyOrFail(ids []any) ([]R, error) {
	return c.modelQuery().FindManyOrFail(ids)
}

func (c relationChain[R, Self]) Paginate(page, limit int) ([]R, int64, error) {
	return c.modelQuery().Paginate(page, limit)
}

func (c relationChain[R, Self]) SimplePaginate(page, limit int) ([]R, bool, error) {
	return c.modelQuery().SimplePaginate(page, limit)
}

func (c relationChain[R, Self]) CursorPaginate(perPage int, cursor string) ([]R, db.CursorPaginator, error) {
	return c.modelQuery().CursorPaginate(perPage, cursor)
}

func (c relationChain[R, Self]) Chunk(size uint64, callback func(items []R, page int) error) error {
	return c.modelQuery().Chunk(size, callback)
}

func (c relationChain[R, Self]) ChunkById(size uint64, callback func(items []R, page int) error, column ...string) error {
	return c.modelQuery().ChunkById(size, callback, column...)
}

func (c relationChain[R, Self]) ChunkByIdDesc(size uint64, callback func(items []R, page int) error, column ...string) error {
	return c.modelQuery().ChunkByIdDesc(size, callback, column...)
}

func (c relationChain[R, Self]) Each(callback func(item *R, index int) error) error {
	return c.modelQuery().Each(callback)
}

func (c relationChain[R, Self]) EachById(size uint64, callback func(item *R, index int) error, column ...string) error {
	return c.modelQuery().EachById(size, callback, column...)
}

func (c relationChain[R, Self]) Lazy(callback func(item *R, index int) error, chunkSize ...uint64) error {
	return c.modelQuery().Lazy(callback, chunkSize...)
}

func (c relationChain[R, Self]) LazyById(chunkSize uint64, callback func(item *R, index int) error, column ...string) error {
	return c.modelQuery().LazyById(chunkSize, callback, column...)
}

func (c relationChain[R, Self]) LazyByIdDesc(chunkSize uint64, callback func(item *R, index int) error, column ...string) error {
	return c.modelQuery().LazyByIdDesc(chunkSize, callback, column...)
}

func (c relationChain[R, Self]) Cursor() chan db.Row {
	return c.safeRel().Cursor()
}

func (c relationChain[R, Self]) Count() (int64, error) {
	return c.safeRel().Count()
}

func (c relationChain[R, Self]) GetCountForPagination(columns ...string) (int64, error) {
	return c.safeRel().GetCountForPagination(columns...)
}

func (c relationChain[R, Self]) Exists() (bool, error) {
	return c.safeRel().Exists()
}

func (c relationChain[R, Self]) Pluck(column string, dest any, key ...string) error {
	return c.safeRel().Pluck(column, dest, key...)
}

func (c relationChain[R, Self]) PluckValues[V any](column string) ([]V, error) {
	return c.modelQuery().PluckValues[V](column)
}

func (c relationChain[R, Self]) PluckMap[K comparable, V any](column, key string) (map[K]V, error) {
	return c.modelQuery().PluckMap[K, V](column, key)
}

func (c relationChain[R, Self]) Value(column string, dest any) error {
	return c.safeRel().Value(column, dest)
}

func (c relationChain[R, Self]) ValueOf[V any](column string) (V, bool, error) {
	return c.modelQuery().ValueOf[V](column)
}

func (c relationChain[R, Self]) ValueOrFail(column string, dest any) error {
	return c.safeRel().ValueOrFail(column, dest)
}

func (c relationChain[R, Self]) ValueOrFailOf[V any](column string) (V, error) {
	return c.modelQuery().ValueOrFailOf[V](column)
}

func (c relationChain[R, Self]) Sum(column string, dest any) error {
	return c.safeRel().Sum(column, dest)
}

func (c relationChain[R, Self]) Avg(column string, dest any) error {
	return c.safeRel().Avg(column, dest)
}

func (c relationChain[R, Self]) Min(column string, dest any) error {
	return c.safeRel().Min(column, dest)
}

func (c relationChain[R, Self]) Max(column string, dest any) error {
	return c.safeRel().Max(column, dest)
}

func (c relationChain[R, Self]) Scan(dest any) error {
	return c.safeRel().Scan(dest)
}

func (c relationChain[R, Self]) Update(column any, value ...any) (*db.Result, error) {
	return c.safeRel().Update(column, value...)
}

func (c relationChain[R, Self]) Delete(models ...*R) (*db.Result, error) {
	return c.modelQuery().Delete(models...)
}

func (c relationChain[R, Self]) Destroy(ids ...any) (int64, error) {
	return c.modelQuery().Destroy(ids...)
}

func (c relationChain[R, Self]) ForceDelete(models ...*R) (*db.Result, error) {
	return c.modelQuery().ForceDelete(models...)
}

func (c relationChain[R, Self]) Restore(models ...*R) (*db.Result, error) {
	return c.modelQuery().Restore(models...)
}

func (c relationChain[R, Self]) Increment(column string, args ...any) (*db.Result, error) {
	return c.safeRel().Increment(column, args...)
}

func (c relationChain[R, Self]) Decrement(column string, args ...any) (*db.Result, error) {
	return c.safeRel().Decrement(column, args...)
}

func (c relationChain[R, Self]) UsesTimestamps() bool {
	return c.safeRel().UsesTimestamps()
}

func (c relationChain[R, Self]) Related(parent any, name string) RelationQuery {
	return c.safeRel().Related(parent, name)
}

func (c relationChain[R, Self]) RelatedTo[Sub any](parent any, name string) ModelRelationQuery[Sub] {
	return RelatedOf[Sub](c.safeRel(), parent, name)
}

func (c relationChain[R, Self]) Load(model *R, relation string, args ...any) error {
	return c.safeRel().Load(model, relation, adaptRelationArgs(args)...)
}

func (c relationChain[R, Self]) LoadMany(models *[]R, relation string, args ...any) error {
	return c.safeRel().Load(models, relation, adaptRelationArgs(args)...)
}

func (c relationChain[R, Self]) LoadMissing(model *R, relation string, args ...any) error {
	return c.safeRel().LoadMissing(model, relation, adaptRelationArgs(args)...)
}

func (c relationChain[R, Self]) LoadMissingMany(models *[]R, relation string, args ...any) error {
	return c.safeRel().LoadMissing(models, relation, adaptRelationArgs(args)...)
}

func (c relationChain[R, Self]) LoadMorph(model *R, relation string, relations map[string]any) error {
	return c.safeRel().LoadMorph(model, relation, adaptRelationMap(relations))
}

func (c relationChain[R, Self]) LoadMorphMany(models *[]R, relation string, relations map[string]any) error {
	return c.safeRel().LoadMorph(models, relation, adaptRelationMap(relations))
}

func (c relationChain[R, Self]) LoadMorphCount(model *R, relation string, relations map[string]any) error {
	return c.safeRel().LoadMorphCount(model, relation, adaptRelationMap(relations))
}

func (c relationChain[R, Self]) LoadMorphCountMany(models *[]R, relation string, relations map[string]any) error {
	return c.safeRel().LoadMorphCount(models, relation, adaptRelationMap(relations))
}

func (c relationChain[R, Self]) ToSql() ToSql[R] {
	return ToSql[R]{toSql: c.safeRel().ToSql()}
}

func (c relationChain[R, Self]) ToRawSql() ToSql[R] {
	return ToSql[R]{toSql: c.safeRel().ToRawSql()}
}

// --- Shared Fluent Chainers Preserving Self -----------------------------------------------------

func (c relationChain[R, Self]) Distinct(columns ...string) Self {
	return c.wrap(c.safeRel().Distinct(columns...))
}

func (c relationChain[R, Self]) Select(columns ...string) Self {
	return c.wrap(c.safeRel().Select(columns...))
}

func (c relationChain[R, Self]) SelectRaw(query any, args ...any) Self {
	return c.wrap(c.safeRel().SelectRaw(query, args...))
}

func (c relationChain[R, Self]) SelectSub(query any, as string) Self {
	return c.wrapNext(c.safeRel().SelectSub(adaptModelWhereArg[R](query, false), as))
}

func (c relationChain[R, Self]) Omit(columns ...string) Self {
	return c.wrapNext(c.safeRel().Omit(columns...))
}

func (c relationChain[R, Self]) WithZero(columns ...string) Self {
	return c.wrapNext(c.safeRel().WithZero(columns...))
}

func (c relationChain[R, Self]) Raw(sql string, values ...any) Self {
	return c.wrapNext(c.safeRel().Raw(sql, values...))
}

func (c relationChain[R, Self]) Where(query any, args ...any) Self {
	return c.wrapNext(c.safeRel().Where(adaptModelWhereArg[R](query, false), adaptModelWhereArgs[R](args, false)...))
}

func (c relationChain[R, Self]) OrWhere(query any, args ...any) Self {
	return c.wrapNext(c.safeRel().OrWhere(adaptModelWhereArg[R](query, false), adaptModelWhereArgs[R](args, false)...))
}

func (c relationChain[R, Self]) WhereNot(query any, args ...any) Self {
	return c.wrapNext(c.safeRel().WhereNot(adaptModelWhereArg[R](query, false), adaptModelWhereArgs[R](args, false)...))
}

func (c relationChain[R, Self]) OrWhereNot(query any, args ...any) Self {
	return c.wrapNext(c.safeRel().OrWhereNot(adaptModelWhereArg[R](query, false), adaptModelWhereArgs[R](args, false)...))
}

func (c relationChain[R, Self]) WhereRaw(query string, args ...any) Self {
	return c.wrap(c.safeRel().WhereRaw(query, args...))
}

func (c relationChain[R, Self]) OrWhereRaw(query string, args ...any) Self {
	return c.wrap(c.safeRel().OrWhereRaw(query, args...))
}

func (c relationChain[R, Self]) WhereBetween(column string, x, y any) Self {
	return c.wrap(c.safeRel().WhereBetween(column, x, y))
}

func (c relationChain[R, Self]) OrWhereBetween(column string, x, y any) Self {
	return c.wrap(c.safeRel().OrWhereBetween(column, x, y))
}

func (c relationChain[R, Self]) WhereNotBetween(column string, x, y any) Self {
	return c.wrap(c.safeRel().WhereNotBetween(column, x, y))
}

func (c relationChain[R, Self]) OrWhereNotBetween(column string, x, y any) Self {
	return c.wrap(c.safeRel().OrWhereNotBetween(column, x, y))
}

func (c relationChain[R, Self]) WhereColumn(column1 string, column2 ...string) Self {
	return c.wrap(c.safeRel().WhereColumn(column1, column2...))
}

func (c relationChain[R, Self]) OrWhereColumn(column1 string, column2 ...string) Self {
	return c.wrap(c.safeRel().OrWhereColumn(column1, column2...))
}

func (c relationChain[R, Self]) WhereIn(column any, values any) Self {
	return c.wrapNext(c.safeRel().WhereIn(column, adaptModelWhereArg[R](values, false)))
}

func (c relationChain[R, Self]) OrWhereIn(column any, values any) Self {
	return c.wrapNext(c.safeRel().OrWhereIn(column, adaptModelWhereArg[R](values, false)))
}

func (c relationChain[R, Self]) WhereNotIn(column any, values any) Self {
	return c.wrapNext(c.safeRel().WhereNotIn(column, adaptModelWhereArg[R](values, false)))
}

func (c relationChain[R, Self]) OrWhereNotIn(column any, values any) Self {
	return c.wrapNext(c.safeRel().OrWhereNotIn(column, adaptModelWhereArg[R](values, false)))
}

func (c relationChain[R, Self]) WhereNull(column string) Self {
	return c.wrapNext(c.safeRel().WhereNull(column))
}

func (c relationChain[R, Self]) OrWhereNull(column string) Self {
	return c.wrapNext(c.safeRel().OrWhereNull(column))
}

func (c relationChain[R, Self]) WhereNotNull(column string) Self {
	return c.wrapNext(c.safeRel().WhereNotNull(column))
}

func (c relationChain[R, Self]) WhereAll(columns []string, args ...any) Self {
	return c.wrapNext(c.safeRel().WhereAll(columns, adaptModelWhereArgs[R](args, false)...))
}

func (c relationChain[R, Self]) WhereAny(columns []string, args ...any) Self {
	return c.wrapNext(c.safeRel().WhereAny(columns, adaptModelWhereArgs[R](args, false)...))
}

func (c relationChain[R, Self]) WhereNone(columns []string, args ...any) Self {
	return c.wrapNext(c.safeRel().WhereNone(columns, adaptModelWhereArgs[R](args, false)...))
}

func (c relationChain[R, Self]) WhereJsonContains(column string, value any) Self {
	return c.wrap(c.safeRel().WhereJsonContains(column, value))
}

func (c relationChain[R, Self]) OrWhereJsonContains(column string, value any) Self {
	return c.wrap(c.safeRel().OrWhereJsonContains(column, value))
}

func (c relationChain[R, Self]) WhereJsonContainsKey(column string) Self {
	return c.wrap(c.safeRel().WhereJsonContainsKey(column))
}

func (c relationChain[R, Self]) OrWhereJsonContainsKey(column string) Self {
	return c.wrap(c.safeRel().OrWhereJsonContainsKey(column))
}

func (c relationChain[R, Self]) WhereJsonDoesntContain(column string, value any) Self {
	return c.wrap(c.safeRel().WhereJsonDoesntContain(column, value))
}

func (c relationChain[R, Self]) OrWhereJsonDoesntContain(column string, value any) Self {
	return c.wrap(c.safeRel().OrWhereJsonDoesntContain(column, value))
}

func (c relationChain[R, Self]) WhereJsonDoesntContainKey(column string) Self {
	return c.wrap(c.safeRel().WhereJsonDoesntContainKey(column))
}

func (c relationChain[R, Self]) OrWhereJsonDoesntContainKey(column string) Self {
	return c.wrap(c.safeRel().OrWhereJsonDoesntContainKey(column))
}

func (c relationChain[R, Self]) WhereJsonLength(column string, args ...any) Self {
	return c.wrap(c.safeRel().WhereJsonLength(column, args...))
}

func (c relationChain[R, Self]) OrWhereJsonLength(column string, args ...any) Self {
	return c.wrap(c.safeRel().OrWhereJsonLength(column, args...))
}

func (c relationChain[R, Self]) WhereKey(id any) Self {
	return c.wrap(c.safeRel().WhereKey(id))
}

func (c relationChain[R, Self]) WhereKeyNot(id any) Self {
	return c.wrap(c.safeRel().WhereKeyNot(id))
}

func (c relationChain[R, Self]) Except(models any) Self {
	return c.wrap(c.safeRel().Except(models))
}

func (c relationChain[R, Self]) GroupBy(columns ...string) Self {
	return c.wrap(c.safeRel().GroupBy(columns...))
}

func (c relationChain[R, Self]) Having(query any, args ...any) Self {
	return c.wrap(c.safeRel().Having(adaptModelWhereArg[R](query, false), adaptModelWhereArgs[R](args, false)...))
}

func (c relationChain[R, Self]) Join(query string, args ...any) Self {
	return c.wrap(c.safeRel().Join(query, adaptModelWhereArgs[R](args, false)...))
}

func (c relationChain[R, Self]) OrderBy(column string, direction ...string) Self {
	return c.wrap(c.safeRel().OrderBy(column, direction...))
}

func (c relationChain[R, Self]) OrderByDesc(column string) Self {
	return c.wrap(c.safeRel().OrderByDesc(column))
}

func (c relationChain[R, Self]) OrderByRaw(raw string) Self {
	return c.wrap(c.safeRel().OrderByRaw(raw))
}

func (c relationChain[R, Self]) Latest(column ...string) Self {
	return c.wrap(c.safeRel().Latest(column...))
}

func (c relationChain[R, Self]) Oldest(column ...string) Self {
	return c.wrap(c.safeRel().Oldest(column...))
}

func (c relationChain[R, Self]) InRandomOrder() Self {
	return c.wrap(c.safeRel().InRandomOrder())
}

func (c relationChain[R, Self]) Limit(limit int) Self {
	return c.wrap(c.safeRel().Limit(limit))
}

func (c relationChain[R, Self]) Take(limit int) Self {
	return c.wrap(c.safeRel().Take(limit))
}

func (c relationChain[R, Self]) Offset(offset int) Self {
	return c.wrap(c.safeRel().Offset(offset))
}

func (c relationChain[R, Self]) OfMany(column, aggregate string, constraint ...func(Query[R]) Query[R]) Self {
	if len(constraint) == 0 {
		return c.wrap(c.safeRel().OfMany(column, aggregate))
	}
	adapted := make([]func(EngineQuery) EngineQuery, 0, len(constraint))
	for _, fn := range constraint {
		if fn == nil {
			adapted = append(adapted, nil)
			continue
		}
		fnCopy := fn
		adapted = append(adapted, func(sub EngineQuery) EngineQuery {
			return fnCopy(FromQuery[R](sub)).Unwrap()
		})
	}
	return c.wrap(c.safeRel().OfMany(column, aggregate, adapted...))
}

func (c relationChain[R, Self]) OfManyColumns(columns []OfManyColumn, constraint ...func(Query[R]) Query[R]) Self {
	if len(constraint) == 0 {
		return c.wrap(c.safeRel().OfManyColumns(columns))
	}
	adapted := make([]func(EngineQuery) EngineQuery, 0, len(constraint))
	for _, fn := range constraint {
		if fn == nil {
			adapted = append(adapted, nil)
			continue
		}
		fnCopy := fn
		adapted = append(adapted, func(sub EngineQuery) EngineQuery {
			return fnCopy(FromQuery[R](sub)).Unwrap()
		})
	}
	return c.wrap(c.safeRel().OfManyColumns(columns, adapted...))
}

func (c relationChain[R, Self]) LatestOfMany(column ...string) Self {
	return c.wrap(c.safeRel().LatestOfMany(column...))
}

func (c relationChain[R, Self]) OldestOfMany(column ...string) Self {
	return c.wrap(c.safeRel().OldestOfMany(column...))
}

func (c relationChain[R, Self]) LockForUpdate() Self {
	return c.wrap(c.safeRel().LockForUpdate())
}

func (c relationChain[R, Self]) SharedLock() Self {
	return c.wrap(c.safeRel().SharedLock())
}

func (c relationChain[R, Self]) UseWritePdo() Self {
	return c.wrap(c.safeRel().UseWritePdo())
}

func (c relationChain[R, Self]) WithAttributes(attributes any, args ...any) Self {
	return c.wrap(c.safeRel().WithAttributes(attributes, args...))
}

func (c relationChain[R, Self]) WithoutEvents() Self {
	return c.wrapNext(c.cloneRaw().WithoutEvents())
}

func (c relationChain[R, Self]) WithoutTouching() Self {
	return c.wrapNext(c.cloneRaw().WithoutTouching())
}

func (c relationChain[R, Self]) WithoutTouchingOn(models ...any) Self {
	return c.wrapNext(c.cloneRaw().WithoutTouchingOn(models...))
}

func (c relationChain[R, Self]) WithoutTimestamps() Self {
	return c.wrapNext(c.cloneRaw().WithoutTimestamps())
}

func (c relationChain[R, Self]) WithTrashed() Self {
	return c.wrap(c.safeRel().WithTrashed())
}

func (c relationChain[R, Self]) WithoutTrashed() Self {
	return c.wrap(c.safeRel().WithoutTrashed())
}

func (c relationChain[R, Self]) OnlyTrashed() Self {
	return c.wrap(c.safeRel().OnlyTrashed())
}

func (c relationChain[R, Self]) Scopes(funcs ...func(Query[R]) Query[R]) Self {
	rel := c.safeRel()
	adapted := make([]func(EngineQuery) EngineQuery, 0, len(funcs))
	for _, fn := range funcs {
		if fn == nil {
			continue
		}
		fnCopy := fn
		adapted = append(adapted, func(inner EngineQuery) EngineQuery {
			return fnCopy(Query[R]{query: rewrapRelationQuery(rel, inner)}).rawQuery()
		})
	}
	return c.wrapNext(rel.Scopes(adapted...))
}

func (c relationChain[R, Self]) ApplyScope(name string, scope func(Query[R]) Query[R]) Self {
	rel := c.safeRel()
	if scope == nil {
		return c.wrapNext(rel.ApplyScope(name, nil))
	}
	return c.wrapNext(rel.ApplyScope(name, func(inner EngineQuery) EngineQuery {
		return scope(Query[R]{query: rewrapRelationQuery(rel, inner)}).rawQuery()
	}))
}

func (c relationChain[R, Self]) RemoveScope(name string) Self {
	return c.wrapNext(c.safeRel().RemoveScope(name))
}

func (c relationChain[R, Self]) RemoveScopes(names ...string) Self {
	return c.wrapNext(c.safeRel().RemoveScopes(names...))
}

func (c relationChain[R, Self]) RemoveAllScopes() Self {
	return c.wrapNext(c.safeRel().RemoveAllScopes())
}

func (c relationChain[R, Self]) RemovedScopes() []string {
	return c.safeRel().RemovedScopes()
}

func (c relationChain[R, Self]) AfterQuery(callback func(items []*R) error) Self {
	if callback == nil {
		return c.wrapNext(c.safeRel())
	}

	return c.wrapNext(c.safeRel().AfterQuery(func(dest any) error {
		items, ok := adaptAfterQueryItems[R](dest)
		if !ok {
			return nil
		}
		return callback(items)
	}))
}

func (c relationChain[R, Self]) When(condition bool, callback func(Query[R]) Query[R], falseCallback ...func(Query[R]) Query[R]) Self {
	rel := c.safeRel()
	if condition && callback == nil {
		return c.wrapNext(rel)
	}
	if !condition && (len(falseCallback) == 0 || falseCallback[0] == nil) {
		return c.wrapNext(rel)
	}

	var trueCb func(EngineQuery) EngineQuery
	if callback != nil {
		trueCb = func(inner EngineQuery) EngineQuery {
			return callback(Query[R]{query: rewrapRelationQuery(rel, inner)}).rawQuery()
		}
	}
	if len(falseCallback) == 0 {
		return c.wrapNext(rel.When(condition, trueCb))
	}
	adaptedFalse := make([]func(EngineQuery) EngineQuery, 0, len(falseCallback))
	for _, fn := range falseCallback {
		if fn == nil {
			continue
		}
		fnCopy := fn
		adaptedFalse = append(adaptedFalse, func(inner EngineQuery) EngineQuery {
			return fnCopy(Query[R]{query: rewrapRelationQuery(rel, inner)}).rawQuery()
		})
	}
	if len(adaptedFalse) == 0 {
		if !condition {
			return c.wrapNext(rel)
		}
		return c.wrapNext(rel.When(condition, trueCb))
	}
	return c.wrapNext(rel.When(condition, trueCb, adaptedFalse...))
}

func (c relationChain[R, Self]) With(args ...any) Self {
	return c.wrap(c.safeRel().With(adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WithRel[Sub any](relation string, fn ...func(Query[Sub]) Query[Sub]) Self {
	if targetType := reflect.TypeFor[Sub](); targetType.Kind() != reflect.Struct {
		return c.nonStructRelError(targetType, relation)
	}
	if len(fn) == 0 || fn[0] == nil {
		return c.With(relation)
	}

	return c.With(relation, Rel[Sub](fn[0]))
}

func (c relationChain[R, Self]) WithOnly(args ...any) Self {
	return c.wrap(c.safeRel().WithOnly(adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) Without(relations ...string) Self {
	return c.wrap(c.safeRel().Without(relations...))
}

func (c relationChain[R, Self]) WithoutEagerLoads() Self {
	return c.wrap(c.safeRel().WithoutEagerLoads())
}

func (c relationChain[R, Self]) Has(relation string, args ...any) Self {
	return c.wrap(c.safeRel().Has(relation, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) OrHas(relation string, args ...any) Self {
	return c.wrap(c.safeRel().OrHas(relation, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) DoesntHave(relation string, args ...any) Self {
	return c.wrap(c.safeRel().DoesntHave(relation, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) OrDoesntHave(relation string, args ...any) Self {
	return c.wrap(c.safeRel().OrDoesntHave(relation, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WhereHas(relation string, args ...any) Self {
	return c.wrap(c.safeRel().WhereHas(relation, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WhereHasRel[Sub any](relation string, fn func(Query[Sub]) Query[Sub], operatorAndCount ...any) Self {
	if targetType := reflect.TypeFor[Sub](); targetType.Kind() != reflect.Struct {
		return c.nonStructRelError(targetType, relation)
	}
	args := make([]any, 0, 1+len(operatorAndCount))
	args = append(args, Rel[Sub](fn))
	args = append(args, operatorAndCount...)

	return c.WhereHas(relation, args...)
}

func (c relationChain[R, Self]) OrWhereHas(relation string, args ...any) Self {
	return c.wrap(c.safeRel().OrWhereHas(relation, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) OrWhereHasRel[Sub any](relation string, fn func(Query[Sub]) Query[Sub], operatorAndCount ...any) Self {
	if targetType := reflect.TypeFor[Sub](); targetType.Kind() != reflect.Struct {
		return c.nonStructRelError(targetType, relation)
	}
	args := make([]any, 0, 1+len(operatorAndCount))
	args = append(args, Rel[Sub](fn))
	args = append(args, operatorAndCount...)

	return c.OrWhereHas(relation, args...)
}

func (c relationChain[R, Self]) WhereDoesntHave(relation string, args ...any) Self {
	return c.wrap(c.safeRel().WhereDoesntHave(relation, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WhereDoesntHaveRel[Sub any](relation string, fn ...func(Query[Sub]) Query[Sub]) Self {
	if targetType := reflect.TypeFor[Sub](); targetType.Kind() != reflect.Struct {
		return c.nonStructRelError(targetType, relation)
	}
	if len(fn) == 0 || fn[0] == nil {
		return c.WhereDoesntHave(relation)
	}

	return c.WhereDoesntHave(relation, Rel[Sub](fn[0]))
}

func (c relationChain[R, Self]) OrWhereDoesntHave(relation string, args ...any) Self {
	return c.wrap(c.safeRel().OrWhereDoesntHave(relation, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) OrWhereDoesntHaveRel[Sub any](relation string, fn ...func(Query[Sub]) Query[Sub]) Self {
	if targetType := reflect.TypeFor[Sub](); targetType.Kind() != reflect.Struct {
		return c.nonStructRelError(targetType, relation)
	}
	if len(fn) == 0 || fn[0] == nil {
		return c.OrWhereDoesntHave(relation)
	}

	return c.OrWhereDoesntHave(relation, Rel[Sub](fn[0]))
}

func (c relationChain[R, Self]) HasMorph(relation string, types []any, args ...any) Self {
	return c.wrap(c.safeRel().HasMorph(relation, types, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) OrHasMorph(relation string, types []any, args ...any) Self {
	return c.wrap(c.safeRel().OrHasMorph(relation, types, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) DoesntHaveMorph(relation string, types []any, args ...any) Self {
	return c.wrap(c.safeRel().DoesntHaveMorph(relation, types, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) OrDoesntHaveMorph(relation string, types []any, args ...any) Self {
	return c.wrap(c.safeRel().OrDoesntHaveMorph(relation, types, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WhereHasMorph(relation string, types []any, args ...any) Self {
	return c.wrap(c.safeRel().WhereHasMorph(relation, types, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) OrWhereHasMorph(relation string, types []any, args ...any) Self {
	return c.wrap(c.safeRel().OrWhereHasMorph(relation, types, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WhereDoesntHaveMorph(relation string, types []any, args ...any) Self {
	return c.wrap(c.safeRel().WhereDoesntHaveMorph(relation, types, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) OrWhereDoesntHaveMorph(relation string, types []any, args ...any) Self {
	return c.wrap(c.safeRel().OrWhereDoesntHaveMorph(relation, types, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WithAggregate(relation string, column any, fn string, args ...any) Self {
	return c.wrap(c.safeRel().WithAggregate(relation, column, fn, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WithCount(relations ...any) Self {
	return c.wrap(c.safeRel().WithCount(adaptRelationArgs(relations)...))
}

func (c relationChain[R, Self]) WithCountRel[Sub any](name, alias string, fn func(Query[Sub]) Query[Sub]) Self {
	if targetType := reflect.TypeFor[Sub](); targetType.Kind() != reflect.Struct {
		return c.nonStructRelError(targetType, name)
	}

	return c.WithCount(CountOf[Sub](name, alias, fn))
}

func (c relationChain[R, Self]) WithMax(relation string, column any, args ...any) Self {
	return c.wrap(c.safeRel().WithMax(relation, column, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WithMin(relation string, column any, args ...any) Self {
	return c.wrap(c.safeRel().WithMin(relation, column, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WithSum(relation string, column any, args ...any) Self {
	return c.wrap(c.safeRel().WithSum(relation, column, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WithAvg(relation string, column any, args ...any) Self {
	return c.wrap(c.safeRel().WithAvg(relation, column, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WithExists(relations ...string) Self {
	return c.wrap(c.safeRel().WithExists(relations...))
}

func (c relationChain[R, Self]) WhereRelation(relation string, column any, args ...any) Self {
	return c.wrap(c.safeRel().WhereRelation(relation, adaptWhereRelationColumn(column), adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) OrWhereRelation(relation string, column any, args ...any) Self {
	return c.wrap(c.safeRel().OrWhereRelation(relation, adaptWhereRelationColumn(column), adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WhereDoesntHaveRelation(relation string, column any, args ...any) Self {
	return c.wrap(c.safeRel().WhereDoesntHaveRelation(relation, adaptWhereRelationColumn(column), adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) OrWhereDoesntHaveRelation(relation string, column any, args ...any) Self {
	return c.wrap(c.safeRel().OrWhereDoesntHaveRelation(relation, adaptWhereRelationColumn(column), adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WithWhereHas(relation string, args ...any) Self {
	return c.wrap(c.safeRel().WithWhereHas(relation, adaptRelationArgs(args)...))
}

func (c relationChain[R, Self]) WithWhereHasRel[Sub any](relation string, fn ...func(Query[Sub]) Query[Sub]) Self {
	if targetType := reflect.TypeFor[Sub](); targetType.Kind() != reflect.Struct {
		return c.nonStructRelError(targetType, relation)
	}
	if len(fn) == 0 || fn[0] == nil {
		return c.WithWhereHas(relation)
	}

	return c.WithWhereHas(relation, Rel[Sub](fn[0]))
}

func (c relationChain[R, Self]) WhereBelongsTo(related any, relation ...string) Self {
	return c.wrap(c.safeRel().WhereBelongsTo(related, relation...))
}

func (c relationChain[R, Self]) OrWhereBelongsTo(related any, relation ...string) Self {
	return c.wrap(c.safeRel().OrWhereBelongsTo(related, relation...))
}

func (c relationChain[R, Self]) WhereAttachedTo(related any, relation ...string) Self {
	return c.wrap(c.safeRel().WhereAttachedTo(related, relation...))
}

func (c relationChain[R, Self]) OrWhereAttachedTo(related any, relation ...string) Self {
	return c.wrap(c.safeRel().OrWhereAttachedTo(related, relation...))
}

func (c relationChain[R, Self]) WhereAttachedToCollection(related any, relation ...string) Self {
	return c.wrap(c.safeRel().WhereAttachedToCollection(related, relation...))
}

func (c relationChain[R, Self]) WhereMorphedTo(relation string, model any) Self {
	return c.wrap(c.safeRel().WhereMorphedTo(relation, model))
}

func (c relationChain[R, Self]) OrWhereMorphedTo(relation string, model any) Self {
	return c.wrap(c.safeRel().OrWhereMorphedTo(relation, model))
}

func (c relationChain[R, Self]) WhereNotMorphedTo(relation string, model any) Self {
	return c.wrap(c.safeRel().WhereNotMorphedTo(relation, model))
}

func (c relationChain[R, Self]) OrWhereNotMorphedTo(relation string, model any) Self {
	return c.wrap(c.safeRel().OrWhereNotMorphedTo(relation, model))
}

// --- Internal Validation, Rewrapping & Error Helpers --------------------------------------------

func resolveTypedRelation[R any](src RelationResolver, parent any, name string, allowedKinds []RelationKind, expectedLabel string) (RelationQuery, bool) {
	if isNilValue(src) {
		return newErrRelationQuery(errors.OrmInstanceNotInitialized, parent, name), false
	}

	targetType := reflect.TypeFor[R]()
	if targetType.Kind() != reflect.Struct {
		return newErrRelationQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()), parent, name), false
	}

	rel := src.Related(parent, name)
	if isNilValue(rel) {
		return newErrRelationQuery(errors.OrmInstanceNotInitialized, parent, name), false
	}

	if validator, ok := rel.(interface {
		ValidateTypedRelation([]RelationKind, string, reflect.Type) (RelationQuery, bool)
	}); ok {
		guarded, valid := validator.ValidateTypedRelation(allowedKinds, expectedLabel, targetType)
		if !valid {
			return guarded, false
		}
		return guarded, true
	}

	return rel, true
}

func relationBuilderError(rel RelationQuery) error {
	if isNilValue(rel) {
		return errors.OrmInstanceNotInitialized
	}
	if eb, ok := rel.(interface{ BuilderErr() error }); ok {
		if err := eb.BuilderErr(); err != nil {
			return err
		}
	}

	return errors.OrmInstanceNotInitialized
}

func singleRelationResults[R any](rel RelationQuery) (*R, error) {
	if isNilValue(rel) {
		return nil, errors.OrmInstanceNotInitialized
	}
	var dest R
	if finder, ok := rel.(interface{ GetResultsFound(dest any) (bool, error) }); ok {
		found, err := finder.GetResultsFound(&dest)
		if err != nil || !found {
			return nil, err
		}
		return &dest, nil
	}
	if finder, ok := unwrapRelationTarget(rel).(interface{ GetResultsFound(dest any) (bool, error) }); ok {
		found, err := finder.GetResultsFound(&dest)
		if err != nil || !found {
			return nil, err
		}
		return &dest, nil
	}

	return finalizeSingleRowFallback(&dest, rel.GetResults(&dest))
}

func manyRelationResults[R any](rel RelationQuery) ([]R, error) {
	if isNilValue(rel) {
		return nil, errors.OrmInstanceNotInitialized
	}
	var list []R
	if err := rel.GetResults(&list); err != nil {
		return nil, err
	}
	return list, nil
}

type rewrappedMockRelation struct {
	EngineQuery
	rel RelationQuery
}

func (r *rewrappedMockRelation) GetResults(dest any) error {
	return r.rel.GetResults(dest)
}

func (r *rewrappedMockRelation) Is(model any) bool {
	return r.rel.Is(model)
}

func (r *rewrappedMockRelation) IsNot(model any) bool {
	return r.rel.IsNot(model)
}

func (r *rewrappedMockRelation) RawUpdate(attrs map[string]any) (*db.Result, error) {
	return r.rel.RawUpdate(attrs)
}

func (r *rewrappedMockRelation) Touch(column ...string) (*db.Result, error) {
	return r.rel.Touch(column...)
}

func (r *rewrappedMockRelation) GetParent() any {
	return r.rel.GetParent()
}

func (r *rewrappedMockRelation) GetRelated() any {
	return r.rel.GetRelated()
}

func (r *rewrappedMockRelation) GetQualifiedParentKeyName() string {
	return r.rel.GetQualifiedParentKeyName()
}

func (r *rewrappedMockRelation) CreatedAt() string {
	return r.rel.CreatedAt()
}

func (r *rewrappedMockRelation) UpdatedAt() string {
	return r.rel.UpdatedAt()
}

func (r *rewrappedMockRelation) WithBuilder(next EngineQuery) RelationQuery {
	return rewrapRelationQuery(r.rel, next)
}

func (r *rewrappedMockRelation) UnwrapBuilder() EngineQuery {
	return r.EngineQuery
}

func unwrapRelationTarget(rel RelationQuery) RelationQuery {
	if rw, ok := rel.(*rewrappedMockRelation); ok && rw != nil && rw.rel != nil {
		return rw.rel
	}
	return rel
}

func rewrapRelationQuery(rel RelationQuery, next EngineQuery) RelationQuery {
	if isNilValue(next) {
		return rel
	}
	if nextRel, ok := next.(RelationQuery); ok {
		return nextRel
	}
	if !isNilValue(rel) {
		if rewrapper, ok := rel.(interface {
			WithBuilder(EngineQuery) RelationQuery
		}); ok {
			if wrapped := rewrapper.WithBuilder(next); wrapped != nil {
				return wrapped
			}
		}
		return &rewrappedMockRelation{EngineQuery: next, rel: unwrapRelationTarget(rel)}
	}

	return rel
}

// ================================================================================================
// 1. ModelRelationQuery[R] — Generic Base Relation Builder (RelatedOf / Orm.Related[R])
// ================================================================================================

// ModelRelationQuery wraps any RelationQuery with strongly-typed read and fluent query methods for R.
type ModelRelationQuery[R any] struct {
	relationChain[R, ModelRelationQuery[R]]
}

// RelatedOf resolves parent.name from src as a ModelRelationQuery[R].
func RelatedOf[R any](src RelationResolver, parent any, name string) ModelRelationQuery[R] {
	rel, _ := resolveTypedRelation[R](src, parent, name, nil, "")
	return newModelRelationQuery[R](rel)
}

func newModelRelationQuery[R any](rel RelationQuery) ModelRelationQuery[R] {
	var out ModelRelationQuery[R]
	out.rel = rel
	out.wrap = func(next EngineQuery) ModelRelationQuery[R] {
		return newModelRelationQuery[R](rewrapRelationQuery(rel, next))
	}
	return out
}

// GetResultsInto reads the relation result into dest (a *R for single-result relations or *[]R for many-result relations).
func (r ModelRelationQuery[R]) GetResultsInto(dest any) error {
	return r.safeRel().GetResults(dest)
}

// ================================================================================================
// Shared HasOneOrMany Write Operations (HasOneQuery & HasManyQuery)
// ================================================================================================

type hasOneOrManyWrites[R any] struct {
	base  RelationQuery
	typed HasOneOrManyRelation
}

func (w hasOneOrManyWrites[R]) Make(attributes ...any) (*R, error) {
	if w.typed == nil {
		return nil, relationBuilderError(w.base)
	}
	var dest R
	if err := w.typed.Make(&dest, attributes...); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (w hasOneOrManyWrites[R]) MakeMany(records []map[string]any) ([]R, error) {
	if w.typed == nil {
		return nil, relationBuilderError(w.base)
	}
	var list []R
	if err := w.typed.MakeMany(records, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func (w hasOneOrManyWrites[R]) Save(child *R) error {
	if w.typed == nil {
		return relationBuilderError(w.base)
	}
	return w.typed.Save(child)
}

func (w hasOneOrManyWrites[R]) SaveQuietly(child *R) error {
	if w.typed == nil {
		return relationBuilderError(w.base)
	}
	return w.typed.SaveQuietly(child)
}

func (w hasOneOrManyWrites[R]) SaveMany(children []R) error {
	if w.typed == nil {
		return relationBuilderError(w.base)
	}
	return w.typed.SaveMany(children)
}

func (w hasOneOrManyWrites[R]) SaveManyQuietly(children []R) error {
	if w.typed == nil {
		return relationBuilderError(w.base)
	}
	return w.typed.SaveManyQuietly(children)
}

func (w hasOneOrManyWrites[R]) Create(child *R) error {
	if w.typed == nil {
		return relationBuilderError(w.base)
	}
	return w.typed.Create(child)
}

func (w hasOneOrManyWrites[R]) CreateQuietly(child *R) error {
	if w.typed == nil {
		return relationBuilderError(w.base)
	}
	return w.typed.CreateQuietly(child)
}

func (w hasOneOrManyWrites[R]) CreateMany(children []R) error {
	if w.typed == nil {
		return relationBuilderError(w.base)
	}
	return w.typed.CreateMany(children)
}

func (w hasOneOrManyWrites[R]) CreateManyQuietly(children []R) error {
	if w.typed == nil {
		return relationBuilderError(w.base)
	}
	return w.typed.CreateManyQuietly(children)
}

func (w hasOneOrManyWrites[R]) ForceCreate(child *R) error {
	if w.typed == nil {
		return relationBuilderError(w.base)
	}
	return w.typed.ForceCreate(child)
}

func (w hasOneOrManyWrites[R]) ForceCreateQuietly(child *R) error {
	if w.typed == nil {
		return relationBuilderError(w.base)
	}
	return w.typed.ForceCreateQuietly(child)
}

func (w hasOneOrManyWrites[R]) ForceCreateMany(children []R) error {
	if w.typed == nil {
		return relationBuilderError(w.base)
	}
	return w.typed.ForceCreateMany(children)
}

func (w hasOneOrManyWrites[R]) ForceCreateManyQuietly(children []R) error {
	if w.typed == nil {
		return relationBuilderError(w.base)
	}
	return w.typed.ForceCreateManyQuietly(children)
}

func (w hasOneOrManyWrites[R]) FindOrNew(id any) (*R, error) {
	if w.typed == nil {
		return nil, relationBuilderError(w.base)
	}
	var dest R
	if err := w.typed.FindOrNew(id, &dest); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (w hasOneOrManyWrites[R]) FirstOrNew(attributes any, values ...any) (*R, error) {
	if w.typed == nil {
		return nil, relationBuilderError(w.base)
	}
	var dest R
	if err := w.typed.FirstOrNew(&dest, attributes, values...); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (w hasOneOrManyWrites[R]) FirstOrCreate(conds ...any) (*R, error) {
	if w.typed == nil {
		return nil, relationBuilderError(w.base)
	}
	var dest R
	if err := w.typed.FirstOrCreate(&dest, conds...); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (w hasOneOrManyWrites[R]) CreateOrFirst(conds ...any) (*R, error) {
	if w.typed == nil {
		return nil, relationBuilderError(w.base)
	}
	var dest R
	if err := w.typed.CreateOrFirst(&dest, conds...); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (w hasOneOrManyWrites[R]) UpdateOrCreate(attributes any, values any) (*R, error) {
	if w.typed == nil {
		return nil, relationBuilderError(w.base)
	}
	var dest R
	if err := w.typed.UpdateOrCreate(&dest, attributes, values); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (w hasOneOrManyWrites[R]) Upsert(values any, uniqueBy []string, update ...any) (*db.Result, error) {
	if w.typed == nil {
		return nil, relationBuilderError(w.base)
	}
	return w.typed.Upsert(values, uniqueBy, update...)
}

func (w hasOneOrManyWrites[R]) GetExistenceCompareKey() string {
	if w.typed == nil {
		return ""
	}
	return w.typed.GetExistenceCompareKey()
}

func (w hasOneOrManyWrites[R]) GetForeignKeyName() string {
	if w.typed == nil {
		return ""
	}
	return w.typed.GetForeignKeyName()
}

func (w hasOneOrManyWrites[R]) GetQualifiedForeignKeyName() string {
	if w.typed == nil {
		return ""
	}
	return w.typed.GetQualifiedForeignKeyName()
}

func (w hasOneOrManyWrites[R]) GetLocalKeyName() string {
	if w.typed == nil {
		return ""
	}
	return w.typed.GetLocalKeyName()
}

func (w hasOneOrManyWrites[R]) GetInverseRelationship() string {
	if w.typed == nil {
		return ""
	}
	return w.typed.GetInverseRelationship()
}

// ================================================================================================
// 2. HasOneQuery[R] — HasOne & MorphOne Typed Builder
// ================================================================================================

// HasOneQuery is the strongly-typed builder for HasOne and MorphOne relationships targeting R.
type HasOneQuery[R any] struct {
	relationChain[R, HasOneQuery[R]]
	hasOneOrManyWrites[R]
	one HasOneRelation
}

// HasOneOf resolves parent.name as a strongly-typed HasOneQuery[R], validating KindHasOne and model R.
func HasOneOf[R any](src RelationResolver, parent any, name string) HasOneQuery[R] {
	rel, valid := resolveTypedRelation[R](src, parent, name, []RelationKind{KindHasOne}, string(KindHasOne))
	return newHasOneQuery[R](rel, valid)
}

// MorphOneOf resolves parent.name as a strongly-typed HasOneQuery[R], validating KindMorphOne and model R.
func MorphOneOf[R any](src RelationResolver, parent any, name string) HasOneQuery[R] {
	rel, valid := resolveTypedRelation[R](src, parent, name, []RelationKind{KindMorphOne}, string(KindMorphOne))
	return newHasOneQuery[R](rel, valid)
}

func newHasOneQuery[R any](rel RelationQuery, valid bool) HasOneQuery[R] {
	var out HasOneQuery[R]
	out.rel = rel
	out.base = rel
	if valid {
		target := unwrapRelationTarget(rel)
		if typed, ok := target.(HasOneRelation); ok {
			out.one = typed
			out.typed = typed
		} else if baseTyped, ok := target.(HasOneOrManyRelation); ok {
			out.typed = baseTyped
		}
	}
	out.wrap = func(next EngineQuery) HasOneQuery[R] {
		rewrapped := rewrapRelationQuery(rel, next)
		return newHasOneQuery[R](rewrapped, valid)
	}
	return out
}

// GetResults reads the single related row, materialising WithDefault on a miss when configured,
// or returning (nil, nil) when no row matches and no default is configured.
func (h HasOneQuery[R]) GetResults() (*R, error) {
	return singleRelationResults[R](h.rel)
}

func (h HasOneQuery[R]) WithDefault(value any) HasOneQuery[R] {
	if h.one == nil {
		return h
	}
	next := h.one.WithDefault(value)
	if isNilValue(next) {
		return h
	}
	return newHasOneQuery[R](next, true)
}

func (h HasOneQuery[R]) WithoutChaperone() HasOneQuery[R] {
	if h.typed == nil {
		return h
	}
	next := h.typed.WithoutChaperone()
	if isNilValue(next) {
		return h
	}
	return newHasOneQuery[R](next, true)
}

func (h HasOneQuery[R]) WithoutInverse() HasOneQuery[R] {
	if h.typed == nil {
		return h
	}
	next := h.typed.WithoutInverse()
	if isNilValue(next) {
		return h
	}
	return newHasOneQuery[R](next, true)
}

func (h HasOneQuery[R]) MorphType() string {
	if m, ok := unwrapRelationTarget(h.rel).(MorphOneRelation); ok {
		return m.MorphType()
	}
	return ""
}

func (h HasOneQuery[R]) QualifiedMorphType() string {
	if m, ok := unwrapRelationTarget(h.rel).(MorphOneRelation); ok {
		return m.QualifiedMorphType()
	}
	return ""
}

func (h HasOneQuery[R]) MorphClass() string {
	if m, ok := unwrapRelationTarget(h.rel).(MorphOneRelation); ok {
		return m.MorphClass()
	}
	return ""
}

// ================================================================================================
// 3. HasManyQuery[R] — HasMany & MorphMany Typed Builder
// ================================================================================================

// HasManyQuery is the strongly-typed builder for HasMany and MorphMany relationships targeting R.
type HasManyQuery[R any] struct {
	relationChain[R, HasManyQuery[R]]
	hasOneOrManyWrites[R]
	many HasManyRelation
}

// HasManyOf resolves parent.name as a strongly-typed HasManyQuery[R], validating KindHasMany and model R.
func HasManyOf[R any](src RelationResolver, parent any, name string) HasManyQuery[R] {
	rel, valid := resolveTypedRelation[R](src, parent, name, []RelationKind{KindHasMany}, string(KindHasMany))
	return newHasManyQuery[R](rel, valid)
}

// MorphManyOf resolves parent.name as a strongly-typed HasManyQuery[R], validating KindMorphMany and model R.
func MorphManyOf[R any](src RelationResolver, parent any, name string) HasManyQuery[R] {
	rel, valid := resolveTypedRelation[R](src, parent, name, []RelationKind{KindMorphMany}, string(KindMorphMany))
	return newHasManyQuery[R](rel, valid)
}

func newHasManyQuery[R any](rel RelationQuery, valid bool) HasManyQuery[R] {
	var out HasManyQuery[R]
	out.rel = rel
	out.base = rel
	if valid {
		target := unwrapRelationTarget(rel)
		if typed, ok := target.(HasManyRelation); ok {
			out.many = typed
			out.typed = typed
		} else if baseTyped, ok := target.(HasOneOrManyRelation); ok {
			out.typed = baseTyped
		}
	}
	out.wrap = func(next EngineQuery) HasManyQuery[R] {
		rewrapped := rewrapRelationQuery(rel, next)
		return newHasManyQuery[R](rewrapped, valid)
	}
	return out
}

// GetResults reads all related rows matching this HasMany / MorphMany relation.
func (h HasManyQuery[R]) GetResults() ([]R, error) {
	return manyRelationResults[R](h.rel)
}

// One narrows this HasMany / MorphMany relation to a single-result HasOneQuery[R].
func (h HasManyQuery[R]) One() HasOneQuery[R] {
	if h.many == nil {
		return newHasOneQuery[R](h.rel, false)
	}
	next := h.many.One()
	if isNilValue(next) {
		return newHasOneQuery[R](h.rel, false)
	}
	return newHasOneQuery[R](next, true)
}

func (h HasManyQuery[R]) WithoutChaperone() HasManyQuery[R] {
	if h.typed == nil {
		return h
	}
	next := h.typed.WithoutChaperone()
	if isNilValue(next) {
		return h
	}
	return newHasManyQuery[R](next, true)
}

func (h HasManyQuery[R]) WithoutInverse() HasManyQuery[R] {
	if h.typed == nil {
		return h
	}
	next := h.typed.WithoutInverse()
	if isNilValue(next) {
		return h
	}
	return newHasManyQuery[R](next, true)
}

func (h HasManyQuery[R]) MorphType() string {
	if m, ok := unwrapRelationTarget(h.rel).(MorphManyRelation); ok {
		return m.MorphType()
	}
	return ""
}

func (h HasManyQuery[R]) QualifiedMorphType() string {
	if m, ok := unwrapRelationTarget(h.rel).(MorphManyRelation); ok {
		return m.QualifiedMorphType()
	}
	return ""
}

func (h HasManyQuery[R]) MorphClass() string {
	if m, ok := unwrapRelationTarget(h.rel).(MorphManyRelation); ok {
		return m.MorphClass()
	}
	return ""
}

// ================================================================================================
// 4. BelongsToQuery[R] — BelongsTo & MorphTo Typed Builder
// ================================================================================================

// BelongsToQuery is the strongly-typed builder for BelongsTo and MorphTo relationships targeting R.
type BelongsToQuery[R any] struct {
	relationChain[R, BelongsToQuery[R]]
	typed BelongsToRelation
}

// BelongsToOf resolves parent.name as a strongly-typed BelongsToQuery[R], validating KindBelongsTo and model R.
func BelongsToOf[R any](src RelationResolver, parent any, name string) BelongsToQuery[R] {
	rel, valid := resolveTypedRelation[R](src, parent, name, []RelationKind{KindBelongsTo}, string(KindBelongsTo))
	return newBelongsToQuery[R](rel, valid)
}

// MorphToOf resolves parent.name as a strongly-typed BelongsToQuery[R], validating KindMorphTo and model R.
func MorphToOf[R any](src RelationResolver, parent any, name string) BelongsToQuery[R] {
	rel, valid := resolveTypedRelation[R](src, parent, name, []RelationKind{KindMorphTo}, string(KindMorphTo))
	return newBelongsToQuery[R](rel, valid)
}

func newBelongsToQuery[R any](rel RelationQuery, valid bool) BelongsToQuery[R] {
	var out BelongsToQuery[R]
	out.rel = rel
	if valid {
		if typed, ok := unwrapRelationTarget(rel).(BelongsToRelation); ok {
			out.typed = typed
		}
	}
	out.wrap = func(next EngineQuery) BelongsToQuery[R] {
		rewrapped := rewrapRelationQuery(rel, next)
		return newBelongsToQuery[R](rewrapped, valid)
	}
	return out
}

// GetResults reads the owner row, materialising WithDefault on a miss when configured,
// or returning (nil, nil) when no row matches and no default is configured.
func (b BelongsToQuery[R]) GetResults() (*R, error) {
	return singleRelationResults[R](b.rel)
}

// Associate sets parent's foreign key (and morph type) to point at owner (or clears it when owner is nil) and persists parent.
func (b BelongsToQuery[R]) Associate(owner *R) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	if owner == nil {
		return b.typed.Associate(nil)
	}
	return b.typed.Associate(owner)
}

// AssociateKey sets parent's BelongsTo foreign key directly to the given scalar owner key (or clears
// it when key is nil), clearing any stale in-memory relation pointer on parent and persisting parent.
func (b BelongsToQuery[R]) AssociateKey(key any) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.Associate(key)
}

func (b BelongsToQuery[R]) Dissociate() error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.Dissociate()
}

func (b BelongsToQuery[R]) Disassociate() error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.Disassociate()
}

func (b BelongsToQuery[R]) WithDefault(value any) BelongsToQuery[R] {
	if b.typed == nil {
		return b
	}
	next := b.typed.WithDefault(value)
	if isNilValue(next) {
		return b
	}
	return newBelongsToQuery[R](next, true)
}

func (b BelongsToQuery[R]) GetChild() any {
	if b.typed == nil {
		return nil
	}
	return b.typed.GetChild()
}

func (b BelongsToQuery[R]) GetForeignKeyName() string {
	if b.typed == nil {
		return ""
	}
	return b.typed.GetForeignKeyName()
}

func (b BelongsToQuery[R]) GetQualifiedForeignKeyName() string {
	if b.typed == nil {
		return ""
	}
	return b.typed.GetQualifiedForeignKeyName()
}

func (b BelongsToQuery[R]) GetOwnerKeyName() string {
	if b.typed == nil {
		return ""
	}
	return b.typed.GetOwnerKeyName()
}

func (b BelongsToQuery[R]) GetQualifiedOwnerKeyName() string {
	if b.typed == nil {
		return ""
	}
	return b.typed.GetQualifiedOwnerKeyName()
}

func (b BelongsToQuery[R]) GetRelationName() string {
	if b.typed == nil {
		return ""
	}
	return b.typed.GetRelationName()
}

func (b BelongsToQuery[R]) MorphType() string {
	if m, ok := unwrapRelationTarget(b.rel).(MorphToRelation); ok {
		return m.MorphType()
	}
	return ""
}

func (b BelongsToQuery[R]) MorphOwnerKey() string {
	if m, ok := unwrapRelationTarget(b.rel).(MorphToRelation); ok {
		return m.MorphOwnerKey()
	}
	return ""
}

// ================================================================================================
// 5. BelongsToManyQuery[R] — Many2Many, MorphToMany & MorphedByMany Typed Builder
// ================================================================================================

// BelongsToManyQuery is the strongly-typed builder for Many2Many, MorphToMany, and MorphedByMany relationships targeting R.
type BelongsToManyQuery[R any] struct {
	relationChain[R, BelongsToManyQuery[R]]
	typed BelongsToManyRelation
}

// BelongsToManyOf resolves parent.name as a strongly-typed BelongsToManyQuery[R].
func BelongsToManyOf[R any](src RelationResolver, parent any, name string) BelongsToManyQuery[R] {
	allowed := []RelationKind{KindMany2Many, KindMorphToMany, KindMorphedByMany}
	rel, valid := resolveTypedRelation[R](src, parent, name, allowed, string(KindMany2Many))
	return newBelongsToManyQuery[R](rel, valid)
}

// Many2ManyOf resolves parent.name as a strongly-typed BelongsToManyQuery[R], validating KindMany2Many.
func Many2ManyOf[R any](src RelationResolver, parent any, name string) BelongsToManyQuery[R] {
	rel, valid := resolveTypedRelation[R](src, parent, name, []RelationKind{KindMany2Many}, string(KindMany2Many))
	return newBelongsToManyQuery[R](rel, valid)
}

// MorphToManyOf resolves parent.name as a strongly-typed BelongsToManyQuery[R], validating KindMorphToMany.
func MorphToManyOf[R any](src RelationResolver, parent any, name string) BelongsToManyQuery[R] {
	rel, valid := resolveTypedRelation[R](src, parent, name, []RelationKind{KindMorphToMany}, string(KindMorphToMany))
	return newBelongsToManyQuery[R](rel, valid)
}

// MorphedByManyOf resolves parent.name as a strongly-typed BelongsToManyQuery[R], validating KindMorphedByMany.
func MorphedByManyOf[R any](src RelationResolver, parent any, name string) BelongsToManyQuery[R] {
	rel, valid := resolveTypedRelation[R](src, parent, name, []RelationKind{KindMorphedByMany}, string(KindMorphedByMany))
	return newBelongsToManyQuery[R](rel, valid)
}

func newBelongsToManyQuery[R any](rel RelationQuery, valid bool) BelongsToManyQuery[R] {
	var out BelongsToManyQuery[R]
	out.rel = rel
	if valid {
		if typed, ok := unwrapRelationTarget(rel).(BelongsToManyRelation); ok {
			out.typed = typed
		}
	}
	out.wrap = func(next EngineQuery) BelongsToManyQuery[R] {
		rewrapped := rewrapRelationQuery(rel, next)
		return newBelongsToManyQuery[R](rewrapped, valid)
	}
	return out
}

func (b BelongsToManyQuery[R]) withTyped(next BelongsToManyRelation) BelongsToManyQuery[R] {
	if isNilValue(next) {
		return b
	}
	return newBelongsToManyQuery[R](next, true)
}

func (b BelongsToManyQuery[R]) GetResults() ([]R, error) {
	return manyRelationResults[R](b.rel)
}

func (b BelongsToManyQuery[R]) FindOrNew(id any) (*R, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	var dest R
	if err := b.typed.FindOrNew(id, &dest); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (b BelongsToManyQuery[R]) FindSole(id any) (*R, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	var dest R
	if err := b.typed.FindSole(id, &dest); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (b BelongsToManyQuery[R]) FirstWhere(column any, args ...any) (*R, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	adaptedCol := adaptModelWhereArg[R](column, false)
	adaptedArgs := adaptModelWhereArgs[R](args, false)
	var dest R
	if finder, ok := b.typed.(interface {
		FirstWhereFound(dest any, column any, args ...any) (bool, error)
	}); ok {
		found, err := finder.FirstWhereFound(&dest, adaptedCol, adaptedArgs...)
		if err != nil || !found {
			return nil, err
		}
		return &dest, nil
	}
	return finalizeSingleRowFallback(&dest, b.typed.FirstWhere(&dest, adaptedCol, adaptedArgs...))
}

func (b BelongsToManyQuery[R]) FirstOrNew(attributes any, values ...any) (*R, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	var dest R
	if err := b.typed.FirstOrNew(&dest, attributes, values...); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (b BelongsToManyQuery[R]) FirstOrCreate(conds ...any) (*R, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	var dest R
	if err := b.typed.FirstOrCreate(&dest, conds...); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (b BelongsToManyQuery[R]) CreateOrFirst(conds ...any) (*R, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	var dest R
	if err := b.typed.CreateOrFirst(&dest, conds...); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (b BelongsToManyQuery[R]) UpdateOrCreate(attributes any, values any) (*R, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	var dest R
	if err := b.typed.UpdateOrCreate(&dest, attributes, values); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (b BelongsToManyQuery[R]) Save(child *R) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.Save(child)
}

func (b BelongsToManyQuery[R]) SaveQuietly(child *R) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.SaveQuietly(child)
}

func (b BelongsToManyQuery[R]) SaveMany(children []R) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.SaveMany(children)
}

func (b BelongsToManyQuery[R]) SaveManyQuietly(children []R) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.SaveManyQuietly(children)
}

func (b BelongsToManyQuery[R]) SaveWithPivot(child *R, attrs map[string]any) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.SaveWithPivot(child, attrs)
}

func (b BelongsToManyQuery[R]) SaveManyWithPivot(children []R, attrsPerChild map[any]map[string]any) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.SaveManyWithPivot(children, attrsPerChild)
}

func (b BelongsToManyQuery[R]) Create(child *R) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.Create(child)
}

func (b BelongsToManyQuery[R]) CreateMany(children []R) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.CreateMany(children)
}

func (b BelongsToManyQuery[R]) Attach(ids []any) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.Attach(ids)
}

func (b BelongsToManyQuery[R]) AttachOrFail(ids []any) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.AttachOrFail(ids)
}

func (b BelongsToManyQuery[R]) AttachWithPivot(idsWithAttrs map[any]map[string]any) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.AttachWithPivot(idsWithAttrs)
}

func (b BelongsToManyQuery[R]) Detach(ids ...any) (int64, error) {
	if b.typed == nil {
		return 0, relationBuilderError(b.rel)
	}
	return b.typed.Detach(ids...)
}

func (b BelongsToManyQuery[R]) DetachOrFail(ids ...any) (int64, error) {
	if b.typed == nil {
		return 0, relationBuilderError(b.rel)
	}
	return b.typed.DetachOrFail(ids...)
}

func (b BelongsToManyQuery[R]) Sync(ids []any) (*db.SyncResult, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	return b.typed.Sync(ids)
}

func (b BelongsToManyQuery[R]) SyncOrFail(ids []any) (*db.SyncResult, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	return b.typed.SyncOrFail(ids)
}

func (b BelongsToManyQuery[R]) SyncWithPivot(idsWithAttrs map[any]map[string]any) (*db.SyncResult, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	return b.typed.SyncWithPivot(idsWithAttrs)
}

func (b BelongsToManyQuery[R]) SyncWithPivotValues(ids []any, pivotValues map[string]any) (*db.SyncResult, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	return b.typed.SyncWithPivotValues(ids, pivotValues)
}

func (b BelongsToManyQuery[R]) SyncWithPivotValuesOrFail(ids []any, pivotValues map[string]any) (*db.SyncResult, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	return b.typed.SyncWithPivotValuesOrFail(ids, pivotValues)
}

func (b BelongsToManyQuery[R]) SyncWithoutDetaching(ids []any) (*db.SyncResult, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	return b.typed.SyncWithoutDetaching(ids)
}

func (b BelongsToManyQuery[R]) SyncWithoutDetachingOrFail(ids []any) (*db.SyncResult, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	return b.typed.SyncWithoutDetachingOrFail(ids)
}

func (b BelongsToManyQuery[R]) SyncWithoutDetachingWithPivot(idsWithAttrs map[any]map[string]any) (*db.SyncResult, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	return b.typed.SyncWithoutDetachingWithPivot(idsWithAttrs)
}

func (b BelongsToManyQuery[R]) Toggle(ids []any) (*db.SyncResult, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	return b.typed.Toggle(ids)
}

func (b BelongsToManyQuery[R]) ToggleOrFail(ids []any) (*db.SyncResult, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	return b.typed.ToggleOrFail(ids)
}

func (b BelongsToManyQuery[R]) ToggleWithPivot(idsWithAttrs map[any]map[string]any) (*db.SyncResult, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	return b.typed.ToggleWithPivot(idsWithAttrs)
}

func (b BelongsToManyQuery[R]) UpdateExistingPivot(id any, attrs map[string]any) (int64, error) {
	if b.typed == nil {
		return 0, relationBuilderError(b.rel)
	}
	return b.typed.UpdateExistingPivot(id, attrs)
}

func (b BelongsToManyQuery[R]) UpdateExistingPivotOrFail(id any, attrs map[string]any) (int64, error) {
	if b.typed == nil {
		return 0, relationBuilderError(b.rel)
	}
	return b.typed.UpdateExistingPivotOrFail(id, attrs)
}

func (b BelongsToManyQuery[R]) AllRelatedIds(dest any) error {
	if b.typed == nil {
		return relationBuilderError(b.rel)
	}
	return b.typed.AllRelatedIds(dest)
}

// AllRelatedIdsOf collects all attached related primary keys as a strongly-typed slice []K.
func (b BelongsToManyQuery[R]) AllRelatedIdsOf[K any]() ([]K, error) {
	var ids []K
	if err := b.AllRelatedIds(&ids); err != nil {
		return nil, err
	}
	return ids, nil
}

func (b BelongsToManyQuery[R]) WherePivot(column any, args ...any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.WherePivot(adaptModelWhereArg[R](column, false), adaptModelWhereArgs[R](args, false)...))
}

func (b BelongsToManyQuery[R]) OrWherePivot(column any, args ...any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.OrWherePivot(adaptModelWhereArg[R](column, false), adaptModelWhereArgs[R](args, false)...))
}

func (b BelongsToManyQuery[R]) WherePivotIn(column any, values any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.WherePivotIn(column, adaptModelWhereArg[R](values, false)))
}

func (b BelongsToManyQuery[R]) WherePivotNotIn(column any, values any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.WherePivotNotIn(column, adaptModelWhereArg[R](values, false)))
}

func (b BelongsToManyQuery[R]) OrWherePivotIn(column any, values any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.OrWherePivotIn(column, adaptModelWhereArg[R](values, false)))
}

func (b BelongsToManyQuery[R]) OrWherePivotNotIn(column any, values any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.OrWherePivotNotIn(column, adaptModelWhereArg[R](values, false)))
}

func (b BelongsToManyQuery[R]) WherePivotNull(column any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.WherePivotNull(column))
}

func (b BelongsToManyQuery[R]) WherePivotNotNull(column any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.WherePivotNotNull(column))
}

func (b BelongsToManyQuery[R]) OrWherePivotNull(column any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.OrWherePivotNull(column))
}

func (b BelongsToManyQuery[R]) OrWherePivotNotNull(column any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.OrWherePivotNotNull(column))
}

func (b BelongsToManyQuery[R]) WherePivotBetween(column any, x, y any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.WherePivotBetween(column, x, y))
}

func (b BelongsToManyQuery[R]) WherePivotNotBetween(column any, x, y any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.WherePivotNotBetween(column, x, y))
}

func (b BelongsToManyQuery[R]) OrWherePivotBetween(column any, x, y any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.OrWherePivotBetween(column, x, y))
}

func (b BelongsToManyQuery[R]) OrWherePivotNotBetween(column any, x, y any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.OrWherePivotNotBetween(column, x, y))
}

func (b BelongsToManyQuery[R]) WithPivotValue(column any, value any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.WithPivotValue(column, value))
}

func (b BelongsToManyQuery[R]) OrderByPivot(column any, direction ...string) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.OrderByPivot(column, direction...))
}

func (b BelongsToManyQuery[R]) OrderByPivotDesc(column any) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.OrderByPivotDesc(column))
}

func (b BelongsToManyQuery[R]) WithPivot(columns ...string) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.WithPivot(columns...))
}

func (b BelongsToManyQuery[R]) HasPivotColumn(column string) bool {
	if b.typed == nil {
		return false
	}
	return b.typed.HasPivotColumn(column)
}

func (b BelongsToManyQuery[R]) GetPivotColumns() []string {
	if b.typed == nil {
		return nil
	}
	return b.typed.GetPivotColumns()
}

func (b BelongsToManyQuery[R]) GetPivotAccessor() string {
	if b.typed == nil {
		return ""
	}
	return b.typed.GetPivotAccessor()
}

func (b BelongsToManyQuery[R]) As(accessor string) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.As(accessor))
}

func (b BelongsToManyQuery[R]) Using(factory PivotFactory) BelongsToManyQuery[R] {
	if b.typed == nil {
		return b
	}
	return b.withTyped(b.typed.Using(factory))
}

func (b BelongsToManyQuery[R]) NewPivot(attributes map[string]any, exists bool) (PivotModel, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	return b.typed.NewPivot(attributes, exists)
}

func (b BelongsToManyQuery[R]) NewExistingPivot(attributes map[string]any) (PivotModel, error) {
	if b.typed == nil {
		return nil, relationBuilderError(b.rel)
	}
	return b.typed.NewExistingPivot(attributes)
}

func (b BelongsToManyQuery[R]) MorphType() string {
	if m, ok := unwrapRelationTarget(b.rel).(MorphToManyRelation); ok {
		return m.MorphType()
	}
	return ""
}

func (b BelongsToManyQuery[R]) QualifiedMorphType() string {
	if m, ok := unwrapRelationTarget(b.rel).(MorphToManyRelation); ok {
		return m.QualifiedMorphType()
	}
	return ""
}

func (b BelongsToManyQuery[R]) MorphClass() string {
	if m, ok := unwrapRelationTarget(b.rel).(MorphToManyRelation); ok {
		return m.MorphClass()
	}
	return ""
}

func (b BelongsToManyQuery[R]) Inverse() bool {
	if m, ok := unwrapRelationTarget(b.rel).(MorphToManyRelation); ok {
		return m.Inverse()
	}
	return false
}

// ================================================================================================
// 6. HasOneThroughQuery[R] & HasManyThroughQuery[R] — Through Typed Builders
// ================================================================================================

type throughWrites[R any] struct {
	base  RelationQuery
	typed HasOneThroughRelation
}

func (t throughWrites[R]) FirstOrNew(attributes any, values ...any) (*R, error) {
	if t.typed == nil {
		return nil, relationBuilderError(t.base)
	}
	var dest R
	if err := t.typed.FirstOrNew(&dest, attributes, values...); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (t throughWrites[R]) FirstOrCreate(conds ...any) (*R, error) {
	if t.typed == nil {
		return nil, relationBuilderError(t.base)
	}
	var dest R
	if err := t.typed.FirstOrCreate(&dest, conds...); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (t throughWrites[R]) CreateOrFirst(conds ...any) (*R, error) {
	if t.typed == nil {
		return nil, relationBuilderError(t.base)
	}
	var dest R
	if err := t.typed.CreateOrFirst(&dest, conds...); err != nil {
		return nil, err
	}
	return &dest, nil
}

func (t throughWrites[R]) UpdateOrCreate(attributes any, values any) (*R, error) {
	if t.typed == nil {
		return nil, relationBuilderError(t.base)
	}
	var dest R
	if err := t.typed.UpdateOrCreate(&dest, attributes, values); err != nil {
		return nil, err
	}
	return &dest, nil
}

// HasOneThroughQuery is the strongly-typed builder for HasOneThrough relationships targeting R.
type HasOneThroughQuery[R any] struct {
	relationChain[R, HasOneThroughQuery[R]]
	throughWrites[R]
	one HasOneThroughRelation
}

// HasOneThroughOf resolves parent.name as a strongly-typed HasOneThroughQuery[R], validating KindHasOneThrough and model R.
func HasOneThroughOf[R any](src RelationResolver, parent any, name string) HasOneThroughQuery[R] {
	rel, valid := resolveTypedRelation[R](src, parent, name, []RelationKind{KindHasOneThrough}, string(KindHasOneThrough))
	return newHasOneThroughQuery[R](rel, valid)
}

func newHasOneThroughQuery[R any](rel RelationQuery, valid bool) HasOneThroughQuery[R] {
	var out HasOneThroughQuery[R]
	out.rel = rel
	out.base = rel
	if valid {
		if typed, ok := unwrapRelationTarget(rel).(HasOneThroughRelation); ok {
			out.one = typed
			out.typed = typed
		}
	}
	out.wrap = func(next EngineQuery) HasOneThroughQuery[R] {
		rewrapped := rewrapRelationQuery(rel, next)
		return newHasOneThroughQuery[R](rewrapped, valid)
	}
	return out
}

func (t HasOneThroughQuery[R]) GetResults() (*R, error) {
	return singleRelationResults[R](t.rel)
}

func (t HasOneThroughQuery[R]) WithDefault(value any) HasOneThroughQuery[R] {
	if t.one == nil {
		return t
	}
	next := t.one.WithDefault(value)
	if isNilValue(next) {
		return t
	}
	return newHasOneThroughQuery[R](next, true)
}

func (t HasOneThroughQuery[R]) WithTrashedParents() HasOneThroughQuery[R] {
	if t.one == nil {
		return t
	}
	next := t.one.WithTrashedParents()
	if isNilValue(next) {
		return t
	}
	return newHasOneThroughQuery[R](next, true)
}

// HasManyThroughQuery is the strongly-typed builder for HasManyThrough relationships targeting R.
type HasManyThroughQuery[R any] struct {
	relationChain[R, HasManyThroughQuery[R]]
	throughWrites[R]
	many HasManyThroughRelation
}

// HasManyThroughOf resolves parent.name as a strongly-typed HasManyThroughQuery[R], validating KindHasManyThrough and model R.
func HasManyThroughOf[R any](src RelationResolver, parent any, name string) HasManyThroughQuery[R] {
	rel, valid := resolveTypedRelation[R](src, parent, name, []RelationKind{KindHasManyThrough}, string(KindHasManyThrough))
	return newHasManyThroughQuery[R](rel, valid)
}

func newHasManyThroughQuery[R any](rel RelationQuery, valid bool) HasManyThroughQuery[R] {
	var out HasManyThroughQuery[R]
	out.rel = rel
	out.base = rel
	if valid {
		target := unwrapRelationTarget(rel)
		if typed, ok := target.(HasManyThroughRelation); ok {
			out.many = typed
			out.typed = typed
		} else if baseTyped, ok := target.(HasOneThroughRelation); ok {
			out.typed = baseTyped
		}
	}
	out.wrap = func(next EngineQuery) HasManyThroughQuery[R] {
		rewrapped := rewrapRelationQuery(rel, next)
		return newHasManyThroughQuery[R](rewrapped, valid)
	}
	return out
}

func (t HasManyThroughQuery[R]) GetResults() ([]R, error) {
	return manyRelationResults[R](t.rel)
}

func (t HasManyThroughQuery[R]) One() HasOneThroughQuery[R] {
	if t.many == nil {
		return newHasOneThroughQuery[R](t.rel, false)
	}
	next := t.many.One()
	if isNilValue(next) {
		return newHasOneThroughQuery[R](t.rel, false)
	}
	return newHasOneThroughQuery[R](next, true)
}

func (t HasManyThroughQuery[R]) WithTrashedParents() HasManyThroughQuery[R] {
	if t.typed == nil {
		return t
	}
	next := t.typed.WithTrashedParents()
	if isNilValue(next) {
		return t
	}
	return newHasManyThroughQuery[R](next, true)
}
