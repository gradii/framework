package gorm

import (
	"database/sql"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"

	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/internal/scan"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
)

// This file ports the Eloquent\Builder conveniences that have a counterpart in this ORM's shape:
// the key-scoped wheres, the timestamp orderings, the single-value and single-row reads, the
// pending attributes a builder remembers for the models it creates, and the atomic column writes.
// Each is a thin layer over a method the ORM already has, which is also what it is in Laravel.

// --- primary key wheres -------------------------------------------------------------------------

// WhereKey constrains the query to the row(s) with the given primary key. Mirrors Builder::whereKey:
// a model stands for its own key, a slice for several keys, and the column is qualified by the
// model's table so a joined statement still compares the model's own id.
func (r *OrmBuilder) WhereKey(id any) contractsorm.EngineQuery {
	return r.whereKey(id, false)
}

// WhereKeyNot excludes the row(s) with the given primary key. Mirrors Builder::whereKeyNot.
func (r *OrmBuilder) WhereKeyNot(id any) contractsorm.EngineQuery {
	return r.whereKey(id, true)
}

// Except excludes the given models by primary key. Mirrors Builder::except, which is whereKeyNot
// over the models' keys.
func (r *OrmBuilder) Except(models any) contractsorm.EngineQuery {
	return r.whereKey(models, true)
}

func (r *OrmBuilder) whereKey(id any, not bool) contractsorm.EngineQuery {
	return r.whereKeyFor(nil, id, not)
}

func (r *OrmBuilder) whereKeyFor(dest any, id any, not bool) contractsorm.EngineQuery {
	column := r.qualifiedPrimaryKeyColumnFor(dest)
	if column == "" {
		return r.withError(errors.OrmQueryPrimaryKeyNotFound.Args(modelName(r.resolveModel(dest))))
	}

	keys, isList := r.keyValues(id)
	if isList {
		if not {
			return r.WhereNotIn(column, keys)
		}

		return r.WhereIn(column, keys)
	}

	operator := "="
	if not {
		operator = "!="
	}

	var key any
	if len(keys) == 1 {
		key = keys[0]
	}

	return r.Where(column, operator, key)
}

// tableQualifier returns the active table qualifier for the builder's model: the self-join alias
// when this builder scopes an aliased existence subquery, or table otherwise.
func (r *OrmBuilder) tableQualifier(table string) string {
	if r.existenceAlias != "" {
		return r.existenceAlias
	}

	return table
}

// qualifiedPrimaryKeyColumn returns the model's first primary key column prefixed with its active
// table qualifier, unquoted ("users.id"), or "" when the model declares none.
func (r *OrmBuilder) qualifiedPrimaryKeyColumn() string {
	return r.qualifiedPrimaryKeyColumnFor(nil)
}

func (r *OrmBuilder) qualifiedPrimaryKeyColumnFor(dest any) string {
	model := r.resolveModel(dest)
	if model == nil {
		return ""
	}

	schema, err := parseSchemaWithTable(model, r.declaredTable())
	if err != nil || len(schema.PrimaryFields) == 0 {
		return ""
	}

	qualifier, err := r.effectiveTableQualifier(model)
	if err != nil || qualifier == "" {
		qualifier = schema.Table
	}

	return qualifier + "." + schema.PrimaryFields[0].DBName
}

// keyValues reads the key(s) an argument stands for. A model yields its primary key, read through
// the model's schema so an untagged ID column counts as the key the way it does everywhere else in
// the ORM; a slice of models or of scalars yields one key per element; and a scalar yields itself.
// The second result reports whether the argument was a list, which chooses IN over equality.
func (r *OrmBuilder) keyValues(id any) ([]any, bool) {
	if id == nil {
		return []any{nil}, false
	}
	if isBinaryKey(id) {
		return []any{normalizeBinaryKeyValue(id)}, false
	}

	reflected := reflect.Indirect(reflect.ValueOf(id))
	if !reflected.IsValid() {
		return []any{nil}, false
	}
	if isColumnType(reflected.Type()) {
		return []any{normalizeBinaryKeyValue(id)}, false
	}

	switch reflected.Kind() {
	case reflect.Slice, reflect.Array:
		keys := make([]any, 0, reflected.Len())
		for index := 0; index < reflected.Len(); index++ {
			elem := reflected.Index(index)
			if elem.Kind() == reflect.Interface && !elem.IsNil() {
				elem = elem.Elem()
			}
			element := reflect.Indirect(elem)
			if !element.IsValid() {
				continue
			}
			if element.Kind() == reflect.Struct && !isColumnType(element.Type()) {
				if _, key := r.valueKey(element); len(key) > 0 {
					keys = append(keys, key...)
				}

				continue
			}
			keys = append(keys, normalizeBinaryKeyValue(elem.Interface()))
		}

		return keys, true
	case reflect.Struct:
		_, key := r.valueKey(reflected)
		if len(key) == 0 {
			return []any{nil}, false
		}

		return key, false
	default:
		return []any{normalizeBinaryKeyValue(id)}, false
	}
}

// --- timestamp orderings ------------------------------------------------------------------------

// Latest orders by the column descending, defaulting to the model's created-at column. Mirrors
// Builder::latest.
func (r *OrmBuilder) Latest(column ...string) contractsorm.EngineQuery {
	return r.orderByTimestamp(column, "desc")
}

// Oldest orders by the column ascending, defaulting to the model's created-at column. Mirrors
// Builder::oldest.
func (r *OrmBuilder) Oldest(column ...string) contractsorm.EngineQuery {
	return r.orderByTimestamp(column, "asc")
}

func (r *OrmBuilder) orderByTimestamp(column []string, direction string) contractsorm.EngineQuery {
	name := ""
	if len(column) > 0 {
		name = column[0]
	}
	if name == "" {
		// Laravel falls back to the literal created_at when the model declares none.
		name = r.createdAtColumn()
		if name == "" {
			name = "created_at"
		}
	}

	return r.OrderBy(name, direction)
}

// createdAtColumn returns the column stamped only on insert, which is the model's created-at
// column, or "" when the model declares none.
func (r *OrmBuilder) createdAtColumn() string {
	schema := r.insertSchema()
	if schema == nil {
		return ""
	}

	return schemaCreatedAtColumn(schema)
}

