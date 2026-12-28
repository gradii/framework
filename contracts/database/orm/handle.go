package orm

import (
	"context"
	"database/sql"
	stderrors "errors"
	"reflect"
	"slices"

	"github.com/gradii/framework/contracts/database"
	"github.com/gradii/framework/contracts/database/db"
	"github.com/gradii/framework/errors"
)

type scopedEngine struct {
	Engine
	ignoreAllTouch    bool
	ignoredItems      []any
	withoutEvents     bool
	withoutTimestamps bool
}

func (e *scopedEngine) apply(q EngineQuery) EngineQuery {
	if isNilValue(q) {
		return q
	}
	if e.ignoreAllTouch {
		if next := q.WithoutTouching(); !isNilValue(next) {
			q = next
		}
	}
	if len(e.ignoredItems) > 0 {
		if next := q.WithoutTouchingOn(e.ignoredItems...); !isNilValue(next) {
			q = next
		}
	}
	if e.withoutEvents {
		if next := q.WithoutEvents(); !isNilValue(next) {
			q = next
		}
	}
	if e.withoutTimestamps {
		if next := q.WithoutTimestamps(); !isNilValue(next) {
			q = next
		}
	}

	return q
}

func (e *scopedEngine) withEngine(eng Engine) *scopedEngine {
	return &scopedEngine{
		Engine:            eng,
		ignoreAllTouch:    e.ignoreAllTouch,
		ignoredItems:      slices.Clone(e.ignoredItems),
		withoutEvents:     e.withoutEvents,
		withoutTimestamps: e.withoutTimestamps,
	}
}

func (e *scopedEngine) NewQuery() EngineQuery {
	return e.apply(e.Engine.NewQuery())
}

func (e *scopedEngine) Related(parent any, relation string) RelationQuery {
	q := e.NewQuery()
	if isNilValue(q) {
		return nil
	}

	return q.Related(parent, relation)
}

func (e *scopedEngine) Relation(parent any, name string) RelationWriter {
	q := e.NewQuery()
	if isNilValue(q) {
		return nil
	}

	return q.Relation(parent, name)
}

func (e *scopedEngine) Transaction(txFunc func(tx EngineQuery) error) error {
	return e.Engine.Transaction(func(tx EngineQuery) error {
		return txFunc(e.apply(tx))
	})
}

func (e *scopedEngine) Connection(name string) Engine {
	conn := e.Engine.Connection(name)
	if isNilValue(conn) {
		return nil
	}

	return e.withEngine(conn)
}

func (e *scopedEngine) WithContext(ctx context.Context) Engine {
	next := e.Engine.WithContext(ctx)
	if isNilValue(next) {
		return nil
	}

	return e.withEngine(next)
}

// Orm is the concrete Go 1.27 generic-method ORM handle returned by facades.Orm() and schema.Orm().
// It wraps the mockable Engine interface bound in the IoC container and exposes strongly-typed
// generic methods for model queries, relationships, and multi-model transactions without exposing
// an untyped Query() method.
type Orm struct {
	engine Engine
}

// Wrap wraps an Engine in a concrete *Orm handle, returning nil when engine is nil or a typed-nil
// pointer/interface so `facades.Orm() == nil` checks continue to work when ORM is unbound.
func Wrap(engine Engine) *Orm {
	if isNilValue(engine) {
		return nil
	}

	return &Orm{engine: engine}
}

// NewOrmHandle is an explicit constructor alias for Wrap.
func NewOrmHandle(engine Engine) *Orm {
	return Wrap(engine)
}

// Engine returns the underlying IoC / mockable Engine interface, or nil if uninitialized.
func (o *Orm) Engine() Engine {
	if o == nil {
		return nil
	}

	return o.engine
}

func (o *Orm) resolver() RelationResolver {
	if o == nil || isNilValue(o.engine) {
		return newErrEngineQuery(errors.OrmInstanceNotInitialized)
	}

	return o.engine
}

// Resolver returns a RelationResolver bound to this *Orm handle for use with standalone generic
// relation constructors (RelatedOf, HasOneOf, HasManyOf, BelongsToOf, BelongsToManyOf, etc.).
func (o *Orm) Resolver() RelationResolver {
	return o.resolver()
}

