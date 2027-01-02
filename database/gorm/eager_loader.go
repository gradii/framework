package gorm

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"fmt"
	"reflect"
	"strings"

	"github.com/samber/lo"

	contractsorm "github.com/gradii/framework/contracts/database/orm"

	"github.com/gradii/framework/database/gorm/relations"
	"github.com/gradii/framework/database/orm/morphmap"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/str"
)

// defaultEagerLoadChunkSize is the WHERE IN list size at which we split a single eager-load
// query into multiple round-trips. 1000 covers the strictest mainstream limits:
// Oracle's hard cap of 1000 expressions and SQLite's default SQLITE_MAX_VARIABLE_NUMBER of 999.
// PostgreSQL/MySQL/SQL Server have higher limits but their planners also slow down dramatically
// past a few thousand entries, so chunking is a net win even where it isn't strictly required.
//
// The size can be overridden per-app via the `database.eager_load_chunk_size` config key. A value
// <= 0 disables chunking entirely (single IN clause regardless of length).
const defaultEagerLoadChunkSize = 1000

// applyEagerLoads runs all queued With entries against the just-loaded dest. It must be
// called by terminal methods (Get / Find / First / FirstOrFail / FirstOr / Cursor) after the main
// query has populated dest, and only when conditions.eagerLoad is non-empty. The queued slice is
// left in place, mirroring Eloquent's eagerLoadRelations, so reusing a query still eager-loads its
// relations on subsequent reads.
func (r *OrmBuilder) applyEagerLoads(dest any) error {
	if len(r.eagerLoad) == 0 {
		return nil
	}
	parents, err := collectEagerParents(dest)
	if err != nil {
		return err
	}
	if len(parents) == 0 {
		return nil
	}
	return r.runEagerLoads(parents, r.eagerLoad)
}

// runEagerLoads iterates the eager-load entries and dispatches each top-level relation to its
// kind-specific loader. Nested entries (those whose name contains a dot) are handled by the
// trickle-down recursion inside each loader, mirroring fedaco's eagerLoadRelations.
func (r *OrmBuilder) runEagerLoads(parents []reflect.Value, entries []eagerLoadEntry) error {
	if len(parents) == 0 || len(entries) == 0 {
		return nil
	}
	parentModel := newSampleModel(parents[0])
	for _, entry := range entries {
		if strings.Contains(entry.Relation, ".") {
			continue
		}
		nested := relations.DirectNestedEntries(entries, entry.Relation)
		if err := r.loadOneRelation(parents, parentModel, entry, nested); err != nil {
			return err
		}
	}
	return nil
}

func (r *OrmBuilder) loadOneRelation(parents []reflect.Value, parentModel any, entry eagerLoadEntry, nested []eagerLoadEntry) error {
	_, err := r.loadOneRelationWithMode(parents, parentModel, entry, nested, true)
	return err
}

func (r *OrmBuilder) loadOneRelationWithMode(parents []reflect.Value, parentModel any, entry eagerLoadEntry, nested []eagerLoadEntry, recurse bool) ([]eagerLoadEntry, error) {
	desc, err := relations.ResolveRelation(parentModel, entry.Relation)
	if err != nil {
		return nil, err
	}
	switch desc.Kind {
	case relKindHasOne, relKindHasMany:
		return r.loadHasOneOrManyWithMode(parents, parentModel, desc, entry, nested, desc.Kind == relKindHasMany, recurse)
	case relKindBelongsTo:
		return r.loadBelongsToWithMode(parents, parentModel, desc, entry, nested, recurse)
	case relKindMany2Many:
		return r.loadMany2ManyKindWithMode(parents, parentModel, desc, entry, nested, false, recurse)
	case relKindMorphOne, relKindMorphMany:
		return r.loadMorphWithMode(parents, parentModel, desc, entry, nested, desc.Kind == relKindMorphMany, recurse)
	case relKindMorphTo:
		return r.loadMorphToWithMode(parents, parentModel, desc, entry, nested, recurse)
	case relKindMorphToMany:
		return r.loadMany2ManyKindWithMode(parents, parentModel, desc, entry, nested, true, recurse)
	case relKindHasOneThrough, relKindHasManyThrough:
		return r.loadThroughWithMode(parents, parentModel, desc, entry, nested, desc.Kind == relKindHasManyThrough, recurse)
	}
	return nil, errors.OrmRelationUnsupported.Args(entry.Relation, reflect.TypeOf(parentModel).String(), fmt.Sprintf("kind=%d", desc.Kind))
}

func (r *OrmBuilder) eagerRelatedQuery(related any) *OrmBuilder {
	rel := r.relatedQuery(related).(*OrmBuilder)
	if r.withoutEvents {
		rel.withoutEvents = true
	}
	return rel
}

func (r *OrmBuilder) probeCallbackEagerLoads(parentModel any, entry eagerLoadEntry) ([]eagerLoadEntry, error) {
	if entry.Callback == nil {
		return nil, nil
	}
	desc, err := relations.ResolveRelation(parentModel, entry.Relation)
	if err != nil {
		return nil, err
	}
	targetModel := desc.RelatedModel
	if targetModel == nil {
		targetModel = parentModel
	}
	probe := r.eagerRelatedQuery(targetModel)
	ret := entry.Callback(probe.eagerCallbackTarget(probe, desc, parentModel, entry.Relation))
	if scoped, ok := ormBuilderOf(ret); ok && scoped != nil {
		probe = scoped
	} else if err := builderErrOf(ret); err != nil {
		return nil, err
	}
	return probe.GetEagerLoads(), nil
}

func mergeChildEagerLoads(onQueryLoads, nested, callbackLoads []eagerLoadEntry) []eagerLoadEntry {
	if len(onQueryLoads) == 0 && len(callbackLoads) == 0 {
		return nested
	}
	var merged []eagerLoadEntry
	for _, entry := range onQueryLoads {
		merged = relations.MergeEagerLoadEntry(merged, entry)
	}
	for _, entry := range nested {
		merged = relations.MergeEagerLoadEntry(merged, entry)
	}
	for _, entry := range callbackLoads {
		merged = relations.MergeEagerLoadEntry(merged, entry)
	}
	return merged
}

// ---------------------------------------------------------------------------
// Per-kind loaders
// ---------------------------------------------------------------------------

func (r *OrmBuilder) loadHasOneOrMany(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry, isMany bool) error {
	_, err := r.loadHasOneOrManyWithMode(parents, parentModel, desc, entry, nested, isMany, true)
	return err
}

func (r *OrmBuilder) loadHasOneOrManyWithMode(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry, isMany bool, recurse bool) ([]eagerLoadEntry, error) {
	if len(desc.References) == 0 {
		return nil, errors.OrmRelationUnsupported.Args(entry.Relation, "", "no references")
	}
	ref := desc.References[0]
	parentSchema, err := parseSchema(parentModel)
	if err != nil {
		return nil, err
	}
	parentField, ok := parentSchema.FieldsByDBName[ref.PrimaryColumn]
	if !ok {
		return nil, errors.OrmRelationUnsupported.Args(entry.Relation, parentSchema.Name, "no parent field for "+ref.PrimaryColumn)
	}

	// HasOne is the to-one member of this family: a WithDefault declaration fills the parents the
	// read leaves unmatched, including those with an empty local key (Laravel's initRelation seeds
	// every model before the query).
	var defaultFor func(parent reflect.Value) ([]reflect.Value, error)
	if !isMany {
		defaultFor = r.relationDefaultFor(desc, parentModel)
	}

	keys := extractKeys(r, parents, parentField)
	if len(keys) == 0 {
		if err := r.maybeRecurseEmpty(parents, entry.Relation, isMany, nested, defaultFor); err != nil {
			return nil, err
		}
		if !recurse && entry.Callback != nil {
			return r.probeCallbackEagerLoads(parentModel, entry)
		}
		return nil, nil
	}

	rel := r.eagerRelatedQuery(desc.RelatedModel)
	if err := rel.err(); err != nil {
		return nil, err
	}

	// The column is named without quotes: the compiler quotes each segment itself, and a name that
	// arrived already quoted would be quoted a second time.
	rows, mergedNested, err := rel.runChunkedRelatedQueryCompiled(keys, desc, entry, parentModel, nested, func(chunk []any) *OrmBuilder {
		col := desc.RelatedTable + "." + ref.ForeignColumn
		if !isMany {
			return rel.eagerOneChild(desc.RelatedTable, col, chunk, "", "")
		}

		return rel.relatedChild(desc.RelatedTable, col, chunk)
	})
	if err != nil {
		return nil, err
	}

	relatedSchema, err := parseSchema(desc.RelatedModel)
	if err != nil {
		return nil, err
	}
	fkField, ok := relatedSchema.FieldsByDBName[ref.ForeignColumn]
	if !ok {
		return nil, errors.OrmRelationUnsupported.Args(entry.Relation, relatedSchema.Name, "no related FK field for "+ref.ForeignColumn)
	}

	dict := make(map[string][]reflect.Value, len(rows))
	for _, row := range rows {
		val, _ := fkField.ValueOf(r.ctx, row.Elem())
		dict[dictKey(val)] = append(dict[dictKey(val)], row)
	}

	if err := r.applyInverseRelations(desc, parents, parentField, dict, !isMany); err != nil {
		return nil, err
	}
	if err := r.assignToParents(parents, parentField, entry.Relation, dict, isMany, defaultFor); err != nil {
		return nil, err
	}
	if !recurse {
		return mergedNested, nil
	}
	return nil, rel.recurseNested(rows, mergedNested)
}

func (r *OrmBuilder) loadBelongsTo(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry) error {
	_, err := r.loadBelongsToWithMode(parents, parentModel, desc, entry, nested, true)
	return err
}

func (r *OrmBuilder) loadBelongsToWithMode(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry, recurse bool) ([]eagerLoadEntry, error) {
	if len(desc.References) == 0 {
		return nil, errors.OrmRelationUnsupported.Args(entry.Relation, "", "no references")
	}
	ref := desc.References[0]
	parentSchema, err := parseSchema(parentModel)
	if err != nil {
		return nil, err
	}
	// For BelongsTo: ref.foreignTable=parent, ref.foreignColumn=FK on parent;
	// ref.primaryTable=related, ref.primaryColumn=PK on related.
	fkField, ok := parentSchema.FieldsByDBName[ref.ForeignColumn]
	if !ok {
		return nil, errors.OrmRelationUnsupported.Args(entry.Relation, parentSchema.Name, "no parent FK field for "+ref.ForeignColumn)
	}

	// With a WithDefault declaration, parents whose foreign key is null or points at no row take
	// the default instance — getResults' is_null short-circuit and its first()-null fallback.
	defaultFor := r.relationDefaultFor(desc, parentModel)

	keys := extractKeys(r, parents, fkField)
	if len(keys) == 0 {
		if err := r.maybeRecurseEmpty(parents, entry.Relation, false, nested, defaultFor); err != nil {
			return nil, err
		}
		if !recurse && entry.Callback != nil {
			return r.probeCallbackEagerLoads(parentModel, entry)
		}
		return nil, nil
	}

	rel := r.eagerRelatedQuery(desc.RelatedModel)
	if err := rel.err(); err != nil {
		return nil, err
	}

	// The column is named without quotes: the compiler quotes each segment itself, and a name that
	// arrived already quoted would be quoted a second time.
	rows, mergedNested, err := rel.runChunkedRelatedQueryCompiled(keys, desc, entry, parentModel, nested, func(chunk []any) *OrmBuilder {
		return rel.relatedChild(desc.RelatedTable, desc.RelatedTable+"."+ref.PrimaryColumn, chunk)
	})
	if err != nil {
		return nil, err
	}

	relatedSchema, err := parseSchema(desc.RelatedModel)
	if err != nil {
		return nil, err
	}
	pkField, ok := relatedSchema.FieldsByDBName[ref.PrimaryColumn]
	if !ok {
		return nil, errors.OrmRelationUnsupported.Args(entry.Relation, relatedSchema.Name, "no related PK field for "+ref.PrimaryColumn)
	}

	dict := make(map[string][]reflect.Value, len(rows))
	for _, row := range rows {
		val, _ := pkField.ValueOf(r.ctx, row.Elem())
		dict[dictKey(val)] = append(dict[dictKey(val)], row)
	}

	if err := r.assignToParents(parents, fkField, entry.Relation, dict, false, defaultFor); err != nil {
		return nil, err
	}
	if !recurse {
		return mergedNested, nil
	}
	return nil, rel.recurseNested(rows, mergedNested)
}

