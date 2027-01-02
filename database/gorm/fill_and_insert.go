package gorm

import (
	"maps"
	"reflect"
	"slices"

	"github.com/spf13/cast"

	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	rowscan "github.com/gradii/framework/database/internal/scan"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
)

// FillAndInsert enriches each row with the model's default attributes, pending attributes
// (WithAttributes), unique string IDs (HasUuids / HasUlids), field type conversions, and automatic
// timestamps, then executes a single batch INSERT statement without firing model events, mirroring
// Eloquent's Builder::fillAndInsert (Eloquent/Builder.php:486-489).
func (r *OrmBuilder) FillAndInsert(values any) (*contractsdb.Result, error) {
	query, rawRows, empty, err := r.prepareFillQuery(values, false)
	if err != nil {
		return nil, err
	}
	if empty {
		return &contractsdb.Result{}, nil
	}

	records, err := query.fillForInsertRows(rawRows)
	if err != nil {
		return nil, err
	}

	records = uniformInsertRecords(records)
	records = insertGetIdValues(records)

	builder, restore, err := query.compileInsertBuilder()
	if err != nil {
		return nil, err
	}
	if restore != nil {
		defer restore()
	}

	statement, bindings := builder.ToInsertSQL(records)
	if err := builder.Error(); err != nil {
		return nil, err
	}

	return query.execStatement(statement, bindings)
}

// FillAndInsertOrIgnore enriches each row through fillForInsert and runs a single batch
// INSERT OR IGNORE / INSERT IGNORE / ON CONFLICT DO NOTHING statement, returning the affected row
// count in Result.RowsAffected, mirroring Eloquent's Builder::fillAndInsertOrIgnore
// (Eloquent/Builder.php:497-500).
func (r *OrmBuilder) FillAndInsertOrIgnore(values any) (*contractsdb.Result, error) {
	query, rawRows, empty, err := r.prepareFillQuery(values, false)
	if err != nil {
		return nil, err
	}
	if empty {
		return &contractsdb.Result{}, nil
	}

	records, err := query.fillForInsertRows(rawRows)
	if err != nil {
		return nil, err
	}

	records = uniformInsertRecords(records)
	records = insertGetIdValues(records)

	builder, restore, err := query.compileInsertBuilder()
	if err != nil {
		return nil, err
	}
	if restore != nil {
		defer restore()
	}

	statement, bindings := builder.ToInsertOrIgnoreSQL(records)
	if err := builder.Error(); err != nil {
		return nil, err
	}

	return query.execStatement(statement, bindings)
}

// FillAndInsertGetId enriches a single row through fillForInsert and inserts it, returning the
// generated integer primary key, mirroring Eloquent's Builder::fillAndInsertGetId
// (Eloquent/Builder.php:508-511).
func (r *OrmBuilder) FillAndInsertGetId(values any, sequence ...string) (int64, error) {
	query, rawRows, empty, err := r.prepareFillQuery(values, true)
	if err != nil {
		return 0, err
	}
	if empty {
		return 0, errors.DatabaseDataIsEmpty
	}

	records, err := query.fillForInsertRows(rawRows)
	if err != nil {
		return 0, err
	}

	seq := query.solePrimaryKeyColumn()
	if len(sequence) > 0 && sequence[0] != "" {
		seq = sequence[0]
	}

	builder, restore, err := query.compileInsertBuilder()
	if err != nil {
		return 0, err
	}
	if restore != nil {
		defer restore()
	}

	pool, err := query.queryPool()
	if err != nil {
		return 0, err
	}

	conn := &fillInsertGetIdConnection{query: query, pool: pool}
	rawID, err := builder.InsertGetID(conn, insertGetIdValues(records), seq)
	if err != nil {
		return 0, err
	}

	id, err := cast.ToInt64E(rawID)
	if err != nil {
		return 0, errors.OrmRowScanValueNotRepresentable.Args(rawID, reflect.TypeOf(rawID), reflect.TypeFor[int64]())
	}

	return id, nil
}