// Config gets the database config.
func (o *Orm) Config() database.Config {
	if o == nil || o.engine == nil {
		return database.Config{}
	}

	return o.engine.Config()
}

// Connection gets an *Orm handle for the named connection from the connection pool.
func (o *Orm) Connection(name string) *Orm {
	if o == nil || o.engine == nil {
		return nil
	}

	return Wrap(o.engine.Connection(name))
}

// WithContext returns an *Orm handle bound to ctx.
func (o *Orm) WithContext(ctx context.Context) *Orm {
	if o == nil || o.engine == nil {
		return nil
	}

	return Wrap(o.engine.WithContext(ctx))
}

func (o *Orm) cloneScopedEngine() *scopedEngine {
	base := o.engine
	if scoped, ok := base.(*scopedEngine); ok {
		return scoped.withEngine(scoped.Engine)
	}

	return &scopedEngine{Engine: base}
}

// WithoutTouching returns a new isolated *Orm handle with relationship touching disabled for all
// models, leaving the receiver handle untouched and goroutine-safe.
func (o *Orm) WithoutTouching() *Orm {
	if o == nil || isNilValue(o.engine) {
		return nil
	}
	next := o.cloneScopedEngine()
	next.ignoreAllTouch = true
	next.ignoredItems = nil

	return Wrap(next)
}

// WithoutTouchingOn returns a new isolated *Orm handle with relationship touching disabled for the
// given model types (and models embedding them), leaving the receiver handle untouched.
func (o *Orm) WithoutTouchingOn(models ...any) *Orm {
	if o == nil || isNilValue(o.engine) {
		return nil
	}
	next := o.cloneScopedEngine()
	next.ignoredItems = append(next.ignoredItems, models...)

	return Wrap(next)
}

// WithoutEvents returns a new isolated *Orm handle with model event firing disabled across derived
// queries, relationships, and transactions, leaving the receiver handle untouched.
func (o *Orm) WithoutEvents() *Orm {
	if o == nil || isNilValue(o.engine) {
		return nil
	}
	next := o.cloneScopedEngine()
	next.withoutEvents = true

	return Wrap(next)
}

// WithoutTimestamps returns a new isolated *Orm handle with automatic created_at / updated_at
// stamping disabled across derived queries, relationships, and transactions, leaving the receiver
// handle untouched.
func (o *Orm) WithoutTimestamps() *Orm {
	if o == nil || isNilValue(o.engine) {
		return nil
	}
	next := o.cloneScopedEngine()
	next.withoutTimestamps = true

	return Wrap(next)
}

// DB gets the underlying database connection.
func (o *Orm) DB() (*sql.DB, error) {
	if o == nil || o.engine == nil {
		return nil, errors.OrmInstanceNotInitialized
	}

	return o.engine.DB()
}

// Factory gets a new factory instance.
func (o *Orm) Factory() Factory {
	if o == nil || o.engine == nil {
		return nil
	}

	return o.engine.Factory()
}

// DatabaseName gets the current database name.
func (o *Orm) DatabaseName() string {
	if o == nil || o.engine == nil {
		return ""
	}

	return o.engine.DatabaseName()
}

// Name gets the current connection name.
func (o *Orm) Name() string {
	if o == nil || o.engine == nil {
		return ""
	}

	return o.engine.Name()
}

// Observe registers an observer with the Orm.
func (o *Orm) Observe(model any, observer Observer) {
	if o == nil || o.engine == nil {
		return
	}

	o.engine.Observe(model, observer)
}

// Fresh resets the Orm instance.
func (o *Orm) Fresh() {
	if o == nil || o.engine == nil {
		return
	}

	o.engine.Fresh()
}

// SetQuery sets the engine query builder instance.
func (o *Orm) SetQuery(query EngineQuery) {
	if o == nil || o.engine == nil {
		return
	}

	o.engine.SetQuery(query)
}

// Begin starts a manual multi-model database transaction.
// Deprecated: Use BeginTransaction instead.
func (o *Orm) Begin() (*Tx, error) {
	return o.BeginTransaction()
}