// schemaCreatedAtColumn scans a parsed schema for the column stamped only on insert — the model's
// created-at column, "" when the schema declares none.
func schemaCreatedAtColumn(schema *modelSchema) string {
	for _, field := range schema.Fields {
		if field.AutoCreateTime != 0 && field.AutoUpdateTime == 0 {
			return field.DBName
		}
	}

	return ""
}

// modelCreatedAtColumn resolves a model's created-at column from its schema — the column
// Relation::createdAt reads off the parent model (`$this->parent->getCreatedAtColumn()`,
// Relations/Relation.php:373; Eloquent's Model::getCreatedAtColumn reports static::CREATED_AT).
// "" when the model declares none.
func modelCreatedAtColumn(model any) (string, error) {
	schema, err := parseSchema(model)
	if err != nil {
		return "", err
	}

	return schemaCreatedAtColumn(schema), nil
}

// updatedAtColumn returns the column stamped on update, which is the model's updated-at column,
// or "" when the model declares none.
func (r *OrmBuilder) updatedAtColumn() string {
	schema := r.insertSchema()
	if schema == nil {
		return ""
	}

	return schemaUpdatedAtColumn(schema)
}

// schemaUpdatedAtColumn scans a parsed schema for the column stamped on update — the model's
// updated-at column, "" when the schema declares none.
func schemaUpdatedAtColumn(schema *modelSchema) string {
	for _, field := range schema.Fields {
		if field.AutoUpdateTime != 0 {
			return field.DBName
		}
	}

	return ""
}

// modelUpdatedAtColumn resolves a model's updated-at column from its schema — the column
// Relation::updatedAt reads off the parent model (`$this->parent->getUpdatedAtColumn()`,
// Relations/Relation.php:383; Eloquent's Model::getUpdatedAtColumn reports static::UPDATED_AT).
// "" when the model declares none.
func modelUpdatedAtColumn(model any) (string, error) {
	schema, err := parseSchema(model)
	if err != nil {
		return "", err
	}

	return schemaUpdatedAtColumn(schema), nil
}

// --- single-value and single-row reads --------------------------------------------------------

// Value retrieves one column of the first row, read back by the column's bare name. Mirrors
// Builder::value, which is first([$column]) — the scopes are applied before the onceWithColumns
// decision, exactly as in pluck() — so a selection the caller pre-set or a global scope wrote
// survives and the single column is installed only when the scoped query carries none (oracle
// pins in compileSingleColumnFirst).
func (r *OrmBuilder) Value(column string, dest any) error {
	_, err := r.ValueFound(column, dest)

	return err
}

func (r *OrmBuilder) ValueFound(column string, dest any) (bool, error) {
	destValue := reflect.ValueOf(dest)
	if destValue.Kind() != reflect.Pointer || destValue.IsNil() {
		return false, errors.DatabaseUnsupportedType.Args(reflect.TypeOf(dest).String(), "pointer")
	}

	scoped, statement, bindings, err := r.compileSingleColumnFirst(column)
	if err != nil {
		return false, err
	}

	if err := scoped.queryColumnValue(dest, column, statement, bindings); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}

		return false, err
	}

	return true, nil
}

// compileOnceWithColumns compiles a select with columns installed only when r carries no explicit
// select list — mirroring Laravel's Query\Builder::get($columns) ($original = $this->columns).
// An unowned shared builder is cloned once via cloneOwned() so concurrent callers never race on
// temporary select state, while an already-owned per-call builder mutates and restores in place.
func (r *OrmBuilder) compileOnceWithColumns(columns []any) (string, []any, error) {
	query := r
	var restore func()

	if query.query.Selects() == nil {
		if !query.owned {
			query = query.cloneOwned()
		}
		state := query.query.State()
		prevCols := state.Columns
		prevSelectBindings := state.Bindings["select"]
		prevRawSet := state.RawSQLSet
		prevRawSQL := state.RawSQL
		prevRawBindings := state.RawBindings
		query.query.SetSelects(columns)
		_ = query.query.SetBindings(nil, "select")
		query.query.ClearRawSQL()
		restore = func() {
			query.query.SetSelects(prevCols)
			state.Bindings["select"] = prevSelectBindings
			state.RawSQLSet = prevRawSet
			state.RawSQL = prevRawSQL
			state.RawBindings = prevRawBindings
		}
	}

	statement, bindings, err := query.compileSelect()
	if restore != nil {
		restore()
	}

	return statement, bindings, err
}

// compileSingleColumnFirst prepares and compiles the read Value and ValueOrFail share:
// first([$column]) with the select list narrowed to the column for this statement only and the
// read limited to one row. It runs on the Eloquent builder in Laravel, not the relation, so the
// through read's laravel_through_key alias is not appended: the oracle measures `select "title"
// from "posts" inner join "users" ... limit 1` for value() and for valueOrFail() alike, and a
// many-to-many read's alias list is dropped the same way (`select "email" from "users" inner join
// "friends" ... limit 1`).
func (r *OrmBuilder) compileSingleColumnFirst(column string) (*OrmBuilder, string, []any, error) {
	// Eloquent's value() and valueOrFail() read through first([$column]) -> limit(1)->get($columns):
	// the one-row limit is applied before get() runs applyScopes(), so the scopes run over it and a
	// scope's own limit() overrides the read's (oracle, illuminate/database v12.55.1, executed
	// against sqlite: a scope doing selectRaw('name')->limit(5) then value('users.email') compiles
	// `select name from "users" limit 5` and answers null, while value('users.name') reads "Taylor"
	// back; a scope doing limit(0) compiles `select "users"."email" from "users" limit 0`, answers
	// null, and makes valueOrFail throw ModelNotFoundException). The global scopes are applied
	// before onceWithColumns decides: a scope's select()/selectRaw() is already in the columns and
	// survives, and the single column is installed only when nothing is set then — the same
	// onceWithColumns guard pluck() uses (oracle, illuminate/database v12.55.1, executed against
	// sqlite: a scope doing selectRaw('name') then value('email') compiles `select name from "users"
	// limit 1` and answers null; scope select('name') + value('email') compiles `select "name" from
	// "users" limit 1` and answers null; select('id','email')->value('email') keeps `select "id",
	// "email" from "users" limit 1` and reads the email back by name; a withCount('posts') list is
	// kept as well and value('email') reads it back by name).
	// Mutate r in place with Limit(1), matching Laravel's Eloquent\Builder::value / valueOrFail
	// (`$this->first([$column])` -> `$this->limit(1)->get([$column])`), while the temporary
	// single-column select and relation select-rewrite suppression never leak onto r.
	r.query.Limit(1)

	scoped := r.withoutThroughReadSelect().withoutPivotReadSelect().bindConnection().applyScopes().bindConnection()

	statement, bindings, err := scoped.compileOnceWithColumns([]any{column})

	return scoped, statement, bindings, err
}

