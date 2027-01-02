package gorm

import (
	"database/sql"

	rowscan "github.com/gradii/framework/database/internal/scan"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/support/carbon"
)

// insertConnection keeps model key conversion, transaction routing, and tracing in the ORM adapter.
type insertConnection struct {
	query     *OrmBuilder
	pool      statementPool
	result    sql.Result
	statement string
	values    []any
	begin     *carbon.Carbon
}

func (c *insertConnection) Insert(statement string, values []any, sequence string) error {
	prepared := rowscan.PrepareBindings(values)
	c.statement, c.values, c.begin = statement, prepared, carbon.Now()
	result, err := c.pool.ExecContext(c.query.ctx, querybuilder.ReplacePlaceholdersForBindings(statement, c.query.dbConfig.Driver, len(prepared)), prepared...)
	if err != nil {
		c.query.trace(c.begin, statement, prepared, -1, err)
		return err
	}
	c.result = result
	return nil
}

func (c *insertConnection) LastInsertID(sequence string) (any, error) {
	// UUID and ULID keys supplied by the caller must not be replaced with a numeric row ID.
	if field := c.query.primaryKeyField(); field != nil && !isIntegerKeyType(field.FieldType) {
		c.query.trace(c.begin, c.statement, c.values, 1, nil)
		return nil, nil
	}
	id, err := c.result.LastInsertId()
	rows := int64(1)
	if err != nil {
		rows = -1
	}
	c.query.trace(c.begin, c.statement, c.values, rows, err)
	if err != nil {
		return nil, err
	}
	return id, nil
}

func (c *insertConnection) SelectFromWriteConnection(statement string, values []any, sequence string) (any, error) {
	return c.query.readReturnedKey(statement, values)
}