// BeginTransaction starts a manual multi-model database transaction.
func (o *Orm) BeginTransaction() (*Tx, error) {
	if o == nil || isNilValue(o.engine) {
		return nil, errors.OrmInstanceNotInitialized
	}

	q := o.engine.NewQuery()
	if isNilValue(q) {
		return nil, errors.OrmInstanceNotInitialized
	}
	tx, err := q.BeginTransaction()
	if err != nil {
		return nil, err
	}
	wrapped := NewTx(tx)
	if wrapped == nil {
		return nil, errors.OrmInstanceNotInitialized
	}

	return wrapped, nil
}

// Transaction runs txFunc inside a database transaction, rolling back on error or panic.
func (o *Orm) Transaction(txFunc func(tx *Tx) error) error {
	if o == nil || o.engine == nil {
		return errors.OrmInstanceNotInitialized
	}
	if txFunc == nil {
		return nil
	}

	return o.engine.Transaction(func(tx EngineQuery) error {
		return txFunc(NewTx(tx))
	})
}

// Query creates a new strongly-typed Query[T] bound to model struct T.
func (o *Orm) Query[T any]() Query[T] {
	if o == nil || o.engine == nil {
		return FromQuery[T](nil)
	}
	if targetType := reflect.TypeFor[T](); targetType.Kind() != reflect.Struct {
		return Query[T]{query: newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))}
	}

	return FromQuery[T](o.engine.NewQuery())
}

// Related resolves parent.name as a strongly-typed ModelRelationQuery[R].
func (o *Orm) Related[R any](parent any, name string) ModelRelationQuery[R] {
	return RelatedOf[R](o.resolver(), parent, name)
}

// HasOne resolves parent.name as a strongly-typed HasOneQuery[R] (KindHasOne).
func (o *Orm) HasOne[R any](parent any, name string) HasOneQuery[R] {
	return HasOneOf[R](o.resolver(), parent, name)
}

// HasMany resolves parent.name as a strongly-typed HasManyQuery[R] (KindHasMany).
func (o *Orm) HasMany[R any](parent any, name string) HasManyQuery[R] {
	return HasManyOf[R](o.resolver(), parent, name)
}

// BelongsTo resolves parent.name as a strongly-typed BelongsToQuery[R] (KindBelongsTo).
func (o *Orm) BelongsTo[R any](parent any, name string) BelongsToQuery[R] {
	return BelongsToOf[R](o.resolver(), parent, name)
}

// BelongsToMany resolves parent.name as a strongly-typed BelongsToManyQuery[R] (Many2Many, MorphToMany, or MorphedByMany).
func (o *Orm) BelongsToMany[R any](parent any, name string) BelongsToManyQuery[R] {
	return BelongsToManyOf[R](o.resolver(), parent, name)
}

// Many2Many resolves parent.name as a strongly-typed BelongsToManyQuery[R] (KindMany2Many).
func (o *Orm) Many2Many[R any](parent any, name string) BelongsToManyQuery[R] {
	return Many2ManyOf[R](o.resolver(), parent, name)
}

// MorphOne resolves parent.name as a strongly-typed HasOneQuery[R] (KindMorphOne).
func (o *Orm) MorphOne[R any](parent any, name string) HasOneQuery[R] {
	return MorphOneOf[R](o.resolver(), parent, name)
}

// MorphMany resolves parent.name as a strongly-typed HasManyQuery[R] (KindMorphMany).
func (o *Orm) MorphMany[R any](parent any, name string) HasManyQuery[R] {
	return MorphManyOf[R](o.resolver(), parent, name)
}

// MorphTo resolves parent.name as a strongly-typed BelongsToQuery[R] (KindMorphTo).
func (o *Orm) MorphTo[R any](parent any, name string) BelongsToQuery[R] {
	return MorphToOf[R](o.resolver(), parent, name)
}

// MorphToMany resolves parent.name as a strongly-typed BelongsToManyQuery[R] (KindMorphToMany).
func (o *Orm) MorphToMany[R any](parent any, name string) BelongsToManyQuery[R] {
	return MorphToManyOf[R](o.resolver(), parent, name)
}

// MorphedByMany resolves parent.name as a strongly-typed BelongsToManyQuery[R] (KindMorphedByMany).
func (o *Orm) MorphedByMany[R any](parent any, name string) BelongsToManyQuery[R] {
	return MorphedByManyOf[R](o.resolver(), parent, name)
}

// HasOneThrough resolves parent.name as a strongly-typed HasOneThroughQuery[R] (KindHasOneThrough).
func (o *Orm) HasOneThrough[R any](parent any, name string) HasOneThroughQuery[R] {
	return HasOneThroughOf[R](o.resolver(), parent, name)
}