// queryColumnValue runs a compiled single-row read and sets dest to the requested column of the
// first row, the way Builder::value reads $result->{Str::afterLast($column, '.')} back from
// first([$column]). The row is keyed by its result columns' bare names (pluckRow), so the column is
// found whether the statement selected it alone, as part of a caller's select list, or as part of a
// scope's or a withCount list's; a kept list that does not carry it answers null, which leaves dest
// as it was. A read that matches no row reports sql.ErrNoRows, which Value answers like first()'s
// null and ValueOrFail as a model miss.
func (r *OrmBuilder) queryColumnValue(dest any, column string, statement string, bindings []any) error {
	rows, err := r.queryRows(statement, bindings)
	if err != nil {
		return err
	}
	defer errors.Ignore(rows.Close)

	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}

		return sql.ErrNoRows
	}

	resultColumns, err := rows.Columns()
	if err != nil {
		return err
	}

	row, err := pluckRow(resultColumns, rows)
	if err != nil {
		return err
	}

	name := stripTableForPluck(column)
	value, ok := row[name]
	if !ok {
		return nil
	}

	destValue := reflect.ValueOf(dest)
	destValue.Elem().Set(r.pluckValue(value, destValue.Elem().Type()))

	return nil
}

// Pluck retrieves a single column from the database, mirroring Laravel's pluck($column, $key): the
// select list becomes the plucked column — plus the key column when one is given — but only when
// the scoped query carries no selection, because Builder::pluck installs the pair through
// onceWithColumns, which writes the columns solely when they are null and restores them when the
// read completes: a select() the caller already wrote survives verbatim, and the installed pair
// lives only for this statement, so the query can still be executed afterwards (oracle,
// illuminate/database v12.55.1, executed against sqlite: select('name')->pluck('email') compiles
// `select "name" from "users"`; `$q->pluck('email'); $q->pluck('name')` compiles `select "email"
// from "users"` then `select "name" from "users"`). A WithCount / WithMax and the like counts as
// an installed select list too, because WithAggregate already wrote `from.*` and the subselect into
// the columns before pluck ran (oracle: withCount('posts')->pluck('email') compiles
// `select "users".*, (select count(*) ...) as "posts_count" from "users"`). The fold matches
// pluckFromArrayColumn, reading a row's columns by name, and a key equal to the column reuses the
// value (Laravel's onceWithColumns collapses that pair to a one-column select). dest receives the
// values, a pointer to a slice for the flat form or a pointer to a map keyed by the key column's
// values.
func (r *OrmBuilder) Pluck(column string, dest any, key ...string) error {
	keyColumn := ""
	if len(key) > 0 {
		keyColumn = key[0]
	}

	// The global scopes are folded in before the onceWithColumns decision, the way pluck() reads
	// through toBase() — applyScopes()->getQuery() — in Eloquent's Builder: a scope's
	// select()/selectRaw() is already in the columns when the decision runs (oracle,
	// illuminate/database v12.55.1, executed against sqlite: scope selectRaw('name') +
	// pluck('email') compiles `select name from "users"` and yields [null,null]; scope
	// select('name') + pluck('email') compiles `select "name" from "users"` and yields [null,null];
	// a keyed pluck('email','id') keeps the same scope-written list and folds {"":null}).
	query := r.bindConnection().applyScopes().bindConnection()

	destValue := reflect.ValueOf(dest)
	if destValue.Kind() != reflect.Pointer || destValue.IsNil() {
		return errors.DatabaseUnsupportedType.Args(reflect.TypeOf(dest).String(), "pointer to slice")
	}

	destType := destValue.Elem().Type()
	if keyColumn == "" {
		if destType.Kind() != reflect.Slice {
			return errors.DatabaseUnsupportedType.Args(reflect.TypeOf(dest).String(), "pointer to slice")
		}
	} else if destType.Kind() != reflect.Map {
		return errors.DatabaseUnsupportedType.Args(reflect.TypeOf(dest).String(), "pointer to map")
	}

	columns := []any{column}
	if keyColumn != "" && keyColumn != column {
		columns = append(columns, keyColumn)
	}

	// pluck() is forwarded to the Eloquent builder in Laravel, which writes its own select list —
	// or keeps the caller's — without going through the relation, so neither relation read's
	// aliases are appended: the oracle measures `select "title" from "posts" inner join "users"
	// ...` for a through read and `select "email" from "users" inner join "friends" ...` for a
	// many-to-many read.
	query = query.withoutThroughReadSelect().withoutPivotReadSelect()

	// onceWithColumns writes the columns only when the scoped query carries none, and restores them
	// once compilation completes (oracle: withCount('posts')->pluck('email') compiles `select
	// "users".*, (select count(*) ...) as "posts_count" from "users"`; `$q->pluck('email');
	// $q->pluck('name')` compiles `select "email" from "users"` then `select "name" from "users"`;
	// `pluck('email')` followed by `get()` compiles `select * from "users"`).
	statement, bindings, err := query.compileOnceWithColumns(columns)
	if err != nil {
		return err
	}

	rows, err := query.queryRows(statement, bindings)
	if err != nil {
		return err
	}
	defer errors.Ignore(rows.Close)

	// The fold reads each row's columns by name — the way pluckFromArrayColumn keys its results —
	// so the requested column is found whether it came from the pair installed above or from a
	// select list the caller pre-set; a column the statement did not carry reads as null, which
	// the Go destination holds as its zero value.
	resultColumns, err := rows.Columns()
	if err != nil {
		return err
	}
	valueKey := stripTableForPluck(column)
	keyKey := stripTableForPluck(keyColumn)

	// The scanned value is converted to the destination's type, because a driver may report a
	// column as a different but equivalent Go type than the destination holds.
	target := destValue.Elem()

	if keyColumn != "" {
		keyType := destType.Key()
		elementType := destType.Elem()

		if target.IsNil() {
			target.Set(reflect.MakeMap(destType))
		}

		for rows.Next() {
			row, err := pluckRow(resultColumns, rows)
			if err != nil {
				return err
			}

			target.SetMapIndex(query.pluckValue(row[keyKey], keyType), query.pluckValue(row[valueKey], elementType))
		}

		if err := rows.Err(); err != nil {
			return err
		}

		return nil
	}

	elementType := destType.Elem()
	for rows.Next() {
		row, err := pluckRow(resultColumns, rows)
		if err != nil {
			return err
		}

		target = reflect.Append(target, query.pluckValue(row[valueKey], elementType))
	}

	if err := rows.Err(); err != nil {
		return err
	}

	destValue.Elem().Set(target)

	return nil
}

