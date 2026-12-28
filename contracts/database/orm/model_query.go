package orm

import (
	"context"
	"database/sql"
	stderrors "errors"
	"reflect"

	"github.com/gradii/framework/contracts/database/db"
	"github.com/gradii/framework/errors"
)

// Query is the strongly-typed generic ORM query builder bound to model struct T.
// It makes the target model explicit at every call site while returning typed (*T, error)
// and ([]T, error) results and exposing Go 1.27 generic methods for relationships and projections.
type Query[T any] struct {
	query      EngineQuery
	targetBind bool
}

// ModelQuery is an alias for Query[T].
type ModelQuery[T any] = Query[T]

// ToSql is the strongly-typed SQL preview wrapper returned by Query[T].ToSql and ToRawSql.
type ToSql[T any] struct {
	toSql EngineToSql
}

// ModelToSql and ToSqlOf are aliases for ToSql[T].
type (
	ModelToSql[T any] = ToSql[T]
	ToSqlOf[T any]    = ToSql[T]
)

// QueryOf creates a new Query[T] from a concrete *Orm handle.
func QueryOf[T any](o *Orm) Query[T] {
	if o == nil {
		return FromQuery[T](nil)
	}

	return o.Query[T]()
}

func isNilValue(v any) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return rv.IsNil()
	default:
		return false
	}
}

func finalizeSingleRowFallback[T any](dest *T, err error) (*T, error) {
	if err != nil {
		if stderrors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if reflect.ValueOf(dest).Elem().IsZero() {
		return nil, nil
	}

	return dest, nil
}

// QueryFromEngine creates a new Query[T] from an Engine interface (such as a mock Engine).
func QueryFromEngine[T any](e Engine) Query[T] {
	if isNilValue(e) {
		return FromQuery[T](nil)
	}
	if targetType := reflect.TypeFor[T](); targetType.Kind() != reflect.Struct {
		return Query[T]{query: newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))}
	}

	return FromQuery[T](e.NewQuery())
}

// FromQuery wraps an existing EngineQuery as a strongly-typed Query[T].
func FromQuery[T any](q EngineQuery) Query[T] {
	if isNilValue(q) {
		return Query[T]{query: newErrEngineQuery(errors.OrmInstanceNotInitialized)}
	}

	targetType := reflect.TypeFor[T]()
	if rel, isRel := q.(RelationQuery); isRel {
		if validator, ok := rel.(interface {
			ValidateTypedRelation([]RelationKind, string, reflect.Type) (RelationQuery, bool)
		}); ok {
			guarded, _ := validator.ValidateTypedRelation(nil, "", targetType)
			return Query[T]{query: guarded}
		}
		if targetType.Kind() != reflect.Struct {
			return Query[T]{query: newErrRelationQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()), rel.GetParent(), "")}
		}
		return Query[T]{query: rel}
	}

	if targetType.Kind() != reflect.Struct {
		if binder, ok := q.(QueryWithTargetModel); ok {
			return Query[T]{query: binder.WithTargetModel(targetType)}
		}

		return Query[T]{query: newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))}
	}

	if binder, ok := q.(QueryWithTargetModel); ok {
		return Query[T]{query: binder.WithTargetModel(targetType)}
	}

	return Query[T]{query: q, targetBind: true}
}

// Rel adapts a strongly-typed Query[R] callback into a RelationCallback so it can be passed
// anywhere RelationCallback is accepted (With, WhereHas, Has, Load, Relations() OnQuery, MorphTo.Constrain).
func Rel[R any](fn func(Query[R]) Query[R]) RelationCallback {
	if fn == nil {
		return nil
	}
	if targetType := reflect.TypeFor[R](); targetType.Kind() != reflect.Struct {
		return func(_ EngineQuery) EngineQuery {
			return newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))
		}
	}

	return func(q EngineQuery) EngineQuery {
		return fn(FromQuery[R](q)).Unwrap()
	}
}

// MorphRel adapts a strongly-typed (Query[R], morphType) callback into a MorphRelationCallback
// so it can be passed to HasMorph, WhereHasMorph, DoesntHaveMorph, and their Or* variants.
func MorphRel[R any](fn func(Query[R], string) Query[R]) MorphRelationCallback {
	if fn == nil {
		return nil
	}
	if targetType := reflect.TypeFor[R](); targetType.Kind() != reflect.Struct {
		return func(_ EngineQuery, _ string) EngineQuery {
			return newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))
		}
	}

	return func(q EngineQuery, morphType string) EngineQuery {
		return fn(FromQuery[R](q), morphType).Unwrap()
	}
}

// CountOf constructs a RelationCount entry using a strongly-typed Query[R] scope callback for WithCount.
func CountOf[R any](name, alias string, fn func(Query[R]) Query[R]) RelationCount {
	if targetType := reflect.TypeFor[R](); targetType.Kind() != reflect.Struct {
		return RelationCount{
			Name:  name,
			Alias: alias,
			Callback: func(_ EngineQuery) EngineQuery {
				return newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))
			},
		}
	}

	return RelationCount{
		Name:     name,
		Alias:    alias,
		Callback: Rel[R](fn),
	}
}

func (q Query[T]) rawQuery() EngineQuery {
	if q.query == nil {
		return newErrEngineQuery(errors.OrmInstanceNotInitialized)
	}

	return q.query
}

// Unwrap returns the underlying EngineQuery handle.
func (q Query[T]) Unwrap() EngineQuery {
	return q.boundQuery()
}

// UnwrapBuilder allows database/gorm to recognize Query[T] directly as a subquery in
// WhereIn, WhereNotIn, SelectSub, Where, and WherePivotIn without manual Unwrap() calls.
func (q Query[T]) UnwrapBuilder() EngineQuery {
	return q.boundQuery()
}

// Tx wraps the underlying session/transaction handle as a multi-model *Tx.
func (q Query[T]) Tx() *Tx {
	return NewTx(q.rawQuery())
}

// Clone returns an independent copy of this Query[T] when the underlying EngineQuery supports QueryWithClone,
// preserving any RelationQuery wrapper so per-parent relation semantics survive cloning.
func (q Query[T]) Clone() Query[T] {
	raw := q.rawQuery()
	if cloner, ok := raw.(QueryWithClone); ok {
		return q.withQuery(cloner.Clone())
	}
	if unwrapper, ok := raw.(interface{ UnwrapBuilder() EngineQuery }); ok {
		if inner := unwrapper.UnwrapBuilder(); inner != nil {
			if cloner, ok := inner.(QueryWithClone); ok {
				return q.withQuery(cloner.Clone())
			}
		}
	}

	return q
}

func (q Query[T]) cloneRaw() EngineQuery {
	raw := q.rawQuery()
	if ic, ok := raw.(interface{ InternalClone() EngineQuery }); ok {
		return ic.InternalClone()
	}
	if unwrapper, ok := raw.(interface{ UnwrapBuilder() EngineQuery }); ok {
		if inner := unwrapper.UnwrapBuilder(); inner != nil {
			if ic, ok := inner.(interface{ InternalClone() EngineQuery }); ok {
				if rel, isRel := raw.(RelationQuery); isRel {
					return rewrapRelationQuery(rel, ic.InternalClone())
				}
				return ic.InternalClone()
			}
			if cloner, ok := inner.(QueryWithClone); ok {
				if rel, isRel := raw.(RelationQuery); isRel {
					return rewrapRelationQuery(rel, cloner.Clone())
				}
				return cloner.Clone()
			}
		}
	}
	if cloner, ok := raw.(QueryWithClone); ok {
		return cloner.Clone()
	}

	return raw
}

func adaptAfterQueryItems[T any](dest any) ([]*T, bool) {
	switch typed := dest.(type) {
	case *T:
		if typed == nil {
			return nil, false
		}
		return []*T{typed}, true
	case *[]T:
		if typed == nil {
			return nil, false
		}
		items := make([]*T, len(*typed))
		for i := range *typed {
			items[i] = &(*typed)[i]
		}
		return items, true
	case *[]*T:
		if typed == nil {
			return nil, false
		}
		return *typed, true
	case []*T:
		return typed, true
	default:
		return nil, false
	}
}

// WithContext returns a copy of this Query[T] bound to ctx.
func (q Query[T]) WithContext(ctx context.Context) Query[T] {
	raw := q.rawQuery()
	if qwc, ok := raw.(QueryWithContext); ok {
		return q.withQuery(qwc.WithContext(ctx))
	}
	if unwrapper, ok := raw.(interface{ UnwrapBuilder() EngineQuery }); ok {
		if inner := unwrapper.UnwrapBuilder(); inner != nil {
			if qwc, ok := inner.(QueryWithContext); ok {
				return q.withQuery(qwc.WithContext(ctx))
			}
		}
	}

	return q
}

