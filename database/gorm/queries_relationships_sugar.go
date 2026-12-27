package gorm

import (
	"fmt"
	"reflect"
	"slices"
	"strings"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/gorm/relations"
	"github.com/gradii/framework/database/orm/morphmap"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/errors"
)

// This file ports the relationship shorthands of Eloquent\Concerns\QueriesRelationships: each is a
// WhereHas (or WhereDoesntHave) whose callback is written for the caller, exactly as the PHP methods
// are.

// WhereRelation adds an existence condition with a single where on the related rows. Mirrors
// whereRelation: the column may instead be a callback that constrains the related rows freely.
func (r *OrmBuilder) WhereRelation(relation string, column any, args ...any) contractsorm.EngineQuery {
	return r.WhereHas(relation, relationWhere(column, args))
}

// OrWhereRelation is WhereRelation with an "or" conjunction. Mirrors orWhereRelation.
func (r *OrmBuilder) OrWhereRelation(relation string, column any, args ...any) contractsorm.EngineQuery {
	return r.OrWhereHas(relation, relationWhere(column, args))
}

// WhereDoesntHaveRelation adds an absence condition with a single where on the related rows.
// Mirrors whereDoesntHaveRelation.
func (r *OrmBuilder) WhereDoesntHaveRelation(relation string, column any, args ...any) contractsorm.EngineQuery {
	return r.WhereDoesntHave(relation, relationWhere(column, args))
}

// OrWhereDoesntHaveRelation is WhereDoesntHaveRelation with an "or" conjunction. Mirrors
// orWhereDoesntHaveRelation.
func (r *OrmBuilder) OrWhereDoesntHaveRelation(relation string, column any, args ...any) contractsorm.EngineQuery {
	return r.OrWhereDoesntHave(relation, relationWhere(column, args))
}

// relationWhere builds the callback the shorthands hand to WhereHas: a callback passes through, and a
// column with its arguments becomes q.Where(column, args...).
func relationWhere(column any, args []any) contractsorm.RelationCallback {
	switch callback := column.(type) {
	case contractsorm.RelationCallback:
		return callback
	case func(contractsorm.EngineQuery) contractsorm.EngineQuery:
		return contractsorm.RelationCallback(callback)
	}

	return func(query contractsorm.EngineQuery) contractsorm.EngineQuery {
		return query.Where(column, args...)
	}
}

// WithWhereHas constrains the query by the relation and eager loads the relation under the same
// constraint. Mirrors withWhereHas: the relation may carry a column list ("Books:id,title"), which
// applies to the eager load alone, as Str::before($relation, ':') strips it from the whereHas.
func (r *OrmBuilder) WithWhereHas(relation string, args ...any) contractsorm.EngineQuery {
	name, _, _ := strings.Cut(relation, ":")

	callback, _, _, err := parseRelationArgs(args)
	if err != nil {
		return r.withError(err)
	}

	query := r.WhereHas(name, args...)
	if callback != nil {
		return query.With(map[string]contractsorm.RelationCallback{relation: callback})
	}

	return query.With(relation)
}

// WhereBelongsTo constrains the query to the rows that belong to the given model or models. Mirrors
// whereBelongsTo: the parent's foreign key is matched against the related models' keys, and the
// relation defaults to the related model's type name.
func (r *OrmBuilder) WhereBelongsTo(related any, relation ...string) contractsorm.EngineQuery {
	return r.whereBelongsTo(related, relation, false)
}

// OrWhereBelongsTo is WhereBelongsTo with an "or" conjunction. Mirrors orWhereBelongsTo.
func (r *OrmBuilder) OrWhereBelongsTo(related any, relation ...string) contractsorm.EngineQuery {
	return r.whereBelongsTo(related, relation, true)
}

