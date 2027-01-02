package gorm

import (
	"reflect"
	"slices"
	"strings"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/gorm/relations"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/errors"
)

// LoadMorph eager-loads per-type relationships onto the polymorphic relation named by relation on
// dest (*Model, *[]Model, *[]*Model, or []*Model), lazy-loading unloaded MorphTo targets first when
// needed, mirroring Eloquent's Model::loadMorph (Eloquent/Model.php:812) and Collection::loadMorph
// (Eloquent/Collection.php:319).
func (r *OrmBuilder) LoadMorph(dest any, relation string, relationsMap map[string]any) error {
	if err := r.err(); err != nil {
		return err
	}
	if relation == "" {
		return errors.OrmQueryEmptyRelation
	}

	parents, sampleParent, err := collectMorphParents(dest)
	if err != nil {
		return err
	}

	desc, err := relations.ResolveRelation(sampleParent, relation)
	if err != nil {
		return err
	}
	if desc.Kind != relKindMorphTo {
		return errors.OrmWhereMorphedToNotMorphTo.Args(relation, modelName(sampleParent))
	}

	if len(parents) == 0 {
		return nil
	}
	if err := r.ensureMorphTargetsLoaded(parents, sampleParent, relation); err != nil {
		return err
	}
	if len(relationsMap) == 0 {
		return nil
	}

	groups, groupOrder := groupLoadedMorphTargets(parents, relation)
	for _, structType := range groupOrder {
		spec, ok := matchMorphRelationsEntry(structType, relationsMap)
		if !ok || spec == nil {
			continue
		}

		entries, err := relations.ParseEagerLoad([]any{spec})
		if err != nil {
			return err
		}
		if len(entries) == 0 {
			continue
		}

		ptrs := groups[structType]
		sliceType := reflect.SliceOf(reflect.PointerTo(structType))
		sliceVal := reflect.MakeSlice(sliceType, len(ptrs), len(ptrs))
		for i, ptr := range ptrs {
			sliceVal.Index(i).Set(ptr)
		}
		holder := reflect.New(sliceType)
		holder.Elem().Set(sliceVal)

		loader := r.fresh()
		loader.explicitConnection = r.explicitConnection
		loader.withoutEvents = r.withoutEvents
		loader.withoutTimestamps = r.withoutTimestamps
		if r.query.State().UseWritePdo {
			loader.query.UseWritePdo()
		}
		for _, entry := range entries {
			loader.eagerLoad = relations.MergeEagerLoadEntry(loader.eagerLoad, entry)
		}
		if err := loader.applyEagerLoads(holder.Interface()); err != nil {
			return err
		}
	}

	return nil
}

// LoadMorphCount loads per-type relationship counts onto the polymorphic relation named by relation
// on dest (*Model, *[]Model, *[]*Model, or []*Model), lazy-loading unloaded MorphTo targets first
// when needed, mirroring Eloquent's Model::loadMorphCount (Eloquent/Model.php:956) and
// Collection::loadMorphCount (Eloquent/Collection.php:336 -> Collection::loadAggregate, :113-140).
func (r *OrmBuilder) LoadMorphCount(dest any, relation string, relationsMap map[string]any) error {
	if err := r.err(); err != nil {
		return err
	}
	if relation == "" {
		return errors.OrmQueryEmptyRelation
	}

	parents, sampleParent, err := collectMorphParents(dest)
	if err != nil {
		return err
	}

	desc, err := relations.ResolveRelation(sampleParent, relation)
	if err != nil {
		return err
	}
	if desc.Kind != relKindMorphTo {
		return errors.OrmWhereMorphedToNotMorphTo.Args(relation, modelName(sampleParent))
	}

	if len(parents) == 0 {
		return nil
	}
	if err := r.ensureMorphTargetsLoaded(parents, sampleParent, relation); err != nil {
		return err
	}
	if len(relationsMap) == 0 {
		return nil
	}

	groups, groupOrder := groupLoadedMorphTargets(parents, relation)
	for _, structType := range groupOrder {
		spec, ok := matchMorphRelationsEntry(structType, relationsMap)
		if !ok || spec == nil {
			continue
		}

		countArgs, err := normalizeLoadCountArgs(spec)
		if err != nil {
			return err
		}
		if len(countArgs) == 0 {
			continue
		}

		if err := r.loadCountGroup(structType, groups[structType], countArgs); err != nil {
			return err
		}
	}

	return nil
}

