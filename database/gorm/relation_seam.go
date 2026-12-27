package gorm

import (
	"fmt"
	"maps"
	"reflect"
	"slices"

	dbcontract "github.com/gradii/framework/contracts/database/db"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/gorm/relations"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
)

// This file is the gorm-side implementation of the S2 seam widening (step 1): the exported twins
// of the gorm-internal members the Tier-2 relation write workers (relation_writes.go) reach, so
// the workers can later be ported into database/gorm/relations as free functions over
// (relations.Builder, relations.RelationInfo). The decision table — which internal member each
// twin stands for, and which pure helpers were duplicated into relations instead — sits above the
// Builder interface in relations/wrap.go. Every method forwards to, or re-assembles verbatim, the
// internal path it names: no statement shape, no error and no session semantics change here.

// --- model / column access (W1-W3; parseSchema / readParentColumn / tableNameFor) ---------------

// ColumnValue reads the value of a DB column off a model through the parsed schema — W2, the
// promoted Hooks.ReadColumn; it is readParentColumn, error text included.
func (r *OrmBuilder) ColumnValue(model any, column string) (any, error) {
	return readParentColumn(r, model, column)
}

// SetColumn writes value into model's column through the parsed schema — W1, the schemaField.Set
// call the FK / attribute / touch writers make. The bool reports whether the schema carries the
// column; a model that is not a non-nil pointer to a struct cannot be written and reports
// OrmQueryInvalidModel (a nil model reports it from the schema parse).
func (r *OrmBuilder) SetColumn(model any, column string, value any) (bool, error) {
	schema, err := parseSchema(model)
	if err != nil {
		return false, err
	}
	field, ok := schema.FieldsByDBName[column]
	if !ok {
		return false, nil
	}

	target := reflect.ValueOf(model)
	if target.Kind() != reflect.Pointer || target.IsNil() || target.Elem().Kind() != reflect.Struct {
		return false, errors.OrmQueryInvalidModel.Args(target.Type().String())
	}
	if err := field.Set(r.ctx, target.Elem(), value); err != nil {
		return false, err
	}

	return true, nil
}

// ColumnType reports the Go type of model's column — W3, the schemaField.FieldType the
// dissociate writers zero and castKeys targets; false when the schema carries no such column.
func (r *OrmBuilder) ColumnType(model any, column string) (reflect.Type, bool, error) {
	schema, err := parseSchema(model)
	if err != nil {
		return nil, false, err
	}
	field, ok := schema.FieldsByDBName[column]
	if !ok {
		return nil, false, nil
	}

	return field.FieldType, true, nil
}

// TableOf resolves a model's declared table name without the connection prefix — tableNameFor.
func (r *OrmBuilder) TableOf(model any) (string, error) {
	return tableNameFor(model)
}

// RelationInfoOf resolves parent's relation by name and projects it — the resolveRelation call
// every write shell opens with, projected through relationInfoFromDescriptor the way Wrap
// receives it. The projection is built without a bound read builder: OneOfMany and the MorphTo
// related-table fallback are read-path facts the write workers never consult.
func (r *OrmBuilder) RelationInfoOf(parent any, relation string) (relations.RelationInfo, error) {
	desc, err := relations.ResolveRelation(parent, relation)
	if err != nil {
		return relations.RelationInfo{}, err
	}

	return relationInfoFromDescriptor(desc, nil, parent), nil
}

// --- sessions, transactions, single-row reads (fresh / relationWriteSession / W8 / firstRow) -----

// NewQuery builds the same query with no state of its own — fresh(). contracts Query.Fresh is
// the model refresh, hence the name.
func (r *OrmBuilder) NewQuery() contractsorm.EngineQuery {
	query := r.fresh()
	query.withZero = append([]string(nil), r.withZero...)
	query.withoutEvents = r.withoutEvents
	query.withoutTimestamps = r.withoutTimestamps
	query.withoutTouch = r.withoutTouch
	query.explicitConnection = r.explicitConnection

	return query
}

// WriteSession is the fresh session a relation write persists through, keeping the caller's
// event suppression — relationWriteSession().
func (r *OrmBuilder) WriteSession() contractsorm.EngineQuery {
	return r.relationWriteSession()
}

// ParentWriteSession returns a clean write session bound to the parent model's connection (and
// active transaction), preserving session flags even after a relation query switched onto a
// cross-connection related model.
func (r *OrmBuilder) ParentWriteSession(parent ...any) contractsorm.EngineQuery {
	return r.parentWriteSession(parent...)
}