func (r *OrmBuilder) whereBelongsTo(related any, relation []string, or bool) contractsorm.EngineQuery {
	models := relatedModels(related)
	if len(models) == 0 {
		return r.withError(errors.OrmWhereBelongsToEmpty)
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
		name = reflect.Indirect(reflect.ValueOf(models[0])).Type().Name()
	}

	desc, err := relations.ResolveRelation(parent, name)
	if err != nil {
		return r.withError(err)
	}
	if desc.Kind != relKindBelongsTo || len(desc.References) == 0 {
		return r.withError(errors.OrmWhereBelongsToNotBelongsTo.Args(name, modelName(parent)))
	}

	// For a BelongsTo the parent carries the foreign key and the related model the owner key.
	reference := desc.References[0]
	keys := make([]any, 0, len(models))
	for _, model := range models {
		key, err := readParentColumn(r, model, reference.PrimaryColumn)
		if err != nil {
			return r.withError(err)
		}
		keys = append(keys, key)
	}

	qualifier := r.tableQualifier(reference.ForeignTable)
	if r.existenceAlias == "" {
		if q := declaredTableQualifier(r.declaredTable()); q != "" {
			qualifier = q
		}
	}
	column := qualifier + "." + reference.ForeignColumn
	if or {
		return r.OrWhereIn(column, keys)
	}

	return r.WhereIn(column, keys)
}

// WhereMorphedTo constrains the query to rows whose MorphTo relation points to the given model,
// slice of models (homogeneous or heterogeneous), model reflect.Type, morph type string, or nil
// (morph_type IS NULL). Mirrors Laravel's QueriesRelationships::whereMorphedTo.
func (r *OrmBuilder) WhereMorphedTo(relation string, model any) contractsorm.EngineQuery {
	return r.whereMorphedTo(relation, model, false, false)
}

// OrWhereMorphedTo is WhereMorphedTo with an "or" conjunction. Mirrors orWhereMorphedTo.
func (r *OrmBuilder) OrWhereMorphedTo(relation string, model any) contractsorm.EngineQuery {
	return r.whereMorphedTo(relation, model, true, false)
}

// WhereNotMorphedTo constrains the query to rows whose MorphTo relation does not point to the
// given model, slice of models, model reflect.Type, or morph type string, using null-safe equality
// (<=> / IS on SQLite) so rows with NULL morph_type are preserved. Mirrors whereNotMorphedTo.
func (r *OrmBuilder) WhereNotMorphedTo(relation string, model any) contractsorm.EngineQuery {
	return r.whereMorphedTo(relation, model, false, true)
}

// OrWhereNotMorphedTo is WhereNotMorphedTo with an "or" conjunction. Mirrors orWhereNotMorphedTo.
func (r *OrmBuilder) OrWhereNotMorphedTo(relation string, model any) contractsorm.EngineQuery {
	return r.whereMorphedTo(relation, model, true, true)
}

