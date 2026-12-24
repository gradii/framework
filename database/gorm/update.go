package gorm

import (
	"context"
	"reflect"
	"regexp"
	"strings"

	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
)

var aliasedUpdateTableSplit = regexp.MustCompile(`(?i)\s+as\s+`)

// This file turns the values an update accepts into the columns it sets.
//
// GORM did this in ConvertToAssignments: it read the values against its parsed schema, filtered them
// through the select and omit lists, stamped the automatic update timestamp and pulled the model's
// primary key into the where clause. All of that is reproduced here against the ORM's own model
// metadata, so an update no longer needs GORM to build its statement.

// updateAssignments turns the values accepted by Update into the column/value pairs an update sets.
//
// Three shapes are accepted, matching the ORM's own signature: a column with its value, which Update
// passes on as a one-entry map; a map whose keys name columns or fields; and a model, whose non-zero
// columns are written. The query's select and omit lists filter the result, and the model's automatic
// update timestamp is stamped on, so a row records when it was written even though the caller only
// named the columns they cared about.
func (r *OrmBuilder) updateAssignments(values any) (map[string]any, error) {
	schema := r.updateSchema()
	filter, restricted := r.selectAndOmitColumns(schema)

	raw := values
	if mapping, ok := values.(map[string]any); ok && r.grammar != nil && r.components.Dialect == nil {
		compiled, err := r.grammar.CompileJsonColumnsUpdate(mapping)
		if err != nil {
			return nil, errors.OrmJsonColumnUpdateInvalid.Args(err)
		}

		raw = compiled
	}

	// reflect.Indirect panics on a nil interface, and a nil model has no columns to write either way.
	if raw == nil {
		return nil, errors.DatabaseUnsupportedType.Args("nil", "map[string]any or struct")
	}

	assignments := make(map[string]any)
	reflected := indirectValue(reflect.ValueOf(raw))
	explicitNull := func(string) bool { return false }

	switch reflected.Kind() {
	case reflect.Map:
		mapping, ok := asColumnMap(raw)
		if !ok {
			return nil, errors.DatabaseUnsupportedType.Args(reflected.Type().String(), "map[string]any")
		}

		table, alias := r.updateTargetQualifiers(schema)
		for key, value := range mapping {
			column, bare := resolveQualifiedModelColumn(schema, key, table, alias)
			if !columnIncluded(filter, restricted, bare, false) {
				continue
			}

			assignments[column] = modelColumnBinding(schema, bare, value)
		}
	case reflect.Struct:
		assignFromStruct(r.ctx, assignments, filter, restricted, schema, reflected, func(column string) bool {
			return r.writesZero(schema, column)
		})
		// A zero updated_at WithZero names outright is the caller's null, which Eloquent's
		// addUpdatedAtColumn keeps over the fresh stamp (array_merge puts the caller's value last;
		// oracle v12.55.1, /tmp/r15vv/probe_ts.out T3 and T5: `set "name" = ?, "updated_at" = ?`
		// with null), so the stamp below leaves it alone; assignFromStruct bound it as nil.
		explicitNull = func(column string) bool {
			_, ok := assignments[column]

			return ok && r.explicitlyWritesZero(schema, column)
		}
	default:
		return nil, errors.DatabaseUnsupportedType.Args(reflected.Type().String(), "map[string]any or struct")
	}

	// Eloquent stamps the automatic update timestamp only while the model uses timestamps
	// (performUpdate's updateTimestamps gate); a WithoutTimestamps scope or the model's own flag
	// withholds it, leaving a value the caller supplied in place.
	if r.usesTimestamps(r.parentModel()) {
		table, alias := r.updateTargetQualifiers(schema)
		if err := addAutoUpdateTime(assignments, filter, restricted, schema, reflected.Kind() == reflect.Struct, explicitNull, table, alias, r.updateHasJoins()); err != nil {
			return nil, err
		}
	}

	return assignments, nil
}

