package gorm

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	mockslog "github.com/gradii/framework/mocks/log"
)

func TestCompileBuilder_ZeroCloneOnUnscopedQuery(t *testing.T) {
	t.Run("unowned shared builder clones r.query so From and error state are never mutated in place", func(t *testing.T) {
		q := compiledQuery(t, &relUser{}).Where("id", 1).(*OrmBuilder)
		require.Nil(t, q.query.State().From)
		require.False(t, q.owned)

		scoped := q.applyScopes()
		assert.Same(t, q, scoped, "unscoped applyScopes must return receiver directly")

		builder, restore, err := scoped.compileBuilder(compileModeSelect, false)
		require.NoError(t, err)
		assert.NotSame(t, q.query, builder, "unowned compileBuilder must clone r.query rather than mutating From in place")
		assert.Nil(t, restore)
		assert.Equal(t, "rel_users", builder.State().From)
		assert.Nil(t, q.query.State().From, "shared receiver From must remain nil even during compilation")

		sql, bindings := builder.ToSelectSQL()
		assert.Equal(t, `select * from "rel_users" where "id" = ?`, sql)
		assert.Equal(t, []any{1}, bindings)
		assert.Nil(t, q.query.State().From)
	})

	t.Run("owned per-call clone compiles directly on owned.query with zero extra clones", func(t *testing.T) {
		q := compiledQuery(t, &relUser{}).Where("id", 1).(*OrmBuilder)
		owned := q.cloneOwned()
		require.True(t, owned.owned)

		builder, restore, err := owned.compileBuilder(compileModeSelect, false)
		require.NoError(t, err)
		assert.Same(t, owned.query, builder, "owned compileBuilder must reuse owned.query without cloning a second time")
		require.NotNil(t, restore)
		assert.Equal(t, "rel_users", builder.State().From)

		sql, bindings := builder.ToSelectSQL()
		restore()

		assert.Equal(t, `select * from "rel_users" where "id" = ?`, sql)
		assert.Equal(t, []any{1}, bindings)
		assert.Nil(t, owned.query.State().From, "restore clears model-derived From on owned copy")
	})

	t.Run("forTarget shares r.query while compileSelect leaves receiver model and From untouched", func(t *testing.T) {
		q := compiledQuery(t, nil).Where("id", 1).(*OrmBuilder)

		withD := q.forTarget(&relUser{})
		assert.Same(t, q.query, withD.query)
		assert.Nil(t, q.model)

		sql, bindings, err := withD.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users" where "id" = ?`, sql)
		assert.Equal(t, []any{1}, bindings)
		assert.Nil(t, q.query.State().From)
		assert.Nil(t, q.model)
	})
}

func TestCompileBuilder_SingleCloneOnScopedQuery(t *testing.T) {
	q := compiledQuery(t, &relUser{}).
		Where("id", 1).
		ApplyScope("active", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("active", true)
		}).(*OrmBuilder)

	scoped := q.applyScopes()
	require.NotSame(t, q, scoped, "mounted scope must clone once")
	require.NotSame(t, q.query, scoped.query)

	builder, restore, err := scoped.compileBuilder(compileModeSelect, false)
	require.NoError(t, err)
	assert.Same(t, scoped.query, builder, "compileBuilder on scoped copy must not clone a second time")
	require.NotNil(t, restore)

	sql, bindings := builder.ToSelectSQL()
	restore()
	assert.Equal(t, `select * from "rel_users" where "id" = ? and "active" = ?`, sql)
	assert.Equal(t, []any{1, true}, bindings)

	// Receiver remains untouched so a second compile applies the scope identically once.
	assert.False(t, q.scopesApplied)
	assert.Len(t, q.query.State().Wheres, 1)
	assert.Nil(t, q.query.State().From)

	sql2, bindings2, err := q.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, sql, sql2)
	assert.Equal(t, bindings, bindings2)
}

