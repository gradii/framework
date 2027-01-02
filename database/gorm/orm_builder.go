package gorm

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/gradii/framework/contracts/config"
	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractslogger "github.com/gradii/framework/contracts/database/logger"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/contracts/log"
	contractstelemetry "github.com/gradii/framework/contracts/telemetry"
	"github.com/gradii/framework/database/db"
	databasedriver "github.com/gradii/framework/database/driver"
	"github.com/gradii/framework/database/gorm/relations"
	rowscan "github.com/gradii/framework/database/internal/scan"
	databaseorm "github.com/gradii/framework/database/orm"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/database/utils"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
	"github.com/spf13/cast"
)

type observerRegistry struct {
	mu      sync.RWMutex
	entries []contractsorm.ModelToObserver
}

type OrmBuilder struct {
	config       config.Config
	ctx          context.Context
	grammar      contractsdriver.Grammar
	queryGrammar querybuilder.Grammar
	components   databasedriver.QueryComponents
	connection   *databasedriver.Connection
	log          log.Log
	logger       contractslogger.Logger
	// writer is the connection's writer pool, and tx is the transaction the query runs inside when it
	// is bound to one. A query inside a transaction must run every statement on tx: the pool would
	// execute in auto-commit, so a rollback would roll nothing back and a locking read would take no
	// lock.
	writer            *sql.DB
	tx                *sql.Tx
	txManager         *ormTxManager
	txRecord          *ormTxRecord
	queries           map[string]*OrmBuilder
	modelToObserver   []contractsorm.ModelToObserver
	observerStore     *observerRegistry
	dbConfig          contractsdatabase.Config
	mutex             *sync.Mutex
	telemetryResolver contractstelemetry.Resolver

	// Eloquent\Builder 1:1 state:
	query               *querybuilder.Builder
	model               any
	targetModel         any
	eagerLoad           []eagerLoadEntry
	scopes              []mountedScope
	removedScopes       []string
	scopesApplied       bool
	onDelete            func(query *OrmBuilder, origModel, dest any) (*contractsdb.Result, error)
	pendingAttributes   map[string]any
	afterQueryCallbacks []func(query *OrmBuilder, dest any) error
	onCloneCallbacks    []onCloneEntry

	// Write-path & subquery correlation state:
	owned              bool
	explicitConnection bool
	omit               []string
	withZero           []string
	withoutEvents      bool
	withoutTimestamps  int
	withoutTouch       bool
	ignoringAllTouch   bool
	ignoringTouchTypes []reflect.Type
	existenceAlias     string
	selfJoinCount      int
	selfJoinCounter    *int
	relation           *relationState
}

func NewOrmBuilder(
	ctx context.Context,
	config config.Config,
	dbConfig contractsdatabase.Config,
	writer *sql.DB,
	tx *sql.Tx,
	grammar contractsdriver.Grammar,
	log log.Log,
	modelToObserver []contractsorm.ModelToObserver,
	telemetryResolver contractstelemetry.Resolver,
	supplied ...databasedriver.QueryComponents,
) *OrmBuilder {
	components, initErr := databasedriver.ResolveQueryComponents(nil, contractsdriver.GrammarOptions{Driver: dbConfig.Driver, Prefix: dbConfig.Prefix})
	if len(supplied) > 0 {
		components = supplied[0].WithContext(ctx)
		initErr = components.Validate()
	}
	if initErr != nil {
		// Keep a usable builder to carry the construction error through fluent methods.
		components.Grammar = querybuilder.NewBaseGrammar(dbConfig.Prefix)
		components.Processor = querybuilder.NewProcessor("")
	}
	builder := querybuilder.NewBuilder(components.Grammar, components.Processor)
	builder.SetDriver(dbConfig.Driver)
	builder.SetError(initErr)

	var (
		txManager *ormTxManager
		txRecord  *ormTxRecord
	)
	if tx != nil {
		txManager, txRecord = newOrmTxManager(tx)
	}

	return &OrmBuilder{
		config:            config,
		ctx:               ctx,
		dbConfig:          dbConfig,
		writer:            writer,
		tx:                tx,
		txManager:         txManager,
		txRecord:          txRecord,
		grammar:           grammar,
		queryGrammar:      components.Grammar,
		components:        components,
		log:               log,
		logger:            queryLogger(config, log),
		observerStore:     &observerRegistry{entries: slices.Clone(modelToObserver)},
		mutex:             &sync.Mutex{},
		queries:           make(map[string]*OrmBuilder),
		telemetryResolver: telemetryResolver,
		query:             builder,
	}
}

// queryLogger returns the logger a compiled statement is traced through, so the query log
// (EnableQueryLog / GetQueryLog) captures exactly what the ORM ran. It is nil for the shape a query
// built without a config or a log carries — the one the package's own unit tests construct — in
// which case tracing is a no-op.
func queryLogger(config config.Config, log log.Log) contractslogger.Logger {
	if config == nil || log == nil {
		return nil
	}

	return db.NewLogger(config, log)
}

// trace reports a compiled statement the ORM ran through the connection's logger, with its bindings
// inlined, which is the form the query log captures. It is a no-op when the query carries no logger.
func (r *OrmBuilder) trace(begin *carbon.Carbon, statement string, bindings []any, rowsAffected int64, err error) {
	if r.logger == nil {
		return
	}

	r.logger.Trace(r.ctx, begin, db.Explain(querybuilder.ReplacePlaceholdersForBindings(statement, r.dbConfig.Driver, len(bindings)), bindings...), rowsAffected, err)
}

func BuildQuery(ctx context.Context, config config.Config, connection string, log log.Log, modelToObserver []contractsorm.ModelToObserver, telemetryResolver contractstelemetry.Resolver) (*OrmBuilder, contractsdatabase.Config, error) {
	if connection == "" {
		connection = config.GetString("database.default")
	}
	driverCallback, exist := config.Get(fmt.Sprintf("database.connections.%s.via", connection)).(func() (contractsdriver.Driver, error))
	if !exist {
		return nil, contractsdatabase.Config{}, errors.DatabaseConfigNotFound
	}

	driver, err := driverCallback()
	if err != nil {
		return nil, contractsdatabase.Config{}, err
	}

	pool := driver.Pool()
	if len(pool.Writers) == 0 {
		return nil, contractsdatabase.Config{}, errors.DatabaseConfigNotFound
	}
	// The driver's source name selects its endpoint; ORM policy and model connection selection use
	// the requested logical name. Pool identity stays on the handle instead of leaking into Config.
	dbConfig := pool.Writers[0]
	dbConfig.Connection = connection
	dialect, err := databasedriver.ResolveDialect(driver)
	if err != nil {
		return nil, dbConfig, err
	}
	logger := db.NewLogger(config, log)
	connectionHandle, err := databasedriver.Open(config, logger, pool, connection, telemetryResolver, dialect)
	if err != nil {
		return nil, dbConfig, err
	}
	var writer *sql.DB
	options := contractsdriver.GrammarOptions{Driver: pool.Writers[0].Driver, Prefix: pool.Writers[0].Prefix}
	if connectionHandle != nil {
		writer = connectionHandle.Writer()
	}
	if connectionHandle != nil && connectionHandle.SupportsServerVersion() {
		options.ServerVersion = func() (string, error) { return connectionHandle.ServerVersion(ctx) }
		if versioned, ok := driver.(contractsdriver.DriverWithServerVersion); ok {
			versioned.SetServerVersion(options.ServerVersion)
		}
	}
	components, err := databasedriver.ResolveQueryComponents(dialect, options)
	if err != nil {
		return nil, dbConfig, err
	}
	if connectionHandle != nil && connectionHandle.SupportsServerVersion() {
		components.VersionSource = connectionHandle.ServerVersion
	}
	query := NewOrmBuilder(ctx, config, dbConfig, writer, nil, driver.Grammar(), log, modelToObserver, telemetryResolver, components)
	query.connection = connectionHandle
	return query, dbConfig, nil
}

// ConnectionIsCurrent lets the ORM facade evict a cached query after its logical connection was
// purged through another facade. Queries constructed directly without a managed handle are valid.
func (r *OrmBuilder) ConnectionIsCurrent() bool {
	return r.connection == nil || r.connection.IsCurrent()
}

// DEPRECATED Use BeginTransaction instead.
func (r *OrmBuilder) Begin() (contractsorm.EngineQuery, error) {
	return r.BeginTransaction()
}

func (r *OrmBuilder) BeginTransaction() (contractsorm.EngineQuery, error) {
	if r.InTransaction() {
		manager, parent := r.txManager, r.txRecord
		if manager == nil {
			manager, parent = newOrmTxManager(r.tx)
			r.txManager = manager
			r.txRecord = parent
		}
		ctx := r.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		record, err := manager.begin(ctx, parent, r.queryGrammar, r.dbConfig.Driver)
		if err != nil {
			return nil, err
		}
		child := r.new(r.tx)
		child.txManager = manager
		child.txRecord = record
		return child, nil
	}
	bound := r.bindConnection()
	if err := bound.err(); err != nil {
		return nil, err
	}
	// Discover capabilities before BEGIN leases the only connection in a one-connection pool.
	if _, versioned := bound.components.Dialect.(contractsdriver.DialectWithServerVersion); versioned && bound.components.VersionSource != nil {
		if _, err := bound.components.VersionSource(bound.ctx); err != nil {
			return nil, err
		}
	}

	options, err := databasedriver.TransactionOptions(bound.config, bound.dbConfig.Connection)
	if err != nil {
		return nil, err
	}

	tx, err := bound.writer.BeginTx(bound.ctx, options)
	if err != nil {
		return nil, err
	}

	return bound.new(tx), nil
}

func (r *OrmBuilder) Commit() error {
	if r.tx == nil {
		return errors.OrmQueryTransactionNotStarted
	}
	if r.txManager != nil {
		return r.txManager.commit(r.txRecord)
	}

	return r.tx.Commit()
}

func (r *OrmBuilder) Context() context.Context {
	return r.ctx
}

// SqlTx returns the underlying *sql.Tx bound to this builder when running inside a transaction,
// or nil otherwise.
func (r *OrmBuilder) SqlTx() *sql.Tx {
	if r == nil {
		return nil
	}

	return r.tx
}

// BindSqlTx returns a builder bound to tx on the effective connection without opening a new
// transaction, allowing external subsystems such as database/schema to share a single *sql.Tx.
func (r *OrmBuilder) BindSqlTx(tx *sql.Tx) contractsorm.EngineQuery {
	if tx == nil {
		return r
	}
	bound := r.bindConnection()

	return bound.new(tx)
}

func (r *OrmBuilder) Count() (int64, error) {
	query := r.bindConnection()

	sql, bindings, err := query.compileAggregate("count", nil)
	if err != nil {
		return 0, err
	}

	var count int64
	if err := query.queryScalar(&count, sql, bindings); err != nil {
		return 0, err
	}

	return count, nil
}

// GetCountForPagination returns the count a paginator draws its page from, mirroring Laravel's
// Builder::getCountForPagination and the compiler the raw query carries for it
// (Builder::runPaginationCountQuery).
func (r *OrmBuilder) GetCountForPagination(columns ...string) (int64, error) {
	query := r.bindConnection()

	builder, restore, err := query.compileBuilder(compileModeRawSelect, false)
	if err != nil {
		return 0, err
	}

	columnsAny := make([]any, len(columns))
	for i, column := range columns {
		columnsAny[i] = column
	}

	if builder.State().RawSQLSet {
		rawSQL := strings.TrimRight(strings.TrimSpace(builder.State().RawSQL), ";")
		rawBindings := builder.GetBindings()
		wrapped := builder.NewQuery()
		wrapped.FromRaw("("+rawSQL+") as "+builder.Grammar().Wrap("aggregate_table"), rawBindings)
		builder = wrapped
	}

	sql, bindings := builder.GetCountForPagination(columnsAny...)
	compileErr := builder.Error()
	if restore != nil {
		restore()
	}
	if compileErr != nil {
		return 0, compileErr
	}

	var count int64
	if err := query.queryScalar(&count, sql, bindings); err != nil {
		return 0, err
	}

	return count, nil
}

func (r *OrmBuilder) Create(value any) error {
	origModel := r.model
	query := r.forTarget(value)

	if hasStringColumns(query.query.Selects()) && len(query.omit) > 0 {
		return errors.OrmQuerySelectAndOmitsConflict
	}

	return query.createWith(origModel, value)
}

// --- chunked reads ---------------------------------------------------------------------------

// maxChunkInt is the largest page size a chunked read accepts, the int-range guard the raw query's
// chunk loops apply as well.
var maxChunkInt = int(^uint(0) >> 1)

// Chunk reads the query in offset pages of size rows, mirroring Eloquent's BuildsQueries::chunk:
// the query is given the model's qualified key ascending order when it carries none (Eloquent's
// Builder::enforceOrderBy override; the raw query builder would refuse instead), the caller's
// offset and limit are honoured as the starting point and the ceiling, every page is scanned into
// dest — a non-nil pointer to a slice of models — and callback runs with the 1-based page number
// after the page's model events, where a callback returning errors.DatabaseChunkStopped stops the
// walk cleanly (Laravel's `return false`). The loop continues only while a full page came back.
func (r *OrmBuilder) Chunk(size uint64, dest any, callback func(page int) error) error {
	if size == 0 {
		return nil
	}
	if size > uint64(maxChunkInt) {
		return errors.QueryPaginationOverflow
	}

	query := r.orderedForChunk()

	skip, _ := query.query.OffsetValue()
	remaining, limited := query.query.LimitValue()
	maxStep := maxChunkInt - int(size)

	for page, offset := 1, skip; ; page++ {
		limit := int(size)
		if limited && remaining < limit {
			limit = remaining
		}
		if limit <= 0 {
			return nil
		}

		query.query.Offset(offset).Limit(limit)
		pageScoped := query.bindConnection().applyScopes()

		rows, err := pageScoped.pageInto(dest)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		if limited {
			remaining -= len(rows)
			if remaining < 0 {
				remaining = 0
			}
		}

		if err := pageScoped.retrieved(dest); err != nil {
			return err
		}

		// Every chunked page is its own get() in Eloquent, so after-query callbacks run per page.
		if err := pageScoped.ApplyAfterQueryCallbacks(dest); err != nil {
			return err
		}

		if err := callback(page); err != nil {
			if errors.Is(err, errors.DatabaseChunkStopped) {
				return nil
			}

			return err
		}

		if len(rows) != int(size) {
			return nil
		}
		if offset > maxStep {
			return errors.QueryPaginationOverflow
		}
		offset += int(size)
	}
}

// ChunkById chunks by comparing ids, mirroring BuildsQueries::chunkById: each page is fetched with
// ForPageAfterId — the caller's offset applies to the first page only, the caller's limit caps
// every page size, and a zero-size chunk breaks before any query is issued — and the alias value
// of the page's last row drives the next page's keyset predicate. The column and alias default
// the way the relation overrides resolve them: a many-to-many read walks the related key
// qualified by its table, a through read the related model's qualified key, anything else the
// model's bare key name (Eloquent's Builder::defaultKeyName); column may be (column) or
// (column, alias).
func (r *OrmBuilder) ChunkById(size uint64, dest any, callback func(page int) error, column ...string) error {
	return r.chunkById(size, dest, callback, false, column...)
}

// ChunkByIdDesc is ChunkById in descending order, mirroring BuildsQueries::chunkByIdDesc: each
// page is fetched with ForPageBeforeId.
func (r *OrmBuilder) ChunkByIdDesc(size uint64, dest any, callback func(page int) error, column ...string) error {
	return r.chunkById(size, dest, callback, true, column...)
}

// chunkById is the shared keyset loop behind ChunkById and ChunkByIdDesc, mirroring
// BuildsQueries::orderedChunkById: a caller's offset and limit are honoured (the first page keeps
// the offset, later pages drop it, the limit caps the page size), and the loop continues only
// while a complete page came back. The id of the last row of each page is read under alias and
// drives the next page's keyset predicate.
func (r *OrmBuilder) chunkById(size uint64, dest any, callback func(page int) error, descending bool, column ...string) error {
	if size == 0 {
		return nil
	}
	if size > uint64(maxChunkInt) {
		return errors.QueryPaginationOverflow
	}

	keyColumn, alias := r.chunkByIdColumn(column)

	skip, hasSkip := r.query.OffsetValue()
	remaining, hasLimit := r.query.LimitValue()

	var lastID any

	for page := 1; ; page++ {
		limit := int(size)
		if hasLimit && remaining < limit {
			limit = remaining
		}
		if limit <= 0 {
			return nil
		}

		pageQuery := r.clone()
		if hasSkip && skip > 0 && page > 1 {
			pageQuery.query.Offset(0)
		}
		if descending {
			pageQuery.query.ForPageBeforeId(limit, lastID, keyColumn)
		} else {
			pageQuery.query.ForPageAfterId(limit, lastID, keyColumn)
		}

		pageScoped := pageQuery.bindConnection().applyScopes()

		rows, err := pageScoped.pageInto(dest)
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return nil
		}
		if hasLimit {
			remaining -= len(rows)
			if remaining < 0 {
				remaining = 0
			}
		}

		if err := pageScoped.retrieved(dest); err != nil {
			return err
		}

		// Every chunked page is its own get() in Eloquent, so after-query callbacks run per page.
		if err := pageScoped.ApplyAfterQueryCallbacks(dest); err != nil {
			return err
		}

		if err := callback(page); err != nil {
			if errors.Is(err, errors.DatabaseChunkStopped) {
				return nil
			}

			return err
		}

		lastValue := pageQuery.chunkAliasValue(rows[len(rows)-1], alias)
		if lastValue == nil {
			return errors.DatabaseChunkByIdColumnNotPresent.Args(alias)
		}
		lastID = lastValue

		if len(rows) != int(size) {
			return nil
		}
	}
}

// Each executes callback over every matching model one at a time, reading 1000 rows per statement
// and walking offset pages — the walk BuildsQueries::each, a chunk(1000) wrapper, performs. dest
// is a non-nil pointer to a model and holds the current row when the callback runs; index is the
// model's key within its page, the key Laravel hands each()'s callback.
func (r *OrmBuilder) Each(dest any, callback func(index int) error) error {
	page, model, err := newElementPage(dest)
	if err != nil {
		return err
	}

	return r.Chunk(1000, page.Interface(), func(int) error {
		models := page.Elem()
		for key := 0; key < models.Len(); key++ {
			model.Elem().Set(models.Index(key))

			if err := callback(key); err != nil {
				return err
			}
		}

		return nil
	})
}

// EachById executes callback over every matching model one at a time, walking the keyset like
// BuildsQueries::eachById. dest holds the current row and index is the model's 0-based ordinal
// across the whole iteration — Laravel's ((page-1)*size + key) arithmetic.
func (r *OrmBuilder) EachById(size uint64, dest any, callback func(index int) error, column ...string) error {
	page, model, err := newElementPage(dest)
	if err != nil {
		return err
	}

	return r.chunkById(size, page.Interface(), func(pageNumber int) error {
		models := page.Elem()
		for key := 0; key < models.Len(); key++ {
			model.Elem().Set(models.Index(key))

			if err := callback(((pageNumber - 1) * int(size)) + key); err != nil {
				return err
			}
		}

		return nil
	}, false, column...)
}

// Lazy walks the query in pages of chunkSize (default 1000) and hands every hydrated model to
// callback one at a time through dest (a non-nil pointer to a model), with index counting the
// models seen so far, mirroring BuildsQueries::lazy: the query is given the model's qualified key
// ascending order when it carries none, a chunk size below 1 is refused
// (errors.QueryInvalidChunkSize), and the walk ends once a page comes back shorter than
// chunkSize. Go has no lazy collection, so the walk runs immediately and reports its error; the
// page sequence is the one Laravel's LazyCollection would pull.
func (r *OrmBuilder) Lazy(dest any, callback func(index int) error, chunkSize ...uint64) error {
	size := uint64(1000)
	if len(chunkSize) > 0 {
		size = chunkSize[0]
	}
	if size == 0 || size > uint64(maxChunkInt) {
		return errors.QueryInvalidChunkSize
	}

	query := r.orderedForChunk()

	page, model, err := newElementPage(dest)
	if err != nil {
		return err
	}

	seen := 0
	for pageNumber := 1; ; pageNumber++ {
		query.query.ForPage(pageNumber, int(size))
		pageScoped := query.bindConnection().applyScopes()

		rows, err := pageScoped.pageInto(page.Interface())
		if err != nil {
			return err
		}
		if err := pageScoped.retrieved(page.Interface()); err != nil {
			return err
		}

		// Every lazy page is its own get() in Eloquent, so after-query callbacks run per page.
		if err := pageScoped.ApplyAfterQueryCallbacks(page.Interface()); err != nil {
			return err
		}

		models := page.Elem()
		for key := 0; key < models.Len(); key++ {
			model.Elem().Set(models.Index(key))

			if err := callback(seen); err != nil {
				if errors.Is(err, errors.DatabaseChunkStopped) {
					return nil
				}

				return err
			}
			seen++
		}

		if len(rows) < int(size) {
			return nil
		}
	}
}

// LazyById is Lazy with chunkById's keyset, mirroring BuildsQueries::lazyById: each page is
// fetched with ForPageAfterId using the last model's id as the keyset, with the same column/alias
// defaults ChunkById resolves.
func (r *OrmBuilder) LazyById(chunkSize uint64, dest any, callback func(index int) error, column ...string) error {
	return r.lazyById(chunkSize, dest, callback, false, column...)
}

// LazyByIdDesc is LazyById in descending order, mirroring BuildsQueries::lazyByIdDesc: each page
// is fetched with ForPageBeforeId.
func (r *OrmBuilder) LazyByIdDesc(chunkSize uint64, dest any, callback func(index int) error, column ...string) error {
	return r.lazyById(chunkSize, dest, callback, true, column...)
}

// lazyById is the shared keyset walk behind LazyById and LazyByIdDesc, mirroring
// BuildsQueries::orderedLazyById: every model of a page is handed to the callback, the walk ends
// after a page that came back short of chunkSize, and the next keyset is read from the last row
// only when a full page came back — exactly where Laravel reads it. A chunk size below 1 is
// refused (errors.QueryInvalidChunkSize), mirroring orderedLazyById's InvalidArgumentException.
func (r *OrmBuilder) lazyById(size uint64, dest any, callback func(index int) error, descending bool, column ...string) error {
	if size == 0 || size > uint64(maxChunkInt) {
		return errors.QueryInvalidChunkSize
	}

	keyColumn, alias := r.chunkByIdColumn(column)

	page, model, err := newElementPage(dest)
	if err != nil {
		return err
	}

	var lastID any
	seen := 0

	for {
		pageQuery := r.clone()
		if descending {
			pageQuery.query.ForPageBeforeId(int(size), lastID, keyColumn)
		} else {
			pageQuery.query.ForPageAfterId(int(size), lastID, keyColumn)
		}

		pageScoped := pageQuery.bindConnection().applyScopes()

		rows, err := pageScoped.pageInto(page.Interface())
		if err != nil {
			return err
		}
		if err := pageScoped.retrieved(page.Interface()); err != nil {
			return err
		}

		// Every lazy page is its own get() in Eloquent, so after-query callbacks run per page.
		if err := pageScoped.ApplyAfterQueryCallbacks(page.Interface()); err != nil {
			return err
		}

		models := page.Elem()
		for key := 0; key < models.Len(); key++ {
			model.Elem().Set(models.Index(key))

			if err := callback(seen); err != nil {
				if errors.Is(err, errors.DatabaseChunkStopped) {
					return nil
				}

				return err
			}
			seen++
		}

		if len(rows) < int(size) {
			return nil
		}

		lastValue := pageQuery.chunkAliasValue(rows[len(rows)-1], alias)
		if lastValue == nil {
			return errors.DatabaseChunkByIdColumnNotPresent.Args(alias)
		}
		lastID = lastValue
	}
}

// orderedForChunk returns the query with Eloquent's enforced order for chunk()/lazy(): the
// Eloquent builder's override adds "order by <qualified key> asc" when the query carries no order
// at all, where the raw query builder refuses to chunk. A query with no model keeps the raw
// behaviour and reports QueryOrderRequired when its first page compiles.
func (r *OrmBuilder) orderedForChunk() *OrmBuilder {
	if len(r.query.State().Orders) > 0 || len(r.query.State().UnionOrders) > 0 {
		return r
	}
	if r.err() != nil {
		return r
	}

	column := r.qualifiedPrimaryKeyColumn()
	if column == "" {
		return r.cloneInternal().withError(errors.QueryOrderRequired).(*OrmBuilder)
	}

	grammar := r.queryGrammar
	if !r.InTransaction() {
		grammar = r.bindConnection().queryGrammar
	}
	r.query.OrderByRaw(grammar.Wrap(column)+" asc", nil)

	return r
}

