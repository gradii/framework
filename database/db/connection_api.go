package db

import (
	"context"
	"database/sql"
	"fmt"
	"reflect"
	"time"

	"github.com/gradii/framework/contracts/database/db"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	databasedriver "github.com/gradii/framework/database/driver"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
)

func (r *DB) targetHooks() *connectionHooks {
	if r.isolated && r.state.localHooks != nil {
		return r.state.localHooks
	}
	if r.state.rootHooks == nil {
		r.state.rootHooks = r.resolveRootHooks()
	}
	return r.state.rootHooks
}

func (r *DB) Listen(callback func(db.QueryExecuted)) {
	hooks := r.targetHooks()
	hooks.mu.Lock()
	defer hooks.mu.Unlock()
	hooks.listeners = append(hooks.listeners, callback)
}
func (r *DB) BeforeExecuting(callback func(context.Context, string, []any) error) {
	hooks := r.targetHooks()
	hooks.mu.Lock()
	defer hooks.mu.Unlock()
	hooks.before = append(hooks.before, callback)
}
func (r *DB) WhenQueryingForLongerThan(duration time.Duration, callback func(db.QueryExecuted)) {
	hooks := r.targetHooks()
	hooks.mu.Lock()
	defer hooks.mu.Unlock()
	hooks.durations = append(hooks.durations, queryDurationHandler{duration: duration, callback: callback})
}
func (r *DB) TotalQueryDuration() time.Duration {
	r.state.mu.Lock()
	defer r.state.mu.Unlock()
	return r.state.total
}
func (r *DB) ResetTotalQueryDuration() {
	r.state.mu.Lock()
	defer r.state.mu.Unlock()
	r.state.total = 0
}
func (r *DB) AllowQueryDurationHandlersToRunAgain() {
	r.state.mu.Lock()
	defer r.state.mu.Unlock()
	r.state.firedRoot = make(map[int]bool)
	r.state.firedLocal = make(map[int]bool)
}
func (r *DB) isolatedTarget() *DB {
	if r == nil || r.isolated {
		return r
	}
	if r.driver != nil && len(r.driver.Pool().Writers) > 0 {
		if child, ok := r.WithContext(r.ctx).(*DB); ok && child != nil {
			return child
		}
	}
	session := r.newSessionScope()
	var state *connectionState
	if r.state != nil {
		state = r.state.newContext()
	} else {
		state = newConnectionState("", "")
	}
	state.rootHooks = r.resolveRootHooks()
	state.localHooks = session.hooks
	state.session = session

	child := *r
	child.state = state
	child.session = session
	child.isolated = true
	if baseTx, ok := r.Tx.(*Tx); ok && baseTx != nil {
		txCopy := *baseTx
		txCopy.state = state
		child.Tx = &txCopy
	}
	if name := child.Name(); name != "" {
		session.connections[name] = &child
	}
	return &child
}
func (r *DB) Sticky(enabled bool) db.DB {
	target := r.isolatedTarget()
	if target == nil || target.state == nil {
		return target
	}
	target.state.mu.Lock()
	target.state.sticky = enabled
	target.state.mu.Unlock()
	return target
}
func (r *DB) UseWriteConnectionWhenReading(enabled bool) db.DB {
	target := r.isolatedTarget()
	if target == nil || target.state == nil {
		return target
	}
	target.state.mu.Lock()
	target.state.forceWriter = enabled
	target.state.mu.Unlock()
	return target
}
func (r *DB) HasModifiedRecords() bool {
	r.state.mu.Lock()
	defer r.state.mu.Unlock()
	return r.state.modified
}
func (r *DB) RecordsHaveBeenModified(modified ...bool) {
	value := true
	if len(modified) > 0 {
		value = modified[0]
	}
	r.state.mu.Lock()
	defer r.state.mu.Unlock()
	if !r.state.modified {
		r.state.modified = value
	}
}
func (r *DB) ForgetRecordModificationState() {
	r.state.mu.Lock()
	defer r.state.mu.Unlock()
	r.state.modified = false
}
func (r *DB) EnableQueryLog() {
	r.state.mu.Lock()
	r.state.logging = true
	r.state.mu.Unlock()
	if r.isolated && r.session != nil {
		r.session.mu.Lock()
		r.session.logging = true
		r.session.mu.Unlock()
	}
}
func (r *DB) DisableQueryLog() {
	r.state.mu.Lock()
	r.state.logging = false
	r.state.mu.Unlock()
	if r.isolated && r.session != nil {
		r.session.mu.Lock()
		r.session.logging = false
		r.session.mu.Unlock()
	}
}
func (r *DB) FlushQueryLog() { r.state.mu.Lock(); defer r.state.mu.Unlock(); r.state.queryLog = nil }
func (r *DB) GetQueryLog() []db.QueryExecuted {
	r.state.mu.Lock()
	defer r.state.mu.Unlock()
	events := append([]db.QueryExecuted(nil), r.state.queryLog...)
	for i := range events {
		events[i].Bindings = copyBindings(events[i].Bindings)
	}
	return events
}

