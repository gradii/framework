package gorm

import (
	"slices"
	"strings"
	"sync/atomic"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
)

// onCloneEntry represents a callback registered on OrmBuilder.onCloneCallbacks. User-registered
// OnClone callbacks have token == 0; temporary scope-lineage trackers carry a unique non-zero token
// so callScope can remove its own tracker by identity without mutating shared slice backing arrays.
type onCloneEntry struct {
	token uint64
	fn    func(*OrmBuilder)
}

var nextScopeCloneToken atomic.Uint64

// mountedScope is one scope mounted on a builder via ApplyScope — the Go form of Laravel's
// withGlobalScope($name, $scope) entry in $builder->scopes, kept as an ordered list so mount order
// is application order.
type mountedScope struct {
	name      string
	scope     func(contractsorm.EngineQuery) contractsorm.EngineQuery
	remounted bool
}

// Scopes applies one or more query scopes immediately, mirroring Eloquent's Builder::scopes(): each
// scope runs against this query at call time through callScope, regrouping newly added wheres when
// an or-connector requires it.
func (r *OrmBuilder) Scopes(funcs ...func(contractsorm.EngineQuery) contractsorm.EngineQuery) contractsorm.EngineQuery {
	query := r
	for _, apply := range funcs {
		if apply == nil {
			continue
		}
		query = query.callScope(apply)
	}

	return query
}

// ApplyScope mounts a named scope on this query — Laravel's withGlobalScope($name, $scope) — and
// returns the query.
func (r *OrmBuilder) ApplyScope(name string, scope func(contractsorm.EngineQuery) contractsorm.EngineQuery) contractsorm.EngineQuery {
	if scope == nil {
		return r
	}

	remounted := slices.Contains(r.removedScopes, name)
	r.scopes = setMountedScope(r.scopes, name, scope, remounted)
	r.removedScopes = dropScopeName(r.removedScopes, name)

	return r
}

// RemoveScope removes the scope mounted under name from this query and records the removal,
// mirroring Eloquent's Builder::withoutGlobalScope($name).
func (r *OrmBuilder) RemoveScope(name string) contractsorm.EngineQuery {
	r.scopes = removeMountedScope(r.scopes, name)
	if !slices.Contains(r.removedScopes, name) {
		r.removedScopes = append(r.removedScopes, name)
	}

	return r
}

// RemoveScopes removes the named scopes from this query and records their removal, mirroring
// Eloquent's Builder::withoutGlobalScopes($scopes).
func (r *OrmBuilder) RemoveScopes(names ...string) contractsorm.EngineQuery {
	for _, name := range names {
		r.RemoveScope(name)
	}

	return r
}

// RemovedScopes returns a copy of the scope names removed from this builder, mirroring Eloquent's
// Builder::removedScopes().
func (r *OrmBuilder) RemovedScopes() []string {
	if len(r.removedScopes) == 0 {
		return nil
	}

	return append([]string(nil), r.removedScopes...)
}

// RemoveAllScopes removes every scope currently mounted on this builder and suppresses both
// built-in soft-delete predicates, while keeping explicit where, Scopes(...) and OnQuery clauses
// intact.
func (r *OrmBuilder) RemoveAllScopes() contractsorm.EngineQuery {
	for _, mounted := range r.scopes {
		if !slices.Contains(r.removedScopes, mounted.name) {
			r.removedScopes = append(r.removedScopes, mounted.name)
		}
	}
	r.scopes = nil
	for _, builtin := range []string{contractsorm.SoftDeletingScope, contractsorm.SoftDeletableHasManyThrough} {
		if !slices.Contains(r.removedScopes, builtin) {
			r.removedScopes = append(r.removedScopes, builtin)
		}
	}

	return r
}

func (r *OrmBuilder) WithTrashed() contractsorm.EngineQuery {
	r.RemoveScope(contractsorm.SoftDeletingScope)

	return r
}

func (r *OrmBuilder) WithoutTrashed() contractsorm.EngineQuery {
	r.RemoveScope(contractsorm.SoftDeletingScope)
	r.deferWhere(core.BooleanAnd, &deferredWhere{withoutTrashed: true})

	return r
}

func (r *OrmBuilder) OnlyTrashed() contractsorm.EngineQuery {
	r.RemoveScope(contractsorm.SoftDeletingScope)
	r.deferWhere(core.BooleanAnd, &deferredWhere{onlyTrashed: true})

	return r
}

// scopeRemoved reports whether the query removed the named scope via RemoveScope (or RemoveAllScopes).
func (r *OrmBuilder) scopeRemoved(name string) bool {
	return slices.Contains(r.removedScopes, name)
}