// chunkByIdColumn resolves the column and alias a chunkById-family call walks the keyset with,
// mirroring BuildsQueries::orderedChunkById and the relation overrides: a caller-supplied column
// is used verbatim, and a caller-supplied alias always wins. Without an alias the caller's column
// is read back under the column itself on the plain builder (`$alias ??= $column`, qualifier and
// all), while a many-to-many read and a through read read it back under the related model's key
// name — the alias their overrides default even when a column is passed
// (BelongsToMany::orderedChunkById's `$alias ??= $this->getRelatedKeyName()`,
// HasOneOrManyThrough::chunkById's `$alias ??= $this->getRelated()->getKeyName()`). With no caller
// column the column defaults the way the relation overrides resolve theirs: a many-to-many read
// walks the related key qualified by its table, a through read the related model's qualified key,
// and anything else the model's bare key name (Eloquent's Builder::defaultKeyName); a query with
// no model falls back to Query\Builder's "id".
func (r *OrmBuilder) chunkByIdColumn(column []string) (string, string) {
	keyColumn := ""
	if len(column) > 0 {
		keyColumn = column[0]
	}

	callerColumn := keyColumn != ""

	if keyColumn == "" {
		switch {
		case r.pivotRead() != nil:
			keyColumn = r.pivotRead().relatedTable + "." + r.pivotRead().relatedKey
		case r.throughRead() != nil:
			keyColumn = r.qualifiedPrimaryKeyColumn()
		default:
			if model := r.parentModel(); model != nil {
				if schema, err := parseSchemaWithTable(model, r.declaredTable()); err == nil && len(schema.PrimaryFields) > 0 {
					keyColumn = schema.PrimaryFields[0].DBName
				}
			}
		}
		if keyColumn == "" {
			keyColumn = "id"
		}
	}

	alias := ""
	switch {
	case len(column) > 1 && column[1] != "":
		alias = column[1]
	case !callerColumn:
		alias = unqualifyColumn(keyColumn)
	case r.pivotRead() != nil:
		alias = r.pivotRead().relatedKey
	case r.throughRead() != nil:
		alias = unqualifyColumn(r.qualifiedPrimaryKeyColumn())
		if alias == "" {
			alias = "id"
		}
	default:
		alias = keyColumn
	}

	return keyColumn, alias
}

// unqualifyColumn strips a "table." (or "column as alias") qualifier off a column name, deriving
// the bare key name a chunkById-family keyset alias defaults to.
func unqualifyColumn(column string) string {
	separator := "."
	if strings.Contains(strings.ToLower(column), " as ") {
		separator = " as "
	}

	if index := strings.LastIndex(strings.ToLower(column), separator); index != -1 {
		return column[index+len(separator):]
	}

	return column
}

// chunkAliasValue reads the keyset alias off a page's last row map the way Laravel reads it with
// data_get($model, $alias) on the hydrated model: a many-to-many read has already migrated every
// pivot_-prefixed attribute off that model (BelongsToMany::hydratePivotRelation and its
// migratePivotAttributes, which unset them), so a pivot_-prefixed alias is not present even when
// the statement selected it — Laravel's chunkById/lazyById then aborts naming the alias. Every
// other alias is read from the row as scanned.
func (r *OrmBuilder) chunkAliasValue(row map[string]any, alias string) any {
	if r.pivotRead() != nil && strings.HasPrefix(alias, "pivot_") {
		return nil
	}

	return row[alias]
}

// applyPivotReadSelect rewrites a many-to-many relation read's select list the way
// BelongsToMany::shouldSelect installs it for get()/first()/sole()/find()/cursor() and — through
// prepareQueryBuilder — for chunk()/each()/lazy(): with no selection of the caller's own the
// related table's columns come first, and every pivot key follows aliased pivot_<column> —
// foreign pivot key, related pivot key, the morph type on a polymorphic relation
// (MorphToMany::aliasedPivotColumns), then the related model's declared Pivot-struct columns,
// Laravel's withPivot list, extended by the object layer's call-time WithPivot list (cfg.withPivotColumns) — so the joined pivot row cannot overwrite the related model's own
// columns on hydration, and the aliases are what hydratePivotRow migrates into the Pivot struct.
// (Oracle, illuminate/database v12.55.1, executed against sqlite: `$user->friends()->get()`
// selects `"users".*, "friends"."user_id" as "pivot_user_id", "friends"."friend_id" as
// "pivot_friend_id"`; a withPivot('friend_level_id') adds
// `"friends"."friend_level_id" as "pivot_friend_level_id"`; first(['email']) selects
// `"email", aliases`; `$post->tags()->get()` interleaves the morph type —
// `"taggables"."taggable_id" as "pivot_taggable_id", "taggables"."tag_id" as "pivot_tag_id",
// "taggables"."taggable_type" as "pivot_taggable_type", "taggables"."taxonomy" as
// "pivot_taxonomy"`.)
//
// A caller's own column list — get($columns)/first([$columns]) — keeps its columns and still gains
// the aliases, the addSelect of Laravel's get() path; the builder-forwarded reads (value, pluck,
// exists) drop them through withoutPivotReadSelect, the way those calls bypass shouldSelect.
func (r *OrmBuilder) applyPivotReadSelect(builder *querybuilder.Builder) {
	cfg := r.pivotRead()
	if cfg == nil {
		return
	}

	if len(builder.Selects()) == 0 {
		builder.SelectRaw(r.ident(cfg.relatedTable, "*"), nil)
	}

	columns := []string{cfg.foreignPivotKey, cfg.relatedPivotKey, cfg.morphTypeColumn}
	if cfg.plan != nil {
		columns = append(columns, cfg.plan.extraColumns...)
	}
	columns = append(columns, cfg.withPivotColumns...)

	seen := make(map[string]bool, len(columns))
	for _, column := range columns {
		if column == "" || seen[column] {
			continue
		}
		seen[column] = true

		builder.SelectRaw(r.ident(cfg.pivotTable, column)+" as "+r.ident("pivot_"+column), nil)
	}
}

// compileChunkSelect renders one page of a chunked read: the plain select plus the pivot and
// through alias lists, the way prepareQueryBuilder adds them for get()/chunk().
func (r *OrmBuilder) compileChunkSelect() (string, []any, error) {
	return r.compileSelect()
}

// pageInto executes one compiled page and scans its models into dest, returning the page's rows
// as column-keyed maps — the form the keyset alias is read from — so the loop can size the page
// and pick its last id. dest must be a non-nil pointer to a slice of models (structs or struct
// pointers); it is reset to the page.
func (r *OrmBuilder) pageInto(dest any) ([]map[string]any, error) {
	destValue := reflect.ValueOf(dest)
	if !destValue.IsValid() || destValue.Kind() != reflect.Pointer || destValue.IsNil() {
		return nil, errors.DatabaseUnsupportedType.Args(fmt.Sprintf("%T", dest), "non-nil pointer to a slice")
	}

	target := reflect.Indirect(destValue)
	if target.Kind() != reflect.Slice {
		return nil, errors.DatabaseUnsupportedType.Args(fmt.Sprintf("%T", dest), "non-nil pointer to a slice")
	}

	elementType := target.Type().Elem()
	if elementType.Kind() != reflect.Struct && (elementType.Kind() != reflect.Pointer || elementType.Elem().Kind() != reflect.Struct) {
		return nil, errors.DatabaseUnsupportedType.Args(fmt.Sprintf("%T", dest), "pointer to a slice of models")
	}

	statement, bindings, err := r.compileChunkSelect()
	if err != nil {
		return nil, err
	}

	rows, err := r.queryRows(statement, bindings)
	if err != nil {
		return nil, err
	}
	defer errors.Ignore(rows.Close)

	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	items := make([]map[string]any, 0, 8)
	page := reflect.MakeSlice(target.Type(), 0, 0)

	for rows.Next() {
		row, rowErr := scanRowMap(rows, columns)
		if rowErr != nil {
			return nil, rowErr
		}
		items = append(items, row)

		if elementType.Kind() == reflect.Pointer {
			element := reflect.New(elementType.Elem())
			if err := r.scanRow(row, element.Interface()); err != nil {
				return nil, err
			}
			if err := r.hydratePivotRow(row, element); err != nil {
				return nil, err
			}

			page = reflect.Append(page, element)

			continue
		}

		element := reflect.New(elementType).Elem()
		if err := r.scanRow(row, element.Addr().Interface()); err != nil {
			return nil, err
		}
		if err := r.hydratePivotRow(row, element); err != nil {
			return nil, err
		}

		page = reflect.Append(page, element)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	destValue.Elem().Set(page)

	return items, nil
}

// newElementPage validates an element-walk destination — a non-nil pointer to a model — and
// returns a pointer to a fresh slice of that model type plus the destination itself, so a page
// can be scanned into the slice and each model copied into dest before its callback runs.
func newElementPage(dest any) (reflect.Value, reflect.Value, error) {
	target := reflect.ValueOf(dest)
	if !target.IsValid() || target.Kind() != reflect.Pointer || target.IsNil() || target.Elem().Kind() != reflect.Struct {
		return reflect.Value{}, reflect.Value{}, errors.DatabaseUnsupportedType.Args(fmt.Sprintf("%T", dest), "non-nil pointer to a model")
	}

	return reflect.New(reflect.SliceOf(target.Elem().Type())), target, nil
}

func (r *OrmBuilder) Cursor() chan contractsdb.Row {
	scoped := r.cloneInternal().bindConnection().applyScopes()

	cursorChan := make(chan contractsdb.Row)
	go func() {
		var err error

		defer func() {
			if err != nil {
				cursorChan <- &Row{query: scoped, err: err}
			}

			close(cursorChan)
		}()

		statement, bindings, compileErr := scoped.compileSelect()
		if compileErr != nil {
			err = compileErr

			return
		}

		rows, queryErr := scoped.queryRows(statement, bindings)
		if queryErr != nil {
			err = queryErr

			return
		}
		defer errors.Ignore(rows.Close)

		columns, columnsErr := rows.Columns()
		if columnsErr != nil {
			err = columnsErr

			return
		}

		for rows.Next() {
			// Each row is read as it arrives so a large result set is streamed rather than held.
			row, rowErr := scanRowMap(rows, columns)
			if rowErr != nil {
				err = rowErr

				return
			}

			cursorChan <- &Row{query: scoped, row: row}
		}

		err = rows.Err()
	}()
	return cursorChan
}

func (r *OrmBuilder) DB() (*sql.DB, error) {
	if !r.InTransaction() {
		query, err := r.effectiveConnectionBuilder()
		if err != nil {
			return nil, err
		}

		return query.writer, nil
	}

	return r.writer, nil
}

func normalizeDeleteDests(dests []any) (dest any, targetModel any, err error) {
	if len(dests) == 0 {
		return nil, nil, nil
	}
	var firstType reflect.Type
	for i, d := range dests {
		if d == nil || isTypedNil(d) {
			return nil, nil, errors.OrmQueryInvalidModel.Args("nil")
		}
		m, mErr := modelToStruct(d)
		if mErr != nil {
			return nil, nil, mErr
		}
		if m == nil {
			return nil, nil, errors.OrmQueryInvalidModel.Args("nil")
		}
		ind := reflect.Indirect(reflect.ValueOf(m))
		if !ind.IsValid() || ind.Kind() != reflect.Struct {
			return nil, nil, errors.OrmQueryInvalidModel.Args(fmt.Sprintf("%T", d))
		}
		elemType := ind.Type()
		if i == 0 {
			firstType = elemType
		} else if elemType != firstType {
			return nil, nil, errors.OrmQueryInvalidModel.Args(elemType.String())
		}
	}
	if len(dests) == 1 {
		return dests[0], dests[0], nil
	}

	return dests, dests[0], nil
}

func (r *OrmBuilder) Delete(dests ...any) (*contractsdb.Result, error) {
	dest, targetModel, err := normalizeDeleteDests(dests)
	if err != nil {
		return nil, err
	}

	var (
		origModel = r.model
		query     *OrmBuilder
	)

	if targetModel != nil {
		query = r.forTarget(targetModel)
	} else {
		query = r.bindConnection()
	}

	if query.onDelete == nil || len(dests) > 0 {
		if err := query.ensureDeleteWhere(origModel, dest, len(dests) > 0); err != nil {
			return nil, err
		}
	}

	for _, d := range dests {
		if err := query.deletingWith(origModel, d); err != nil {
			return nil, err
		}
		if query.hasPrimaryKey(d) {
			if err := query.touchOwners(d); err != nil {
				return nil, err
			}
		}
	}

	res, err := query.deleteOrSoftDelete(origModel, dest)
	if err != nil {
		return nil, err
	}

	for _, d := range dests {
		if err := query.deletedWith(origModel, d); err != nil {
			return nil, err
		}
	}

	return res, nil
}

// Destroy retrieves the models matching the given primary keys and deletes each hydrated model
// individually so per-model retrieved, deleting, and deleted events fire, mirroring Eloquent's
// Model::destroy (Eloquent/Model.php:1447-1477).
func (r *OrmBuilder) Destroy(ids ...any) (int64, error) {
	if err := r.err(); err != nil {
		return 0, err
	}

	flatIDs := flattenDestroyIDs(ids)
	if len(flatIDs) == 0 {
		return 0, nil
	}

	modelPtr, err := modelToStruct(r.parentModel())
	if err != nil {
		return 0, err
	}

	schema, err := parseSchemaWithTable(modelPtr, r.declaredTable())
	if err != nil {
		return 0, err
	}
	if len(schema.PrimaryFields) == 0 {
		return 0, errors.OrmQueryPrimaryKeyNotFound.Args(schema.Name)
	}

	structType := reflect.TypeOf(modelPtr).Elem()
	slicePtr := reflect.New(reflect.SliceOf(structType))

	keyCol := schema.PrimaryFields[0].DBName
	readQuery := r.cloneInternal()
	if err := readQuery.WhereIn(keyCol, flatIDs).Get(slicePtr.Interface()); err != nil {
		return 0, err
	}

	bound := r.bindConnection()
	if err := bound.err(); err != nil {
		return 0, err
	}

	slice := slicePtr.Elem()
	declared := stripTableAlias(bound.declaredTable())
	exprSource := bound.query.TableSource()
	isExprTable := querybuilder.IsExpression(exprSource)
	var count int64
	for i := 0; i < slice.Len(); i++ {
		elemPtr := slice.Index(i).Addr().Interface()
		delQuery := bound.fresh()
		if isExprTable {
			delQuery.Table(exprSource)
		} else if declared != "" {
			delQuery.Table(declared)
		}
		delQuery.withoutEvents = bound.withoutEvents
		delQuery.withoutTimestamps = bound.withoutTimestamps
		delQuery.withoutTouch = bound.withoutTouch
		delQuery.explicitConnection = bound.explicitConnection
		if _, err := delQuery.Delete(elemPtr); err != nil {
			return count, err
		}
		count++
	}

	return count, nil
}

func flattenDestroyIDs(ids []any) []any {
	var out []any
	for _, item := range ids {
		if item == nil {
			continue
		}
		if !isBinaryKey(item) {
			rv := reflect.ValueOf(item)
			if !isColumnType(rv.Type()) && (rv.Kind() == reflect.Slice || rv.Kind() == reflect.Array) {
				for i := 0; i < rv.Len(); i++ {
					out = append(out, flattenDestroyIDs([]any{rv.Index(i).Interface()})...)
				}
				continue
			}
		}
		if norm := normalizeBinaryKeyValue(item); norm != nil {
			out = append(out, norm)
		}
	}

	return out
}

func (r *OrmBuilder) Distinct(columns ...string) contractsorm.EngineQuery {
	cols := make([]any, len(columns))
	for i, column := range columns {
		cols[i] = column
	}
	r.query.Distinct(cols...)

	return r
}

func (r *OrmBuilder) Driver() string {
	if !r.InTransaction() {
		return r.bindConnection().dbConfig.Driver
	}

	return r.dbConfig.Driver
}

// Exec runs a statement the caller wrote. The statement is passed through untouched apart from the
// dialect's placeholder style, so a caller can use it for DDL and for anything the builder does not
// cover.
func (r *OrmBuilder) Exec(statement string, values ...any) (*contractsdb.Result, error) {
	query := r.bindConnection()

	return query.execStatement(statement, values)
}

func (r *OrmBuilder) Exists() (bool, error) {
	query := r.bindConnection()

	statement, bindings, err := query.compileExists()
	if err != nil {
		return false, err
	}

	rows, err := query.queryRows(statement, bindings)
	if err != nil {
		return false, err
	}
	defer errors.Ignore(rows.Close)

	if !rows.Next() {
		return false, rows.Err()
	}
	if query.query.State().RawSQLSet {
		return true, nil
	}

	var exists bool
	if err := rows.Scan(&exists); err != nil {
		return false, err
	}

	return exists, nil
}

func (r *OrmBuilder) allowsEmptyStringFindKey(dest any, conds []any) bool {
	return len(conds) == 1 && conds[0] == "" && !isSlicePointer(dest) && r.qualifiedPrimaryKeyColumnFor(dest) != ""
}

func (r *OrmBuilder) modelNotFoundNoIdsError(dest any) error {
	mName := modelName(r.resolveModel(dest))
	if mName != "" && mName != "<nil>" {
		return errors.OrmModelNotFoundNoIds.Args(mName)
	}

	return errors.OrmRecordNotFound
}

func (r *OrmBuilder) Find(dest any, conds ...any) error {
	if len(conds) == 1 && isSlice(conds[0]) && !isBinaryKey(conds[0]) && isSlicePointer(dest) {
		keys, _ := r.keyValues(conds[0])

		return r.FindMany(dest, keys)
	}

	if !r.allowsEmptyStringFindKey(dest, conds) {
		if err := filterFindConditions(conds...); err != nil {
			return err
		}
	}

	origModel := r.model
	if len(conds) > 0 {
		r.withFindConditionsFor(dest, conds)
		if isScalarFindKey(conds) && !isSlicePointer(dest) {
			r.query.Limit(1)
		}
	}

	scoped := r.forTarget(dest).applyScopes()

	statement, bindings, err := scoped.compileSelect()
	if err != nil {
		return err
	}

	return scoped.execFindWith(origModel, dest, statement, bindings)
}

func (r *OrmBuilder) FindFound(dest any, conds ...any) (bool, error) {
	if len(conds) == 1 && isSlice(conds[0]) && !isBinaryKey(conds[0]) && isSlicePointer(dest) {
		keys, _ := r.keyValues(conds[0])
		if err := r.FindMany(dest, keys); err != nil {
			return false, err
		}
		rv := reflect.ValueOf(dest)
		return rv.IsValid() && rv.Kind() == reflect.Pointer && !rv.IsNil() && rv.Elem().Len() > 0, nil
	}

	if !r.allowsEmptyStringFindKey(dest, conds) {
		if err := filterFindConditions(conds...); err != nil {
			return false, err
		}
	}

	origModel := r.model
	if len(conds) > 0 {
		r.withFindConditionsFor(dest, conds)
		if isScalarFindKey(conds) && !isSlicePointer(dest) {
			r.query.Limit(1)
		}
	}

	scoped := r.forTarget(dest).applyScopes()

	statement, bindings, err := scoped.compileSelect()
	if err != nil {
		return false, err
	}

	rows, err := scoped.queryRows(statement, bindings)
	if err != nil {
		return false, err
	}
	defer errors.Ignore(rows.Close)

	count, err := scoped.scanRows(rows, dest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}

	errors.Ignore(rows.Close)

	if count == 0 {
		return false, nil
	}

	if err := scoped.retrievedWith(origModel, dest); err != nil {
		return true, err
	}

	return true, scoped.ApplyAfterQueryCallbacks(dest)
}

func (r *OrmBuilder) execFindWith(origModel, dest any, statement string, bindings []any) error {
	rows, err := r.queryRows(statement, bindings)
	if err != nil {
		return err
	}
	defer errors.Ignore(rows.Close)

	count, err := r.scanRows(rows, dest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	errors.Ignore(rows.Close)

	if count == 0 && !isSlice(dest) {
		return nil
	}
	if err := r.retrievedWith(origModel, dest); err != nil {
		return err
	}

	return r.ApplyAfterQueryCallbacks(dest)
}

func (r *OrmBuilder) withFindConditions(conds []any) *OrmBuilder {
	return r.withFindConditionsFor(nil, conds)
}

func (r *OrmBuilder) withFindConditionsFor(dest any, conds []any) *OrmBuilder {
	if len(conds) == 0 {
		return r
	}

	add := func(column string, args []any) *OrmBuilder {
		applyWhereShape(r.query, column, args, core.BooleanAnd, false)

		return r
	}

	if column, ok := conds[0].(string); ok && len(conds) > 1 {
		return add(column, conds[1:])
	}

	keys, isList := r.keyValues(conds[0])
	column := r.qualifiedPrimaryKeyColumnFor(dest)
	if column == "" {
		return r.withError(errors.OrmQueryPrimaryKeyNotFound.Args(modelName(r.resolveModel(dest)))).(*OrmBuilder)
	}

	if isList {
		return add(column, []any{keys})
	}

	var key any
	if len(keys) == 1 {
		key = keys[0]
	}
	r.query.Where(column, "=", key)

	return r
}

// isScalarFindKey reports whether Find's conditions address a single primary key — a lone scalar,
// string key, binary key, or model struct — so Find applies Eloquent's single-row limit(1).
func isScalarFindKey(conds []any) bool {
	if len(conds) != 1 || conds[0] == nil {
		return false
	}
	if isBinaryKey(conds[0]) {
		return true
	}

	switch reflect.Indirect(reflect.ValueOf(conds[0])).Kind() {
	case reflect.Slice, reflect.Array, reflect.Map:
		return false
	}

	return true
}

// FindOrFail retrieves the first row matching the given conditions, or, when the only condition is
// a slice of primary keys and dest points to a slice, every row whose key is in the list.
//
// The key-list form mirrors the findOrFail Laravel gives a through relation
// (HasOneOrManyThrough::findOrFail): the ids run through findMany's whereKey IN read, and when the
// rows found fall short of the unique ids requested the error names the related model and every
// requested id — "No query results for model [Model] 1, 2", the message ModelNotFoundException
// carries — wrapping errors.OrmRecordNotFound so callers matching the sentinel keep working (oracle:
// findOrFail([1, 2]) with post 1 present prints "No query results for model [HasManyThroughTestPost]
// 1, 2" — the whole request, not the difference — and findOrFail([]) returns an empty collection).
// An empty list reads nothing and reports no error.
//
// The single-condition form is unchanged: a miss reports the bare errors.OrmRecordNotFound.
func (r *OrmBuilder) FindOrFail(dest any, conds ...any) error {
	if len(conds) == 1 && isSlice(conds[0]) && !isBinaryKey(conds[0]) && isSlicePointer(dest) {
		return r.findOrFailKeyList(dest, conds[0])
	}

	if !r.allowsEmptyStringFindKey(dest, conds) {
		if err := filterFindConditions(conds...); err != nil {
			return err
		}
	}

	origModel := r.model
	if len(conds) > 0 {
		r.withFindConditionsFor(dest, conds)
		if isScalarFindKey(conds) && !isSlicePointer(dest) {
			r.query.Limit(1)
		}
	}

	scoped := r.forTarget(dest).applyScopes()

	statement, bindings, err := scoped.compileSelect()
	if err != nil {
		return err
	}

	rows, err := scoped.queryRows(statement, bindings)
	if err != nil {
		return err
	}
	defer errors.Ignore(rows.Close)

	count, err := scoped.scanRows(rows, dest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	errors.Ignore(rows.Close)

	if count == 0 {
		if len(conds) == 1 && isScalarFindKey(conds) && !isSlicePointer(dest) {
			if mName := modelName(scoped.resolveModel(dest)); mName != "" && mName != "<nil>" {
				keys, _ := scoped.keyValues(conds[0])
				return errors.OrmModelNotFound.Args(mName, keyListString(keys))
			}
		}

		return scoped.modelNotFoundNoIdsError(dest)
	}

	if err := scoped.retrievedWith(origModel, dest); err != nil {
		return err
	}

	return scoped.ApplyAfterQueryCallbacks(dest)
}

func (r *OrmBuilder) FindOr(dest any, id any, callback func() error) error {
	if isSlice(id) && !isBinaryKey(id) && isSlicePointer(dest) {
		return r.findOrKeyList(dest, id, callback)
	}

	if !r.allowsEmptyStringFindKey(dest, []any{id}) {
		if err := filterFindConditions(id); err != nil {
			return err
		}
	}

	origModel := r.model
	r.withFindConditionsFor(dest, []any{id})
	r.query.Limit(1)

	scoped := r.forTarget(dest).applyScopes()

	statement, bindings, err := scoped.compileSelect()
	if err != nil {
		return err
	}

	rows, err := scoped.queryRows(statement, bindings)
	if err != nil {
		return err
	}
	defer errors.Ignore(rows.Close)

	count, err := scoped.scanRows(rows, dest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	errors.Ignore(rows.Close)

	if count == 0 {
		return callback()
	}

	if err := scoped.retrievedWith(origModel, dest); err != nil {
		return err
	}

	return scoped.ApplyAfterQueryCallbacks(dest)
}

// findOrFailKeyList implements the key-list half of FindOrFail: every unique key must resolve.
func (r *OrmBuilder) findOrFailKeyList(dest any, id any) error {
	keys, _ := r.keyValues(id)

	found, missing, err := r.readKeyListWithMissing(dest, keys)
	if err != nil {
		return err
	}
	if found {
		return nil
	}

	// HasOneOrManyThrough::findOrFail reports the full requested key list, whereas
	// Eloquent\Builder::findOrFail reports array_diff($id, $result->modelKeys()).
	reportedKeys := missing
	if r.throughRead() != nil || len(reportedKeys) == 0 {
		reportedKeys = keys
	}

	if mName := modelName(r.resolveModel(dest)); mName != "" && mName != "<nil>" {
		return errors.OrmModelNotFound.Args(mName, keyListString(reportedKeys))
	}

	return errors.OrmRecordNotFound
}

// findOrKeyList implements the key-list half of FindOr: a short result is answered by the callback.
func (r *OrmBuilder) findOrKeyList(dest any, id any, callback func() error) error {
	keys, _ := r.keyValues(id)

	found, _, err := r.readKeyListWithMissing(dest, keys)
	if err != nil {
		return err
	}
	if found {
		return nil
	}

	return callback()
}

func (r *OrmBuilder) readKeyListWithMissing(dest any, keys []any) (bool, []any, error) {
	if len(keys) == 0 {
		return true, nil, nil
	}

	origModel := r.model
	keyed := r.whereKeyFor(dest, keys, false)
	listQuery, ok := keyed.(*OrmBuilder)
	if !ok {
		return false, nil, errors.OrmQueryInvalidModel.Args(fmt.Sprintf("%T", keyed))
	}

	scoped := listQuery.forTarget(dest).applyScopes()

	statement, bindings, err := scoped.compileSelect()
	if err != nil {
		return false, nil, err
	}

	rows, err := scoped.queryRows(statement, bindings)
	if err != nil {
		return false, nil, err
	}
	defer errors.Ignore(rows.Close)

	found := reflect.New(reflect.TypeOf(dest).Elem())
	count, err := scoped.scanRows(rows, found.Interface())
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, nil, err
	}

	errors.Ignore(rows.Close)

	if count != uniqueKeyCount(keys) {
		_, foundKeys := scoped.modelKey(found.Interface())
		foundSet := make(map[string]struct{}, len(foundKeys))
		for _, fk := range foundKeys {
			foundSet[fmt.Sprint(fk)] = struct{}{}
		}
		seen := make(map[string]struct{}, len(keys))
		var missing []any
		for _, key := range keys {
			ks := fmt.Sprint(key)
			if _, dup := seen[ks]; dup {
				continue
			}
			seen[ks] = struct{}{}
			if _, okFound := foundSet[ks]; !okFound {
				missing = append(missing, key)
			}
		}

		return false, missing, nil
	}

	reflect.ValueOf(dest).Elem().Set(found.Elem())

	if err := scoped.retrievedWith(origModel, dest); err != nil {
		return true, nil, err
	}

	return true, nil, scoped.ApplyAfterQueryCallbacks(dest)
}

// uniqueKeyCount counts the requested keys the way Laravel's array_unique does: duplicate ids add
// nothing to the count a complete read must reach.
func uniqueKeyCount(keys []any) int {
	seen := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		seen[fmt.Sprint(key)] = struct{}{}
	}

	return len(seen)
}

// keyListString joins the requested keys for the not-found message, Laravel's implode(', ', $ids).
func keyListString(keys []any) string {
	list := make([]string, len(keys))
	for index, key := range keys {
		list[index] = fmt.Sprint(key)
	}

	return strings.Join(list, ", ")
}

// isSlicePointer reports whether v is a non-nil pointer to a slice: the destination shape the
// FindOr/FindOrFail key-list forms read a collection into.
func isSlicePointer(v any) bool {
	if v == nil {
		return false
	}

	reflected := reflect.ValueOf(v)

	return reflected.Kind() == reflect.Pointer && !reflected.IsNil() && reflected.Elem().Kind() == reflect.Slice
}

func (r *OrmBuilder) First(dest any) error {
	_, err := r.firstRow(dest)

	return err
}

// firstRow runs the query as a single-row read, reporting whether a row was found and firing the
// retrieved hook when it was. A statement that matched nothing is not an error: First reads it as an
// empty destination, while the callers that care ask for the flag.
func (r *OrmBuilder) firstRow(dest any) (bool, error) {
	origModel := r.model
	r.query.Limit(1)

	scoped := r.forTarget(dest).applyScopes()

	statement, bindings, err := scoped.compileSelect()
	if err != nil {
		return false, err
	}

	rows, err := scoped.queryRows(statement, bindings)
	if err != nil {
		return false, err
	}
	defer errors.Ignore(rows.Close)

	count, err := scoped.scanRows(rows, dest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}

	errors.Ignore(rows.Close)

	if count == 0 {
		return false, nil
	}

	if err := scoped.retrievedWith(origModel, dest); err != nil {
		return true, err
	}

	if err := scoped.ApplyAfterQueryCallbacks(dest); err != nil {
		return true, err
	}

	return true, nil
}

func (r *OrmBuilder) FirstOr(dest any, callback func() error) error {
	found, err := r.firstRow(dest)
	if err != nil {
		return err
	}
	if !found {
		return callback()
	}

	return nil
}

func (r *OrmBuilder) FirstOrCreate(dest any, conds ...any) error {
	query := r.withZeroFor(conds...)
	_, err := query.firstOrCreateWithCreated(dest, conds...)

	return err
}

func (r *OrmBuilder) FirstOrFail(dest any) error {
	found, err := r.firstRow(dest)
	if err != nil {
		return err
	}
	if !found {
		return r.modelNotFoundNoIdsError(dest)
	}

	return nil
}

// ValueOrFail retrieves a single column of the first row into dest, mirroring Laravel's
// Builder::valueOrFail: the read Value makes, firstOrFail([$column]) read back by the column's
// bare name, except that a miss reports the model-not-found error naming the model instead of
// leaving dest untouched (oracle: the found read is `select "name" from "users" limit 1`; a
// miss over whereKey('bar') throws ModelNotFoundException "No query results for model [Model].").
func (r *OrmBuilder) ValueOrFail(column string, dest any) error {
	destValue := reflect.ValueOf(dest)
	if destValue.Kind() != reflect.Pointer || destValue.IsNil() {
		return errors.DatabaseUnsupportedType.Args(reflect.TypeOf(dest).String(), "pointer")
	}

	scoped, statement, bindings, err := r.compileSingleColumnFirst(column)
	if err != nil {
		return err
	}

	// firstOrFail answers a read that matched nothing with ModelNotFoundException, whose id-less
	// message names the model and no ids — "No query results for model [Model]." — rendered by
	// errors.OrmModelNotFoundNoIds, which wraps OrmRecordNotFound. A row whose kept select list no
	// longer carries the column reads as null — the same answer value() gives (oracle: scope
	// selectRaw('name') + valueOrFail('email') runs `select name from "users" limit 1` and returns
	// null, no exception) — so dest is left alone and no error is reported.
	if err := scoped.queryColumnValue(dest, column, statement, bindings); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return r.modelNotFoundNoIdsError(nil)
		}

		return err
	}

	return nil
}