// Observe returns an isolated copy of Query[T] with observer registered for model T, leaving q untouched.
func (q Query[T]) Observe(observer Observer) Query[T] {
	if observer == nil {
		return q
	}
	next := q.cloneRaw()
	if qwo, ok := next.(QueryWithObserver); ok {
		qwo.Observe(new(T), observer)
		return q.withQuery(next)
	}
	if unwrapper, ok := next.(interface{ UnwrapBuilder() EngineQuery }); ok {
		if inner, ok := unwrapper.UnwrapBuilder().(QueryWithObserver); ok {
			inner.Observe(new(T), observer)
			return q.withQuery(next)
		}
	}

	return q
}

func (q Query[T]) withQuery(next EngineQuery) Query[T] {
	if isNilValue(next) {
		return q
	}
	if _, isRel := next.(RelationQuery); !isRel && q.query != nil {
		if rel, ok := q.query.(RelationQuery); ok {
			return Query[T]{query: rewrapRelationQuery(rel, next), targetBind: q.targetBind}
		}
		if rewrapper, ok := q.query.(interface {
			WithBuilder(EngineQuery) RelationQuery
		}); ok {
			if wrapped := rewrapper.WithBuilder(next); wrapped != nil {
				return Query[T]{query: wrapped, targetBind: q.targetBind}
			}
		}
	}

	return Query[T]{query: next, targetBind: q.targetBind}
}

func (q Query[T]) boundQuery() EngineQuery {
	raw := q.rawQuery()
	if !q.targetBind {
		return raw
	}
	if cloner, ok := raw.(QueryWithClone); ok {
		return cloner.Clone().Model(new(T))
	}

	return raw.Model(new(T))
}

type dynamicModelQuery interface {
	initSubquery(inner EngineQuery, targetBind bool)
	modelElemType() reflect.Type
	Unwrap() EngineQuery
}

var (
	dynamicModelQueryType = reflect.TypeFor[dynamicModelQuery]()
	stringType            = reflect.TypeFor[string]()
)

func (q *Query[T]) initSubquery(inner EngineQuery, _ bool) {
	*q = FromQuery[T](inner)
}

func (*Query[T]) modelElemType() reflect.Type {
	return reflect.TypeFor[T]()
}

func isModelQueryType(t reflect.Type) bool {
	return t.Kind() == reflect.Struct && reflect.PointerTo(t).Implements(dynamicModelQueryType)
}

func modelQueryElemType(t reflect.Type) reflect.Type {
	return reflect.Zero(reflect.PointerTo(t)).Interface().(dynamicModelQuery).modelElemType()
}

func adaptModelWhereArg[T any](value any, targetBind bool) any {
	adapted, _ := adaptModelWhereValue[T](value, targetBind)
	return adapted
}

func adaptModelWhereArgs[T any](args []any, targetBind bool) []any {
	if len(args) == 0 {
		return args
	}
	adapted, changed := adaptModelWhereSlice[T](args, targetBind)
	if !changed {
		return args
	}
	return adapted
}

func adaptModelWhereSlice[T any](items []any, targetBind bool) ([]any, bool) {
	var cloned []any
	for i, elem := range items {
		adaptedElem, elemChanged := adaptModelWhereValue[T](elem, targetBind)
		if elemChanged {
			if cloned == nil {
				cloned = make([]any, len(items))
				copy(cloned, items[:i])
			}
			cloned[i] = adaptedElem
		} else if cloned != nil {
			cloned[i] = elem
		}
	}
	if cloned != nil {
		return cloned, true
	}
	return items, false
}

func adaptModelWhereValue[T any](value any, targetBind bool) (any, bool) {
	switch v := value.(type) {
	case func(Query[T]) Query[T]:
		if v == nil {
			return (func(EngineQuery) EngineQuery)(nil), true
		}
		return func(inner EngineQuery) EngineQuery {
			if gm, ok := inner.(interface{ GetModel() any }); ok && gm.GetModel() == nil {
				return v(FromQuery[T](inner)).Unwrap()
			}
			return v(Query[T]{query: inner, targetBind: targetBind}).rawQuery()
		}, true
	case func(Query[T]):
		if v == nil {
			return (func(EngineQuery))(nil), true
		}
		return func(inner EngineQuery) EngineQuery {
			if gm, ok := inner.(interface{ GetModel() any }); ok && gm.GetModel() == nil {
				sub := FromQuery[T](inner)
				v(sub)
				return sub.Unwrap()
			}
			sub := Query[T]{query: inner, targetBind: targetBind}
			v(sub)
			return sub.rawQuery()
		}, true
	case []any:
		return adaptModelWhereSlice[T](v, targetBind)
	case [][]any:
		var cloned [][]any
		for i, row := range v {
			adaptedRow, rowChanged := adaptModelWhereSlice[T](row, targetBind)
			if rowChanged {
				if cloned == nil {
					cloned = make([][]any, len(v))
					copy(cloned, v[:i])
				}
				cloned[i] = adaptedRow
			} else if cloned != nil {
				cloned[i] = row
			}
		}
		if cloned != nil {
			return cloned, true
		}
		return v, false
	case map[string]any:
		var cloned map[string]any
		for k, elem := range v {
			adaptedElem, elemChanged := adaptModelWhereValue[T](elem, targetBind)
			if elemChanged {
				if cloned == nil {
					cloned = make(map[string]any, len(v))
					for origK, origV := range v {
						cloned[origK] = origV
					}
				}
				cloned[k] = adaptedElem
			}
		}
		if cloned != nil {
			return cloned, true
		}
		return v, false
	default:
		if value != nil {
			rv := reflect.ValueOf(value)
			if rv.Kind() == reflect.Func {
				rt := rv.Type()
				if rt.NumIn() == 1 && isModelQueryType(rt.In(0)) {
					switch rt.NumOut() {
					case 1:
						if rt.Out(0) == rt.In(0) {
							if rv.IsNil() {
								return (func(EngineQuery) EngineQuery)(nil), true
							}
							inType := rt.In(0)
							if elemType := modelQueryElemType(inType); elemType.Kind() != reflect.Struct {
								return func(_ EngineQuery) EngineQuery {
									return newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(elemType.String()))
								}, true
							}
							return func(inner EngineQuery) EngineQuery {
								ptr := reflect.New(inType)
								ptr.Interface().(dynamicModelQuery).initSubquery(inner, targetBind)
								out := rv.Call([]reflect.Value{ptr.Elem()})[0]
								return out.Interface().(interface{ Unwrap() EngineQuery }).Unwrap()
							}, true
						}
					case 0:
						if rv.IsNil() {
							return (func(EngineQuery))(nil), true
						}
						inType := rt.In(0)
						if elemType := modelQueryElemType(inType); elemType.Kind() != reflect.Struct {
							return func(_ EngineQuery) EngineQuery {
								return newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(elemType.String()))
							}, true
						}
						return func(inner EngineQuery) EngineQuery {
							ptr := reflect.New(inType)
							ptr.Interface().(dynamicModelQuery).initSubquery(inner, targetBind)
							rv.Call([]reflect.Value{ptr.Elem()})
							return ptr.Elem().Interface().(interface{ Unwrap() EngineQuery }).Unwrap()
						}, true
					}
				}
			}
		}
		return value, false
	}
}

func adaptWhereRelationColumn(column any) any {
	adapted, changed := adaptRelationValue(column)
	if changed && adapted == nil && column != nil {
		return (RelationCallback)(nil)
	}
	return adapted
}

func adaptRelationArgs(args []any) []any {
	if len(args) == 0 {
		return args
	}
	adapted, changed := adaptRelationSlice(args)
	if !changed {
		return args
	}
	return adapted
}

func adaptRelationMap(relations map[string]any) map[string]any {
	if len(relations) == 0 {
		return relations
	}
	adapted, changed := adaptRelationStringMap(relations)
	if !changed {
		return relations
	}
	return adapted
}

func adaptRelationSlice(items []any) ([]any, bool) {
	var cloned []any
	for i, elem := range items {
		adaptedElem, elemChanged := adaptRelationValue(elem)
		if elemChanged {
			if cloned == nil {
				cloned = make([]any, len(items))
				copy(cloned, items[:i])
			}
			cloned[i] = adaptedElem
		} else if cloned != nil {
			cloned[i] = elem
		}
	}
	if cloned != nil {
		return cloned, true
	}
	return items, false
}

func adaptRelationStringMap(items map[string]any) (map[string]any, bool) {
	var cloned map[string]any
	for k, elem := range items {
		adaptedElem, elemChanged := adaptRelationValue(elem)
		if elemChanged {
			if cloned == nil {
				cloned = make(map[string]any, len(items))
				for origK, origV := range items {
					cloned[origK] = origV
				}
			}
			cloned[k] = adaptedElem
		}
	}
	if cloned != nil {
		return cloned, true
	}
	return items, false
}

func isTypedRelationFuncType(rt reflect.Type) bool {
	if rt.Kind() != reflect.Func || rt.NumIn() != 1 || !isModelQueryType(rt.In(0)) {
		return false
	}
	return rt.NumOut() == 0 || (rt.NumOut() == 1 && rt.Out(0) == rt.In(0))
}