// fillInsertGetIdConnection implements processors.Connection for FillAndInsertGetId so numeric IDs
// are always returned across SQLite, MySQL, PostgreSQL (RETURNING), and SQL Server (OUTPUT
// INSERTED), even when the model also carries non-primary-key unique string IDs.
type fillInsertGetIdConnection struct {
	query     *OrmBuilder
	pool      statementPool
	lastID    int64
	lastIDErr error
}

func (c *fillInsertGetIdConnection) Insert(statement string, values []any, _ string) error {
	prepared := rowscan.PrepareBindings(values)
	ctx, end := c.query.startStatementSpan(resolverModeWrite)
	begin := carbon.Now()
	result, err := c.pool.ExecContext(ctx, querybuilder.ReplacePlaceholdersForBindings(statement, c.query.dbConfig.Driver, len(prepared)), prepared...)
	if err != nil {
		c.query.trace(begin, statement, prepared, -1, err)
		end(statement, c.query.statementTable(), -1, err)
		return err
	}
	id, idErr := result.LastInsertId()
	c.lastID, c.lastIDErr = id, idErr
	rows := int64(1)
	if affected, affErr := result.RowsAffected(); affErr == nil {
		rows = affected
	}
	c.query.trace(begin, statement, prepared, rows, idErr)
	end(statement, c.query.statementTable(), rows, idErr)
	return nil
}

func (c *fillInsertGetIdConnection) LastInsertID(_ string) (any, error) {
	if c.lastIDErr != nil {
		return nil, c.lastIDErr
	}
	return c.lastID, nil
}

func (c *fillInsertGetIdConnection) SelectFromWriteConnection(statement string, values []any, _ string) (any, error) {
	var id int64
	if err := c.query.writerScalar(&id, statement, values); err != nil {
		return nil, err
	}
	return id, nil
}

// prepareFillQuery unpacks values, resolves the target model without mutating the caller's receiver
// (re-binding connection via forTarget when the model comes from struct rows), and
// validates schema readiness even on empty batches.
func (r *OrmBuilder) prepareFillQuery(values any, singleOnly bool) (*OrmBuilder, []any, bool, error) {
	if err := r.err(); err != nil {
		return nil, nil, false, err
	}

	rawRows, empty, modelFromRows, err := unpackFillRows(values, singleOnly)
	if err != nil {
		return nil, nil, false, err
	}

	var query *OrmBuilder
	if r.parentModel() == nil && modelFromRows != nil {
		query = r.forTarget(modelFromRows)
	} else {
		query = r.bindConnection()
	}
	if err := query.err(); err != nil {
		return nil, nil, false, err
	}

	model := query.parentModel()
	if model == nil {
		return nil, nil, false, errors.OrmQueryInvalidModel.Args("nil")
	}
	if _, err := parseSchemaWithTable(model, query.declaredTable()); err != nil {
		return nil, nil, false, err
	}

	return query, rawRows, empty, nil
}

