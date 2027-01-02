package gorm

import (
	"reflect"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/internal/annotation"
	"github.com/gradii/framework/database/internal/reflectx"
	rowscan "github.com/gradii/framework/database/internal/scan"
	"github.com/gradii/framework/support/str"
)

var rowMapper = reflectx.NewMapperTagFunc("gorm", func(name string) string {
	return str.Of(name).Snake().String()
}, func(tag string) string {
	annotation := annotation.ParseAnnotation(tag)
	if annotation.Skip {
		return "-"
	}
	return annotation.Column
})

type Row struct {
	err   error
	query *OrmBuilder
	row   map[string]any
}

func (r *Row) Err() error {
	return r.err
}

func (r *Row) Scan(value any) error {
	if r.err != nil {
		return r.err
	}
	if r.query == nil {
		return rowscan.Map(r.row, value, rowMapper)
	}
	if err := r.query.scanRow(r.row, value); err != nil {
		return err
	}

	// A cursor row of a many-to-many relation read carries its pivot_ aliases like any other
	// relation row, so the streamed row hydrates the model's declared Pivot struct before the
	// caller sees it.
	if err := r.query.hydratePivotRow(r.row, reflect.ValueOf(value)); err != nil {
		return err
	}

	if len(r.query.eagerLoad) > 0 {
		// Per-row eager loading for the Cursor() path on an isolated fresh query handle carrying
		// the cursor statement's eager-load entries.
		query := r.query.fresh()
		query.withoutEvents = r.query.withoutEvents
		query.withoutTimestamps = r.query.withoutTimestamps
		query.eagerLoad = append([]eagerLoadEntry(nil), r.query.eagerLoad...)
		if err := query.applyEagerLoads(value); err != nil {
			return err
		}
	}

	if isModelStructTarget(value) {
		if _, err := r.query.event(contractsorm.EventRetrieved, r.query.model, value); err != nil {
			return err
		}
	}

	return r.query.ApplyAfterQueryCallbacks(value)
}

func isModelStructTarget(value any) bool {
	if value == nil {
		return false
	}
	rv := reflect.ValueOf(value)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return false
	}
	elem := rv.Elem()
	return elem.Kind() == reflect.Struct && !isColumnType(elem.Type())
}

// scanRow maps cursor results with the same gorm tags used by SQL row scanning.
func (r *OrmBuilder) scanRow(row map[string]any, dest any) error {
	return rowscan.Map(row, dest, rowMapper, r.readTimezone())
}
