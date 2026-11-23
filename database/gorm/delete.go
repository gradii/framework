package gorm

import (
	"reflect"

	contractsdb "github.com/gradii/framework/contracts/database/db"
	databaseorm "github.com/gradii/framework/database/orm"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/support/carbon"
)

// This file removes rows through the framework's own compiler.
//
// GORM used to run the statement and, before that, decide whether a delete was really an update:
// it recognised its own DeletedAt type and rewrote the statement for it. The framework's models
// carry orm.DeletedAt, which implements none of those clause interfaces, so the
// decision is made here and the statement is compiled by database/query.

// deleteOrSoftDelete removes rows, rewriting the statement into a soft-delete update when the model
// declares the framework's soft-delete type.
func (r *OrmBuilder) deleteOrSoftDelete() (*contractsdb.Result, error) {
	column, ok := r.softDeleteColumn()
	if !ok {
		return r.execDelete()
	}

	// The update is scoped the way a delete is, by the destination's key, because Delete(&user)
	// names the row through its destination rather than through Model().
	return r.updateScoped(map[string]any{column: r.softDeleteValue()}, true)
}

// softDeleteColumn returns the column a soft delete stamps, when this query's delete is rewritten
// into one.
//
// The rewrite is skipped when the caller asked for the trashed rows too, when the statement was
// unscoped, and when the model declares GORM's own soft-delete type, whose clause interfaces still
// decide that case.
func (r *OrmBuilder) softDeleteColumn() (string, bool) {
	if r.conditions.withTrashed || !r.usesFrameworkSoftDelete() {
		return "", false
	}

	model := r.parentModel()
	if model == nil {
		return "", false
	}

	return softDeleteColumn(model)
}

// softDeleteValue is the value a soft delete stamps on the row: the column's own type carrying the
// current time, so the driver writes the representation an insert would.
func (r *OrmBuilder) softDeleteValue() databaseorm.DeletedAt {
	return databaseorm.DeletedAt{Time: carbon.Now().StdTime(), Valid: true}
}

// execDelete compiles the query as a delete and runs it.
func (r *OrmBuilder) execDelete() (*contractsdb.Result, error) {
	statement, bindings, err := r.compileDelete()
	if err != nil {
		return nil, err
	}

	return r.execStatement(statement, bindings)
}

// execForceDelete compiles the query as a hard delete with all scopes skipped (matching Laravel's
// Eloquent\Builder::forceDelete -> $this->query->delete()) and runs it.
func (r *OrmBuilder) execForceDelete() (*contractsdb.Result, error) {
	statement, bindings, err := r.compileForceDelete()
	if err != nil {
		return nil, err
	}

	return r.execStatement(statement, bindings)
}

// hasWhereConditions reports whether the statement the builder compiles constrains the rows it
// addresses: by a where clause - the caller's own, a global scope's, or the model's soft-delete
// predicate - a relationship existence condition, or a raw statement.
//
// The decision is made on the compiled where list rather than on what the call recorded: compileDelete
// and compileUpdateScoped fold the scopes in and build the statement first, so a scope's where and the
// predicate applySoftDelete appends both count, exactly as they do for Laravel, whose
// `User::query()->increment('id')` runs `update "users" set "id" = "id" + 1, "updated_at" = ? where
// "users"."deleted_at" is null` over the live rows alone. Only a statement whose where clause would be
// empty is refused - the one divergence kept on purpose, since Laravel runs such an update or delete
// over the whole table. The conditions the ORM records internally are on the compiled where list
// too, written to the builder when they were called. A deferred existence entry still on the
// query's own list - one a user scope wrote, which renders on the compiled copy only - counts as a
// where even when it renders nothing there, and so does a where-closure group holding a deferred
// entry; an onlyTrashed entry counts only through the predicate it renders, so on a model without
// the framework's soft-delete type it constrains nothing. A raw statement is the one constraint the
// list cannot show, so it is counted beside it.
func (r *OrmBuilder) hasWhereConditions(builder *querybuilder.Builder, hadDeferredConstraint bool) bool {
	return len(builder.State().Wheres) > 0 ||
		hadDeferredConstraint || r.conditions.raw != nil
}

// holdsDeferredConstraint reports whether a where list holds a deferred existence entry, directly or
// inside a nested group. OnlyTrashed and WithoutTrashed entries are excluded because on models
// without the framework's soft-delete type they render nothing and constrain no rows.
func holdsDeferredConstraint(wheres []core.Where) bool {
	for _, where := range wheres {
		switch {
		case where.Type == core.WhereDeferredType:
			if payload, ok := where.Value.(*deferredWhere); ok && !payload.onlyTrashed && !payload.withoutTrashed {
				return true
			}
		case where.Type == core.WhereNestedType && where.Query != nil && holdsDeferredConstraint(where.Query.State().Wheres):
			return true
		}
	}

	return false
}

