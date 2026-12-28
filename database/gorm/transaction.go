package gorm

import (
	"context"
	"database/sql"
	"strconv"
	"sync"

	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/errors"
)

const (
	ormTxPending = iota
	ormTxCommitted
	ormTxRolledBack
)

type ormTxRecord struct {
	level  int
	parent *ormTxRecord
	status int
}

type ormTxManager struct {
	mu      sync.Mutex
	tx      *sql.Tx
	current *ormTxRecord
	closed  bool
}

type savepointCompiler interface {
	CompileSavepoint(name string) string
}

type savepointRollbackCompiler interface {
	CompileSavepointRollBack(name string) string
}

func newOrmTxManager(tx *sql.Tx) (*ormTxManager, *ormTxRecord) {
	record := &ormTxRecord{level: 1}
	return &ormTxManager{
		tx:      tx,
		current: record,
	}, record
}

func (m *ormTxManager) active(record *ormTxRecord) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return false
	}
	if record == nil {
		return m.current != nil
	}
	return record.status == ormTxPending
}

func ormSavepointSQL(grammar querybuilder.Grammar, driver, name string, rollback bool) string {
	if rollback {
		if compiler, ok := grammar.(savepointRollbackCompiler); ok {
			return compiler.CompileSavepointRollBack(name)
		}
		if querybuilder.CanonicalDialect(driver) == querybuilder.DialectSqlServer {
			return "ROLLBACK TRANSACTION " + name
		}
		return "ROLLBACK TO SAVEPOINT " + name
	}

	if compiler, ok := grammar.(savepointCompiler); ok {
		return compiler.CompileSavepoint(name)
	}
	if querybuilder.CanonicalDialect(driver) == querybuilder.DialectSqlServer {
		return "SAVE TRANSACTION " + name
	}
	return "SAVEPOINT " + name
}

func (r *ormTxRecord) isAncestorOfOrSame(candidate *ormTxRecord) bool {
	for cur := candidate; cur != nil; cur = cur.parent {
		if cur == r {
			return true
		}
	}
	return false
}

func (m *ormTxManager) begin(ctx context.Context, parent *ormTxRecord, grammar querybuilder.Grammar, driver string) (*ormTxRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed || parent == nil || parent.status != ormTxPending {
		return nil, sql.ErrTxDone
	}
	if m.current != parent {
		return nil, errors.DatabaseTransactionOrder
	}

	level := parent.level + 1
	stmt := ormSavepointSQL(grammar, driver, "trans"+strconv.Itoa(level), false)
	if _, err := m.tx.ExecContext(ctx, stmt); err != nil {
		return nil, err
	}

	record := &ormTxRecord{
		level:  level,
		parent: parent,
	}
	m.current = record
	return record, nil
}

func (m *ormTxManager) beginSavepoint(ctx context.Context, base *ormTxRecord, grammar querybuilder.Grammar, driver string) (*ormTxRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed || base == nil || base.status != ormTxPending || m.current == nil || m.current.status != ormTxPending {
		return nil, sql.ErrTxDone
	}
	if !base.isAncestorOfOrSame(m.current) {
		return nil, errors.DatabaseTransactionOrder
	}

	parent := m.current
	level := parent.level + 1
	stmt := ormSavepointSQL(grammar, driver, "trans"+strconv.Itoa(level), false)
	if _, err := m.tx.ExecContext(ctx, stmt); err != nil {
		return nil, err
	}

	record := &ormTxRecord{
		level:  level,
		parent: parent,
	}
	m.current = record
	return record, nil
}

func (m *ormTxManager) commit(record *ormTxRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed || record == nil || record.status != ormTxPending {
		return sql.ErrTxDone
	}
	if m.current != record {
		return errors.DatabaseTransactionOrder
	}

	if record.level == 1 {
		if err := m.tx.Commit(); err != nil {
			m.discardTo(0)
			m.closed = true
			return err
		}
		record.status = ormTxCommitted
		m.current = nil
		m.closed = true
		return nil
	}

	record.status = ormTxCommitted
	m.current = record.parent
	return nil
}

func (m *ormTxManager) rollback(ctx context.Context, record *ormTxRecord, grammar querybuilder.Grammar, driver string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed || record == nil || record.status != ormTxPending {
		return sql.ErrTxDone
	}

	targetLevel := record.level - 1
	if targetLevel == 0 {
		err := m.tx.Rollback()
		if ctx.Err() != nil && errors.Is(err, sql.ErrTxDone) {
			err = nil
		}
		m.discardTo(0)
		m.closed = true
		return err
	}

	stmt := ormSavepointSQL(grammar, driver, "trans"+strconv.Itoa(targetLevel+1), true)
	if _, err := m.tx.ExecContext(ctx, stmt); err != nil {
		return err
	}

	m.discardTo(targetLevel)
	return nil
}

func (m *ormTxManager) discardTo(level int) {
	for m.current != nil && m.current.level > level {
		m.current.status = ormTxRolledBack
		m.current = m.current.parent
	}
}