// FirstOrNew looks a model up and, finding none, prepares one instead of storing it: the destination
// is filled from the query's own equalities, from the attributes and from the query's pending
// attributes (WithAttributes), the pending ones merging underneath the way newModelInstance()
// merges them, and nothing is written. Mirrors Eloquent's Builder::firstOrNew: the lookup mutates
// the receiver in place (`$this->where($attributes)->first()`).
func (r *OrmBuilder) FirstOrNew(dest any, attributes any, values ...any) error {
	_, err := r.firstOrInit(dest, attributes, values, nil)

	return err
}

func (r *OrmBuilder) ForceDelete(dests ...any) (*contractsdb.Result, error) {
	dest, targetModel, err := normalizeDeleteDests(dests)
	if err != nil {
		return nil, err
	}

	var (
		origModel = r.model
		query     *OrmBuilder
	)

	if targetModel != nil {
		query = r.forTarget(targetModel)
	} else {
		query = r.bindConnection()
	}

	if err := query.err(); err != nil {
		return nil, err
	}
	if len(dests) > 0 {
		if _, keys := query.modelKey(dest); len(keys) == 0 && !query.hasWhereConditions(query.query) {
			return nil, errors.OrmMissingWhereClause
		}
	}

	isSoftDeletable := query.usesFrameworkSoftDelete() || (targetModel != nil && usesFrameworkSoftDeleteModel(targetModel))

	for _, d := range dests {
		if isSoftDeletable {
			if err := query.forceDeletingWith(origModel, d); err != nil {
				return nil, err
			}
		}
		if err := query.deletingWith(origModel, d); err != nil {
			return nil, err
		}
		if query.hasPrimaryKey(d) && !query.withoutTouch {
			if err := query.touchOwners(d); err != nil {
				return nil, err
			}
		}
	}

	res, err := query.execForceDelete(origModel, dest)
	if err != nil {
		return nil, err
	}

	if res.RowsAffected > 0 {
		for _, d := range dests {
			if err := query.deletedWith(origModel, d); err != nil {
				return nil, err
			}
			if isSoftDeletable {
				if err := query.forceDeletedWith(origModel, d); err != nil {
					return nil, err
				}
			}
		}
	}

	return res, nil
}

func (r *OrmBuilder) Get(dest any, columns ...any) error {
	if len(columns) == 0 {
		return r.Find(dest)
	}

	origModel := r.model
	query := r.forTarget(dest).applyScopes()

	var restoreCols func()
	if !hasSelectColumns(query) {
		if !query.owned {
			query = query.cloneOwned()
		}
		cols := columnsToStrings(columns)
		prevCols := query.query.State().Columns
		query.query.State().Columns = nil
		for _, col := range cols {
			query.query.AddSelect(col)
		}
		restoreCols = func() {
			query.query.State().Columns = prevCols
		}
	}

	statement, bindings, err := query.compileSelect()
	if restoreCols != nil {
		restoreCols()
	}
	if err != nil {
		return err
	}

	return query.execFindWith(origModel, dest, statement, bindings)
}

// columnsToStrings flattens a Get column argument the way Laravel's Arr::wrap does: a single column
// name stands alone, and a slice stands for several.
func columnsToStrings(columns []any) []string {
	result := make([]string, 0, len(columns))

	for _, column := range columns {
		switch value := column.(type) {
		case string:
			result = append(result, value)
		case []string:
			result = append(result, value...)
		case []any:
			for _, item := range value {
				result = append(result, fmt.Sprint(item))
			}
		default:
			result = append(result, fmt.Sprint(value))
		}
	}

	return result
}

// DEPRECATED Use GroupBy instead.
func (r *OrmBuilder) Group(column string) contractsorm.EngineQuery {
	return r.GroupBy(column)
}

func (r *OrmBuilder) GroupBy(column ...string) contractsorm.EngineQuery {
	if len(column) == 0 {
		return r
	}

	cols := make([]any, len(column))
	for i, c := range column {
		cols[i] = c
	}
	r.query.GroupBy(cols...)

	return r
}

func (r *OrmBuilder) Having(query any, args ...any) contractsorm.EngineQuery {
	if value, ok := query.(string); ok && containsPlaceholder(value) {
		r.query.HavingRaw(value, args, core.BooleanAnd)
		return r
	}
	if r.query == nil {
		return r.withError(errors.QuerySubqueryTypeInvalid)
	}

	compiledQuery := query
	var lhsBindings []any
	if isOrmSubqueryArg(query) {
		expr, binds, err := r.compileHavingSubquery(query, true)
		if err != nil {
			return r.withError(err)
		}
		compiledQuery = expr
		lhsBindings = binds
	}

	adaptedArgs := args
	var rhsBindings []any
	if len(args) > 0 {
		adaptedArgs = make([]any, len(args))
		for i, arg := range args {
			if !isOrmSubqueryArg(arg) {
				adaptedArgs[i] = arg
				continue
			}
			if isTypedNil(arg) {
				adaptedArgs[i] = nil
				continue
			}
			expr, binds, err := r.compileHavingSubquery(arg, false)
			if err != nil {
				return r.withError(err)
			}
			if expr == nil {
				adaptedArgs[i] = nil
				continue
			}
			adaptedArgs[i] = expr
			rhsBindings = append(rhsBindings, binds...)
		}
	}

	if len(lhsBindings) > 0 {
		_ = r.query.AddBinding(lhsBindings, "having")
	}
	r.query.Having(compiledQuery, adaptedArgs...)
	if len(rhsBindings) > 0 && r.query.Error() == nil {
		_ = r.query.AddBinding(rhsBindings, "having")
	}

	return r
}

func isOrmSubqueryArg(value any) bool {
	if value == nil {
		return false
	}
	switch value.(type) {
	case func(contractsorm.EngineQuery) contractsorm.EngineQuery,
		contractsorm.RelationCallback,
		func(contractsorm.EngineQuery),
		contractsorm.EngineQuery,
		interface {
			UnwrapBuilder() contractsorm.EngineQuery
		},
		*querybuilder.Builder,
		func(*querybuilder.Builder) *querybuilder.Builder:
		return true
	default:
		return false
	}
}

func (r *OrmBuilder) compileHavingSubquery(sub any, isLHS bool) (any, []any, error) {
	eff, err := r.effectiveConnectionBuilder()
	if err != nil {
		return nil, nil, err
	}
	if eff.query == nil || eff.query.Grammar() == nil {
		return nil, nil, errors.DatabaseDialectComponentsMissing
	}

	var adapted any
	if isLHS {
		adapted = eff.adaptWhereColumn(sub)
	} else {
		adapted = eff.adaptSubqueryValue(sub)
		if adapted == nil {
			return nil, nil, nil
		}
	}

	sqlStr, bindings, subErr := eff.query.CreateSub(adapted)
	if subErr != nil {
		return nil, nil, subErr
	}
	if err := eff.err(); err != nil {
		return nil, nil, err
	}
	if r.selfJoinCounter == nil && eff.selfJoinCount > r.selfJoinCount {
		r.selfJoinCount = eff.selfJoinCount
	}

	return querybuilder.Expression{Value: "(" + sqlStr + ")"}, bindings, nil
}

// Join adds an inner join. With condition arguments it is Laravel's structured
// Builder::join($table, $first, $operator, $second): the columns compare in an "on" clause and the
// corpus's join('posts', 'users.id', '=', 'posts.user_id') compiles as `inner join "posts" on
// "users"."id" = "posts"."user_id"` (oracle); a single callback argument builds a nested on-clause
// the way Laravel's Closure form does. Without arguments the string is taken as a whole clause —
// the "table on condition" fragment form the relation writers and the legacy callers use, handled
// by the inner builder's raw join — which has no Laravel join() form (Laravel writes it as
// joinRaw), so the fragment passes through as written instead of being bound as a value.
func (r *OrmBuilder) Join(query string, args ...any) contractsorm.EngineQuery {
	if len(args) == 0 {
		r.query.JoinRaw(query, nil, "inner")

		return r
	}

	var first, operator, second any
	first = r.adaptJoinCallback(args[0])
	if len(args) > 1 {
		operator = args[1]
	}
	if len(args) > 2 {
		second = args[2]
	}

	r.query.Join(query, first, operator, second, "inner", false)

	return r
}

// adaptJoinCallback translates an ORM join callback (func(contractsorm.EngineQuery) contractsorm.EngineQuery,
// contractsorm.RelationCallback, void func(contractsorm.EngineQuery), or native
// func(*querybuilder.Builder) *querybuilder.Builder) into database/query's join clause callback so
// ORM callers can build structured `inner join ... on ...` conditions without importing
// database/query, while propagating join-clause errors and guarding against typed-nil callbacks.
func (r *OrmBuilder) adaptJoinCallback(first any) any {
	var cb func(contractsorm.EngineQuery) contractsorm.EngineQuery
	switch fn := first.(type) {
	case func(contractsorm.EngineQuery) contractsorm.EngineQuery:
		if fn == nil {
			return nil
		}
		cb = fn
	case contractsorm.RelationCallback:
		if fn == nil {
			return nil
		}
		cb = fn
	case func(contractsorm.EngineQuery):
		if fn == nil {
			return nil
		}
		cb = func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			fn(q)
			return q
		}
	case func(*querybuilder.Builder) *querybuilder.Builder:
		if fn == nil {
			return nil
		}
		return func(j *querybuilder.Builder) *querybuilder.Builder {
			res := fn(j)
			if res != nil {
				if err := res.Error(); err != nil {
					r.query.SetError(err)
				}
				copyJoinBuilderClauses(j, res)
			}
			if err := j.Error(); err != nil {
				r.query.SetError(err)
			}
			return j
		}
	default:
		return first
	}

	return func(j *querybuilder.Builder) *querybuilder.Builder {
		joinQuery := r.fresh()
		joinQuery.query = j
		res := cb(joinQuery)
		target := joinQuery
		if res != nil {
			if isTypedNil(res) {
				r.query.SetError(errors.QuerySubqueryTypeInvalid)
				return j
			}
			unwrapped, ok := ormBuilderOf(res)
			if !ok || unwrapped == nil {
				if err := builderErrOf(res); err != nil {
					r.query.SetError(err)
				} else {
					r.query.SetError(errors.QuerySubqueryTypeInvalid)
				}
				return j
			}
			target = unwrapped
		}
		if err := target.err(); err != nil {
			r.query.SetError(err)
		}
		if target.query == nil {
			r.query.SetError(errors.QuerySubqueryTypeInvalid)
			return j
		}
		copyJoinBuilderClauses(j, target.query)
		if err := target.resolveDeferredWheres(j, target.deferredWhereScope()); err != nil {
			r.query.SetError(err)
		}
		if err := j.Error(); err != nil {
			r.query.SetError(err)
		}

		return j
	}
}

// copyJoinBuilderClauses copies join ON conditions and nested joins from a callback's returned
// builder back onto database/query's JoinClause builder when the callback returned a clone or
// separate builder.
func copyJoinBuilderClauses(dst, src *querybuilder.Builder) {
	if src == nil || dst == nil || src == dst {
		return
	}
	from, to := src.State(), dst.State()
	to.Joins = append([]core.Join(nil), from.Joins...)
	to.Wheres = append([]core.Where(nil), from.Wheres...)
	to.Bindings["join"] = append([]any(nil), from.Bindings["join"]...)
	to.Bindings["where"] = append([]any(nil), from.Bindings["where"]...)
}

func (r *OrmBuilder) Limit(limit int) contractsorm.EngineQuery {
	r.query.Limit(limit)

	return r
}

// Take is an alias for Limit, mirroring Eloquent\Builder::take — the builder-level alias, always
// the plain limit. The relation objects override both Take and Limit with Eloquent's
// relation-level limit (HasOneOrMany::limit HasOneOrMany.php:555, HasOneOrManyThrough::limit
// HasOneOrManyThrough.php:772 — database/gorm/relations has.go / through.go), which keeps this
// plain limit for an existing parent and routes a non-existing parent through GroupLimit (oracle
// /tmp/followup-take-grouplimit/take_grouplimit.php H1 / H7). BelongsToMany::take
// (BelongsToMany.php:1492) is still the promoted plain limit on the many-to-many object.
func (r *OrmBuilder) Take(limit int) contractsorm.EngineQuery {
	return r.Limit(limit)
}

// OfMany configures the relation to read one row per parent through the aggregate join Laravel's
// ofMany installs, mirroring its string form: the column's aggregate is taken per parent and the
// related model's key joins the aggregate set with the same aggregate, so ties resolve to the
// extreme key. Column and aggregate default to "id" / "MAX". Only MIN and MAX are accepted,
// case-insensitively, exactly as Laravel's ofMany requires; any other aggregate makes the relation
// query report errors.OrmRelationInvalidOfManyAggregate when it is compiled.
//
// constraint is Laravel's ofMany closure: it runs against every aggregate subquery, so its
// conditions choose the extreme row, while a condition chained after OfMany stays on the relation
// query and filters the chosen row (oracle, illuminate/database v12.55.1, real sqlite,
// /Users/dog/.claude/jobs/013c27a0/tmp/ofm/closure_probe.php s1, s7). Laravel accepts the closure on the array form only; taking it on
// the string form too is the Go convenience for a single column.
func (r *OrmBuilder) OfMany(column, aggregate string, constraint ...func(contractsorm.EngineQuery) contractsorm.EngineQuery) contractsorm.EngineQuery {
	if column == "" {
		column = "id"
	}
	if aggregate == "" {
		aggregate = "MAX"
	}
	return r.setOneOfMany([]oneOfManyColumn{{column: column, aggregate: aggregate}}, aggregate, constraint)
}

// OfManyColumns configures the relation the way ofMany's ordered column map does, e.g.
// ofMany(['published_at' => 'max', 'id' => 'max']): the pairs are taken in order with each later
// pair breaking ties in the earlier ones, and the related model's key is appended with MAX when
// the columns omit it. Every pair's aggregate must be MIN or MAX, as Laravel's ofMany requires.
// constraint is ofMany's closure, as for OfMany.
func (r *OrmBuilder) OfManyColumns(columns []contractsorm.OfManyColumn, constraint ...func(contractsorm.EngineQuery) contractsorm.EngineQuery) contractsorm.EngineQuery {
	cols := make([]oneOfManyColumn, 0, len(columns))
	for _, col := range columns {
		aggregate := col.Aggregate
		if aggregate == "" {
			aggregate = "MAX"
		}
		cols = append(cols, oneOfManyColumn{column: col.Column, aggregate: aggregate})
	}
	return r.setOneOfMany(cols, "MAX", constraint)
}

// LatestOfMany is shorthand for ofMany with every column aggregated "MAX" — Laravel's
// latestOfMany($column), which defaults to "id". The related model's key is appended as MAX when
// the columns omit it.
func (r *OrmBuilder) LatestOfMany(column ...string) contractsorm.EngineQuery {
	if len(column) == 0 {
		column = []string{"id"}
	}
	columns := make([]contractsorm.OfManyColumn, 0, len(column))
	for _, col := range column {
		columns = append(columns, contractsorm.OfManyColumn{Column: col, Aggregate: "MAX"})
	}
	return r.OfManyColumns(columns)
}

// OldestOfMany is shorthand for ofMany with every column aggregated "MIN" — Laravel's
// oldestOfMany($column), which defaults to "id". The related model's key is appended as MAX when
// the columns omit it, exactly as ofMany appends it.
func (r *OrmBuilder) OldestOfMany(column ...string) contractsorm.EngineQuery {
	if len(column) == 0 {
		column = []string{"id"}
	}
	columns := make([]contractsorm.OfManyColumn, 0, len(column))
	for _, col := range column {
		columns = append(columns, contractsorm.OfManyColumn{Column: col, Aggregate: "MIN"})
	}
	return r.OfManyColumns(columns)
}

// setOneOfMany records a one-of-many configuration and its constraint closures, so every path that
// reads the relation can rewrite the read into the aggregate join.
//
// Laravel's ofMany accepts only MIN and MAX (case-insensitively) and reports the first offending
// aggregate; the error is carried on the query, like every condition the ORM cannot accept, and it
// surfaces when the relation's statement is compiled. The message is Laravel's, verbatim (oracle:
// ofMany('id', 'count') throws InvalidArgumentException).
func (r *OrmBuilder) setOneOfMany(columns []oneOfManyColumn, keyAggregate string, constraints []func(contractsorm.EngineQuery) contractsorm.EngineQuery) contractsorm.EngineQuery {
	for _, column := range columns {
		if !strings.EqualFold(column.aggregate, "min") && !strings.EqualFold(column.aggregate, "max") {
			if r.relation != nil {
				r.relation.oneOfMany = nil
			}
			return r.withError(errors.OrmRelationInvalidOfManyAggregate.Args(column.aggregate))
		}
	}

	state := r.ensureRelationState()
	state.oneOfMany = &oneOfManyConfig{
		columns:      columns,
		keyAggregate: keyAggregate,
		constraints:  append([]func(contractsorm.EngineQuery) contractsorm.EngineQuery(nil), constraints...),
		scopes:       append([]mountedScope(nil), r.scopes...),
		removals:     scopeRemovalsOf(r),
	}

	if state.relDesc != nil && !state.oneOfManyApplied {
		descCopy := *state.relDesc
		switch descCopy.Kind {
		case relKindHasMany:
			descCopy.Kind = relKindHasOne
		case relKindMorphMany:
			descCopy.Kind = relKindMorphOne
		case relKindHasManyThrough:
			descCopy.Kind = relKindHasOneThrough
		}
		state.oneOfManyApplied = true
		if err := r.applyOneOfManyToReadPath(r, state.relParent, &descCopy); err != nil {
			return r.withError(err)
		}
	}

	return r
}