func (r *OrmBuilder) loadMorph(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry, isMany bool) error {
	_, err := r.loadMorphWithMode(parents, parentModel, desc, entry, nested, isMany, true)
	return err
}

func (r *OrmBuilder) loadMorphWithMode(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry, isMany bool, recurse bool) ([]eagerLoadEntry, error) {
	if len(desc.References) == 0 {
		return nil, errors.OrmRelationUnsupported.Args(entry.Relation, "", "no references")
	}
	ref := desc.References[0]
	parentSchema, err := parseSchema(parentModel)
	if err != nil {
		return nil, err
	}
	parentField, ok := parentSchema.FieldsByDBName[ref.PrimaryColumn]
	if !ok {
		return nil, errors.OrmRelationUnsupported.Args(entry.Relation, parentSchema.Name, "no parent field for "+ref.PrimaryColumn)
	}

	// MorphOne is the to-one member of this family: a WithDefault declaration fills the parents
	// the read leaves unmatched, including those with an empty local key, exactly as HasOne does.
	var defaultFor func(parent reflect.Value) ([]reflect.Value, error)
	if !isMany {
		defaultFor = r.relationDefaultFor(desc, parentModel)
	}

	keys := extractKeys(r, parents, parentField)
	if len(keys) == 0 {
		if err := r.maybeRecurseEmpty(parents, entry.Relation, isMany, nested, defaultFor); err != nil {
			return nil, err
		}
		if !recurse && entry.Callback != nil {
			return r.probeCallbackEagerLoads(parentModel, entry)
		}
		return nil, nil
	}

	rel := r.eagerRelatedQuery(desc.RelatedModel)
	if err := rel.err(); err != nil {
		return nil, err
	}

	// The child is the related table filtered by the foreign key and by the relation's own morph
	// value, which is what separates a MorphOne / MorphMany from the plain HasOne / HasMany it is
	// shaped like. Both columns are named without quotes: the compiler quotes each segment itself,
	// and a name that arrived already quoted would be quoted a second time.
	rows, mergedNested, err := rel.runChunkedRelatedQueryCompiled(keys, desc, entry, parentModel, nested, func(chunk []any) *OrmBuilder {
		fkCol := desc.RelatedTable + "." + ref.ForeignColumn
		morphCol := desc.RelatedTable + "." + desc.MorphTypeColumn
		if !isMany {
			return rel.eagerOneChild(desc.RelatedTable, fkCol, chunk, morphCol, desc.MorphValue)
		}

		return rel.relatedChild(desc.RelatedTable, fkCol, chunk).
			Where(morphCol, desc.MorphValue).(*OrmBuilder)
	})
	if err != nil {
		return nil, err
	}

	relatedSchema, err := parseSchema(desc.RelatedModel)
	if err != nil {
		return nil, err
	}
	fkField, ok := relatedSchema.FieldsByDBName[ref.ForeignColumn]
	if !ok {
		return nil, errors.OrmRelationUnsupported.Args(entry.Relation, relatedSchema.Name, "no related FK field for "+ref.ForeignColumn)
	}

	dict := make(map[string][]reflect.Value, len(rows))
	for _, row := range rows {
		val, _ := fkField.ValueOf(r.ctx, row.Elem())
		dict[dictKey(val)] = append(dict[dictKey(val)], row)
	}

	if err := r.applyInverseRelations(desc, parents, parentField, dict, !isMany); err != nil {
		return nil, err
	}
	if err := r.assignToParents(parents, parentField, entry.Relation, dict, isMany, defaultFor); err != nil {
		return nil, err
	}
	if !recurse {
		return mergedNested, nil
	}
	return nil, rel.recurseNested(rows, mergedNested)
}

// loadMorphTo eager-loads the inverse polymorphic relation. Unlike the outbound MorphOne /
// MorphMany loaders, the related Go type is unknown at descriptor build time and discovered per
// row from the value of the *_type column. Parents are bucketed by morph type, and each bucket
// runs an IN query against its resolved table.
func (r *OrmBuilder) loadMorphTo(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry) error {
	_, err := r.loadMorphToWithMode(parents, parentModel, desc, entry, nested, true)
	return err
}

func (r *OrmBuilder) loadMorphToWithMode(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry, recurse bool) ([]eagerLoadEntry, error) {
	parentSchema, err := parseSchema(parentModel)
	if err != nil {
		return nil, err
	}
	typeField, ok := parentSchema.FieldsByDBName[desc.MorphTypeColumn]
	if !ok {
		return nil, errors.OrmRelationUnsupported.Args(entry.Relation, parentSchema.Name, "no parent field for "+desc.MorphTypeColumn)
	}
	idField, ok := parentSchema.FieldsByDBName[desc.MorphIDColumn]
	if !ok {
		return nil, errors.OrmRelationUnsupported.Args(entry.Relation, parentSchema.Name, "no parent field for "+desc.MorphIDColumn)
	}

	// Bucket parents by morph type, deduplicating IDs per bucket.
	type bucket struct {
		keys     []any
		seenKeys map[string]struct{}
	}
	buckets := make(map[string]*bucket)
	bucketOrder := make([]string, 0)
	parentMorphKey := make([]string, len(parents))  // morph type per parent
	parentBucketKey := make([]string, len(parents)) // dictKey of id per parent
	for i, parent := range parents {
		typeVal, typeZero := typeField.ValueOf(r.ctx, parent)
		idVal, idZero := idField.ValueOf(r.ctx, parent)
		// The type is recorded even when the parent carries no id, so a default instance can be
		// resolved from the class the type column names.
		morphType := ""
		if !typeZero {
			// Like the id half below, the type may sit behind a pointer or a driver.Valuer
			// wrapper (a nullable morph_type column); the morph map must see the value the field
			// carries, never the pointer address fmt.Sprint would render.
			morphType = morphTypeToString(derefKeyValue(typeVal))
		}
		parentMorphKey[i] = morphType
		if typeZero || idZero || morphType == "" {
			continue
		}
		// The morph id may sit in a pointer-typed field; the bucket and the IN list both carry
		// the value it addresses.
		idVal = derefKeyValue(idVal)
		k := dictKey(idVal)
		b, exists := buckets[morphType]
		if !exists {
			b = &bucket{seenKeys: map[string]struct{}{}}
			buckets[morphType] = b
			bucketOrder = append(bucketOrder, morphType)
		}
		if _, dup := b.seenKeys[k]; !dup {
			b.seenKeys[k] = struct{}{}
			b.keys = append(b.keys, idVal)
		}
		parentBucketKey[i] = k
	}

	if len(buckets) == 0 {
		// No parents pointed at anything; each takes the relation's default when one is declared
		// (an empty type column resolves it to the parent's own class), nil otherwise.
		for _, parent := range parents {
			if err := r.setRelationDefaultOrNil(parent, entry.Relation, desc, parentModel); err != nil {
				return nil, err
			}
		}
		if !recurse && entry.Callback != nil {
			return r.probeCallbackEagerLoads(parentModel, entry)
		}
		return nil, nil
	}

	// For each bucket: resolve type, run IN query, build a per-bucket id->row dict.
	type resolvedBucket struct {
		dict   map[string]reflect.Value // parent's dictKey(idVal) -> *RelatedModel
		rows   []reflect.Value
		loader *OrmBuilder
		nested []eagerLoadEntry
	}
	resolved := make(map[string]resolvedBucket, len(buckets))

	for _, morphType := range bucketOrder {
		b := buckets[morphType]
		sample := morphmap.Find(morphType)
		if sample == nil {
			return nil, errors.OrmMorphTypeUnknown.Args(morphType)
		}
		relatedTable, terr := tableNameFor(sample)
		if terr != nil {
			return nil, terr
		}
		relatedSchema, perr := parseSchema(sample)
		if perr != nil {
			return nil, perr
		}
		rel := r.eagerRelatedQuery(sample)
		if err := rel.err(); err != nil {
			return nil, err
		}
		// Make a per-bucket descriptor so the compiled runner's user-callback gets a
		// related-shaped query.
		bucketDesc := &relationDescriptor{
			Kind:         relKindBelongsTo, // BelongsTo-shaped: WHERE related.<owner_key> IN ?
			ParentTable:  desc.ParentTable,
			RelatedTable: relatedTable,
			RelatedModel: sample,
			OnQuery:      desc.OnQuery, // propagate so the default scope applies per bucket
		}
		ownerKey := desc.MorphOwnerKey
		if ownerKey == "" {
			if len(relatedSchema.PrimaryFields) > 0 && relatedSchema.PrimaryFields[0].DBName != "" {
				ownerKey = relatedSchema.PrimaryFields[0].DBName
			} else {
				ownerKey = "id"
			}
		}

		// The bucket's rows are matched on the owner key and are named the way a caller writes a
		// column: unquoted, with the related table qualifying it, because the compiler quotes each
		// segment itself.
		//
		// Per-type MorphTo stages follow Laravel's MorphTo::getResultsByType order:
		// (1) replayMacros (OnlyTrashed / WithTrashed) on the type's query,
		// (2) mergeConstraintsFrom($this->getQuery()) — OnQuery and caller entry.Callback
		//     (including createSelectWithConstraint `:columns` pruning),
		// (3) MorphWithCount[morphType] via WithCount, and
		// (4) MorphConstrain[morphType] after WithCount.
		counts := desc.MorphWithCount[morphType]
		constrain := desc.MorphConstrain[morphType]
		var postSelect func(*OrmBuilder) *OrmBuilder
		if len(counts) > 0 || constrain != nil {
			postSelect = func(child *OrmBuilder) *OrmBuilder {
				if len(counts) > 0 {
					if scoped, ok := child.WithCount(counts...).(*OrmBuilder); ok {
						child = scoped
					}
				}
				if constrain != nil && child.err() == nil {
					ret := constrain(child)
					if scoped, ok := ormBuilderOf(ret); ok && scoped != nil {
						child = scoped
					} else if err := builderErrOf(ret); err != nil {
						child.withError(err)
					}
				}

				return child
			}
		}
		rows, bucketNested, qerr := rel.runChunkedRelatedQueryCompiledWithPost(b.keys, bucketDesc, entry, parentModel, nested, func(chunk []any) *OrmBuilder {
			child := rel.relatedChild(relatedTable, relatedTable+"."+ownerKey, chunk)
			child.model = bucketDesc.RelatedModel
			switch {
			case desc.MorphOnlyTrashed:
				child = child.OnlyTrashed().(*OrmBuilder)
			case desc.MorphWithTrashed && !desc.MorphWithoutTrashed:
				child = child.WithTrashed().(*OrmBuilder)
			}

			return child
		}, postSelect)
		if qerr != nil {
			return nil, qerr
		}

		ownerField, ok := relatedSchema.FieldsByDBName[ownerKey]
		if !ok {
			return nil, errors.OrmRelationUnsupported.Args(entry.Relation, relatedSchema.Name, "no owner key field for "+ownerKey)
		}
		dict := make(map[string]reflect.Value, len(rows))
		for _, row := range rows {
			val, _ := ownerField.ValueOf(r.ctx, row.Elem())
			dict[dictKey(val)] = row
		}
		resolved[morphType] = resolvedBucket{dict: dict, rows: rows, loader: rel, nested: bucketNested}
	}

	// Assign each parent the row it pointed to.
	for i, parent := range parents {
		morphType := parentMorphKey[i]
		idKey := parentBucketKey[i]
		if morphType == "" || idKey == "" {
			if err := r.setRelationDefaultOrNil(parent, entry.Relation, desc, parentModel); err != nil {
				return nil, err
			}
			continue
		}
		bucketResult, ok := resolved[morphType]
		if !ok {
			if err := r.setRelationDefaultOrNil(parent, entry.Relation, desc, parentModel); err != nil {
				return nil, err
			}
			continue
		}
		row, ok := bucketResult.dict[idKey]
		if !ok {
			if err := r.setRelationDefaultOrNil(parent, entry.Relation, desc, parentModel); err != nil {
				return nil, err
			}
			continue
		}
		if err := setRelationField(parent, entry.Relation, []reflect.Value{row}); err != nil {
			return nil, err
		}
	}

	// Per-type eager loads: each resolved type recurses independently with its own MorphWith
	// list merged over the relation's nested loads — matching MorphTo::getResultsByType.
	// Walking per bucket ensures heterogeneous morph target structs resolve nested relations
	// against each bucket's own model schema rather than pooling mixed types under one sample.
	var extraNested []eagerLoadEntry
	for _, morphType := range bucketOrder {
		bucketResult, ok := resolved[morphType]
		if !ok {
			continue
		}
		baseNested := bucketResult.nested
		if !recurse {
			for _, item := range bucketResult.nested {
				extraNested = relations.MergeEagerLoadEntry(extraNested, item)
			}
			baseNested = nil
		}
		entries, err := morphWithEntriesFor(desc, morphType, baseNested)
		if err != nil {
			return nil, err
		}
		if len(entries) > 0 {
			if err := bucketResult.loader.recurseNested(bucketResult.rows, entries); err != nil {
				return nil, err
			}
		}
	}

	if !recurse {
		return extraNested, nil
	}
	return nil, nil
}

