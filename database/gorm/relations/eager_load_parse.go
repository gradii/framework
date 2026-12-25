package relations

import (
	"strings"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/errors"
)

// This file ports Eloquent\Builder's eager-load relation parser (illuminate/database v12.55.1,
// Builder.php:1696-1905): parseWithRelations, prepareNestedWithRelationships, combineConstraints,
// parseNameAndAttributeSelectionConstraint, createSelectWithConstraint, and addNestedWiths.

// EagerLoadEntry is one entry on the eager-load list — the Go slice form of Eloquent's
// `$this->eagerLoad` (`array<string, Closure>`), using a slice so insertion order is deterministic.
type EagerLoadEntry struct {
	Relation string                        // e.g. "Books" or "Books.Author"
	Callback contractsorm.RelationCallback // nil for an unconstrained entry (Laravel's static function () {})
}

type belongsToManySelectQualifier interface {
	qualifyRelatedSelectColumn(column string) string
}

type rawWithItem struct {
	isPositionalString bool
	rawString          string
	key                string
	isNested           bool
	nested             []rawWithItem
	callback           contractsorm.RelationCallback
}

// ParseEagerLoad normalises the variadic args accepted by OrmBuilder.With / Load into an ordered
// slice of EagerLoadEntry, mirroring Eloquent's Builder::with + Builder::parseWithRelations.
//
// Accepted shapes (any of which may also appear inside a []any):
//   - "Books"
//   - "Books:id,name"                                   (column-pruned via createSelectWithConstraint)
//   - "Books.Author"                                    (nested; addNestedWiths fills missing prefixes)
//   - "Books", callback                                 (string + non-nil callback as the two args)
//   - "Books", "Roles", "Address"                       (multiple strings)
//   - map[string]contractsorm.RelationCallback{...}     (relation -> callback)
//   - map[string]func(contractsorm.EngineQuery) contractsorm.EngineQuery{...}
//   - map[string][]string / map[string][]any / map[string]any  (nested `[attr => [...]]` or `[attr => cb]`)
//   - []string{"Books", "Roles"}
//   - []any{"Books", map[string]contractsorm.RelationCallback{"Roles": cb}}
func ParseEagerLoad(args []any) ([]EagerLoadEntry, error) {
	// Mirror `if ($callback instanceof Closure) { $eagerLoad = $this->parseWithRelations([$relations => $callback]); }`
	// (Builder.php:1698-1699).
	if len(args) == 2 {
		if name, ok := args[0].(string); ok && args[1] != nil {
			if cb, ok := toRelationCallback(args[1]); ok && cb != nil {
				return parseWithRelations([]rawWithItem{{key: name, callback: cb}})
			}
		}
	}

	items, err := collectRawWithItems(nil, args)
	if err != nil {
		return nil, err
	}

	return parseWithRelations(items)
}

func collectRawWithItems(out []rawWithItem, args []any) ([]rawWithItem, error) {
	var err error
	for _, arg := range args {
		out, err = appendRawWithArg(out, arg)
		if err != nil {
			return nil, err
		}
	}

	return out, nil
}

func appendRawWithArg(out []rawWithItem, arg any) ([]rawWithItem, error) {
	switch v := arg.(type) {
	case nil:
		return out, nil
	case string:
		return append(out, rawWithItem{isPositionalString: true, rawString: v}), nil
	case []string:
		for _, s := range v {
			out = append(out, rawWithItem{isPositionalString: true, rawString: s})
		}
		return out, nil
	case []any:
		return collectRawWithItems(out, v)
	case map[string]contractsorm.RelationCallback:
		for k, cb := range v {
			out = append(out, rawWithItem{key: k, callback: cb})
		}
		return out, nil
	case map[string]func(contractsorm.EngineQuery) contractsorm.EngineQuery:
		for k, fn := range v {
			var cb contractsorm.RelationCallback
			if fn != nil {
				cb = contractsorm.RelationCallback(fn)
			}
			out = append(out, rawWithItem{key: k, callback: cb})
		}
		return out, nil
	case map[string][]string:
		for k, sub := range v {
			nested := make([]rawWithItem, 0, len(sub))
			for _, s := range sub {
				nested = append(nested, rawWithItem{isPositionalString: true, rawString: s})
			}
			out = append(out, rawWithItem{key: k, isNested: true, nested: nested})
		}
		return out, nil
	case map[string][]any:
		for k, sub := range v {
			nested, err := collectRawWithItems(nil, sub)
			if err != nil {
				return nil, err
			}
			out = append(out, rawWithItem{key: k, isNested: true, nested: nested})
		}
		return out, nil
	case map[string]any:
		for k, val := range v {
			if cb, ok := toRelationCallback(val); ok {
				out = append(out, rawWithItem{key: k, callback: cb})
				continue
			}
			if !isNestedWithValue(val) {
				return nil, errors.OrmEagerLoadInvalidArgument.Args(val)
			}
			nested, err := appendRawWithArg(nil, val)
			if err != nil {
				return nil, err
			}
			out = append(out, rawWithItem{key: k, isNested: true, nested: nested})
		}
		return out, nil
	default:
		return nil, errors.OrmEagerLoadInvalidArgument.Args(v)
	}
}