// loadCountGroup executes Collection::loadAggregate(relations, '*', 'count') for one homogeneous
// group of loaded target model pointers:
//
//	SELECT "<pk>", (SELECT count(*) ...) AS "<rel>_count" FROM "<table>" WHERE "<table>"."<pk>" IN (...)
//
// and merges only the non-key aggregate columns back onto every in-memory target pointer matching
// each returned key, leaving all other fields and loaded relations on the target untouched.
func (r *OrmBuilder) loadCountGroup(structType reflect.Type, ptrs []reflect.Value, countArgs []any) error {
	if len(ptrs) == 0 || len(countArgs) == 0 {
		return nil
	}

	sample := reflect.New(structType).Interface()
	relatedSchema, err := parseSchema(sample)
	if err != nil {
		return err
	}
	if len(relatedSchema.PrimaryFields) != 1 {
		return errors.OrmQueryPrimaryKeyNotFound.Args(relatedSchema.Name)
	}
	pkField := relatedSchema.PrimaryFields[0]

	keys := make([]any, 0, len(ptrs))
	byKey := make(map[string][]reflect.Value, len(ptrs))
	for _, ptr := range ptrs {
		val, zero := pkField.ValueOf(r.ctx, ptr.Elem())
		if zero {
			continue
		}
		val = derefKeyValue(val)
		if val == nil || emptyKeyValue(val) {
			continue
		}
		k := dictKey(val)
		keys = append(keys, val)
		byKey[k] = append(byKey[k], ptr)
	}
	if len(keys) == 0 {
		return nil
	}

	qualPK := relatedSchema.Table + "." + pkField.DBName
	for _, chunk := range chunkKeys(keys, r.chunkSize()) {
		// Mirror Model::newModelQuery() (Model.php:1608): no automatic SoftDeletingScope on the
		// outer table so soft-deleted models already loaded in memory still receive their counts,
		// while WithCount's inner subquery still applies the related model's own scopes.
		countQuery := r.fresh()
		if r.query.State().UseWritePdo {
			countQuery.query.UseWritePdo()
		}
		countQuery = countQuery.Model(sample).(*OrmBuilder).bindConnection().WithTrashed().(*OrmBuilder)
		if err := countQuery.err(); err != nil {
			return err
		}
		if isIntegerKeyType(pkField.FieldType) && allIntegerKeys(chunk) {
			countQuery.query.WhereIntegerInRaw(qualPK, chunk, core.BooleanAnd, false)
		} else {
			countQuery.query.WhereIn(qualPK, chunk, core.BooleanAnd, false)
		}
		countQuery = countQuery.Select(pkField.DBName).WithCount(countArgs...).(*OrmBuilder)
		if err := countQuery.err(); err != nil {
			return err
		}

		statement, bindings, err := countQuery.compileSelect()
		if err != nil {
			return err
		}
		rows, err := countQuery.queryRows(statement, bindings)
		if err != nil {
			return err
		}
		cols, colErr := rows.Columns()
		if colErr != nil {
			_ = rows.Close()
			return colErr
		}
		var fetched []map[string]any
		for rows.Next() {
			rowMap, scanErr := scanRowMap(rows, cols)
			if scanErr != nil {
				_ = rows.Close()
				return scanErr
			}
			fetched = append(fetched, rowMap)
		}
		if rowsErr := rows.Err(); rowsErr != nil {
			_ = rows.Close()
			return rowsErr
		}
		_ = rows.Close()

		for _, rowMap := range fetched {
			pkVal, hasPK := lookupRowColumn(rowMap, pkField.DBName)
			if !hasPK {
				continue
			}
			targets := byKey[dictKey(derefKeyValue(pkVal))]
			if len(targets) == 0 {
				continue
			}
			extra := make(map[string]any, len(rowMap))
			for col, val := range rowMap {
				if strings.EqualFold(col, pkField.DBName) {
					continue
				}
				extra[col] = val
			}
			if len(extra) == 0 {
				continue
			}
			for _, targetPtr := range targets {
				if err := countQuery.scanRow(extra, targetPtr.Interface()); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func lookupRowColumn(row map[string]any, name string) (any, bool) {
	if val, ok := row[name]; ok {
		return val, true
	}
	for k, v := range row {
		if strings.EqualFold(k, name) {
			return v, true
		}
	}
	return nil, false
}

// collectMorphParents validates dest (*Model, *[]Model, *[]*Model, or []*Model) and returns its
// non-nil struct values plus a sample parent pointer for relation resolution.
func collectMorphParents(dest any) ([]reflect.Value, any, error) {
	if dest == nil {
		return nil, nil, errors.OrmQueryModelNotPointer
	}

	rv := reflect.ValueOf(dest)
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return nil, nil, errors.OrmQueryModelNotPointer
		}
		elem := rv.Elem()
		switch elem.Kind() {
		case reflect.Struct:
			sample := reflect.New(elem.Type()).Interface()
			return []reflect.Value{elem}, sample, nil
		case reflect.Slice:
			elemType := elem.Type().Elem()
			isPtr := elemType.Kind() == reflect.Pointer
			structType := elemType
			if isPtr {
				structType = elemType.Elem()
			}
			if structType.Kind() != reflect.Struct {
				return nil, nil, errors.OrmQueryModelNotPointer
			}
			sample := reflect.New(structType).Interface()
			out := make([]reflect.Value, 0, elem.Len())
			for i := 0; i < elem.Len(); i++ {
				item := elem.Index(i)
				if isPtr {
					if item.IsNil() {
						continue
					}
					item = item.Elem()
				}
				out = append(out, item)
			}
			return out, sample, nil
		default:
			return nil, nil, errors.OrmQueryModelNotPointer
		}
	case reflect.Slice:
		// Also accept []*Model passed directly by slice header since each element is already a
		// pointer to its struct in memory.
		elemType := rv.Type().Elem()
		if elemType.Kind() != reflect.Pointer || elemType.Elem().Kind() != reflect.Struct {
			return nil, nil, errors.OrmQueryModelNotPointer
		}
		sample := reflect.New(elemType.Elem()).Interface()
		out := make([]reflect.Value, 0, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			item := rv.Index(i)
			if item.IsNil() {
				continue
			}
			out = append(out, item.Elem())
		}
		return out, sample, nil
	default:
		return nil, nil, errors.OrmQueryModelNotPointer
	}
}

// ensureMorphTargetsLoaded lazy-loads relation only onto the subset of parents whose MorphTo
// field is currently nil, issuing zero queries when all parents already carry a loaded target.
func (r *OrmBuilder) ensureMorphTargetsLoaded(parents []reflect.Value, sampleParent any, relation string) error {
	structType := indirectStructType(reflect.TypeOf(sampleParent))
	if structType == nil {
		return nil
	}

	ptrSliceType := reflect.SliceOf(reflect.PointerTo(structType))
	unloaded := reflect.MakeSlice(ptrSliceType, 0, len(parents))
	for _, parent := range parents {
		fieldVal, ok := findExportedFieldByName(parent, relation)
		if !ok || isMorphFieldLoaded(fieldVal) {
			continue
		}
		if !parent.CanAddr() {
			continue
		}
		unloaded = reflect.Append(unloaded, parent.Addr())
	}
	if unloaded.Len() == 0 {
		return nil
	}

	holder := reflect.New(ptrSliceType)
	holder.Elem().Set(unloaded)

	return r.Load(holder.Interface(), relation)
}

func isMorphFieldLoaded(fieldVal reflect.Value) bool {
	switch fieldVal.Kind() {
	case reflect.Interface:
		if fieldVal.IsNil() {
			return false
		}
		elem := fieldVal.Elem()
		if elem.Kind() == reflect.Pointer && elem.IsNil() {
			return false
		}
		return true
	case reflect.Pointer:
		return !fieldVal.IsNil()
	default:
		return false
	}
}

func groupLoadedMorphTargets(parents []reflect.Value, relation string) (map[reflect.Type][]reflect.Value, []reflect.Type) {
	groups := make(map[reflect.Type][]reflect.Value)
	var order []reflect.Type

	for _, parent := range parents {
		fieldVal, ok := findExportedFieldByName(parent, relation)
		if !ok {
			continue
		}
		if fieldVal.Kind() == reflect.Interface {
			if fieldVal.IsNil() {
				continue
			}
			fieldVal = fieldVal.Elem()
		}

		var targetPtr reflect.Value
		switch fieldVal.Kind() {
		case reflect.Pointer:
			if fieldVal.IsNil() || fieldVal.Elem().Kind() != reflect.Struct {
				continue
			}
			targetPtr = fieldVal
		case reflect.Struct:
			if !fieldVal.CanAddr() {
				continue
			}
			targetPtr = fieldVal.Addr()
		default:
			continue
		}

		structType := targetPtr.Type().Elem()
		if _, seen := groups[structType]; !seen {
			order = append(order, structType)
		}
		groups[structType] = append(groups[structType], targetPtr)
	}

	return groups, order
}

func findExportedFieldByName(structVal reflect.Value, name string) (reflect.Value, bool) {
	t := structVal.Type()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		if f.Name == name {
			return structVal.Field(i), true
		}
	}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() || !f.Anonymous {
			continue
		}
		sub := structVal.Field(i)
		if sub.Kind() == reflect.Pointer {
			if sub.IsNil() {
				continue
			}
			sub = sub.Elem()
		}
		if sub.Kind() == reflect.Struct {
			if found, ok := findExportedFieldByName(sub, name); ok {
				return found, true
			}
		}
	}
	return reflect.Value{}, false
}