// HasManyThrough resolves parent.name as a strongly-typed HasManyThroughQuery[R] (KindHasManyThrough).
func (o *Orm) HasManyThrough[R any](parent any, name string) HasManyThroughQuery[R] {
	return HasManyThroughOf[R](o.resolver(), parent, name)
}

// Tx is the concrete Go 1.27 multi-model transaction and observer session handle passed to
// Orm.Transaction callbacks and returned by Orm.BeginTransaction and Event.Tx().
type Tx struct {
	query EngineQuery
}

// NewTx wraps an EngineQuery transaction/session handle in a concrete *Tx.
func NewTx(query EngineQuery) *Tx {
	if isNilValue(query) {
		return nil
	}
	for range 8 {
		if _, isRel := query.(RelationQuery); !isRel {
			break
		}
		unwrapper, ok := query.(interface{ UnwrapBuilder() EngineQuery })
		if !ok {
			break
		}
		inner := unwrapper.UnwrapBuilder()
		if isNilValue(inner) {
			break
		}
		query = inner
	}

	return &Tx{query: query}
}

// EngineQuery returns the underlying EngineQuery handle.
func (tx *Tx) EngineQuery() EngineQuery {
	if tx == nil {
		return nil
	}

	return tx.query
}

// Unwrap returns the underlying EngineQuery handle.
func (tx *Tx) Unwrap() EngineQuery {
	return tx.EngineQuery()
}

func (tx *Tx) freshEngineQuery() EngineQuery {
	if tx == nil || isNilValue(tx.query) {
		return newErrEngineQuery(errors.OrmInstanceNotInitialized)
	}
	if sq, ok := tx.query.(QueryWithSession); ok {
		if next := sq.NewSessionQuery(); !isNilValue(next) {
			return next
		}
	}
	if nq, ok := tx.query.(interface{ NewQuery() EngineQuery }); ok {
		if next := nq.NewQuery(); !isNilValue(next) {
			return next
		}
	}
	if cloner, ok := tx.query.(QueryWithClone); ok {
		return cloner.Clone()
	}

	return tx.query
}

func (tx *Tx) resolver() RelationResolver {
	return tx.freshEngineQuery()
}

// Resolver returns an isolated RelationResolver bound to this transaction/session for use with
// standalone generic relation constructors (RelatedOf, HasOneOf, HasManyOf, BelongsToOf, etc.).
func (tx *Tx) Resolver() RelationResolver {
	return tx.resolver()
}

// Observe returns a new isolated *Tx handle with observer registered for model, without mutating
// the receiver transaction/session handle.
func (tx *Tx) Observe(model any, observer Observer) *Tx {
	if tx == nil || isNilValue(tx.query) || observer == nil {
		return tx
	}
	base := tx.freshEngineQuery()
	if base == tx.query {
		if ic, ok := base.(interface{ InternalClone() EngineQuery }); ok {
			base = ic.InternalClone()
		} else if cloner, ok := base.(QueryWithClone); ok {
			base = cloner.Clone()
		}
	}
	if qwo, ok := base.(QueryWithObserver); ok {
		qwo.Observe(model, observer)
		return NewTx(base)
	}
	if unwrapper, ok := base.(interface{ UnwrapBuilder() EngineQuery }); ok {
		if inner, ok := unwrapper.UnwrapBuilder().(QueryWithObserver); ok {
			inner.Observe(model, observer)
			return NewTx(base)
		}
	}

	return NewTx(base)
}

// WithoutEvents returns a *Tx handle with model event firing disabled.
func (tx *Tx) WithoutEvents() *Tx {
	if tx == nil || isNilValue(tx.query) {
		return nil
	}
	base := tx.freshEngineQuery()
	next := base.WithoutEvents()
	if isNilValue(next) {
		return NewTx(base)
	}

	return NewTx(next)
}

// WithoutTouching returns a new isolated *Tx handle with relationship touching disabled for all
// models, without mutating the receiver transaction handle.
func (tx *Tx) WithoutTouching() *Tx {
	if tx == nil || isNilValue(tx.query) {
		return nil
	}
	base := tx.freshEngineQuery()
	next := base.WithoutTouching()
	if isNilValue(next) {
		return NewTx(base)
	}

	return NewTx(next)
}

