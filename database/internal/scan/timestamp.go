package scan

import (
	"database/sql"
	"database/sql/driver"
	"reflect"
	"strings"
	"time"

	"github.com/gradii/framework/database/internal/reflectx"
	"github.com/gradii/framework/support/carbon"
)

var stdTimeProviderType = reflect.TypeFor[interface{ StdTime() time.Time }]()

// PrepareBindings normalizes bound timestamp arguments to UTC time.Time values
// at the database execution boundary, leaving caller-owned slices and models untouched.
func PrepareBindings(bindings []any) []any {
	var prepared []any
	for i, value := range bindings {
		normalized := prepareBinding(value)
		if reflect.TypeOf(normalized) != reflect.TypeOf(value) || !sameTimeBinding(normalized, value) {
			if prepared == nil {
				prepared = append([]any(nil), bindings...)
			}
			prepared[i] = normalized
		}
	}
	if prepared != nil {
		return prepared
	}
	return bindings
}

func sameTimeBinding(a, b any) bool {
	ta, okA := a.(time.Time)
	tb, okB := b.(time.Time)
	return okA && okB && ta.Location() == tb.Location() && ta.Equal(tb)
}

func prepareBinding(value any) any {
	if value == nil {
		return nil
	}
	switch t := value.(type) {
	case time.Time:
		if t.IsZero() {
			return t.UTC()
		}
		return t.UTC()
	case *time.Time:
		if t == nil {
			return value
		}
		return t.UTC()
	case sql.NullTime:
		if !t.Valid {
			return nil
		}
		return t.Time.UTC()
	case *sql.NullTime:
		if t == nil || !t.Valid {
			return nil
		}
		return t.Time.UTC()
	}

	typ := reflect.TypeOf(value)
	if !IsTimestampType(typ) {
		return value
	}
	rv := reflect.ValueOf(value)
	if rv.Kind() == reflect.Pointer && rv.IsNil() {
		return value
	}
	converted, err := driver.DefaultParameterConverter.ConvertValue(value)
	if err != nil {
		return value
	}
	if stamp, ok := converted.(time.Time); ok {
		return stamp.UTC()
	}
	return converted
}

// IsTimestampType reports whether typ is a native Go, sql.NullTime, or Carbon timestamp type.
func IsTimestampType(typ reflect.Type) bool {
	typ = reflectx.Deref(typ)
	if typ == nil || typ.Kind() != reflect.Struct {
		return false
	}
	if typ.ConvertibleTo(reflect.TypeFor[time.Time]()) || typ.ConvertibleTo(reflect.TypeFor[sql.NullTime]()) {
		return true
	}
	return reflect.PointerTo(typ).Implements(stdTimeProviderType)
}

// FromDatabase interprets timestamp text in the connection's timezone when no offset is present,
// and shifts non-zero instants into the application's configured timezone.
func FromDatabase(source any, timezone string) any {
	if source == nil {
		return nil
	}
	switch value := source.(type) {
	case []byte:
		if len(value) == 0 {
			return source
		}
		if parsed := parseTimestampText(string(value), timezone); parsed.IsValid() {
			return inAppTimezone(parsed.StdTime())
		}
		return source
	case string:
		if value == "" {
			return source
		}
		if parsed := parseTimestampText(value, timezone); parsed.IsValid() {
			return inAppTimezone(parsed.StdTime())
		}
		return source
	case time.Time:
		return inAppTimezone(value)
	case *time.Time:
		if value == nil {
			return nil
		}
		converted := inAppTimezone(*value)
		return &converted
	default:
		return source
	}
}

func inAppTimezone(stamp time.Time) time.Time {
	if stamp.IsZero() {
		return stamp
	}
	appZone := carbon.DefaultTimezone()
	if appZone == "" || strings.EqualFold(appZone, carbon.UTC) {
		return stamp.UTC()
	}
	converted := carbon.FromStdTime(stamp, appZone)
	if converted.Error != nil {
		return stamp
	}
	return converted.StdTime()
}

func parseTimestampText(text, timezone string) *carbon.Carbon {
	if timezone == "" {
		timezone = carbon.DefaultTimezone()
	}
	if strings.HasPrefix(timezone, "+") || strings.HasPrefix(timezone, "-") {
		if stamp, ok := parseWithNumericOffset(text, timezone); ok {
			return carbon.FromStdTime(stamp)
		}
		return carbon.Parse(text, carbon.UTC)
	}
	if parsed, err := time.Parse(time.RFC3339Nano, text); err == nil {
		return carbon.FromStdTime(parsed)
	}
	return carbon.Parse(text, timezone)
}

var offsetTextLayouts = []string{
	"2006-01-02 15:04:05.999999999-07:00",
	"2006-01-02T15:04:05.999999999-07:00",
	"2006-01-02 -07:00",
	"15:04:05.999999999-07:00",
}

func parseWithNumericOffset(text, offset string) (time.Time, bool) {
	candidates := []string{text + offset, text + " " + offset}
	for _, candidate := range candidates {
		for _, layout := range offsetTextLayouts {
			if parsed, err := time.Parse(layout, candidate); err == nil {
				return parsed, true
			}
		}
	}
	return time.Time{}, false
}