// matchMorphRelationsEntry finds the entry in relationsMap targeting structType. Callers may key
// the map by morph alias ("comment"), MorphClass(), table name ("comments"), bare struct name
// ("polyComment"), package-qualified type ("pkg.polyComment"), or full pkgPath.Name.
func matchMorphRelationsEntry(structType reflect.Type, relationsMap map[string]any) (any, bool) {
	sample := reflect.New(structType).Interface()

	var candidates []string
	if morphClass, err := resolveMorphedModelClass(sample); err == nil && morphClass != "" {
		candidates = append(candidates, morphClass)
	}
	if alias, ok := morphmap.AliasOf(sample); ok && alias != "" {
		candidates = append(candidates, alias)
	}
	if table, err := tableNameFor(sample); err == nil && table != "" {
		candidates = append(candidates, table)
	}
	candidates = append(candidates, structType.Name(), structType.String(), typeClassName(structType))

	for _, candidate := range candidates {
		if candidate == "" {
			continue
		}
		if spec, exists := relationsMap[candidate]; exists {
			return spec, true
		}
	}

	// Fallback: normalize map keys via resolveMorphedString in deterministic sorted order.
	targetAlias, _ := morphmap.AliasOf(sample)
	if targetAlias != "" {
		keys := make([]string, 0, len(relationsMap))
		for k := range relationsMap {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			if resolveMorphedString(k) == targetAlias {
				return relationsMap[k], true
			}
		}
	}

	return nil, false
}