func (r *OrmBuilder) whereMorphedTo(relation string, model any, or bool, not bool) contractsorm.EngineQuery {
	parent := r.parentModel()
	if parent == nil {
		return r.withError(errors.OrmQueryInvalidModel.Args("nil"))
	}

	desc, err := relations.ResolveRelation(parent, relation)
	if err != nil {
		return r.withError(err)
	}
	if desc.Kind != relKindMorphTo {
		return r.withError(errors.OrmWhereMorphedToNotMorphTo.Args(relation, modelName(parent)))
	}

	qualifier := r.tableQualifier(desc.ParentTable)
	if r.existenceAlias == "" {
		if q := declaredTableQualifier(r.declaredTable()); q != "" {
			qualifier = q
		}
	}
	typeCol := qualifier + "." + desc.MorphTypeColumn
	idCol := qualifier + "." + desc.MorphIDColumn

	if isNilMorphedTarget(model) {
		if not {
			return r.withError(errors.OrmWhereMorphedToEmpty)
		}
		if or {
			return r.OrWhereNull(typeCol)
		}
		return r.WhereNull(typeCol)
	}

	if morphType, ok, err := resolveMorphedClassArg(model); ok {
		if err != nil {
			return r.withError(err)
		}
		switch {
		case not:
			outerBoolean := core.BooleanAndNot
			if or {
				outerBoolean = core.BooleanOrNot
			}
			r.query.WhereNested(func(nested *querybuilder.Builder) *querybuilder.Builder {
				return nested.WhereNullSafeEquals(typeCol, morphType, core.BooleanAnd)
			}, outerBoolean)
			return r
		case or:
			return r.OrWhere(typeCol, "=", morphType)
		default:
			return r.Where(typeCol, "=", morphType)
		}
	}

	models, err := morphedModels(model)
	if err != nil {
		return r.withError(err)
	}
	if len(models) == 0 {
		return r.withError(errors.OrmWhereMorphedToEmpty)
	}

	groupOrder := make([]string, 0, len(models))
	groupKeys := make(map[string][]any, len(models))
	for _, m := range models {
		morphClass, err := resolveMorphedModelClass(m)
		if err != nil {
			return r.withError(err)
		}
		key, err := readMorphedModelKey(r, m)
		if err != nil {
			return r.withError(err)
		}
		if _, exists := groupKeys[morphClass]; !exists {
			groupOrder = append(groupOrder, morphClass)
		}
		groupKeys[morphClass] = append(groupKeys[morphClass], key)
	}

	outerBoolean := core.BooleanAnd
	switch {
	case not && or:
		outerBoolean = core.BooleanOrNot
	case not:
		outerBoolean = core.BooleanAndNot
	case or:
		outerBoolean = core.BooleanOr
	}

	r.query.WhereNested(func(outer *querybuilder.Builder) *querybuilder.Builder {
		for _, morphClass := range groupOrder {
			mc := morphClass
			keys := groupKeys[mc]
			outer.WhereNested(func(inner *querybuilder.Builder) *querybuilder.Builder {
				if not {
					inner.WhereNullSafeEquals(typeCol, mc, core.BooleanAnd)
				} else {
					inner.Where(typeCol, "=", mc)
				}
				inner.WhereIn(idCol, keys, core.BooleanAnd, false)
				return inner
			}, core.BooleanOr)
		}
		return outer
	}, outerBoolean)

	return r
}

// isNilMorphedTarget reports whether model is untyped nil or a typed-nil pointer to a struct.
// A typed-nil slice (e.g. []*Post(nil)) returns false so it is treated as an empty collection.
func isNilMorphedTarget(model any) bool {
	if model == nil {
		return true
	}
	rv := reflect.ValueOf(model)
	return rv.Kind() == reflect.Pointer && rv.IsNil() && rv.Type().Elem().Kind() == reflect.Struct
}

// resolveMorphedClassArg resolves class-only targets (string or reflect.Type) into a morph type
// string. Returns ok=false for model instances and collections.
func resolveMorphedClassArg(model any) (string, bool, error) {
	switch target := model.(type) {
	case string:
		return resolveMorphedString(target), true, nil
	case reflect.Type:
		morphType, err := resolveMorphedType(target)
		return morphType, true, err
	default:
		return "", false, nil
	}
}

// resolveMorphedString maps a class/table string through the registered morph map when it is not
// already a registered alias, mirroring Laravel's in_array/array_search lookup on Relation::morphMap.
func resolveMorphedString(s string) string {
	if s == "" || morphmap.Find(s) != nil {
		return s
	}
	all := morphmap.All()
	if len(all) == 0 {
		return s
	}
	aliases := make([]string, 0, len(all))
	for alias := range all {
		aliases = append(aliases, alias)
	}
	slices.Sort(aliases)
	for _, alias := range aliases {
		typ := all[alias]
		if typ == nil {
			continue
		}
		if typeClassName(typ) == s || typ.String() == s {
			return alias
		}
		if table, err := tableNameFor(reflect.New(typ).Interface()); err == nil && table == s {
			return alias
		}
	}
	return s
}

func resolveMorphedType(t reflect.Type) (string, error) {
	if t == nil {
		return "", errors.OrmWhereMorphedToEmpty
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return "", errors.OrmQueryInvalidModel.Args(t.String())
	}
	return resolveMorphedModelClass(reflect.New(t).Interface())
}

func resolveMorphedModelClass(model any) (string, error) {
	if alias, ok, err := relations.ResolveMorphAlias(model); err != nil {
		return "", err
	} else if ok {
		return alias, nil
	}
	return tableNameFor(model)
}