// pluckRow scans one row into a column-keyed map, the way pluckFromArrayColumn reads a result row:
// the keys are the result columns' bare names, so the requested column is found whether the pluck
// installed the select list or a caller had already set one.
func pluckRow(columns []string, rows *sql.Rows) (map[string]any, error) {
	values := make([]any, len(columns))
	pointers := make([]any, len(columns))
	for index := range values {
		pointers[index] = &values[index]
	}

	if err := rows.Scan(pointers...); err != nil {
		return nil, err
	}

	row := make(map[string]any, len(columns))
	for index, name := range columns {
		row[stripTableForPluck(name)] = values[index]
	}

	return row, nil
}

// stripTableForPluck strips the table name or alias from a column identifier, mirroring Laravel's
// Builder::stripTableForPluck: a plucked result set is keyed by the bare column name only, so the
// requested `users.email` (or `users.email AS user_email`) and the driver's own column name land
// on the same key.
func stripTableForPluck(column string) string {
	lower := strings.ToLower(column)
	separator := "."
	if strings.Contains(lower, " as ") {
		separator = " as "
	}

	if index := strings.LastIndex(lower, separator); index != -1 {
		return column[index+len(separator):]
	}

	return column
}

// pluckValue converts a scanned column value to the destination's type, the way the flat pluck
// converts a column to its slice element; a value that cannot be converted stays the zero value of
// the target type.
func (r *OrmBuilder) pluckValue(value any, targetType reflect.Type) reflect.Value {
	element := reflect.New(targetType).Elem()
	if scan.IsTimestampType(targetType) {
		if err := scan.AssignFromDatabase(element, value, r.readTimezone()); err != nil {
			return reflect.Zero(targetType)
		}
		return element
	}
	if converted := castKey(value, targetType); converted != nil {
		convertedValue := reflect.ValueOf(converted)
		switch {
		case convertedValue.Type().AssignableTo(targetType):
			element.Set(convertedValue)
		case convertedValue.Type().ConvertibleTo(targetType):
			element.Set(convertedValue.Convert(targetType))
		}
	}

	return element
}

// Sole retrieves the one row the query matches. Mirrors BuildsQueries::sole: the statement mutates
// the receiver with limit 2 and runs get(), so no row and more than one row are each reported as
// their own error.
func (r *OrmBuilder) Sole(dest any) error {
	destValue := reflect.ValueOf(dest)
	if destValue.Kind() != reflect.Pointer || destValue.IsNil() {
		return errors.DatabaseUnsupportedType.Args(reflect.TypeOf(dest).String(), "pointer")
	}

	origModel := r.model
	r.query.Limit(2)
	scoped := r.forTarget(dest).applyScopes()

	statement, bindings, err := scoped.compileSelect()
	if err != nil {
		return err
	}

	sqlRows, err := scoped.queryRows(statement, bindings)
	if err != nil {
		return err
	}
	defer errors.Ignore(sqlRows.Close)

	rows := reflect.New(reflect.SliceOf(destValue.Elem().Type()))
	count, err := scoped.scanRows(sqlRows, rows.Interface())
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	errors.Ignore(sqlRows.Close)

	switch count {
	case 0:
		return scoped.modelNotFoundNoIdsError(dest)
	case 1:
		destValue.Elem().Set(rows.Elem().Index(0))
		if err := scoped.retrievedWith(origModel, dest); err != nil {
			return err
		}

		return scoped.ApplyAfterQueryCallbacks(dest)
	default:
		return errors.OrmMultipleRecordsFound.Args(count)
	}
}

// FindMany retrieves the rows whose primary key is one of ids. Mirrors Builder::findMany: an empty
// list reads nothing; otherwise whereKey(ids) mutates the query in place and Get reads the rows.
func (r *OrmBuilder) FindMany(dest any, ids []any, columns ...any) error {
	if len(ids) == 0 {
		return nil
	}

	scoped := r.whereKeyFor(dest, ids, false)
	query, ok := scoped.(*OrmBuilder)
	if !ok {
		return errors.OrmQueryInvalidModel.Args(fmt.Sprintf("%T", scoped))
	}

	return query.Get(dest, columns...)
}

// --- pending attributes -------------------------------------------------------------------------

// WithAttributes records attributes for every model the query creates and, unless asConditions is
// false, adds each as a where equality. Mirrors Builder::withAttributes. The attributes may be a map
// or a single column followed by its value; a trailing bool is asConditions.
func (r *OrmBuilder) WithAttributes(attributes any, args ...any) contractsorm.EngineQuery {
	asConditions := true
	mapping, ok := asColumnMap(attributes)
	if !ok {
		column, isString := attributes.(string)
		if !isString || len(args) == 0 {
			return r.withError(errors.OrmQueryInvalidParameter)
		}

		mapping = map[string]any{column: args[0]}
		args = args[1:]
	}
	if len(args) > 0 {
		if flag, isBool := args[len(args)-1].(bool); isBool {
			asConditions = flag
		}
	}

	if asConditions {
		for _, column := range slices.Sorted(maps.Keys(mapping)) {
			r.Where(r.qualifyColumn(column), mapping[column])
		}
	}

	if r.pendingAttributes == nil {
		r.pendingAttributes = make(map[string]any, len(mapping))
	}
	maps.Copy(r.pendingAttributes, mapping)

	return r
}

// QualifyColumn prefixes column with the model's table, mirroring Laravel's
// Builder::qualifyColumn() -> Model::qualifyColumn(). A column that already carries a table
// qualifier is returned unchanged.
func (r *OrmBuilder) QualifyColumn(column string) string {
	return r.qualifyColumn(column)
}