func adaptTypedRelationFunc(rv reflect.Value) (RelationCallback, bool) {
	rt := rv.Type()
	if !isTypedRelationFuncType(rt) {
		return nil, false
	}
	if rv.IsNil() {
		return nil, true
	}
	inType := rt.In(0)
	if elemType := modelQueryElemType(inType); elemType.Kind() != reflect.Struct {
		return func(_ EngineQuery) EngineQuery {
			return newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(elemType.String()))
		}, true
	}
	if rt.NumOut() == 1 {
		return func(inner EngineQuery) EngineQuery {
			ptr := reflect.New(inType)
			ptr.Interface().(dynamicModelQuery).initSubquery(inner, false)
			out := rv.Call([]reflect.Value{ptr.Elem()})[0]
			return out.Interface().(interface{ Unwrap() EngineQuery }).Unwrap()
		}, true
	}
	return func(inner EngineQuery) EngineQuery {
		ptr := reflect.New(inType)
		ptr.Interface().(dynamicModelQuery).initSubquery(inner, false)
		rv.Call([]reflect.Value{ptr.Elem()})
		return ptr.Elem().Interface().(interface{ Unwrap() EngineQuery }).Unwrap()
	}, true
}

func adaptTypedMorphRelationFunc(rv reflect.Value) (MorphRelationCallback, bool) {
	rt := rv.Type()
	if rt.Kind() != reflect.Func || rt.NumIn() != 2 || !isModelQueryType(rt.In(0)) || rt.In(1) != stringType {
		return nil, false
	}
	if rt.NumOut() != 0 && (rt.NumOut() != 1 || rt.Out(0) != rt.In(0)) {
		return nil, false
	}
	if rv.IsNil() {
		return nil, true
	}
	inType := rt.In(0)
	if elemType := modelQueryElemType(inType); elemType.Kind() != reflect.Struct {
		return func(_ EngineQuery, _ string) EngineQuery {
			return newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(elemType.String()))
		}, true
	}
	if rt.NumOut() == 1 {
		return func(inner EngineQuery, morphType string) EngineQuery {
			ptr := reflect.New(inType)
			ptr.Interface().(dynamicModelQuery).initSubquery(inner, false)
			out := rv.Call([]reflect.Value{ptr.Elem(), reflect.ValueOf(morphType)})[0]
			return out.Interface().(interface{ Unwrap() EngineQuery }).Unwrap()
		}, true
	}
	return func(inner EngineQuery, morphType string) EngineQuery {
		ptr := reflect.New(inType)
		ptr.Interface().(dynamicModelQuery).initSubquery(inner, false)
		rv.Call([]reflect.Value{ptr.Elem(), reflect.ValueOf(morphType)})
		return ptr.Elem().Interface().(interface{ Unwrap() EngineQuery }).Unwrap()
	}, true
}

func adaptRelationValue(value any) (any, bool) {
	switch v := value.(type) {
	case nil, string, int, int64, bool, []string,
		RelationCallback, MorphRelationCallback,
		func(EngineQuery) EngineQuery, func(EngineQuery, string) EngineQuery,
		RelationCount, []RelationCount,
		map[string]RelationCallback, map[string]func(EngineQuery) EngineQuery, map[string][]string:
		return value, false
	case []any:
		return adaptRelationSlice(v)
	case [][]any:
		var cloned [][]any
		for i, row := range v {
			adaptedRow, rowChanged := adaptRelationSlice(row)
			if rowChanged {
				if cloned == nil {
					cloned = make([][]any, len(v))
					copy(cloned, v[:i])
				}
				cloned[i] = adaptedRow
			} else if cloned != nil {
				cloned[i] = row
			}
		}
		if cloned != nil {
			return cloned, true
		}
		return v, false
	case map[string]any:
		return adaptRelationStringMap(v)
	case map[string][]any:
		var cloned map[string][]any
		for k, elem := range v {
			adaptedElem, elemChanged := adaptRelationSlice(elem)
			if elemChanged {
				if cloned == nil {
					cloned = make(map[string][]any, len(v))
					for origK, origV := range v {
						cloned[origK] = origV
					}
				}
				cloned[k] = adaptedElem
			}
		}
		if cloned != nil {
			return cloned, true
		}
		return v, false
	default:
		rv := reflect.ValueOf(value)
		switch rv.Kind() {
		case reflect.Func:
			if cb, ok := adaptTypedRelationFunc(rv); ok {
				if cb == nil {
					return nil, true
				}
				return cb, true
			}
			if mcb, ok := adaptTypedMorphRelationFunc(rv); ok {
				if mcb == nil {
					return nil, true
				}
				return mcb, true
			}
		case reflect.Map:
			rt := rv.Type()
			if rt.Key().Kind() == reflect.String && isTypedRelationFuncType(rt.Elem()) {
				if rv.IsNil() {
					return (map[string]RelationCallback)(nil), true
				}
				out := make(map[string]RelationCallback, rv.Len())
				iter := rv.MapRange()
				for iter.Next() {
					cb, _ := adaptTypedRelationFunc(iter.Value())
					out[iter.Key().String()] = cb
				}
				return out, true
			}
		}
		return value, false
	}
}

func rowPresenceTarget(q EngineQuery) any {
	if unwrapper, ok := q.(interface{ UnwrapBuilder() EngineQuery }); ok {
		if inner := unwrapper.UnwrapBuilder(); inner != nil {
			return inner
		}
	}

	return q
}

// --- Connection, Context & Transactions ---------------------------------------------------------

func (q Query[T]) Context() context.Context {
	return q.rawQuery().Context()
}

func (q Query[T]) DB() (*sql.DB, error) {
	return q.rawQuery().DB()
}

func (q Query[T]) Driver() string {
	return q.rawQuery().Driver()
}

func (q Query[T]) BeginTransaction() (Query[T], error) {
	tx, err := q.rawQuery().BeginTransaction()
	if err != nil {
		return Query[T]{}, err
	}

	return FromQuery[T](tx), nil
}

func (q Query[T]) Commit() error {
	return q.rawQuery().Commit()
}

func (q Query[T]) Rollback() error {
	return q.rawQuery().Rollback()
}

func (q Query[T]) InTransaction() bool {
	return q.rawQuery().InTransaction()
}

// --- Single-Row Reads ---------------------------------------------------------------------------

// First retrieves the first matching record, returning (nil, nil) when no row matches.
func (q Query[T]) First() (*T, error) {
	raw := q.rawQuery()
	var dest T
	if finder, ok := raw.(interface{ FirstFound(dest any) (bool, error) }); ok {
		found, err := finder.FirstFound(&dest)
		if err != nil || !found {
			return nil, err
		}
		return &dest, nil
	}
	if finder, ok := rowPresenceTarget(raw).(interface{ FirstFound(dest any) (bool, error) }); ok {
		found, err := finder.FirstFound(&dest)
		if err != nil || !found {
			return nil, err
		}
		return &dest, nil
	}

	return finalizeSingleRowFallback(&dest, raw.First(&dest))
}

// FirstOr retrieves the first matching record or invokes callback when no row matches.
func (q Query[T]) FirstOr(callback func() (*T, error)) (*T, error) {
	var (
		dest     T
		fallback *T
		missed   bool
	)
	err := q.rawQuery().FirstOr(&dest, func() error {
		missed = true
		if callback == nil {
			return nil
		}
		var cbErr error
		fallback, cbErr = callback()
		return cbErr
	})
	if err != nil {
		return nil, err
	}
	if missed {
		return fallback, nil
	}

	return &dest, nil
}

// FirstOrFail retrieves the first matching record or returns an error when no row matches.
func (q Query[T]) FirstOrFail() (*T, error) {
	var dest T
	if err := q.rawQuery().FirstOrFail(&dest); err != nil {
		return nil, err
	}

	return &dest, nil
}

// Sole retrieves the single matching record, returning an error if zero or multiple rows match.
func (q Query[T]) Sole() (*T, error) {
	var dest T
	if err := q.rawQuery().Sole(&dest); err != nil {
		return nil, err
	}

	return &dest, nil
}

// Find retrieves a single matching record by primary key or conditions, returning (nil, nil) when no row matches.
func (q Query[T]) Find(conds ...any) (*T, error) {
	raw := q.rawQuery()
	var dest T
	if finder, ok := raw.(interface {
		FindFound(dest any, conds ...any) (bool, error)
	}); ok {
		found, err := finder.FindFound(&dest, conds...)
		if err != nil || !found {
			return nil, err
		}
		return &dest, nil
	}
	if finder, ok := rowPresenceTarget(raw).(interface {
		FindFound(dest any, conds ...any) (bool, error)
	}); ok {
		found, err := finder.FindFound(&dest, conds...)
		if err != nil || !found {
			return nil, err
		}
		return &dest, nil
	}

	return finalizeSingleRowFallback(&dest, raw.Find(&dest, conds...))
}