func isNestedWithValue(v any) bool {
	switch v.(type) {
	case []string, []any,
		map[string]contractsorm.RelationCallback,
		map[string]func(contractsorm.EngineQuery) contractsorm.EngineQuery,
		map[string][]string,
		map[string][]any,
		map[string]any:
		return true
	default:
		return false
	}
}

// parseWithRelations mirrors Eloquent\Builder::parseWithRelations (Builder.php:1758-1776):
// flatten nested/duplicate specifications through prepareNestedWithRelationships, then fill any
// missing dot-prefixes via addNestedWiths before writing each relation's constraint.
func parseWithRelations(items []rawWithItem) ([]EagerLoadEntry, error) {
	if len(items) == 0 {
		return nil, nil
	}

	prepared, err := prepareNestedWithRelationships(items, "")
	if err != nil {
		return nil, err
	}

	var results []EagerLoadEntry
	for _, entry := range prepared {
		results, err = addNestedWiths(entry.Relation, results)
		if err != nil {
			return nil, err
		}
		results = MergeEagerLoadEntry(results, entry)
	}

	return results, nil
}

// prepareNestedWithRelationships mirrors Eloquent\Builder::prepareNestedWithRelationships
// (Builder.php:1785-1830): first flatten `[attribute => nested]` entries with array_merge
// semantics, then fold the remaining dot-notation string/callback entries through combineConstraints.
func prepareNestedWithRelationships(items []rawWithItem, prefix string) ([]EagerLoadEntry, error) {
	var prepared []EagerLoadEntry
	if prefix != "" {
		prefix += "."
	}

	for _, item := range items {
		if !item.isNested {
			continue
		}
		attribute, attributeSelectConstraint, err := parseNameAndAttributeSelectionConstraint(item.key)
		if err != nil {
			return nil, err
		}
		fullAttr := prefix + attribute
		prepared = MergeEagerLoadEntry(prepared, EagerLoadEntry{
			Relation: fullAttr,
			Callback: attributeSelectConstraint,
		})
		nestedPrepared, err := prepareNestedWithRelationships(item.nested, fullAttr)
		if err != nil {
			return nil, err
		}
		for _, ne := range nestedPrepared {
			prepared = MergeEagerLoadEntry(prepared, ne)
		}
	}

	for _, item := range items {
		if item.isNested {
			continue
		}
		var (
			key        string
			constraint contractsorm.RelationCallback
			err        error
		)
		if item.isPositionalString {
			key, constraint, err = parseNameAndAttributeSelectionConstraint(item.rawString)
			if err != nil {
				return nil, err
			}
		} else {
			key = strings.TrimSpace(item.key)
			if key == "" {
				return nil, errors.OrmEagerLoadEmptyRelation
			}
			constraint = item.callback
		}
		prepared = CombineEagerLoadEntry(prepared, EagerLoadEntry{
			Relation: prefix + key,
			Callback: constraint,
		})
	}

	return prepared, nil
}

// parseNameAndAttributeSelectionConstraint mirrors Eloquent\Builder::parseNameAndAttributeSelectionConstraint
// (Builder.php:1854-1861).
func parseNameAndAttributeSelectionConstraint(raw string) (string, contractsorm.RelationCallback, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil, errors.OrmEagerLoadEmptyRelation
	}
	if strings.Contains(raw, ":") {
		return createSelectWithConstraint(raw)
	}

	return raw, nil, nil
}

// createSelectWithConstraint mirrors Eloquent\Builder::createSelectWithConstraint (Builder.php:1869-1878):
//
//	return [explode(':', $name)[0], static function ($query) use ($name) {
//	    $query->select(array_map(static function ($column) use ($query) {
//	        return $query instanceof BelongsToMany
//	            ? $query->getRelated()->qualifyColumn($column)
//	            : $column;
//	    }, explode(',', explode(':', $name)[1])));
//	}];
func createSelectWithConstraint(name string) (string, contractsorm.RelationCallback, error) {
	parts := strings.Split(name, ":")
	relationName := strings.TrimSpace(parts[0])
	if relationName == "" {
		return "", nil, errors.OrmEagerLoadEmptyRelation
	}
	columns := strings.Split(parts[1], ",")

	return relationName, func(query contractsorm.EngineQuery) contractsorm.EngineQuery {
		selected := make([]string, len(columns))
		if btm, ok := query.(belongsToManySelectQualifier); ok {
			for i, column := range columns {
				selected[i] = btm.qualifyRelatedSelectColumn(column)
			}
		} else {
			copy(selected, columns)
		}
		query.Select(selected...)

		return query
	}, nil
}