// mountsScopeName reports whether scopes mounts a scope under name.
func mountsScopeName(scopes []mountedScope, name string) bool {
	for _, mounted := range scopes {
		if mounted.name == name {
			return true
		}
	}

	return false
}

// setMountedScope mounts scope under name, replacing the callback of an existing entry in place so
// mount order stays stable.
func setMountedScope(scopes []mountedScope, name string, scope func(contractsorm.EngineQuery) contractsorm.EngineQuery, remounted ...bool) []mountedScope {
	isRemount := len(remounted) > 0 && remounted[0]
	mounted := make([]mountedScope, len(scopes))
	copy(mounted, scopes)

	for i, entry := range mounted {
		if entry.name == name {
			mounted[i] = mountedScope{name: name, scope: scope, remounted: isRemount || entry.remounted}

			return mounted
		}
	}

	return append(mounted, mountedScope{name: name, scope: scope, remounted: isRemount})
}

// removeMountedScope drops the entry mounted under name, if any.
func removeMountedScope(scopes []mountedScope, name string) []mountedScope {
	mounted := make([]mountedScope, 0, len(scopes))
	for _, entry := range scopes {
		if entry.name == name {
			continue
		}

		mounted = append(mounted, entry)
	}

	return mounted
}

// dropScopeName removes name from a removal list.
func dropScopeName(names []string, name string) []string {
	kept := make([]string, 0, len(names))
	for _, existing := range names {
		if existing == name {
			continue
		}

		kept = append(kept, existing)
	}

	return kept
}

// needsSoftDeleteScope reports whether the model's built-in SoftDeletingScope predicate will be
// appended when scopes are applied.
func (r *OrmBuilder) needsSoftDeleteScope() bool {
	if r.scopesApplied {
		return false
	}
	if r.scopeRemoved(contractsorm.SoftDeletingScope) || mountsScopeName(r.scopes, contractsorm.SoftDeletingScope) {
		return false
	}

	return r.usesFrameworkSoftDelete()
}

// needsThroughSoftDelete reports whether SoftDeletableHasManyThrough will append a predicate.
func (r *OrmBuilder) needsThroughSoftDelete() bool {
	if r.scopesApplied {
		return false
	}
	th := r.throughRead()
	if th == nil || th.softDeleteColumn == "" {
		return false
	}

	return !r.scopeRemoved(contractsorm.SoftDeletableHasManyThrough) &&
		!mountsScopeName(r.scopes, contractsorm.SoftDeletableHasManyThrough)
}

// hasActiveMountedScopes reports whether the query carries any mounted ApplyScope callback that
// has not yet been applied or removed.
func (r *OrmBuilder) hasActiveMountedScopes() bool {
	if r.scopesApplied {
		return false
	}
	for _, mounted := range r.scopes {
		if !r.scopeRemoved(mounted.name) {
			return true
		}
	}

	return false
}

// hasPendingScopes reports whether applyScopes has any work to do on r. Raw SQL statements run
// verbatim without scopes; otherwise mirrors Laravel's `if (! $this->scopes) return $this;`.
func (r *OrmBuilder) hasPendingScopes() bool {
	if r.query == nil || r.query.State().RawSQLSet {
		return false
	}
	if !r.scopesApplied && containsDeferredWhere(r.query.State().Wheres) {
		return true
	}

	return r.needsSoftDeleteScope() || r.hasActiveMountedScopes() || r.needsThroughSoftDelete()
}

// applyScopes runs the scopes the query carries and returns a query carrying what they added,
// built-in soft-delete predicates included — mirroring Eloquent's Builder::applyScopes().
func (r *OrmBuilder) applyScopes() *OrmBuilder {
	if r.err() != nil || !r.hasPendingScopes() {
		return r
	}

	query := r.clone()
	scopes := query.scopes
	query.scopesApplied = true

	if err := query.resolveDeferredWheres(query.query, query.deferredWhereScope()); err != nil {
		query.query.SetError(err)
		query.owned = true

		return query
	}

	if !mountsScopeName(scopes, contractsorm.SoftDeletingScope) &&
		!query.scopeRemoved(contractsorm.SoftDeletingScope) &&
		query.usesFrameworkSoftDelete() {
		var sdErr error
		query = query.callScope(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			b := q.(*OrmBuilder)
			sdErr = b.appendSoftDeletePredicate(b.query)
			return b
		})
		if sdErr != nil {
			query.query.SetError(sdErr)
			query.owned = true

			return query
		}
	}

	for _, mounted := range scopes {
		if query.scopeRemoved(mounted.name) {
			continue
		}

		query = query.callScope(mounted.scope)
		if query.err() != nil {
			break
		}
	}

	query.scopesApplied = true

	if query.err() == nil && containsDeferredWhere(query.query.State().Wheres) {
		if err := query.resolveDeferredWheres(query.query, query.deferredWhereScope()); err != nil {
			query.query.SetError(err)
			query.owned = true

			return query
		}
	}

	if th := query.throughRead(); query.err() == nil &&
		th != nil && th.softDeleteColumn != "" &&
		!query.scopeRemoved(contractsorm.SoftDeletableHasManyThrough) &&
		!mountsScopeName(query.scopes, contractsorm.SoftDeletableHasManyThrough) {
		col := th.throughTable + "." + th.softDeleteColumn
		query = query.callScope(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			b := q.(*OrmBuilder)
			b.query.WhereNull(col, core.BooleanAnd, false)
			return b
		})
		query.scopesApplied = true
	}

	query.owned = true

	return query
}