// FindOr retrieves the record matching id or invokes callback when no row matches.
func (q Query[T]) FindOr(id any, callback func() (*T, error)) (*T, error) {
	var (
		dest     T
		fallback *T
		missed   bool
	)
	err := q.rawQuery().FindOr(&dest, id, func() error {
		missed = true
		if callback == nil {
			return nil
		}
		var cbErr error
		fallback, cbErr = callback()
		return cbErr
	})
	if err != nil {
		return nil, err
	}
	if missed {
		return fallback, nil
	}

	return &dest, nil
}

// FindOrFail retrieves the record matching conds or returns an error when no row matches.
func (q Query[T]) FindOrFail(conds ...any) (*T, error) {
	var dest T
	if err := q.rawQuery().FindOrFail(&dest, conds...); err != nil {
		return nil, err
	}

	return &dest, nil
}

// Fresh re-reads model from the database into a new *T instance without global scopes,
// returning (nil, nil) when model carries no key or no longer exists in the database.
func (q Query[T]) Fresh(model *T, with ...string) (*T, error) {
	raw := q.rawQuery()
	var dest T
	if finder, ok := raw.(interface {
		FreshFound(model any, dest any, with ...string) (bool, error)
	}); ok {
		found, err := finder.FreshFound(model, &dest, with...)
		if err != nil || !found {
			return nil, err
		}
		return &dest, nil
	}
	if finder, ok := rowPresenceTarget(raw).(interface {
		FreshFound(model any, dest any, with ...string) (bool, error)
	}); ok {
		found, err := finder.FreshFound(model, &dest, with...)
		if err != nil || !found {
			return nil, err
		}
		return &dest, nil
	}

	return finalizeSingleRowFallback(&dest, raw.Fresh(model, &dest, with...))
}

// Refresh re-reads model's row in place and reloads already-loaded relations.
func (q Query[T]) Refresh(model *T) error {
	return q.rawQuery().Refresh(model)
}

// --- Collection & Paginated Reads ---------------------------------------------------------------

// Get retrieves all matching rows as a typed slice.
func (q Query[T]) Get(columns ...any) ([]T, error) {
	var list []T
	if err := q.rawQuery().Get(&list, columns...); err != nil {
		return nil, err
	}

	return list, nil
}

// FindMany retrieves all rows whose primary key is in ids.
func (q Query[T]) FindMany(ids []any, columns ...any) ([]T, error) {
	var list []T
	if err := q.rawQuery().FindMany(&list, ids, columns...); err != nil {
		return nil, err
	}

	return list, nil
}

// FindManyOr retrieves all rows whose primary key is in ids, or invokes callback when any unique id is missing.
func (q Query[T]) FindManyOr(ids []any, callback func() ([]T, error)) ([]T, error) {
	var (
		list     []T
		fallback []T
		missed   bool
	)
	err := q.rawQuery().FindOr(&list, ids, func() error {
		missed = true
		if callback == nil {
			return nil
		}
		var cbErr error
		fallback, cbErr = callback()
		return cbErr
	})
	if err != nil {
		return nil, err
	}
	if missed {
		return fallback, nil
	}

	return list, nil
}

// FindManyOrFail retrieves all rows whose primary key is in ids, returning an error if any unique id is missing.
func (q Query[T]) FindManyOrFail(ids []any) ([]T, error) {
	var list []T
	if err := q.rawQuery().FindOrFail(&list, ids); err != nil {
		return nil, err
	}

	return list, nil
}

// Paginate retrieves one offset page and the total matching row count.
func (q Query[T]) Paginate(page, limit int) ([]T, int64, error) {
	var (
		list  []T
		total int64
	)
	if err := q.rawQuery().Paginate(page, limit, &list, &total); err != nil {
		return nil, 0, err
	}

	return list, total, nil
}

// SimplePaginate retrieves one page without counting total rows, reporting whether more pages exist.
func (q Query[T]) SimplePaginate(page, limit int) ([]T, bool, error) {
	var list []T
	hasMore, err := q.rawQuery().SimplePaginate(page, limit, &list)
	if err != nil {
		return nil, false, err
	}

	return list, hasMore, nil
}

// CursorPaginate fetches a single keyset page and returns the rows alongside the cursor paginator metadata.
func (q Query[T]) CursorPaginate(perPage int, cursor string) ([]T, db.CursorPaginator, error) {
	var list []T
	paginator, err := q.rawQuery().CursorPaginate(perPage, cursor, &list)
	if err != nil {
		return nil, db.CursorPaginator{}, err
	}

	return list, paginator, nil
}

// --- Chunking & Streaming -----------------------------------------------------------------------

func (q Query[T]) Chunk(size uint64, callback func(items []T, page int) error) error {
	var pageItems []T
	return q.rawQuery().Chunk(size, &pageItems, func(page int) error {
		items := pageItems
		pageItems = nil
		return callback(items, page)
	})
}

func (q Query[T]) ChunkById(size uint64, callback func(items []T, page int) error, column ...string) error {
	var pageItems []T
	return q.rawQuery().ChunkById(size, &pageItems, func(page int) error {
		items := pageItems
		pageItems = nil
		return callback(items, page)
	}, column...)
}

func (q Query[T]) ChunkByIdDesc(size uint64, callback func(items []T, page int) error, column ...string) error {
	var pageItems []T
	return q.rawQuery().ChunkByIdDesc(size, &pageItems, func(page int) error {
		items := pageItems
		pageItems = nil
		return callback(items, page)
	}, column...)
}

func (q Query[T]) Each(callback func(item *T, index int) error) error {
	var item T
	return q.rawQuery().Each(&item, func(index int) error {
		current := item
		var zero T
		item = zero
		return callback(&current, index)
	})
}

func (q Query[T]) EachById(size uint64, callback func(item *T, index int) error, column ...string) error {
	var item T
	return q.rawQuery().EachById(size, &item, func(index int) error {
		current := item
		var zero T
		item = zero
		return callback(&current, index)
	}, column...)
}

func (q Query[T]) Lazy(callback func(item *T, index int) error, chunkSize ...uint64) error {
	var item T
	return q.rawQuery().Lazy(&item, func(index int) error {
		current := item
		var zero T
		item = zero
		return callback(&current, index)
	}, chunkSize...)
}

func (q Query[T]) LazyById(chunkSize uint64, callback func(item *T, index int) error, column ...string) error {
	var item T
	return q.rawQuery().LazyById(chunkSize, &item, func(index int) error {
		current := item
		var zero T
		item = zero
		return callback(&current, index)
	}, column...)
}

func (q Query[T]) LazyByIdDesc(chunkSize uint64, callback func(item *T, index int) error, column ...string) error {
	var item T
	return q.rawQuery().LazyByIdDesc(chunkSize, &item, func(index int) error {
		current := item
		var zero T
		item = zero
		return callback(&current, index)
	}, column...)
}

func (q Query[T]) Cursor() chan db.Row {
	return q.boundQuery().Cursor()
}

// --- Writes & Find-or-Create --------------------------------------------------------------------

func (q Query[T]) Create(value *T) error {
	return q.rawQuery().Create(value)
}

func (q Query[T]) CreateMany(values []T) error {
	return q.rawQuery().Create(&values)
}

func (q Query[T]) CreatePtrs(values []*T) error {
	return q.rawQuery().Create(&values)
}

func (q Query[T]) Save(value *T) error {
	return q.rawQuery().Save(value)
}

func (q Query[T]) SaveQuietly(value *T) error {
	return q.rawQuery().SaveQuietly(value)
}

func (q Query[T]) Make(attributes ...any) (*T, error) {
	var dest T
	if err := q.rawQuery().Make(&dest, attributes...); err != nil {
		return nil, err
	}

	return &dest, nil
}

func (q Query[T]) FirstOrNew(attributes any, values ...any) (*T, error) {
	var dest T
	if err := q.rawQuery().FirstOrNew(&dest, attributes, values...); err != nil {
		return nil, err
	}

	return &dest, nil
}

func (q Query[T]) FirstOrCreate(conds ...any) (*T, error) {
	var dest T
	if err := q.rawQuery().FirstOrCreate(&dest, conds...); err != nil {
		return nil, err
	}

	return &dest, nil
}

func (q Query[T]) CreateOrFirst(conds ...any) (*T, error) {
	var dest T
	if err := q.rawQuery().CreateOrFirst(&dest, conds...); err != nil {
		return nil, err
	}

	return &dest, nil
}

func (q Query[T]) UpdateOrCreate(attributes any, values any) (*T, error) {
	var dest T
	if err := q.rawQuery().UpdateOrCreate(&dest, attributes, values); err != nil {
		return nil, err
	}

	return &dest, nil
}

func (q Query[T]) IncrementOrCreate(attributes any, args ...any) (*T, error) {
	var dest T
	if err := q.rawQuery().IncrementOrCreate(&dest, attributes, args...); err != nil {
		return nil, err
	}

	return &dest, nil
}

func (q Query[T]) FillAndInsert(values any) (*db.Result, error) {
	return q.boundQuery().FillAndInsert(values)
}

func (q Query[T]) FillAndInsertOrIgnore(values any) (*db.Result, error) {
	return q.boundQuery().FillAndInsertOrIgnore(values)
}