// morphWithEntriesFor merges a type's MorphWith list into the relation's own nested eager loads —
// MorphTo::getResultsByType's array_merge of the query's eager loads and the class's list. The
// class's list entries are plain relation names (numeric keys in PHP), so array_merge seats them
// BESIDE the relation-keyed nested loads — a name the nested loads already carry is absorbed by
// with()'s combineConstraints, the nested entry keeping its constraint and select list — rather than
// replacing it. Oracle (illuminate/database v12.55.1, executed, /tmp/morphverify-probes/
// collision_dotted.php — the caller's `with(['commentable.author' => ...])` constraint survives the
// collision, the author read still carrying `"name" = ?`). Each name is parsed with the With grammar
// (dotted paths and column pruning included); an unconfigured type keeps the nested loads untouched.
func morphWithEntriesFor(desc *relationDescriptor, morphType string, nested []eagerLoadEntry) ([]eagerLoadEntry, error) {
	with := desc.MorphWith[morphType]
	if len(with) == 0 {
		return nested, nil
	}

	args := make([]any, 0, len(with))
	for _, name := range with {
		args = append(args, name)
	}
	entries, err := relations.ParseEagerLoad(args)
	if err != nil {
		return nil, err
	}

	merged := append([]eagerLoadEntry(nil), nested...)
	for _, entry := range entries {
		merged = relations.CombineEagerLoadEntry(merged, entry)
	}

	return merged, nil
}

// loadMany2Many eager-loads a regular many-to-many relation. The related rows are read the way the
// relation read reads them — the related table joined to the pivot table and filtered on the
// pivot's parent key, wearing the pivot-read select list (the related columns plus every pivot
// column aliased pivot_<column>) — so a With callback's relation-level limit reaches
// BelongsToMany::limit (vendor v12.55.1, BelongsToMany.php:1503) and compiles the pivot-partitioned
// group limit: the row_number() over (partition by <qualified foreign pivot key>) derived table that
// caps rows per parent. The rows are grouped per parent by the pivot parent key's alias, mirroring
// BelongsToMany::match's `$model->pivot->getAttribute($this->foreignPivotKey)`. Oracle
// (illuminate/database v12.55.1, executed against sqlite from /tmp/eager-m2m-limit/probe.php): B1
// eager BtM limit(2) -> `select * from (select "m2m_roles".*, "m2m_role_user"."user_id" as
// "pivot_user_id", "m2m_role_user"."role_id" as "pivot_role_id", "m2m_role_user"."note" as
// "pivot_note", row_number() over (partition by "m2m_role_user"."user_id") as "laravel_row" from
// "m2m_roles" inner join "m2m_role_user" on "m2m_roles"."id" = "m2m_role_user"."role_id" where
// "m2m_role_user"."user_id" in (1, 2)) as "laravel_table" where "laravel_row" <= 2 order by
// "laravel_row"`, counts [2, 2]; B1n the no-callback read is the same joined statement without the
// rewrite.
func (r *OrmBuilder) loadMany2Many(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry) error {
	return r.loadMany2ManyKind(parents, parentModel, desc, entry, nested, false)
}

// loadMorphToMany eager-loads polymorphic many-to-many. It shares its body with loadMany2Many; the
// only difference is the pivot's morph-type predicate pinning desc.MorphValue, which keeps
// MorphToMany (forward) and MorphedByMany (inverse) on the same path (the descriptor resolves the
// value). Oracle M1 (/tmp/eager-m2m-limit/probe.php): eager MorphToMany limit(2) partitions by
// "m2m_taggables"."taggable_id" and keeps `and "m2m_taggables"."taggable_type" = ?` inside the
// rewrite.
func (r *OrmBuilder) loadMorphToMany(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry) error {
	return r.loadMany2ManyKind(parents, parentModel, desc, entry, nested, true)
}

// loadMany2ManyKind is the shared body of the two many-to-many eager loaders.
func (r *OrmBuilder) loadMany2ManyKind(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry, isMorph bool) error {
	_, err := r.loadMany2ManyKindWithMode(parents, parentModel, desc, entry, nested, isMorph, true)
	return err
}

func (r *OrmBuilder) loadMany2ManyKindWithMode(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry, isMorph bool, recurse bool) ([]eagerLoadEntry, error) {
	parentSchema, err := parseSchema(parentModel)
	if err != nil {
		return nil, err
	}
	parentField, ok := parentSchema.FieldsByDBName[desc.PivotParentRef.PrimaryColumn]
	if !ok {
		return nil, errors.OrmRelationUnsupported.Args(entry.Relation, parentSchema.Name, "no parent field for "+desc.PivotParentRef.PrimaryColumn)
	}

	keys := extractKeys(r, parents, parentField)
	if len(keys) == 0 {
		if err := r.maybeRecurseEmpty(parents, entry.Relation, true, nested, nil); err != nil {
			return nil, err
		}
		if !recurse && entry.Callback != nil {
			return r.probeCallbackEagerLoads(parentModel, entry)
		}
		return nil, nil
	}

	// The related model's Pivot field, when it declares one, supplies the aliased pivot columns the
	// joined read hydrates from — the select rewrite applyPivotReadSelect installs off the pivot-read
	// config. Struct-only: no field by desc.pivotField means no pivot hydration.
	plan, err := preparePivotHydration(r, desc)
	if err != nil {
		return nil, err
	}

	rel := r.eagerRelatedQuery(desc.RelatedModel)
	if err := rel.err(); err != nil {
		return nil, err
	}

	rows, rowParents, mergedNested, err := rel.runChunkedMany2ManyQueryCompiled(keys, desc, entry, parentModel, nested, plan, isMorph)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		if err := r.maybeRecurseEmpty(parents, entry.Relation, true, mergedNested, nil); err != nil {
			return nil, err
		}
		if !recurse {
			return mergedNested, nil
		}
		return nil, nil
	}

	// Each joined row is one pivot row, carrying its parent key under the pivot parent key's alias;
	// grouping them per parent is Eloquent's match() by $model->pivot.
	dict := make(map[string][]reflect.Value, len(parents))
	for index, row := range rows {
		dict[rowParents[index]] = append(dict[rowParents[index]], row)
	}

	if err := r.assignToParents(parents, parentField, entry.Relation, dict, true, nil); err != nil {
		return nil, err
	}

	if !recurse {
		return mergedNested, nil
	}
	return nil, rel.recurseNested(rows, mergedNested)
}

// many2ManyJoinFragment renders the pivot join the many-to-many relation read and eager read share:
// the pivot's related foreign key against the related table's related key — the port's join
// rendering (the pivot-side operand first and the ON keyword upper-cased), the convention every
// relation read in the repository shares (see database/gorm/relations/belongs_to_many_test.go).
func (r *OrmBuilder) many2ManyJoinFragment(desc *relationDescriptor) string {
	return r.tableRef(desc.PivotTable) + " ON " +
		r.ident(desc.PivotTable, desc.PivotRelatedRef.ForeignColumn) + " = " +
		r.ident(desc.RelatedTable, desc.PivotRelatedRef.PrimaryColumn)
}

// many2ManyEagerChild builds one chunk's child for the joined many-to-many eager read: the related
// table joined to the pivot and filtered on the pivot's parent key against the chunk, wearing the
// pivot-read select list and — for MorphToMany — the pivot's morph-type predicate. It mirrors the
// relation read newMany2ManyQuery builds, with the parent key's `in (chunk)` where the relation
// read's single-parent equality takes, and the eager constraint landing before the join the way
// addEagerConstraints writes it.
func (r *OrmBuilder) many2ManyEagerChild(desc *relationDescriptor, chunk []any, plan *pivotHydrationPlan, isMorph bool) *OrmBuilder {
	child := r.relatedChild(desc.RelatedTable, desc.PivotTable+"."+desc.PivotParentRef.ForeignColumn, chunk)
	child.query.JoinRaw(r.many2ManyJoinFragment(desc), nil, "inner")
	child.ensureRelationState().pivot = &pivotReadConfig{
		relatedTable:    desc.RelatedTable,
		relatedKey:      desc.PivotRelatedRef.PrimaryColumn,
		pivotTable:      desc.PivotTable,
		foreignPivotKey: desc.PivotParentRef.ForeignColumn,
		relatedPivotKey: desc.PivotRelatedRef.ForeignColumn,
		morphTypeColumn: desc.MorphTypeColumn,
		pivotField:      desc.PivotField,
		plan:            plan,
	}
	if isMorph {
		child = child.Where(desc.PivotTable+"."+desc.MorphTypeColumn, desc.MorphValue).(*OrmBuilder)
	}

	return child
}

// runChunkedMany2ManyQueryCompiled runs the joined many-to-many eager read once per chunk of parent
// keys, returning the hydrated related rows together with each row's parent key — the value of the
// pivot parent key's alias (pivot_<column>), so the loader groups the rows per parent.
func (r *OrmBuilder) runChunkedMany2ManyQueryCompiled(keys []any, desc *relationDescriptor, entry eagerLoadEntry, protoParent any, nested []eagerLoadEntry, plan *pivotHydrationPlan, isMorph bool) ([]reflect.Value, []string, []eagerLoadEntry, error) {
	chunks := chunkKeys(keys, r.chunkSize())
	var rows []reflect.Value
	var parents []string
	mergedNested := nested
	for i, chunk := range chunks {
		chunkRows, chunkParents, chunkNested, err := r.runMany2ManyQueryCompiled(r.many2ManyEagerChild(desc, chunk, plan, isMorph), desc, entry, protoParent, nested)
		if err != nil {
			return nil, nil, nil, err
		}
		if i == 0 {
			mergedNested = chunkNested
		}
		rows = append(rows, chunkRows...)
		parents = append(parents, chunkParents...)
	}

	return rows, parents, mergedNested, nil
}

// runMany2ManyQueryCompiled compiles and runs one joined many-to-many eager read. The relation's
// pivot scope (OnPivotQuery) then its declaration scope (OnQuery) layer on top of the child the way
// newMany2ManyQuery installs them; the caller's callback constrains the wrapped relation object
// (eagerCallbackTarget), so its Limit reaches BelongsToMany::limit and compiles the pivot-partitioned
// group limit. Each row is scanned into its related model — the pivot_-aliased columns hydrate the
// model's declared Pivot field — and collected with the parent key the pivot parent key's alias
// carries.
func (r *OrmBuilder) runMany2ManyQueryCompiled(child *OrmBuilder, desc *relationDescriptor, entry eagerLoadEntry, protoParent any, nested []eagerLoadEntry) ([]reflect.Value, []string, []eagerLoadEntry, error) {
	if r.withoutEvents {
		child.withoutEvents = true
	}
	if desc.RelatedModel != nil {
		prevErr := child.err()
		child = child.Model(desc.RelatedModel).(*OrmBuilder).bindConnection()
		if prevErr == nil && child.err() != nil {
			return nil, nil, nil, child.err()
		}
	}

	if scoped, ok := applyOnPivotQueryToQuery(child.queryGrammar, child, desc).(*OrmBuilder); ok {
		child = scoped
	}

	var onQueryLoads []eagerLoadEntry
	if desc.OnQuery != nil {
		ret := desc.OnQuery(child)
		if scoped, ok := ormBuilderOf(ret); ok && scoped != nil {
			child = scoped
		} else if err := builderErrOf(ret); err != nil {
			child.withError(err)
		}
		onQueryLoads = child.GetEagerLoads()
		child.eagerLoad = nil
	}

	var callbackLoads []eagerLoadEntry
	if entry.Callback != nil {
		ret := entry.Callback(child.eagerCallbackTarget(child, desc, protoParent, entry.Relation))
		if scoped, ok := ormBuilderOf(ret); ok && scoped != nil {
			child = scoped
		} else if err := builderErrOf(ret); err != nil {
			child.withError(err)
		}
		callbackLoads = child.GetEagerLoads()
		child.eagerLoad = nil
	}
	mergedNested := mergeChildEagerLoads(onQueryLoads, nested, callbackLoads)

	statement, bindings, err := child.compileSelect()
	if err != nil {
		return nil, nil, nil, err
	}

	rows, err := child.queryRows(statement, bindings)
	if err != nil {
		return nil, nil, nil, err
	}
	defer errors.Ignore(rows.Close)

	relatedType := indirectStructType(reflect.TypeOf(desc.RelatedModel))
	if relatedType == nil {
		return nil, nil, nil, errors.OrmRelationUnsupported.Args(desc.Name, desc.ParentTable, "no related model")
	}

	columns, err := rows.Columns()
	if err != nil {
		return nil, nil, nil, err
	}

	parentAlias := "pivot_" + desc.PivotParentRef.ForeignColumn
	var out []reflect.Value
	var parents []string
	for rows.Next() {
		row, err := scanRowMap(rows, columns)
		if err != nil {
			return nil, nil, nil, err
		}

		element := reflect.New(relatedType)
		if err := child.scanRow(row, element.Interface()); err != nil {
			return nil, nil, nil, err
		}
		if err := child.hydratePivotRow(row, element); err != nil {
			return nil, nil, nil, err
		}

		out = append(out, element)
		parents = append(parents, dictKey(row[parentAlias]))
	}

	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	errors.Ignore(rows.Close)

	for _, elem := range out {
		if _, err := child.event(contractsorm.EventRetrieved, desc.RelatedModel, elem.Interface()); err != nil {
			return nil, nil, nil, err
		}
	}

	return out, parents, mergedNested, nil
}

