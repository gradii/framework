package internal

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"sync"

	"github.com/gradii/framework/contracts/binding"
	"github.com/gradii/framework/contracts/config"
	"github.com/gradii/framework/contracts/database"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/contracts/log"
	contractstelemetry "github.com/gradii/framework/contracts/telemetry"
	"github.com/gradii/framework/database/driver"
	"github.com/gradii/framework/database/factory"
	"github.com/gradii/framework/database/gorm"
	frameworkerrors "github.com/gradii/framework/errors"
)

// QueriesCache is the shared, concurrency-safe registry of connections built
// from the same database config. Every Orm instance created from the same
// connection pool shares one QueriesCache, so concurrent Connection(name) calls
// from different instances (e.g. lazily building the same non-default
// connection from multiple goroutines) are serialized by the internal mutex.
type QueriesCache struct {
	mu          sync.RWMutex
	connections map[string]cachedConnection
	observers   []contractsorm.ModelToObserver
}

// cachedConnection holds a built connection: the Query handle and the database
// config it was built from.
type cachedConnection struct {
	query    contractsorm.EngineQuery
	dbConfig database.Config
}

// NewQueriesCache creates a QueriesCache from per-connection queries and
// configs. queries and dbConfigs must be keyed identically by connection name.
func NewQueriesCache(queries map[string]contractsorm.EngineQuery, dbConfigs map[string]database.Config) *QueriesCache {
	cache := &QueriesCache{connections: make(map[string]cachedConnection, len(queries))}
	for name, query := range queries {
		cache.connections[name] = cachedConnection{query: query, dbConfig: dbConfigs[name]}
	}

	return cache
}

type Orm struct {
	ctx                context.Context
	config             config.Config
	log                log.Log
	query              contractsorm.EngineQuery
	queries            *QueriesCache
	fresh              func(key ...any)
	connection         string
	explicitConnection bool
	modelToObserver    []contractsorm.ModelToObserver
	dbConfig           database.Config
	mutex              sync.Mutex
	telemetryResolver  contractstelemetry.Resolver
}

// NewOrm creates a new Orm instance for the given connection.
//
// queries is the shared, concurrency-safe registry of built connections and
// must be non-nil (construct it via NewQueriesCache). It should contain an
// entry for the connection (extended lazily by Connection()).
func NewOrm(
	ctx context.Context,
	config config.Config,
	connection string,
	dbConfig database.Config,
	query contractsorm.EngineQuery,
	queries *QueriesCache,
	log log.Log,
	modelToObserver []contractsorm.ModelToObserver,
	fresh func(key ...any),
	telemetryResolver contractstelemetry.Resolver,
) *Orm {
	if queries != nil && len(modelToObserver) > 0 {
		queries.mu.Lock()
		if len(queries.observers) == 0 {
			queries.observers = slices.Clone(modelToObserver)
		}
		queries.mu.Unlock()
	}

	return &Orm{
		ctx:               ctx,
		config:            config,
		connection:        connection,
		dbConfig:          dbConfig,
		log:               log,
		modelToObserver:   slices.Clone(modelToObserver),
		query:             query,
		queries:           queries,
		fresh:             fresh,
		telemetryResolver: telemetryResolver,
	}
}

func BuildOrm(ctx context.Context, config config.Config, connection string, log log.Log, fresh func(key ...any), telemetryResolver contractstelemetry.Resolver) (*Orm, error) {
	if connection == "" {
		connection = config.GetString("database.default")
	}
	query, dbConfig, err := gorm.BuildQuery(context.Background(), config, connection, log, nil, telemetryResolver)
	if err != nil {
		return NewOrm(ctx, config, connection, dbConfig, nil, NewQueriesCache(nil, nil), log, nil, fresh, telemetryResolver), err
	}

	return NewOrm(ctx, config, connection, dbConfig, query, NewQueriesCache(map[string]contractsorm.EngineQuery{connection: query}, map[string]database.Config{connection: dbConfig}), log, nil, fresh, telemetryResolver), nil
}

func (r *Orm) Config() database.Config {
	return r.dbConfig
}

func (r *Orm) Connection(name string) contractsorm.Engine {
	return r.connectionOrm(name, true)
}