// applyUpdateKeyWhere scopes an update to the row its model identifies.
//
// GORM added this itself while building the assignments: when the query addressed a model carrying a
// key and the values being written were not that same model, the key joined the where clause. That is
// what makes `Model(user).Update(...)` touch one row, and what `Update("name", "x")` relied on.
func (r *OrmBuilder) applyUpdateKeyWhere(builder *querybuilder.Builder) bool {
	if r.conditions.model == nil || sameModel(r.conditions.dest, r.conditions.model) {
		return false
	}

	return r.applyKeyWhere(builder, r.conditions.model)
}

// applyDeleteKeyWhere scopes a delete to the rows its destination and its model identify.
//
// A delete is named two ways, and GORM honoured both: `Delete(&user)` names the row through the
// destination, while `Model(user).Delete()` names it through the model. The destination is applied
// first, and the model joins it only when it is a different value.
func (r *OrmBuilder) applyDeleteKeyWhere(builder *querybuilder.Builder) bool {
	applied := false

	if r.conditions.dest != nil {
		applied = r.applyKeyWhere(builder, r.conditions.dest)
	}
	if r.conditions.model != nil && !sameModel(r.conditions.dest, r.conditions.model) {
		applied = r.applyKeyWhere(builder, r.conditions.model) || applied
	}

	return applied
}

// applyKeyWhere constrains a statement to the rows a model value identifies, by its primary key. One
// row becomes an equality and many become an IN list.
func (r *OrmBuilder) applyKeyWhere(builder *querybuilder.Builder, model any) bool {
	column, values := r.modelKey(model)
	if column == "" || len(values) == 0 {
		return false
	}

	if len(values) == 1 {
		builder.Where(column, values[0])

		return true
	}

	builder.WhereIn(column, values, core.BooleanAnd, false)

	return true
}

// modelKey reads a model value's primary key: the column it lives in, and the values it identifies.
// A struct yields one value and a slice yields one per element; a value carrying no key yields none.
func (r *OrmBuilder) modelKey(model any) (string, []any) {
	if model == nil {
		return "", nil
	}

	reflected := reflect.Indirect(reflect.ValueOf(model))
	if !reflected.IsValid() {
		return "", nil
	}

	if reflected.Kind() == reflect.Slice || reflected.Kind() == reflect.Array {
		return r.sliceKey(reflected)
	}

	return r.valueKey(reflected)
}

// valueKey reads one model value's primary key. The schema comes from the value's own type, which is
// also how the key column is named, so the two cannot disagree.
func (r *OrmBuilder) valueKey(value reflect.Value) (string, []any) {
	schema, err := parseSchemaWithTable(reflect.New(value.Type()).Interface(), r.declaredTable())
	if err != nil || len(schema.PrimaryFields) == 0 {
		return "", nil
	}

	field := schema.PrimaryFields[0]
	if key, zero := field.ValueOf(r.ctx, value); !zero && key != nil {
		return field.DBName, []any{key}
	}

	return field.DBName, nil
}

// sliceKey reads a slice of models' primary keys, one per element.
func (r *OrmBuilder) sliceKey(values reflect.Value) (string, []any) {
	if values.Len() == 0 {
		return "", nil
	}

	column, _ := r.valueKey(reflect.Indirect(values.Index(0)))
	if column == "" {
		return "", nil
	}

	keys := make([]any, 0, values.Len())
	for index := 0; index < values.Len(); index++ {
		_, one := r.valueKey(reflect.Indirect(values.Index(index)))
		keys = append(keys, one...)
	}

	return column, keys
}

// sameModel reports whether two values are the very same model, by address when both are pointers. A
// value whose type cannot be compared is not the same model, which is the answer that keeps the key in
// the where clause.
func sameModel(left any, right any) bool {
	leftValue, rightValue := reflect.ValueOf(left), reflect.ValueOf(right)
	if !leftValue.IsValid() || !rightValue.IsValid() {
		return !leftValue.IsValid() && !rightValue.IsValid()
	}

	if leftValue.Type() != rightValue.Type() || leftValue.Kind() != reflect.Pointer {
		return false
	}

	return leftValue.Pointer() == rightValue.Pointer()
}
