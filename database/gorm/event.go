package gorm

import (
	"context"
	"reflect"

	"github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/internal/annotation"
	"github.com/gradii/framework/support/str"
)

type Event struct {
	columnNames map[string]string
	dest        any
	destOfMap   map[string]any
	model       any
	modelOfMap  map[string]any
	query       *OrmBuilder
}

func NewEvent(query *OrmBuilder, model, dest any) *Event {
	return &Event{
		dest:  dest,
		model: model,
		query: query,
	}
}

func (e *Event) Context() context.Context {
	if e.query == nil {
		return context.Background()
	}
	return e.query.Context()
}

func (e *Event) GetAttribute(key string) any {
	destOfMap := e.getDestOfMap()
	value, exist := destOfMap[e.toDBColumnName(key)]
	if exist && e.validColumn(key) && e.validValue(key, value) {
		return value
	}

	return e.GetOriginal(key)
}

func (e *Event) GetOriginal(key string, def ...any) any {
	modelOfMap := e.getModelOfMap()
	value, exist := modelOfMap[e.toDBColumnName(key)]
	if exist {
		return value
	}

	if len(def) > 0 {
		return def[0]
	}

	return nil
}

func (e *Event) IsClean(fields ...string) bool {
	return !e.IsDirty(fields...)
}

func (e *Event) IsDirty(columns ...string) bool {
	destOfMap := e.getDestOfMap()

	if len(columns) == 0 {
		for destColumn, destValue := range destOfMap {
			if !e.validColumn(destColumn) || !e.validValue(destColumn, destValue) {
				continue
			}
			if e.dirty(destColumn, destValue) {
				return true
			}
		}
	} else {
		for _, column := range columns {
			if !e.validColumn(column) {
				continue
			}
			for destColumn, destValue := range destOfMap {
				if !e.validColumn(destColumn) || !e.validValue(destColumn, destValue) {
					continue
				}
				if e.equalColumnName(column, destColumn) && e.dirty(destColumn, destValue) {
					return true
				}
			}
		}
	}

	return false
}

// Tx returns a multi-model transaction/session handle seeded from the same connection and
// transaction as the query that raised the event, so anything the handler writes joins that
// transaction rather than running beside it.
func (e *Event) Tx() *orm.Tx {
	return orm.NewTx(e.query.NewSessionQuery())
}

// EngineQuery returns a fresh engine query for the handler to build on.
func (e *Event) EngineQuery() orm.EngineQuery {
	return e.query.NewSessionQuery()
}

func (e *Event) SetAttribute(key string, value any) {
	if e.dest == nil {
		return
	}

	destOfMap := e.getDestOfMap()
	if destOfMap == nil {
		return
	}

	dbCol := e.toDBColumnName(key)
	snakeKey := str.Of(key).Snake().String()
	targetCol := dbCol
	if targetCol == "" {
		targetCol = snakeKey
	}

	if m, ok := e.dest.(map[string]any); ok {
		for existingKey := range m {
			if existingKey == key {
				continue
			}
			existingCol := e.toDBColumnName(existingKey)
			existingSnake := str.Of(existingKey).Snake().String()
			if (targetCol != "" && (existingCol == targetCol || existingSnake == targetCol)) || existingSnake == snakeKey {
				delete(m, existingKey)
				delete(destOfMap, existingKey)
				delete(destOfMap, existingSnake)
				if existingCol != "" {
					delete(destOfMap, existingCol)
				}
			}
		}
		m[key] = value
		destOfMap[key] = value
		destOfMap[snakeKey] = value
		if dbCol != "" {
			destOfMap[dbCol] = value
		}
		if e.query != nil && targetCol != "" && (value == nil || isZeroValue(value)) {
			e.query.WithZero(targetCol)
		}
		e.destOfMap = destOfMap
		return
	}

	rv := reflect.ValueOf(e.dest)
	var ptrVal reflect.Value
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
			return
		}
		ptrVal = rv
	case reflect.Struct:
		ptrVal = reflect.New(rv.Type())
		ptrVal.Elem().Set(rv)
		e.dest = ptrVal.Interface()
	default:
		return
	}

	declaredTable := "_"
	if e.query != nil {
		if dt := e.query.declaredTable(); dt != "" {
			declaredTable = dt
		}
	}
	schema, err := parseSchemaWithTable(ptrVal.Interface(), declaredTable)
	if err != nil || schema == nil {
		return
	}

	field, ok := schema.FieldsByName[key]
	if !ok && dbCol != "" {
		field, ok = schema.FieldsByDBName[dbCol]
	}
	if !ok {
		field, ok = schema.FieldsByDBName[key]
	}
	if !ok && snakeKey != "" {
		field, ok = schema.FieldsByDBName[snakeKey]
	}
	if !ok || field == nil {
		return
	}

	if err := field.Set(e.Context(), ptrVal.Elem(), value); err != nil {
		return
	}

	actualVal, isZero := field.ValueOf(e.Context(), ptrVal.Elem())
	destOfMap[field.DBName] = actualVal
	if dbCol != "" {
		destOfMap[dbCol] = actualVal
	}
	e.destOfMap = destOfMap

	if e.query != nil && (isZero || value == nil || isZeroValue(actualVal)) {
		e.query.WithZero(field.DBName)
	}
}