func (q Query[T]) FillAndInsertGetId(values any, sequence ...string) (int64, error) {
	return q.boundQuery().FillAndInsertGetId(values, sequence...)
}

func (q Query[T]) Upsert(values any, uniqueBy []string, update ...any) (*db.Result, error) {
	return q.boundQuery().Upsert(values, uniqueBy, update...)
}

func (q Query[T]) Update(column any, value ...any) (*db.Result, error) {
	return q.boundQuery().Update(column, value...)
}

func (q Query[T]) Delete(models ...*T) (*db.Result, error) {
	if len(models) > 0 {
		args := make([]any, len(models))
		for i, m := range models {
			args[i] = m
		}
		return q.rawQuery().Delete(args...)
	}

	return q.boundQuery().Delete()
}

func (q Query[T]) Destroy(ids ...any) (int64, error) {
	return q.boundQuery().Destroy(ids...)
}

func (q Query[T]) ForceDelete(models ...*T) (*db.Result, error) {
	if len(models) > 0 {
		args := make([]any, len(models))
		for i, m := range models {
			args[i] = m
		}
		return q.rawQuery().ForceDelete(args...)
	}

	return q.boundQuery().ForceDelete()
}

func (q Query[T]) Restore(models ...*T) (*db.Result, error) {
	if len(models) > 0 {
		args := make([]any, len(models))
		for i, m := range models {
			args[i] = m
		}
		return q.rawQuery().Restore(args...)
	}

	return q.boundQuery().Restore()
}

func (q Query[T]) Increment(column string, args ...any) (*db.Result, error) {
	return q.boundQuery().Increment(column, args...)
}

func (q Query[T]) Decrement(column string, args ...any) (*db.Result, error) {
	return q.boundQuery().Decrement(column, args...)
}

func (q Query[T]) Touch(column ...string) (*db.Result, error) {
	return q.boundQuery().Touch(column...)
}

// --- Aggregates, Projections & Raw Execution (Including Go 1.27 Generic Methods) ---------------

func (q Query[T]) Count() (int64, error) {
	return q.boundQuery().Count()
}

func (q Query[T]) GetCountForPagination(columns ...string) (int64, error) {
	return q.boundQuery().GetCountForPagination(columns...)
}

func (q Query[T]) Exists() (bool, error) {
	return q.boundQuery().Exists()
}

func (q Query[T]) Pluck(column string, dest any, key ...string) error {
	return q.boundQuery().Pluck(column, dest, key...)
}

// PluckValues plucks a single column as a strongly-typed slice []V.
func (q Query[T]) PluckValues[V any](column string) ([]V, error) {
	var values []V
	if err := q.Pluck(column, &values); err != nil {
		return nil, err
	}

	return values, nil
}

// PluckMap plucks column keyed by key as a strongly-typed map[K]V.
func (q Query[T]) PluckMap[K comparable, V any](column, key string) (map[K]V, error) {
	var values map[K]V
	if err := q.Pluck(column, &values, key); err != nil {
		return nil, err
	}

	return values, nil
}

func (q Query[T]) Value(column string, dest any) error {
	return q.boundQuery().Value(column, dest)
}

// ValueOf retrieves a single column of the first matching row as V, reporting found=false when no row matches.
func (q Query[T]) ValueOf[V any](column string) (V, bool, error) {
	var val V
	bound := q.boundQuery()
	if finder, ok := bound.(interface {
		ValueFound(column string, dest any) (bool, error)
	}); ok {
		found, err := finder.ValueFound(column, &val)
		return val, found, err
	}
	if finder, ok := rowPresenceTarget(bound).(interface {
		ValueFound(column string, dest any) (bool, error)
	}); ok {
		found, err := finder.ValueFound(column, &val)
		return val, found, err
	}
	if err := bound.Value(column, &val); err != nil {
		if stderrors.Is(err, sql.ErrNoRows) {
			return val, false, nil
		}
		return val, false, err
	}
	if reflect.ValueOf(&val).Elem().IsZero() {
		return val, false, nil
	}

	return val, true, nil
}

func (q Query[T]) ValueOrFail(column string, dest any) error {
	return q.boundQuery().ValueOrFail(column, dest)
}

// ValueOrFailOf retrieves a single column of the first matching row as V, returning an error when no row matches.
func (q Query[T]) ValueOrFailOf[V any](column string) (V, error) {
	var val V
	err := q.ValueOrFail(column, &val)
	return val, err
}

func (q Query[T]) Sum(column string, dest any) error {
	return q.boundQuery().Sum(column, dest)
}

func (q Query[T]) Avg(column string, dest any) error {
	return q.boundQuery().Avg(column, dest)
}

func (q Query[T]) Min(column string, dest any) error {
	return q.boundQuery().Min(column, dest)
}

func (q Query[T]) Max(column string, dest any) error {
	return q.boundQuery().Max(column, dest)
}

func (q Query[T]) Scan(dest any) error {
	return q.boundQuery().Scan(dest)
}

func (q Query[T]) Exec(sql string, values ...any) (*db.Result, error) {
	return q.rawQuery().Exec(sql, values...)
}

// --- Post-Load Relationship Helpers & RelationResolver ------------------------------------------

func (q Query[T]) Related(parent any, name string) RelationQuery {
	return q.rawQuery().Related(parent, name)
}

// RelatedTo resolves parent.name as a strongly-typed ModelRelationQuery[R].
func (q Query[T]) RelatedTo[R any](parent any, name string) ModelRelationQuery[R] {
	return RelatedOf[R](q.rawQuery(), parent, name)
}

func (q Query[T]) Load(model *T, relation string, args ...any) error {
	return q.rawQuery().Load(model, relation, adaptRelationArgs(args)...)
}

func (q Query[T]) LoadMany(models *[]T, relation string, args ...any) error {
	return q.rawQuery().Load(models, relation, adaptRelationArgs(args)...)
}

func (q Query[T]) LoadMissing(model *T, relation string, args ...any) error {
	return q.rawQuery().LoadMissing(model, relation, adaptRelationArgs(args)...)
}

func (q Query[T]) LoadMissingMany(models *[]T, relation string, args ...any) error {
	return q.rawQuery().LoadMissing(models, relation, adaptRelationArgs(args)...)
}

func (q Query[T]) LoadMorph(model *T, relation string, relations map[string]any) error {
	return q.rawQuery().LoadMorph(model, relation, adaptRelationMap(relations))
}

func (q Query[T]) LoadMorphMany(models *[]T, relation string, relations map[string]any) error {
	return q.rawQuery().LoadMorph(models, relation, adaptRelationMap(relations))
}

func (q Query[T]) LoadMorphCount(model *T, relation string, relations map[string]any) error {
	return q.rawQuery().LoadMorphCount(model, relation, adaptRelationMap(relations))
}

func (q Query[T]) LoadMorphCountMany(models *[]T, relation string, relations map[string]any) error {
	return q.rawQuery().LoadMorphCount(models, relation, adaptRelationMap(relations))
}

// --- Fluent Query Builder Clauses ---------------------------------------------------------------

func (q Query[T]) Model(model *T) Query[T] {
	return Query[T]{query: q.rawQuery().Model(model), targetBind: false}
}

func (q Query[T]) Table(name any, args ...any) Query[T] {
	if !q.targetBind {
		return q.withQuery(q.rawQuery().Table(name, args...))
	}

	return Query[T]{query: q.rawQuery().Table(name, args...), targetBind: false}
}

func (q Query[T]) Distinct(columns ...string) Query[T] {
	return q.withQuery(q.rawQuery().Distinct(columns...))
}

func (q Query[T]) Select(columns ...string) Query[T] {
	return q.withQuery(q.rawQuery().Select(columns...))
}

func (q Query[T]) SelectRaw(query any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().SelectRaw(query, args...))
}

func (q Query[T]) SelectSub(query any, as string) Query[T] {
	return q.withQuery(q.rawQuery().SelectSub(adaptModelWhereArg[T](query, q.targetBind), as))
}

func (q Query[T]) Omit(columns ...string) Query[T] {
	return q.withQuery(q.rawQuery().Omit(columns...))
}

func (q Query[T]) WithZero(columns ...string) Query[T] {
	return q.withQuery(q.rawQuery().WithZero(columns...))
}

func (q Query[T]) Raw(sql string, values ...any) Query[T] {
	return q.withQuery(q.rawQuery().Raw(sql, values...))
}

func (q Query[T]) Where(query any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().Where(adaptModelWhereArg[T](query, q.targetBind), adaptModelWhereArgs[T](args, q.targetBind)...))
}

func (q Query[T]) OrWhere(query any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhere(adaptModelWhereArg[T](query, q.targetBind), adaptModelWhereArgs[T](args, q.targetBind)...))
}

func (q Query[T]) WhereNot(query any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WhereNot(adaptModelWhereArg[T](query, q.targetBind), adaptModelWhereArgs[T](args, q.targetBind)...))
}

func (q Query[T]) OrWhereNot(query any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereNot(adaptModelWhereArg[T](query, q.targetBind), adaptModelWhereArgs[T](args, q.targetBind)...))
}