// saveAssignments returns the columns a Save of a keyed model writes. A Go struct has no attribute bag
// and the ORM keeps no record of the values a model was loaded with, so the set is read from the
// struct alone: every non-primary field holding a non-zero value, plus the columns WithZero or a
// Select list names even when they hold zero. Eloquent writes the attributes a model carries
// (oracle v12.55.1, /tmp/r14/probe_a.php U1-U6: an explicitly assigned null/false/0 is written); a
// zero Go field stands for an attribute the model does not carry, and WithZero is how a caller says
// it does. Omit removes a column whatever else names it.
func (r *OrmBuilder) saveAssignments(value any) (map[string]any, error) {
	schema := r.updateSchema()
	filter, restricted := r.selectAndOmitColumns(schema)

	if value == nil {
		return nil, errors.DatabaseUnsupportedType.Args("nil", "struct or map")
	}

	if mapping, ok := asColumnMap(value); ok {
		assignments := make(map[string]any, len(mapping))
		table, alias := r.updateTargetQualifiers(schema)
		for key, item := range mapping {
			column, bare := resolveQualifiedModelColumn(schema, key, table, alias)
			if !columnIncluded(filter, restricted, bare, false) {
				continue
			}

			assignments[column] = modelColumnBinding(schema, bare, item)
		}

		if r.usesTimestamps(value) {
			if err := addAutoUpdateTime(assignments, filter, restricted, schema, false, nil, table, alias, r.updateHasJoins()); err != nil {
				return nil, err
			}
		}

		return assignments, nil
	}

	reflected := indirectValue(reflect.ValueOf(value))
	if reflected.Kind() != reflect.Struct {
		return nil, errors.DatabaseUnsupportedType.Args(reflected.Type().String(), "struct or map")
	}

	timestamps := r.usesTimestamps(value)
	assignments := make(map[string]any)
	if schema != nil {
		for _, field := range schema.Fields {
			if field.primaryKey {
				continue
			}
			if !columnIncluded(filter, restricted, field.DBName, false) {
				continue
			}
			// saveAutoUpdateTime decides the automatic update timestamp while the model uses
			// timestamps. With the stamping withheld (WithoutTimestamps, or the model's own flag)
			// it is an ordinary attribute: Eloquent's performUpdate skips updateTimestamps and
			// writes the updated_at the model carries, an assigned null or value alike (oracle
			// v12.55.1, /tmp/r15vv/probe_ts.out T1 and T6).
			if field.AutoUpdateTime != 0 && timestamps {
				continue
			}

			current, _ := field.ValueOf(r.ctx, reflected)
			if !isZeroValue(current) || columnSelected(filter, field.DBName) || r.writesZero(schema, field.DBName) {
				assignments[field.DBName] = modelColumnBinding(schema, field.DBName, current)

				// A zero automatic timestamp binds SQL NULL, Eloquent's null, never a raw
				// '0000-00-00' time.
				if (field.AutoCreateTime != 0 || field.AutoUpdateTime != 0) && zeroTimestamp(current) {
					assignments[field.DBName] = nil
				}
			}
		}
	}

	if timestamps {
		if err := r.saveAutoUpdateTime(assignments, filter, restricted, schema, reflected); err != nil {
			return nil, err
		}
	}

	return assignments, nil
}

// updateSchema describes the model an update addresses, or nil when the query names none. A map-keyed
// update still reaches a table through the query's own table, so a missing model is not an error.
func (r *OrmBuilder) updateSchema() *modelSchema {
	model := r.parentModel()
	if model == nil {
		return nil
	}

	schema, err := parseSchemaWithTable(model, r.declaredTable())
	if err != nil {
		return nil
	}

	return schema
}

// selectAndOmitColumns returns the query's column filter keyed by database column, and whether Select
// restricted the writable columns.
//
// Select marks a column writable and Omit marks it unwritable; the two cannot both be given, which the
// caller has already checked. Only Select restricts: naming columns narrows the update to them, while
// omitting one withholds it and leaves every other column writable. A wildcard selects everything, so
// it restricts nothing.
func (r *OrmBuilder) selectAndOmitColumns(schema *modelSchema) (map[string]bool, bool) {
	columns := make(map[string]bool)
	restricted := false
	selectAll := false

	for _, item := range r.query.Selects() {
		if column, ok := item.(string); ok {
			if column == "*" || strings.HasSuffix(column, ".*") {
				selectAll = true
				continue
			}

			columns[resolveColumn(schema, column)] = true
			restricted = true
		}
	}
	if selectAll {
		restricted = false
		// A wildcard explicitly selects every field, including fields holding zero values.
		if schema != nil {
			for _, field := range schema.Fields {
				columns[field.DBName] = true
			}
		}
	}
	for _, column := range r.omit {
		columns[resolveColumn(schema, column)] = false
	}

	return columns, restricted
}

// columnIncluded reports whether an update may write a column.
//
// A column the filter names follows the filter. One it does not name is written unless Select narrowed
// the update, except for the automatic update timestamp, which is always stamped: naming one column
// should not stop the row recording when it changed.
func columnIncluded(filter map[string]bool, restricted bool, column string, auto bool) bool {
	if decision, ok := filter[column]; ok {
		return decision
	}

	return !restricted || auto
}