// addNestedWiths mirrors Eloquent\Builder::addNestedWiths (Builder.php:1887-1905): walk dot-segments
// and insert a noop placeholder only for prefixes not already present in results.
func addNestedWiths(name string, results []EagerLoadEntry) ([]EagerLoadEntry, error) {
	segments := strings.Split(name, ".")
	progress := ""
	for i, segment := range segments {
		if segment == "" {
			return nil, errors.OrmEagerLoadEmptyRelation
		}
		if i == 0 {
			progress = segment
		} else {
			progress = progress + "." + segment
		}
		results = upsertEagerLoadEntry(results, EagerLoadEntry{Relation: progress}, false)
	}

	return results, nil
}

// upsertEagerLoadEntry inserts entry into out, or — when an entry with the same relation already
// exists — overwrites it in place when replace is true.
func upsertEagerLoadEntry(out []EagerLoadEntry, entry EagerLoadEntry, replace bool) []EagerLoadEntry {
	for i, existing := range out {
		if existing.Relation == entry.Relation {
			if replace {
				out[i] = entry
			}
			return out
		}
	}

	return append(out, entry)
}

// CombineEagerLoadEntry folds an entry onto an entry already present in the same parse the way
// Eloquent's combineConstraints folds duplicate relation keys inside one with() call (Builder.php:1820-1825):
// both constraints survive — the later-listed constraint runs first, the earlier-listed one second —
// and the earlier-listed entry keeps its slot position.
func CombineEagerLoadEntry(out []EagerLoadEntry, entry EagerLoadEntry) []EagerLoadEntry {
	for i, existing := range out {
		if existing.Relation != entry.Relation {
			continue
		}

		out[i] = EagerLoadEntry{
			Relation: existing.Relation,
			Callback: combineConstraints(existing.Callback, entry.Callback),
		}

		return out
	}

	return append(out, entry)
}

// combineConstraints composes two constraints from one parse the way Eloquent's Builder::combineConstraints
// does (Builder.php:1837-1846): the later-listed constraint runs first and the earlier-listed one second,
// and a constraint returning nil leaves the builder as is (`$constraint($builder) ?? $builder`).
func combineConstraints(earlier, later contractsorm.RelationCallback) contractsorm.RelationCallback {
	if earlier == nil {
		return later
	}
	if later == nil {
		return earlier
	}

	return func(builder contractsorm.EngineQuery) contractsorm.EngineQuery {
		if scoped := later(builder); scoped != nil {
			builder = preserveRelationWrapper(builder, scoped)
		}
		if scoped := earlier(builder); scoped != nil {
			return preserveRelationWrapper(builder, scoped)
		}

		return builder
	}
}

// MergeEagerLoadEntry folds one entry from a freshly parsed with-list into the list a builder has
// accumulated, mirroring Eloquent's `$this->eagerLoad = array_merge($this->eagerLoad, $eagerLoad)`
// (Builder.php:1704): the later entry wins by relation key unconditionally while keeping the slot
// position the relation first got.
func MergeEagerLoadEntry(out []EagerLoadEntry, entry EagerLoadEntry) []EagerLoadEntry {
	return upsertEagerLoadEntry(out, entry, true)
}

// toRelationCallback accepts the callable shapes a user may pass and converts to a canonical
// contractsorm.RelationCallback.
func toRelationCallback(v any) (contractsorm.RelationCallback, bool) {
	switch fn := v.(type) {
	case nil:
		return nil, true
	case contractsorm.RelationCallback:
		return fn, true
	case func(contractsorm.EngineQuery) contractsorm.EngineQuery:
		return contractsorm.RelationCallback(fn), true
	}

	return nil, false
}

// DirectNestedEntries returns the entries from list whose relation is strictly nested under
// parent (i.e. starts with "parent."), with the "parent." prefix stripped — mirroring
// Eloquent\Builder::relationsNestedUnder (Builder.php:991-1005).
func DirectNestedEntries(list []EagerLoadEntry, parent string) []EagerLoadEntry {
	prefix := parent + "."
	var out []EagerLoadEntry
	for _, e := range list {
		if strings.HasPrefix(e.Relation, prefix) {
			child := e
			child.Relation = strings.TrimPrefix(e.Relation, prefix)
			out = append(out, child)
		}
	}

	return out
}