// BindParentSession returns a relation write Builder anchored to parentTx for OrFail pivot
// transactions: single-connection relations execute all queries inside parentTx's *sql.Tx, while
// cross-connection relations keep pivot queries on the related connection and route parent touches
// through parentTx.
func (r *OrmBuilder) BindParentSession(parentTx relations.Builder) relations.Builder {
	txBuilder, ok := parentTx.(*OrmBuilder)
	if !ok || txBuilder == nil {
		return parentTx
	}
	if r.relation == nil || r.relation.parentSession == nil {
		return txBuilder
	}
	if r.writer == txBuilder.writer && r.dbConfig.Connection == txBuilder.dbConfig.Connection {
		bound := r.new(txBuilder.tx)
		bound.txManager = txBuilder.txManager
		bound.txRecord = txBuilder.txRecord
		bound.ensureRelationState().parentSession = txBuilder
		return bound
	}

	cloned := r.cloneInternal()
	cloned.ensureRelationState().parentSession = txBuilder
	return cloned
}

// ApplyPendingAttributes writes the query's WithAttributes-recorded pending attributes onto dest,
// the caller's own non-zero values and WithZero-named zeros winning — applyPendingAttributes, the
// twin SetRelationFKOnChild calls to run setForeignAttributesForCreate's pending loop
// (HasOneOrMany.php:498-504).
func (r *OrmBuilder) ApplyPendingAttributes(dest any) error {
	return r.applyPendingAttributes(dest)
}

// WithSavepoint runs scope directly outside a transaction and inside a savepoint within one — W8,
// withSavepointIfNeeded.
func (r *OrmBuilder) WithSavepoint(scope func() error) error {
	return r.withSavepointIfNeeded(scope)
}

// FirstFound runs this query as a single-row read into dest and reports whether a row was found —
// firstRow, the flag firstFoundOn surfaces for the find-then-write family.
func (r *OrmBuilder) FirstFound(dest any) (bool, error) {
	return r.firstRow(dest)
}

// --- the relation-level limit (followup-take-grouplimit): the group limit and its legacy decision --

// GroupLimit sets the query builder's "group limit" — Query\Builder::groupLimit (Builder.php:3128),
// which the relation objects' limit() reaches through Eloquent\Builder::__call when the parent does
// not exist. The value and the partition column ride the persistent builder (newBuilder clones the
// whole state), so the select compiles through the grammar's group-limit dispatch — the
// row_number() over (partition by column) derived table bounded at value rows per group — in place
// of the plain select; a negative value is ignored, as groupLimit ignores it.
func (r *OrmBuilder) GroupLimit(value int, column string) contractsorm.EngineQuery {
	r.query.GroupLimit(value, column)

	return r
}

// UseLegacyGroupLimit reports whether the bound grammar compiles the group limit through the
// legacy rewrite (MySqlGrammar::useLegacyGroupLimit — MySQL before 8.0.11, never MariaDB), the
// decision HasOneOrManyThrough::limit (:779-783) and BelongsToMany::limit (:1510-1514) consult
// before choosing the partition column. False when no grammar is bound.
func (r *OrmBuilder) UseLegacyGroupLimit() bool {
	if r.queryGrammar == nil {
		return false
	}

	return r.queryGrammar.UseLegacyGroupLimit(r.query)
}

// --- row primitives (W4-W7; ident / addWhere / newBuilder / findMapsCompiled / pivot scope) -----

// Ident renders a dotted identifier with the connection's own quoting — ident.
func (r *OrmBuilder) Ident(parts ...string) string {
	return r.ident(parts...)
}

// InsertRows inserts rows into table — W4, insertPivotRows verbatim.
func (r *OrmBuilder) InsertRows(table string, rows []map[string]any) error {
	return r.insertPivotRows(table, rows)
}

// UpdateRows compiles and runs an update of values on the rows of table the predicates select —
// W5, the doUpdateExistingPivot / touchIfTouching statement: compileUpdate + execStatement over
// the scoped row query. Reports the rows affected.
func (r *OrmBuilder) UpdateRows(table string, wheres []relations.RowWhere, scope contractsorm.PivotCallback, values map[string]any) (int64, error) {
	query := r.scopedRowQuery(table, nil, wheres, scope)

	statement, bindings, err := query.compileUpdate(values)
	if err != nil {
		return 0, err
	}
	result, err := query.execStatement(statement, bindings)
	if err != nil {
		return 0, err
	}

	return result.RowsAffected, nil
}