func (e *Event) dirty(destColumn string, destValue any) bool {
	modelOfMap := e.getModelOfMap()
	dbDestColumn := e.toDBColumnName(destColumn)

	if modelValue, exist := modelOfMap[dbDestColumn]; exist {
		return !reflect.DeepEqual(modelValue, destValue)
	}

	return true
}

func (e *Event) equalColumnName(origin, source string) bool {
	originDbColumnName := e.toDBColumnName(origin)
	sourceDbColumnName := e.toDBColumnName(source)

	if originDbColumnName == "" || sourceDbColumnName == "" {
		return false
	}

	return originDbColumnName == sourceDbColumnName
}

func (e *Event) getColumnNames() map[string]string {
	if e.columnNames == nil {
		if e.model != nil {
			e.columnNames = fetchColumnNames(e.model)
		} else {
			e.columnNames = fetchColumnNames(e.dest)
		}
	}

	return e.columnNames
}

func (e *Event) getDestOfMap() map[string]any {
	if e.dest == nil {
		return nil
	}
	if e.destOfMap != nil {
		return e.destOfMap
	}

	destOfMap := make(map[string]any)
	if destMap, ok := e.dest.(map[string]any); ok {
		for key, value := range destMap {
			destOfMap[key] = value
			destOfMap[str.Of(key).Snake().String()] = value
			if dbCol := e.toDBColumnName(key); dbCol != "" {
				destOfMap[dbCol] = value
			}
		}
	} else {
		destType := reflect.TypeOf(e.dest)
		if destType.Kind() == reflect.Pointer {
			destType = destType.Elem()
		}
		if destType.Kind() == reflect.Struct {
			destOfMap = structToMap(e.dest)
		}
	}

	e.destOfMap = destOfMap

	return e.destOfMap
}

func (e *Event) getModelOfMap() map[string]any {
	if e.modelOfMap != nil {
		return e.modelOfMap
	}

	if e.model == nil {
		return map[string]any{}
	}

	e.modelOfMap = structToMap(e.model)

	return e.modelOfMap
}

func (e *Event) toDBColumnName(name string) string {
	dbColumnName, exist := e.getColumnNames()[name]
	if exist {
		return dbColumnName
	}

	return ""
}

func (e *Event) validColumn(name string) bool {
	dbColumn := e.toDBColumnName(name)
	if dbColumn == "" {
		return false
	}

	var selectColumns []string
	var omitColumns []string
	if e.query != nil {
		if e.query.query != nil {
			selectColumns = selectStringColumns(e.query.query.Selects())
		}
		omitColumns = e.query.omit
	}
	if len(selectColumns) > 0 && !hasWildcard(selectColumns) {
		for _, selectColumn := range selectColumns {
			dbSelectColumn := e.toDBColumnName(selectColumn)
			if dbSelectColumn == "" {
				continue
			}

			if dbSelectColumn == dbColumn {
				return true
			}
		}

		return false
	}
	if len(omitColumns) > 0 {
		for _, omitColumn := range omitColumns {
			dbOmitColumn := e.toDBColumnName(omitColumn)
			if dbOmitColumn == "" {
				continue
			}

			if dbOmitColumn == dbColumn {
				return false
			}
		}

		return true
	}

	return true
}