func (r *OrmBuilder) loadThrough(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry, isMany bool) error {
	_, err := r.loadThroughWithMode(parents, parentModel, desc, entry, nested, isMany, true)
	return err
}

func (r *OrmBuilder) loadThroughWithMode(parents []reflect.Value, parentModel any, desc *relationDescriptor, entry eagerLoadEntry, nested []eagerLoadEntry, isMany bool, recurse bool) ([]eagerLoadEntry, error) {
	parentSchema, err := parseSchema(parentModel)
	if err != nil {
		return nil, err
	}
	parentField, ok := parentSchema.FieldsByDBName[desc.LocalKey]
	if !ok {
		return nil, errors.OrmRelationUnsupported.Args(entry.Relation, parentSchema.Name, "no parent field for "+desc.LocalKey)
	}

	// HasOneThrough is the to-one member of the through family: a WithDefault declaration fills
	// the parents the read leaves unmatched, including those with an empty local key, exactly as
	// HasOne does.
	var defaultFor func(parent reflect.Value) ([]reflect.Value, error)
	if !isMany {
		defaultFor = r.relationDefaultFor(desc, parentModel)
	}

	keys := extractKeys(r, parents, parentField)
	if len(keys) == 0 {
		if err := r.maybeRecurseEmpty(parents, entry.Relation, isMany, nested, defaultFor); err != nil {
			return nil, err
		}
		if !recurse && entry.Callback != nil {
			return r.probeCallbackEagerLoads(parentModel, entry)
		}
		return nil, nil
	}

	rel := r.eagerRelatedQuery(desc.RelatedModel)
	if err := rel.err(); err != nil {
		return nil, err
	}

	// The related rows are read the way HasOneOrManyThrough::addEagerConstraints reads them: the
	// related query joined to the through table and filtered on the through table's first key —
	// whereInEager writes `through.<first key> in (...)` onto getRelationQuery, which for a through
	// relation is the joined query — wearing the through read's select list (related.* plus the
	// through key aliased laravel_through_key, the list shouldSelect installs on the relation read
	// path). Grouping directly by `laravel_through_key` matches HasOneOrManyThrough::buildDictionary,
	// so explicit Select / `:columns` need not carry `desc.SecondKey` and soft-deleted or
	// callback-filtered through rows cannot leak across parents.
	buildRelatedChild := func(chunk []any) *OrmBuilder {
		col := desc.ThroughTable + "." + desc.FirstKey
		var child *OrmBuilder
		if !isMany {
			child = rel.eagerOneChild(desc.RelatedTable, col, chunk, "", "")
		} else {
			child = rel.relatedChild(desc.RelatedTable, col, chunk)
		}
		child.query.JoinRaw(rel.throughJoinFragment(desc), nil, "inner")
		child.ensureRelationState().through = &throughReadConfig{
			relatedTable:     desc.RelatedTable,
			throughTable:     desc.ThroughTable,
			firstKey:         desc.FirstKey,
			softDeleteColumn: throughSoftDeleteColumn(desc),
		}

		return child
	}

	rows, rowParents, mergedNested, err := rel.runChunkedThroughQueryCompiled(keys, desc, entry, parentModel, nested, buildRelatedChild)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		if err := r.maybeRecurseEmpty(parents, entry.Relation, isMany, mergedNested, defaultFor); err != nil {
			return nil, err
		}
		if !recurse {
			return mergedNested, nil
		}
		return nil, nil
	}

	dict := make(map[string][]reflect.Value, len(parents))
	for index, row := range rows {
		dict[rowParents[index]] = append(dict[rowParents[index]], row)
	}

	if err := r.assignToParents(parents, parentField, entry.Relation, dict, isMany, defaultFor); err != nil {
		return nil, err
	}
	if !recurse {
		return mergedNested, nil
	}
	return nil, rel.recurseNested(rows, mergedNested)
}

// ---------------------------------------------------------------------------
// Shared helpers
// ---------------------------------------------------------------------------

// eagerCallbackTarget is the query a With / Load constraint callback constrains. Laravel hands the
// callback the relation object itself, resolved against a fresh — non-existing — parent instance
// (`Relation::noConstraints(fn () => $this->getModel()->newInstance()->$name())`,
// Eloquent/Builder.php:965), then runs `$constraints($relation)` on it (Builder.php:943). A
// relation-level limit / take branches on `$this->parent->exists` (HasOneOrMany::limit,
// HasOneOrMany.php:555; HasOneOrManyThrough::limit, :772) and routes a non-existing parent through
// the query builder's groupLimit — the row_number() over (partition by <key>) derived table that
// caps rows per parent. Oracle (illuminate/database v12.55.1, executed against sqlite from
// /tmp/eager-callback-limit/eager_callback_limit.php): E1 loads two posts per user through
// `select * from (select *, row_number() over (partition by "gl_posts"."user_id") as "laravel_row"
// from "gl_posts" where "gl_posts"."user_id" in (1, 2)) as "laravel_table" where "laravel_row" <= 2
// order by "laravel_row"`; E2 compiles the same per-country rewrite for the through relation.
//
// BelongsToMany::limit (BelongsToMany.php:1503) carries the same branch (the plain limit for an
// existing parent, the per-parent group limit otherwise, partitioned by the qualified foreign pivot
// key) and MorphToMany inherits it. Oracle (/tmp/eager-m2m-limit/probe.php): B1 eager BtM limit(2)
// compiles the pivot-partitioned rewrite over the joined relation read; B1n the no-callback read is
// the same join without the rewrite.
//
// The Go callback keeps its Query signature, so the relation object — which embeds the builder — is
// what it receives, and the caller unwraps the return value back to the child. Only the kinds whose
// relation objects carry the branch are wrapped: the has-one/many and through kinds plus the
// many-to-many kinds (their relation objects implement Limit/Take). A BelongsTo / MorphTo callback
// observes the same query either way and keeps receiving the builder.
func (r *OrmBuilder) eagerCallbackTarget(child *OrmBuilder, desc *relationDescriptor, protoParent any, relation string) contractsorm.EngineQuery {
	if protoParent == nil {
		return child
	}

	switch desc.Kind {
	case relKindHasOne, relKindHasMany, relKindMorphOne, relKindMorphMany, relKindHasOneThrough, relKindHasManyThrough,
		relKindMany2Many, relKindMorphToMany:
		return relations.Wrap(child, protoParent, relation, relationInfoFromDescriptor(desc, child, protoParent), relationHooks(child, desc))
	}

	return child
}

func throughKeyFromRow(row map[string]any) any {
	if v, ok := row["laravel_through_key"]; ok {
		return v
	}
	for k, v := range row {
		if strings.EqualFold(k, "laravel_through_key") {
			return v
		}
	}
	return nil
}

func (r *OrmBuilder) prepareRelatedQueryCompiled(child *OrmBuilder, desc *relationDescriptor, entry eagerLoadEntry, protoParent any, nested []eagerLoadEntry, postSelect func(*OrmBuilder) *OrmBuilder) (*OrmBuilder, string, []any, []eagerLoadEntry, error) {
	if r.withoutEvents {
		child.withoutEvents = true
	}
	eg := child.takeEagerConstraint()

	if desc.RelatedModel != nil {
		prevErr := child.err()
		child = child.Model(desc.RelatedModel).(*OrmBuilder).bindConnection()
		if prevErr == nil && child.err() != nil {
			return nil, "", nil, nil, child.err()
		}
	}

	var onQueryLoads []eagerLoadEntry
	if desc.OnQuery != nil {
		ret := desc.OnQuery(child)
		if scoped, ok := ormBuilderOf(ret); ok && scoped != nil {
			child = scoped
		} else if err := builderErrOf(ret); err != nil {
			child.withError(err)
		}
		onQueryLoads = child.GetEagerLoads()
		child.eagerLoad = nil
	}

	joined := false
	if cfg := child.oneOfMany(); cfg != nil {
		if eg != nil {
			child.ensureRelationState().eager = eg
			eg = nil
		}
		join, args, err := child.oneOfManyJoin(child, desc, cfg, nil, false)
		if err != nil {
			return nil, "", nil, nil, err
		}
		if join != "" {
			child.query.JoinRaw(join, args, "inner")
			joined = true
		}
	}
	if joined && len(child.query.Selects()) == 0 {
		child.query.SelectRaw(child.ident(desc.RelatedTable, "*"), nil)
	}

	// Mirror Eloquent's Builder::eagerLoadRelation():
	//   $relation = $this->getRelation($name);
	//   $relation->addEagerConstraints($models);
	//   $constraints($relation);
	// When the relation definition is not one-of-many, addEagerConstraints writes the IN filter
	// onto the outer query before the With() callback runs.
	if eg != nil {
		child.prependEagerConstraintValue(eg)
	}

	if entry.Callback != nil {
		ret := entry.Callback(child.eagerCallbackTarget(child, desc, protoParent, entry.Relation))
		if scoped, ok := ormBuilderOf(ret); ok && scoped != nil {
			child = scoped
		} else if err := builderErrOf(ret); err != nil {
			child.withError(err)
		}
	}
	if !joined {
		if cfg := child.oneOfMany(); cfg != nil {
			join, args, err := child.oneOfManyJoin(child, desc, cfg, nil, false)
			if err != nil {
				return nil, "", nil, nil, err
			}
			if join != "" {
				child.query.JoinRaw(join, args, "inner")
				joined = true
			}
		}
		if joined && len(child.query.Selects()) == 0 {
			child.query.SelectRaw(child.ident(desc.RelatedTable, "*"), nil)
		}
	}

	if postSelect != nil {
		if scoped := postSelect(child); scoped != nil {
			child = scoped
		}
	}
	callbackLoads := child.GetEagerLoads()
	child.eagerLoad = nil
	mergedNested := mergeChildEagerLoads(onQueryLoads, nested, callbackLoads)

	statement, bindings, err := child.compileSelect()
	if err != nil {
		return nil, "", nil, nil, err
	}

	return child, statement, bindings, mergedNested, nil
}

// runRelatedQueryCompiled runs one related query that this package compiles itself.
func (r *OrmBuilder) runRelatedQueryCompiled(child *OrmBuilder, desc *relationDescriptor, entry eagerLoadEntry, protoParent any, nested []eagerLoadEntry, postSelect func(*OrmBuilder) *OrmBuilder) ([]reflect.Value, []eagerLoadEntry, error) {
	child, statement, bindings, mergedNested, err := r.prepareRelatedQueryCompiled(child, desc, entry, protoParent, nested, postSelect)
	if err != nil {
		return nil, nil, err
	}

	rows, err := child.queryRows(statement, bindings)
	if err != nil {
		return nil, nil, err
	}
	defer errors.Ignore(rows.Close)

	relatedType := indirectStructType(reflect.TypeOf(desc.RelatedModel))
	if relatedType == nil {
		return nil, nil, errors.OrmRelationUnsupported.Args(desc.Name, desc.ParentTable, "no related model")
	}

	slicePtr := reflect.New(reflect.SliceOf(reflect.PointerTo(relatedType)))
	if _, err := child.scanRows(rows, slicePtr.Interface()); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, nil, err
	}
	errors.Ignore(rows.Close)

	slice := slicePtr.Elem()
	out := make([]reflect.Value, 0, slice.Len())
	for i := 0; i < slice.Len(); i++ {
		elem := slice.Index(i)
		if _, err := child.event(contractsorm.EventRetrieved, desc.RelatedModel, elem.Interface()); err != nil {
			return nil, nil, err
		}
		out = append(out, elem)
	}

	return out, mergedNested, nil
}

