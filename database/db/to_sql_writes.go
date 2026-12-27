package db

import (
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/errors"
)

func (r *ToSql) InsertGetID(data any, sequence ...string) string {
	values, err := convertToMap(data)
	if err != nil {
		return r.generate("", nil, err)
	}
	if len(values) == 0 {
		return r.generate("", nil, errors.DatabaseUnsupportedType.Args("nil", "struct, map[string]any").SetModule("DB"))
	}
	r.query.builder.ApplyBeforeQueryCallbacks()
	q := r.query.clone()
	statement, bindings := q.builder.ToInsertGetIdSQL([]map[string]any{values}, firstString(sequence, ""))
	return r.generateWriteFor(q, statement, bindings)
}

func (r *ToSql) InsertOrIgnore(data any) string {
	if emptyBatch(data) {
		return ""
	}
	values, err := convertToSliceMap(data)
	if err != nil {
		return r.generate("", nil, err)
	}
	r.query.builder.ApplyBeforeQueryCallbacks()
	q := r.query.clone()
	statement, bindings := q.builder.ToInsertOrIgnoreSQL(uniformInsertRecords(values))
	return r.generateWriteFor(q, statement, bindings)
}

func (r *ToSql) InsertUsing(columns []string, query any) string {
	r.query.builder.ApplyBeforeQueryCallbacks()
	q := r.query.clone()
	q.builder.InsertUsing(toStrings(columns), q.subquery(query))
	statement, bindings := q.builder.ToInsertUsingSQL()
	return r.generateWriteFor(q, statement, bindings)
}

func (r *ToSql) InsertOrIgnoreUsing(columns []string, query any) string {
	r.query.builder.ApplyBeforeQueryCallbacks()
	q := r.query.clone()
	q.builder.InsertOrIgnoreUsing(toStrings(columns), q.subquery(query))
	statement, bindings := q.builder.ToInsertOrIgnoreUsingSQL()
	return r.generateWriteFor(q, statement, bindings)
}

func (r *ToSql) UpdateFrom(values any) string {
	r.query.builder.ApplyBeforeQueryCallbacks()
	q := r.query.clone()
	statement, bindings := q.builder.ToUpdateFromSQL(values)
	return r.generateWriteFor(q, statement, bindings)
}

func (r *ToSql) Upsert(data any, uniqueBy []string, update ...any) string {
	if emptyBatch(data) {
		return ""
	}
	values, err := convertToSliceMap(data)
	if err != nil {
		return r.generate("", nil, err)
	}
	values = uniformInsertRecords(values)
	updates, insertOnly, err := upsertUpdates(values, update)
	if err != nil {
		return r.generate("", nil, err)
	}
	if insertOnly {
		return r.Insert(data)
	}
	r.query.builder.ApplyBeforeQueryCallbacks()
	q := r.query.clone()
	statement, bindings := q.builder.ToUpsertSQL(values, uniqueBy, updates)
	return r.generateWriteFor(q, statement, bindings)
}

func (r *ToSql) IncrementEach(columns any, extra ...map[string]any) string {
	r.query.builder.ApplyBeforeQueryCallbacks()
	q := r.query.clone()
	q.builder.IncrementEach(columns, arithmeticExtra(extra)...)
	statement, bindings := q.builder.ToUpdateSQL(q.builder.UpdateValues())
	return r.generateWriteFor(q, statement, bindings)
}

func (r *ToSql) DecrementEach(columns any, extra ...map[string]any) string {
	r.query.builder.ApplyBeforeQueryCallbacks()
	q := r.query.clone()
	q.builder.DecrementEach(columns, arithmeticExtra(extra)...)
	statement, bindings := q.builder.ToUpdateSQL(q.builder.UpdateValues())
	return r.generateWriteFor(q, statement, bindings)
}

func (r *ToSql) Truncate() []string {
	r.query.builder.ApplyBeforeQueryCallbacks()
	q := r.query.clone()
	statements := q.builder.ToTruncateSQL()
	if err := q.writeReady(); err != nil {
		r.generate("", nil, err)
		return nil
	}
	result := make([]string, len(statements))
	for i, statement := range statements {
		result[i] = r.generateWriteFor(q, statement.SQL, statement.Bindings)
		if result[i] == "" {
			return nil
		}
	}
	return result
}

func (r *ToSql) generateWriteFor(q *Query, statement string, bindings []any) string {
	return r.generate(querybuilder.ReplacePlaceholdersForBindings(statement, q.driver, len(bindings)), bindings, q.writeReady())
}