func normalizeLoadCountArgs(spec any) ([]any, error) {
	switch v := spec.(type) {
	case nil:
		return nil, nil
	case string:
		return []any{v}, nil
	case []string:
		if len(v) == 0 {
			return nil, nil
		}
		out := make([]any, len(v))
		for i, s := range v {
			out[i] = s
		}
		return out, nil
	case contractsorm.RelationCount:
		return []any{v}, nil
	case []contractsorm.RelationCount:
		if len(v) == 0 {
			return nil, nil
		}
		out := make([]any, len(v))
		for i, rc := range v {
			out[i] = rc
		}
		return out, nil
	case []any:
		if len(v) == 0 {
			return nil, nil
		}
		var out []any
		for _, item := range v {
			sub, err := normalizeLoadCountArgs(item)
			if err != nil {
				return nil, err
			}
			out = append(out, sub...)
		}
		return out, nil
	case map[string]contractsorm.RelationCallback:
		if len(v) == 0 {
			return nil, nil
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		out := make([]any, 0, len(keys))
		for _, k := range keys {
			out = append(out, contractsorm.RelationCount{Name: k, Callback: v[k]})
		}
		return out, nil
	case map[string]func(contractsorm.EngineQuery) contractsorm.EngineQuery:
		if len(v) == 0 {
			return nil, nil
		}
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		out := make([]any, 0, len(keys))
		for _, k := range keys {
			var cb contractsorm.RelationCallback
			if v[k] != nil {
				cb = contractsorm.RelationCallback(v[k])
			}
			out = append(out, contractsorm.RelationCount{Name: k, Callback: cb})
		}
		return out, nil
	default:
		return nil, errors.OrmRelationInvalidArgument.Args(spec)
	}
}