// WithoutTouchingOn returns a new isolated *Tx handle with relationship touching disabled for the
// given model types (and models embedding them), without mutating the receiver transaction handle.
func (tx *Tx) WithoutTouchingOn(models ...any) *Tx {
	if tx == nil || isNilValue(tx.query) {
		return nil
	}
	base := tx.freshEngineQuery()
	next := base.WithoutTouchingOn(models...)
	if isNilValue(next) {
		return NewTx(base)
	}

	return NewTx(next)
}

// WithoutTimestamps returns a new isolated *Tx handle with automatic timestamp stamping
// disabled, without mutating the receiver transaction handle.
func (tx *Tx) WithoutTimestamps() *Tx {
	if tx == nil || isNilValue(tx.query) {
		return nil
	}
	base := tx.freshEngineQuery()
	next := base.WithoutTimestamps()
	if isNilValue(next) {
		return NewTx(base)
	}

	return NewTx(next)
}

// Context gets the context used by the transaction.
func (tx *Tx) Context() context.Context {
	if tx == nil || tx.query == nil {
		return context.Background()
	}

	return tx.query.Context()
}

// WithContext returns a *Tx bound to ctx.
func (tx *Tx) WithContext(ctx context.Context) *Tx {
	if tx == nil || tx.query == nil {
		return nil
	}
	if qwc, ok := tx.query.(QueryWithContext); ok {
		return NewTx(qwc.WithContext(ctx))
	}

	return tx
}

// DB gets the underlying database connection.
func (tx *Tx) DB() (*sql.DB, error) {
	if tx == nil || tx.query == nil {
		return nil, errors.OrmInstanceNotInitialized
	}

	return tx.query.DB()
}

// Driver gets the driver name for the transaction.
func (tx *Tx) Driver() string {
	if tx == nil || tx.query == nil {
		return ""
	}

	return tx.query.Driver()
}

// InTransaction checks if the handle is inside an active transaction.
func (tx *Tx) InTransaction() bool {
	if tx == nil || tx.query == nil {
		return false
	}

	return tx.query.InTransaction()
}

// Begin starts a nested transaction (savepoint) on this transaction handle.
// Deprecated: Use BeginTransaction instead.
func (tx *Tx) Begin() (*Tx, error) {
	return tx.BeginTransaction()
}

// BeginTransaction starts a nested transaction (savepoint) on this transaction handle.
func (tx *Tx) BeginTransaction() (*Tx, error) {
	if tx == nil || isNilValue(tx.query) {
		return nil, errors.OrmInstanceNotInitialized
	}

	sub, err := tx.query.BeginTransaction()
	if err != nil {
		return nil, err
	}
	wrapped := NewTx(sub)
	if wrapped == nil {
		return nil, errors.OrmInstanceNotInitialized
	}

	return wrapped, nil
}

// Commit commits the transaction or nested savepoint.
func (tx *Tx) Commit() error {
	if tx == nil || tx.query == nil {
		return errors.OrmInstanceNotInitialized
	}

	return tx.query.Commit()
}

// Rollback rolls back the transaction or nested savepoint.
func (tx *Tx) Rollback() error {
	if tx == nil || tx.query == nil {
		return errors.OrmInstanceNotInitialized
	}

	return tx.query.Rollback()
}

// Exec executes raw SQL within the transaction.
func (tx *Tx) Exec(sql string, values ...any) (*db.Result, error) {
	if tx == nil || tx.query == nil {
		return nil, errors.OrmInstanceNotInitialized
	}

	return tx.query.Exec(sql, values...)
}

// Transaction runs txFunc inside a nested transaction (savepoint), rolling back the savepoint on error or panic.
func (tx *Tx) Transaction(txFunc func(sub *Tx) error) (err error) {
	if tx == nil || isNilValue(tx.query) {
		return errors.OrmInstanceNotInitialized
	}
	if txFunc == nil {
		return nil
	}

	sub, err := tx.BeginTransaction()
	if err != nil {
		return err
	}

	defer func() {
		if re := recover(); re != nil {
			err = errors.DatabaseTransactionPanic.Args(re)
			if rollbackErr := sub.Rollback(); rollbackErr != nil {
				err = stderrors.Join(err, rollbackErr)
			}
		}
	}()

	if txErr := txFunc(sub); txErr != nil {
		if rollbackErr := sub.Rollback(); rollbackErr != nil {
			return rollbackErr
		}
		return txErr
	}

	return sub.Commit()
}

