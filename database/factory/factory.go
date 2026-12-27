package factory

import (
	"maps"
	"reflect"
	"sort"
	"strings"

	"github.com/gradii/framework/contracts/database/factory"
	ormcontract "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/internal/reflectx"
	rowscan "github.com/gradii/framework/database/internal/scan"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/str"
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
	return f.createModels(value, false, attributes...)
}

// CreateQuietly create a model and persist it in the database without firing any events.
func (f *FactoryImpl) CreateQuietly(value any, attributes ...map[string]any) error {
	return f.createModels(value, true, attributes...)
}

// Make a model instance that's not persisted in the database.
func (f *FactoryImpl) Make(value any, attributes ...map[string]any) error {
	return f.buildModels(value, nil, attributes...)
}

func (f *FactoryImpl) createModels(value any, quietly bool, attributes ...map[string]any) error {
	if f.query == nil {
		return errors.OrmInstanceNotInitialized
	}

	return f.buildModels(value, func(elemPtr reflect.Value, zeroCols []string) error {
		return f.queryForCreate(quietly, zeroCols).Create(elemPtr.Interface())
	}, attributes...)
}

func (f *FactoryImpl) queryForCreate(quietly bool, zeroCols []string) ormcontract.EngineQuery {
	q := f.isolatedQuery()
	if quietly {
		q = q.WithoutEvents()
	}
	if len(zeroCols) > 0 {
		q = q.WithZero(zeroCols...)
	}
	return q
}

func (f *FactoryImpl) isolatedQuery() ormcontract.EngineQuery {
	if session, ok := f.query.(ormcontract.QueryWithSession); ok {
		return session.NewSessionQuery()
	}
	if cloner, ok := f.query.(ormcontract.QueryWithClone); ok {
		return cloner.Clone()
	}
	return f.query
}

func (f *FactoryImpl) buildModels(value any, persist func(elemPtr reflect.Value, zeroCols []string) error, attributes ...map[string]any) error {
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
		if count < 0 {
			count = 0
		}
		elemType := reflectValue.Type().Elem()
		isPtrElem := elemType.Kind() == reflect.Pointer
		modelType := elemType
		if isPtrElem {
			modelType = elemType.Elem()
		}
		slice := reflect.MakeSlice(reflectValue.Type(), 0, count)
		for i := 0; i < count; i++ {
			elemPtr, zeroCols, err := makeModelElement(modelType, attributes...)
			if err != nil {
				return err
			}
			if persist != nil {
				if err := persist(elemPtr, zeroCols); err != nil {
					return err
				}
			}
			if isPtrElem {
				slice = reflect.Append(slice, elemPtr)
			} else {
				slice = reflect.Append(slice, elemPtr.Elem())
			}
		}

		rv.Elem().Set(slice)

		return nil
	case reflect.Array:
		count := reflectValue.Len()
		if f.count != nil && *f.count < count {
			count = *f.count
		}
		if count < 0 {
			count = 0
		}
		elemType := reflectValue.Type().Elem()
		isPtrElem := elemType.Kind() == reflect.Pointer
		modelType := elemType
		if isPtrElem {
			modelType = elemType.Elem()
		}
		for i := 0; i < count; i++ {
			elemPtr, zeroCols, err := makeModelElement(modelType, attributes...)
			if err != nil {
				return err
			}
			if persist != nil {
				if err := persist(elemPtr, zeroCols); err != nil {
					return err
				}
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
		if err := rowscan.Attributes(rawAttrs, value, attributeMapper); err != nil {
			return err
		}
		if persist != nil {
			zeroCols := explicitZeroFields(rv.Elem(), rawAttrs)
			return persist(rv, zeroCols)
		}
		return nil
	}
}

func makeModelElement(modelType reflect.Type, attributes ...map[string]any) (reflect.Value, []string, error) {
	elemPtr := reflect.New(modelType)
	rawAttrs, err := getRawAttributes(elemPtr.Interface(), attributes...)
	if err != nil {
		return reflect.Value{}, nil, err
	}
	if rawAttrs == nil {
		return reflect.Value{}, nil, errors.OrmFactoryMissingAttributes.SetModule(errors.ModuleOrm)
	}
	if err := rowscan.Attributes(rawAttrs, elemPtr.Interface(), attributeMapper); err != nil {
		return reflect.Value{}, nil, err
	}
	return elemPtr, explicitZeroFields(elemPtr.Elem(), rawAttrs), nil
}

func explicitZeroFields(target reflect.Value, rawAttrs map[string]any) []string {
	for target.Kind() == reflect.Pointer {
		if target.IsNil() {
			return nil
		}
		target = target.Elem()
	}
	if target.Kind() != reflect.Struct || len(rawAttrs) == 0 {
		return nil
	}

	fields := attributeMapper.TypeMap(target.Type()).Names
	seen := make(map[string]struct{})
	for attrKey := range rawAttrs {
		field := fields[attrKey]
		if field == nil {
			field = fields[str.Of(attrKey).Snake().String()]
		}
		if field == nil {
			for name, candidate := range fields {
				if strings.EqualFold(attrKey, name) {
					field = candidate
					break
				}
			}
		}
		if field == nil {
			continue
		}
		if attrKey != field.Path {
			if _, exactPresent := rawAttrs[field.Path]; exactPresent {
				continue
			}
		}
		fieldValue := reflectx.FieldByIndexesReadOnly(target, field.Index)
		if fieldValue.IsValid() && fieldValue.IsZero() {
			seen[field.Field.Name] = struct{}{}
		}
	}
	if len(seen) == 0 {
		return nil
	}
	zeroCols := make([]string, 0, len(seen))
	for col := range seen {
		zeroCols = append(zeroCols, col)
	}
	sort.Strings(zeroCols)
	return zeroCols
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
	for _, attr := range attributes {
		if attr == nil {
			continue
		}
		if definition == nil {
			definition = make(map[string]any, len(attr))
		}
		maps.Copy(definition, attr)
	}

	return definition, nil
}