func (r *Orm) observersSnapshot() []contractsorm.ModelToObserver {
	if r.queries != nil {
		r.queries.mu.RLock()
		defer r.queries.mu.RUnlock()
		return slices.Clone(r.queries.observers)
	}

	r.mutex.Lock()
	defer r.mutex.Unlock()
	return slices.Clone(r.modelToObserver)
}

func (r *Orm) connectionOrm(name string, explicit bool) *Orm {
	if name == "" {
		name = r.config.GetString("database.default")
	}

	if r.queries == nil {
		observers := r.observersSnapshot()
		query, dbConfig, err := gorm.BuildQuery(r.ctx, r.config, name, r.log, observers, r.telemetryResolver)
		if err != nil || query == nil {
			if r.log != nil {
				r.log.Errorf("[Orm] Init %s connection error: %v", name, err)
			}
		}
		orm := NewOrm(r.ctx, r.config, name, dbConfig, query, nil, r.log, observers, r.fresh, r.telemetryResolver)
		orm.explicitConnection = explicit
		return orm
	}

	r.queries.mu.RLock()
	instance, exist := r.queries.connections[name]
	observers := slices.Clone(r.queries.observers)
	r.queries.mu.RUnlock()
	if exist && queryConnectionIsCurrent(instance.query) {
		orm := NewOrm(r.ctx, r.config, name, instance.dbConfig, instance.query, r.queries, r.log, observers, r.fresh, r.telemetryResolver)
		orm.explicitConnection = explicit
		return orm
	}

	r.queries.mu.Lock()
	defer r.queries.mu.Unlock()
	observers = slices.Clone(r.queries.observers)
	if instance, exist := r.queries.connections[name]; exist && queryConnectionIsCurrent(instance.query) {
		orm := NewOrm(r.ctx, r.config, name, instance.dbConfig, instance.query, r.queries, r.log, observers, r.fresh, r.telemetryResolver)
		orm.explicitConnection = explicit
		return orm
	}
	query, dbConfig, err := gorm.BuildQuery(context.Background(), r.config, name, r.log, observers, r.telemetryResolver)
	if err != nil || query == nil {
		if r.log != nil {
			r.log.Errorf("[Orm] Init %s connection error: %v", name, err)
		}

		orm := NewOrm(r.ctx, r.config, name, dbConfig, nil, r.queries, r.log, observers, r.fresh, r.telemetryResolver)
		orm.explicitConnection = explicit
		return orm
	}

	r.queries.connections[name] = cachedConnection{query: query, dbConfig: dbConfig}

	orm := NewOrm(r.ctx, r.config, name, dbConfig, query, r.queries, r.log, observers, r.fresh, r.telemetryResolver)
	orm.explicitConnection = explicit
	return orm
}

func queryConnectionIsCurrent(query contractsorm.EngineQuery) bool {
	managed, ok := query.(interface{ ConnectionIsCurrent() bool })
	return !ok || managed.ConnectionIsCurrent()
}

func (r *Orm) DB() (*sql.DB, error) {
	query := r.currentQuery()
	if query == nil {
		return nil, frameworkerrors.OrmInstanceNotInitialized
	}

	return query.DB()
}

func (r *Orm) Factory() contractsorm.Factory {
	return factory.NewFactoryImpl(r.NewQuery())
}

func (r *Orm) DatabaseName() string {
	return r.dbConfig.Database
}

func (r *Orm) Name() string {
	return r.connection
}

func (r *Orm) Observe(model any, observer contractsorm.Observer) {
	entry := contractsorm.ModelToObserver{
		Model:    model,
		Observer: observer,
	}

	var queries []contractsorm.EngineQuery
	if r.queries != nil {
		r.queries.mu.Lock()
		r.queries.observers = append(r.queries.observers, entry)
		queries = make([]contractsorm.EngineQuery, 0, len(r.queries.connections))
		for _, connection := range r.queries.connections {
			if connection.query != nil {
				queries = append(queries, connection.query)
			}
		}
		r.queries.mu.Unlock()
	} else {
		r.mutex.Lock()
		r.modelToObserver = append(r.modelToObserver, entry)
		r.mutex.Unlock()
	}

	seen := make(map[contractsorm.EngineQuery]struct{}, len(queries)+1)
	for _, query := range queries {
		seen[query] = struct{}{}
		if queryWithObserver, ok := query.(contractsorm.QueryWithObserver); ok {
			queryWithObserver.Observe(model, observer)
		}
	}

	if r.query != nil {
		if _, already := seen[r.query]; !already {
			if queryWithObserver, ok := r.query.(contractsorm.QueryWithObserver); ok {
				queryWithObserver.Observe(model, observer)
			}
		}
	}
}