func TestApplyScopes_NestedAggregateInsideUserScopeCallback(t *testing.T) {
	var nestedCountSQL string
	var nestedExistsSQL string

	q := compiledQuery(t, &relUser{}).
		Where("tenant_id", 7).
		ApplyScope("nested", func(inner contractsorm.EngineQuery) contractsorm.EngineQuery {
			innerBuilder := inner.(*OrmBuilder)

			var err error
			nestedCountSQL, _, err = innerBuilder.compileAggregate("count", countColumns(innerBuilder))
			require.NoError(t, err)
			nestedExistsSQL, _, err = innerBuilder.compileExists()
			require.NoError(t, err)

			return inner.Where("active", true)
		}).(*OrmBuilder)

	sql, bindings, err := q.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, `select count(*) as aggregate from "rel_users" where "tenant_id" = ?`, nestedCountSQL)
	assert.Equal(t, `select exists(select * from "rel_users" where "tenant_id" = ?) as "exists"`, nestedExistsSQL)
	assert.Equal(t, `select * from "rel_users" where "tenant_id" = ? and "active" = ?`, sql)
	assert.Equal(t, []any{7, true}, bindings)
	assert.Len(t, q.query.State().Wheres, 1)
}

func TestCompileOnceWithColumns_RestoresUnscopedReceiver(t *testing.T) {
	q := compiledQuery(t, &relUser{}).Where("id", 1).(*OrmBuilder)

	sql1, bindings1, err := q.compileOnceWithColumns([]any{"email"})
	require.NoError(t, err)
	assert.Equal(t, `select "email" from "rel_users" where "id" = ?`, sql1)
	assert.Equal(t, []any{1}, bindings1)
	assert.Nil(t, q.query.Selects(), "onceWithColumns must restore nil select list")
	assert.Nil(t, q.query.State().From)

	sql2, bindings2, err := q.compileOnceWithColumns([]any{"name"})
	require.NoError(t, err)
	assert.Equal(t, `select "name" from "rel_users" where "id" = ?`, sql2)
	assert.Equal(t, []any{1}, bindings2)

	sql3, bindings3, err := q.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, `select * from "rel_users" where "id" = ?`, sql3)
	assert.Equal(t, []any{1}, bindings3)
}

func TestCompileAggregate_CountAliasedSelectLeavesReceiverUnchanged(t *testing.T) {
	t.Run("plain aliased select with order by", func(t *testing.T) {
		q := compiledQuery(t, &relUser{}).Select("name as n").OrderBy("id").(*OrmBuilder)

		sql, bindings, err := q.compileAggregate("count", countColumns(q))
		require.NoError(t, err)
		assert.Equal(t, `select count("name") as aggregate from "rel_users"`, sql)
		assert.Empty(t, bindings)
		assert.Equal(t, []any{"name as n"}, q.query.Selects())
		assert.Len(t, q.query.State().Orders, 1)
	})

	t.Run("aliased select with group and having preserves inner alias and counts derived rows", func(t *testing.T) {
		q := compiledQuery(t, &relUser{}).
			Select("name as n").
			GroupBy("name").
			Having("n", "=", "alice").(*OrmBuilder)

		sql, bindings, err := q.compileAggregate("count", countColumns(q))
		require.NoError(t, err)
		assert.Equal(t, `select count(*) as aggregate from (select "name" as "n" from "rel_users" group by "name" having "n" = ?) as "temp_table"`, sql)
		assert.Equal(t, []any{"alice"}, bindings)
		assert.Equal(t, []any{"name as n"}, q.query.Selects())

		qQualified := compiledQuery(t, &relUser{}).
			Select("rel_users.name").
			GroupBy("rel_users.name").
			Having("count(*)", ">", 1).(*OrmBuilder)

		sqlQual, bindingsQual, err := qQualified.compileAggregate("count", nil)
		require.NoError(t, err)
		assert.Equal(t, `select count(*) as aggregate from (select "rel_users"."name" from "rel_users" group by "rel_users"."name" having "count(*)" > ?) as "temp_table"`, sqlQual)
		assert.Equal(t, []any{1}, bindingsQual)
	})
}

func TestToSql_FirstHasNoImplicitOrderBy(t *testing.T) {
	log := mockslog.NewLog(t)

	q := compiledQuery(t, &relUser{}).Where("id", 1).(*OrmBuilder)
	assert.Equal(t, `select * from "rel_users" where "id" = ? limit 1`, NewToSql(q, log, false).First(&relUser{}))
	assert.Nil(t, q.query.State().Limit, "ToSql.First must not mutate receiver limit")

	ordered := compiledQuery(t, &relUser{}).Where("id", 1).OrderByDesc("name").(*OrmBuilder)
	assert.Equal(t, `select * from "rel_users" where "id" = ? order by "name" desc limit 1`, NewToSql(ordered, log, false).First(&relUser{}))
}