// QualifyColumns qualifies each column with the model's table, mirroring Laravel's
// Builder::qualifyColumns() -> Model::qualifyColumns().
func (r *OrmBuilder) QualifyColumns(columns []string) []string {
	out := make([]string, len(columns))
	for i, column := range columns {
		out[i] = r.qualifyColumn(column)
	}

	return out
}

// qualifyColumn prefixes a column with the model's table, as Model::qualifyColumn does, so a where
// written by a shortcut compares the model's own column when the statement also joins another
// table. A Go field name is resolved to its column first; a name that already carries a table, or a
// query with no model, is left as written.
func (r *OrmBuilder) qualifyColumn(column string) string {
	if strings.Contains(column, ".") {
		return column
	}

	declared := r.declaredTable()
	schema := r.insertSchema()
	resolved := resolveColumn(schema, column)

	if r.existenceAlias != "" {
		return r.existenceAlias + "." + resolved
	}
	if q := declaredTableQualifier(declared); q != "" {
		return q + "." + resolved
	}
	if schema != nil && schema.Table != "" && declared == "" {
		return schema.Table + "." + resolved
	}

	return resolved
}

// applyPendingAttributes writes the recorded attributes onto a model about to be created, as
// newModelInstance merges $pendingAttributes into the attributes it is given. The caller's own
// values win: an attribute the model already carries a non-zero value for is left alone, and so is
// a zero the query's WithZero list names, the only way a struct can say it carries that attribute.
// The Or* entry points name their map keys the same way (withZeroFor), so a false, 0 or null a
// caller passes there survives the merge a later create() runs. Eloquent: array_merge($pending,
// $attributes) and setForeignAttributesForCreate's array_key_exists; oracle v12.55.1, executed,
// /tmp/r15b/pending.php P1-P4, P7, R1-R8, R10.
func (r *OrmBuilder) applyPendingAttributes(dest any) error {
	if len(r.pendingAttributes) == 0 || dest == nil {
		return nil
	}

	reflected := reflect.Indirect(reflect.ValueOf(dest))
	if reflected.Kind() == reflect.Slice || reflected.Kind() == reflect.Array {
		for index := 0; index < reflected.Len(); index++ {
			element := reflected.Index(index)
			if element.Kind() != reflect.Pointer {
				element = element.Addr()
			}
			if err := r.applyPendingAttributes(element.Interface()); err != nil {
				return err
			}
		}

		return nil
	}

	if mapping, ok := asColumnMap(dest); ok {
		for column, value := range r.pendingAttributes {
			if _, present := mapping[column]; !present {
				mapping[column] = value
			}
		}

		return nil
	}

	schema, err := parseSchemaWithTable(dest, r.declaredTable())
	if err != nil {
		return err
	}

	for _, column := range slices.Sorted(maps.Keys(r.pendingAttributes)) {
		field, ok := schema.FieldsByName[column]
		if !ok {
			field, ok = schema.FieldsByDBName[column]
		}
		if !ok {
			continue
		}
		if _, zero := field.ValueOf(r.ctx, reflected); !zero || r.writesZero(schema, field.DBName) {
			continue
		}

		if err := field.Set(r.ctx, reflect.ValueOf(dest), r.pendingAttributes[column]); err != nil {
			return err
		}
	}

	return nil
}

// applyDefaultsAndPendingAttributes seeds DefaultAttributes() first and then overlays the query's
// WithAttributes pending attributes onto unset fields of dest, mirroring Eloquent's
// newModelInstance(): DefaultAttributes < WithAttributes < caller-supplied values. Zero-valued
// pending attributes (false, 0, "", nil) overwrite non-zero model defaults and return their DB
// column names so Create / CreateOrFirst include them in the INSERT statement.
func (r *OrmBuilder) applyDefaultsAndPendingAttributes(dest any) ([]string, error) {
	if dest == nil {
		return nil, nil
	}

	reflected := reflect.Indirect(reflect.ValueOf(dest))
	if reflected.Kind() == reflect.Slice || reflected.Kind() == reflect.Array {
		var zeroCols []string
		for index := 0; index < reflected.Len(); index++ {
			element := reflected.Index(index)
			if element.Kind() != reflect.Pointer {
				element = element.Addr()
			}
			cols, err := r.applyDefaultsAndPendingAttributes(element.Interface())
			if err != nil {
				return nil, err
			}
			for _, col := range cols {
				if !slices.Contains(zeroCols, col) {
					zeroCols = append(zeroCols, col)
				}
			}
		}

		return zeroCols, nil
	}

	if mapping, ok := asColumnMap(dest); ok {
		schema := r.insertSchema()
		callerKeys := make(map[string]bool, len(mapping))
		for k := range mapping {
			callerKeys[k] = true
			if schema != nil {
				callerKeys[resolveInsertColumn(schema, k)] = true
			}
		}
		if defaults := modelDefaultAttributes(r.parentModel()); len(defaults) > 0 {
			for _, k := range slices.Sorted(maps.Keys(defaults)) {
				col := k
				if schema != nil {
					col = resolveInsertColumn(schema, k)
				}
				if !callerKeys[k] && !callerKeys[col] {
					mapping[col] = defaults[k]
				}
			}
		}
		for _, k := range slices.Sorted(maps.Keys(r.pendingAttributes)) {
			col := k
			if schema != nil {
				col = resolveInsertColumn(schema, k)
			}
			if !callerKeys[k] && !callerKeys[col] {
				mapping[col] = r.pendingAttributes[k]
			}
		}

		return nil, nil
	}

	defaults := modelDefaultAttributes(dest)
	if len(defaults) == 0 && len(r.pendingAttributes) == 0 {
		return nil, nil
	}

	schema, err := parseSchemaWithTable(dest, r.declaredTable())
	if err != nil {
		return nil, err
	}

	callerProvided := make(map[string]bool, len(schema.Fields))
	for _, field := range schema.Fields {
		if _, zero := field.ValueOf(r.ctx, reflected); !zero || r.writesZero(schema, field.DBName) {
			callerProvided[field.DBName] = true
		}
	}

	if len(defaults) > 0 {
		for _, column := range slices.Sorted(maps.Keys(defaults)) {
			field, ok := schema.FieldsByName[column]
			if !ok {
				field, ok = schema.FieldsByDBName[column]
			}
			if !ok || callerProvided[field.DBName] {
				continue
			}

			if err := field.Set(r.ctx, reflect.ValueOf(dest), defaults[column]); err != nil {
				return nil, err
			}
		}
	}

	var pendingZeroCols []string
	if len(r.pendingAttributes) > 0 {
		for _, column := range slices.Sorted(maps.Keys(r.pendingAttributes)) {
			field, ok := schema.FieldsByName[column]
			if !ok {
				field, ok = schema.FieldsByDBName[column]
			}
			if !ok || callerProvided[field.DBName] {
				continue
			}

			pendingVal := r.pendingAttributes[column]
			if err := field.Set(r.ctx, reflect.ValueOf(dest), pendingVal); err != nil {
				return nil, err
			}
			actual, zero := field.ValueOf(r.ctx, reflected)
			if zero || pendingVal == nil || isZeroValue(actual) {
				if !slices.Contains(pendingZeroCols, field.DBName) {
					pendingZeroCols = append(pendingZeroCols, field.DBName)
				}
			}
		}
	}

	return pendingZeroCols, nil
}