// columnSelected reports whether the filter names a column outright, as opposed to leaving it to the
// default: a column named by Select is written whatever it holds.
func columnSelected(filter map[string]bool, column string) bool {
	decision, ok := filter[column]

	return ok && decision
}

// resolveColumn maps a Go field name or a column name to the column the model declares, leaving a
// name the model does not know untouched, which is what a map keyed by a raw column relies on.
func resolveColumn(schema *modelSchema, name string) string {
	if schema == nil {
		return name
	}

	if field, ok := schema.FieldsByName[name]; ok {
		return field.DBName
	}
	if field, ok := schema.FieldsByDBName[name]; ok {
		return field.DBName
	}

	return name
}

// assignFromStruct reads a model's columns into the assignment set.
//
// Only fields holding a non-zero value are written, which is what makes `Update(User{Name: "x"})`
// change the name alone — the struct write rule Create and Save share: a Go zero cannot be told apart
// from an unset field. A column WithZero names (writesZero) is written even when zero, as it is by
// Create and Save. The primary key is left out: it identifies the row rather than describing it, and
// the row it identifies is named by the where clause.
func assignFromStruct(ctx context.Context, assignments map[string]any, filter map[string]bool, restricted bool, schema *modelSchema, value reflect.Value, writesZero func(column string) bool) {
	if schema == nil {
		return
	}

	for _, field := range schema.Fields {
		if field.primaryKey {
			continue
		}

		fieldValue, zero := field.BindingValueOf(ctx, value)

		// A column the caller named outright is written even when it holds the zero value, which is how
		// Select("name").Update(model) or WithZero("name").Update(model) clears a column; every other
		// column is written only when it carries something. A zero automatic update timestamp is then
		// left to addAutoUpdateTime, which stamps it while the model uses timestamps unless WithZero
		// names it outright.
		if zero && !columnSelected(filter, field.DBName) && !writesZero(field.DBName) {
			continue
		}
		if !columnIncluded(filter, restricted, field.DBName, false) {
			continue
		}

		assignments[field.DBName] = fieldValue
		// A zero automatic timestamp binds SQL NULL, Eloquent's null, never a raw '0000-00-00' time.
		if zero && (field.AutoCreateTime != 0 || field.AutoUpdateTime != 0) && zeroTimestamp(fieldValue) {
			assignments[field.DBName] = nil
		}
	}
}

// updateTargetQualifiers returns the base table name and (if aliased) table alias of the target
// table being updated, so qualified keys targeting the model's own table ("users.updated_at" or
// "u.updated_at") match schema fields without colliding with joined tables.
func (r *OrmBuilder) updateTargetQualifiers(schema *modelSchema) (table string, alias string) {
	declared := strings.TrimSpace(r.declaredTable())
	if declared != "" {
		table = declared
		if parts := aliasedUpdateTableSplit.Split(declared, 2); len(parts) == 2 {
			table = strings.TrimSpace(parts[0])
			alias = strings.TrimSpace(parts[1])
		}
		return table, alias
	}
	if schema != nil {
		return schema.Table, ""
	}
	return "", ""
}

// updateHasJoins reports whether the update statement compiles with JOIN clauses, in which case
// automatic updated_at must be qualified with the model's table/alias (Eloquent\Builder::addUpdatedAtColumn)
// to avoid ambiguous column references on join-in-place dialects (MySQL / SQL Server).
func (r *OrmBuilder) updateHasJoins() bool {
	if r.query != nil && len(r.query.State().Joins) > 0 {
		return true
	}
	if len(r.scopes) > 0 {
		scoped := r.applyScopes()
		return scoped.query != nil && len(scoped.query.State().Joins) > 0
	}
	return false
}

// resolveQualifiedModelColumn preserves a caller's table/alias qualification on an assignment key
// while returning the bare model DB column name when the prefix names the target table or alias.
func resolveQualifiedModelColumn(schema *modelSchema, key, table, alias string) (assignmentKey string, bareColumn string) {
	if prefix, rest, ok := strings.Cut(key, "."); ok && (prefix == table || (alias != "" && prefix == alias)) {
		resolved := resolveColumn(schema, rest)
		return prefix + "." + resolved, resolved
	}
	resolved := resolveColumn(schema, key)
	return resolved, resolved
}