// readMorphedModelKey reads each target model's primary key (falling back to "id" only when no
// primary key is declared), mirroring Laravel's `$models->map->getKey()` in
// QueriesRelationships::whereMorphedTo / whereNotMorphedTo.
func readMorphedModelKey(r *OrmBuilder, model any) (any, error) {
	schema, err := parseSchema(model)
	if err != nil {
		return nil, err
	}
	var (
		field *schemaField
		ok    bool
	)
	if len(schema.PrimaryFields) > 0 {
		field = schema.PrimaryFields[0]
		ok = true
	} else {
		field, ok = schema.FieldsByDBName["id"]
	}
	if !ok {
		return nil, errors.OrmRelationUnsupported.Args("", schema.Name, "no owner key field for id")
	}
	rv := reflect.ValueOf(model)
	if rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}
	val, _ := field.ValueOf(r.ctx, rv)
	return val, nil
}

func typeClassName(t reflect.Type) string {
	if t.PkgPath() == "" {
		return t.String()
	}
	return t.PkgPath() + "." + t.Name()
}

// morphedModels flattens a model, pointer to model, or homogeneous/heterogeneous slice or array of
// models into a slice of non-nil struct pointers.
func morphedModels(related any) ([]any, error) {
	if related == nil {
		return nil, nil
	}
	rv := reflect.ValueOf(related)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			if k := rv.Type().Elem().Kind(); k == reflect.Slice || k == reflect.Array {
				return nil, nil
			}
			return nil, errors.OrmQueryInvalidModel.Args(fmt.Sprintf("%T", related))
		}
		if rv.Elem().Kind() == reflect.Struct {
			return []any{related}, nil
		}
		rv = rv.Elem()
	}
	switch rv.Kind() {
	case reflect.Struct:
		ptr := reflect.New(rv.Type())
		ptr.Elem().Set(rv)
		return []any{ptr.Interface()}, nil
	case reflect.Slice, reflect.Array:
		models := make([]any, 0, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			elem := rv.Index(i)
			for elem.Kind() == reflect.Interface {
				if elem.IsNil() {
					break
				}
				elem = elem.Elem()
			}
			if !elem.IsValid() || (elem.Kind() == reflect.Interface && elem.IsNil()) {
				continue
			}
			switch elem.Kind() {
			case reflect.Pointer:
				if elem.Type().Elem().Kind() != reflect.Struct {
					return nil, errors.OrmQueryInvalidModel.Args(elem.Type().String())
				}
				if elem.IsNil() {
					continue
				}
				models = append(models, elem.Interface())
			case reflect.Struct:
				if elem.CanAddr() {
					models = append(models, elem.Addr().Interface())
				} else {
					ptr := reflect.New(elem.Type())
					ptr.Elem().Set(elem)
					models = append(models, ptr.Interface())
				}
			default:
				return nil, errors.OrmQueryInvalidModel.Args(elem.Type().String())
			}
		}
		return models, nil
	default:
		return nil, errors.OrmQueryInvalidModel.Args(fmt.Sprintf("%T", related))
	}
}

// relatedModels flattens the argument whereBelongsTo accepts: a model, a pointer to one, or a slice
// of either. Each element is returned as a pointer so its columns can be read.
func relatedModels(related any) []any {
	if related == nil {
		return nil
	}

	reflected := reflect.ValueOf(related)
	if reflected.Kind() == reflect.Pointer && reflected.IsNil() {
		return nil
	}

	indirect := reflect.Indirect(reflected)
	switch indirect.Kind() {
	case reflect.Slice, reflect.Array:
		models := make([]any, 0, indirect.Len())
		for index := 0; index < indirect.Len(); index++ {
			element := indirect.Index(index)
			if element.Kind() != reflect.Pointer {
				if element.CanAddr() {
					element = element.Addr()
				} else {
					ptr := reflect.New(element.Type())
					ptr.Elem().Set(element)
					element = ptr
				}
			}
			if !element.IsNil() {
				models = append(models, element.Interface())
			}
		}

		return models
	case reflect.Struct:
		if reflected.Kind() == reflect.Pointer {
			return []any{related}
		}
		pointer := reflect.New(indirect.Type())
		pointer.Elem().Set(indirect)

		return []any{pointer.Interface()}
	default:
		return nil
	}
}