// Load lazily loads the named relation onto an already-populated model, the way Laravel's
// Model::load() does. The relation is eager-loaded against the model instance itself: the instance's
// primary key supplies the keys the related query is constrained by, so the model's own table is
// never re-read and a Load issued from an unconstrained query still attaches the receiver's own
// relations rather than whichever row the table happens to return first.
func (r *OrmBuilder) Load(model any, relation string, args ...any) error {
	if relation == "" {
		return errors.OrmQueryEmptyRelation
	}
	if model == nil {
		return errors.OrmQueryModelNotPointer
	}

	rv := reflect.ValueOf(model)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return errors.OrmQueryModelNotPointer
	}

	elem := rv.Elem()
	switch elem.Kind() {
	case reflect.Struct:
		if !hasParentKeyForLoad(r.ctx, model, elem) && !loadsWithoutParentKey(model, relation) {
			return errors.OrmQueryEmptyId
		}
	case reflect.Slice:
		elemType := elem.Type().Elem()
		if elemType.Kind() == reflect.Pointer {
			elemType = elemType.Elem()
		}
		if elemType.Kind() != reflect.Struct {
			return errors.OrmQueryModelNotPointer
		}
	default:
		return errors.OrmQueryModelNotPointer
	}

	// Parse the relation entries and run them on a local clone so Load never mutates the
	// receiver's queued With entries.
	entries, err := relations.ParseEagerLoad(append([]any{relation}, args...))
	if err != nil {
		return err
	}
	if elem.Kind() == reflect.Slice && elem.Len() == 0 {
		return nil
	}

	target := r.forTarget(model)
	if r.err() == nil && target.err() != nil {
		return target.err()
	}
	loadQuery := target.cloneInternal()
	loadQuery.eagerLoad = nil
	for _, entry := range entries {
		loadQuery.eagerLoad = relations.MergeEagerLoadEntry(loadQuery.eagerLoad, entry)
	}

	return loadQuery.applyEagerLoads(model)
}

func hasParentKeyForLoad(ctx context.Context, model any, structVal reflect.Value) bool {
	if databaseorm.GetID(model) != nil {
		return true
	}
	schema, err := parseSchema(model)
	if err != nil || len(schema.PrimaryFields) == 0 {
		return false
	}
	for _, pk := range schema.PrimaryFields {
		val, zero := pk.ValueOf(ctx, structVal)
		if zero || emptyKeyValue(derefKeyValue(val)) {
			return false
		}
	}

	return true
}

// loadsWithoutParentKey reports whether relation — the head segment, for a dotted path — is one a
// Load can run without the parent's key. A MorphTo needs no parent key: its loader keys off the
// model's own morph type/id columns, and a missing type attaches the relation's nil/default
// without a query — what Eloquent's load('imageable') does for a brand-new model (oracle: zero
// statements, the relation reads null). A BelongsTo needs none either: it constrains the related
// read by the parent's foreign key, which a pivot struct — the model that reaches Load without a
// primary key — carries the same way any model does. Every other relation constrains the related
// read by the parent's key, which an empty id cannot supply.
func loadsWithoutParentKey(model any, relation string) bool {
	head, _, _ := strings.Cut(relation, ".")
	head, _, _ = strings.Cut(head, ":")

	desc, err := relations.ResolveRelation(model, head)

	return err == nil && (desc.Kind == relKindMorphTo || desc.Kind == relKindBelongsTo)
}

func (r *OrmBuilder) LoadMissing(model any, relation string, args ...any) error {
	if relation == "" {
		return errors.OrmQueryEmptyRelation
	}
	if model == nil {
		return errors.OrmQueryModelNotPointer
	}

	parents, isSingleRoot, ok := collectLoadMissingParents(model)
	if !ok {
		return errors.OrmQueryModelNotPointer
	}

	rawEntries, err := relations.ParseEagerLoad(append([]any{relation}, args...))
	if err != nil {
		return err
	}
	var entries []eagerLoadEntry
	for _, entry := range rawEntries {
		entries = relations.MergeEagerLoadEntry(entries, entry)
	}

	if err := r.err(); err != nil {
		return err
	}
	if len(parents) == 0 || len(entries) == 0 {
		return nil
	}

	return r.loadMissingEntries(parents, entries, isSingleRoot)
}

func collectLoadMissingParents(model any) ([]reflect.Value, bool, bool) {
	rv := reflect.ValueOf(model)
	if !rv.IsValid() {
		return nil, false, false
	}

	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return nil, false, false
		}
		elem := rv.Elem()
		switch elem.Kind() {
		case reflect.Struct:
			return []reflect.Value{elem}, true, true
		case reflect.Slice:
			elemType := elem.Type().Elem()
			isPtrElem := elemType.Kind() == reflect.Pointer
			structType := elemType
			if isPtrElem {
				structType = elemType.Elem()
			}
			if structType.Kind() != reflect.Struct {
				return nil, false, false
			}
			out := make([]reflect.Value, 0, elem.Len())
			for i := 0; i < elem.Len(); i++ {
				item := elem.Index(i)
				if isPtrElem {
					if item.IsNil() {
						continue
					}
					out = append(out, item.Elem())
				} else {
					out = append(out, item)
				}
			}
			return out, false, true
		}
	case reflect.Slice:
		elemType := rv.Type().Elem()
		if elemType.Kind() != reflect.Pointer || elemType.Elem().Kind() != reflect.Struct {
			return nil, false, false
		}
		out := make([]reflect.Value, 0, rv.Len())
		for i := 0; i < rv.Len(); i++ {
			item := rv.Index(i)
			if item.IsNil() {
				continue
			}
			out = append(out, item.Elem())
		}
		return out, false, true
	}

	return nil, false, false
}

func (r *OrmBuilder) loadMissingEntries(parents []reflect.Value, entries []eagerLoadEntry, isSingleRoot bool) error {
	if len(parents) == 0 || len(entries) == 0 {
		return nil
	}

	sampleParent := newSampleModel(parents[0])
	parentBuilder := r.forTarget(sampleParent)
	if r.err() == nil && parentBuilder.err() != nil {
		return parentBuilder.err()
	}
	loadQuery := parentBuilder.cloneInternal()
	loadQuery.eagerLoad = nil

	for _, entry := range entries {
		if strings.Contains(entry.Relation, ".") {
			continue
		}

		var missingParents []reflect.Value
		for _, parent := range parents {
			if !isStructRelationLoaded(parent, entry.Relation) {
				missingParents = append(missingParents, parent)
			}
		}

		var extraNested []eagerLoadEntry
		if len(missingParents) > 0 {
			if isSingleRoot &&
				!hasParentKeyForLoad(loadQuery.ctx, missingParents[0].Addr().Interface(), missingParents[0]) &&
				!loadsWithoutParentKey(sampleParent, entry.Relation) {
				return errors.OrmQueryEmptyId
			}
			var err error
			extraNested, err = loadQuery.loadOneRelationWithMode(missingParents, sampleParent, entry, nil, false)
			if err != nil {
				return err
			}
		} else if entry.Callback != nil {
			var err error
			extraNested, err = loadQuery.probeCallbackEagerLoads(sampleParent, entry)
			if err != nil {
				return err
			}
		}

		nested := relations.DirectNestedEntries(entries, entry.Relation)
		for _, extra := range extraNested {
			nested = relations.MergeEagerLoadEntry(nested, extra)
		}
		if len(nested) == 0 {
			continue
		}

		buckets := collectLoadedRelatedBuckets(parents, entry.Relation)
		for _, bucket := range buckets {
			childSample := reflect.New(bucket.elemType).Interface()
			childBuilder := loadQuery.eagerRelatedQuery(childSample)
			if err := childBuilder.err(); err != nil {
				return err
			}
			if err := childBuilder.loadMissingEntries(bucket.values, nested, false); err != nil {
				return err
			}
		}
	}

	return nil
}

type loadedModelBucket struct {
	elemType reflect.Type
	values   []reflect.Value
}

func collectLoadedRelatedBuckets(parents []reflect.Value, relation string) []loadedModelBucket {
	var buckets []loadedModelBucket
	bucketIdx := make(map[reflect.Type]int)
	seenPtrs := make(map[uintptr]struct{})

	addStruct := func(v reflect.Value) {
		if !v.IsValid() || v.Kind() != reflect.Struct || !v.CanAddr() {
			return
		}
		t := v.Type()
		if t.Size() > 0 {
			ptr := uintptr(v.Addr().UnsafePointer())
			if _, dup := seenPtrs[ptr]; dup {
				return
			}
			seenPtrs[ptr] = struct{}{}
		}
		idx, ok := bucketIdx[t]
		if !ok {
			idx = len(buckets)
			bucketIdx[t] = idx
			buckets = append(buckets, loadedModelBucket{elemType: t})
		}
		buckets[idx].values = append(buckets[idx].values, v)
	}

	for _, parent := range parents {
		field, ok := findExportedFieldByName(parent, relation)
		if !ok {
			continue
		}
		switch field.Kind() {
		case reflect.Pointer:
			if !field.IsNil() && field.Elem().Kind() == reflect.Struct {
				addStruct(field.Elem())
			}
		case reflect.Interface:
			if !field.IsNil() {
				inner := field.Elem()
				if inner.Kind() == reflect.Pointer && !inner.IsNil() && inner.Elem().Kind() == reflect.Struct {
					addStruct(inner.Elem())
				}
			}
		case reflect.Slice:
			if field.IsNil() {
				continue
			}
			for i := 0; i < field.Len(); i++ {
				item := field.Index(i)
				if item.Kind() == reflect.Pointer {
					if !item.IsNil() && item.Elem().Kind() == reflect.Struct {
						addStruct(item.Elem())
					}
				} else if item.Kind() == reflect.Struct {
					addStruct(item)
				}
			}
		case reflect.Struct:
			if isStructRelationLoaded(parent, relation) {
				addStruct(field)
			}
		}
	}

	return buckets
}

func isStructRelationLoaded(v reflect.Value, relation string) bool {
	field, ok := findExportedFieldByName(v, relation)
	if !ok {
		return false
	}
	switch field.Kind() {
	case reflect.Pointer:
		return !field.IsNil()
	case reflect.Slice:
		return !field.IsNil()
	case reflect.Interface:
		if field.IsNil() {
			return false
		}
		inner := field.Elem()
		if inner.Kind() == reflect.Pointer {
			return !inner.IsNil()
		}
		return true
	default:
		id := databaseorm.GetIDByReflect(field.Type(), field)
		return cast.ToString(id) != ""
	}
}

func (r *OrmBuilder) LockForUpdate() contractsorm.EngineQuery {
	r.query.Lock(true)

	return r
}

// Make builds an unsaved model instance carrying the query's pending attributes and the attributes
// it is given, mirroring Builder::make: newModelInstance() merges $pendingAttributes underneath the
// attributes it is given (array_merge($this->pendingAttributes, $attributes)), so an attribute
// passed here wins over a pending one. Nothing is written.
func (r *OrmBuilder) Make(dest any, attributes ...any) error {
	if err := r.err(); err != nil {
		return err
	}

	if _, err := r.applyDefaultsAndPendingAttributes(dest); err != nil {
		return err
	}

	for _, attribute := range attributes {
		if err := r.assignValue(dest, attribute); err != nil {
			return err
		}
	}

	return nil
}

func (r *OrmBuilder) Model(value any) contractsorm.EngineQuery {
	if r.model != nil {
		return r
	}

	r.model = value

	return r
}

func (r *OrmBuilder) observersSnapshot() []contractsorm.ModelToObserver {
	if r == nil {
		return nil
	}
	if r.observerStore != nil {
		r.observerStore.mu.RLock()
		stored := slices.Clone(r.observerStore.entries)
		r.observerStore.mu.RUnlock()
		if len(r.modelToObserver) == 0 {
			return stored
		}
		out := make([]contractsorm.ModelToObserver, 0, len(r.modelToObserver)+len(stored))
		out = append(out, r.modelToObserver...)
		out = append(out, stored...)
		return out
	}
	if r.mutex != nil {
		r.mutex.Lock()
		defer r.mutex.Unlock()
	}

	return slices.Clone(r.modelToObserver)
}

func (r *OrmBuilder) Observe(model any, observer contractsorm.Observer) {
	if observer == nil {
		return
	}
	entry := contractsorm.ModelToObserver{
		Model:    model,
		Observer: observer,
	}
	if r.observerStore != nil {
		r.observerStore.mu.Lock()
		next := make([]contractsorm.ModelToObserver, len(r.observerStore.entries)+1)
		copy(next, r.observerStore.entries)
		next[len(r.observerStore.entries)] = entry
		r.observerStore.entries = next
		r.observerStore.mu.Unlock()
		return
	}
	if r.mutex != nil {
		r.mutex.Lock()
		defer r.mutex.Unlock()
	}
	next := make([]contractsorm.ModelToObserver, len(r.modelToObserver)+1)
	copy(next, r.modelToObserver)
	next[len(r.modelToObserver)] = entry
	r.modelToObserver = next
}

func (r *OrmBuilder) Offset(offset int) contractsorm.EngineQuery {
	r.query.Offset(offset)

	return r
}

// WithZero names columns a struct write carries even when the field holds its Go zero value. A Go
// struct cannot tell an unset field from one set to its zero value, so Create, Save and Update with a
// struct leave every zero field out by default; WithZero opts named columns back in. It does not narrow the write the
// way Select does: every non-zero field is still written. "*" names every column, Omit wins over
// it, and names resolve like Select and Omit (field name or column, optionally table-qualified).
// Calls accumulate and, like Omit and the other builder methods, stay on the query handle.
func (r *OrmBuilder) WithZero(columns ...string) contractsorm.EngineQuery {
	r.withZero = append(append([]string(nil), r.withZero...), columns...)

	return r
}

func (r *OrmBuilder) withZeroFor(values ...any) *OrmBuilder {
	var columns []string
	for _, value := range values {
		if mapping, ok := asColumnMap(value); ok {
			for key := range mapping {
				columns = append(columns, key)
			}
		}
	}
	target := r
	if !target.owned {
		target = target.cloneOwned()
	}
	if len(columns) > 0 {
		target.WithZero(columns...)
	}

	return target
}

func (r *OrmBuilder) writesZero(schema *modelSchema, column string) bool {
	for _, name := range r.withZero {
		if name == "*" {
			if !automaticTimestampColumn(schema, column) {
				return true
			}

			continue
		}
		if resolveInsertColumn(schema, name) == column {
			return true
		}
	}

	return false
}

func automaticTimestampColumn(schema *modelSchema, column string) bool {
	if schema == nil {
		return false
	}
	field, ok := schema.FieldsByDBName[column]

	return ok && (field.AutoCreateTime != 0 || field.AutoUpdateTime != 0)
}

func (r *OrmBuilder) Omit(columns ...string) contractsorm.EngineQuery {
	r.omit = columns

	return r
}

// DEPRECATED: Use OrderByRaw instead
func (r *OrmBuilder) Order(value any) contractsorm.EngineQuery {
	return r.OrderByRaw(fmt.Sprintf("%s", value))
}

// OrderBy adds an "order by" clause. The direction must be asc or desc, as Laravel requires; any
// other direction is an error (errors.QueryOrderDirectionInvalid). A custom direction such as
// "DESC NULLS LAST" goes through OrderByRaw, the only entry point that renders its argument
// verbatim, so no caller-supplied string reaches the SQL unvalidated.
func (r *OrmBuilder) OrderBy(column string, direction ...string) contractsorm.EngineQuery {
	orderDirection := "asc"
	if len(direction) > 0 {
		orderDirection = strings.ToLower(direction[0])
	}
	if orderDirection != "asc" && orderDirection != "desc" {
		return r.withError(errors.QueryOrderDirectionInvalid).(*OrmBuilder)
	}

	grammar := r.queryGrammar
	if !r.InTransaction() {
		grammar = r.bindConnection().queryGrammar
	}

	return r.OrderByRaw(grammar.Wrap(column) + " " + orderDirection)
}

func (r *OrmBuilder) OrderByDesc(column string) contractsorm.EngineQuery {
	grammar := r.queryGrammar
	if !r.InTransaction() {
		grammar = r.bindConnection().queryGrammar
	}

	return r.OrderByRaw(grammar.Wrap(column) + " desc")
}

func (r *OrmBuilder) OrderByRaw(raw string) contractsorm.EngineQuery {
	r.query.OrderByRaw(raw, nil)

	return r
}

func (r *OrmBuilder) InRandomOrder() contractsorm.EngineQuery {
	driver := r.dbConfig.Driver
	if !r.InTransaction() {
		driver = r.bindConnection().dbConfig.Driver
	}

	return r.OrderByRaw(randomOrderFunction(driver))
}

func (r *OrmBuilder) InTransaction() bool {
	return r.tx != nil && (r.txManager == nil || r.txManager.active(r.txRecord))
}

// OrWhere mirrors Eloquent's Builder::orWhere(), which is where() with the "or" connector.
func (r *OrmBuilder) OrWhere(query any, args ...any) contractsorm.EngineQuery {
	return r.applyWhereClause(query, args, core.BooleanOr)
}

// Paginate retrieves one page of rows, writing the total into total when it is not nil. It mirrors
// Laravel's Builder::paginate: a non-positive page and limit fall back to the defaults of page 1 and 15
// rows, a total already carried by the caller is an override that skips the count, and a zero total skips
// the page fetch (Laravel returns an empty collection when the count is zero). The count itself comes
// from GetCountForPagination, so a grouped query's total counts its groups.
func (r *OrmBuilder) Paginate(page, limit int, dest any, total *int64) error {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 15
	}

	maxInt := int(^uint(0) >> 1)
	if page-1 > maxInt/limit {
		return errors.QueryPaginationOverflow
	}

	offset := (page - 1) * limit

	// Resolve the total exactly as Laravel's Builder::paginate, and as database/db.Paginate does: a
	// non-zero total already carried by the caller stands for its $total argument and short-circuits
	// the count, while an unset (nil or zero) total is counted through GetCountForPagination -- the
	// count is written back only when the caller asked for it.
	resolvedTotal := int64(0)
	if total != nil {
		resolvedTotal = *total
	}
	if resolvedTotal == 0 {
		var (
			count int64
			err   error
		)
		if r.parentModel() == nil && r.query.State().From == nil {
			count, err = r.forTarget(dest).GetCountForPagination()
		} else {
			count, err = r.GetCountForPagination()
		}
		if err != nil {
			return err
		}

		resolvedTotal = count
		if total != nil {
			*total = count
		}
	}

	// The zero-count short-circuit is decided on the RESOLVED total, so a nil-total query whose count
	// is zero skips the page fetch, mirroring Laravel's `$results = $total ? ... : new Collection`.
	if resolvedTotal == 0 {
		return emptyPaginatedDest(dest)
	}

	// Mirrors Eloquent's Builder::paginate: forPage() mutates the receiver with offset and limit
	// before get() runs.
	return r.Offset(offset).Limit(limit).Find(dest)
}

// emptyPaginatedDest clears a slice destination when the count is zero, mirroring Laravel's paginate(), which
// skips forPage()/get() and returns an empty collection in that case. A destination that is not a pointer to
// a slice is left untouched.
func emptyPaginatedDest(dest any) error {
	value := reflect.ValueOf(dest)
	if !value.IsValid() || value.Kind() != reflect.Pointer || value.IsNil() {
		return nil
	}

	elem := value.Elem()
	if elem.Kind() != reflect.Slice {
		return nil
	}

	elem.Set(reflect.MakeSlice(elem.Type(), 0, 0))

	return nil
}

// SimplePaginate retrieves one page of rows without counting the total, mirroring Laravel's
// Builder::simplePaginate (Eloquent Builder.php:1143): a non-positive page and limit fall back to the
// same defaults as Paginate — page 1 and 15 rows — the query runs with one probe row (limit+1), dest
// receives at most limit rows, and the returned bool reports whether the probe row was present, which
// is Laravel's hasMorePages(). No count statement runs, so the page carries no total.
//
// Oracle (v12.55.1, executed against sqlite; .claude/laravel-oracle/_simplepaginate_probe.php): a first
// page of 3 rows at perPage 2 runs `select * from "users" order by "id" asc limit 3 offset 0` as its
// only statement — paginate(2) runs a count first — trims its items to 2 and reports true; a last
// partial page runs `... limit 3 offset 2` and reports false; an exact page of 3 rows at perPage 3 runs
// `limit 4 offset 0` and reports false; a page beyond range runs `limit 3 offset 16` with 0 items and
// false; perPage 0 and null both fall back to 15 (`limit 16 offset 0`).
func (r *OrmBuilder) SimplePaginate(page, limit int, dest any) (bool, error) {
	if page <= 0 {
		page = 1
	}
	if limit <= 0 {
		limit = 15
	}

	maxInt := int(^uint(0) >> 1)
	if limit == maxInt || page-1 > maxInt/limit {
		return false, errors.QueryPaginationOverflow
	}

	target := reflect.ValueOf(dest)
	if !target.IsValid() || target.Kind() != reflect.Pointer || target.IsNil() || target.Elem().Kind() != reflect.Slice {
		return false, errors.DatabaseUnsupportedType.Args(fmt.Sprintf("%T", dest), "pointer to slice")
	}

	if err := r.Offset((page - 1) * limit).Limit(limit + 1).Find(dest); err != nil {
		return false, err
	}

	rows := target.Elem()
	if rows.Len() > limit {
		rows.Set(rows.Slice(0, limit))

		return true, nil
	}

	return false, nil
}

// CursorPaginate fetches one keyset ("seek") page and scans it into dest, which must be a pointer to
// a slice: a *[]map[string]any for an untyped page, or a pointer to a slice of structs for a typed
// one. cursor is the encoded anchor — an empty string is the first page, and a non-empty malformed
// string is refused with errors.QueryCursorInvalid rather than silently restarting.
//
// The statement runs exactly once and is never counted. Unlike Paginate there is no total; the page
// carries only the rows and the cursors that reach its neighbours.
func (r *OrmBuilder) CursorPaginate(perPage int, cursor string, dest any) (contractsdb.CursorPaginator, error) {
	if perPage <= 0 {
		perPage = 15
	}

	anchor, err := decodeCursorAnchor(cursor)
	if err != nil {
		return contractsdb.CursorPaginator{}, err
	}

	if err := r.err(); err != nil {
		return contractsdb.CursorPaginator{}, err
	}

	origModel := r.model
	var (
		scoped *OrmBuilder
		page   querybuilder.CursorPaginator
	)
	if len(r.query.State().Orders) > 0 || len(r.query.State().UnionOrders) > 0 {
		r.normalizeCursorOrders()
		page, err = r.query.CursorPaginate(perPage, anchor)
		if err != nil {
			return contractsdb.CursorPaginator{}, err
		}
		scoped = r.forReadTarget(dest).applyScopes()
		if err := scoped.err(); err != nil {
			return contractsdb.CursorPaginator{}, err
		}
	} else {
		scoped = r.forReadTarget(dest).applyScopes()
		if err := scoped.err(); err != nil {
			return contractsdb.CursorPaginator{}, err
		}
		if len(scoped.query.State().Orders) == 0 && len(scoped.query.State().UnionOrders) == 0 {
			pkCol := scoped.qualifiedPrimaryKeyColumnFor(dest)
			if pkCol == "" {
				return contractsdb.CursorPaginator{}, errors.QueryOrderRequired
			}
			r.query.OrderBy(pkCol, "asc")
			r.normalizeCursorOrders()
			page, err = r.query.CursorPaginate(perPage, anchor)
			if err != nil {
				return contractsdb.CursorPaginator{}, err
			}
			scoped = r.forReadTarget(dest).applyScopes()
		} else {
			scoped.normalizeCursorOrders()
			page, err = scoped.query.CursorPaginate(perPage, anchor)
			if err != nil {
				return contractsdb.CursorPaginator{}, err
			}
			r.query.Limit(perPage + 1)
		}
	}

	builder, restore, err := scoped.compileBuilder(compileModeSelect, false)
	if err != nil {
		return contractsdb.CursorPaginator{}, err
	}

	statement, bindings := builder.ToSelectSQL()
	compileErr := builder.Error()
	if restore != nil {
		restore()
	}
	if compileErr != nil {
		return contractsdb.CursorPaginator{}, compileErr
	}

	items, err := scoped.cursorRows(statement, bindings)
	if err != nil {
		return contractsdb.CursorPaginator{}, err
	}

	paginator := querybuilder.NewCursorPaginator(items, page.PerPage, page.Cursor, page.HasCursor, page.Parameters)
	if err := scoped.assignCursorRowsWithPivot(dest, paginator.Items); err != nil {
		return contractsdb.CursorPaginator{}, err
	}

	if err := scoped.retrievedWith(origModel, dest); err != nil {
		return contractsdb.CursorPaginator{}, err
	}

	if err := scoped.ApplyAfterQueryCallbacks(dest); err != nil {
		return contractsdb.CursorPaginator{}, err
	}

	return cursorPaginatorPage(paginator), nil
}