// fillForInsertRows ports Eloquent's Builder::fillForInsert (Eloquent/Builder.php:519-539):
//  1. Each row builds a fresh model instance seeded with DefaultAttributes() -> pendingAttributes
//     (WithAttributes) -> rowValues, runs setUniqueIds(), and extracts the populated attribute map.
//  2. When the query/model uses timestamps, stamps missing created_at and updated_at columns with a
//     single batch timestamp while preserving any caller-supplied value (including explicit nil).
func (r *OrmBuilder) fillForInsertRows(rawRows []any) ([]map[string]any, error) {
	model := r.parentModel()
	schema, err := parseSchemaWithTable(model, r.declaredTable())
	if err != nil {
		return nil, err
	}

	modelStructType := indirectStructType(reflect.TypeOf(model))
	if modelStructType == nil {
		return nil, errors.OrmQueryInvalidModel.Args(reflect.TypeOf(model).String())
	}

	defaults := modelDefaultAttributes(model)
	solePK := r.solePrimaryKeyColumn()
	records := make([]map[string]any, 0, len(rawRows))

	for _, rowSource := range rawRows {
		inst := reflect.New(modelStructType)
		present := make(map[string]bool, len(schema.Fields))
		explicitNull := make(map[string]bool)
		rawExtras := make(map[string]any)

		// 1. Model default attributes ($this->attributes on newInstance).
		if len(defaults) > 0 {
			if err := r.applyFillMap(inst, schema, defaults, present, explicitNull, rawExtras); err != nil {
				return nil, err
			}
		}

		// 2. Query pending attributes ($this->pendingAttributes in Builder::newModelInstance).
		if len(r.pendingAttributes) > 0 {
			if err := r.applyFillMap(inst, schema, r.pendingAttributes, present, explicitNull, rawExtras); err != nil {
				return nil, err
			}
		}

		// 3. Caller row attributes.
		if err := r.applyFillRowSource(inst, schema, rowSource, present, explicitNull, rawExtras); err != nil {
			return nil, err
		}

		// 4. $model->setUniqueIds() (HasUuids / HasUlids / ModelWithUniqueIds).
		if err := r.applyFillUniqueIds(inst, schema, present, explicitNull); err != nil {
			return nil, err
		}

		// 5. Extract $model->getAttributes() into column-keyed SQL bindings.
		record := make(map[string]any, len(present))
		for _, field := range schema.Fields {
			col := field.DBName
			if !present[col] {
				continue
			}
			if explicitNull[col] {
				record[col] = nil
				continue
			}
			bound, zero := field.BindingValueOf(r.ctx, inst.Elem())
			if col == solePK && (zero || isZeroValue(bound)) && !r.explicitlyWritesZero(schema, col) {
				continue
			}
			record[col] = bound
		}
		for col, val := range rawExtras {
			record[col] = val
		}

		records = append(records, record)
	}

	// 6. $this->addTimestampsToUpsertValues($values) (Builder.php:538, 1424-1444).
	if r.usesTimestamps(model) {
		if err := r.addFillTimestamps(records, schema); err != nil {
			return nil, err
		}
	}

	return records, nil
}

func unpackFillRows(values any, singleOnly bool) (rows []any, empty bool, sampleModel any, err error) {
	if values == nil {
		if singleOnly {
			return nil, true, nil, errors.DatabaseUnsupportedType.Args("nil", "map or struct")
		}
		return nil, true, nil, nil
	}

	if mapping, ok := asColumnMap(values); ok {
		return []any{mapping}, false, nil, nil
	}

	rv := indirectValue(reflect.ValueOf(values))
	if !rv.IsValid() {
		if singleOnly {
			return nil, true, nil, errors.DatabaseUnsupportedType.Args("nil", "map or struct")
		}
		return nil, true, nil, nil
	}

	switch rv.Kind() {
	case reflect.Struct:
		return []any{values}, false, reflect.New(rv.Type()).Interface(), nil
	case reflect.Slice, reflect.Array:
		if singleOnly {
			return nil, false, nil, errors.DatabaseUnsupportedType.Args(rv.Type().String(), "map or struct")
		}
		elemType := rv.Type().Elem()
		for elemType.Kind() == reflect.Pointer {
			elemType = elemType.Elem()
		}
		if elemType.Kind() == reflect.Struct {
			sampleModel = reflect.New(elemType).Interface()
		}
		if rv.Len() == 0 {
			return nil, true, sampleModel, nil
		}
		out := make([]any, 0, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			item := rv.Index(i).Interface()
			out = append(out, item)
		}
		return out, false, sampleModel, nil
	default:
		return nil, false, nil, errors.DatabaseUnsupportedType.Args(rv.Type().String(), "map, struct, or slice of them")
	}
}