func (r *OrmBuilder) withZeroColumns(columns []string) *OrmBuilder {
	target := r
	if !target.owned {
		target = target.cloneOwned()
	}
	if len(columns) > 0 {
		target.WithZero(columns...)
	}

	return target
}

// applyModelDefaults seeds DefaultAttributes() onto unset zero fields of a newly constructed model.
func (r *OrmBuilder) applyModelDefaults(dest any) error {
	if dest == nil {
		return nil
	}

	reflected := reflect.Indirect(reflect.ValueOf(dest))
	if reflected.Kind() == reflect.Slice || reflected.Kind() == reflect.Array {
		for index := 0; index < reflected.Len(); index++ {
			element := reflected.Index(index)
			if element.Kind() != reflect.Pointer {
				element = element.Addr()
			}
			if err := r.applyModelDefaults(element.Interface()); err != nil {
				return err
			}
		}

		return nil
	}

	if _, isMap := asColumnMap(dest); isMap {
		return nil
	}

	defaults := modelDefaultAttributes(dest)
	if len(defaults) == 0 {
		return nil
	}

	schema, err := parseSchemaWithTable(dest, r.declaredTable())
	if err != nil {
		return err
	}

	for _, column := range slices.Sorted(maps.Keys(defaults)) {
		field, ok := schema.FieldsByName[column]
		if !ok {
			field, ok = schema.FieldsByDBName[column]
		}
		if !ok {
			continue
		}
		if _, zero := field.ValueOf(r.ctx, reflected); !zero || r.writesZero(schema, field.DBName) {
			continue
		}

		if err := field.Set(r.ctx, reflect.ValueOf(dest), defaults[column]); err != nil {
			return err
		}
	}

	return nil
}

// --- atomic column writes -----------------------------------------------------------------------

// Increment adds amount (default 1) to the column of every matching row, refreshing the model's
// updated-at column and writing any extra values. Mirrors Builder::increment: args are an optional
// amount followed by an optional map of extra columns.
func (r *OrmBuilder) Increment(column string, args ...any) (*contractsdb.Result, error) {
	return r.step(column, "+", args)
}

// Decrement subtracts amount (default 1) from the column of every matching row, refreshing the
// model's updated-at column and writing any extra values. Mirrors Builder::decrement.
func (r *OrmBuilder) Decrement(column string, args ...any) (*contractsdb.Result, error) {
	return r.step(column, "-", args)
}

func (r *OrmBuilder) step(column, operator string, args []any) (*contractsdb.Result, error) {
	for _, arg := range args {
		if _, ok := asColumnMap(arg); ok {
			continue
		}
		if _, ok := numericString(arg); ok {
			continue
		}

		method := "increment"
		if operator == "-" {
			method = "decrement"
		}

		return nil, errors.OrmQueryIncrementNonNumeric.Args(arg, method)
	}

	// Laravel's addUpdatedAtColumn stamps updated_at unless the extra values already name it; the
	// ORM's update path does the same through addAutoUpdateTime, so the map goes straight in
	// (oracle v12.55.1, executed: /tmp/massupdate_scope_guard_probe.php quotes the stamp in the
	// increment SQL).
	//
	// The step runs on a shallow handle carrying withoutTouch: neither Builder::increment nor
	// Model::increment propagates touches (they never reach finishSave), while the model-update
	// branch the step shares with Update does; the shallow copy keeps the caller's query as it was.
	bound := r
	if !r.InTransaction() {
		bound = r.bindConnection()
	}
	stepped := *bound
	stepped.withoutTouch = true

	return stepped.Update(stepped.stepValues(column, operator, args))
}

// stepValues builds the assignment map an increment or decrement writes: the extra values, plus the
// column rewritten to a raw `<column> <op> <amount>` expression. An extra value naming the
// incremented column replaces the raw expression, the way incrementEach's
// `array_merge($columns, $extra)` lets the extra win. The arguments are the ones step has already
// validated.
func (r *OrmBuilder) stepValues(column, operator string, args []any) map[string]any {
	amount := "1"
	var extra map[string]any

	for _, arg := range args {
		if mapping, ok := asColumnMap(arg); ok {
			extra = mapping

			continue
		}
		if value, ok := numericString(arg); ok {
			amount = value
		}
	}

	resolved := resolveColumn(r.updateSchema(), column)
	values := map[string]any{
		resolved: querybuilder.Raw(r.queryGrammar.Wrap(resolved) + " " + operator + " " + amount),
	}
	// The extra values merge over the raw expression the way incrementEach ends in
	// `$this->update(array_merge($columns, $extra))`: an extra naming the incremented column
	// replaces the raw expression with the caller's value (oracle v12.55.1, executed:
	// /tmp/inc_extra_probe.php — `Builder::increment extra names the column` compiles
	// `update "users" set "count" = ?, "updated_at" = ?` and stores the extra value).
	maps.Copy(values, extra)

	return values
}

// numericString renders a numeric amount for the raw expression, refusing anything else the way
// Builder::increment refuses a non-numeric value.
func numericString(value any) (string, bool) {
	switch amount := value.(type) {
	case int:
		return strconv.Itoa(amount), true
	case int8, int16, int32, int64:
		return strconv.FormatInt(reflect.ValueOf(amount).Int(), 10), true
	case uint, uint8, uint16, uint32, uint64:
		return strconv.FormatUint(reflect.ValueOf(amount).Uint(), 10), true
	case float32:
		return strconv.FormatFloat(float64(amount), 'f', -1, 32), true
	case float64:
		return strconv.FormatFloat(amount, 'f', -1, 64), true
	default:
		return "", false
	}
}