// lookupModelFieldAssignment checks whether assignments already carries a value for dbColumn,
// either unqualified ("updated_at") or qualified with the model's table or alias ("users.updated_at").
func lookupModelFieldAssignment(assignments map[string]any, dbColumn, table, alias string) (any, bool) {
	if value, ok := assignments[dbColumn]; ok {
		return value, true
	}
	if table != "" {
		if value, ok := assignments[table+"."+dbColumn]; ok {
			return value, true
		}
	}
	if alias != "" {
		if value, ok := assignments[alias+"."+dbColumn]; ok {
			return value, true
		}
	}
	return nil, false
}

// addAutoUpdateTime stamps the model's automatic update timestamp on the assignment set.
//
// It is added when the model declares one and the caller supplied no value for it, so a row always
// records when it was written. A value the caller did supply (unqualified or qualified with the
// model's table/alias) is kept, and so is a struct's zero the keep callback reports as an explicit
// null (WithZero naming the column); a nil keep keeps none. When qualify is true (joined updates),
// the stamped key is qualified with the model's alias or table so joined timestamped tables cannot
// produce an ambiguous column reference.
func addAutoUpdateTime(assignments map[string]any, filter map[string]bool, restricted bool, schema *modelSchema, structValues bool, keep func(column string) bool, table, alias string, qualify bool) error {
	if schema == nil {
		return nil
	}

	now := carbon.Now().StdTime()
	qualifier := table
	if alias != "" {
		qualifier = alias
	}

	for _, field := range schema.Fields {
		if field.AutoUpdateTime == 0 {
			continue
		}
		if !columnIncluded(filter, restricted, field.DBName, true) {
			continue
		}
		// A map explicitly supplies every key, including nil. Structs have no
		// presence bit: an empty automatic timestamp is an unset field.
		if value, ok := lookupModelFieldAssignment(assignments, field.DBName, table, alias); ok && (!structValues || !zeroTimestamp(value)) {
			continue
		}
		if keep != nil && keep(field.DBName) {
			continue
		}

		stamp, err := field.timestampValue(now)
		if err != nil {
			return err
		}
		targetKey := field.DBName
		if qualify && qualifier != "" {
			targetKey = qualifier + "." + field.DBName
			delete(assignments, field.DBName)
		}
		assignments[targetKey] = stamp
	}
	return nil
}

// saveAutoUpdateTime stamps the automatic update timestamp of a Save with the save time, the
// HasTimestamps::updateTimestamps step of performUpdate. Without a record of the loaded values a
// caller-set updated_at cannot be told apart from the one the model was loaded with, and re-writing
// a loaded value would freeze the timestamp, so the stamp always wins; a caller who wants to write a
// given updated_at names it in Select, which writes the field as it holds, and WithZero("updated_at")
// clears it to NULL.
func (r *OrmBuilder) saveAutoUpdateTime(assignments map[string]any, filter map[string]bool, restricted bool, schema *modelSchema, reflected reflect.Value) error {
	if schema == nil {
		return nil
	}

	now := carbon.Now().StdTime()

	for _, field := range schema.Fields {
		if field.AutoUpdateTime == 0 {
			continue
		}
		if !columnIncluded(filter, restricted, field.DBName, true) {
			continue
		}

		current, _ := field.ValueOf(r.ctx, reflected)
		// WithZero naming the column exactly (never through "*") asks for its zero to be written:
		// the timestamp is cleared to NULL instead of stamped.
		if zeroTimestamp(current) && r.explicitlyWritesZero(schema, field.DBName) {
			assignments[field.DBName] = nil

			continue
		}
		if columnSelected(filter, field.DBName) {
			if zeroTimestamp(current) {
				assignments[field.DBName] = nil
			} else {
				assignments[field.DBName] = modelColumnBinding(schema, field.DBName, current)
			}

			continue
		}

		stamp, err := field.timestampValue(now)
		if err != nil {
			return err
		}
		assignments[field.DBName] = stamp
	}

	return nil
}

// asColumnMap reads a value as a column-keyed map, the shape the ORM accepts alongside a model.
func asColumnMap(value any) (map[string]any, bool) {
	if mapping, ok := value.(map[string]any); ok {
		return mapping, true
	}

	reflected := reflect.ValueOf(value)
	if reflected.Kind() != reflect.Map || reflected.Type().Key().Kind() != reflect.String {
		return nil, false
	}

	mapping := make(map[string]any, reflected.Len())
	iterator := reflected.MapRange()
	for iterator.Next() {
		mapping[iterator.Key().String()] = iterator.Value().Interface()
	}

	return mapping, true
}