// normalizeCursorOrders rewrites any raw "column direction" ORDER BY fragments on r.query into
// structured orders in place, so the keyset predicate in CursorPaginate can inspect their columns
// and directions; any fragment that is not a plain "column direction" pair stays a raw order.
func (r *OrmBuilder) normalizeCursorOrders() {
	stored := r.query.State().Orders
	orders := make([]any, 0, len(stored))
	for _, order := range stored {
		if order.SQL != nil {
			orders = append(orders, fmt.Sprint(order.SQL))

			continue
		}
		orders = append(orders, fmt.Sprintf("%v %s", order.Column, order.Direction))
	}
	columns, directions, raws := parseCursorOrders(orders)
	if len(columns) == 0 {
		return
	}

	r.query.State().Orders = nil
	for i, column := range columns {
		r.query.OrderBy(column, directions[i])
	}
	for _, raw := range raws {
		r.query.OrderByRaw(raw, nil)
	}
}

// parseCursorOrders splits the ORM's raw ORDER BY fragments into the columns and directions of each,
// keeping any fragment that is not a plain "column direction" pair to be re-added verbatim. GORM
// wrote an order as "<wrapped column> <direction>", so the column is unquoted again: the keyset
// predicate and the minted cursors must use the same column names the rows carry.
func parseCursorOrders(orders []any) (columns []string, directions []string, raws []string) {
	for _, order := range orders {
		text := strings.TrimSpace(fmt.Sprint(order))
		if text == "" {
			continue
		}

		fields := strings.Fields(text)
		if len(fields) < 2 {
			raws = append(raws, text)

			continue
		}

		direction := strings.ToLower(fields[len(fields)-1])
		if direction != "asc" && direction != "desc" {
			raws = append(raws, text)

			continue
		}

		column := unwrapCursorColumn(strings.Join(fields[:len(fields)-1], " "))
		if column == "" || strings.ContainsAny(column, "()*") {
			raws = append(raws, text)

			continue
		}

		columns = append(columns, column)
		directions = append(directions, direction)
	}

	return columns, directions, raws
}

// unwrapCursorColumn strips the identifier quoting a wrapped column carries, so "`id`" and
// "`users`.`id`" become "id" and "users.id". It is the inverse of the grammar's Wrap for the plain
// identifiers the ORM writes into an order.
func unwrapCursorColumn(column string) string {
	return strings.NewReplacer("`", "", `"`, "", "[", "", "]", "").Replace(column)
}

// decodeCursorAnchor turns the facade's encoded cursor string into the builder entry's anchor: an
// empty string is the first page (a nil cursor), and any other string must decode.
func decodeCursorAnchor(cursor string) (*querybuilder.Cursor, error) {
	if cursor == "" {
		return nil, nil
	}

	decoded, err := querybuilder.DecodeCursor(cursor)
	if err != nil {
		return nil, err
	}

	return &decoded, nil
}

// cursorRows runs the compiled statement once and collects the raw probed rows as column-keyed maps.
func (r *OrmBuilder) cursorRows(statement string, bindings []any) ([]map[string]any, error) {
	rows, err := r.queryRows(statement, bindings)
	if err != nil {
		return nil, err
	}
	defer errors.Ignore(rows.Close)

	columns, err := rows.Columns()
	if err != nil {
		return nil, err
	}

	items := []map[string]any{}
	for rows.Next() {
		row, err := scanRowMap(rows, columns)
		if err != nil {
			return nil, err
		}

		items = append(items, row)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return items, nil
}

// assignCursorRows fills the caller's destination from the scanned page. A *[]map[string]any receives
// the rows as they are; any other pointer to a slice has each row decoded into its element type by
// the framework's row scanner, so a typed page and the paginator's own map-keyed rows come from the
// same single execution.
func (r *OrmBuilder) assignCursorRowsWithPivot(dest any, items []map[string]any) error {
	if dest == nil {
		return errors.DatabaseUnsupportedType.Args("nil", "pointer to slice")
	}

	if typed, ok := dest.(*[]map[string]any); ok {
		*typed = items

		return nil
	}

	target := reflect.ValueOf(dest)
	if target.Kind() != reflect.Pointer || target.IsNil() || target.Elem().Kind() != reflect.Slice {
		return errors.DatabaseUnsupportedType.Args(reflect.TypeOf(dest).String(), "pointer to slice")
	}

	elementType := target.Elem().Type().Elem()
	slice := reflect.MakeSlice(target.Elem().Type(), 0, len(items))
	scanItem := func(row map[string]any, dest any) error {
		if r == nil {
			return rowscan.Map(row, dest, rowMapper)
		}
		return r.scanRow(row, dest)
	}
	for _, item := range items {
		if elementType.Kind() == reflect.Pointer {
			element := reflect.New(elementType.Elem())
			if err := scanItem(item, element.Interface()); err != nil {
				return err
			}
			if r != nil {
				if err := r.hydratePivotRow(item, element); err != nil {
					return err
				}
			}

			slice = reflect.Append(slice, element)

			continue
		}

		element := reflect.New(elementType).Elem()
		if err := scanItem(item, element.Addr().Interface()); err != nil {
			return err
		}
		if r != nil {
			if err := r.hydratePivotRow(item, element); err != nil {
				return err
			}
		}

		slice = reflect.Append(slice, element)
	}

	target.Elem().Set(slice)

	return nil
}

func assignCursorRows(dest any, items []map[string]any) error {
	var q *OrmBuilder
	return q.assignCursorRowsWithPivot(dest, items)
}

// cursorPaginatorPage projects the query builder's paginator onto the contract's page value. A cursor
// end that is absent, or that failed to mint, stays nil, and the ToMap of the returned page then
// reports it as null.
func cursorPaginatorPage(page querybuilder.CursorPaginator) contractsdb.CursorPaginator {
	result := contractsdb.CursorPaginator{
		Items:        page.Items,
		PerPage:      page.PerPage,
		HasMorePages: page.HasMorePages(),
	}

	if encoded, ok, err := page.NextCursorEncoded(); ok && err == nil {
		result.NextCursor = &encoded
	}
	if encoded, ok, err := page.PreviousCursorEncoded(); ok && err == nil {
		result.PreviousCursor = &encoded
	}

	return result
}

func (r *OrmBuilder) Raw(sql string, values ...any) contractsorm.EngineQuery {
	r.query.SetRawSQL(sql, values)

	return r
}

func (r *OrmBuilder) Restore(dests ...any) (*contractsdb.Result, error) {
	dest, targetModel, err := normalizeDeleteDests(dests)
	if err != nil {
		return nil, err
	}

	var (
		origModel = r.model
		query     *OrmBuilder
	)

	if targetModel != nil {
		query = r.forTarget(targetModel)
	} else {
		query = r.bindConnection()
	}

	if err := query.err(); err != nil {
		return nil, err
	}
	if len(dests) > 0 {
		if _, keys := query.modelKey(dest); len(keys) == 0 && !query.hasWhereConditions(query.query) {
			return nil, errors.OrmMissingWhereClause
		}
	}

	var deletedAtColumnName string
	if targetModel != nil {
		deletedAtColumnName = getDeletedAtColumn(targetModel)
	} else if parent := query.parentModel(); parent != nil {
		deletedAtColumnName = getDeletedAtColumn(parent)
	}
	if deletedAtColumnName == "" {
		return nil, errors.OrmDeletedAtColumnNotFound
	}

	query = query.cloneInternal().WithTrashed().(*OrmBuilder)
	if err := query.ensureDeleteWhere(origModel, dest, len(dests) > 0); err != nil {
		return nil, err
	}

	hasKeyedDest := false
	for _, d := range dests {
		if query.hasPrimaryKey(d) {
			hasKeyedDest = true
			break
		}
	}

	if !hasKeyedDest {
		assignKey := query.qualifiedSoftDeleteAssignmentKey(deletedAtColumnName)
		return query.updateScopedWith(map[string]any{assignKey: nil}, origModel, dest, true)
	}

	var totalAffected int64
	for _, d := range dests {
		if !query.hasPrimaryKey(d) {
			continue
		}
		if err := query.restoringWith(origModel, d); err != nil {
			return nil, err
		}
		if err := query.clearDeletedAtInMemory(d, deletedAtColumnName); err != nil {
			return nil, err
		}

		saveQ := query.modelSaveQuery(d)
		saveQ.WithZero(deletedAtColumnName)
		affected, err := saveQ.saveKeyedModel(origModel, d)
		if err != nil {
			return nil, err
		}
		totalAffected += affected

		if err := query.restoredWith(origModel, d); err != nil {
			return nil, err
		}
	}

	return &contractsdb.Result{RowsAffected: totalAffected}, nil
}

func (r *OrmBuilder) clearDeletedAtInMemory(model any, deletedAtCol string) error {
	if model == nil {
		return nil
	}
	rv := reflect.ValueOf(model)
	if rv.Kind() != reflect.Pointer || rv.IsNil() || rv.Elem().Kind() != reflect.Struct {
		return nil
	}
	schema, err := parseSchemaWithTable(model, r.declaredTable())
	if err != nil || schema == nil {
		return nil
	}
	if field, ok := schema.FieldsByDBName[deletedAtCol]; ok {
		return field.Set(r.ctx, rv, databaseorm.DeletedAt{Valid: false})
	}

	return nil
}

func (r *OrmBuilder) Rollback() error {
	if r.tx == nil {
		return errors.OrmQueryTransactionNotStarted
	}
	if r.txManager != nil {
		ctx := r.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		return r.txManager.rollback(ctx, r.txRecord, r.queryGrammar, r.dbConfig.Driver)
	}

	return r.tx.Rollback()
}

func (r *OrmBuilder) Save(dest any) error {
	if hasStringColumns(r.query.Selects()) && len(r.omit) > 0 {
		return errors.OrmQuerySelectAndOmitsConflict
	}

	origModel := r.model
	query := r.forTarget(dest)
	if !query.owned {
		query = query.cloneOwned()
	}
	update := query.hasPrimaryKey(dest)

	if update {
		_, err := query.saveKeyedModel(origModel, dest)
		return err
	}

	var err error
	if dest, err = query.savingWith(origModel, dest); err != nil {
		return err
	}
	if err := query.applyUniqueIdsToDest(dest); err != nil {
		return err
	}
	if dest, err = query.creatingWith(origModel, dest); err != nil {
		return err
	}

	wrote, err := query.execInsert(dest)
	if err != nil {
		return err
	}
	if wrote {
		if err := query.createdWith(origModel, dest); err != nil {
			return err
		}
	}

	if _, err := query.savedWith(origModel, dest); err != nil {
		return err
	}

	if wrote && !query.withoutTouch {
		if err := query.touchOwners(dest); err != nil {
			return err
		}
	}

	return nil
}

func (r *OrmBuilder) saveKeyedModel(origModel, dest any) (int64, error) {
	var err error
	if dest, err = r.savingWith(origModel, dest); err != nil {
		return 0, err
	}

	assignments, err := r.saveAssignments(dest)
	if err != nil {
		return 0, err
	}

	var (
		wrote        bool
		rowsAffected int64
	)
	if len(assignments) > 0 {
		if dest, err = r.updatingWith(origModel, dest); err != nil {
			return 0, err
		}

		updateQuery := r
		if !r.hasWhereConditions(r.query) {
			updateQuery = r.cloneInternal().RemoveAllScopes().(*OrmBuilder)
		}

		wrote, rowsAffected, err = updateQuery.execKeyedSaveUpdate(origModel, dest)
		if err != nil {
			return 0, err
		}
		if wrote {
			if _, err := r.updatedWith(origModel, dest); err != nil {
				return 0, err
			}
		}
	}

	if _, err := r.savedWith(origModel, dest); err != nil {
		return 0, err
	}

	if wrote && !r.withoutTouch {
		if err := r.touchOwners(dest); err != nil {
			return 0, err
		}
	}

	return rowsAffected, nil
}

func (r *OrmBuilder) execKeyedSaveUpdate(origModel, value any) (bool, int64, error) {
	assignments, err := r.saveAssignments(value)
	if err != nil {
		return false, 0, err
	}
	if len(assignments) == 0 {
		return false, 0, nil
	}

	statement, bindings, err := r.compileUpdateScoped(assignments, origModel, value, true)
	if err != nil {
		return false, 0, err
	}

	res, err := r.execStatement(statement, bindings)
	if err != nil {
		return false, 0, err
	}

	if err := r.assignSavedTimestamps(value, assignments); err != nil {
		return false, 0, err
	}

	return true, res.RowsAffected, nil
}

func (r *OrmBuilder) SaveQuietly(value any) error {
	quiet := r.cloneOwned()
	quiet.withoutEvents = true

	return quiet.Save(value)
}

func (r *OrmBuilder) Scan(dest any) error {
	query := r.forReadTarget(dest).applyScopes()

	statement, bindings, err := query.compileSelect()
	if err != nil {
		return err
	}

	rows, err := query.queryRows(statement, bindings)
	if err != nil {
		return err
	}
	defer errors.Ignore(rows.Close)

	if _, err := query.scanRows(rows, dest); err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}

	return nil
}

// Select replaces the selected columns and their bindings, mirroring Laravel's select().
func (r *OrmBuilder) Select(columns ...string) contractsorm.EngineQuery {
	if len(columns) == 0 {
		columns = []string{"*"}
	}
	cols := make([]any, len(columns))
	for i, column := range columns {
		cols[i] = column
	}
	r.query.Select(cols...)

	return r
}

func (r *OrmBuilder) SelectRaw(query any, args ...any) contractsorm.EngineQuery {
	r.query.SelectRaw(fmt.Sprint(query), args)

	return r
}

// SelectSub adds a subselect expression aliased as `as`, mirroring Laravel's Builder::selectSub().
// query may be an ORM Query, an ORM/query builder closure, a *query.Builder, or a raw SQL string.
// ORM queries compile from an isolated clone with scopes, soft deletes, and deferred clauses applied.
func (r *OrmBuilder) SelectSub(query any, as string) contractsorm.EngineQuery {
	if r.err() != nil {
		return r
	}
	if r.query == nil {
		return r.withError(errors.QuerySubqueryTypeInvalid)
	}

	eff, err := r.effectiveConnectionBuilder()
	if err != nil {
		return r.withError(err)
	}
	if eff.query == nil || eff.query.Grammar() == nil {
		return r.withError(errors.DatabaseDialectComponentsMissing)
	}

	sqlStr, bindings, subErr := eff.query.CreateSub(eff.adaptWhereColumn(query))
	if subErr != nil {
		return r.withError(subErr)
	}
	if err := eff.err(); err != nil {
		return r.withError(err)
	}
	if r.selfJoinCounter == nil && eff.selfJoinCount > r.selfJoinCount {
		r.selfJoinCount = eff.selfJoinCount
	}

	r.query.SelectRaw("("+sqlStr+") as "+eff.query.Grammar().Wrap(as), bindings)

	return r
}

func (r *OrmBuilder) WithContext(ctx context.Context) contractsorm.EngineQuery {
	query := *r
	query.owned = false
	query.ctx = ctx
	query.cloneSlicesFrom(r)
	if query.relation != nil && query.relation.parentSession != nil {
		query.relation.parentSession = query.relation.parentSession.WithContext(ctx).(*OrmBuilder)
	}
	query.components = r.components.WithContext(ctx)
	query.queryGrammar = query.components.Grammar
	query.query = r.query.RebindGrammar(query.queryGrammar, query.components.Processor, query.dbConfig.Driver)
	r.notifyInternalDerive(&query)

	return &query
}

func (r *OrmBuilder) SharedLock() contractsorm.EngineQuery {
	r.query.Lock(false)

	return r
}

// UseWritePdo forces the query's reads to resolve to the write connection instead of the replica, so
// a read that must observe a write issued on the same connection is not served by a lagging replica.
// It mirrors Laravel's Builder::useWritePdo(), which stores the flag the connection call reads as the
// inverse of its $useReadPdo argument; in this port the executor's readPool honours it.
func (r *OrmBuilder) UseWritePdo() contractsorm.EngineQuery {
	r.query.UseWritePdo()

	return r
}

func (r *OrmBuilder) Sum(column string, dest any) error {
	destValue := reflect.ValueOf(dest)
	if !destValue.IsValid() || destValue.Kind() != reflect.Pointer || destValue.IsNil() {
		return errors.DatabaseUnsupportedType.Args(fmt.Sprintf("%T", dest), "non-nil pointer")
	}

	query := r.bindConnection()

	statement, bindings, err := query.compileAggregate("sum", []any{column})
	if err != nil {
		return err
	}

	var raw any
	if err := query.queryScalar(&raw, statement, bindings); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		raw = nil
	}
	if raw == nil {
		raw = int64(0)
	}
	if scanner, ok := dest.(sql.Scanner); ok {
		return scanner.Scan(raw)
	}

	return rowscan.Assign(destValue.Elem(), raw)
}

// NumericAggregate executes a numeric aggregate function and coerces the scalar result to int64 or
// float64 (coalescing empty/null/zero results to int64(0)), mirroring Laravel's
// Query\Builder::numericAggregate (Query/Builder.php:3701-3722).
func (r *OrmBuilder) NumericAggregate(function string, columns ...string) (any, error) {
	cols := []any{"*"}
	if len(columns) > 0 {
		cols = make([]any, len(columns))
		for i, col := range columns {
			cols[i] = col
		}
	}

	query := r.bindConnection()

	statement, bindings, err := query.compileAggregate(function, cols)
	if err != nil {
		return nil, err
	}

	var raw any
	if err := query.queryScalar(&raw, statement, bindings); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return int64(0), nil
		}
		return nil, err
	}

	return coerceNumericAggregate(raw), nil
}

func coerceNumericAggregate(raw any) any {
	if raw == nil {
		return int64(0)
	}

	switch v := raw.(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case int8:
		return int64(v)
	case int16:
		return int64(v)
	case int32:
		return int64(v)
	case uint:
		return int64(v)
	case uint8:
		return int64(v)
	case uint16:
		return int64(v)
	case uint32:
		return int64(v)
	case uint64:
		return int64(v)
	case float64:
		if v == 0 {
			return int64(0)
		}
		return v
	case float32:
		if v == 0 {
			return int64(0)
		}
		return float64(v)
	case bool:
		if !v {
			return int64(0)
		}
		return int64(1)
	case []byte:
		return coerceNumericAggregateString(string(v))
	case string:
		return coerceNumericAggregateString(v)
	default:
		return coerceNumericAggregateString(fmt.Sprint(v))
	}
}

func coerceNumericAggregateString(s string) any {
	s = strings.TrimSpace(s)
	if s == "" || s == "0" {
		return int64(0)
	}
	if !strings.Contains(s, ".") {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return cast.ToInt64(s)
		}
		return n
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return cast.ToFloat64(s)
	}
	return f
}

func (r *OrmBuilder) Avg(column string, dest any) error {
	return r.aggregate("avg", column, dest)
}

func (r *OrmBuilder) Min(column string, dest any) error {
	return r.aggregate("min", column, dest)
}

func (r *OrmBuilder) Max(column string, dest any) error {
	return r.aggregate("max", column, dest)
}

// aggregate runs a single-column aggregate and scans its one value into dest, which GORM's own
// Select(...).Row().Scan did before.
func (r *OrmBuilder) aggregate(function string, column string, dest any) error {
	destValue := reflect.ValueOf(dest)
	if destValue.Kind() != reflect.Pointer {
		return errors.DatabaseUnsupportedType.Args(destValue.Kind(), "pointer")
	}

	query := r.bindConnection()

	statement, bindings, err := query.compileAggregate(function, []any{column})
	if err != nil {
		return err
	}

	return query.queryScalar(dest, statement, bindings)
}

// Table points the query at a table by name: the builder's from clause, the way Eloquent's
// Builder::from() sets it on the Query\Builder. A string name is stored bare and the framework
// grammar applies the connection prefix once when the statement is rendered; a
// querybuilder.Expression is stored as given and rendered verbatim, for a caller naming a table
// that is already qualified. The trailing arguments are accepted for the contract's signature and
// take no part in the statement, as they never did.
func (r *OrmBuilder) Table(name any, _ ...any) contractsorm.EngineQuery {
	r.query.From(name, "")

	return r
}

func (r *OrmBuilder) ToSql() contractsorm.EngineToSql {
	return NewToSql(r, r.log, false)
}

func (r *OrmBuilder) ToRawSql() contractsorm.EngineToSql {
	return NewToSql(r, r.log, true)
}

func (r *OrmBuilder) Update(column any, value ...any) (*contractsdb.Result, error) {
	query := r.bindConnection()

	if _, ok := column.(string); !ok && len(value) > 0 {
		return nil, errors.OrmQueryInvalidParameter
	}
	if !query.owned {
		query = query.cloneOwned()
	}

	var singleUpdate bool
	if model := query.model; model != nil {
		if query.hasPrimaryKey(model) {
			singleUpdate = true
		}
	}

	values := column
	if name, ok := column.(string); ok && len(value) > 0 {
		values = map[string]any{name: value[0]}
	}
	if _, isMap := asColumnMap(values); isMap {
		query = query.withZeroFor(values)
	}

	if singleUpdate {
		var err error
		if values, err = query.savingWith(query.model, values); err != nil {
			return nil, err
		}
		if values, err = query.updatingWith(query.model, values); err != nil {
			return nil, err
		}
	}

	res, err := query.update(values)

	if singleUpdate && err == nil {
		if _, err := query.updatedWith(query.model, values); err != nil {
			return nil, err
		}
		if _, err := query.savedWith(query.model, values); err != nil {
			return nil, err
		}

		if !query.withoutTouch {
			if err := query.touchOwners(query.model); err != nil {
				return nil, err
			}
		}
	}

	return res, err
}

// UpdateOrCreate looks a model up, writing the values it was given either way: the found model is saved
// with them, and a model that was not found is created carrying them. A create that loses a unique
// constraint race reads the winning row back (createOrFirst) and that row is filled with the values
// and saved too — Laravel's wasRecentlyCreated() branch.
func (r *OrmBuilder) UpdateOrCreate(dest any, attributes any, values any) error {
	if err := r.err(); err != nil {
		return err
	}
	query := r.withZeroFor(attributes, values)
	// Mirrors Eloquent's Builder::updateOrCreate -> firstOrCreate, which clones for the lookup
	// (`(clone $this)->where($attributes)->first()`) so the receiver is left untouched on normal
	// found/create paths.
	found, err := query.clone().firstOrInit(dest, attributes, nil, nil)
	if err != nil {
		return err
	}

	if err := query.assignValue(dest, values); err != nil {
		return err
	}

	if found {
		return query.modelSaveQuery(dest).Save(dest)
	}

	readBack, err := query.createWithUniqueRetry(dest, attributes)
	if err != nil {
		return err
	}
	if readBack {
		if err := query.assignValue(dest, values); err != nil {
			return err
		}

		return query.modelSaveQuery(dest).Save(dest)
	}

	return nil
}

func (r *OrmBuilder) modelSaveQuery(dest any) *OrmBuilder {
	query := r.modelIncrementQuery(dest)
	if r.model != nil {
		query.model = r.model
	}
	query.withoutEvents = r.withoutEvents
	query.withoutTimestamps = r.withoutTimestamps
	query.withoutTouch = r.withoutTouch
	query.withZero = append([]string(nil), r.withZero...)

	return query
}