// Touch sets the model's updated-at column, or the named column, to now on every matching row.
// Mirrors Builder::touch: a model without an updated-at column runs no statement and returns false
// (oracle v12.55.1, executed, /tmp/r15b/touch.php T1/T2), which this signature spells as a zero-row
// result and no error. A query with no model at all has no Laravel touch to mirror
// (DB::table('t')->touch() is a BadMethodCallException, T9) and reports the named error.
//
// On a query bound to a model — Model(m) — the touch also walks m's Touches owners once the row
// is stamped: Eloquent's Model::touch saves the model, so its save path runs touchOwners, while
// the unbound builder form only stamps, exactly as Builder::touch does.
func (r *OrmBuilder) Touch(column ...string) (*contractsdb.Result, error) {
	now := carbon.Now().StdTime()
	if len(column) == 0 || (len(column) == 1 && column[0] == "") {
		// Eloquent's Builder::touch reads usesTimestamps before it decides: an ignored model touches
		// nothing (Laravel's `return false`), rather than failing over a missing column.
		if !r.usesTimestamps(r.parentModel()) {
			return &contractsdb.Result{}, nil
		}
		schema := r.insertSchema()
		if schema == nil {
			return nil, errors.OrmQueryTimestampColumnNotFound.Args(modelName(r.parentModel()), "updated at")
		}
		name := schemaUpdatedAtColumn(schema)
		if name == "" {
			return &contractsdb.Result{}, nil
		}
		var stamp any = carbon.NewDateTime(carbon.FromStdTime(now))
		if field, ok := schema.FieldsByDBName[name]; ok {
			if typedStamp, err := field.timestampValue(now); err == nil {
				stamp = typedStamp
			}
		}

		return r.Update(map[string]any{name: stamp})
	}

	schema := r.updateSchema()
	assignments := make(map[string]any, len(column))
	for _, col := range column {
		if col == "" {
			continue
		}
		resolved := resolveColumn(schema, col)
		var stamp any = carbon.NewDateTime(carbon.FromStdTime(now))
		if schema != nil {
			if field, ok := schema.FieldsByDBName[resolved]; ok {
				if typedStamp, err := field.timestampValue(now); err == nil {
					stamp = typedStamp
				}
			}
		}
		assignments[resolved] = stamp
	}
	if len(assignments) == 0 {
		return &contractsdb.Result{}, nil
	}

	// Eloquent's Builder::touch($column) executes `$this->toBase()->update([$column => $time])`,
	// stamping only the requested custom columns without auto-adding updated_at.
	bound := r
	if !r.InTransaction() {
		bound = r.bindConnection()
	}
	custom := bound.cloneOwned()
	custom.withoutTimestamps = 1

	return custom.Update(assignments)
}

// Upsert inserts the rows, updating the listed columns of a row whose uniqueBy columns already
// exist. Mirrors Builder::upsert on a model: timestamps are added to every row, the created-at
// column is never in the update list, and the updated-at column always is.
func (r *OrmBuilder) Upsert(values any, uniqueBy []string, update ...any) (*contractsdb.Result, error) {
	query := r.bindConnection()

	// Determine which ModelWithUniqueIds columns were omitted/zero in the caller's input before
	// insertRecords / addUpsertUniqueIds auto-populates them, mirroring Eloquent\Builder::upsert
	// computing default $update columns prior to addUniqueIdsToUpsertValues.
	autoUniqueCols := query.autoGeneratedUpsertUniqueIdColumns(values)

	records, err := query.insertRecords(values)
	if err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return &contractsdb.Result{}, nil
	}

	query.addUpsertUniqueIds(records)
	// Eloquent's addTimestampsToUpsertValues stamps missing timestamp keys onto each row before
	// uniform column padding, so an explicit caller key (including map[string]any{"updated_at": nil})
	// is preserved rather than overwritten.
	if query.usesTimestamps(query.parentModel()) {
		query.addUpsertTimestamps(records)
	}
	records = uniformInsertRecords(records)

	updates, insertOnly, err := query.upsertUpdatesExcluding(records, update, autoUniqueCols)
	if err != nil {
		return nil, err
	}
	if insertOnly {
		statement, bindings, err := query.compileInsertAll(records)
		if err != nil {
			return nil, err
		}

		return query.execStatement(statement, bindings)
	}

	builder, _, err := query.compileBuilder(compileModeWrite, true)
	if err != nil {
		return nil, err
	}
	if from, ok := builder.State().From.(string); ok {
		if stripped := stripTableAlias(from); stripped != from {
			builder.From(stripped, "")
		}
	}

	statement, bindings := builder.ToUpsertSQL(records, uniqueBy, updates)
	if err := builder.Error(); err != nil {
		return nil, err
	}

	return query.execStatement(statement, bindings)
}

