package db

import (
	"database/sql"

	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/support/carbon"
)

// insertConnection adapts the writer and tracing to a query processor for one insert operation.
type insertConnection struct {
	query     *Query
	result    sql.Result
	statement string
	values    []any
	begin     *carbon.Carbon
}

func (c *insertConnection) Insert(statement string, values []any, sequence string) error {
	c.statement = querybuilder.ReplacePlaceholdersForBindings(statement, c.query.driver, len(values))
	c.values = values
	c.begin = carbon.Now()
	result, err := c.query.writeBuilder.ExecContext(c.query.ctx, c.statement, values...)
	if err != nil {
		c.query.trace(c.query.writeBuilder, c.statement, values, c.begin, -1, err)
		return err
	}
	c.result = result
	return nil
}

func (c *insertConnection) LastInsertID(sequence string) (any, error) {
	id, err := c.result.LastInsertId()
	rows := int64(1)
	if err != nil {
		rows = -1
	}
	c.query.trace(c.query.writeBuilder, c.statement, c.values, c.begin, rows, err)
	if err != nil {
		return nil, err
	}
	return id, nil
}

func (c *insertConnection) SelectFromWriteConnection(statement string, values []any, sequence string) (any, error) {
	statement = querybuilder.ReplacePlaceholdersForBindings(statement, c.query.driver, len(values))
	begin := carbon.Now()
	var id int64
	ctx := operationContext(c.query.ctx, c.query.writeBuilder, returningWriteOperation)
	if err := c.query.writeBuilder.GetContext(ctx, &id, statement, values...); err != nil {
		c.query.trace(c.query.writeBuilder, statement, values, begin, -1, err)
		return nil, err
	}
	c.query.trace(c.query.writeBuilder, statement, values, begin, 1, nil)
	return id, nil
}