// DeleteRows compiles and runs a delete of the rows of table the predicates select — W6, the
// doDetach statement: execDelete over the scoped row query. Reports the rows affected.
func (r *OrmBuilder) DeleteRows(table string, wheres []relations.RowWhere, scope contractsorm.PivotCallback) (int64, error) {
	result, err := r.scopedRowQuery(table, nil, wheres, scope).execDelete()
	if err != nil {
		return 0, err
	}

	return result.RowsAffected, nil
}

// SelectRows reads columns of the rows of table the predicates select into column-keyed maps —
// W7, the allPivotIDs read: the select list set on the fresh table query, the
// pivot scope replayed, then the predicates; findMapsCompiled is handed no scope, since the row
// query already carries it.
func (r *OrmBuilder) SelectRows(table string, columns []string, wheres []relations.RowWhere, scope contractsorm.PivotCallback) ([]map[string]any, error) {
	return r.findMapsCompiled(r.scopedRowQuery(table, columns, wheres, scope), pivotScopeDescriptor(table, nil))
}

// scopedRowQuery assembles the table-scoped query the row primitives run: the fresh builder bound
// to table (pivotTableQuery), the select list when one is given (the SetSelects call
// allPivotIDs makes first), the pivot scope replayed through
// applyOnPivotQueryToQueryBare (a nil scope is the adapter's own no-op), then each predicate
// appended through the very addWhere call pivotWhere makes.
//
// The scope replays BARE here - the row primitives are Laravel's newPivotQuery, whose recorded
// pivot wheres reach the statement with the raw (unqualified) column - while the relation read
// path (applyOnPivotQueryToQuery) keeps the pivot-table qualifier, the shape wherePivot applies to
// the relation query. Oracle v12.55.1, executed, /tmp/c27_pivot_qualification_probe.php: the
// pivot-row statements carry `... where "role" = ? ...` (U3/D4/S3/T3), the relation read E3
// carries `"c27_post_tag"."role" = ?`.
//
// The scope's clauses sit ahead of the predicates in the compiled where clause. That is the order
// the statements have always carried: the predicates used to wait on the ORM's internal where
// list and joined the builder when the statement compiled, after the scope had written its
// clauses straight to it. Now that every condition is written to the builder when it is called,
// the scope is replayed first so the compiled statement is byte-identical.
func (r *OrmBuilder) scopedRowQuery(table string, columns []string, wheres []relations.RowWhere, scope contractsorm.PivotCallback) *OrmBuilder {
	query := r.pivotTableQuery(table)
	if len(columns) > 0 {
		selects := make([]any, 0, len(columns))
		for _, column := range columns {
			selects = append(selects, column)
		}
		query.query.SetSelects(selects)
	}
	if r.relation != nil && (len(r.relation.pivotCallWheres) > 0 || len(r.relation.pivotCallWhereIns) > 0 || len(r.relation.pivotCallWhereNulls) > 0) {
		var recorder pivotBucketRecorder
		if scope != nil {
			scope(&recorder)
		}
		var current contractsorm.EngineQuery = query
		for _, clause := range recorder.pivotWheres {
			current = clause(current)
		}
		for _, clause := range r.relation.pivotCallWheres {
			current = clause(current)
		}
		for _, clause := range recorder.pivotWhereIns {
			current = clause(current)
		}
		for _, clause := range r.relation.pivotCallWhereIns {
			current = clause(current)
		}
		for _, clause := range recorder.pivotWhereNulls {
			current = clause(current)
		}
		for _, clause := range r.relation.pivotCallWhereNulls {
			current = clause(current)
		}
		if b, ok := ormBuilderOf(current); ok {
			query = b
		}
	} else if scoped, ok := applyOnPivotQueryToQueryBare(r.queryGrammar, query, pivotScopeDescriptor(table, scope)).(*OrmBuilder); ok {
		query = scoped
	}
	for _, where := range wheres {
		query = query.pivotWhere(where.Query, where.Args...)
	}

	return query
}

type pivotBucketRecorder struct {
	pivotWheres     []func(contractsorm.EngineQuery) contractsorm.EngineQuery
	pivotWhereIns   []func(contractsorm.EngineQuery) contractsorm.EngineQuery
	pivotWhereNulls []func(contractsorm.EngineQuery) contractsorm.EngineQuery
}

func (p *pivotBucketRecorder) Where(column string, args ...any) contractsorm.PivotQuery {
	copiedArgs := append([]any(nil), args...)
	p.pivotWheres = append(p.pivotWheres, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.Where(column, copiedArgs...)
	})
	return p
}