// callScope runs one scope the way Eloquent's Builder::callScope does: the wheres on the query
// before the scope ran and the wheres the scope added are each rebuilt as their own slice
// (Builder::addNewWheresWithinGroup), so an or-chain in either slice cannot leak into the other.
// This is the single place in the ORM where originalWhereCount is tracked.
func (r *OrmBuilder) callScope(apply func(contractsorm.EngineQuery) contractsorm.EngineQuery) *OrmBuilder {
	originalWhereCount := len(r.query.State().Wheres)

	token := nextScopeCloneToken.Add(1)
	derived := map[*OrmBuilder]struct{}{r: {}}
	withTracker := make([]onCloneEntry, len(r.onCloneCallbacks)+1)
	copy(withTracker, r.onCloneCallbacks)
	withTracker[len(r.onCloneCallbacks)] = onCloneEntry{
		token: token,
		fn: func(cloned *OrmBuilder) {
			derived[cloned] = struct{}{}
		},
	}
	r.onCloneCallbacks = withTracker

	raw := apply(r)

	for b := range derived {
		b.onCloneCallbacks = dropOnCloneToken(b.onCloneCallbacks, token)
	}

	scoped, ok := ormBuilderOf(raw)
	if !ok || scoped == nil || scoped.query == nil {
		if err := builderErrOf(raw); err != nil {
			r.withError(err)
		}
		return r
	}

	if _, isDerived := derived[scoped]; !isDerived {
		// Scope returned an unrelated external builder: clone it so the caller's external handle
		// stays untouched, and group its entire where list as one slice.
		query := scoped.cloneInternal()
		if len(query.query.State().Wheres) > 0 {
			query.addNewWheresWithinGroup(0)
		}

		return query
	}

	query := scoped
	if query != r {
		query = query.cloneInternal()
	}
	if len(query.query.State().Wheres) > originalWhereCount {
		query.addNewWheresWithinGroup(originalWhereCount)
	}

	return query
}

// addNewWheresWithinGroup mirrors Eloquent's Builder::addNewWheresWithinGroup.
func (r *OrmBuilder) addNewWheresWithinGroup(originalWhereCount int) {
	allWheres := r.query.State().Wheres
	r.query.State().Wheres = nil

	groupWhereSliceForScopeIn(r.query, allWheres[:originalWhereCount])
	groupWhereSliceForScopeIn(r.query, allWheres[originalWhereCount:])
}

// groupWhereSliceForScopeIn mirrors Eloquent's Builder::groupWhereSliceForScope.
func groupWhereSliceForScopeIn(builder *querybuilder.Builder, whereSlice []core.Where) {
	if !slices.ContainsFunc(whereSlice, func(where core.Where) bool {
		return strings.Contains(where.Boolean, "or")
	}) {
		builder.State().Wheres = append(builder.State().Wheres, whereSlice...)

		return
	}

	group := builder.ForNestedWhere()
	group.State().Wheres = append(group.State().Wheres, whereSlice...)

	builder.State().Wheres = append(builder.State().Wheres, core.Where{
		Type:    core.WhereNestedType,
		Query:   group,
		Boolean: strings.ReplaceAll(whereSlice[0].Boolean, " not", ""),
		Value:   scopeSliceGroup{},
	})
}

func dropOnCloneToken(entries []onCloneEntry, token uint64) []onCloneEntry {
	if len(entries) == 0 {
		return nil
	}

	var kept []onCloneEntry
	for _, entry := range entries {
		if entry.token == token {
			continue
		}
		kept = append(kept, entry)
	}

	return kept
}