func (q Query[T]) WhereRaw(query string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WhereRaw(query, args...))
}

func (q Query[T]) OrWhereRaw(query string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereRaw(query, args...))
}

func (q Query[T]) WhereBetween(column string, x, y any) Query[T] {
	return q.withQuery(q.rawQuery().WhereBetween(column, x, y))
}

func (q Query[T]) OrWhereBetween(column string, x, y any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereBetween(column, x, y))
}

func (q Query[T]) WhereNotBetween(column string, x, y any) Query[T] {
	return q.withQuery(q.rawQuery().WhereNotBetween(column, x, y))
}

func (q Query[T]) OrWhereNotBetween(column string, x, y any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereNotBetween(column, x, y))
}

func (q Query[T]) WhereColumn(column1 string, column2 ...string) Query[T] {
	return q.withQuery(q.rawQuery().WhereColumn(column1, column2...))
}

func (q Query[T]) OrWhereColumn(column1 string, column2 ...string) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereColumn(column1, column2...))
}

func (q Query[T]) WhereIn(column any, values any) Query[T] {
	return q.withQuery(q.rawQuery().WhereIn(column, adaptModelWhereArg[T](values, q.targetBind)))
}

func (q Query[T]) OrWhereIn(column any, values any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereIn(column, adaptModelWhereArg[T](values, q.targetBind)))
}

func (q Query[T]) WhereNotIn(column any, values any) Query[T] {
	return q.withQuery(q.rawQuery().WhereNotIn(column, adaptModelWhereArg[T](values, q.targetBind)))
}

func (q Query[T]) OrWhereNotIn(column any, values any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereNotIn(column, adaptModelWhereArg[T](values, q.targetBind)))
}

func (q Query[T]) WhereNull(column string) Query[T] {
	return q.withQuery(q.rawQuery().WhereNull(column))
}

func (q Query[T]) OrWhereNull(column string) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereNull(column))
}

func (q Query[T]) WhereNotNull(column string) Query[T] {
	return q.withQuery(q.rawQuery().WhereNotNull(column))
}

func (q Query[T]) WhereAll(columns []string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WhereAll(columns, adaptModelWhereArgs[T](args, q.targetBind)...))
}

func (q Query[T]) WhereAny(columns []string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WhereAny(columns, adaptModelWhereArgs[T](args, q.targetBind)...))
}

func (q Query[T]) WhereNone(columns []string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WhereNone(columns, adaptModelWhereArgs[T](args, q.targetBind)...))
}

func (q Query[T]) WhereJsonContains(column string, value any) Query[T] {
	return q.withQuery(q.rawQuery().WhereJsonContains(column, value))
}

func (q Query[T]) OrWhereJsonContains(column string, value any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereJsonContains(column, value))
}

func (q Query[T]) WhereJsonContainsKey(column string) Query[T] {
	return q.withQuery(q.rawQuery().WhereJsonContainsKey(column))
}

func (q Query[T]) OrWhereJsonContainsKey(column string) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereJsonContainsKey(column))
}

func (q Query[T]) WhereJsonDoesntContain(column string, value any) Query[T] {
	return q.withQuery(q.rawQuery().WhereJsonDoesntContain(column, value))
}

func (q Query[T]) OrWhereJsonDoesntContain(column string, value any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereJsonDoesntContain(column, value))
}

func (q Query[T]) WhereJsonDoesntContainKey(column string) Query[T] {
	return q.withQuery(q.rawQuery().WhereJsonDoesntContainKey(column))
}

func (q Query[T]) OrWhereJsonDoesntContainKey(column string) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereJsonDoesntContainKey(column))
}

func (q Query[T]) WhereJsonLength(column string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WhereJsonLength(column, args...))
}

func (q Query[T]) OrWhereJsonLength(column string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereJsonLength(column, args...))
}

func (q Query[T]) WhereKey(id any) Query[T] {
	return Query[T]{query: q.boundQuery().WhereKey(id), targetBind: false}
}

func (q Query[T]) WhereKeyNot(id any) Query[T] {
	return Query[T]{query: q.boundQuery().WhereKeyNot(id), targetBind: false}
}

func (q Query[T]) Except(models any) Query[T] {
	return Query[T]{query: q.boundQuery().Except(models), targetBind: false}
}

func (q Query[T]) GroupBy(columns ...string) Query[T] {
	return q.withQuery(q.rawQuery().GroupBy(columns...))
}

func (q Query[T]) Having(query any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().Having(adaptModelWhereArg[T](query, q.targetBind), adaptModelWhereArgs[T](args, q.targetBind)...))
}

func (q Query[T]) Join(query string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().Join(query, adaptModelWhereArgs[T](args, q.targetBind)...))
}

func (q Query[T]) OrderBy(column string, direction ...string) Query[T] {
	return q.withQuery(q.rawQuery().OrderBy(column, direction...))
}

func (q Query[T]) OrderByDesc(column string) Query[T] {
	return q.withQuery(q.rawQuery().OrderByDesc(column))
}

func (q Query[T]) OrderByRaw(raw string) Query[T] {
	return q.withQuery(q.rawQuery().OrderByRaw(raw))
}

func (q Query[T]) Latest(column ...string) Query[T] {
	if len(column) == 0 && q.targetBind {
		return Query[T]{query: q.boundQuery().Latest(), targetBind: false}
	}

	return q.withQuery(q.rawQuery().Latest(column...))
}

func (q Query[T]) Oldest(column ...string) Query[T] {
	if len(column) == 0 && q.targetBind {
		return Query[T]{query: q.boundQuery().Oldest(), targetBind: false}
	}

	return q.withQuery(q.rawQuery().Oldest(column...))
}

func (q Query[T]) InRandomOrder() Query[T] {
	return q.withQuery(q.rawQuery().InRandomOrder())
}

func (q Query[T]) Limit(limit int) Query[T] {
	return q.withQuery(q.rawQuery().Limit(limit))
}

func (q Query[T]) Take(limit int) Query[T] {
	return q.withQuery(q.rawQuery().Take(limit))
}

func (q Query[T]) Offset(offset int) Query[T] {
	return q.withQuery(q.rawQuery().Offset(offset))
}

func (q Query[T]) OfMany(column, aggregate string, constraint ...func(Query[T]) Query[T]) Query[T] {
	if len(constraint) == 0 {
		return q.withQuery(q.rawQuery().OfMany(column, aggregate))
	}
	adapted := make([]func(EngineQuery) EngineQuery, 0, len(constraint))
	for _, fn := range constraint {
		if fn == nil {
			adapted = append(adapted, nil)
			continue
		}
		fnCopy := fn
		adapted = append(adapted, func(sub EngineQuery) EngineQuery {
			return fnCopy(FromQuery[T](sub)).Unwrap()
		})
	}

	return q.withQuery(q.rawQuery().OfMany(column, aggregate, adapted...))
}

func (q Query[T]) OfManyColumns(columns []OfManyColumn, constraint ...func(Query[T]) Query[T]) Query[T] {
	if len(constraint) == 0 {
		return q.withQuery(q.rawQuery().OfManyColumns(columns))
	}
	adapted := make([]func(EngineQuery) EngineQuery, 0, len(constraint))
	for _, fn := range constraint {
		if fn == nil {
			adapted = append(adapted, nil)
			continue
		}
		fnCopy := fn
		adapted = append(adapted, func(sub EngineQuery) EngineQuery {
			return fnCopy(FromQuery[T](sub)).Unwrap()
		})
	}

	return q.withQuery(q.rawQuery().OfManyColumns(columns, adapted...))
}

func (q Query[T]) LatestOfMany(column ...string) Query[T] {
	return q.withQuery(q.rawQuery().LatestOfMany(column...))
}

func (q Query[T]) OldestOfMany(column ...string) Query[T] {
	return q.withQuery(q.rawQuery().OldestOfMany(column...))
}

func (q Query[T]) LockForUpdate() Query[T] {
	return q.withQuery(q.rawQuery().LockForUpdate())
}

func (q Query[T]) SharedLock() Query[T] {
	return q.withQuery(q.rawQuery().SharedLock())
}

func (q Query[T]) UseWritePdo() Query[T] {
	return q.withQuery(q.rawQuery().UseWritePdo())
}

func (q Query[T]) WithAttributes(attributes any, args ...any) Query[T] {
	if q.targetBind {
		return Query[T]{query: q.boundQuery().WithAttributes(attributes, args...), targetBind: false}
	}

	return q.withQuery(q.rawQuery().WithAttributes(attributes, args...))
}

// WithoutEvents returns an isolated copy of Query[T] with model event firing disabled, leaving q untouched.
func (q Query[T]) WithoutEvents() Query[T] {
	return q.withQuery(q.cloneRaw().WithoutEvents())
}

// WithoutTouching returns an isolated copy of Query[T] with relationship touching disabled for all
// models, leaving q untouched.
func (q Query[T]) WithoutTouching() Query[T] {
	return q.withQuery(q.cloneRaw().WithoutTouching())
}