func (r *OrmBuilder) runThroughQueryCompiled(child *OrmBuilder, desc *relationDescriptor, entry eagerLoadEntry, protoParent any, nested []eagerLoadEntry) ([]reflect.Value, []string, []eagerLoadEntry, error) {
	child, statement, bindings, mergedNested, err := r.prepareRelatedQueryCompiled(child, desc, entry, protoParent, nested, nil)
	if err != nil {
		return nil, nil, nil, err
	}

	rows, err := child.queryRows(statement, bindings)
	if err != nil {
		return nil, nil, nil, err
	}
	defer errors.Ignore(rows.Close)

	relatedType := indirectStructType(reflect.TypeOf(desc.RelatedModel))
	if relatedType == nil {
		return nil, nil, nil, errors.OrmRelationUnsupported.Args(desc.Name, desc.ParentTable, "no related model")
	}

	columns, err := rows.Columns()
	if err != nil {
		return nil, nil, nil, err
	}

	var out []reflect.Value
	var parents []string
	for rows.Next() {
		row, err := scanRowMap(rows, columns)
		if err != nil {
			return nil, nil, nil, err
		}

		element := reflect.New(relatedType)
		if err := child.scanRow(row, element.Interface()); err != nil {
			return nil, nil, nil, err
		}

		out = append(out, element)
		parents = append(parents, dictKey(throughKeyFromRow(row)))
	}
	if err := rows.Err(); err != nil {
		return nil, nil, nil, err
	}
	errors.Ignore(rows.Close)

	for _, elem := range out {
		if _, err := child.event(contractsorm.EventRetrieved, desc.RelatedModel, elem.Interface()); err != nil {
			return nil, nil, nil, err
		}
	}

	return out, parents, mergedNested, nil
}

func (r *OrmBuilder) runChunkedThroughQueryCompiled(keys []any, desc *relationDescriptor, entry eagerLoadEntry, protoParent any, nested []eagerLoadEntry, buildChild func(chunk []any) *OrmBuilder) ([]reflect.Value, []string, []eagerLoadEntry, error) {
	chunks := chunkKeys(keys, r.chunkSize())
	var allRows []reflect.Value
	var allParents []string
	mergedNested := nested
	for i, chunk := range chunks {
		rows, parents, chunkNested, err := r.runThroughQueryCompiled(buildChild(chunk), desc, entry, protoParent, nested)
		if err != nil {
			return nil, nil, nil, err
		}
		if i == 0 {
			mergedNested = chunkNested
		}
		allRows = append(allRows, rows...)
		allParents = append(allParents, parents...)
	}

	return allRows, allParents, mergedNested, nil
}

// runChunkedRelatedQueryCompiled runs runRelatedQueryCompiled once per chunk of keys and concatenates
// rows, so a callback's constraints are applied per chunk.
func (r *OrmBuilder) runChunkedRelatedQueryCompiled(keys []any, desc *relationDescriptor, entry eagerLoadEntry, protoParent any, nested []eagerLoadEntry, buildChild func(chunk []any) *OrmBuilder) ([]reflect.Value, []eagerLoadEntry, error) {
	return r.runChunkedRelatedQueryCompiledWithPost(keys, desc, entry, protoParent, nested, buildChild, nil)
}

func (r *OrmBuilder) runChunkedRelatedQueryCompiledWithPost(keys []any, desc *relationDescriptor, entry eagerLoadEntry, protoParent any, nested []eagerLoadEntry, buildChild func(chunk []any) *OrmBuilder, postSelect func(*OrmBuilder) *OrmBuilder) ([]reflect.Value, []eagerLoadEntry, error) {
	chunks := chunkKeys(keys, r.chunkSize())
	var all []reflect.Value
	mergedNested := nested
	for i, chunk := range chunks {
		rows, chunkNested, err := r.runRelatedQueryCompiled(buildChild(chunk), desc, entry, protoParent, nested, postSelect)
		if err != nil {
			return nil, nil, err
		}
		if i == 0 {
			mergedNested = chunkNested
		}
		all = append(all, rows...)
	}

	return all, mergedNested, nil
}