func (r *OrmBuilder) firstOrInit(dest any, find any, attrs []any, assigns []any) (bool, error) {
	query := r

	if find != nil {
		folded, err := query.foldFindConditionFor(dest, find)
		if err != nil {
			return false, err
		}

		query = folded
	}

	found, err := query.firstRow(dest)
	if err != nil {
		return false, err
	}

	if !found {
		if _, err := query.applyDefaultsAndPendingAttributes(dest); err != nil {
			return false, err
		}
		if find != nil {
			if err := query.assignFindCondition(dest, find); err != nil {
				return false, err
			}
		}
		for _, attr := range attrs {
			if err := query.assignValue(dest, attr); err != nil {
				return false, err
			}
		}
	}

	for _, assign := range assigns {
		if err := query.assignValue(dest, assign); err != nil {
			return false, err
		}
	}

	return found, nil
}

func (r *OrmBuilder) foldFindCondition(find any) (*OrmBuilder, error) {
	return r.foldFindConditionFor(nil, find)
}

func (r *OrmBuilder) foldFindConditionFor(dest any, find any) (*OrmBuilder, error) {
	if mapping, ok := asColumnMap(find); ok {
		for _, key := range slices.Sorted(maps.Keys(mapping)) {
			applyWhereShape(r.query, key, []any{mapping[key]}, core.BooleanAnd, false)
		}

		return r, nil
	}

	if pair, ok := find.([]any); ok && len(pair) == 2 {
		if column, ok := pair[0].(string); ok {
			return r.withFindConditionsFor(dest, []any{column, pair[1]}), nil
		}
	}

	reflected := reflect.Indirect(reflect.ValueOf(find))
	if !reflected.IsValid() || reflected.Kind() != reflect.Struct || isColumnType(reflected.Type()) {
		return r.withFindConditionsFor(dest, []any{find}), nil
	}

	schema, err := parseSchemaWithTable(find, "_")
	if err != nil {
		return nil, err
	}

	for _, field := range schema.Fields {
		value, zero := field.ValueOf(r.ctx, reflected)
		if zero {
			continue
		}

		applyWhereShape(r.query, field.DBName, []any{value}, core.BooleanAnd, false)
	}

	return r, nil
}

// assignFindCondition fills dest directly from the lookup attributes passed to FirstOrNew /
// FirstOrCreate / UpdateOrCreate, mirroring Eloquent's newModelInstance(array_merge($attributes, $values)).
func (r *OrmBuilder) assignFindCondition(dest any, find any) error {
	if find == nil {
		return nil
	}

	if mapping, ok := asColumnMap(find); ok {
		for _, key := range slices.Sorted(maps.Keys(mapping)) {
			val := mapping[key]
			if (isSlice(val) && !isBinaryKey(val)) || containsPlaceholder(key) || querybuilder.IsExpression(val) {
				continue
			}
			if err := r.assignColumn(dest, key, val); err != nil {
				return err
			}
		}

		return nil
	}

	if pair, ok := find.([]any); ok && len(pair) == 2 {
		if col, ok := pair[0].(string); ok {
			val := pair[1]
			if (!isSlice(val) || isBinaryKey(val)) && !containsPlaceholder(col) && !querybuilder.IsExpression(val) {
				return r.assignColumn(dest, col, val)
			}
		}

		return nil
	}

	return r.assignValue(dest, find)
}

// assignValue fills a model from the shapes the callers pass: a map, whose keys name the columns, or a
// model, whose columns carrying a value are copied.
func (r *OrmBuilder) assignValue(dest any, value any) error {
	if value == nil {
		return nil
	}

	if mapping, ok := asColumnMap(value); ok {
		for _, key := range slices.Sorted(maps.Keys(mapping)) {
			if err := r.assignColumn(dest, key, mapping[key]); err != nil {
				return err
			}
		}

		return nil
	}

	reflected := reflect.Indirect(reflect.ValueOf(value))
	if !reflected.IsValid() || reflected.Kind() != reflect.Struct {
		return nil
	}

	srcSchema, err := parseSchemaWithTable(value, "_")
	if err != nil {
		return err
	}

	for _, field := range srcSchema.Fields {
		fieldValue, zero := field.ValueOf(r.ctx, reflected)
		if zero {
			continue
		}

		if err := r.assignColumn(dest, field.DBName, fieldValue); err != nil {
			return err
		}
	}

	return nil
}

// assignColumn writes one column of a model, looked up by its Go field name or by its column name. A
// column the model does not carry is left alone.
func (r *OrmBuilder) assignColumn(dest any, name string, value any) error {
	schema, err := parseSchemaWithTable(dest, r.declaredTable())
	if err != nil {
		return err
	}

	field, ok := schema.FieldsByName[name]
	if !ok {
		field, ok = schema.FieldsByDBName[name]
	}
	if !ok {
		return nil
	}

	reflected := reflect.ValueOf(dest)
	if reflected.Kind() != reflect.Pointer || reflected.IsNil() {
		return nil
	}

	return field.Set(r.ctx, reflected, value)
}

func (r *OrmBuilder) When(condition bool, callback func(query contractsorm.EngineQuery) contractsorm.EngineQuery, falseCallback ...func(query contractsorm.EngineQuery) contractsorm.EngineQuery) contractsorm.EngineQuery {
	if condition {
		if callback == nil {
			return r
		}
		if res := callback(r); res != nil && !isTypedNil(res) {
			return res
		}
		return r
	}

	if len(falseCallback) > 0 && falseCallback[0] != nil {
		if res := falseCallback[0](r); res != nil && !isTypedNil(res) {
			return res
		}
	}

	return r
}

// Where mirrors Eloquent's Builder::where() (Builder.php:352-365). A callback with no operator runs
// against a new query without relationships: its eager loads merge into this query and its wheres
// join this query as one nested group. Every other condition is handed to the inner database/query
// builder (with ORM subquery values adapted lazily), which owns the operator and value grammar.
// Raw SQL has its own entry point in WhereRaw, the way Eloquent separates where() from whereRaw().
func (r *OrmBuilder) Where(query any, args ...any) contractsorm.EngineQuery {
	return r.applyWhereClause(query, args, core.BooleanAnd)
}

// WhereRaw mirrors Eloquent's Builder::whereRaw: the fragment renders verbatim and the values bind
// to its placeholders in order.
func (r *OrmBuilder) WhereRaw(query string, args ...any) contractsorm.EngineQuery {
	r.query.WhereRaw(query, args, core.BooleanAnd)

	return r
}

// OrWhereRaw mirrors Eloquent's Builder::orWhereRaw.
func (r *OrmBuilder) OrWhereRaw(query string, args ...any) contractsorm.EngineQuery {
	r.query.WhereRaw(query, args, core.BooleanOr)

	return r
}

// WhereAll adds one condition per column, joined by "and" inside a single nested group; an IN or
// NOT IN against a slice expands to one WhereIn per column (Builder::whereAll).
func (r *OrmBuilder) WhereAll(columns []string, args ...any) contractsorm.EngineQuery {
	op, value, err := utils.PrepareWhereOperatorAndValue(args...)
	if err != nil {
		return r.withError(err).(*OrmBuilder)
	}

	if !applyInSliceGroup(r.query, columns, op, value, core.BooleanAnd, core.BooleanAnd) {
		r.query.WhereAll(toStrings(columns), op, r.adaptSubqueryValue(value), core.BooleanAnd)
	}

	return r
}

// WhereAny adds one condition per column, joined by "or" inside a single nested group
// (Builder::whereAny).
func (r *OrmBuilder) WhereAny(columns []string, args ...any) contractsorm.EngineQuery {
	op, value, err := utils.PrepareWhereOperatorAndValue(args...)
	if err != nil {
		return r.withError(err).(*OrmBuilder)
	}

	if !applyInSliceGroup(r.query, columns, op, value, core.BooleanOr, core.BooleanAnd) {
		r.query.WhereAny(toStrings(columns), op, r.adaptSubqueryValue(value), core.BooleanAnd)
	}

	return r
}

// WhereIn adds a "where column in (...)" clause by calling the inner query builder's WhereIn, which
// expands a slice to one placeholder per value or compiles a subquery inside the wrapped column
// (Builder::whereIn). The raw "col in ?" fragments the pivot and Find conditions queue compile
// through the descriptor path.
func (r *OrmBuilder) WhereIn(column any, values any) contractsorm.EngineQuery {
	r.query.WhereIn(column, r.adaptSubqueryValue(values), core.BooleanAnd, false)

	return r
}

// WhereJsonContains calls the inner query builder's WhereJsonContains, which prepares the JSON value
// through the grammar before it is bound (Builder::whereJsonContains).
func (r *OrmBuilder) WhereJsonContains(column string, value any) contractsorm.EngineQuery {
	r.query.WhereJsonContains(column, value, core.BooleanAnd, false)

	return r
}

// WhereJsonContainsKey calls the inner query builder's WhereJsonContainsKey, which renders the
// dialect's key-existence check (Builder::whereJsonContainsKey).
func (r *OrmBuilder) WhereJsonContainsKey(column string) contractsorm.EngineQuery {
	r.query.WhereJsonContainsKey(column, core.BooleanAnd, false)

	return r
}

// WhereJsonDoesntContain is WhereJsonContains with the negation set (Builder::whereJsonDoesntContain).
func (r *OrmBuilder) WhereJsonDoesntContain(column string, value any) contractsorm.EngineQuery {
	r.query.WhereJsonContains(column, value, core.BooleanAnd, true)

	return r
}

// WhereJsonDoesntContainKey is WhereJsonContainsKey with the negation set
// (Builder::whereJsonDoesntContainKey).
func (r *OrmBuilder) WhereJsonDoesntContainKey(column string) contractsorm.EngineQuery {
	r.query.WhereJsonContainsKey(column, core.BooleanAnd, true)

	return r
}

// WhereJsonLength calls the inner query builder's JSON-length comparison (Builder::whereJsonLength);
// OrWhereJsonLength is the same comparison with the "or" connector.
func (r *OrmBuilder) WhereJsonLength(column string, args ...any) contractsorm.EngineQuery {
	r.query.WhereJsonLength(column, args...)

	return r
}

func (r *OrmBuilder) OrWhereIn(column any, values any) contractsorm.EngineQuery {
	r.query.WhereIn(column, r.adaptSubqueryValue(values), core.BooleanOr, false)

	return r
}

func (r *OrmBuilder) OrWhereJsonContains(column string, value any) contractsorm.EngineQuery {
	r.query.WhereJsonContains(column, value, core.BooleanOr, false)

	return r
}

func (r *OrmBuilder) OrWhereJsonContainsKey(column string) contractsorm.EngineQuery {
	r.query.WhereJsonContainsKey(column, core.BooleanOr, false)

	return r
}

func (r *OrmBuilder) OrWhereJsonDoesntContain(column string, value any) contractsorm.EngineQuery {
	r.query.WhereJsonContains(column, value, core.BooleanOr, true)

	return r
}

func (r *OrmBuilder) OrWhereJsonDoesntContainKey(column string) contractsorm.EngineQuery {
	r.query.WhereJsonContainsKey(column, core.BooleanOr, true)

	return r
}

func (r *OrmBuilder) OrWhereJsonLength(column string, args ...any) contractsorm.EngineQuery {
	r.query.OrWhereJsonLength(column, args...)

	return r
}

// WhereNotIn mirrors Builder::whereNotIn: the same call with the negation set.
func (r *OrmBuilder) WhereNotIn(column any, values any) contractsorm.EngineQuery {
	r.query.WhereIn(column, r.adaptSubqueryValue(values), core.BooleanAnd, true)

	return r
}

func (r *OrmBuilder) OrWhereNotIn(column any, values any) contractsorm.EngineQuery {
	r.query.WhereIn(column, r.adaptSubqueryValue(values), core.BooleanOr, true)

	return r
}

// WhereBetween mirrors Builder::whereBetween: the inner builder wraps the column and binds the two
// bounds in order.
func (r *OrmBuilder) WhereBetween(column string, x, y any) contractsorm.EngineQuery {
	r.query.WhereBetween(column, []any{x, y}, core.BooleanAnd, false)

	return r
}

func (r *OrmBuilder) WhereNotBetween(column string, x, y any) contractsorm.EngineQuery {
	r.query.WhereBetween(column, []any{x, y}, core.BooleanAnd, true)

	return r
}

func (r *OrmBuilder) OrWhereBetween(column string, x, y any) contractsorm.EngineQuery {
	r.query.WhereBetween(column, []any{x, y}, core.BooleanOr, false)

	return r
}

func (r *OrmBuilder) OrWhereNotBetween(column string, x, y any) contractsorm.EngineQuery {
	r.query.WhereBetween(column, []any{x, y}, core.BooleanOr, true)

	return r
}

// WhereColumn compares two columns, mirroring Builder::whereColumn: one trailing column means
// equality, two mean the operator and then the column. The trailing arguments are normalised the
// way the raw query's WhereColumn normalises them.
func (r *OrmBuilder) WhereColumn(column1 string, column2 ...string) contractsorm.EngineQuery {
	operator, second, err := columnComparison(column2)
	if err != nil {
		return r.withError(err).(*OrmBuilder)
	}

	r.query.WhereColumn(column1, operator, second, core.BooleanAnd)

	return r
}

// OrWhereColumn compares two columns under the "or" connector, mirroring Builder::orWhereColumn.
func (r *OrmBuilder) OrWhereColumn(column1 string, column2 ...string) contractsorm.EngineQuery {
	operator, second, err := columnComparison(column2)
	if err != nil {
		return r.withError(err).(*OrmBuilder)
	}

	r.query.OrWhereColumn(column1, operator, second)

	return r
}

// columnComparison normalises the WhereColumn trailing arguments, the raw query's helper of the
// same name: one trailing column is an equality, two are operator then column.
func columnComparison(column2 []string) (string, string, error) {
	switch len(column2) {
	case 1:
		return "=", column2[0], nil
	case 2:
		return column2[0], column2[1], nil
	default:
		return "", "", errors.DatabaseInvalidArgumentNumber.Args(len(column2), "1 or 2")
	}
}

func (r *OrmBuilder) OrWhereNull(column string) contractsorm.EngineQuery {
	r.query.WhereNull(column, core.BooleanOr, false)

	return r
}

// WhereNone adds one condition per column, joined by "or" inside one negated group: the group
// carries the "not" connector, as Builder::whereNone runs whereAny with it.
func (r *OrmBuilder) WhereNone(columns []string, args ...any) contractsorm.EngineQuery {
	op, value, err := utils.PrepareWhereOperatorAndValue(args...)
	if err != nil {
		return r.withError(err).(*OrmBuilder)
	}

	if !applyInSliceGroup(r.query, columns, op, value, core.BooleanOr, core.BooleanAndNot) {
		r.query.WhereNone(toStrings(columns), op, r.adaptSubqueryValue(value), core.BooleanAnd)
	}

	return r
}

// isNotInOperator reports whether operator is NOT IN, ignoring case and surrounding space.
func isNotInOperator(operator any) bool {
	op, ok := operator.(string)
	if !ok {
		return false
	}

	return strings.ToLower(strings.TrimSpace(op)) == "not in"
}

// isInOperator reports whether operator is IN or NOT IN, ignoring case and surrounding space.
func isInOperator(operator any) bool {
	op, ok := operator.(string)
	if !ok {
		return false
	}

	switch strings.ToLower(strings.TrimSpace(op)) {
	case "in", "not in":
		return true
	default:
		return false
	}
}

// sliceValues returns the elements of a slice or array value, or false for any other value.
func sliceValues(value any) ([]any, bool) {
	reflected := reflect.ValueOf(value)
	if !reflected.IsValid() {
		return nil, false
	}
	for reflected.Kind() == reflect.Pointer || reflected.Kind() == reflect.Interface {
		if reflected.IsNil() {
			return nil, false
		}
		reflected = reflected.Elem()
	}
	if reflected.Kind() != reflect.Slice && reflected.Kind() != reflect.Array {
		return nil, false
	}

	values := make([]any, reflected.Len())
	for i := range values {
		values[i] = reflected.Index(i).Interface()
	}

	return values, true
}

// isArrayCondition reports whether a where's first argument is an array of wheres: a map of key/value
// pairs, or a list of [column, operator, value] entries — the two shapes the inner builder's
// isArrayCondition accepts. Mirrors the is_array($column) check Builder::where() makes before
// addArrayOfWheres, which is where Eloquent's array forms land.
func isArrayCondition(column any) bool {
	switch column.(type) {
	case map[string]any, []any:
		return true
	}

	return false
}

// WhereNot mirrors Eloquent's Builder::whereNot (Builder.php:407), which is
// where($column, $operator, $value, $boolean.' not') — not the inner Query\Builder::whereNot. A
// callback with no other arguments runs as one nested group carrying the "and not" connector; a
// column with its value (or with no value) is handed to the inner builder's whereNot as written; an
// array first argument takes Eloquent's route into Query\Builder::where()'s is_array branch, which
// expands it through addArrayOfWheres under the "and not" boolean: every column entry is negated
// inside one nested group — `and not (not "b" = ? and not "c" = ?)` — where the raw builder's own
// whereNot nests twice (`and not (("b" = ? and "c" = ?))`).
func (r *OrmBuilder) WhereNot(query any, args ...any) contractsorm.EngineQuery {
	return r.applyWhereClause(query, args, core.BooleanAndNot)
}

// OrWhereNot mirrors Eloquent's Builder::orWhereNot (Builder.php:420): the same forms as WhereNot
// with the "or not" connector; the array form expands through addArrayOfWheres under the "or not"
// boolean, negating every column inside one group — `or not (not "b" = ? or not "c" = ?)`.
func (r *OrmBuilder) OrWhereNot(query any, args ...any) contractsorm.EngineQuery {
	return r.applyWhereClause(query, args, core.BooleanOrNot)
}

// applyWhereClause is the shared implementation for Where, OrWhere, WhereNot, and OrWhereNot.
// It routes array conditions through AddArrayOfWheres, routes ORM closures with a nil operator
// (1-arg or 3-arg with explicit nil operator) through addNestedWhereQuery carrying the outer model,
// rejects bare query builders with a nil operator (QuerySubqueryTypeInvalid), and adapts LHS and
// RHS subqueries separately so typed-nil LHS subqueries are rejected instead of rendering `<nil>`.
func (r *OrmBuilder) applyWhereClause(query any, args []any, boolean string) contractsorm.EngineQuery {
	if isArrayCondition(query) {
		r.query.AddArrayOfWheres(r.adaptArrayCondition(query), boolean)
		return r
	}

	operatorIsNil := len(args) == 0 || (len(args) >= 2 && args[0] == nil)
	if operatorIsNil {
		if callback, ok := nestedWhereCallback(query); ok {
			if callback == nil {
				return r
			}
			return r.addNestedWhereQuery(callback, boolean)
		}
		switch query.(type) {
		case contractsorm.EngineQuery, *querybuilder.Builder, interface {
			UnwrapBuilder() contractsorm.EngineQuery
		}:
			r.query.SetError(errors.QuerySubqueryTypeInvalid)
			return r
		}
		r.forwardWhere(query, args, boolean)
		return r
	}

	r.forwardWhere(r.adaptWhereColumn(query), r.adaptWhereArgs(args), boolean)
	return r
}

func (r *OrmBuilder) forwardWhere(column any, args []any, boolean string) {
	switch boolean {
	case core.BooleanOr:
		r.query.OrWhere(column, args...)
	case core.BooleanAndNot:
		r.query.WhereNot(column, args...)
	case core.BooleanOrNot:
		r.query.OrWhereNot(column, args...)
	default:
		r.query.Where(column, args...)
	}
}

// compileSubqueryBuilder prepares an isolated querybuilder.Builder representing this ORM query as
// a subquery, mirroring Laravel's Eloquent\Builder::toBase(): SoftDeletingScope, mounted
// ApplyScopes (with OR-regrouping), deferred wheres (WhereHas/OnlyTrashed), model table
// resolution, and throughSoftDelete are applied on an isolated clone while omitting
// read-only pivot_* / laravel_through_key aliases. A Raw() query preserves its raw SQL and bindings
// verbatim. The receiver is never mutated.
func (r *OrmBuilder) compileSubqueryBuilder() (*querybuilder.Builder, error) {
	if r == nil || r.query == nil {
		return nil, errors.QuerySubqueryTypeInvalid
	}
	if err := r.err(); err != nil {
		return nil, err
	}

	target, err := r.effectiveConnectionBuilder()
	if err != nil {
		return nil, err
	}
	if target.query.State().RawSQLSet {
		compiled := target.fresh().query
		compiled.SetRawSQL(target.query.State().RawSQL, target.query.GetBindings())
		return compiled, nil
	}

	compiled, _, err := target.compileBuilder(compileModeRawSelect, true)
	if err != nil {
		return nil, err
	}
	if err := compiled.Error(); err != nil {
		return nil, err
	}

	return compiled, nil
}

// isTypedNil reports whether value is a non-nil interface holding a nil pointer, func, or interface.
// Slices and maps are intentionally excluded because a nil slice in WhereIn represents an empty list.
func isTypedNil(value any) bool {
	if value == nil {
		return false
	}
	rv := reflect.ValueOf(value)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Func, reflect.Interface:
		return rv.IsNil()
	default:
		return false
	}
}

// nestedWhereCallback unwraps a nested-where ORM closure carrying the outer model, including void
// `func(contractsorm.EngineQuery)` closures. A typed-nil closure returns `(nil, true)` so callers treat
// it as a safe no-op.
func nestedWhereCallback(query any) (func(contractsorm.EngineQuery) contractsorm.EngineQuery, bool) {
	switch cb := query.(type) {
	case func(contractsorm.EngineQuery) contractsorm.EngineQuery:
		return cb, true
	case contractsorm.RelationCallback:
		return cb, true
	case func(contractsorm.EngineQuery):
		if cb == nil {
			return nil, true
		}
		return func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			cb(q)
			return q
		}, true
	default:
		return nil, false
	}
}

// nestedWhereQueryCallback adapts an ORM nested-where closure for database/query's WhereNested
// path (used inside addArrayOfWheres tuples). The closure receives a child carrying the outer
// model without relationships, merges eager loads, propagates errors, and rejects typed-nil or
// foreign Query return values.
func (r *OrmBuilder) nestedWhereQueryCallback(cb func(contractsorm.EngineQuery) contractsorm.EngineQuery) func(*querybuilder.Builder) *querybuilder.Builder {
	return func(sub *querybuilder.Builder) *querybuilder.Builder {
		child := r.newQueryWithoutRelationships()
		result := cb(child)
		nested := child
		if result != nil {
			if isTypedNil(result) {
				sub.SetError(errors.QuerySubqueryTypeInvalid)
				return sub
			}
			unwrapped, ok := ormBuilderOf(result)
			if !ok || unwrapped == nil {
				if err := builderErrOf(result); err != nil {
					sub.SetError(err)
				} else {
					sub.SetError(errors.QuerySubqueryTypeInvalid)
				}
				return sub
			}
			nested = unwrapped
		}

		if nested.query == nil {
			if err := nested.err(); err != nil {
				sub.SetError(err)
			} else {
				sub.SetError(errors.QuerySubqueryTypeInvalid)
			}
			return sub
		}
		if nested != child {
			nested = nested.cloneInternal()
		}

		if nestedModel := nested.parentModel(); nestedModel != nil && !equalModelValue(nestedModel, r.parentModel()) {
			stampClosureModel(nested.query.State().Wheres, nestedModel)
		}
		for _, entry := range nested.eagerLoad {
			r.eagerLoad = relations.MergeEagerLoadEntry(r.eagerLoad, entry)
		}

		if err := nested.err(); err != nil {
			sub.SetError(err)
			return sub
		}

		return nested.query
	}
}

func (r *OrmBuilder) compileChildSubquery(target *OrmBuilder) (*querybuilder.Builder, error) {
	if target == nil {
		return nil, errors.QuerySubqueryTypeInvalid
	}
	counter := r.selfJoinCounter
	localCount := r.selfJoinCount
	if counter == nil {
		counter = &localCount
	}
	cp := *target
	if cp.selfJoinCount > *counter {
		*counter = cp.selfJoinCount
	}
	cp.selfJoinCounter = counter
	compiled, err := (&cp).compileSubqueryBuilder()
	if err != nil {
		return nil, err
	}
	if r.selfJoinCounter == nil {
		r.selfJoinCount = localCount
	}

	return compiled, nil
}

