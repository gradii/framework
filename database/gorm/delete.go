package gorm

import (
	"reflect"
	"strings"

	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
)

// This file removes rows through the framework's own compiler.
//
// GORM used to run the statement and, before that, decide whether a delete was really an update:
// it recognised its own DeletedAt type and rewrote the statement for it. The framework's models
// carry orm.DeletedAt, which implements none of those clause interfaces, so the
// decision is made here and the statement is compiled by database/query.

// deleteOrSoftDelete removes rows, dispatching to r.onDelete when set (mirroring Eloquent's
// Builder::$onDelete) or rewriting the statement into a soft-delete update when the model declares
// the framework's soft-delete type.
func (r *OrmBuilder) deleteOrSoftDelete(origModel, dest any) (*contractsdb.Result, error) {
	if r.onDelete != nil {
		return r.onDelete(r, origModel, dest)
	}

	column, ok := r.softDeleteColumn()
	if !ok {
		return r.execDeleteWith(origModel, dest)
	}

	softDeleted := r.softDeleteValue()
	assignKey := r.qualifiedSoftDeleteAssignmentKey(column)

	if hasStringColumns(r.query.Selects()) && len(r.omit) > 0 {
		return nil, errors.OrmQuerySelectAndOmitsConflict
	}

	assignments, err := r.updateAssignments(map[string]any{assignKey: softDeleted})
	if err != nil {
		return nil, err
	}
	if len(assignments) == 0 {
		return &contractsdb.Result{}, nil
	}

	statement, bindings, err := r.compileUpdateScoped(assignments, origModel, dest, true)
	if err != nil {
		return nil, err
	}

	res, err := r.execStatement(statement, bindings)
	if err != nil {
		return nil, err
	}

	if err := r.syncSoftDeleteInMemory(origModel, dest, column, softDeleted, assignments); err != nil {
		return nil, err
	}

	return res, nil
}

func (r *OrmBuilder) qualifiedSoftDeleteAssignmentKey(column string) string {
	if r.updateHasJoins() {
		table, alias := r.updateTargetQualifiers(r.updateSchema())
		qualifier := table
		if alias != "" {
			qualifier = alias
		}
		if qualifier != "" {
			return qualifier + "." + column
		}
	}

	return column
}

func (r *OrmBuilder) syncSoftDeleteInMemory(origModel, dest any, softDeleteCol string, softDeleted databaseorm.DeletedAt, assignments map[string]any) error {
	applyOne := func(target any) error {
		if target == nil {
			return nil
		}
		rv := reflect.ValueOf(target)
		if rv.Kind() != reflect.Pointer || rv.IsNil() {
			return nil
		}
		elem := rv.Elem()
		if elem.Kind() == reflect.Slice {
			for i := 0; i < elem.Len(); i++ {
				item := elem.Index(i)
				if item.Kind() == reflect.Pointer {
					if !item.IsNil() && item.Elem().Kind() == reflect.Struct {
						if err := r.syncSoftDeleteStruct(item, softDeleteCol, softDeleted, assignments); err != nil {
							return err
						}
					}
				} else if item.Kind() == reflect.Struct && item.CanAddr() {
					if err := r.syncSoftDeleteStruct(item.Addr(), softDeleteCol, softDeleted, assignments); err != nil {
						return err
					}
				}
			}
			return nil
		}
		if elem.Kind() == reflect.Struct {
			return r.syncSoftDeleteStruct(rv, softDeleteCol, softDeleted, assignments)
		}
		return nil
	}

	if err := applyOne(dest); err != nil {
		return err
	}
	if origModel != nil && !sameModel(dest, origModel) && r.hasPrimaryKey(origModel) {
		if err := applyOne(origModel); err != nil {
			return err
		}
	}

	return nil
}

func (r *OrmBuilder) syncSoftDeleteStruct(ptr reflect.Value, softDeleteCol string, softDeleted databaseorm.DeletedAt, assignments map[string]any) error {
	if !r.hasPrimaryKey(ptr.Interface()) {
		return nil
	}
	schema, err := parseSchemaWithTable(ptr.Interface(), r.declaredTable())
	if err != nil || schema == nil {
		return nil
	}
	if field, ok := schema.FieldsByDBName[softDeleteCol]; ok {
		if err := field.Set(r.ctx, ptr, softDeleted); err != nil {
			return err
		}
	}
	for rawCol, val := range assignments {
		if querybuilder.IsExpression(val) {
			continue
		}
		if _, ok := val.(*querybuilder.Builder); ok {
			continue
		}
		bareCol := rawCol
		if idx := strings.LastIndex(rawCol, "."); idx >= 0 {
			bareCol = rawCol[idx+1:]
		}
		if bareCol == softDeleteCol {
			continue
		}
		field, ok := schema.FieldsByDBName[bareCol]
		if !ok || (field.AutoCreateTime == 0 && field.AutoUpdateTime == 0) {
			continue
		}
		if err := field.Set(r.ctx, ptr, val); err != nil {
			return err
		}
	}

	return nil
}