// oneOfManyJoin renders the join every read of a one-of-many relation carries: one nested grouped
// subquery per declared (column, aggregate) pair — each aggregating its own column, carrying every
// earlier column as a tie-break through min(...), and joining the level below — the outermost one
// joined on every aggregate column. The single-column shape is Laravel's (oracle, sqlite):
//
//	inner join (select MAX("logins"."id") as "id_aggregate", "logins"."user_id" from "logins" where
//	"logins"."user_id" = ? and "logins"."user_id" is not null group by "logins"."user_id") as
//	"latest_login" on "latest_login"."id_aggregate" = "logins"."id" and "latest_login"."user_id" =
//	"logins"."user_id"
//
// and the two-column price() carries the nested joins the oracle compiles:
//
//	select "prices".* from "prices" inner join (select max("prices"."id") as "id_aggregate",
//	min("prices"."published_at") as "published_at_aggregate", "prices"."user_id" from "prices"
//	inner join (select max("prices"."published_at") as "published_at_aggregate", "prices"."user_id"
//	from "prices" where ... group by "prices"."user_id") as "price" on
//	"price"."published_at_aggregate" = "prices"."published_at" and "price"."user_id" =
//	"prices"."user_id" where ... group by "prices"."user_id") as "price" on "price"."id_aggregate" =
//	"prices"."id" and "price"."published_at_aggregate" = "prices"."published_at" and
//	"price"."user_id" = "prices"."user_id"
//
// The related model's key is appended as a MAX pair when the declaration omits it, so ties always
// resolve to one row. The alias is the relation name in snake case (falling back to "of_many" when
// empty, with "_of_many" appended repeatedly while it collides case-insensitively on the unqualified
// table name with the related table, the through table, or any extra forbidden qualifiers in scope
// such as the enclosing parent qualifier in correlated existence/aggregate subqueries), and each
// aggregate column is "<column>_aggregate". The constraint closures OfMany was given (Laravel's
// ofMany closure) run against every subquery; nothing written on builder itself moves, before or
// after OfMany, because Laravel leaves those conditions on the relation query. Only the eager
// loader's parent-key in-list moves off builder and into the innermost subquery — with the
// morph-type filter a morph relation follows it with. Laravel's addEagerConstraints writes that in-list through getRelationQuery,
// which for a one-of-many relation is the innermost aggregate subquery, so the eager read carries
// no constraint on the outer query. readPath asks for the relation constraints to be re-stated
// inside the innermost subquery too (foreign key = parent, foreign key is not null; a through
// relation's through key = parent instead), which Laravel's ofMany re-applies through
// addConstraints.
//
// It returns the UNKEYED join fragment — "(sub) as alias on ..." with no join keyword — because the
// join list is rendered with a keyword prefix appended (JoinRaw(..., "inner")); carrying an
// "inner join " prefix here would render the keyword twice.
func (r *OrmBuilder) oneOfManyJoin(builder *OrmBuilder, desc *relationDescriptor, cfg *oneOfManyConfig, parentValue any, readPath bool, forbiddenAliases ...string) (string, []any, error) {
	if cfg == nil {
		return "", nil, nil
	}

	outerTable := desc.RelatedTable
	extraForbidden := append([]string(nil), forbiddenAliases...)
	if builder != nil {
		outerTable = builder.tableQualifier(desc.RelatedTable)
		if builder.query != nil {
			extraForbidden = append(extraForbidden, joinForbiddenNames(builder.query.State().Joins, r.dbConfig.Prefix)...)
		}
	}

	var (
		groupCols        []string // the columns every subquery selects and groups by besides its aggregates
		buildJoinTailFor func(alias, relatedQual string) []string
		innerJoinTail    []string // ON conditions inside multi-column subqueries (unaliased RelatedTable)
		outerJoinTail    []string // ON conditions on the outer query (outerTable, e.g. laravel_reserved_N)
		alias            string
		inListCol        string // the outer column the eager in-list was written on
		throughJoin      string // the inner join a through subquery carries on every level
	)

	switch desc.Kind {
	case relKindHasOne, relKindMorphOne:
		if len(desc.References) == 0 {
			return "", nil, nil
		}
		ref := desc.References[0]
		foreign := r.ident(desc.RelatedTable, ref.ForeignColumn)
		groupCols = []string{foreign}
		inListCol = desc.RelatedTable + "." + ref.ForeignColumn
		if desc.Kind == relKindMorphOne {
			// MorphOne::addOneOfManyJoinSubQueryConstraints constrains the type first, then the
			// foreign key — the reverse of the select and group-by order.
			morph := r.ident(desc.RelatedTable, desc.MorphTypeColumn)
			groupCols = append(groupCols, morph)
			buildJoinTailFor = func(al, relQual string) []string {
				return []string{
					r.ident(al, desc.MorphTypeColumn) + " = " + r.ident(relQual, desc.MorphTypeColumn),
					r.ident(al, ref.ForeignColumn) + " = " + r.ident(relQual, ref.ForeignColumn),
				}
			}
		} else {
			buildJoinTailFor = func(al, relQual string) []string {
				return []string{r.ident(al, ref.ForeignColumn) + " = " + r.ident(relQual, ref.ForeignColumn)}
			}
		}
	case relKindHasOneThrough:
		key := r.ident(desc.ThroughTable, desc.FirstKey)
		groupCols = []string{key}
		buildJoinTailFor = func(al, _ string) []string {
			return []string{r.ident(al, desc.FirstKey) + " = " + key}
		}
		inListCol = desc.ThroughTable + "." + desc.FirstKey
		throughJoin = r.throughJoinFragment(desc)
	default:
		// Ignored on unsupported kinds rather than erroring, so a generic with-callback that calls
		// LatestOfMany does not break unrelated relations downstream.
		return "", nil, nil
	}

	columns := oneOfManyEffectiveColumns(desc, cfg)

	eager := builder.takeEagerConstraint()

	// Build the levels innermost first; every level is aliased with the relation name, the way
	// Laravel's ofMany chains them.
	var (
		levelSQL  string
		levelArgs []any
		levelCols []string
	)

	subCtx := r.subqueryContext(desc.RelatedModel)
	for i, col := range columns {
		sub := subCtx.subqueryBuilder(desc.RelatedTable)

		selectCols := []string{col.aggregate + "(" + r.ident(desc.RelatedTable, col.column) + ") as " + r.ident(col.column+"_aggregate")}
		for _, prev := range levelCols {
			selectCols = append(selectCols, "min("+r.ident(desc.RelatedTable, prev)+") as "+r.ident(prev+"_aggregate"))
		}
		selectCols = append(selectCols, groupCols...)
		seedSelect := strings.Join(selectCols, ", ")

		// ofMany runs its closure against each subquery it builds, after addOneOfManySubQueryConstraints
		// has already seeded the aggregate and group columns, so every level carries the closure's
		// conditions and any SelectRaw / SelectSub / WithCount / WithExists appends onto seedSelect
		// without injecting a second <table>.* (oracle, illuminate/database v12.55.1, real sqlite).
		constrained, err := r.oneOfManyConstraintQuery(desc, cfg, seedSelect)
		if err != nil {
			return "", nil, err
		}
		var (
			closureWheres       []core.Where
			closureWhereBinds   []any
			closureJoins        []core.Join
			closureJoinBindings []any
		)
		if constrained != nil {
			state := constrained.query.State()
			closureWheres, closureWhereBinds = state.Wheres, state.Bindings["where"]
			closureJoins, closureJoinBindings = state.Joins, state.Bindings["join"]
		}

		if i == 0 {
			if len(closureJoins) > 0 {
				extraForbidden = append(extraForbidden, joinForbiddenNames(closureJoins, r.dbConfig.Prefix)...)
			}
			alias = oneOfManyAlias(desc, extraForbidden...)
			innerJoinTail = buildJoinTailFor(alias, desc.RelatedTable)
			outerJoinTail = buildJoinTailFor(alias, outerTable)

			// The closure constraints run before the relation constraints, the order ofMany writes
			// them in: the closure executes inside the loop and addConstraints runs at its end —
			// where a through relation's through join is performed too.
			for _, join := range closureJoins {
				sub.State().Joins = append(sub.State().Joins, join)
			}
			if len(closureJoinBindings) > 0 {
				_ = sub.AddBinding(closureJoinBindings, "join")
			}
			if throughJoin != "" {
				sub.JoinRaw(throughJoin, nil, "inner")
			}
		} else {
			// A later level performs the through join while it is built, then the closure
			// constraints, and joins the level below last (Laravel's beforeQuery callback).
			if throughJoin != "" {
				sub.JoinRaw(throughJoin, nil, "inner")
			}
			for _, join := range closureJoins {
				sub.State().Joins = append(sub.State().Joins, join)
			}
			if len(closureJoinBindings) > 0 {
				_ = sub.AddBinding(closureJoinBindings, "join")
			}

			on := make([]string, 0, len(levelCols)+len(innerJoinTail))
			for _, prev := range levelCols {
				on = append(on, r.ident(alias, prev+"_aggregate")+" = "+r.ident(desc.RelatedTable, prev))
			}
			on = append(on, innerJoinTail...)
			sub.JoinRaw("("+levelSQL+") as "+r.tableRef(alias)+" on "+strings.Join(on, " and "), levelArgs, "inner")
		}

		// Install the subquery's select columns and select bindings before applySubqueryMountedScopes
		// runs so any mounted scope calling SelectRaw / WithCount / WithExists appends after the
		// closure's select expressions and bindings in exact Laravel order.
		if constrained != nil {
			from, to := constrained.query.State(), sub.State()
			to.Columns = append(to.Columns, from.Columns...)
			if len(from.Bindings["select"]) > 0 {
				_ = sub.AddBinding(from.Bindings["select"], "select")
			}
		} else {
			sub.SelectRaw(seedSelect, nil)
		}

		if len(closureWheres) > 0 {
			sub.State().Wheres = append(sub.State().Wheres, closureWheres...)
			_ = sub.AddBinding(closureWhereBinds, "where")
		}

		// Install the relation's group columns and the closure's group-by, having, order, limit,
		// offset, and distinct clauses before mounted scopes run, matching Laravel's order:
		// relation group columns -> closure clauses -> mounted scopes.
		sub.GroupByRaw(strings.Join(groupCols, ", "), nil)
		copyOneOfManyClosureClauses(sub, constrained)

		if i == 0 {
			if eager != nil {
				if allIntegerKeys(eager.keys) {
					sub.WhereIntegerInRaw(inListCol, eager.keys, core.BooleanAnd, false)
				} else {
					sub.WhereIn(inListCol, eager.keys, core.BooleanAnd, false)
				}
				if eager.morphColumn != "" {
					sub.WhereRaw(r.ident(desc.RelatedTable, desc.MorphTypeColumn)+" = ?", []any{desc.MorphValue}, core.BooleanAnd)
				}
			}

			if readPath {
				// HasOneOrMany::addConstraints / HasOneOrManyThrough::addConstraints, re-applied to
				// the innermost subquery at the end of ofMany: the morph type filter first for
				// MorphOne, then the key and — except for a through relation — its not-null half.
				if desc.Kind == relKindMorphOne {
					sub.WhereRaw(r.ident(desc.RelatedTable, desc.MorphTypeColumn)+" = ?", []any{desc.MorphValue}, core.BooleanAnd)
				}
				if desc.Kind == relKindHasOneThrough {
					sub.WhereRaw(r.ident(desc.ThroughTable, desc.FirstKey)+" = ?", []any{parentValue}, core.BooleanAnd)
				} else {
					foreign := r.ident(desc.RelatedTable, desc.References[0].ForeignColumn)
					sub.WhereRaw(foreign+" = ?", []any{parentValue}, core.BooleanAnd)
					sub.WhereRaw(foreign+" is not null", nil, core.BooleanAnd)
				}
			}
		}

		// The related model's built-in soft-delete predicate and the builder-local scopes snapshotted
		// before OfMany (merged with any scopes or removals from the OfMany closure) reach every
		// aggregate level: SoftDeletingScope first, then each mounted scope in mount order. The
		// scopes and removals the relation query carried when OfMany was called — its OnQuery's
		// ApplyScope()/WithTrashed()/OnlyTrashed()/RemoveScope() written before OfMany — govern the
		// aggregate, mirroring Laravel's newOneOfManySubQuery starting from withoutGlobalScopes(
		// $this->removedScopes()) at ofMany time. Mounts or removals written after OfMany govern the
		// outer query only (oracle, /Users/dog/.claude/jobs/013c27a0/tmp/r15b-probes/oracle.php
		// O1-O5, L1-L3), and so does the caller's existence/count closure.
		// OnlyTrashed removes SoftDeletingScope and writes its whereNotNull onto the relation query
		// alone; the aggregate subquery inherits only the removal, so applySubquerySoftDelete writes
		// nothing for an onlyTrashed removal (oracle,
		// /Users/dog/.claude/jobs/013c27a0/tmp/r14-probes/probe_ofmany.out E3).
		//
		// A mount or removal the constraint closure made on its subquery — WithTrashed(),
		// OnlyTrashed(), ApplyScope(), RemoveScope() — merges on top of the snapshot for every
		// aggregate level (oracle, /Users/dog/.claude/jobs/013c27a0/tmp/ofm/closure_probe.php s4, s5:
		// ofMany(['id' => 'max'], fn ($q) => $q->withTrashed()) drops the aggregate's "is null"
		// while the outer query keeps it).
		mountedScopes, removals := mergeMountedScopes(cfg.scopes, cfg.removals, constrained)
		constrainedRemovals := scopeRemovalsOf(constrained)
		// Each predicate is a scope Laravel applies through callScope, which wraps the wheres before
		// it in one group when they carry an "or" - a closure's orWhere, here (oracle,
		// /Users/dog/.claude/jobs/013c27a0/tmp/ofm/closure_probe.php s2: `where ("title" = ? or "title" = ? and "p"."u_id" = ? and
		// "p"."u_id" is not null) and "p"."deleted_at" is null`).
		if !mountsScopeName(mountedScopes, contractsorm.SoftDeletingScope) {
			r.applySubquerySoftDelete(sub, desc.RelatedTable, desc.RelatedModel, removals)
		}
		scopeRemovals := removals
		if !constrainedRemovals.removes(contractsorm.SoftDeletableHasManyThrough) {
			scopeRemovals.names = dropScopeName(scopeRemovals.names, contractsorm.SoftDeletableHasManyThrough)
		}
		sub, updatedRemovals, err := r.applySubqueryMountedScopes(sub, desc.RelatedTable, desc.RelatedModel, "", mountedScopes, scopeRemovals)
		if err != nil {
			return "", nil, err
		}

		var throughRemovals subqueryScopeRemovals
		if i > 0 {
			throughRemovals = constrainedRemovals
			if len(mountedScopes) > 0 {
				throughRemovals = throughRemovals.merge(updatedRemovals)
			}
		}
		if !mountsScopeName(mountedScopes, contractsorm.SoftDeletableHasManyThrough) {
			r.applySubqueryThroughSoftDelete(sub, desc.ThroughTable, desc.ThroughModel, throughRemovals)
		}

		levelSQL, levelArgs = sub.ToSelectSQL()
		if err := sub.Error(); err != nil {
			return "", nil, err
		}
		levelCols = append([]string{col.column}, levelCols...)
	}

	on := make([]string, 0, len(levelCols)+len(outerJoinTail))
	for _, col := range levelCols {
		on = append(on, r.ident(alias, col+"_aggregate")+" = "+r.ident(outerTable, col))
	}
	on = append(on, outerJoinTail...)

	return fmt.Sprintf("(%s) as %s on %s", levelSQL, r.tableRef(alias), strings.Join(on, " and ")), levelArgs, nil
}

// oneOfManyEffectiveColumns is the configuration's columns with the related model's key appended
// when the declaration omits it — Laravel's ofMany rule: the string form of OfMany carries the key
// with the same aggregate (keyAggregate), the ordered forms append it with MAX.
func oneOfManyEffectiveColumns(desc *relationDescriptor, cfg *oneOfManyConfig) []oneOfManyColumn {
	key := "id"
	if schema, err := parseSchema(desc.RelatedModel); err == nil && len(schema.PrimaryFields) > 0 {
		key = schema.PrimaryFields[0].DBName
	}

	for _, col := range cfg.columns {
		if col.column == key {
			return cfg.columns
		}
	}

	aggregate := cfg.keyAggregate
	if aggregate == "" {
		aggregate = "MAX"
	}

	return append(append([]oneOfManyColumn(nil), cfg.columns...), oneOfManyColumn{column: key, aggregate: aggregate})
}

// oneOfManyAlias names the aggregate subquery derived from the relation's Relations() map key in
// snake case, falling back to "of_many" when the snake-cased name is empty, and appending
// "_of_many" repeatedly while it collides (case-insensitively on the unqualified table name) with
// the related table, the through table (for HasOneThrough), or any additional forbidden qualifiers
// in scope (such as the outer parent table in correlated existence/aggregate subqueries).
//
// Laravel's getDefaultOneOfManyJoinAlias uses PHP's fixed-depth debug_backtrace() (often yielding
// literal method names like "latestOfMany"/"oldestOfMany" or "{closure}"), and only checks for
// collision against the related table, which produces duplicate-table or shadowed-table SQL errors
// when the alias matches a joined through table or an enclosing correlated parent table. Goravel
// intentionally derives a deterministic alias from desc.Name and guards against all tables in scope.
func oneOfManyAlias(desc *relationDescriptor, forbiddenAliases ...string) string {
	alias := str.Of(desc.Name).Snake().String()
	if alias == "" {
		alias = "of_many"
	}
	for oneOfManyAliasCollides(alias, desc.RelatedTable, desc.ThroughTable) || oneOfManyAliasCollides(alias, forbiddenAliases...) {
		alias += "_of_many"
	}

	return alias
}

func oneOfManyAliasCollides(alias string, tables ...string) bool {
	for _, table := range tables {
		if name := unqualifiedTableName(table); name != "" && strings.EqualFold(alias, name) {
			return true
		}
	}

	return false
}

func joinForbiddenNames(joins []core.Join, prefix string) []string {
	var out []string
	for _, join := range joins {
		if join == nil {
			continue
		}
		raw := core.GetValueString(join.JoinTable())
		name := unqualifiedTableName(raw)
		if name == "" {
			continue
		}
		out = append(out, name)
		if prefix != "" && len(name) > len(prefix) && strings.EqualFold(name[:len(prefix)], prefix) {
			out = append(out, name[len(prefix):])
		}
	}
	return out
}

// unqualifiedTableName extracts the effective in-scope table or alias identifier from a possibly
// schema-qualified, aliased ("table as alias"), subquery-aliased ("(select ...) as alias"), or raw
// ("table on ...") join target.
func unqualifiedTableName(table string) string {
	table = strings.TrimSpace(table)
	if table == "" {
		return ""
	}

	// Scan for the last top-level ` as ` (outside parentheses) so both `public.authors as a` and
	// `(select 1 as x) as sub` extract their exposed alias.
	depth := 0
	lastAs := -1
	lower := strings.ToLower(table)
	for i := 0; i < len(lower); i++ {
		switch lower[i] {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		default:
			if depth == 0 && i+4 <= len(lower) && lower[i:i+4] == " as " {
				lastAs = i
			}
		}
	}
	if lastAs >= 0 {
		rest := strings.TrimSpace(table[lastAs+4:])
		if fields := strings.Fields(rest); len(fields) > 0 {
			return trimSQLIdentifierQuotes(fields[0])
		}
		return ""
	}
	if strings.HasPrefix(table, "(") {
		return ""
	}
	if fields := strings.Fields(table); len(fields) > 0 {
		table = fields[0]
	}
	if idx := strings.LastIndex(table, "."); idx >= 0 {
		table = strings.TrimSpace(table[idx+1:])
	}

	return trimSQLIdentifierQuotes(table)
}

func trimSQLIdentifierQuotes(ident string) string {
	return strings.Trim(strings.TrimSpace(ident), "`\"[]")
}