// subqueryCallback wraps an ORM subquery closure lazily for database/query. Wrapping lazily ensures
// database/query validates operators (InvalidOperator) before invoking the closure.
func (r *OrmBuilder) subqueryCallback(fn func(contractsorm.EngineQuery) contractsorm.EngineQuery) func(*querybuilder.Builder) *querybuilder.Builder {
	return func(sub *querybuilder.Builder) *querybuilder.Builder {
		eff, err := r.effectiveConnectionBuilder()
		if err != nil {
			sub.SetError(err)
			return sub
		}
		child := eff.fresh()
		res := fn(child)
		target := child
		if res != nil {
			if isTypedNil(res) {
				sub.SetError(errors.QuerySubqueryTypeInvalid)
				return sub
			}
			unwrapped, ok := ormBuilderOf(res)
			if !ok || unwrapped == nil {
				if err := builderErrOf(res); err != nil {
					sub.SetError(err)
				} else {
					sub.SetError(errors.QuerySubqueryTypeInvalid)
				}
				return sub
			}
			target = unwrapped
		}
		compiled, err := r.compileChildSubquery(target)
		if err != nil {
			sub.SetError(err)
			return sub
		}
		return compiled
	}
}

// adaptWhereColumn converts LHS subquery forms for database/query when a comparison operator is
// present. Unlike adaptSubqueryValue (which normalizes typed-nil RHS values to untyped nil for
// `IS NULL` / `QueryNilValueListNotAllowed`), typed-nil LHS subqueries remain typed-nil queryables
// so database/query rejects them with QuerySubqueryTypeInvalid rather than rendering `<nil>`.
func (r *OrmBuilder) adaptWhereColumn(column any) any {
	if column == nil {
		return nil
	}

	switch v := column.(type) {
	case func(contractsorm.EngineQuery) contractsorm.EngineQuery:
		if v == nil {
			return (func(*querybuilder.Builder) *querybuilder.Builder)(nil)
		}
		return r.subqueryCallback(v)
	case contractsorm.RelationCallback:
		if v == nil {
			return (func(*querybuilder.Builder) *querybuilder.Builder)(nil)
		}
		return r.subqueryCallback(v)
	case func(contractsorm.EngineQuery):
		if v == nil {
			return (func(*querybuilder.Builder) *querybuilder.Builder)(nil)
		}
		return r.subqueryCallback(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			v(q)
			return q
		})
	case contractsorm.EngineQuery:
		if isTypedNil(v) {
			return (*querybuilder.Builder)(nil)
		}
		target, ok := ormBuilderOf(v)
		if !ok || target == nil {
			err := builderErrOf(v)
			if err == nil {
				err = errors.QuerySubqueryTypeInvalid
			}
			return func(sub *querybuilder.Builder) *querybuilder.Builder {
				sub.SetError(err)
				return sub
			}
		}
		return func(sub *querybuilder.Builder) *querybuilder.Builder {
			compiled, err := r.compileChildSubquery(target)
			if err != nil {
				sub.SetError(err)
				return sub
			}
			return compiled
		}
	case interface {
		UnwrapBuilder() contractsorm.EngineQuery
	}:
		if isTypedNil(v) {
			return (*querybuilder.Builder)(nil)
		}
		inner := v.UnwrapBuilder()
		if inner == nil || isTypedNil(inner) {
			if err := builderErrOf(v); err != nil {
				return func(sub *querybuilder.Builder) *querybuilder.Builder {
					sub.SetError(err)
					return sub
				}
			}
			return (*querybuilder.Builder)(nil)
		}
		target, ok := ormBuilderOf(inner)
		if !ok || target == nil {
			err := builderErrOf(inner)
			if err == nil {
				err = builderErrOf(v)
			}
			if err == nil {
				err = errors.QuerySubqueryTypeInvalid
			}
			return func(sub *querybuilder.Builder) *querybuilder.Builder {
				sub.SetError(err)
				return sub
			}
		}
		return func(sub *querybuilder.Builder) *querybuilder.Builder {
			compiled, err := r.compileChildSubquery(target)
			if err != nil {
				sub.SetError(err)
				return sub
			}
			return compiled
		}
	case *querybuilder.Builder:
		if v == nil {
			return v
		}
		return r.rebindSubqueryBuilderForModelConn(v)
	case func(*querybuilder.Builder) *querybuilder.Builder:
		if v == nil {
			return v
		}
		return r.rebindSubqueryCallbackForModelConn(v)
	}

	return column
}

// adaptSubqueryValue converts ORM subquery forms (closures and Query/RelationQuery builders) into
// lazy database/query subquery callbacks while preserving scalar values, slices, expressions, and
// native database/query builders. Typed-nil subquery values normalize to untyped nil.
func (r *OrmBuilder) adaptSubqueryValue(value any) any {
	if value == nil {
		return nil
	}

	switch v := value.(type) {
	case func(contractsorm.EngineQuery) contractsorm.EngineQuery:
		if v == nil {
			return nil
		}
		return r.subqueryCallback(v)
	case contractsorm.RelationCallback:
		if v == nil {
			return nil
		}
		return r.subqueryCallback(v)
	case func(contractsorm.EngineQuery):
		if v == nil {
			return nil
		}
		return r.subqueryCallback(func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			v(q)
			return q
		})
	case contractsorm.EngineQuery:
		if isTypedNil(v) {
			return nil
		}
		target, ok := ormBuilderOf(v)
		if !ok || target == nil {
			err := builderErrOf(v)
			if err == nil {
				err = errors.QuerySubqueryTypeInvalid
			}
			return func(sub *querybuilder.Builder) *querybuilder.Builder {
				sub.SetError(err)
				return sub
			}
		}
		return func(sub *querybuilder.Builder) *querybuilder.Builder {
			compiled, err := r.compileChildSubquery(target)
			if err != nil {
				sub.SetError(err)
				return sub
			}
			return compiled
		}
	case interface {
		UnwrapBuilder() contractsorm.EngineQuery
	}:
		if isTypedNil(v) {
			return nil
		}
		inner := v.UnwrapBuilder()
		if inner == nil || isTypedNil(inner) {
			if err := builderErrOf(v); err != nil {
				return func(sub *querybuilder.Builder) *querybuilder.Builder {
					sub.SetError(err)
					return sub
				}
			}
			return nil
		}
		target, ok := ormBuilderOf(inner)
		if !ok || target == nil {
			err := builderErrOf(inner)
			if err == nil {
				err = builderErrOf(v)
			}
			if err == nil {
				err = errors.QuerySubqueryTypeInvalid
			}
			return func(sub *querybuilder.Builder) *querybuilder.Builder {
				sub.SetError(err)
				return sub
			}
		}
		return func(sub *querybuilder.Builder) *querybuilder.Builder {
			compiled, err := r.compileChildSubquery(target)
			if err != nil {
				sub.SetError(err)
				return sub
			}
			return compiled
		}
	case *querybuilder.Builder:
		if v == nil {
			return nil
		}
		return r.rebindSubqueryBuilderForModelConn(v)
	case func(*querybuilder.Builder) *querybuilder.Builder:
		if v == nil {
			return nil
		}
		return r.rebindSubqueryCallbackForModelConn(v)
	}

	return value
}

func (r *OrmBuilder) rebindSubqueryBuilderForModelConn(v *querybuilder.Builder) any {
	if r.explicitConnection || r.InTransaction() {
		return v
	}
	connection := r.getModelConnection()
	if connection == "" || connection == r.dbConfig.Connection {
		return v
	}
	return func(sub *querybuilder.Builder) *querybuilder.Builder {
		eff, err := r.effectiveConnectionBuilder()
		if err != nil {
			sub.SetError(err)
			return sub
		}
		if eff == r || v.Grammar() != r.queryGrammar {
			return v
		}
		return v.RebindGrammar(eff.queryGrammar, eff.components.Processor, eff.dbConfig.Driver)
	}
}

func (r *OrmBuilder) rebindSubqueryCallbackForModelConn(fn func(*querybuilder.Builder) *querybuilder.Builder) any {
	if r.explicitConnection || r.InTransaction() {
		return fn
	}
	connection := r.getModelConnection()
	if connection == "" || connection == r.dbConfig.Connection {
		return fn
	}
	return func(sub *querybuilder.Builder) *querybuilder.Builder {
		eff, err := r.effectiveConnectionBuilder()
		if err != nil {
			sub.SetError(err)
			return sub
		}
		seed := sub
		if eff != r && eff.query != nil {
			seed = eff.query.ForSubQuery()
		}
		return fn(seed)
	}
}

func (r *OrmBuilder) adaptWhereArgs(args []any) []any {
	if len(args) == 0 {
		return args
	}
	adapted := make([]any, len(args))
	for i, arg := range args {
		adapted[i] = r.adaptSubqueryValue(arg)
	}
	return adapted
}

// adaptArrayCondition copies an array-of-wheres condition (map[string]any or []any of tuples) and
// adapts nested array conditions, nested-where closures, LHS subqueries, and RHS subqueries inside
// it without mutating the caller's map or slices.
func (r *OrmBuilder) adaptArrayCondition(condition any) any {
	switch values := condition.(type) {
	case map[string]any:
		adapted := make(map[string]any, len(values))
		for k, v := range values {
			adapted[k] = r.adaptSubqueryValue(v)
		}
		return adapted
	case []any:
		adapted := make([]any, len(values))
		for i, item := range values {
			pair, ok := item.([]any)
			if !ok || len(pair) == 0 {
				adapted[i] = item
				continue
			}
			copied := make([]any, len(pair))
			if isArrayCondition(pair[0]) {
				copied[0] = r.adaptArrayCondition(pair[0])
				copy(copied[1:], pair[1:])
				adapted[i] = copied
				continue
			}

			pairOperatorIsNil := len(pair) == 1 || (len(pair) >= 3 && pair[1] == nil)
			if pairOperatorIsNil {
				if cb, ok := nestedWhereCallback(pair[0]); ok {
					if cb == nil {
						copied[0] = (func(*querybuilder.Builder) *querybuilder.Builder)(nil)
					} else {
						copied[0] = r.nestedWhereQueryCallback(cb)
					}
				} else {
					switch pair[0].(type) {
					case contractsorm.EngineQuery, *querybuilder.Builder, interface {
						UnwrapBuilder() contractsorm.EngineQuery
					}:
						copied[0] = (*querybuilder.Builder)(nil)
					default:
						copied[0] = pair[0]
					}
				}
				copy(copied[1:], pair[1:])
				adapted[i] = copied
				continue
			}

			copied[0] = r.adaptWhereColumn(pair[0])
			for j := 1; j < len(pair); j++ {
				copied[j] = r.adaptSubqueryValue(pair[j])
			}
			adapted[i] = copied
		}
		return adapted
	default:
		return condition
	}
}
func (r *OrmBuilder) WhereNotNull(column string) contractsorm.EngineQuery {
	r.query.WhereNull(column, core.BooleanAnd, true)

	return r
}

// WhereNull mirrors Builder::whereNull; WhereNotNull and OrWhereNull are the same call with the
// negation and the connector changed.
func (r *OrmBuilder) WhereNull(column string) contractsorm.EngineQuery {
	r.query.WhereNull(column, core.BooleanAnd, false)

	return r
}

func (r *OrmBuilder) WithoutEvents() contractsorm.EngineQuery {
	next := r.cloneInternal()
	next.withoutEvents = true

	return next
}

func (r *OrmBuilder) InternalClone() contractsorm.EngineQuery {
	return r.cloneInternal()
}

func (r *OrmBuilder) WithoutTouching() contractsorm.EngineQuery {
	next := r.cloneInternal()
	next.ignoringAllTouch = true

	return next
}

func (r *OrmBuilder) WithoutTouchingOn(models ...any) contractsorm.EngineQuery {
	next := r.cloneInternal()
	next.addIgnoringTouchTypes(databaseorm.ModelTypesOf(models...)...)

	return next
}

func (r *OrmBuilder) addIgnoringTouchTypes(types ...reflect.Type) {
	if len(types) == 0 {
		return
	}
	merged := slices.Clone(r.ignoringTouchTypes)
	for _, t := range types {
		if t != nil && !slices.Contains(merged, t) {
			merged = append(merged, t)
		}
	}
	r.ignoringTouchTypes = merged
}

func (r *OrmBuilder) WithoutTimestamps() contractsorm.EngineQuery {
	next := r.cloneInternal()
	next.withoutTimestamps = 1

	return next
}

func (r *OrmBuilder) UsesTimestamps() bool {
	return r.usesTimestamps(r.parentModel())
}

func (r *OrmBuilder) usesTimestamps(model any) bool {
	if r.withoutTimestamps > 0 {
		return false
	}

	value := reflect.ValueOf(model)
	for value.IsValid() && value.Kind() == reflect.Pointer {
		if value.IsNil() {
			return true
		}

		value = value.Elem()
	}
	if !value.IsValid() || value.Kind() != reflect.Struct {
		return true
	}

	aware, ok := value.Interface().(contractsorm.ModelWithTimestamps)

	return !ok || aware.UsesTimestamps()
}

func (r *OrmBuilder) addNestedWhereQuery(callback func(contractsorm.EngineQuery) contractsorm.EngineQuery, boolean string) contractsorm.EngineQuery {
	child := r.newQueryWithoutRelationships()
	result := callback(child)
	nested := child
	if result != nil {
		if isTypedNil(result) {
			if r.err() == nil {
				return r.withError(errors.QuerySubqueryTypeInvalid)
			}
			return r
		}
		unwrapped, ok := ormBuilderOf(result)
		if !ok || unwrapped == nil {
			if r.err() == nil {
				if err := builderErrOf(result); err != nil {
					return r.withError(err)
				}
				return r.withError(errors.QuerySubqueryTypeInvalid)
			}
			return r
		}
		nested = unwrapped
	}

	if nested.query == nil {
		if err := nested.err(); err != nil {
			return r.withError(err)
		}
		return r.withError(errors.QuerySubqueryTypeInvalid)
	}
	if nested != child {
		nested = nested.cloneInternal()
	}

	if nestedModel := nested.parentModel(); nestedModel != nil && !equalModelValue(nestedModel, r.parentModel()) {
		stampClosureModel(nested.query.State().Wheres, nestedModel)
	}

	for _, entry := range nested.eagerLoad {
		r.eagerLoad = relations.MergeEagerLoadEntry(r.eagerLoad, entry)
	}

	if err := nested.err(); err != nil {
		if r.err() == nil {
			return r.withError(err)
		}

		return r
	}

	r.query.AddNestedWhereQuery(nested.query, boolean)

	return r
}

// newQueryWithoutRelationships builds the query Eloquent's Builder::where() hands a closure: the
// same model and connection, with none of this query's wheres or eager loads.
func (r *OrmBuilder) newQueryWithoutRelationships() *OrmBuilder {
	child := r.fresh()
	child.model = r.model
	child.targetModel = r.targetModel
	child.scopes = append([]mountedScope(nil), r.scopes...)
	child.removedScopes = append([]string(nil), r.removedScopes...)
	child.scopesApplied = r.scopesApplied
	child.omit = append([]string(nil), r.omit...)
	child.withZero = append([]string(nil), r.withZero...)
	child.withoutEvents = r.withoutEvents
	child.withoutTimestamps = r.withoutTimestamps
	child.withoutTouch = r.withoutTouch
	child.ignoringAllTouch = r.ignoringAllTouch
	child.ignoringTouchTypes = slices.Clone(r.ignoringTouchTypes)
	child.explicitConnection = r.explicitConnection
	child.existenceAlias = r.existenceAlias
	child.pendingAttributes = maps.Clone(r.pendingAttributes)
	child.relation = r.relation.clone()

	return child
}

func (r *OrmBuilder) addWhere(where contractsdriver.Where) contractsorm.EngineQuery {
	boolean := core.BooleanAnd
	if where.Or {
		boolean = core.BooleanOr
	}

	r.applySingleWhere(r.query, where, boolean)

	return r
}

// bindConnection resolves a model's declared connection without mutating the receiver.
func (r *OrmBuilder) bindConnection() *OrmBuilder {
	query, err := r.refreshConnection()
	if err != nil {
		return r.cloneInternal().withError(err).(*OrmBuilder)
	}

	return query
}

func (r *OrmBuilder) createWith(origModel, dest any) error {
	pendingZeroCols, err := r.applyDefaultsAndPendingAttributes(dest)
	if err != nil {
		return err
	}
	query := r.withZeroColumns(pendingZeroCols)

	if dest, err = query.savingWith(origModel, dest); err != nil {
		return err
	}
	if err := query.applyUniqueIdsToDest(dest); err != nil {
		return err
	}
	if dest, err = query.creatingWith(origModel, dest); err != nil {
		return err
	}

	inserted, err := query.execInsert(dest)
	if err != nil {
		return err
	}

	if inserted {
		if err := query.createdWith(origModel, dest); err != nil {
			return err
		}
	}
	if _, err := query.savedWith(origModel, dest); err != nil {
		return err
	}

	if !query.withoutTouch {
		if err := query.touchOwners(dest); err != nil {
			return err
		}
	}

	return nil
}

func (r *OrmBuilder) applyUniqueIdsToDest(dest any) error {
	if dest == nil {
		return nil
	}

	if mapping, ok := dest.(map[string]any); ok {
		return r.applyMapUniqueIds(mapping)
	}

	reflected := indirectValue(reflect.ValueOf(dest))
	if !reflected.IsValid() {
		return nil
	}

	switch reflected.Kind() {
	case reflect.Slice, reflect.Array:
		for index := 0; index < reflected.Len(); index++ {
			item := reflected.Index(index)
			if item.Kind() == reflect.Interface && !item.IsNil() {
				item = item.Elem()
			}
			if item.Kind() == reflect.Map {
				if m, ok := item.Interface().(map[string]any); ok {
					if err := r.applyMapUniqueIds(m); err != nil {
						return err
					}
				}
				continue
			}
			if item.Kind() == reflect.Struct && item.CanAddr() {
				item = item.Addr()
			}
			if err := r.applyUniqueIdsToDest(item.Interface()); err != nil {
				return err
			}
		}
		return nil
	case reflect.Struct:
		if !reflected.CanSet() {
			return nil
		}
		schema, err := parseSchemaWithTable(dest, r.declaredTable())
		if err != nil {
			return err
		}
		return r.applyStructUniqueIds(reflected, schema, dest)
	}

	return nil
}

func (r *OrmBuilder) applyMapUniqueIds(mapping map[string]any) error {
	model := r.parentModel()
	u, ok := asModelWithUniqueIds(model)
	if !ok || !u.UsesUniqueIds() {
		return nil
	}
	schema := r.insertSchema()
	for _, rawCol := range uniqueIdColumnsFor(u, schema) {
		col := resolveInsertColumn(schema, rawCol)
		if val, exists := mapping[col]; exists && val != nil && !emptyKeyValue(val) {
			continue
		}
		if schema != nil {
			if field, exists := schema.FieldsByDBName[col]; exists {
				if val, hasName := mapping[field.Name]; hasName && val != nil && !emptyKeyValue(val) {
					continue
				}
			}
		}
		mapping[col] = u.NewUniqueId()
	}

	return nil
}

func (r *OrmBuilder) createdWith(origModel, dest any) error {
	if isSlice(dest) {
		return nil
	}

	_, err := r.event(contractsorm.EventCreated, origModel, dest)

	return err
}

func (r *OrmBuilder) creatingWith(origModel, dest any) (any, error) {
	if isSlice(dest) {
		return dest, nil
	}

	return r.event(contractsorm.EventCreating, origModel, dest)
}

func (r *OrmBuilder) event(event contractsorm.EventType, model, dest any) (any, error) {
	if r.withoutEvents {
		return dest, nil
	}

	instance := NewEvent(r, model, dest)
	if err := r.dispatch(event, model, dest, instance); err != nil {
		return instance.dest, err
	}

	return instance.dest, nil
}

func resolveDispatchesEvents(target any) (contractsorm.DispatchesEvents, bool) {
	if target == nil {
		return nil, false
	}
	if de, ok := target.(contractsorm.DispatchesEvents); ok {
		return de, true
	}
	rv := reflect.ValueOf(target)
	for rv.Kind() == reflect.Pointer || rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			return nil, false
		}
		rv = rv.Elem()
	}
	if rv.IsValid() && rv.Kind() == reflect.Struct {
		if de, ok := rv.Interface().(contractsorm.DispatchesEvents); ok {
			return de, true
		}
		ptr := reflect.New(rv.Type())
		ptr.Elem().Set(rv)
		if de, ok := ptr.Interface().(contractsorm.DispatchesEvents); ok {
			return de, true
		}
	}

	return nil, false
}

// dispatch runs the handlers registered for one event: first DispatchesEvents()[event] on the
// model (if declared), and then every matching Observer registered for that model type in
// registration order, deduplicating when model and dest share the same struct type.
func (r *OrmBuilder) dispatch(event contractsorm.EventType, model, dest any, instance *Event) error {
	var targets []any
	var seenTypes []reflect.Type
	addTarget := func(candidate any) {
		if candidate == nil {
			return
		}
		st := indirectStructType(reflect.TypeOf(candidate))
		if st == nil {
			return
		}
		if slices.Contains(seenTypes, st) {
			return
		}
		seenTypes = append(seenTypes, st)
		targets = append(targets, candidate)
	}

	// Prefer dest when dest is a struct/pointer-to-struct so DispatchesEvents() sees dest's state;
	// fall back to or include model when dest is a map or a distinct model type.
	addTarget(dest)
	addTarget(model)

	for _, target := range targets {
		if dispatchesEvents, ok := resolveDispatchesEvents(target); ok {
			if handler, exists := dispatchesEvents.DispatchesEvents()[event]; exists && handler != nil {
				if err := handler(instance); err != nil {
					return err
				}
			}
		}

		for _, observer := range r.getObservers(target) {
			if observerEvent := getObserverEvent(event, observer); observerEvent != nil {
				if err := observerEvent(instance); err != nil {
					return err
				}
			}
		}
	}

	return nil
}

func (r *OrmBuilder) deletingWith(origModel, dest any) error {
	if !r.hasPrimaryKey(dest) {
		return nil
	}

	_, err := r.event(contractsorm.EventDeleting, origModel, dest)

	return err
}

func (r *OrmBuilder) deletedWith(origModel, dest any) error {
	if !r.hasPrimaryKey(dest) {
		return nil
	}

	_, err := r.event(contractsorm.EventDeleted, origModel, dest)

	return err
}

// BuilderErr reports the first deferred error recorded on the underlying SQL builder.
func (r *OrmBuilder) BuilderErr() error {
	return r.err()
}

// SetExplicitConnection marks this builder as pinned to an explicit connection selected via
// orm.Connection(name), suppressing automatic per-model Connection() switching on top-level
// queries while still allowing fresh child relation queries to resolve their own Connection().
func (r *OrmBuilder) SetExplicitConnection(explicit bool) *OrmBuilder {
	r.explicitConnection = explicit

	return r
}

// NewSessionQuery creates an isolated session query preserving connection, transaction, context,
// and session-level behavioral flags (withoutEvents, withoutTimestamps, withoutTouch,
// explicitConnection, UseWritePdo) with clean model, targetModel, scopes, and SQL clauses.
func (r *OrmBuilder) NewSessionQuery() contractsorm.EngineQuery {
	if r == nil {
		return nil
	}
	q := r.fresh()
	q.withoutEvents = r.withoutEvents
	q.withoutTimestamps = r.withoutTimestamps
	q.withoutTouch = r.withoutTouch
	q.explicitConnection = r.explicitConnection
	if err := r.err(); err != nil {
		q.withError(err)
	}

	return q
}

// err returns the first deferred error recorded on the underlying SQL builder.
func (r *OrmBuilder) err() error {
	if r == nil || r.query == nil {
		return nil
	}

	return r.query.Error()
}

// effectiveConnectionBuilder resolves a model's declared connection without mutating the receiver.
func (r *OrmBuilder) effectiveConnectionBuilder() (*OrmBuilder, error) {
	return r.refreshConnection()
}

// withError records a condition error on the underlying query builder, preserving any earlier error.
func (r *OrmBuilder) withError(err error) contractsorm.EngineQuery {
	if err == nil || r.err() != nil {
		return r
	}
	if r.query == nil {
		r.query = querybuilder.NewBuilder(r.queryGrammar)
	}
	r.query.SetError(err)

	return r
}

// forTarget resolves a destination's model (when r.model is unset) and connection without mutating
// the caller's receiver.
func (r *OrmBuilder) forTarget(dest any) *OrmBuilder {
	target := r
	if target.model == nil && dest != nil {
		if m, err := modelToStruct(dest); err == nil && m != nil {
			shallow := *target
			shallow.model = m
			target = &shallow
		}
	}

	return target.bindConnection()
}