func (r *OrmBuilder) applyFillRowSource(inst reflect.Value, schema *modelSchema, source any, present map[string]bool, explicitNull map[string]bool, rawExtras map[string]any) error {
	if source == nil {
		return errors.DatabaseUnsupportedType.Args("nil", "map or struct")
	}
	if mapping, ok := asColumnMap(source); ok {
		return r.applyFillMap(inst, schema, mapping, present, explicitNull, rawExtras)
	}

	rv := indirectValue(reflect.ValueOf(source))
	if !rv.IsValid() || rv.Kind() != reflect.Struct {
		return errors.DatabaseUnsupportedType.Args(reflect.TypeOf(source).String(), "map or struct")
	}

	srcSchema, err := parseSchemaWithTable(source, schema.Table)
	if err != nil {
		return err
	}
	for _, srcField := range srcSchema.Fields {
		val, zero := srcField.ValueOf(r.ctx, rv)
		if zero && !r.writesZero(schema, srcField.DBName) {
			continue
		}
		col := srcField.DBName
		dstField, ok := schema.FieldsByDBName[col]
		if !ok {
			rawExtras[col] = val
			present[col] = true
			continue
		}
		if val == nil {
			if err := dstField.Set(r.ctx, inst, nil); err != nil {
				return err
			}
			present[col] = true
			explicitNull[col] = true
			continue
		}
		if err := dstField.Set(r.ctx, inst, val); err != nil {
			return err
		}
		present[col] = true
		explicitNull[col] = false
	}

	return nil
}

func (r *OrmBuilder) applyFillMap(inst reflect.Value, schema *modelSchema, mapping map[string]any, present map[string]bool, explicitNull map[string]bool, rawExtras map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(mapping)) {
		val := mapping[key]
		col := resolveInsertColumn(schema, key)
		field, ok := schema.FieldsByDBName[col]
		if !ok {
			field, ok = schema.FieldsByName[key]
			if ok {
				col = field.DBName
			}
		}
		if !ok {
			rawExtras[col] = val
			present[col] = true
			continue
		}

		delete(rawExtras, col)
		if val == nil {
			if err := field.Set(r.ctx, inst, nil); err != nil {
				return err
			}
			present[col] = true
			explicitNull[col] = true
			continue
		}
		if err := field.Set(r.ctx, inst, val); err != nil {
			return err
		}
		present[col] = true
		explicitNull[col] = false
	}

	return nil
}

func (r *OrmBuilder) applyFillUniqueIds(inst reflect.Value, schema *modelSchema, present map[string]bool, explicitNull map[string]bool) error {
	u, ok := asModelWithUniqueIds(inst.Interface())
	if !ok || !u.UsesUniqueIds() {
		return nil
	}

	cols := uniqueIdColumnsFor(u, schema)
	for _, rawCol := range cols {
		col := resolveInsertColumn(schema, rawCol)
		field, exists := schema.FieldsByDBName[col]
		if !exists {
			if byName, okName := schema.FieldsByName[rawCol]; okName {
				field = byName
				col = field.DBName
				exists = true
			}
		}
		if !exists {
			continue
		}

		val, zero := field.ValueOf(r.ctx, inst.Elem())
		if !present[col] || explicitNull[col] || zero || emptyKeyValue(derefKeyValue(val)) {
			generated := u.NewUniqueId()
			if err := field.Set(r.ctx, inst, generated); err != nil {
				return err
			}
			present[col] = true
			explicitNull[col] = false
		}
	}

	return nil
}

// addFillTimestamps mirrors Builder::addTimestampsToUpsertValues (Eloquent/Builder.php:1424-1444):
// stamps created_at and updated_at with a single batch timestamp only when the row does not already
// contain that column key (`array_merge([$column => $timestamp], $row)`), so an explicit nil or
// custom caller timestamp wins.
func (r *OrmBuilder) addFillTimestamps(records []map[string]any, schema *modelSchema) error {
	if schema == nil || len(records) == 0 {
		return nil
	}

	now := carbon.Now().StdTime()
	for _, field := range schema.Fields {
		if field.AutoCreateTime == 0 && field.AutoUpdateTime == 0 {
			continue
		}
		stamp, err := field.timestampValue(now)
		if err != nil {
			return err
		}
		bound := field.bindValue(stamp)
		for _, record := range records {
			if _, exists := record[field.DBName]; !exists {
				record[field.DBName] = bound
			}
		}
	}

	return nil
}