// copyOneOfManyClosureClauses moves what an ofMany closure wrote besides selects, wheres, and joins
// onto an aggregate subquery before applySubqueryMountedScopes runs: Laravel runs the closure on
// the subquery itself, so its extra group-bys follow the relation's own group column and its
// havings, orders, limit, offset, and distinct all land ahead of any mounted-scope clauses (oracle,
// illuminate/database v12.55.1, real sqlite). Limit, offset, and distinct are copied only when set
// by the closure (with cloned pointers/slices) so an unset value never clobbers other clauses or
// aliases memory. A nil constrained (OfMany given no closure) copies nothing.
func copyOneOfManyClosureClauses(sub *querybuilder.Builder, constrained *OrmBuilder) {
	if constrained == nil {
		return
	}

	from, to := constrained.query.State(), sub.State()
	to.Groups = append(to.Groups, from.Groups...)
	to.Havings = append(to.Havings, from.Havings...)
	to.Orders = append(to.Orders, from.Orders...)
	if from.Limit != nil {
		limit := *from.Limit
		to.Limit = &limit
	}
	if from.Offset != nil {
		offset := *from.Offset
		to.Offset = &offset
	}
	if from.Distinct {
		to.Distinct = true
		if from.DistinctColumns != nil {
			to.DistinctColumns = append([]any(nil), from.DistinctColumns...)
		}
	}
	for _, binding := range []string{"groupBy", "having", "order"} {
		_ = sub.AddBinding(from.Bindings[binding], binding)
	}
}

// oneOfManyConstraintQuery runs the constraint closures OfMany was given against a fresh builder,
// the Go stand-in for the aggregate subquery ofMany hands its closure, and returns that builder
// with what they wrote rendered: seedSelect populates the aggregate and group columns beforehand
// (mirroring addOneOfManySubQueryConstraints), a whereHas correlates to the related table, an
// onlyTrashed writes the related model's "is not null" at its call position, and a withCount /
// withExists compiles eagerly onto the seeded select list (oracle, illuminate/database v12.55.1,
// real sqlite). It returns nil when OfMany was given no closure, and the error a closure's
// condition carried.
func (r *OrmBuilder) oneOfManyConstraintQuery(desc *relationDescriptor, cfg *oneOfManyConfig, seedSelect string) (*OrmBuilder, error) {
	if len(cfg.constraints) == 0 {
		return nil, nil
	}

	// ofMany hands its closure an Eloquent builder on the related model with the aggregate
	// subquery's columns already seeded, so calls that inspect the model or existing select list -
	// whereKey, whereKeyNot, withCount, withExists - resolve directly against that state.
	constrained := r.fresh()
	constrained.model = desc.RelatedModel
	if seedSelect != "" {
		constrained.query.SelectRaw(seedSelect, nil)
	}
	for _, constraint := range cfg.constraints {
		if constraint == nil {
			continue
		}
		ret := constraint(constrained)
		if returned, ok := ormBuilderOf(ret); ok && returned != nil {
			constrained = returned
		} else if err := builderErrOf(ret); err != nil {
			constrained.withError(err)
		}
	}

	if err := constrained.err(); err != nil {
		return nil, err
	}
	if err := finishSubqueryScope(constrained, desc.RelatedTable, desc.RelatedModel); err != nil {
		return nil, err
	}

	return constrained, nil
}

// eagerOneChild builds a child query for a partial-capable relation kind (HasOne / MorphOne /
// HasOneThrough) storing the chunked parent-key IN (and optional morph type) constraint in
// relationState.eager so oneOfManyJoin consumes it into the innermost aggregate subquery while
// plain eager loads prepend it onto the outer query.
func (r *OrmBuilder) eagerOneChild(table, column string, values []any, morphColumn, morphValue string) *OrmBuilder {
	child := r.fresh()
	child.withoutEvents = r.withoutEvents
	child.withoutTimestamps = r.withoutTimestamps
	child.query.From(table, "")
	child.ensureRelationState().eager = &eagerWhereInConstraint{
		column:      column,
		keys:        append([]any(nil), values...),
		morphColumn: morphColumn,
		morphValue:  morphValue,
	}

	return child
}

func (r *OrmBuilder) prependEagerConstraintValue(eg *eagerWhereInConstraint) {
	if eg == nil || r == nil || r.query == nil {
		return
	}

	lead := r.query.ForSubQuery()
	lead.WhereIn(eg.column, eg.keys, core.BooleanAnd, false)
	if eg.morphColumn != "" {
		lead.Where(eg.morphColumn, eg.morphValue)
	}

	state := r.query.State()
	state.Wheres = append(append([]core.Where(nil), lead.State().Wheres...), state.Wheres...)
	state.Bindings["where"] = append(append([]any(nil), lead.State().Bindings["where"]...), state.Bindings["where"]...)
}

// allIntegerKeys reports whether every eager key is an integer kind — the Go stand-in for the
// integer key-type check Relation::whereInMethod makes before it chooses whereIntegerInRaw. Keys
// of any other type (a string-keyed parent) bind through whereIn instead, as Laravel's do.
func allIntegerKeys(keys []any) bool {
	for _, key := range keys {
		switch key.(type) {
		case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64:
		default:
			return false
		}
	}

	return true
}

// pivotChild returns the child query a many-to-many loader reads its pivot rows with: one pivot
// table, a select list, and the pivot's parent key matched against the chunk.
//
// It is relatedChild for a table that carries no model of its own: the bare table name is stored the
// same way a related child stores its model's table, and the grammar applies the connection prefix
// once when the statement is rendered. The select list keeps the bare column names the pivot table
// declares, because the rows come back as a column-named map that the hydration loop indexes by
// those names.
func (r *OrmBuilder) pivotChild(table string, column string, values []any, columns []string) *OrmBuilder {
	child := r.relatedChild(table, column, values)

	selects := make([]any, 0, len(columns))
	for _, col := range columns {
		selects = append(selects, col)
	}
	child.query.SetSelects(selects)

	return child
}

// findMapsCompiled compiles one pivot child and reads its rows into column-keyed maps. The
// descriptor's OnPivotQuery is applied first, so the per-relation pivot scope reaches every pivot
// read without the loader restating it.
func (r *OrmBuilder) findMapsCompiled(child *OrmBuilder, desc *relationDescriptor) ([]map[string]any, error) {
	if scoped, ok := applyOnPivotQueryToQuery(r.queryGrammar, child, desc).(*OrmBuilder); ok {
		child = scoped
	}

	statement, bindings, err := child.compileSelect()
	if err != nil {
		return nil, err
	}

	rows, err := child.queryRows(statement, bindings)
	if err != nil {
		return nil, err
	}
	defer errors.Ignore(rows.Close)

	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	var out []map[string]any
	for rows.Next() {
		row, err := scanRowMap(rows, columns)
		if err != nil {
			return nil, err
		}

		out = append(out, row)
	}

	return out, rows.Err()
}

// assignToParents writes the dictionary entries onto each parent's relation field using
// setRelationField. When isMany is false and a parent has multiple matches, only the first one is
// assigned (HasOne / BelongsTo / MorphOne / HasOneThrough cases).
//
// defaultFor, when non-nil, builds the relation's default related row for a parent the read left
// unmatched — an empty parent key, or a key nothing in the dictionary answered. That is the merge
// Laravel's eager load performs: initRelation seeds every model with getDefaultFor(model), then
// match overwrites the ones a result was found for, so an existing row always wins.
func (r *OrmBuilder) assignToParents(parents []reflect.Value, parentField *schemaField, relation string, dict map[string][]reflect.Value, isMany bool, defaultFor func(parent reflect.Value) ([]reflect.Value, error)) error {
	for _, parent := range parents {
		val, zero := parentField.ValueOf(r.ctx, parent)
		if zero {
			if !isMany {
				if defaultFor != nil {
					rows, err := defaultFor(parent)
					if err != nil {
						return err
					}
					if err := setRelationField(parent, relation, rows); err != nil {
						return err
					}
					continue
				}
				if err := setRelationField(parent, relation, nil); err != nil {
					return err
				}
				continue
			}
			if err := setRelationField(parent, relation, nil); err != nil {
				return err
			}
			continue
		}
		match := dict[dictKey(val)]
		if !isMany {
			if len(match) > 1 {
				match = match[:1]
			}
			if len(match) == 0 && defaultFor != nil {
				rows, err := defaultFor(parent)
				if err != nil {
					return err
				}
				if err := setRelationField(parent, relation, rows); err != nil {
					return err
				}
				continue
			}
		}
		if err := setRelationField(parent, relation, match); err != nil {
			return err
		}
	}
	return nil
}

// applyInverseRelations writes the parent back onto every related model a has-one-or-many /
// morph-one-or-many load matched to it — the write-back a Laravel relation declaring
// ->inverse()/->chaperone() performs once its query has run
// (SupportsInverseRelations::applyInverseRelationToCollection, applied per parent by
// HasOneOrMany::matchOneOrMany on the eager path and by the after-query callback on
// getResults). The very parent instance is stored — Eloquent's assertSame($parent,
// $child->$inverse), no extra query — so it is applied before the parent's own destination
// field is written: a value-slice destination copies the child, and the copy must already carry
// the inverse. dict is keyed the way the loaders built it (by the child's foreign-key value);
// one caps the match at a single child for HasOne / MorphOne, mirroring matchOneOrMany's to-one
// truncation. A parent whose key is empty or matches no child writes nothing, exactly as
// matchOneOrMany iterates only dictionary hits.
func (r *OrmBuilder) applyInverseRelations(desc *relationDescriptor, parents []reflect.Value, parentField *schemaField, dict map[string][]reflect.Value, one bool) error {
	if desc.Inverse == "" {
		return nil
	}
	for _, parent := range parents {
		val, zero := parentField.ValueOf(r.ctx, parent)
		if zero {
			continue
		}
		match := dict[dictKey(val)]
		if one && len(match) > 1 {
			match = match[:1]
		}
		for _, child := range match {
			if err := r.applyInverseRelationToModel(desc, child, parent); err != nil {
				return err
			}
		}
	}
	return nil
}

// applyInverseRelationToModel stores parent on the related model's inverse relation —
// SupportsInverseRelations::applyInverseRelationToModel, the per-model half of the chaperone.
// child is the pointer the loaders carry; the field receives the pointer to the same parent row
// the model was matched to, matching Eloquent's instance identity. The name comes from the live
// inverse state, not the bare declaration: Eloquent's applyInverseRelationToModel reads
// getInverseRelationship(), null after withoutChaperone / withoutInverse, so a cleared relation
// links neither read results nor default instances (oracle probe_c.php E/F/H report linked false);
// the eager / never-installed paths fall back to the declaration through inverseWriteBackName.
func (r *OrmBuilder) applyInverseRelationToModel(desc *relationDescriptor, child reflect.Value, parent reflect.Value) error {
	inverse := r.inverseWriteBackName(desc)
	if inverse == "" {
		return nil
	}
	if child.Kind() == reflect.Pointer {
		child = child.Elem()
	}
	return setRelationField(child, inverse, []reflect.Value{inverseParentRef(parent)})
}

// inverseParentRef hands the child's relation field the parent instance itself. Parents arrive as
// addressable struct values (collectEagerParents and recurseNested both carry addressable
// elements), so the stored pointer is the one the caller already holds; a non-addressable value
// falls back to a copy, like parentAsAny.
func inverseParentRef(parent reflect.Value) reflect.Value {
	if parent.CanAddr() {
		return parent.Addr()
	}
	dup := reflect.New(parent.Type())
	dup.Elem().Set(parent)

	return dup
}

func (r *OrmBuilder) recurseNested(rows []reflect.Value, nested []eagerLoadEntry) error {
	if len(rows) == 0 || len(nested) == 0 {
		return nil
	}
	nestedParents := make([]reflect.Value, 0, len(rows))
	for _, row := range rows {
		nestedParents = append(nestedParents, row.Elem())
	}
	return r.runEagerLoads(nestedParents, nested)
}

// maybeRecurseEmpty handles the no-parent-keys fast path: with no keys to load against, a to-one
// parent keeps the relation's declared default (Laravel's initRelation seeds every model before
// the query) and stays nil otherwise, while a to-many parent gets the empty slice. Nested loads
// are skipped either way.
func (r *OrmBuilder) maybeRecurseEmpty(parents []reflect.Value, relation string, isMany bool, _ []eagerLoadEntry, defaultFor func(parent reflect.Value) ([]reflect.Value, error)) error {
	if !isMany && defaultFor != nil {
		for _, parent := range parents {
			rows, err := defaultFor(parent)
			if err != nil {
				return err
			}
			if err := setRelationField(parent, relation, rows); err != nil {
				return err
			}
		}
		return nil
	}
	for _, parent := range parents {
		if err := setRelationField(parent, relation, nil); err != nil {
			return err
		}
	}
	return nil
}

