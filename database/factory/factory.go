package factory

import (
	"maps"
	"reflect"

	"github.com/gradii/framework/contracts/database/factory"
	ormcontract "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/internal/reflectx"
	rowscan "github.com/gradii/framework/database/internal/scan"
	"github.com/gradii/framework/errors"
)

// Factory attributes name Go fields, including embedded fields. Database column
// tags belong to the persistence layer and do not rename factory attributes.
var attributeMapper = reflectx.NewMapperFunc("", func(name string) string { return name })

type FactoryImpl struct {
	count *int                    // number of models to generate
	query ormcontract.EngineQuery // query instance
}

func NewFactoryImpl(query ormcontract.EngineQuery) *FactoryImpl {
	return &FactoryImpl{
		query: query,
	}
}

// Count Specify the number of models you wish to create / make.
func (f *FactoryImpl) Count(count int) ormcontract.Factory {
	return f.newInstance(map[string]any{"count": count})
}

// Create a model and persist it in the database.
func (f *FactoryImpl) Create(value any, attributes ...map[string]any) error {
	if f.query == nil {
		return errors.OrmInstanceNotInitialized
	}
	if err := f.Make(value, attributes...); err != nil {
		return err
	}

	return f.query.Create(value)
}

// CreateQuietly create a model and persist it in the database without firing any events.
func (f *FactoryImpl) CreateQuietly(value any, attributes ...map[string]any) error {
	if f.query == nil {
		return errors.OrmInstanceNotInitialized
	}
	if err := f.Make(value, attributes...); err != nil {
		return err
	}

	return f.query.WithoutEvents().Create(value)
}

// Make a model instance that's not persisted in the database.
func (f *FactoryImpl) Make(value any, attributes ...map[string]any) error {
	rv := reflect.ValueOf(value)
	if !rv.IsValid() || rv.Kind() != reflect.Pointer || rv.IsNil() {
		return errors.OrmQueryModelNotPointer
	}

	reflectValue := rv.Elem()
	switch reflectValue.Kind() {
	case reflect.Slice:
		count := 1
		if f.count != nil {
			count = *f.count
		}
		elemType := reflectValue.Type().Elem()
		isPtrElem := elemType.Kind() == reflect.Pointer
		modelType := elemType
		if isPtrElem {
			modelType = elemType.Elem()
		}
		for i := 0; i < count; i++ {
			elemPtr, err := makeModelElement(modelType, attributes...)
			if err != nil {
				return err
			}
			if isPtrElem {
				reflectValue = reflect.Append(reflectValue, elemPtr)
			} else {
				reflectValue = reflect.Append(reflectValue, elemPtr.Elem())
			}
		}

		rv.Elem().Set(reflectValue)

		return nil
	case reflect.Array:
		count := reflectValue.Len()
		if f.count != nil && *f.count < count {
			count = *f.count
		}
		elemType := reflectValue.Type().Elem()
		isPtrElem := elemType.Kind() == reflect.Pointer
		modelType := elemType
		if isPtrElem {
			modelType = elemType.Elem()
		}
		for i := 0; i < count; i++ {
			elemPtr, err := makeModelElement(modelType, attributes...)
			if err != nil {
				return err
			}
			if isPtrElem {
				reflectValue.Index(i).Set(elemPtr)
			} else {
				reflectValue.Index(i).Set(elemPtr.Elem())
			}
		}

		return nil
	default:
		rawAttrs, err := getRawAttributes(value, attributes...)
		if err != nil {
			return err
		}
		if rawAttrs == nil {
			return errors.OrmFactoryMissingAttributes.SetModule(errors.ModuleOrm)
		}
		return rowscan.Attributes(rawAttrs, value, attributeMapper)
	}
}

func makeModelElement(modelType reflect.Type, attributes ...map[string]any) (reflect.Value, error) {
	elemPtr := reflect.New(modelType)
	rawAttrs, err := getRawAttributes(elemPtr.Interface(), attributes...)
	if err != nil {
		return reflect.Value{}, err
	}
	if rawAttrs == nil {
		return reflect.Value{}, errors.OrmFactoryMissingAttributes.SetModule(errors.ModuleOrm)
	}
	if err := rowscan.Attributes(rawAttrs, elemPtr.Interface(), attributeMapper); err != nil {
		return reflect.Value{}, err
	}
	return elemPtr, nil
}

// newInstance create a new factory instance.
func (f *FactoryImpl) newInstance(attributes ...map[string]any) ormcontract.Factory {
	instance := &FactoryImpl{
		count: f.count,
		query: f.query,
	}

	if len(attributes) > 0 {
		attr := attributes[0]
		if count, ok := attr["count"].(int); ok {
			instance.count = &count
		}
	}

	return instance
}

func getRawAttributes(value any, attributes ...map[string]any) (map[string]any, error) {
	factoryModel, exist := value.(factory.Model)
	if !exist {
		return nil, errors.OrmFactoryMissingMethod.Args(reflect.TypeOf(value).String()).SetModule(errors.ModuleOrm)
	}

	fac := factoryModel.Factory()
	if fac == nil {
		return nil, errors.OrmFactoryMissingAttributes.SetModule(errors.ModuleOrm)
	}

	definition := fac.Definition()
	if definition != nil {
		definition = maps.Clone(definition)
	}
	if len(attributes) > 0 && attributes[0] != nil {
		if definition == nil {
			definition = make(map[string]any, len(attributes[0]))
		}
		maps.Copy(definition, attributes[0])
	}

	return definition, nil
}
