package gorm

import (
	contractsorm "github.com/gradii/framework/contracts/database/orm"
)

// deferredWhere is the payload of one deferred where entry (core.WhereDeferredType): a clause the
// query writes at call time, the way Laravel writes it onto $this->wheres, but can only render once
// the model it addresses is known - which a Go query may learn from the destination of the read
// (Query().WhereHas("Posts").Get(&users)). Either onlyTrashed / withoutTrashed is set, or relation
// describes one Has / WhereHas / DoesntHave existence clause.
//
// The entry sits in the builder's where list at its call position, its Boolean the call's, and the
// payload pointer itself is the entry's one marker in the builder's "where" bindings, at the place
// the clause's bindings belong. A where closure's entries travel inside its nested group, and their
// markers with the group's bindings. resolveDeferredWheres renders every entry on the statement's
// copy and replaces it, and its marker, in place - or removes both when nothing renders.
type deferredWhere struct {
	onlyTrashed    bool
	withoutTrashed bool
	relation       relationExistence
	model          any
}

// relationExistence describes a deferred relationship existence/absence condition: the payload of a
// deferredWhere for a Has / WhereHas / DoesntHave call (and their or / morph forms).
type relationExistence struct {
	relation string
	operator string
	count    int
	callback contractsorm.RelationCallback

	// morph specifics (zero-valued for non-morph queries)
	morphTypes    []any
	morphCallback contractsorm.MorphRelationCallback
	// morphAuto marks a `types = ['*']` condition — Laravel's has() on a MorphTo delegates to
	// hasMorph($relation, ['*'], ...).
	morphAuto bool
	// morphExplicit marks an explicit HasMorph / WhereHasMorph / DoesntHaveMorph / WhereDoesntHaveMorph
	// call (including an explicit empty types slice `[]any{}` / `nil`).
	morphExplicit bool
}

// hasStringColumns returns true if selectItems contains any string (regular column) entries.
func hasStringColumns(selectItems []any) bool {
	for _, item := range selectItems {
		if _, ok := item.(string); ok {
			return true
		}
	}
	return false
}

// selectStringColumns extracts only the string (regular column) entries from selectItems.
func selectStringColumns(selectItems []any) []string {
	var columns []string
	for _, item := range selectItems {
		if col, ok := item.(string); ok {
			columns = append(columns, col)
		}
	}
	return columns
}