// forReadTarget preserves an already-bound model or explicit table when dest is an output DTO,
// scalar, or slice buffer (Scan, CursorPaginate, ToSql.Pluck, ToSql.Sum), falling back to
// forTarget(dest) only when neither model nor FROM table has been set.
func (r *OrmBuilder) forReadTarget(dest any) *OrmBuilder {
	if r.parentModel() == nil && (r.query == nil || r.query.State().From == nil) {
		return r.forTarget(dest)
	}

	return r.bindConnection()
}

// --- Eloquent\Builder 1:1 accessors & hooks -----------------------------------------------------

// GetQuery returns the underlying SQL query builder, mirroring Eloquent's Builder::getQuery().
func (r *OrmBuilder) GetQuery() *querybuilder.Builder {
	return r.query
}

// SetQuery replaces the underlying SQL query builder, mirroring Eloquent's Builder::setQuery().
func (r *OrmBuilder) SetQuery(query *querybuilder.Builder) *OrmBuilder {
	r.query = query

	return r
}

// ToBase returns an isolated SQL query builder with pending scopes applied, mirroring Eloquent's
// Builder::toBase() (`$this->applyScopes()->getQuery()`).
func (r *OrmBuilder) ToBase() *querybuilder.Builder {
	compiled, err := r.compileSubqueryBuilder()
	if err != nil {
		fallback := querybuilder.NewBuilder(r.queryGrammar)
		fallback.SetDriver(r.dbConfig.Driver)
		fallback.SetError(err)
		return fallback
	}

	return compiled
}

// GetModel returns the model instance being queried, mirroring Eloquent's Builder::getModel().
func (r *OrmBuilder) GetModel() any {
	return r.parentModel()
}

// SetModel sets a model instance for the model being queried, mirroring Eloquent's
// Builder::setModel().
func (r *OrmBuilder) SetModel(model any) *OrmBuilder {
	r.model = model

	return r
}

// GetEagerLoads returns a copy of the relationships queued for eager loading, mirroring Eloquent's
// Builder::getEagerLoads().
func (r *OrmBuilder) GetEagerLoads() []eagerLoadEntry {
	if len(r.eagerLoad) == 0 {
		return nil
	}

	return append([]eagerLoadEntry(nil), r.eagerLoad...)
}

// SetEagerLoads replaces the relationships queued for eager loading, mirroring Eloquent's
// Builder::setEagerLoads().
func (r *OrmBuilder) SetEagerLoads(eagerLoad []eagerLoadEntry) *OrmBuilder {
	if len(eagerLoad) == 0 {
		r.eagerLoad = nil
	} else {
		r.eagerLoad = append([]eagerLoadEntry(nil), eagerLoad...)
	}

	return r
}

// WithoutEagerLoads clears every relationship queued for eager loading, mirroring Eloquent's
// Builder::withoutEagerLoads().
func (r *OrmBuilder) WithoutEagerLoads() contractsorm.EngineQuery {
	r.eagerLoad = nil

	return r
}

// OnDelete registers a custom delete handler on this builder, mirroring Eloquent's
// Builder::onDelete().
func (r *OrmBuilder) OnDelete(callback func(contractsorm.EngineQuery) (*contractsdb.Result, error)) {
	if callback == nil {
		r.onDelete = nil

		return
	}

	r.onDelete = func(query *OrmBuilder, origModel, dest any) (*contractsdb.Result, error) {
		target := query
		if query.query != nil && (dest != nil || origModel != nil) {
			cloned := query.cloneInternal()
			if cloned.applyDeleteKeyWhere(cloned.query, origModel, dest) {
				target = cloned
			}
		}

		return callback(target)
	}
}

// AfterQuery registers a callback to be invoked on hydrated results, mirroring Eloquent's
// Builder::afterQuery().
func (r *OrmBuilder) AfterQuery(callback func(dest any) error) contractsorm.EngineQuery {
	if callback == nil {
		return r
	}

	r.afterQueryCallbacks = append(r.afterQueryCallbacks, func(_ *OrmBuilder, dest any) error {
		return callback(dest)
	})

	return r
}

// ApplyAfterQueryCallbacks runs every registered after-query callback over dest, mirroring
// Eloquent's Builder::applyAfterQueryCallbacks().
func (r *OrmBuilder) ApplyAfterQueryCallbacks(dest any) error {
	for _, callback := range r.afterQueryCallbacks {
		if callback == nil {
			continue
		}
		if err := callback(r, dest); err != nil {
			return err
		}
	}

	return nil
}

// OnClone registers a callback invoked whenever this builder is cloned, mirroring Eloquent's
// Builder::onClone().
func (r *OrmBuilder) OnClone(callback func(contractsorm.EngineQuery)) contractsorm.EngineQuery {
	if callback == nil {
		return r
	}

	next := make([]onCloneEntry, len(r.onCloneCallbacks)+1)
	copy(next, r.onCloneCallbacks)
	next[len(r.onCloneCallbacks)] = onCloneEntry{
		fn: func(cloned *OrmBuilder) {
			callback(cloned)
		},
	}
	r.onCloneCallbacks = next

	return r
}

// Pipe passes the builder to callback and returns its result, or the receiver when callback is nil
// or returns nil, mirroring Laravel's BuildsQueries::pipe().
func (r *OrmBuilder) Pipe(callback func(contractsorm.EngineQuery) any) any {
	if callback != nil {
		if result := callback(r); result != nil && !isTypedNil(result) {
			return result
		}
	}

	return r
}

func (r *OrmBuilder) forceDeletingWith(origModel, dest any) error {
	if !r.hasPrimaryKey(dest) {
		return nil
	}

	_, err := r.event(contractsorm.EventForceDeleting, origModel, dest)

	return err
}

func (r *OrmBuilder) forceDeletedWith(origModel, dest any) error {
	if !r.hasPrimaryKey(dest) {
		return nil
	}

	_, err := r.event(contractsorm.EventForceDeleted, origModel, dest)

	return err
}

func (r *OrmBuilder) getModelConnection() string {
	return declaredConnectionName(r.parentModel())
}

func (r *OrmBuilder) getObservers(dest any) []contractsorm.Observer {
	destType := indirectStructType(reflect.TypeOf(dest))
	if destType == nil {
		return nil
	}

	var matched []contractsorm.Observer
	for _, entry := range r.observersSnapshot() {
		if entry.Observer == nil {
			continue
		}
		modelType := indirectStructType(reflect.TypeOf(entry.Model))
		if modelType == nil {
			continue
		}
		if destType.PkgPath() == modelType.PkgPath() && destType.Name() == modelType.Name() {
			matched = append(matched, entry.Observer)
		}
	}

	return matched
}

func (r *OrmBuilder) getObserver(dest any) contractsorm.Observer {
	if observers := r.getObservers(dest); len(observers) > 0 {
		return observers[0]
	}

	return nil
}

func (r *OrmBuilder) new(tx *sql.Tx) *OrmBuilder {
	query := r.fresh()
	query.tx = tx
	if tx == nil {
		query.txManager = nil
		query.txRecord = nil
	} else if tx == r.tx && r.txManager != nil {
		query.txManager = r.txManager
		query.txRecord = r.txRecord
	} else {
		query.txManager, query.txRecord = newOrmTxManager(tx)
	}
	query.copyStateFrom(r)
	query.query = r.query.Clone()
	r.notifyInternalDerive(query)

	return query
}

func (r *OrmBuilder) fresh() *OrmBuilder {
	query := NewOrmBuilder(r.ctx, r.config, r.dbConfig, r.writer, r.tx, r.grammar, r.log, r.observersSnapshot(), r.telemetryResolver, r.components)
	query.connection = r.connection
	query.ignoringAllTouch = r.ignoringAllTouch
	query.ignoringTouchTypes = slices.Clone(r.ignoringTouchTypes)
	query.selfJoinCounter = r.selfJoinCounter
	if r.tx != nil && r.txManager != nil {
		query.txManager = r.txManager
		query.txRecord = r.txRecord
	}
	if len(r.queries) > 0 {
		maps.Copy(query.queries, r.queries)
	}
	if r.query != nil && r.query.State().UseWritePdo {
		query.query.UseWritePdo()
	}

	return query
}

func (r *OrmBuilder) refreshConnection() (*OrmBuilder, error) {
	if r.explicitConnection || r.InTransaction() {
		return r, nil
	}

	connection := r.getModelConnection()
	if connection == "" || connection == r.dbConfig.Connection {
		return r, nil
	}

	query, ok := r.queries[connection]
	if (!ok || !query.ConnectionIsCurrent()) && r.config == nil {
		return r, nil
	}

	nextQueries := maps.Clone(r.queries)
	if nextQueries == nil {
		nextQueries = make(map[string]*OrmBuilder)
	}
	observers := r.observersSnapshot()
	if !ok || !query.ConnectionIsCurrent() {
		var err error
		query, _, err = BuildQuery(context.Background(), r.config, connection, r.log, observers, r.telemetryResolver)
		if err != nil {
			return nil, err
		}

		nextQueries[connection] = query
	}

	rebound := *query
	rebound.owned = false
	rebound.ctx = r.ctx
	rebound.mutex = &sync.Mutex{}
	rebound.modelToObserver = nil
	rebound.observerStore = &observerRegistry{entries: observers}
	rebound.components = rebound.components.WithContext(r.ctx)
	rebound.queryGrammar = rebound.components.Grammar
	rebound.copyStateFrom(r)
	rebound.queries = nextQueries
	rebound.query = r.query.RebindGrammar(rebound.queryGrammar, rebound.components.Processor, rebound.dbConfig.Driver)
	r.notifyInternalDerive(&rebound)

	return &rebound, nil
}

func (r *OrmBuilder) copyStateFrom(src *OrmBuilder) {
	r.model = src.model
	r.targetModel = src.targetModel
	r.scopesApplied = src.scopesApplied
	r.onDelete = src.onDelete
	r.explicitConnection = src.explicitConnection
	r.withoutEvents = src.withoutEvents
	r.withoutTimestamps = src.withoutTimestamps
	r.withoutTouch = src.withoutTouch
	r.ignoringAllTouch = src.ignoringAllTouch
	r.existenceAlias = src.existenceAlias
	r.selfJoinCount = src.selfJoinCount
	r.selfJoinCounter = src.selfJoinCounter
	r.cloneSlicesFrom(src)
}

func (r *OrmBuilder) cloneSlicesFrom(src *OrmBuilder) {
	r.mutex = &sync.Mutex{}
	r.modelToObserver = nil
	r.observerStore = &observerRegistry{entries: src.observersSnapshot()}
	if src.queries != nil {
		r.queries = maps.Clone(src.queries)
	}
	r.eagerLoad = slices.Clone(src.eagerLoad)
	r.scopes = slices.Clone(src.scopes)
	r.removedScopes = slices.Clone(src.removedScopes)
	r.afterQueryCallbacks = slices.Clone(src.afterQueryCallbacks)
	r.onCloneCallbacks = slices.Clone(src.onCloneCallbacks)
	r.omit = slices.Clone(src.omit)
	r.withZero = slices.Clone(src.withZero)
	r.ignoringTouchTypes = slices.Clone(src.ignoringTouchTypes)
	r.pendingAttributes = maps.Clone(src.pendingAttributes)
	r.relation = src.relation.clone()
}

func (r *OrmBuilder) restoredWith(origModel, dest any) error {
	_, err := r.event(contractsorm.EventRestored, origModel, dest)

	return err
}

func (r *OrmBuilder) restoringWith(origModel, dest any) error {
	_, err := r.event(contractsorm.EventRestoring, origModel, dest)

	return err
}

func (r *OrmBuilder) retrieved(dest any) error {
	return r.retrievedWith(r.model, dest)
}

func (r *OrmBuilder) retrievedWith(origModel, dest any) error {
	if err := r.applyEagerLoads(dest); err != nil {
		return err
	}
	if r.withoutEvents || dest == nil {
		return nil
	}
	if isSlice(dest) {
		rv := reflect.Indirect(reflect.ValueOf(dest))
		if !rv.IsValid() || (rv.Kind() != reflect.Slice && rv.Kind() != reflect.Array) || rv.Len() == 0 {
			return nil
		}
		elemType := rv.Type().Elem()
		isPtrElem := elemType.Kind() == reflect.Pointer
		structType := elemType
		if isPtrElem {
			structType = elemType.Elem()
		}
		if structType.Kind() != reflect.Struct || isColumnType(structType) {
			return nil
		}
		for i := 0; i < rv.Len(); i++ {
			elem := rv.Index(i)
			var elemPtr any
			if isPtrElem {
				if elem.IsNil() {
					continue
				}
				elemPtr = elem.Interface()
			} else if elem.CanAddr() {
				elemPtr = elem.Addr().Interface()
			} else {
				cp := reflect.New(structType)
				cp.Elem().Set(elem)
				elemPtr = cp.Interface()
			}
			updated, err := r.event(contractsorm.EventRetrieved, origModel, elemPtr)
			if err != nil {
				return err
			}
			if !isPtrElem && elem.CanSet() && updated != nil && updated != elemPtr {
				if uv := reflect.Indirect(reflect.ValueOf(updated)); uv.IsValid() && uv.Type() == structType {
					elem.Set(uv)
				}
			}
		}

		return nil
	}

	if st := indirectStructType(reflect.TypeOf(dest)); st == nil || isColumnType(st) {
		return nil
	}

	_, err := r.event(contractsorm.EventRetrieved, origModel, dest)

	return err
}

func (r *OrmBuilder) savedWith(origModel, dest any) (any, error) {
	if isSlice(dest) {
		return dest, nil
	}

	return r.event(contractsorm.EventSaved, origModel, dest)
}

func (r *OrmBuilder) savingWith(origModel, dest any) (any, error) {
	if isSlice(dest) {
		return dest, nil
	}

	return r.event(contractsorm.EventSaving, origModel, dest)
}

func (r *OrmBuilder) Clone() contractsorm.EngineQuery {
	return r.clone()
}

// WithTargetModel binds a fallback target model struct type on an internal copy without setting
// r.model (which serves as origModel for Event.GetOriginal / Event.IsDirty) and without firing
// user-registered OnClone callbacks. Non-struct generic type parameters return a guarded builder
// reporting OrmQueryTypeMustBeStruct.
func (r *OrmBuilder) WithTargetModel(target reflect.Type) contractsorm.EngineQuery {
	if r == nil {
		return nil
	}
	if target == nil || target.Kind() != reflect.Struct {
		name := "<nil>"
		if target != nil {
			name = target.String()
		}
		return r.guardedQuery(errors.OrmQueryTypeMustBeStruct.Args(name))
	}
	if r.err() != nil {
		return r
	}

	next := r.cloneInternal()
	next.targetModel = reflect.New(target).Interface()
	if !next.InTransaction() {
		next = next.bindConnection()
	}

	return next
}

func (r *OrmBuilder) clone() *OrmBuilder {
	query := *r
	query.owned = false
	query.cloneSlicesFrom(r)
	if r.query != nil {
		query.query = r.query.Clone()
	}
	for _, entry := range r.onCloneCallbacks {
		if entry.fn != nil {
			entry.fn(&query)
		}
	}

	return &query
}

func (r *OrmBuilder) notifyInternalDerive(derived *OrmBuilder) {
	for _, entry := range r.onCloneCallbacks {
		if entry.token != 0 && entry.fn != nil {
			entry.fn(derived)
		}
	}
}

// cloneInternal performs an internal defensive copy-on-write without invoking user-registered
// OnClone callbacks (matching Eloquent paths that mutate or inspect a query in PHP without calling
// `clone $this`, while preserving Go's receiver immutability and callScope lineage tracking).
func (r *OrmBuilder) cloneInternal() *OrmBuilder {
	query := *r
	query.owned = false
	query.cloneSlicesFrom(r)
	if r.query != nil {
		query.query = r.query.Clone()
	}
	r.notifyInternalDerive(&query)

	return &query
}

// cloneOwned returns an internal per-call copy marked owned so single-statement compile/write
// paths can adjust From, temporary selects, or WithZero on it without mutating a shared builder.
func (r *OrmBuilder) cloneOwned() *OrmBuilder {
	query := r.cloneInternal()
	query.owned = true

	return query
}

func (r *OrmBuilder) updatingWith(origModel, dest any) (any, error) {
	if isSlice(dest) {
		return dest, nil
	}

	return r.event(contractsorm.EventUpdating, origModel, dest)
}

func (r *OrmBuilder) updatedWith(origModel, dest any) (any, error) {
	if isSlice(dest) {
		return dest, nil
	}

	return r.event(contractsorm.EventUpdated, origModel, dest)
}

func (r *OrmBuilder) updating(dest any) (any, error) {
	return r.updatingWith(r.model, dest)
}

func (r *OrmBuilder) updated(dest any) (any, error) {
	return r.updatedWith(r.model, dest)
}

func (r *OrmBuilder) update(values any) (*contractsdb.Result, error) {
	return r.updateScopedWith(values, r.model, nil, false)
}

func (r *OrmBuilder) updateScopedWith(values any, origModel, dest any, byDest bool) (*contractsdb.Result, error) {
	if hasStringColumns(r.query.Selects()) && len(r.omit) > 0 {
		return nil, errors.OrmQuerySelectAndOmitsConflict
	}

	assignments, err := r.updateAssignments(values)
	if err != nil {
		return nil, err
	}

	if len(assignments) == 0 {
		return &contractsdb.Result{}, nil
	}

	if !byDest {
		if err := r.assignUpdatedValues(assignments); err != nil {
			return nil, err
		}
	}

	statement, bindings, err := r.compileUpdateScoped(assignments, origModel, dest, byDest)
	if err != nil {
		return nil, err
	}

	return r.execStatement(statement, bindings)
}

func (r *OrmBuilder) assignUpdatedValues(assignments map[string]any) error {
	model := r.model
	if model == nil || len(assignments) == 0 {
		return nil
	}

	// Only a pointer leads back to the caller's model; a value with no address has no receiver to
	// write to.
	reflected := reflect.ValueOf(model)
	if reflected.Kind() != reflect.Pointer || reflected.IsNil() {
		return nil
	}

	schema, err := parseSchemaWithTable(model, r.declaredTable())
	if err != nil {
		return err
	}

	for column, value := range assignments {
		// SQL-side values can only be known after a read, not assigned to a Go
		// field while compiling the update.
		if querybuilder.IsExpression(value) {
			continue
		}
		if _, ok := value.(*querybuilder.Builder); ok {
			continue
		}
		field, ok := schema.FieldsByDBName[column]
		if !ok {
			continue
		}

		// Automatic timestamps must stay in sync with their SQL value. Other
		// columns retain their existing best-effort write-back for driver values
		// that database/sql accepts but the model cannot directly represent.
		if err := field.Set(r.ctx, reflected, value); err != nil && (field.AutoCreateTime != 0 || field.AutoUpdateTime != 0) {
			return err
		}
	}
	return nil
}

// countColumns returns the column a count reduces: the one column the query selects (with any
// trailing alias stripped so Select("name as n").Count() compiles count("name")), or every row.
//
// Counting a single selected column is what the caller asked for by selecting it. With DISTINCT it
// becomes count(distinct column) rather than a leading DISTINCT over count(*), which would count every
// row instead. With several select columns there is nothing to trim: the count ignores them and
// reduces the whole row with *.
func countColumns(query *OrmBuilder) []any {
	return countColumnsFromSelects(query.query.Selects())
}

func countColumnsFromSelects(selects []any) []any {
	if len(selects) == 1 {
		if col, ok := selects[0].(string); ok && !strings.HasSuffix(col, ".*") {
			if fields := strings.Fields(col); len(fields) > 1 {
				col = fields[0]
			}

			return []any{col}
		}
	}

	return []any{"*"}
}

func filterFindConditions(conds ...any) error {
	if len(conds) > 0 {
		switch cond := conds[0].(type) {
		case string:
			if cond == "" {
				return errors.OrmMissingWhereClause
			}
		default:
			reflectValue := reflect.Indirect(reflect.ValueOf(cond))
			switch reflectValue.Kind() {
			case reflect.Slice, reflect.Array:
				if !isBinaryKey(cond) && reflectValue.Len() == 0 {
					return errors.OrmMissingWhereClause
				}
			}
		}
	}

	return nil
}

// getDeletedAtColumn returns the database column of the model's soft-delete field, or "" when the
// model has none.
//
// It reports the column rather than the Go field name, because every caller feeds the result
// straight into SQL. The previous implementation returned the field name and relied on GORM to map
// it back to a column, which only worked while GORM built the statement.
func getDeletedAtColumn(model any) string {
	column, ok := softDeleteColumn(model)
	if !ok {
		return ""
	}

	return column
}

func getObserverEvent(event contractsorm.EventType, observer contractsorm.Observer) func(contractsorm.Event) error {
	switch event {
	case contractsorm.EventCreated:
		return observer.Created
	case contractsorm.EventCreating:
		if o, ok := observer.(contractsorm.ObserverWithCreating); ok {
			return o.Creating
		}
	case contractsorm.EventDeleted:
		return observer.Deleted
	case contractsorm.EventDeleting:
		if o, ok := observer.(contractsorm.ObserverWithDeleting); ok {
			return o.Deleting
		}
	case contractsorm.EventForceDeleted:
		return observer.ForceDeleted
	case contractsorm.EventForceDeleting:
		if o, ok := observer.(contractsorm.ObserverWithForceDeleting); ok {
			return o.ForceDeleting
		}
	case contractsorm.EventRestored:
		if o, ok := observer.(contractsorm.ObserverWithRestored); ok {
			return o.Restored
		}
	case contractsorm.EventRestoring:
		if o, ok := observer.(contractsorm.ObserverWithRestoring); ok {
			return o.Restoring
		}
	case contractsorm.EventRetrieved:
		if o, ok := observer.(contractsorm.ObserverWithRetrieved); ok {
			return o.Retrieved
		}
	case contractsorm.EventSaved:
		if o, ok := observer.(contractsorm.ObserverWithSaved); ok {
			return o.Saved
		}
	case contractsorm.EventSaving:
		if o, ok := observer.(contractsorm.ObserverWithSaving); ok {
			return o.Saving
		}
	case contractsorm.EventUpdated:
		return observer.Updated
	case contractsorm.EventUpdating:
		if o, ok := observer.(contractsorm.ObserverWithUpdating); ok {
			return o.Updating
		}
	}

	return nil
}

// modelToStruct normalizes a model value for database operations.
// It handles nil pointers by creating new instances, resolves interface types,
// unwraps slice/array/pointer types to their underlying struct type,
// validates that the final type is a struct (rejecting maps and other types),
// and returns a new instance of the struct type ready for database operations.
// Returns an error if the model type is invalid (map, primitive, etc.).
func modelToStruct(model any) (any, error) {
	if model == nil {
		return nil, errors.OrmQueryInvalidModel.Args("nil")
	}

	modelValue := reflect.ValueOf(model)
	if modelValue.Kind() == reflect.Pointer && modelValue.IsNil() {
		// If the model is a pointer and is nil, we will create a new instance of the model
		modelValue = reflect.New(modelValue.Type().Elem())
	}
	modelType := reflect.Indirect(modelValue).Type()

	if modelType.Kind() == reflect.Interface {
		modelType = reflect.Indirect(modelValue).Elem().Type()
	}

	for modelType.Kind() == reflect.Slice || modelType.Kind() == reflect.Array || modelType.Kind() == reflect.Pointer {
		modelType = modelType.Elem()
	}

	if modelType.Kind() == reflect.Map {
		return nil, errors.OrmQueryInvalidModel.Args("map")
	}

	if modelType.Kind() != reflect.Struct {
		if modelType.PkgPath() == "" {
			return nil, errors.OrmQueryInvalidModel.Args("")
		}
		return nil, errors.OrmQueryInvalidModel.Args(fmt.Sprintf(": %s.%s", modelType.PkgPath(), modelType.Name()))
	}

	newModel := reflect.New(modelType)

	return newModel.Interface(), nil
}

func isSlice(dest any) bool {
	if dest == nil {
		return false
	}
	destKind := reflect.Indirect(reflect.ValueOf(dest)).Type().Kind()

	return destKind == reflect.Slice || destKind == reflect.Array
}

func (r *OrmBuilder) primaryKeyValueOf(model any) any {
	if model == nil || isSlice(model) {
		return nil
	}
	if column, values := r.modelKey(model); column != "" {
		if len(values) > 0 {
			return values[0]
		}

		return nil
	}

	return databaseorm.GetID(model)
}

func (r *OrmBuilder) hasPrimaryKey(model any) bool {
	return r.primaryKeyValueOf(model) != nil
}

// hasSelectColumns reports whether the query has any selections (either column names or raw expressions).
func hasSelectColumns(r *OrmBuilder) bool {
	if r.query == nil {
		return false
	}
	return len(r.query.Selects()) > 0
}