// WithoutTouchingOn returns an isolated copy of Query[T] with relationship touching disabled for
// the given model types (and models embedding them), leaving q untouched.
func (q Query[T]) WithoutTouchingOn(models ...any) Query[T] {
	return q.withQuery(q.cloneRaw().WithoutTouchingOn(models...))
}

// WithoutTimestamps returns an isolated copy of Query[T] with automatic timestamp stamping disabled,
// leaving q untouched.
func (q Query[T]) WithoutTimestamps() Query[T] {
	return q.withQuery(q.cloneRaw().WithoutTimestamps())
}

func (q Query[T]) UsesTimestamps() bool {
	return q.boundQuery().UsesTimestamps()
}

func (q Query[T]) WithTrashed() Query[T] {
	return q.withQuery(q.rawQuery().WithTrashed())
}

func (q Query[T]) WithoutTrashed() Query[T] {
	return q.withQuery(q.rawQuery().WithoutTrashed())
}

func (q Query[T]) OnlyTrashed() Query[T] {
	return q.withQuery(q.rawQuery().OnlyTrashed())
}

func (q Query[T]) Scopes(funcs ...func(Query[T]) Query[T]) Query[T] {
	adapted := make([]func(EngineQuery) EngineQuery, 0, len(funcs))
	for _, fn := range funcs {
		if fn == nil {
			continue
		}
		fnCopy := fn
		adapted = append(adapted, func(inner EngineQuery) EngineQuery {
			return fnCopy(q.withQuery(inner)).rawQuery()
		})
	}

	return q.withQuery(q.rawQuery().Scopes(adapted...))
}

func (q Query[T]) ApplyScope(name string, scope func(Query[T]) Query[T]) Query[T] {
	if scope == nil {
		return q.withQuery(q.rawQuery().ApplyScope(name, nil))
	}

	return q.withQuery(q.rawQuery().ApplyScope(name, func(inner EngineQuery) EngineQuery {
		return scope(q.withQuery(inner)).rawQuery()
	}))
}

func (q Query[T]) RemoveScope(name string) Query[T] {
	return q.withQuery(q.rawQuery().RemoveScope(name))
}

func (q Query[T]) RemoveScopes(names ...string) Query[T] {
	return q.withQuery(q.rawQuery().RemoveScopes(names...))
}

func (q Query[T]) RemoveAllScopes() Query[T] {
	return q.withQuery(q.rawQuery().RemoveAllScopes())
}

func (q Query[T]) RemovedScopes() []string {
	return q.rawQuery().RemovedScopes()
}

func (q Query[T]) AfterQuery(callback func(items []*T) error) Query[T] {
	if callback == nil {
		return q
	}

	return q.withQuery(q.rawQuery().AfterQuery(func(dest any) error {
		items, ok := adaptAfterQueryItems[T](dest)
		if !ok {
			return nil
		}
		return callback(items)
	}))
}

func (q Query[T]) When(condition bool, callback func(Query[T]) Query[T], falseCallback ...func(Query[T]) Query[T]) Query[T] {
	if condition && callback == nil {
		return q
	}
	if !condition && (len(falseCallback) == 0 || falseCallback[0] == nil) {
		return q
	}

	var trueCb func(EngineQuery) EngineQuery
	if callback != nil {
		trueCb = func(inner EngineQuery) EngineQuery {
			return callback(q.withQuery(inner)).rawQuery()
		}
	}
	if len(falseCallback) == 0 {
		return q.withQuery(q.rawQuery().When(condition, trueCb))
	}

	adaptedFalse := make([]func(EngineQuery) EngineQuery, 0, len(falseCallback))
	for _, fn := range falseCallback {
		if fn == nil {
			continue
		}
		fnCopy := fn
		adaptedFalse = append(adaptedFalse, func(inner EngineQuery) EngineQuery {
			return fnCopy(q.withQuery(inner)).rawQuery()
		})
	}
	if len(adaptedFalse) == 0 {
		if !condition {
			return q
		}
		return q.withQuery(q.rawQuery().When(condition, trueCb))
	}

	return q.withQuery(q.rawQuery().When(condition, trueCb, adaptedFalse...))
}

// --- Eager Loading & Relationship Existence Chainers (Including Go 1.27 Generic Methods) --------

func (q Query[T]) With(args ...any) Query[T] {
	return q.withQuery(q.rawQuery().With(adaptRelationArgs(args)...))
}

// WithRel eager-loads relation using an optional strongly-typed Query[R] constraint callback,
// preserving RelationQuery semantics (including per-parent Limit/Take GroupLimit and OfMany).
func (q Query[T]) WithRel[R any](relation string, fn ...func(Query[R]) Query[R]) Query[T] {
	if targetType := reflect.TypeFor[R](); targetType.Kind() != reflect.Struct {
		return Query[T]{query: newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))}
	}
	if len(fn) == 0 || fn[0] == nil {
		return q.With(relation)
	}

	return q.With(relation, Rel[R](fn[0]))
}

func (q Query[T]) WithOnly(args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WithOnly(adaptRelationArgs(args)...))
}

func (q Query[T]) Without(relations ...string) Query[T] {
	return q.withQuery(q.rawQuery().Without(relations...))
}

func (q Query[T]) WithoutEagerLoads() Query[T] {
	return q.withQuery(q.rawQuery().WithoutEagerLoads())
}

func (q Query[T]) Has(relation string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().Has(relation, adaptRelationArgs(args)...))
}

func (q Query[T]) OrHas(relation string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrHas(relation, adaptRelationArgs(args)...))
}

func (q Query[T]) DoesntHave(relation string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().DoesntHave(relation, adaptRelationArgs(args)...))
}

func (q Query[T]) OrDoesntHave(relation string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrDoesntHave(relation, adaptRelationArgs(args)...))
}

func (q Query[T]) WhereHas(relation string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WhereHas(relation, adaptRelationArgs(args)...))
}

// WhereHasRel constrains the query by relation existence with a strongly-typed Query[R] callback.
func (q Query[T]) WhereHasRel[R any](relation string, fn func(Query[R]) Query[R], operatorAndCount ...any) Query[T] {
	if targetType := reflect.TypeFor[R](); targetType.Kind() != reflect.Struct {
		return Query[T]{query: newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))}
	}
	args := make([]any, 0, 1+len(operatorAndCount))
	args = append(args, Rel[R](fn))
	args = append(args, operatorAndCount...)

	return q.WhereHas(relation, args...)
}

func (q Query[T]) OrWhereHas(relation string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereHas(relation, adaptRelationArgs(args)...))
}

// OrWhereHasRel is WhereHasRel with an "or" conjunction.
func (q Query[T]) OrWhereHasRel[R any](relation string, fn func(Query[R]) Query[R], operatorAndCount ...any) Query[T] {
	if targetType := reflect.TypeFor[R](); targetType.Kind() != reflect.Struct {
		return Query[T]{query: newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))}
	}
	args := make([]any, 0, 1+len(operatorAndCount))
	args = append(args, Rel[R](fn))
	args = append(args, operatorAndCount...)

	return q.OrWhereHas(relation, args...)
}

func (q Query[T]) WhereDoesntHave(relation string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WhereDoesntHave(relation, adaptRelationArgs(args)...))
}

// WhereDoesntHaveRel constrains the query by relation absence with an optional strongly-typed Query[R] callback.
func (q Query[T]) WhereDoesntHaveRel[R any](relation string, fn ...func(Query[R]) Query[R]) Query[T] {
	if targetType := reflect.TypeFor[R](); targetType.Kind() != reflect.Struct {
		return Query[T]{query: newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))}
	}
	if len(fn) == 0 || fn[0] == nil {
		return q.WhereDoesntHave(relation)
	}

	return q.WhereDoesntHave(relation, Rel[R](fn[0]))
}

func (q Query[T]) OrWhereDoesntHave(relation string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereDoesntHave(relation, adaptRelationArgs(args)...))
}

// OrWhereDoesntHaveRel is WhereDoesntHaveRel with an "or" conjunction.
func (q Query[T]) OrWhereDoesntHaveRel[R any](relation string, fn ...func(Query[R]) Query[R]) Query[T] {
	if targetType := reflect.TypeFor[R](); targetType.Kind() != reflect.Struct {
		return Query[T]{query: newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))}
	}
	if len(fn) == 0 || fn[0] == nil {
		return q.OrWhereDoesntHave(relation)
	}

	return q.OrWhereDoesntHave(relation, Rel[R](fn[0]))
}

func (q Query[T]) HasMorph(relation string, types []any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().HasMorph(relation, types, adaptRelationArgs(args)...))
}

func (q Query[T]) OrHasMorph(relation string, types []any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrHasMorph(relation, types, adaptRelationArgs(args)...))
}

func (q Query[T]) DoesntHaveMorph(relation string, types []any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().DoesntHaveMorph(relation, types, adaptRelationArgs(args)...))
}

func (q Query[T]) OrDoesntHaveMorph(relation string, types []any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrDoesntHaveMorph(relation, types, adaptRelationArgs(args)...))
}

