package schema

import (
	"sync/atomic"

	"github.com/spf13/cast"

	"github.com/gradii/framework/contracts/database/driver"
	"github.com/gradii/framework/errors"
)

var configuredStringLength atomic.Int64
var configuredTimePrecision atomic.Int64

func SetDefaultStringLength(length int) error {
	if length <= 0 {
		return errors.SchemaInvalidLength
	}
	configuredStringLength.Store(int64(length))
	return nil
}

func SetDefaultTimePrecision(precision int) error {
	if precision < 0 {
		return errors.SchemaInvalidPrecision
	}
	configuredTimePrecision.Store(int64(precision))
	return nil
}

func currentStringLength() int {
	if length := configuredStringLength.Load(); length > 0 {
		return int(length)
	}
	return DefaultStringLength
}

func currentTimePrecision() int {
	return int(configuredTimePrecision.Load())
}

func (r *Schema) DefaultStringLength(length int) error {
	if length <= 0 {
		return errors.SchemaInvalidLength
	}
	value := length
	r.defaultStringLength = &value
	return nil
}

func (r *Schema) DefaultTimePrecision(precision int) error {
	if precision < 0 {
		return errors.SchemaInvalidPrecision
	}
	value := precision
	r.defaultTimePrecision = &value
	return nil
}

func (r *Schema) configConnectionName() string {
	if conn := r.GetConnection(); conn != "" {
		return conn
	}
	if r.config != nil {
		return r.config.GetString("database.default")
	}
	return ""
}

func (r *Schema) effectiveDefaultStringLength() *int {
	if r == nil {
		return nil
	}
	if r.defaultStringLength != nil {
		return copyOption(r.defaultStringLength)
	}
	if r.config != nil {
		if conn := r.configConnectionName(); conn != "" {
			if raw := r.config.Get("database.connections." + conn + ".default_string_length"); raw != nil {
				if value, err := cast.ToIntE(raw); err == nil && value > 0 {
					return &value
				}
			}
		}
	}
	return nil
}

func (r *Schema) effectiveDefaultTimePrecision() *int {
	if r == nil {
		return nil
	}
	if r.defaultTimePrecision != nil {
		return copyOption(r.defaultTimePrecision)
	}
	if r.config != nil {
		if conn := r.configConnectionName(); conn != "" {
			if raw := r.config.Get("database.connections." + conn + ".default_time_precision"); raw != nil {
				if value, err := cast.ToIntE(raw); err == nil && value >= 0 {
					return &value
				}
			}
		}
	}
	return nil
}
func (r *ColumnDefinition) StoredAs(expression any) driver.ColumnDefinition {
	r.storedAs, r.storedSet = expression, true
	return r
}

func (r *ColumnDefinition) VirtualAs(expression any) driver.ColumnDefinition {
	r.virtualAs, r.virtualSet = expression, true
	return r
}

func (r *ColumnDefinition) Persisted() driver.ColumnDefinition { r.persisted = true; return r }

func (r *ColumnDefinition) Invisible() driver.ColumnDefinition { r.invisible = true; return r }

func (r *ColumnDefinition) Charset(charset string) driver.ColumnDefinition {
	r.charset = charset
	return r
}

func (r *ColumnDefinition) Collation(collation string) driver.ColumnDefinition {
	r.collation = collation
	return r
}

func (r *ColumnDefinition) StartingValue(value uint64) driver.ColumnDefinition {
	r.startingValue = &value
	return r
}

func (r *ColumnDefinition) From(value uint64) driver.ColumnDefinition {
	r.startingValue = &value
	return r
}

func (r *ColumnDefinition) Fixed() driver.ColumnDefinition { r.fixed = true; return r }

func (r *ColumnDefinition) Srid(value int) driver.ColumnDefinition { r.srid = &value; return r }

func (r *ColumnDefinition) Instant() driver.ColumnDefinition { r.instant = true; return r }