// Pretend receives an isolated session sharing the connection configuration and hooks.
// Queries issued through the callback's handle are recorded without reaching the driver.
func (r *DB) Pretend(callback func(db.DB) error) ([]db.QueryExecuted, error) {
	child := r.WithContext(r.ctx).(*DB)
	// Resolve version-dependent compilation before entering the no-execution scope.
	if child.state.serverVersion != nil {
		version, err := child.state.serverVersion(r.ctx)
		frozen := func(context.Context) (string, error) { return version, err }
		child.state.serverVersion = frozen
		child.applyVersionSource(frozen)
	}
	child.state.pretending = true
	child.state.logging = true
	if child.session != nil {
		child.session.mu.Lock()
		child.session.pretending = true
		child.session.logging = true
		child.session.mu.Unlock()
	}
	err := callback(child)
	return child.pretendQueryLog(), err
}

func (r *DB) pretendQueryLog() []db.QueryExecuted {
	if r.session == nil {
		return r.GetQueryLog()
	}
	r.session.mu.Lock()
	events := append([]db.QueryExecuted(nil), r.session.pretendLog...)
	r.session.mu.Unlock()
	for i := range events {
		events[i].Bindings = copyBindings(events[i].Bindings)
	}
	return events
}
func (r *DB) Name() string       { return r.state.name }
func (r *DB) DriverName() string { return r.state.driver }
func (r *DB) ServerVersion() (string, error) {
	r.state.mu.Lock()
	resolve := r.state.serverVersion
	r.state.mu.Unlock()
	if resolve == nil {
		return "", errors.DatabaseConnectionIsNil
	}
	return resolve(r.ctx)
}
func (r *DB) Escape(value any, binary ...bool) (string, error) {
	isBinary := len(binary) > 0 && binary[0]
	dialect, err := databasedriver.ResolveDialect(r.driver)
	if err != nil {
		return "", err
	}
	return databasedriver.EscapeWithDialect(dialect, r.DriverName(), value, isBinary)
}
func (r *DB) Purge(connection ...string) error {
	name := r.lifecycleName(connection)
	r.queries.mu.Lock()
	defer r.queries.mu.Unlock()
	return r.purgeLocked(name)
}
func (r *DB) Disconnect(connection ...string) error { return r.Purge(connection...) }
func (r *DB) Reconnect(connection ...string) (db.DB, error) {
	name := r.lifecycleName(connection)
	r.queries.mu.Lock()
	if err := r.purgeLocked(name); err != nil {
		r.queries.mu.Unlock()
		return nil, err
	}
	fresh, err := BuildDB(context.Background(), r.config, r.logger.Log(), name, r.telemetryResolver)
	if err != nil {
		r.queries.mu.Unlock()
		return nil, err
	}
	rootHooks := r.resolveRootHooksLocked()
	fresh.queries = r.queries
	fresh.state.rootHooks = rootHooks
	fresh.state.localHooks = nil
	r.queries.m[name] = fresh
	r.queries.mu.Unlock()

	freshConn, freshInst := fresh.peekConnectionAndInstrument()
	if r.lifecycleName(nil) == name && r.slot != nil {
		r.slot.store(freshConn, freshInst)
	}
	if r.isolated && r.session != nil {
		r.session.mu.Lock()
		if r.session.hooks == nil {
			r.session.hooks = &connectionHooks{}
		}
		if sessDB, ok := r.session.connections[name]; ok {
			if sessDB.slot != nil {
				sessDB.slot.store(freshConn, freshInst)
			}
			if sessDB.state != nil {
				sessDB.state.rootHooks = rootHooks
				sessDB.state.localHooks = r.session.hooks
			}
		}
		r.session.mu.Unlock()
		return r.sessionConnection(name), nil
	}
	return r.bindContext(fresh), nil
}

func (r *DB) lifecycleName(connection []string) string {
	name := firstString(connection, r.Name())
	if name == "" {
		name = r.config.GetString("database.default")
	}
	return name
}

