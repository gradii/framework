package orm

import (
	"reflect"
	"strings"

	"github.com/gradii/framework/database/internal/annotation"
	"github.com/gradii/framework/support/str"
)

func GetID(dest any) any {
	if dest == nil {
		return nil
	}

	t := reflect.TypeOf(dest)
	v := reflect.ValueOf(dest)

	return GetIDByReflect(t, v)
}

func GetIDByReflect(t reflect.Type, v reflect.Value) any {
	for t != nil && t.Kind() == reflect.Pointer {
		if !v.IsValid() || v.IsNil() {
			return nil
		}
		t = t.Elem()
		v = v.Elem()
	}

	// Only a struct can carry a primary-key field. Anything else — most importantly the slice or
	// array a batch destination is passed as — has no key to read, so it reports none instead of
	// panicking on NumField. That is what lets a batch destination reach the insert branch it is
	// meant for.
	if t == nil || !v.IsValid() || t.Kind() != reflect.Struct {
		return nil
	}

	if id, foundTagged := findTaggedPrimaryKey(t, v); foundTagged {
		return id
	}

	return findFallbackIDField(t, v)
}

func findTaggedPrimaryKey(t reflect.Type, v reflect.Value) (any, bool) {
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if !field.IsExported() && !field.Anonymous {
			continue
		}
		ann := annotation.ParseAnnotation(field.Tag.Get("gorm"))
		if ann.Skip {
			continue
		}
		if field.IsExported() && ann.PrimaryKey {
			fv := v.Field(i)
			if !fv.IsValid() || fv.IsZero() {
				return nil, true
			}
			return fv.Interface(), true
		}
		if field.Anonymous {
			if field.Type.Kind() == reflect.Struct {
				if id, found := findTaggedPrimaryKey(field.Type, v.Field(i)); found {
					return id, true
				}
			} else if field.Type.Kind() == reflect.Pointer {
				if embType, embVal, ok := derefEmbeddedStruct(field.Type, v.Field(i)); ok {
					if id, found := findTaggedPrimaryKey(embType, embVal); found {
						return id, true
					}
				} else if embType := unwrapStructType(field.Type); embType != nil && typeHasTaggedPrimaryKey(embType) {
					return nil, true
				}
			}
		}
	}

	return nil, false
}

func findFallbackIDField(t reflect.Type, v reflect.Value) any {
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if !field.IsExported() && !field.Anonymous {
			continue
		}
		ann := annotation.ParseAnnotation(field.Tag.Get("gorm"))
		if ann.Skip {
			continue
		}
		if field.Anonymous {
			if field.Type.Kind() == reflect.Struct {
				if id := findFallbackIDField(field.Type, v.Field(i)); id != nil {
					return id
				}
				continue
			}
			if field.Type.Kind() == reflect.Pointer {
				if embType, embVal, ok := derefEmbeddedStruct(field.Type, v.Field(i)); ok {
					if id := findFallbackIDField(embType, embVal); id != nil {
						return id
					}
				}
				continue
			}
		}
		if !field.IsExported() {
			continue
		}
		column := ann.Column
		if column == "" {
			column = str.Of(field.Name).Snake().String()
		}
		if strings.EqualFold(column, "id") {
			fv := v.Field(i)
			if !fv.IsValid() || fv.IsZero() {
				return nil
			}
			return fv.Interface()
		}
	}

	return nil
}

func derefEmbeddedStruct(t reflect.Type, v reflect.Value) (reflect.Type, reflect.Value, bool) {
	for t != nil && t.Kind() == reflect.Pointer {
		if !v.IsValid() || v.IsNil() {
			return nil, reflect.Value{}, false
		}
		t = t.Elem()
		v = v.Elem()
	}
	if t == nil || !v.IsValid() || t.Kind() != reflect.Struct {
		return nil, reflect.Value{}, false
	}

	return t, v, true
}

func unwrapStructType(t reflect.Type) reflect.Type {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t != nil && t.Kind() == reflect.Struct {
		return t
	}

	return nil
}

func typeHasTaggedPrimaryKey(t reflect.Type) bool {
	for i := 0; i < t.NumField(); i++ {
		field := t.Field(i)
		if !field.IsExported() && !field.Anonymous {
			continue
		}
		ann := annotation.ParseAnnotation(field.Tag.Get("gorm"))
		if ann.Skip {
			continue
		}
		if field.IsExported() && ann.PrimaryKey {
			return true
		}
		if field.Anonymous {
			if emb := unwrapStructType(field.Type); emb != nil && typeHasTaggedPrimaryKey(emb) {
				return true
			}
		}
	}

	return false
}