// Query creates an isolated strongly-typed Query[T] bound to this transaction/session.
func (tx *Tx) Query[T any]() Query[T] {
	if tx == nil || isNilValue(tx.query) {
		return FromQuery[T](nil)
	}
	if targetType := reflect.TypeFor[T](); targetType.Kind() != reflect.Struct {
		return Query[T]{query: newErrEngineQuery(errors.OrmQueryTypeMustBeStruct.Args(targetType.String()))}
	}

	return FromQuery[T](tx.freshEngineQuery())
}

// Related resolves parent.name inside this transaction as a strongly-typed ModelRelationQuery[R].
func (tx *Tx) Related[R any](parent any, name string) ModelRelationQuery[R] {
	return RelatedOf[R](tx.resolver(), parent, name)
}

// HasOne resolves parent.name inside this transaction as a strongly-typed HasOneQuery[R].
func (tx *Tx) HasOne[R any](parent any, name string) HasOneQuery[R] {
	return HasOneOf[R](tx.resolver(), parent, name)
}

// HasMany resolves parent.name inside this transaction as a strongly-typed HasManyQuery[R].
func (tx *Tx) HasMany[R any](parent any, name string) HasManyQuery[R] {
	return HasManyOf[R](tx.resolver(), parent, name)
}

// BelongsTo resolves parent.name inside this transaction as a strongly-typed BelongsToQuery[R].
func (tx *Tx) BelongsTo[R any](parent any, name string) BelongsToQuery[R] {
	return BelongsToOf[R](tx.resolver(), parent, name)
}

// BelongsToMany resolves parent.name inside this transaction as a strongly-typed BelongsToManyQuery[R].
func (tx *Tx) BelongsToMany[R any](parent any, name string) BelongsToManyQuery[R] {
	return BelongsToManyOf[R](tx.resolver(), parent, name)
}

// Many2Many resolves parent.name inside this transaction as a strongly-typed BelongsToManyQuery[R].
func (tx *Tx) Many2Many[R any](parent any, name string) BelongsToManyQuery[R] {
	return Many2ManyOf[R](tx.resolver(), parent, name)
}

// MorphOne resolves parent.name inside this transaction as a strongly-typed HasOneQuery[R].
func (tx *Tx) MorphOne[R any](parent any, name string) HasOneQuery[R] {
	return MorphOneOf[R](tx.resolver(), parent, name)
}

// MorphMany resolves parent.name inside this transaction as a strongly-typed HasManyQuery[R].
func (tx *Tx) MorphMany[R any](parent any, name string) HasManyQuery[R] {
	return MorphManyOf[R](tx.resolver(), parent, name)
}

// MorphTo resolves parent.name inside this transaction as a strongly-typed BelongsToQuery[R].
func (tx *Tx) MorphTo[R any](parent any, name string) BelongsToQuery[R] {
	return MorphToOf[R](tx.resolver(), parent, name)
}

// MorphToMany resolves parent.name inside this transaction as a strongly-typed BelongsToManyQuery[R].
func (tx *Tx) MorphToMany[R any](parent any, name string) BelongsToManyQuery[R] {
	return MorphToManyOf[R](tx.resolver(), parent, name)
}

// MorphedByMany resolves parent.name inside this transaction as a strongly-typed BelongsToManyQuery[R].
func (tx *Tx) MorphedByMany[R any](parent any, name string) BelongsToManyQuery[R] {
	return MorphedByManyOf[R](tx.resolver(), parent, name)
}

// HasOneThrough resolves parent.name inside this transaction as a strongly-typed HasOneThroughQuery[R].
func (tx *Tx) HasOneThrough[R any](parent any, name string) HasOneThroughQuery[R] {
	return HasOneThroughOf[R](tx.resolver(), parent, name)
}

// HasManyThrough resolves parent.name inside this transaction as a strongly-typed HasManyThroughQuery[R].
func (tx *Tx) HasManyThrough[R any](parent any, name string) HasManyThroughQuery[R] {
	return HasManyThroughOf[R](tx.resolver(), parent, name)
}