func (q Query[T]) WhereHasMorph(relation string, types []any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WhereHasMorph(relation, types, adaptRelationArgs(args)...))
}

func (q Query[T]) OrWhereHasMorph(relation string, types []any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereHasMorph(relation, types, adaptRelationArgs(args)...))
}

func (q Query[T]) WhereDoesntHaveMorph(relation string, types []any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WhereDoesntHaveMorph(relation, types, adaptRelationArgs(args)...))
}

func (q Query[T]) OrWhereDoesntHaveMorph(relation string, types []any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereDoesntHaveMorph(relation, types, adaptRelationArgs(args)...))
}

func (q Query[T]) WithAggregate(relation string, column any, fn string, args ...any) Query[T] {
	adapted := adaptRelationArgs(args)
	if q.targetBind {
		return Query[T]{query: q.boundQuery().WithAggregate(relation, column, fn, adapted...), targetBind: false}
	}

	return q.withQuery(q.rawQuery().WithAggregate(relation, column, fn, adapted...))
}

func (q Query[T]) WithCount(relations ...any) Query[T] {
	adapted := adaptRelationArgs(relations)
	if q.targetBind {
		return Query[T]{query: q.boundQuery().WithCount(adapted...), targetBind: false}
	}

	return q.withQuery(q.rawQuery().WithCount(adapted...))
}

// WithCountRel adds a scoped/aliased relationship count subquery using a strongly-typed Query[R] callback.
func (q Query[T]) WithCountRel[R any](name, alias string, fn func(Query[R]) Query[R]) Query[T] {
	if targetType := reflect.TypeFor[R](); targetType.Kind() != reflect.Struct {
		return Query[T]{query: newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))}
	}

	return q.WithCount(CountOf[R](name, alias, fn))
}

func (q Query[T]) WithMax(relation string, column any, args ...any) Query[T] {
	adapted := adaptRelationArgs(args)
	if q.targetBind {
		return Query[T]{query: q.boundQuery().WithMax(relation, column, adapted...), targetBind: false}
	}

	return q.withQuery(q.rawQuery().WithMax(relation, column, adapted...))
}

func (q Query[T]) WithMin(relation string, column any, args ...any) Query[T] {
	adapted := adaptRelationArgs(args)
	if q.targetBind {
		return Query[T]{query: q.boundQuery().WithMin(relation, column, adapted...), targetBind: false}
	}

	return q.withQuery(q.rawQuery().WithMin(relation, column, adapted...))
}

func (q Query[T]) WithSum(relation string, column any, args ...any) Query[T] {
	adapted := adaptRelationArgs(args)
	if q.targetBind {
		return Query[T]{query: q.boundQuery().WithSum(relation, column, adapted...), targetBind: false}
	}

	return q.withQuery(q.rawQuery().WithSum(relation, column, adapted...))
}

func (q Query[T]) WithAvg(relation string, column any, args ...any) Query[T] {
	adapted := adaptRelationArgs(args)
	if q.targetBind {
		return Query[T]{query: q.boundQuery().WithAvg(relation, column, adapted...), targetBind: false}
	}

	return q.withQuery(q.rawQuery().WithAvg(relation, column, adapted...))
}

func (q Query[T]) WithExists(relations ...string) Query[T] {
	if q.targetBind {
		return Query[T]{query: q.boundQuery().WithExists(relations...), targetBind: false}
	}

	return q.withQuery(q.rawQuery().WithExists(relations...))
}

func (q Query[T]) WhereRelation(relation string, column any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WhereRelation(relation, adaptWhereRelationColumn(column), adaptRelationArgs(args)...))
}

func (q Query[T]) OrWhereRelation(relation string, column any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereRelation(relation, adaptWhereRelationColumn(column), adaptRelationArgs(args)...))
}

func (q Query[T]) WhereDoesntHaveRelation(relation string, column any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WhereDoesntHaveRelation(relation, adaptWhereRelationColumn(column), adaptRelationArgs(args)...))
}

func (q Query[T]) OrWhereDoesntHaveRelation(relation string, column any, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().OrWhereDoesntHaveRelation(relation, adaptWhereRelationColumn(column), adaptRelationArgs(args)...))
}

func (q Query[T]) WithWhereHas(relation string, args ...any) Query[T] {
	return q.withQuery(q.rawQuery().WithWhereHas(relation, adaptRelationArgs(args)...))
}

// WithWhereHasRel constrains the query by relation existence and eager-loads the relation with the same Query[R] constraint.
func (q Query[T]) WithWhereHasRel[R any](relation string, fn ...func(Query[R]) Query[R]) Query[T] {
	if targetType := reflect.TypeFor[R](); targetType.Kind() != reflect.Struct {
		return Query[T]{query: newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))}
	}
	if len(fn) == 0 || fn[0] == nil {
		return q.WithWhereHas(relation)
	}

	return q.WithWhereHas(relation, Rel[R](fn[0]))
}

func (q Query[T]) WhereBelongsTo(related any, relation ...string) Query[T] {
	return Query[T]{query: q.boundQuery().WhereBelongsTo(related, relation...), targetBind: false}
}

func (q Query[T]) OrWhereBelongsTo(related any, relation ...string) Query[T] {
	return Query[T]{query: q.boundQuery().OrWhereBelongsTo(related, relation...), targetBind: false}
}

func (q Query[T]) WhereAttachedTo(related any, relation ...string) Query[T] {
	return Query[T]{query: q.boundQuery().WhereAttachedTo(related, relation...), targetBind: false}
}

func (q Query[T]) OrWhereAttachedTo(related any, relation ...string) Query[T] {
	return Query[T]{query: q.boundQuery().OrWhereAttachedTo(related, relation...), targetBind: false}
}

func (q Query[T]) WhereAttachedToCollection(related any, relation ...string) Query[T] {
	return Query[T]{query: q.boundQuery().WhereAttachedToCollection(related, relation...), targetBind: false}
}

func (q Query[T]) WhereMorphedTo(relation string, model any) Query[T] {
	return Query[T]{query: q.boundQuery().WhereMorphedTo(relation, model), targetBind: false}
}

func (q Query[T]) OrWhereMorphedTo(relation string, model any) Query[T] {
	return Query[T]{query: q.boundQuery().OrWhereMorphedTo(relation, model), targetBind: false}
}

func (q Query[T]) WhereNotMorphedTo(relation string, model any) Query[T] {
	return Query[T]{query: q.boundQuery().WhereNotMorphedTo(relation, model), targetBind: false}
}

func (q Query[T]) OrWhereNotMorphedTo(relation string, model any) Query[T] {
	return Query[T]{query: q.boundQuery().OrWhereNotMorphedTo(relation, model), targetBind: false}
}

// --- Typed SQL Preview --------------------------------------------------------------------------

// Deprecated: Use GroupBy instead.
func (q Query[T]) Group(column string) Query[T] {
	return q.withQuery(q.rawQuery().Group(column))
}

// Deprecated: Use OrderBy / OrderByDesc / OrderByRaw instead.
func (q Query[T]) Order(value any) Query[T] {
	return q.withQuery(q.rawQuery().Order(value))
}

func (q Query[T]) ToSql() ToSql[T] {
	return ToSql[T]{toSql: q.boundQuery().ToSql()}
}

func (q Query[T]) ToRawSql() ToSql[T] {
	return ToSql[T]{toSql: q.boundQuery().ToRawSql()}
}

func (s ToSql[T]) safe() EngineToSql {
	if s.toSql == nil {
		return errToSql{}
	}

	return s.toSql
}

func (s ToSql[T]) Count() string {
	return s.safe().Count()
}

func (s ToSql[T]) Create(value *T) string {
	return s.safe().Create(value)
}

func (s ToSql[T]) Delete(models ...*T) string {
	if len(models) > 0 {
		args := make([]any, len(models))
		for i, m := range models {
			args[i] = m
		}
		return s.safe().Delete(args...)
	}

	return s.safe().Delete()
}

func (s ToSql[T]) Find(conds ...any) string {
	var dest T
	return s.safe().Find(&dest, conds...)
}

func (s ToSql[T]) First() string {
	var dest T
	return s.safe().First(&dest)
}

func (s ToSql[T]) ForceDelete(models ...*T) string {
	if len(models) > 0 {
		args := make([]any, len(models))
		for i, m := range models {
			args[i] = m
		}
		return s.safe().ForceDelete(args...)
	}

	return s.safe().ForceDelete()
}

func (s ToSql[T]) Get() string {
	var list []T
	return s.safe().Get(&list)
}

func (s ToSql[T]) Pluck(column string) string {
	var values []any
	return s.safe().Pluck(column, &values)
}

func (s ToSql[T]) Save(value *T) string {
	return s.safe().Save(value)
}

func (s ToSql[T]) Sum(column string) string {
	var sum float64
	return s.safe().Sum(column, &sum)
}

func (s ToSql[T]) Update(column any, value ...any) string {
	return s.safe().Update(column, value...)
}