func (p *pivotBucketRecorder) WhereIn(column string, values any) contractsorm.PivotQuery {
	p.pivotWhereIns = append(p.pivotWhereIns, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.WhereIn(column, values)
	})
	return p
}

func (p *pivotBucketRecorder) WhereNotIn(column string, values any) contractsorm.PivotQuery {
	p.pivotWhereIns = append(p.pivotWhereIns, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.WhereNotIn(column, values)
	})
	return p
}

func (p *pivotBucketRecorder) WhereNull(column string) contractsorm.PivotQuery {
	p.pivotWhereNulls = append(p.pivotWhereNulls, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.WhereNull(column)
	})
	return p
}

func (p *pivotBucketRecorder) WhereNotNull(column string) contractsorm.PivotQuery {
	p.pivotWhereNulls = append(p.pivotWhereNulls, func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
		return q.WhereNotNull(column)
	})
	return p
}

// pivotScopeDescriptor carries exactly the two descriptor fields the pivot-scope adapter reads —
// the qualifier table and the callback — so the row primitives replay a scope through the one
// adapter the workers use (applyOnPivotQueryToQueryBare / findMapsCompiled) without a full
// descriptor.
func pivotScopeDescriptor(table string, scope contractsorm.PivotCallback) *relationDescriptor {
	return &relationDescriptor{PivotTable: table, OnPivotQuery: scope}
}

// --- gorm-bound helpers the relations package cannot reach (cycle) or duplicate (single source) -

// IsIgnoringTouch reports whether a model's class ignores touches in this builder's session.
func (r *OrmBuilder) IsIgnoringTouch(model any) bool {
	class := databaseorm.StructTypeOf(model)
	if class == nil {
		return false
	}
	if !databaseorm.CarriesUpdatedAt(class) {
		return true
	}
	if r != nil && r.ignoringAllTouch {
		return true
	}
	var ignored []reflect.Type
	if r != nil {
		ignored = r.ignoringTouchTypes
	}

	return databaseorm.IsIgnoringTouch(model, ignored...)
}

// MorphAliasOf reports the morph alias a model registers through MorphClass() or the morph map,
// without the table-name fallback — resolveMorphAlias.
func (r *OrmBuilder) MorphAliasOf(model any) (string, bool, error) {
	return relations.ResolveMorphAlias(model)
}

// IsUniqueConstraintViolation reports whether err is a unique-constraint violation the way each
// supported connection classifies one — isUniqueConstraintViolation.
func (r *OrmBuilder) IsUniqueConstraintViolation(err error) bool {
	return isUniqueConstraintViolation(err)
}

// InverseWriteBackName reports the inverse relation name a relation write links the child back
// to — inverseWriteBackName: the live chaperone state when this builder carries one (installed at
// wrap time; WithoutChaperone / WithoutInverse clear it to ""), the declared name otherwise.
func (r *OrmBuilder) InverseWriteBackName(declared string) string {
	if state := r.inverseState(); state != nil {
		return state.relation
	}

	return declared
}

// SetRelation stores value on model's relation field by name — the setRelationField call
// applyInverseRelationToCreated makes, with the same guards: model and value must both be non-nil
// pointers (model to a struct), any other shape is the no-op. value is passed as the pointer it
// is, which is what inverseParentRef yields for an addressable parent.
func (r *OrmBuilder) SetRelation(model any, relation string, value any) error {
	target := reflect.ValueOf(model)
	if !target.IsValid() || target.Kind() != reflect.Pointer || target.IsNil() {
		return nil
	}
	target = target.Elem()
	if target.Kind() != reflect.Struct {
		return nil
	}

	related := reflect.ValueOf(value)
	if !related.IsValid() || related.Kind() != reflect.Pointer || related.IsNil() {
		return nil
	}

	return setRelationField(target, relation, []reflect.Value{related})
}

// PrimaryKey reads model's primary key through the parsed schema — W10, the
// parseSchema(model).PrimaryFields[0] read FindOrNewRelation's found-check and touchIfTouching's
// WHERE anchor make: the first primary-key column, whether that field holds its Go zero
// (schemaField.ValueOf's flag) and whether the schema carries a primary key at all. The value is
// read off the struct the way readParentColumn addresses it (a pointer is dereferenced once).
func (r *OrmBuilder) PrimaryKey(model any) (string, bool, bool, error) {
	schema, err := parseSchema(model)
	if err != nil {
		return "", true, false, err
	}
	if len(schema.PrimaryFields) == 0 {
		return "", true, false, nil
	}
	field := schema.PrimaryFields[0]
	value := reflect.ValueOf(model)
	if value.Kind() == reflect.Pointer {
		value = value.Elem()
	}
	_, isZero := field.ValueOf(r.ctx, value)

	return field.DBName, isZero, true, nil
}

