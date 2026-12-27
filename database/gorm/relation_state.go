package gorm

import (
	"reflect"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
)

// relationState holds relation-shaping metadata attached to an OrmBuilder when that builder backs
// a relation query (Related / eager loading). Plain non-relation queries keep OrmBuilder.relation
// nil so cloning and compilation pay nothing for unused relation state.
type relationState struct {
	oneOfMany           *oneOfManyConfig
	through             *throughReadConfig
	pivot               *pivotReadConfig
	inverse             *inverseChaperoneState
	eager               *eagerWhereInConstraint
	parentSession       *OrmBuilder
	relParent           any
	relDesc             *relationDescriptor
	liveParent          any
	liveName            string
	pivotCallWheres     []func(contractsorm.EngineQuery) contractsorm.EngineQuery
	pivotCallWhereIns   []func(contractsorm.EngineQuery) contractsorm.EngineQuery
	pivotCallWhereNulls []func(contractsorm.EngineQuery) contractsorm.EngineQuery
	oneOfManyApplied    bool
}

func (s *relationState) clone() *relationState {
	if s == nil {
		return nil
	}

	out := *s
	if s.oneOfMany != nil {
		om := *s.oneOfMany
		om.columns = append([]oneOfManyColumn(nil), s.oneOfMany.columns...)
		om.constraints = append([]func(contractsorm.EngineQuery) contractsorm.EngineQuery(nil), s.oneOfMany.constraints...)
		om.scopes = append([]mountedScope(nil), s.oneOfMany.scopes...)
		om.removals.names = append([]string(nil), s.oneOfMany.removals.names...)
		out.oneOfMany = &om
	}
	if s.through != nil {
		th := *s.through
		out.through = &th
	}
	if s.pivot != nil {
		pv := *s.pivot
		pv.withPivotColumns = append([]string(nil), s.pivot.withPivotColumns...)
		out.pivot = &pv
	}
	if s.inverse != nil {
		inv := *s.inverse
		out.inverse = &inv
	}
	if s.eager != nil {
		eg := *s.eager
		eg.keys = append([]any(nil), s.eager.keys...)
		out.eager = &eg
	}
	if s.relDesc != nil {
		desc := *s.relDesc
		out.relDesc = &desc
	}
	if s.parentSession != nil {
		out.parentSession = s.parentSession.cloneInternal()
	}
	if len(s.pivotCallWheres) > 0 {
		out.pivotCallWheres = append([]func(contractsorm.EngineQuery) contractsorm.EngineQuery(nil), s.pivotCallWheres...)
	}
	if len(s.pivotCallWhereIns) > 0 {
		out.pivotCallWhereIns = append([]func(contractsorm.EngineQuery) contractsorm.EngineQuery(nil), s.pivotCallWhereIns...)
	}
	if len(s.pivotCallWhereNulls) > 0 {
		out.pivotCallWhereNulls = append([]func(contractsorm.EngineQuery) contractsorm.EngineQuery(nil), s.pivotCallWhereNulls...)
	}

	return &out
}

// oneOfManyColumn is one declared column/aggregate pair of a one-of-many configuration.
type oneOfManyColumn struct {
	column    string
	aggregate string
}

// oneOfManyConfig captures the ordered columns for OfMany / OfManyColumns / LatestOfMany /
// OldestOfMany and the constraint closures they were given.
type oneOfManyConfig struct {
	columns      []oneOfManyColumn
	keyAggregate string
	constraints  []func(contractsorm.EngineQuery) contractsorm.EngineQuery
	scopes       []mountedScope
	removals     subqueryScopeRemovals
}

// throughReadConfig names the tables behind a through relation read, plus any through-model
// soft-delete column (Laravel's SoftDeletableHasManyThrough). suppressSelect skips the
// laravel_through_key select rewrite for non-model reads (pluck / value / exists) while preserving
// the through soft-delete predicate.
type throughReadConfig struct {
	relatedTable     string
	throughTable     string
	firstKey         string
	softDeleteColumn string
	suppressSelect   bool
}

// pivotReadConfig names the tables and keys behind a many-to-many relation read.
type pivotReadConfig struct {
	relatedTable     string
	relatedKey       string
	pivotTable       string
	foreignPivotKey  string
	relatedPivotKey  string
	morphTypeColumn  string
	plan             *pivotHydrationPlan
	pivotField       string
	withPivotColumns []string
}

// inverseChaperoneState is the after-query write-back state a relation read carries when an
// inverse relationship is declared (SupportsInverseRelations::$inverseRelationship).
type inverseChaperoneState struct {
	relation string
	parent   reflect.Value
}

// eagerWhereInConstraint holds the chunked parent-key IN (and optional morph type) constraint for a
// partial-capable eager load (HasOne / MorphOne / HasOneThrough) until OnQuery and the With
// callback decide whether the relation is one-of-many: oneOfManyJoin consumes it into the
// innermost aggregate subquery, while plain eager loads prepend it onto the outer query.
type eagerWhereInConstraint struct {
	column      string
	keys        []any
	morphColumn string
	morphValue  string
}

func (r *OrmBuilder) ensureRelationState() *relationState {
	if r.relation == nil {
		r.relation = &relationState{}
	}

	return r.relation
}

func (r *OrmBuilder) oneOfMany() *oneOfManyConfig {
	if r == nil || r.relation == nil {
		return nil
	}

	return r.relation.oneOfMany
}

func (r *OrmBuilder) throughRead() *throughReadConfig {
	if r == nil || r.relation == nil {
		return nil
	}

	return r.relation.through
}

func (r *OrmBuilder) pivotRead() *pivotReadConfig {
	if r == nil || r.relation == nil {
		return nil
	}

	return r.relation.pivot
}

func (r *OrmBuilder) inverseState() *inverseChaperoneState {
	if r == nil || r.relation == nil {
		return nil
	}

	return r.relation.inverse
}

func (r *OrmBuilder) takeEagerConstraint() *eagerWhereInConstraint {
	if r == nil || r.relation == nil || r.relation.eager == nil {
		return nil
	}

	eg := r.relation.eager
	r.relation.eager = nil

	return eg
}