// ---------------------------------------------------------------------------
// Reflect / extraction helpers
// ---------------------------------------------------------------------------

// collectEagerParents extracts the addressable struct values from dest. dest may be *Struct,
// *[]Struct, or *[]*Struct; each form yields a flat slice of struct values whose fields can be
// mutated.
func collectEagerParents(dest any) ([]reflect.Value, error) {
	if dest == nil {
		return nil, nil
	}
	rv := reflect.ValueOf(dest)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return nil, nil
	}
	elem := rv.Elem()
	switch elem.Kind() {
	case reflect.Struct:
		return []reflect.Value{elem}, nil
	case reflect.Slice:
		out := make([]reflect.Value, 0, elem.Len())
		for i := 0; i < elem.Len(); i++ {
			item := elem.Index(i)
			if item.Kind() == reflect.Pointer {
				if item.IsNil() {
					continue
				}
				item = item.Elem()
			}
			if item.Kind() != reflect.Struct {
				continue
			}
			out = append(out, item)
		}
		return out, nil
	}
	return nil, nil
}

// newSampleModel returns a fresh pointer-to-struct of the same type as parent. resolveRelation
// expects an addressable model instance (it parses the schema and inspects its tags), and we
// don't want to hand it one of our actual parent rows (which may carry mutated fields).
func newSampleModel(parent reflect.Value) any {
	t := parent.Type()
	return reflect.New(t).Interface()
}

// extractKeys pulls the unique non-zero values of field from the parent slice.
func extractKeys(r *OrmBuilder, parents []reflect.Value, field *schemaField) []any {
	seen := make(map[string]struct{}, len(parents))
	out := make([]any, 0, len(parents))
	for _, parent := range parents {
		val, zero := field.ValueOf(r.ctx, parent)
		if zero {
			continue
		}
		// A pointer-typed field reads as a pointer; the IN list and the dedup key both take the
		// value it addresses, the scalar every non-pointer key field contributes.
		val = derefKeyValue(val)
		if val == nil {
			// A wrapper that unwraps to no value (NullString{Valid: false}) is as absent as a
			// nil pointer.
			continue
		}
		k := dictKey(val)
		if _, dup := seen[k]; dup {
			continue
		}
		seen[k] = struct{}{}
		out = append(out, val)
	}
	return out
}

// derefKeyValue unwraps pointer values down to the value they address, so a key read off a
// pointer-typed model field — the Go shape of a nullable foreign key — is the scalar itself,
// never the pointer fmt.Sprint would render as an address. A driver.Valuer referent unwraps one
// level further to its Value() — the database value keys the comparison, where fmt.Sprint of the
// wrapper ("{1 true}") never could — and an invalid wrapper (NullString{Valid: false}) or a nil
// pointer has no value at all: it reads as nil.
func derefKeyValue(v any) any {
	for {
		rv := reflect.ValueOf(v)
		if !rv.IsValid() {
			return nil
		}
		if rv.Kind() == reflect.Pointer && rv.IsNil() {
			return nil
		}
		// A driver.Valuer — sql.NullString, sql.NullInt64, a custom column type — carries its
		// key in its Value(); stringifying the wrapper itself can never equal the related row's
		// key.
		if valuer, ok := v.(driver.Valuer); ok {
			return unwrapValuerValue(valuer)
		}
		if rv.Kind() != reflect.Pointer {
			if reflect.PointerTo(rv.Type()).Implements(valuerInterface) {
				// Value() lives on the pointer receiver and the key read off the field is a copy;
				// take its address the way BindingValueOf does for binding.
				addr := reflect.New(rv.Type())
				addr.Elem().Set(rv)

				return unwrapValuerValue(addr.Interface().(driver.Valuer))
			}

			return normalizeBinaryKeyValue(v)
		}
		v = rv.Elem().Interface()
	}
}

// unwrapValuerValue reduces a driver.Valuer to the value it keys on: nil when the wrapper is
// invalid or Value() errors — absent, exactly like a nil pointer — the string form of []byte
// text, and the driver value itself (string, int64) otherwise.
func unwrapValuerValue(valuer driver.Valuer) any {
	value, err := valuer.Value()
	if err != nil || value == nil {
		return nil
	}
	if data, ok := value.([]byte); ok {
		return string(data)
	}

	return value
}

// dictKey reduces any value to a canonical string for use as a map key, paving over the type
// mismatch between Go field types (uint, int64, string) and database-layer scan types
// (often int64 or []byte). Pointer values unwrap to the value they address first, so a pointer
// FK keys the dictionary by value rather than by address. Mirrors fedaco's _getDictionaryKey.
func dictKey(v any) string {
	v = derefKeyValue(v)
	switch x := v.(type) {
	case nil:
		return ""
	case []byte:
		return string(x)
	case string:
		return x
	}
	return fmt.Sprint(v)
}

// chunkSize returns the eager-load IN-clause chunk size, falling back to the default when the
// config key is absent. A non-positive value disables chunking.
func (r *OrmBuilder) chunkSize() int {
	if r.config == nil {
		return defaultEagerLoadChunkSize
	}
	return r.config.GetInt("database.eager_load_chunk_size", defaultEagerLoadChunkSize)
}

// chunkKeys splits keys into batches of at most size. Returns the input unchanged in a single
// batch when size <= 0 or len(keys) <= size, which lets callers stay on the cheap single-query
// path for typical workloads.
func chunkKeys(keys []any, size int) [][]any {
	if size <= 0 || len(keys) <= size {
		return [][]any{keys}
	}
	return lo.Chunk(keys, size)
}

// setRelationField writes loaded rows back to parent's relation field. Supports *Model,
// []*Model, []Model, and `any` (interface) field shapes — the last is used by MorphTo, where the
// concrete loaded type is determined per row from the morph map.
func setRelationField(parent reflect.Value, fieldName string, rows []reflect.Value) error {
	field := parent.FieldByName(fieldName)
	if !field.IsValid() {
		return errors.OrmEagerLoadCannotAssign.Args(fieldName, parent.Type().String())
	}
	if !field.CanSet() {
		return errors.OrmEagerLoadCannotAssign.Args(fieldName, parent.Type().String())
	}

	switch field.Kind() {
	case reflect.Interface:
		if len(rows) == 0 {
			field.Set(reflect.Zero(field.Type()))
			return nil
		}
		row := rows[0]
		if row.Type().Implements(field.Type()) {
			field.Set(row)
			return nil
		}
		// `any` (empty interface) — anything implements it.
		if field.Type().NumMethod() == 0 {
			field.Set(row)
			return nil
		}
		return errors.OrmEagerLoadCannotAssign.Args(fieldName, parent.Type().String())

	case reflect.Pointer:
		if len(rows) == 0 {
			field.Set(reflect.Zero(field.Type()))
			return nil
		}
		row := rows[0]
		if row.Type() == field.Type() {
			field.Set(row)
			return nil
		}
		if row.Kind() == reflect.Pointer && row.Type().Elem() == field.Type().Elem() {
			field.Set(row)
			return nil
		}
		return errors.OrmEagerLoadCannotAssign.Args(fieldName, parent.Type().String())

	case reflect.Slice:
		elemType := field.Type().Elem()
		out := reflect.MakeSlice(field.Type(), 0, len(rows))
		for _, row := range rows {
			switch elemType.Kind() {
			case reflect.Pointer:
				if row.Type() == elemType {
					out = reflect.Append(out, row)
					continue
				}
				if row.Kind() == reflect.Pointer && row.Type().Elem() == elemType.Elem() {
					out = reflect.Append(out, row)
					continue
				}
				return errors.OrmEagerLoadCannotAssign.Args(fieldName, parent.Type().String())
			case reflect.Struct:
				if row.Kind() == reflect.Pointer && row.Type().Elem() == elemType {
					out = reflect.Append(out, row.Elem())
					continue
				}
				if row.Type() == elemType {
					out = reflect.Append(out, row)
					continue
				}
				return errors.OrmEagerLoadCannotAssign.Args(fieldName, parent.Type().String())
			default:
				return errors.OrmEagerLoadCannotAssign.Args(fieldName, parent.Type().String())
			}
		}
		field.Set(out)
		return nil
	}
	return errors.OrmEagerLoadCannotAssign.Args(fieldName, parent.Type().String())
}

// pivotHydrationPlan precomputes everything writePivotField needs to copy a row of pivot column
// values into the configured pivot field on each eager-loaded related model. It is built once
// per loadMany2Many / loadMorphToMany invocation by preparePivotHydration. nil means "no Pivot
// hydration" (related model has no field by desc.pivotField).
type pivotHydrationPlan struct {
	// fieldName is the struct field on the related model that we hydrate (typically "Pivot").
	fieldName string
	// extraColumns is the pivot SELECT list contributed by the pivot struct (every db-tagged
	// field's column name), not including the two FK columns which loadMany2Many always selects.
	extraColumns []string
	// fieldByColumn maps each db column name to the *schemaField that owns it on the pivot
	// struct. Used by writePivotField to set struct fields from the SELECT row.
	fieldByColumn map[string]*schemaField
}

// preparePivotHydration inspects the related model for a field named desc.pivotField. When found,
// returns a plan that drives the pivot SELECT list and field-by-field hydration. Returns nil (no
// error) when the related model has no field by that name — pivot data still flows through the
// SELECT but nothing is surfaced. Returns an error when the field exists but isn't a struct
// (catches typos like `Pivot string`).
func preparePivotHydration(r *OrmBuilder, desc *relationDescriptor) (*pivotHydrationPlan, error) {
	return preparePivotHydrationFor(desc.RelatedModel, desc.PivotField)
}

// preparePivotHydrationFor builds the plan for one pivot field name on a related model — the core
// preparePivotHydration (the declaration-time path) and OrmBuilder.ConfigurePivotRead (the
// relation object's call-time As/WithPivot capability) share. A nil or non-struct model, or a
// model without a field by the name, yields (nil, nil); a field that exists but is not a struct
// yields the named OrmRelationPivotFieldNotStruct error.
func preparePivotHydrationFor(relatedModel any, pivotField string) (*pivotHydrationPlan, error) {
	relatedType := reflect.TypeOf(relatedModel)
	if relatedType == nil {
		return nil, nil
	}
	if relatedType.Kind() == reflect.Pointer {
		relatedType = relatedType.Elem()
	}
	if relatedType.Kind() != reflect.Struct {
		return nil, nil
	}
	pivotStructField, ok := relatedType.FieldByName(pivotField)
	if !ok {
		// No field by this name — silently skip hydration; the relation still works for joining.
		return nil, nil
	}
	if pivotStructField.Type.Kind() != reflect.Struct {
		return nil, errors.OrmRelationPivotFieldNotStruct.Args(
			relatedType.String(), pivotField, pivotStructField.Type.Kind().String(),
		)
	}
	// Parse the field type's GORM schema by instantiating a zero value of it.
	usingSchema, err := parseSchema(reflect.New(pivotStructField.Type).Interface())
	if err != nil {
		return nil, err
	}
	cols := make([]string, 0, len(usingSchema.Fields))
	byCol := make(map[string]*schemaField, len(usingSchema.Fields))
	for _, f := range usingSchema.Fields {
		if f.DBName == "" {
			continue
		}
		cols = append(cols, f.DBName)
		byCol[f.DBName] = f
	}
	return &pivotHydrationPlan{
		fieldName:     pivotField,
		extraColumns:  cols,
		fieldByColumn: byCol,
	}, nil
}

// writePivotField copies the column values in data into rv's pivot struct field (named
// plan.fieldName), using plan.fieldByColumn to resolve column names to *schemaFields on the
// pivot struct. Caller guarantees plan is non-nil.
func writePivotField(ctx context.Context, rv reflect.Value, data map[string]any, plan *pivotHydrationPlan) error {
	if rv.Kind() == reflect.Pointer {
		rv = rv.Elem()
	}
	pivotField := rv.FieldByName(plan.fieldName)
	if !pivotField.IsValid() || !pivotField.CanSet() {
		return nil
	}
	for col, val := range data {
		f, ok := plan.fieldByColumn[col]
		if !ok {
			continue
		}
		if err := f.Set(ctx, pivotField, val); err != nil {
			return err
		}
	}
	return nil
}