// LiveRelationQuery returns a clone of r when r already backs (parent, relation), preserving live
// chained constraints (Where, WithTrashed, WithTrashedParents, RemoveScope, WithPivot, As,
// WherePivot*), or falls back to newRelationQuery(parent, relation) on unscoped root builders.
func (r *OrmBuilder) LiveRelationQuery(parent any, relation string) contractsorm.EngineQuery {
	if r.relation != nil && r.relation.liveName == relation && sameModel(r.relation.liveParent, parent) {
		return r.cloneInternal()
	}

	return r.newRelationQuery(parent, relation)
}

// RelatedModelQuery returns a fresh related-model query preserving related's global scopes and
// session flags without relation joins.
func (r *OrmBuilder) RelatedModelQuery(related any) contractsorm.EngineQuery {
	return r.relatedQuery(related)
}

// SeedNewModel seeds DefaultAttributes() and overlays WithAttributes pending attributes onto unset
// fields of dest, returning any zero-valued pending DB column names.
func (r *OrmBuilder) SeedNewModel(dest any) ([]string, error) {
	return r.applyDefaultsAndPendingAttributes(dest)
}

// CreateRelationRecord inserts dest on a clean relation create session preserving pending
// attributes and registering zeroCols in WithZero.
func (r *OrmBuilder) CreateRelationRecord(dest any, zeroCols []string) error {
	session := r.relationCreateSession()
	if len(zeroCols) > 0 {
		session.WithZero(zeroCols...)
	}

	return session.Create(dest)
}

// WithPivotClauses returns an internal clone carrying call-time pivot replay buckets.
func (r *OrmBuilder) WithPivotClauses(wheres, whereIns, whereNulls []func(contractsorm.EngineQuery) contractsorm.EngineQuery) relations.Builder {
	cloned := r.cloneInternal()
	state := cloned.ensureRelationState()
	state.pivotCallWheres = append([]func(contractsorm.EngineQuery) contractsorm.EngineQuery(nil), wheres...)
	state.pivotCallWhereIns = append([]func(contractsorm.EngineQuery) contractsorm.EngineQuery(nil), whereIns...)
	state.pivotCallWhereNulls = append([]func(contractsorm.EngineQuery) contractsorm.EngineQuery(nil), whereNulls...)

	return cloned
}

// TouchTimestampOf resolves model's automatic updated-at column name and schema-typed timestamp.
func (r *OrmBuilder) TouchTimestampOf(model any) (string, any, bool, error) {
	return touchedUpdatedAtStamp(model, carbon.Now().StdTime())
}