// softDeleteColumn returns the column a soft delete stamps, when this query's delete is rewritten
// into one.
func (r *OrmBuilder) softDeleteColumn() (string, bool) {
	if !r.usesFrameworkSoftDelete() {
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
func (r *OrmBuilder) execDelete(dests ...any) (*contractsdb.Result, error) {
	var dest any
	if len(dests) > 0 {
		dest = dests[0]
	}

	return r.execDeleteWith(r.model, dest)
}

func (r *OrmBuilder) execDeleteWith(origModel, dest any) (*contractsdb.Result, error) {
	statement, bindings, err := r.compileDeleteWith(origModel, dest)
	if err != nil {
		return nil, err
	}

	return r.execStatement(statement, bindings)
}

// execForceDelete compiles the query as a hard delete with all scopes skipped (matching Laravel's
// Eloquent\Builder::forceDelete -> $this->query->delete()) and runs it.
func (r *OrmBuilder) execForceDelete(origModel, dest any) (*contractsdb.Result, error) {
	statement, bindings, err := r.compileForceDeleteWith(origModel, dest)
	if err != nil {
		return nil, err
	}

	return r.execStatement(statement, bindings)
}

// hasWhereConditions reports whether the statement the builder compiles constrains the rows it
// addresses: by a rendered where clause or a raw statement.
func (r *OrmBuilder) hasWhereConditions(builder *querybuilder.Builder) bool {
	return len(builder.State().Wheres) > 0 || builder.State().RawSQLSet
}

func (r *OrmBuilder) hasDeleteConstraints(builder *querybuilder.Builder) bool {
	return r.hasWhereConditions(builder) || len(builder.State().Joins) > 0
}

// ensureDeleteWhere verifies that a delete statement is constrained by primary keys, an explicit
// user/mounted-scope WHERE clause, or a JOIN clause before built-in SoftDeletingScope is folded in,
// so neither Delete(&SoftUser{}) nor bare 0-arg Query[SoftUser]().Delete() can soft-delete an entire table.
func (r *OrmBuilder) ensureDeleteWhere(origModel, dest any, hasExplicitDest bool) error {
	if err := r.err(); err != nil {
		return err
	}
	if hasExplicitDest {
		if _, keys := r.modelKey(dest); len(keys) > 0 {
			return nil
		}
		if !r.hasWhereConditions(r.query) {
			return errors.OrmMissingWhereClause
		}
	} else {
		if _, keys := r.modelKey(origModel); len(keys) > 0 {
			return nil
		}
		if r.hasDeleteConstraints(r.query) {
			return nil
		}
		if !r.hasActiveMountedScopes() {
			return errors.OrmMissingWhereClause
		}
	}

	probe := r.cloneInternal()
	if !mountsScopeName(probe.scopes, contractsorm.SoftDeletingScope) {
		probe.removedScopes = append(probe.removedScopes, contractsorm.SoftDeletingScope)
	}
	if !mountsScopeName(probe.scopes, contractsorm.SoftDeletableHasManyThrough) {
		probe.removedScopes = append(probe.removedScopes, contractsorm.SoftDeletableHasManyThrough)
	}
	scoped := probe.applyScopes()
	if err := scoped.err(); err != nil {
		return err
	}
	builder := scoped.query
	if containsDeferredWhere(builder.State().Wheres) {
		builder = builder.Clone()
		if err := scoped.resolveDeferredWheres(builder, scoped.deferredWhereScope()); err != nil {
			return err
		}
	}
	if hasExplicitDest {
		if !scoped.hasWhereConditions(builder) {
			return errors.OrmMissingWhereClause
		}
	} else if !scoped.hasDeleteConstraints(builder) {
		return errors.OrmMissingWhereClause
	}

	return nil
}

// applyUpdateKeyWhere scopes an update to the row its model identifies.
func (r *OrmBuilder) applyUpdateKeyWhere(builder *querybuilder.Builder, origModel, dest any) bool {
	if origModel == nil || sameModel(dest, origModel) {
		return false
	}

	return r.applyKeyWhere(builder, origModel)
}

// applyDeleteKeyWhere scopes a delete to the rows its destination and its model identify.
func (r *OrmBuilder) applyDeleteKeyWhere(builder *querybuilder.Builder, origModel, dest any) bool {
	applied := false

	if dest != nil {
		applied = r.applyKeyWhere(builder, dest)
	}
	if origModel != nil && !sameModel(dest, origModel) && (!applied || !isSlice(dest)) {
		applied = r.applyKeyWhere(builder, origModel) || applied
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
		return field.DBName, []any{normalizeBinaryKeyValue(key)}
	}

	return field.DBName, nil
}

// sliceKey reads a slice of models' primary keys, one per element.
func (r *OrmBuilder) sliceKey(values reflect.Value) (string, []any) {
	if values.Len() == 0 {
		return "", nil
	}

	firstElem := values.Index(0)
	if firstElem.Kind() == reflect.Interface && !firstElem.IsNil() {
		firstElem = firstElem.Elem()
	}
	firstIndirect := reflect.Indirect(firstElem)
	if !firstIndirect.IsValid() || firstIndirect.Kind() != reflect.Struct {
		return "", nil
	}

	column, _ := r.valueKey(firstIndirect)
	if column == "" {
		return "", nil
	}

	keys := make([]any, 0, values.Len())
	for index := 0; index < values.Len(); index++ {
		elem := values.Index(index)
		if elem.Kind() == reflect.Interface && !elem.IsNil() {
			elem = elem.Elem()
		}
		ind := reflect.Indirect(elem)
		if !ind.IsValid() || ind.Kind() != reflect.Struct {
			continue
		}
		_, one := r.valueKey(ind)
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