// applyStructUniqueIds stamps missing unique string IDs onto a struct during Create / Save (insert),
// mirroring Eloquent's Model::performInsert ($this->usesUniqueIds() -> $this->setUniqueIds(),
// Model.php:1380-1382).
func (r *OrmBuilder) applyStructUniqueIds(structVal reflect.Value, schema *modelSchema, model any) error {
	u, ok := asModelWithUniqueIds(model)
	if !ok || !u.UsesUniqueIds() {
		return nil
	}

	cols := uniqueIdColumnsFor(u, schema)
	for _, rawCol := range cols {
		col := resolveInsertColumn(schema, rawCol)
		field, exists := schema.FieldsByDBName[col]
		if !exists {
			if byName, okName := schema.FieldsByName[rawCol]; okName {
				field = byName
				col = field.DBName
				exists = true
			}
		}
		if !exists {
			continue
		}

		current, zero := field.ValueOf(r.ctx, structVal)
		if (zero || emptyKeyValue(derefKeyValue(current))) && !r.explicitlyWritesZero(schema, col) {
			if err := field.Set(r.ctx, structVal, u.NewUniqueId()); err != nil {
				return err
			}
		}
	}

	return nil
}

// addUpsertUniqueIds mirrors Builder::addUniqueIdsToUpsertValues (Eloquent/Builder.php:1401-1416)
// for map-based Upsert calls on a model implementing ModelWithUniqueIds.
func (r *OrmBuilder) addUpsertUniqueIds(records []map[string]any) {
	if len(records) == 0 {
		return
	}
	model := r.parentModel()
	u, ok := asModelWithUniqueIds(model)
	if !ok || !u.UsesUniqueIds() {
		return
	}
	schema := r.insertSchema()
	cols := uniqueIdColumnsFor(u, schema)
	for _, rawCol := range cols {
		col := resolveInsertColumn(schema, rawCol)
		for _, record := range records {
			if val, exists := record[col]; !exists || val == nil || emptyKeyValue(val) {
				record[col] = modelColumnBinding(schema, col, u.NewUniqueId())
			}
		}
	}
}

func uniqueIdColumnsFor(u contractsorm.ModelWithUniqueIds, schema *modelSchema) []string {
	if cols := u.UniqueIds(); len(cols) > 0 {
		return cols
	}
	if schema != nil && len(schema.PrimaryFields) == 1 {
		return []string{schema.PrimaryFields[0].DBName}
	}
	return nil
}

func asModelWithUniqueIds(model any) (contractsorm.ModelWithUniqueIds, bool) {
	if model == nil {
		return nil, false
	}
	rv := reflect.ValueOf(model)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return nil, false
		}
		rv = rv.Elem()
	}
	if u, ok := model.(contractsorm.ModelWithUniqueIds); ok {
		return u, true
	}
	if u, ok := rv.Interface().(contractsorm.ModelWithUniqueIds); ok {
		return u, true
	}
	if rv.Kind() == reflect.Struct {
		if u, ok := reflect.New(rv.Type()).Interface().(contractsorm.ModelWithUniqueIds); ok {
			return u, true
		}
	}
	return nil, false
}

func modelDefaultAttributes(model any) map[string]any {
	if model == nil {
		return nil
	}
	rv := reflect.ValueOf(model)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return nil
		}
		rv = rv.Elem()
	}
	if d, ok := model.(contractsorm.ModelWithDefaultAttributes); ok {
		return d.DefaultAttributes()
	}
	if d, ok := rv.Interface().(contractsorm.ModelWithDefaultAttributes); ok {
		return d.DefaultAttributes()
	}
	if rv.Kind() == reflect.Struct {
		if d, ok := reflect.New(rv.Type()).Interface().(contractsorm.ModelWithDefaultAttributes); ok {
			return d.DefaultAttributes()
		}
	}
	return nil
}