// purgeLocked uses the identity of the cached handle, even when its configuration changed since
// opening. When only the ORM opened the target, resolve the configured source without opening it.
// The queries lock serializes this removal with Connection and Reconnect publication.
func (r *DB) purgeLocked(name string) error {
	if cached, ok := r.queries.m[name].(*DB); ok {
		if cachedConn, _ := cached.peekConnectionAndInstrument(); cachedConn != nil {
			delete(r.queries.m, name)
			return cachedConn.Purge()
		}
	}
	delete(r.queries.m, name)
	if ownConn, _ := r.peekConnectionAndInstrument(); ownConn != nil && r.lifecycleName(nil) == name {
		return ownConn.Purge()
	}
	if r.config == nil {
		return nil
	}
	callback, ok := r.config.Get("database.connections." + name + ".via").(func() (contractsdriver.Driver, error))
	if !ok {
		return nil
	}
	driver, err := callback()
	if err != nil {
		return err
	}
	return databasedriver.PurgeConnection(name, driver.Pool())
}

func (r *Tx) Query() db.Query {
	query := r.Table("").(*Query)
	query.allowTableless = true
	return query
}
func (r *Tx) executionBuilder(writer bool) (db.CommonBuilder, error) {
	if r.txBuilder != nil {
		return r.transactionalBuilder(), nil
	}
	if writer {
		return r.writeBuilder()
	}
	return r.readBuilder()
}
func (r *Tx) SelectOne(dest any, statement string, args ...any) error {
	builder, err := r.executionBuilder(false)
	if err != nil {
		return err
	}
	statement = querybuilder.ReplacePlaceholdersForBindings(statement, r.driverName, len(args))
	begin := carbon.Now()
	err = builder.GetContext(r.ctx, dest, statement, args...)
	count := int64(1)
	if errors.Is(err, sql.ErrNoRows) {
		clearDestination(dest)
		err = nil
		count = 0
	}
	if err != nil {
		count = -1
	}
	r.logger.Trace(r.ctx, begin, builder.Explain(statement, args...), count, err)
	return err
}
func (r *Tx) Scalar(statement string, args ...any) (any, error) {
	var row map[string]any
	if err := r.SelectOne(&row, statement, args...); err != nil {
		return nil, err
	}
	if len(row) > 1 {
		return nil, errors.DatabaseMultipleColumnsSelected
	}
	for _, value := range row {
		return value, nil
	}
	return nil, nil
}
func (r *Tx) SelectFromWriteConnection(dest any, statement string, args ...any) error {
	builder, err := r.executionBuilder(true)
	if err != nil {
		return err
	}
	statement = querybuilder.ReplacePlaceholdersForBindings(statement, r.driverName, len(args))
	begin := carbon.Now()
	target := reflect.ValueOf(dest)
	if !target.IsValid() || target.Kind() != reflect.Pointer || target.IsNil() {
		return errors.DatabaseUnsupportedType.Args(fmt.Sprintf("%T", dest), "non-nil pointer")
	}
	rows := int64(1)
	if target.Elem().Kind() == reflect.Slice {
		err = builder.SelectContext(r.ctx, dest, statement, args...)
		rows = int64(target.Elem().Len())
	} else {
		err = builder.GetContext(r.ctx, dest, statement, args...)
	}
	if err != nil {
		rows = -1
	}
	r.logger.Trace(r.ctx, begin, builder.Explain(statement, args...), rows, err)
	return err
}
func (r *Tx) SelectResultSets(statement string, args ...any) (result [][]map[string]any, err error) {
	builder, err := r.executionBuilder(false)
	if err != nil {
		return nil, err
	}
	statement = querybuilder.ReplacePlaceholdersForBindings(statement, r.driverName, len(args))
	begin := carbon.Now()
	rows, err := builder.QueryxContext(r.ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	result = [][]map[string]any{}
	count := int64(0)
	if rows != nil {
		defer func() { err = errors.Join(err, rows.Close()) }()
		for {
			set := []map[string]any{}
			for rows.Next() {
				row := map[string]any{}
				if err := rows.MapScan(row); err != nil {
					return nil, err
				}
				copyMapBytes(row)
				set = append(set, row)
				count++
			}
			if err := rows.Err(); err != nil {
				return nil, err
			}
			result = append(result, set)
			if !rows.NextResultSet() {
				break
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	r.logger.Trace(r.ctx, begin, builder.Explain(statement, args...), count, nil)
	return result, nil
}
func (r *Tx) AffectingStatement(statement string, args ...any) (*db.Result, error) {
	return r.exec(statement, args...)
}
func (r *Tx) Unprepared(statement string) error { return r.Statement(statement) }