// autoGeneratedUpsertUniqueIdColumns reports which of the model's UniqueIds columns were not
// explicitly supplied by the caller in values (and will therefore be auto-generated on insert).
// In Eloquent\Builder::upsert (Builder.php:1283-1291), default $update columns are taken from
// array_keys(array_first($values)) before addUniqueIdsToUpsertValues injects generated UUIDs/ULIDs,
// so conflict updates preserve existing rows' primary keys instead of overwriting them.
func (r *OrmBuilder) autoGeneratedUpsertUniqueIdColumns(values any) map[string]bool {
	if values == nil {
		return nil
	}

	reflected := indirectValue(reflect.ValueOf(values))
	if !reflected.IsValid() {
		return nil
	}

	var rows []reflect.Value
	switch reflected.Kind() {
	case reflect.Slice, reflect.Array:
		if reflected.Len() == 0 {
			return nil
		}
		rows = make([]reflect.Value, 0, reflected.Len())
		for i := 0; i < reflected.Len(); i++ {
			item := reflected.Index(i)
			if item.Kind() == reflect.Interface && !item.IsNil() {
				item = item.Elem()
			}
			item = indirectValue(item)
			if item.IsValid() {
				rows = append(rows, item)
			}
		}
	case reflect.Map, reflect.Struct:
		rows = []reflect.Value{reflected}
	default:
		return nil
	}
	if len(rows) == 0 {
		return nil
	}

	model := r.parentModel()
	schema := r.insertSchema()
	if model == nil {
		for _, row := range rows {
			if row.Kind() == reflect.Struct {
				sample := reflect.New(row.Type()).Interface()
				model = sample
				schema, _ = parseSchemaWithTable(sample, r.declaredTable())
				break
			}
		}
	}

	u, ok := asModelWithUniqueIds(model)
	if !ok || !u.UsesUniqueIds() {
		return nil
	}

	rawCols := uniqueIdColumnsFor(u, schema)
	if len(rawCols) == 0 {
		return nil
	}

	uniqueCols := make([]string, 0, len(rawCols))
	for _, rawCol := range rawCols {
		col := resolveInsertColumn(schema, rawCol)
		if schema != nil {
			if _, exists := schema.FieldsByDBName[col]; !exists {
				if byName, okName := schema.FieldsByName[rawCol]; okName {
					col = byName.DBName
				}
			}
		}
		if col != "" && !slices.Contains(uniqueCols, col) {
			uniqueCols = append(uniqueCols, col)
		}
	}
	if len(uniqueCols) == 0 {
		return nil
	}

	supplied := make(map[string]bool, len(uniqueCols))
	for _, row := range rows {
		switch row.Kind() {
		case reflect.Map:
			mapping, ok := asColumnMap(row.Interface())
			if !ok {
				continue
			}
			for key, val := range mapping {
				col := resolveInsertColumn(schema, key)
				if slices.Contains(uniqueCols, col) && val != nil && !emptyKeyValue(derefKeyValue(val)) {
					supplied[col] = true
				}
			}
		case reflect.Struct:
			rowSchema, err := parseSchemaWithTable(row.Interface(), r.declaredTable())
			if err != nil {
				continue
			}
			for _, col := range uniqueCols {
				field, exists := rowSchema.FieldsByDBName[col]
				if !exists {
					continue
				}
				current, zero := field.ValueOf(r.ctx, row)
				if (!zero && !emptyKeyValue(derefKeyValue(current))) || r.explicitlyWritesZero(rowSchema, col) {
					supplied[col] = true
				}
			}
		}
	}

	excluded := make(map[string]bool)
	for _, col := range uniqueCols {
		if !supplied[col] {
			excluded[col] = true
		}
	}
	if len(excluded) == 0 {
		return nil
	}

	return excluded
}

// addUpsertTimestamps stamps the model's timestamp columns onto every row, the way
// addTimestampsToUpsertValues does: a value the caller supplied is kept.
func (r *OrmBuilder) addUpsertTimestamps(records []map[string]any) {
	schema := r.insertSchema()
	if schema == nil {
		return
	}

	now := carbon.Now()
	for _, field := range schema.Fields {
		if field.AutoCreateTime == 0 && field.AutoUpdateTime == 0 {
			continue
		}

		// The value takes the field's own representation: an integer field holds a Unix timestamp,
		// anything else the DateTime the rest of the write path stamps.
		var stamp any = carbon.NewDateTime(now)
		if isIntegerKeyType(field.FieldType) {
			stamp = now.Timestamp()
		}

		for _, record := range records {
			if _, exists := record[field.DBName]; !exists {
				record[field.DBName] = stamp
			}
		}
	}
}

// upsertUpdates resolves the update list the way addUpdatedAtToUpsertColumns does: no list means
// every inserted column except created-at, an explicit list is used as given, and updated-at joins
// either. An empty explicit list means insert only.
func (r *OrmBuilder) upsertUpdates(records []map[string]any, update []any) ([]core.UpsertUpdate, bool, error) {
	return r.upsertUpdatesExcluding(records, update, nil)
}

func (r *OrmBuilder) upsertUpdatesExcluding(records []map[string]any, update []any, autoUniqueCols map[string]bool) ([]core.UpsertUpdate, bool, error) {
	schema := r.insertSchema()
	createdAt := r.createdAtColumn()
	updatedAt := r.updatedAtColumn()

	var columns []string
	if len(update) == 0 || update[0] == nil {
		for _, column := range slices.Sorted(maps.Keys(records[0])) {
			if column != createdAt && !autoUniqueCols[column] {
				columns = append(columns, column)
			}
		}
	} else {
		switch given := update[0].(type) {
		case []string:
			for _, column := range given {
				columns = append(columns, resolveColumn(schema, column))
			}
		case []any:
			for _, item := range given {
				colStr, ok := item.(string)
				if !ok {
					return nil, false, errors.DatabaseUnsupportedType.Args(fmt.Sprintf("%T", item), "string")
				}
				columns = append(columns, resolveColumn(schema, colStr))
			}
		case map[string]any:
			result := make([]core.UpsertUpdate, 0, len(given)+1)
			for _, column := range slices.Sorted(maps.Keys(given)) {
				result = append(result, core.UpsertUpdate{Column: resolveColumn(schema, column), Value: given[column], Bound: true})
			}
			// Eloquent's addUpdatedAtToUpsertColumns joins updated-at to the update list only while
			// the model uses timestamps.
			if r.usesTimestamps(r.parentModel()) && updatedAt != "" && !hasUpsertColumn(result, updatedAt) {
				result = append(result, core.UpsertUpdate{Column: updatedAt})
			}

			return result, false, nil
		default:
			return nil, false, errors.DatabaseUnsupportedType.Args(reflect.TypeOf(update[0]).String(), "[]string or map[string]any")
		}
	}

	if r.usesTimestamps(r.parentModel()) && updatedAt != "" && !slices.Contains(columns, updatedAt) {
		columns = append(columns, updatedAt)
	}
	if len(columns) == 0 {
		return nil, true, nil
	}

	result := make([]core.UpsertUpdate, 0, len(columns))
	for _, column := range columns {
		result = append(result, core.UpsertUpdate{Column: column})
	}

	return result, false, nil
}

func hasUpsertColumn(updates []core.UpsertUpdate, column string) bool {
	for _, update := range updates {
		if update.Column == column {
			return true
		}
	}

	return false
}

// modelName names a model for an error message, or "<nil>" when the query has none.
func modelName(model any) string {
	if model == nil {
		return "<nil>"
	}

	rv := reflect.ValueOf(model)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			break
		}
		rv = rv.Elem()
	}

	t := rv.Type()
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array {
		t = t.Elem()
	}
	if t.Kind() == reflect.Interface {
		return "<nil>"
	}

	return t.String()
}