// NewQuery gets a new engine query builder instance, as the Engine contract states and as Laravel's
// Connection::query() does: a fresh builder every call, so the Model / Where / Raw a caller writes are
// that caller's alone. The stored handle is the connection's, not a query anyone builds on.
func (r *Orm) NewQuery() contractsorm.EngineQuery {
	query := r.currentQuery()
	if query == nil {
		return nil
	}
	if cloner, ok := query.(contractsorm.QueryWithClone); ok {
		query = cloner.Clone()
	}
	if r.explicitConnection {
		if gq, ok := query.(*gorm.OrmBuilder); ok {
			gq.SetExplicitConnection(true)
		}
	}

	// Bind the caller's context on every call, Background included: the cached handle may have been
	// built while serving a request, and that request's cancellation must not outlive it.
	if queryWithContext, ok := query.(contractsorm.QueryWithContext); ok {
		return queryWithContext.WithContext(r.ctx)
	}

	return query
}

// currentQuery returns the handle bound to the connection's current generation. A purge or Reconnect
// performed through another facade leaves r.query pointing at a closed pool, so the registry the
// Connection accessor maintains is the authority on what to use.
func (r *Orm) currentQuery() contractsorm.EngineQuery {
	if queryConnectionIsCurrent(r.query) {
		return r.query
	}

	if current := r.connectionOrm(r.connection, r.explicitConnection); current != nil && current.query != nil {
		return current.query
	}

	return r.query
}

// Related returns the relation builder object pre-scoped to the related rows for
// parent.relation. parent must be a non-nil pointer to a struct.
func (r *Orm) Related(parent any, relation string) contractsorm.RelationQuery {
	q := r.NewQuery()
	if q == nil {
		return nil
	}

	return q.Related(parent, relation)
}

// Relation returns a RelationWriter bound to (parent, name) for FK-safe write operations.
//
// Deprecated: use Related(parent, name) instead, Relation will be removed in a future major
// version.
func (r *Orm) Relation(parent any, name string) contractsorm.RelationWriter {
	gq, ok := r.NewQuery().(*gorm.OrmBuilder)
	if !ok {
		return nil
	}
	return gq.Relation(parent, name)
}

func (r *Orm) SetQuery(query contractsorm.EngineQuery) {
	r.query = query
}

// TODO: The fresh logic needs to be optimized, it's a bit unclear now.
// https://github.com/goravel/goravel/issues/848
func (r *Orm) Fresh() {
	if r.fresh != nil {
		r.fresh(binding.Orm, binding.DB, binding.Schema)
	}
	driver.ResetConnections()
}

func (r *Orm) Transaction(txFunc func(tx contractsorm.EngineQuery) error) (err error) {
	q := r.NewQuery()
	if q == nil {
		return frameworkerrors.OrmInstanceNotInitialized
	}

	tx, err := q.BeginTransaction()
	if err != nil {
		return err
	}

	defer func() {
		if re := recover(); re != nil {
			err = frameworkerrors.DatabaseTransactionPanic.Args(re)
			if rollbackErr := tx.Rollback(); rollbackErr != nil {
				err = errors.Join(err, rollbackErr)
			}
		}
	}()

	if err := txFunc(tx); err != nil {
		if err := tx.Rollback(); err != nil {
			return err
		}

		return err
	} else {
		return tx.Commit()
	}
}

func (r *Orm) WithContext(ctx context.Context) contractsorm.Engine {
	orm := NewOrm(ctx, r.config, r.connection, r.dbConfig, r.query, r.queries, r.log, r.observersSnapshot(), r.fresh, r.telemetryResolver)
	orm.explicitConnection = r.explicitConnection
	return orm
}