// TouchMany2ManyRelated touches related rows attached to parent through relation via
// BelongsToMany::touch() semantics, honouring OnPivotQuery, call-time pivot clauses, and related
// global scopes.
func (r *OrmBuilder) TouchMany2ManyRelated(parent any, relation string) error {
	desc, err := relations.ResolveRelation(parent, relation)
	if err != nil {
		return err
	}
	if desc.RelatedModel == nil || r.IsIgnoringTouch(desc.RelatedModel) {
		return nil
	}
	updatedCol, err := touchedUpdatedAtColumn(desc.RelatedModel)
	if err != nil || updatedCol == "" {
		return err
	}
	parentVal, err := readParentColumn(r, parent, desc.PivotParentRef.PrimaryColumn)
	if err != nil {
		return err
	}
	wheres := []relations.RowWhere{{
		Query: fmt.Sprintf("%s = ?", r.Ident(desc.PivotTable, desc.PivotParentRef.ForeignColumn)),
		Args:  []any{parentVal},
	}}
	if desc.Kind == relKindMorphToMany && desc.MorphTypeColumn != "" {
		wheres = append(wheres, relations.RowWhere{
			Query: fmt.Sprintf("%s = ?", r.Ident(desc.MorphTypeColumn)),
			Args:  []any{desc.MorphValue},
		})
	}
	rows, err := r.SelectRows(desc.PivotTable, []string{desc.PivotRelatedRef.ForeignColumn}, wheres, desc.OnPivotQuery)
	if err != nil || len(rows) == 0 {
		return err
	}
	ids := make([]any, 0, len(rows))
	for _, row := range rows {
		if id, exists := row[desc.PivotRelatedRef.ForeignColumn]; exists && id != nil {
			ids = append(ids, id)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	_, err = r.relatedQuery(desc.RelatedModel).WhereKey(ids).Touch()

	return err
}

// SyncRelationField best-effort updates or clears model's exported struct field named relation in
// memory without failing when model has no exported field by that name.
func (r *OrmBuilder) SyncRelationField(model any, relation string, value any) {
	if model == nil || relation == "" {
		return
	}
	target := reflect.ValueOf(model)
	if !target.IsValid() || target.Kind() != reflect.Pointer || target.IsNil() {
		return
	}
	target = target.Elem()
	if target.Kind() != reflect.Struct {
		return
	}
	field, ok := findExportedFieldByName(target, relation)
	if !ok || !field.IsValid() || !field.CanSet() {
		return
	}

	if value == nil || relationOwnerIsNil(value) {
		field.Set(reflect.Zero(field.Type()))
		return
	}

	rv := reflect.ValueOf(value)
	switch field.Kind() {
	case reflect.Pointer:
		if rv.Type() == field.Type() {
			field.Set(rv)
		} else if rv.Kind() == reflect.Pointer && rv.Type().Elem() == field.Type().Elem() {
			field.Set(rv)
		} else if rv.Kind() == reflect.Struct && rv.Type() == field.Type().Elem() {
			ptr := reflect.New(rv.Type())
			ptr.Elem().Set(rv)
			field.Set(ptr)
		}
	case reflect.Interface:
		if field.Type().NumMethod() == 0 || rv.Type().Implements(field.Type()) {
			field.Set(rv)
		}
	case reflect.Struct:
		if rv.Kind() == reflect.Pointer && !rv.IsNil() && rv.Type().Elem() == field.Type() {
			field.Set(rv.Elem())
		} else if rv.Type() == field.Type() {
			field.Set(rv)
		}
	}
}

func (r *OrmBuilder) liveRelationWriteClone(relatedModel any) *OrmBuilder {
	write := r.fresh()
	write.model = r.model
	write.targetModel = r.targetModel
	if write.model == nil && relatedModel != nil {
		write.model = relatedModel
	}
	write.withoutEvents = r.withoutEvents
	write.withoutTimestamps = r.withoutTimestamps
	write.withoutTouch = r.withoutTouch
	write.ignoringAllTouch = r.ignoringAllTouch
	write.ignoringTouchTypes = slices.Clone(r.ignoringTouchTypes)
	write.explicitConnection = r.explicitConnection
	write.withZero = slices.Clone(r.withZero)
	write.omit = slices.Clone(r.omit)
	write.pendingAttributes = maps.Clone(r.pendingAttributes)
	write.scopes = slices.Clone(r.scopes)
	write.removedScopes = slices.Clone(r.removedScopes)
	if !slices.Contains(write.removedScopes, contractsorm.SoftDeletableHasManyThrough) {
		write.removedScopes = append(write.removedScopes, contractsorm.SoftDeletableHasManyThrough)
	}

	return write
}

func (r *OrmBuilder) mergePendingIntoUpsertValues(values any) any {
	if len(r.pendingAttributes) == 0 || values == nil {
		return values
	}
	if row, ok := values.(map[string]any); ok {
		merged := make(map[string]any, len(r.pendingAttributes)+len(row))
		maps.Copy(merged, r.pendingAttributes)
		maps.Copy(merged, row)
		return merged
	}
	if rows, ok := values.([]map[string]any); ok {
		out := make([]map[string]any, len(rows))
		for i, row := range rows {
			merged := make(map[string]any, len(r.pendingAttributes)+len(row))
			maps.Copy(merged, r.pendingAttributes)
			maps.Copy(merged, row)
			out[i] = merged
		}
		return out
	}

	return values
}

// UpsertLiveRelation runs Upsert on a write clone of r preserving connection, scopes,
// WithAttributes, WithoutTimestamps, WithZero, and Omit without relation JOIN/WHERE clauses.
func (r *OrmBuilder) UpsertLiveRelation(values any, uniqueBy []string, update ...any) (*dbcontract.Result, error) {
	if err := r.err(); err != nil {
		return nil, err
	}
	write := r.liveRelationWriteClone(r.parentModel())

	return write.Upsert(r.mergePendingIntoUpsertValues(values), uniqueBy, update...)
}