func (e *Event) validValue(name string, value any) bool {
	dbColumn := e.toDBColumnName(name)
	if dbColumn == "" {
		return false
	}

	if e.query != nil {
		if e.query.query != nil && hasStringColumns(e.query.query.Selects()) {
			return e.validColumn(name)
		}
		if e.query.writesZero(e.query.updateSchema(), dbColumn) {
			return e.validColumn(name)
		}
	}

	if value == nil {
		return false
	}

	valueValue := reflect.ValueOf(value)

	return !valueValue.IsZero()
}

func fetchColumnNames(model any) map[string]string {
	res := make(map[string]string)
	if model == nil {
		return res
	}
	modelType := reflect.TypeOf(model)
	if modelType.Kind() == reflect.Pointer {
		modelType = modelType.Elem()
	}
	if modelType.Kind() != reflect.Struct {
		return res
	}
	fetchColumnNamesFromType(modelType, res)

	return res
}

func fetchColumnNamesFromType(modelType reflect.Type, res map[string]string) {
	for i := 0; i < modelType.NumField(); i++ {
		fieldType := modelType.Field(i)
		if !fieldType.IsExported() && !fieldType.Anonymous {
			continue
		}
		parsed := annotation.ParseAnnotation(fieldType.Tag.Get("gorm"))
		if fieldType.Anonymous && !parsed.Skip {
			embedded := fieldType.Type
			if embedded.Kind() == reflect.Pointer {
				embedded = embedded.Elem()
			}
			if embedded.Kind() == reflect.Struct && !isColumnType(embedded) {
				fetchColumnNamesFromType(embedded, res)
				continue
			}
		}
		if !fieldType.IsExported() || parsed.Skip {
			continue
		}

		dbColumn := structNameToDbColumnName(fieldType.Name, fieldType.Tag.Get("gorm"))
		res[fieldType.Name] = dbColumn
		res[dbColumn] = dbColumn
	}
}

func structToMap(data any) map[string]any {
	res := make(map[string]any)
	if data == nil {
		return res
	}
	modelValue := reflect.ValueOf(data)
	for modelValue.Kind() == reflect.Pointer {
		if modelValue.IsNil() {
			return res
		}
		modelValue = modelValue.Elem()
	}
	if modelValue.Kind() != reflect.Struct {
		return res
	}

	structValueToMap(modelValue.Type(), modelValue, res)
	return res
}

func structValueToMap(modelType reflect.Type, modelValue reflect.Value, res map[string]any) {
	for i := 0; i < modelType.NumField(); i++ {
		fieldType := modelType.Field(i)
		fieldValue := modelValue.Field(i)

		if !fieldType.IsExported() && !fieldType.Anonymous {
			continue
		}

		parsed := annotation.ParseAnnotation(fieldType.Tag.Get("gorm"))
		if fieldType.Anonymous && !parsed.Skip {
			embeddedVal := fieldValue
			embeddedType := fieldType.Type
			if embeddedType.Kind() == reflect.Pointer {
				if embeddedVal.IsNil() {
					continue
				}
				embeddedVal = embeddedVal.Elem()
				embeddedType = embeddedType.Elem()
			}
			if embeddedType.Kind() == reflect.Struct && !isColumnType(embeddedType) {
				structValueToMap(embeddedType, embeddedVal, res)
				continue
			}
		}
		if !fieldType.IsExported() || parsed.Skip {
			continue
		}

		dbColumn := structNameToDbColumnName(fieldType.Name, fieldType.Tag.Get("gorm"))
		res[dbColumn] = fieldValue.Interface()
	}
}

// structNameToDbColumnName maps a struct field to its database column: the column the `gorm` tag
// names, otherwise the snake_cased field name.
func structNameToDbColumnName(structName, tag string) string {
	if column := annotation.ParseAnnotation(tag).Column; column != "" {
		return column
	}

	return str.Of(structName).Snake().String()
}
