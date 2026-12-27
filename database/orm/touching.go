package orm

import (
	"reflect"

	"github.com/gradii/framework/database/internal/annotation"
)

// IsIgnoringTouch reports whether the given model's class ignores touches, mirroring
// Model::isIgnoringTouch with session-scoped ignored model types: true for a model that carries
// no automatic updated-at column (Eloquent's `! get_class_vars($class)['timestamps'] ||
// ! $class::UPDATED_AT`), and true when the model's struct type — or one of the struct types it
// embeds, the Go form of is_subclass_of — matches one of ignoredTypes. A value that is not a
// model reports false.
func IsIgnoringTouch(model any, ignoredTypes ...reflect.Type) bool {
	class := StructTypeOf(model)
	if class == nil {
		return false
	}

	if !CarriesUpdatedAt(class) {
		return true
	}

	for _, ignored := range ignoredTypes {
		if ignored != nil && (class == ignored || EmbedsType(class, ignored)) {
			return true
		}
	}

	return false
}

// ModelTypesOf normalises sample model values into their underlying struct reflect.Types,
// flattening one level of []any slices (so both WithoutTouchingOn(&User{}, &Post{}) and
// WithoutTouchingOn([]any{&User{}, &Post{}}) work identically) and dropping non-model values.
func ModelTypesOf(models ...any) []reflect.Type {
	types := make([]reflect.Type, 0, len(models))
	appendType := func(candidate any) {
		if class := StructTypeOf(candidate); class != nil && !containsType(types, class) {
			types = append(types, class)
		}
	}

	for _, model := range models {
		if slice, ok := model.([]any); ok {
			for _, elem := range slice {
				appendType(elem)
			}
			continue
		}
		if model != nil {
			rv := reflect.ValueOf(model)
			if rv.Kind() == reflect.Slice && rv.Type().Elem().Kind() != reflect.Uint8 {
				for i := 0; i < rv.Len(); i++ {
					appendType(rv.Index(i).Interface())
				}
				continue
			}
		}
		appendType(model)
	}

	return types
}

// containsType reports whether types holds class.
func containsType(types []reflect.Type, class reflect.Type) bool {
	for _, candidate := range types {
		if candidate == class {
			return true
		}
	}

	return false
}

// StructTypeOf dereferences pointers on a model value or reflect.Type and reports the underlying
// struct reflect.Type, or nil for anything else.
func StructTypeOf(model any) reflect.Type {
	if model == nil {
		return nil
	}
	modelType, ok := model.(reflect.Type)
	if !ok {
		modelType = reflect.TypeOf(model)
	}

	return structTypeOf(modelType)
}

func structTypeOf(modelType reflect.Type) reflect.Type {
	for modelType != nil && modelType.Kind() == reflect.Pointer {
		modelType = modelType.Elem()
	}

	if modelType == nil || modelType.Kind() != reflect.Struct {
		return nil
	}

	return modelType
}

// EmbedsType reports whether class embeds target, directly or through further embedded structs —
// the Go form of PHP's is_subclass_of.
func EmbedsType(class, target reflect.Type) bool {
	if class == nil || target == nil || class.Kind() != reflect.Struct {
		return false
	}
	return embedsType(class, target)
}

func embedsType(class, target reflect.Type) bool {
	for index := 0; index < class.NumField(); index++ {
		field := class.Field(index)
		if !field.Anonymous {
			continue
		}

		embedded := structTypeOf(field.Type)
		if embedded == nil {
			continue
		}
		if embedded == target || embedsType(embedded, target) {
			return true
		}
	}

	return false
}

// CarriesUpdatedAt reports whether the model struct declares an automatic updated-at column — the
// Go reading of Eloquent's UPDATED_AT constant being non-null (with $timestamps true): a field
// stamped by autoUpdateTime, a field whose gorm tag names the updated_at column, or an UpdatedAt
// field (whose column the ORM's schema then names by convention).
func CarriesUpdatedAt(class reflect.Type) bool {
	if class == nil || class.Kind() != reflect.Struct {
		return false
	}
	return carriesUpdatedAt(class)
}

func carriesUpdatedAt(class reflect.Type) bool {
	for index := 0; index < class.NumField(); index++ {
		field := class.Field(index)
		// An anonymous (embedded) field counts however it is exported: embedsType walks every
		// embed, and a model embedding an unexported base still carries the base's updated-at
		// column — skipping the embed here would report it as carrying none.
		if !field.IsExported() && !field.Anonymous {
			continue
		}

		parsed := annotation.ParseAnnotation(field.Tag.Get("gorm"))
		if field.Anonymous && !parsed.Skip {
			if embedded := structTypeOf(field.Type); embedded != nil {
				if carriesUpdatedAt(embedded) {
					return true
				}

				continue
			}
		}
		if parsed.Skip {
			continue
		}

		if parsed.AutoUpdateTime || parsed.Column == "updated_at" || field.Name == "UpdatedAt" {
			return true
		}
	}

	return false
}
