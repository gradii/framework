package db

import (
	"cmp"
	"context"
	"database/sql"
	"reflect"

	"github.com/gradii/framework/database/internal/reflectx"
	rowscan "github.com/gradii/framework/database/internal/scan"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
	"github.com/jmoiron/sqlx"
)

type mapQueryer interface {
	QueryxContext(context.Context, string, ...any) (*sqlx.Rows, error)
	SelectContext(context.Context, any, string, ...any) error
	GetContext(context.Context, any, string, ...any) error
}

// sqlx's struct scanner does not accept map destinations. Metadata and dynamic queries
// use MapScan while retaining the same connection, transaction, and driver values.
func selectMaps(ctx context.Context, queryer mapQueryer, dest *[]map[string]any, statement string, args ...any) (err error) {
	if dest == nil {
		return errors.DatabaseUnsupportedType.Args("*[]map[string]any", "non-nil pointer")
	}
	rows, err := queryer.QueryxContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	result := []map[string]any{}
	for rows.Next() {
		row := map[string]any{}
		if err := rows.MapScan(row); err != nil {
			return err
		}
		copyMapBytes(row)
		result = append(result, row)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	*dest = result
	return nil
}
func getMap(ctx context.Context, queryer mapQueryer, dest *map[string]any, statement string, args ...any) (err error) {
	if dest == nil {
		return errors.DatabaseUnsupportedType.Args("*map[string]any", "non-nil pointer")
	}
	rows, err := queryer.QueryxContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	if !rows.Next() {
		if err := rows.Err(); err != nil {
			return err
		}
		return sql.ErrNoRows
	}
	row := map[string]any{}
	if err := rows.MapScan(row); err != nil {
		return err
	}
	copyMapBytes(row)
	*dest = row
	return rows.Err()
}
func copyMapBytes(row map[string]any) {
	for key, value := range row {
		if data, ok := value.([]byte); ok && data != nil {
			row[key] = append([]byte{}, data...)
		}
	}
}

func resolveTimezone(timezone func() string) string {
	if timezone != nil {
		return cmp.Or(timezone(), carbon.UTC)
	}
	return carbon.UTC
}

func (b *Builder) ExecContext(ctx context.Context, statement string, args ...any) (sql.Result, error) {
	return b.DB.ExecContext(ctx, statement, rowscan.PrepareBindings(args)...)
}
func (b *Builder) QueryxContext(ctx context.Context, statement string, args ...any) (*sqlx.Rows, error) {
	return b.DB.QueryxContext(ctx, statement, rowscan.PrepareBindings(args)...)
}
func (b *Builder) SelectContext(ctx context.Context, dest any, statement string, args ...any) error {
	return selectDest(ctx, b.DB, dest, statement, b.timezone, args...)
}
func (b *Builder) GetContext(ctx context.Context, dest any, statement string, args ...any) error {
	return getDest(ctx, b.DB, dest, statement, b.timezone, args...)
}
func (b *TxBuilder) ExecContext(ctx context.Context, statement string, args ...any) (sql.Result, error) {
	return b.Tx.ExecContext(ctx, statement, rowscan.PrepareBindings(args)...)
}
func (b *TxBuilder) QueryxContext(ctx context.Context, statement string, args ...any) (*sqlx.Rows, error) {
	return b.Tx.QueryxContext(ctx, statement, rowscan.PrepareBindings(args)...)
}
func (b *TxBuilder) SelectContext(ctx context.Context, dest any, statement string, args ...any) error {
	return selectDest(ctx, b.Tx, dest, statement, b.timezone, args...)
}
func (b *TxBuilder) GetContext(ctx context.Context, dest any, statement string, args ...any) error {
	return getDest(ctx, b.Tx, dest, statement, b.timezone, args...)
}

func selectDest(ctx context.Context, queryer mapQueryer, dest any, statement string, timezone func() string, args ...any) error {
	prepared := rowscan.PrepareBindings(args)
	if maps, ok := dest.(*[]map[string]any); ok {
		return selectMaps(ctx, queryer, maps, statement, prepared...)
	}
	if hasTimestampFields(reflect.TypeOf(dest)) {
		return scanTimestampRows(ctx, queryer, dest, true, statement, resolveTimezone(timezone), prepared...)
	}
	return queryer.SelectContext(ctx, dest, statement, prepared...)
}

func getDest(ctx context.Context, queryer mapQueryer, dest any, statement string, timezone func() string, args ...any) error {
	prepared := rowscan.PrepareBindings(args)
	if values, ok := dest.(*map[string]any); ok {
		return getMap(ctx, queryer, values, statement, prepared...)
	}
	if hasTimestampFields(reflect.TypeOf(dest)) {
		return scanTimestampRows(ctx, queryer, dest, false, statement, resolveTimezone(timezone), prepared...)
	}
	return queryer.GetContext(ctx, dest, statement, prepared...)
}

func hasTimestampFields(typ reflect.Type) bool {
	typ = reflectx.Deref(typ)
	if typ == nil {
		return false
	}
	if typ.Kind() == reflect.Slice {
		typ = reflectx.Deref(typ.Elem())
		if typ == nil {
			return false
		}
	}
	if rowscan.IsTimestampType(typ) {
		return true
	}
	if typ.Kind() != reflect.Struct {
		return false
	}
	for _, field := range rowMapper.TypeMap(typ).Index {
		if rowscan.IsTimestampType(field.Field.Type) {
			return true
		}
	}
	return false
}

func scanTimestampRows(ctx context.Context, queryer mapQueryer, dest any, slice bool, statement, timezone string, args ...any) (err error) {
	rows, err := queryer.QueryxContext(ctx, statement, args...)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	columns, err := rows.Columns()
	if err != nil {
		return err
	}
	target := reflect.ValueOf(dest).Elem()
	if !slice {
		if !rows.Next() {
			if err := rows.Err(); err != nil {
				return err
			}
			return sql.ErrNoRows
		}
		if err := scanTimestampTarget(rows.Rows, columns, target, timezone); err != nil {
			return err
		}
		return rows.Err()
	}
	elemType := target.Type().Elem()
	result := target.Slice(0, 0)
	for rows.Next() {
		element := reflect.New(elemType).Elem()
		if err := scanTimestampTarget(rows.Rows, columns, element, timezone); err != nil {
			return err
		}
		result = reflect.Append(result, element)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	target.Set(result)
	return nil
}

func scanTimestampTarget(rows *sql.Rows, columns []string, target reflect.Value, timezone string) error {
	if rowscan.IsTimestampType(target.Type()) {
		if len(columns) > 1 {
			return errors.DatabaseMultipleColumnsSelected
		}
		var raw any
		if err := rows.Scan(&raw); err != nil {
			return err
		}
		return rowscan.AssignFromDatabase(target, raw, timezone)
	}
	if target.Kind() == reflect.Pointer {
		element := reflect.New(target.Type().Elem())
		if err := rowscan.Row(rows, columns, element.Interface(), rowMapper, timezone); err != nil {
			return err
		}
		target.Set(element)
		return nil
	}
	return rowscan.Row(rows, columns, target.Addr().Interface(), rowMapper, timezone)
}
