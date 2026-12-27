package gorm

import (
	"github.com/gradii/framework/contracts/log"
	basedb "github.com/gradii/framework/database/db"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/errors"
)

// ToSql reports the statement a query would run, without running it.
//
// GORM used to report these by running its own builder in a dry-run session, so what a caller saw was
// GORM's idea of the statement. They are compiled here instead, through the same path the ORM executes,
// so the reported statement is the one that would actually run — dialect placeholders and all.
type ToSql struct {
	log   log.Log
	query *OrmBuilder
	raw   bool
}

// NewToSql previews query. The preview compiles from a copy, so rendering a statement - First's
// limit, Find's key condition - never changes the query it describes.
func NewToSql(query *OrmBuilder, log log.Log, raw bool) *ToSql {
	return &ToSql{
		log:   log,
		query: query.cloneInternal(),
		raw:   raw,
	}
}

func (r *ToSql) Count() string {
	query := r.query.bindConnection()

	statement, bindings, err := query.compileAggregate("count", nil)

	return r.render(query, statement, bindings, err)
}

func (r *ToSql) Create(value any) string {
	query := r.query.forTarget(value)

	records, err := query.insertRecords(value)
	if err != nil {
		return r.render(query, "", nil, err)
	}

	statement, bindings, err := query.compileInsertAll(records)

	return r.render(query, statement, bindings, err)
}

func (r *ToSql) Delete(dests ...any) string {
	dest, targetModel, err := normalizeDeleteDests(dests)
	if err != nil {
		return r.render(r.query, "", nil, err)
	}

	var (
		origModel = r.query.model
		query     *OrmBuilder
	)

	if targetModel != nil {
		query = r.query.forTarget(targetModel)
	} else {
		query = r.query.bindConnection()
	}

	if err := query.ensureDeleteWhere(origModel, dest, len(dests) > 0); err != nil {
		return r.render(query, "", nil, err)
	}

	if column, ok := query.softDeleteColumn(); ok {
		assignKey := query.qualifiedSoftDeleteAssignmentKey(column)
		assignments, err := query.updateAssignments(map[string]any{assignKey: query.softDeleteValue()})
		if err != nil {
			return r.render(query, "", nil, err)
		}

		statement, bindings, err := query.compileSoftDeleteUpdateWith(assignments, origModel, dest)

		return r.render(query, statement, bindings, err)
	}

	statement, bindings, err := query.compileDeleteWith(origModel, dest)

	return r.render(query, statement, bindings, err)
}

func (r *ToSql) Find(dest any, conds ...any) string {
	if len(conds) == 1 && isSlice(conds[0]) && !isBinaryKey(conds[0]) && isSlicePointer(dest) {
		keys, _ := r.query.keyValues(conds[0])
		if len(keys) == 0 {
			return ""
		}
	}
	if !r.query.allowsEmptyStringFindKey(dest, conds) {
		if err := filterFindConditions(conds...); err != nil {
			return r.render(r.query, "", nil, err)
		}
	}

	var query *OrmBuilder
	if len(conds) == 0 {
		query = r.query.forTarget(dest)
	} else {
		query = r.query.forTarget(dest).cloneInternal()
		query = query.withFindConditionsFor(dest, conds)
		if isScalarFindKey(conds) && !isSlicePointer(dest) {
			query.query.Limit(1)
		}
	}
	query = query.applyScopes()

	statement, bindings, err := query.compileSelect()

	return r.render(query, statement, bindings, err)
}

func (r *ToSql) First(dest any) string {
	query := r.query.forTarget(dest).cloneInternal()
	query.query.Limit(1)
	query = query.applyScopes()

	statement, bindings, err := query.compileSelect()

	return r.render(query, statement, bindings, err)
}

func (r *ToSql) ForceDelete(dests ...any) string {
	dest, targetModel, err := normalizeDeleteDests(dests)
	if err != nil {
		return r.render(r.query, "", nil, err)
	}

	var (
		origModel = r.query.model
		query     *OrmBuilder
	)

	if targetModel != nil {
		query = r.query.forTarget(targetModel)
	} else {
		query = r.query.bindConnection()
	}

	if err := query.err(); err != nil {
		return r.render(query, "", nil, err)
	}
	if len(dests) > 0 {
		if _, keys := query.modelKey(dest); len(keys) == 0 && !query.hasWhereConditions(query.query) {
			return r.render(query, "", nil, errors.OrmMissingWhereClause)
		}
	}

	statement, bindings, err := query.compileForceDeleteWith(origModel, dest)

	return r.render(query, statement, bindings, err)
}

// Get looks a model up, which is the same statement Find reports without conditions.
func (r *ToSql) Get(dest any) string {
	return r.Find(dest)
}

func (r *ToSql) Pluck(column string, dest any) string {
	query := r.query.forReadTarget(dest).applyScopes().bindConnection()

	query = query.withoutThroughReadSelect().withoutPivotReadSelect()

	statement, bindings, err := query.compileOnceWithColumns([]any{column})

	return r.render(query, statement, bindings, err)
}

func (r *ToSql) Save(dest any) string {
	origModel := r.query.model
	query := r.query.forTarget(dest)
	if !query.hasPrimaryKey(dest) {
		records, err := query.insertRecords(dest)
		if err != nil {
			return r.render(query, "", nil, err)
		}

		statement, bindings, err := query.compileInsertAll(records)

		return r.render(query, statement, bindings, err)
	}

	assignments, err := query.saveAssignments(dest)
	if err != nil {
		return r.render(query, "", nil, err)
	}

	if len(assignments) == 0 {
		return ""
	}

	if !query.hasWhereConditions(query.query) {
		query = query.cloneInternal().RemoveAllScopes().(*OrmBuilder)
	}

	statement, bindings, err := query.compileUpdateScoped(assignments, origModel, dest, true)

	return r.render(query, statement, bindings, err)
}

func (r *ToSql) Sum(column string, dest any) string {
	query := r.query.forReadTarget(dest)

	statement, bindings, err := query.compileAggregate("sum", []any{column})

	return r.render(query, statement, bindings, err)
}

func (r *ToSql) Update(column any, value ...any) string {
	if _, ok := column.(string); !ok && len(value) > 0 {
		return ""
	}

	query := r.query.bindConnection()
	if hasStringColumns(query.query.Selects()) && len(query.omit) > 0 {
		return r.render(query, "", nil, errors.OrmQuerySelectAndOmitsConflict)
	}

	values := column
	if name, ok := column.(string); ok && len(value) > 0 {
		values = map[string]any{name: value[0]}
	}

	assignments, err := query.updateAssignments(values)
	if err != nil {
		return r.render(query, "", nil, err)
	}
	if len(assignments) == 0 {
		return ""
	}

	statement, bindings, err := query.compileUpdateScoped(assignments, query.model, nil, false)

	return r.render(query, statement, bindings, err)
}

// render returns the statement in the form the caller asked for, or reports why it could not be built.
func (r *ToSql) render(query *OrmBuilder, statement string, bindings []any, err error) string {
	if err != nil {
		if r.log != nil {
			r.log.Errorf("failed to get sql: %v", err)
		}

		return ""
	}

	driver := r.query.dbConfig.Driver
	if query != nil && query.dbConfig.Driver != "" {
		driver = query.dbConfig.Driver
	}

	statement = querybuilder.ReplacePlaceholdersForBindings(statement, driver, len(bindings))
	if r.raw {
		return basedb.Explain(statement, bindings...)
	}

	return statement
}
