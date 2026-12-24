package db

import (
	"context"
	"encoding/json"
	"testing"

	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	"github.com/gradii/framework/database/db"
	mocksdb "github.com/gradii/framework/mocks/database/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func finalMatrixServerVersionOptions(version string) contractsdriver.GrammarOptions {
	return contractsdriver.GrammarOptions{
		ServerVersion: func() (string, error) {
			return version, nil
		},
	}
}

func TestDialectFinalSQLMatrix_RowLocks(t *testing.T) {
	cases := []struct {
		driver       string
		wantUpdate   string
		rawUpdate    string
		wantShared   string
		rawShared    string
		customClause string
		wantCustom   string
	}{
		{
			driver:       "mysql",
			wantUpdate:   "select * from `users` where `id` = ? and `status` = ? for update",
			rawUpdate:    "select * from `users` where `id` = 7 and `status` = 'active' for update",
			wantShared:   "select * from `users` where `id` = ? and `status` = ? lock in share mode",
			rawShared:    "select * from `users` where `id` = 7 and `status` = 'active' lock in share mode",
			customClause: "for update skip locked",
			wantCustom:   "select * from `users` where `id` = ? and `status` = ? for update skip locked",
		},
		{
			driver:       "postgres",
			wantUpdate:   `select * from "users" where "id" = $1 and "status" = $2 for update`,
			rawUpdate:    `select * from "users" where "id" = 7 and "status" = 'active' for update`,
			wantShared:   `select * from "users" where "id" = $1 and "status" = $2 for share`,
			rawShared:    `select * from "users" where "id" = 7 and "status" = 'active' for share`,
			customClause: "for no key update nowait",
			wantCustom:   `select * from "users" where "id" = $1 and "status" = $2 for no key update nowait`,
		},
		{
			driver:       "sqlite",
			wantUpdate:   `select * from "users" where "id" = ? and "status" = ?`,
			rawUpdate:    `select * from "users" where "id" = 7 and "status" = 'active'`,
			wantShared:   `select * from "users" where "id" = ? and "status" = ?`,
			rawShared:    `select * from "users" where "id" = 7 and "status" = 'active'`,
			customClause: "",
			wantCustom:   `select * from "users" where "id" = ? and "status" = ?`,
		},
		{
			driver:       "sqlserver",
			wantUpdate:   `select * from [users] with(rowlock,updlock,holdlock) where [id] = @p1 and [status] = @p2`,
			rawUpdate:    `select * from [users] with(rowlock,updlock,holdlock) where [id] = 7 and [status] = 'active'`,
			wantShared:   `select * from [users] with(rowlock,holdlock) where [id] = @p1 and [status] = @p2`,
			rawShared:    `select * from [users] with(rowlock,holdlock) where [id] = 7 and [status] = 'active'`,
			customClause: "with(nolock)",
			wantCustom:   `select * from [users] with(nolock) where [id] = @p1 and [status] = @p2`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.driver, func(t *testing.T) {
			t.Run("LockForUpdate_PreviewAndWriteConnectionExecution", func(t *testing.T) {
				preview := dialectQuery(t, tc.driver, "users").Where("id", 7).Where("status", "active").LockForUpdate()
				assert.Equal(t, tc.wantUpdate, preview.ToSql().Get())
				assert.Equal(t, []any{7, "active"}, preview.GetBindings())
				assert.Equal(t, tc.rawUpdate, preview.ToRawSql().Get())

				read := mocksdb.NewBuilder(t)
				write := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				write.EXPECT().SelectContext(mock.Anything, mock.Anything, tc.wantUpdate, 7, "active").
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*[]map[string]any)) = []map[string]any{{"id": int64(7), "status": "active"}}
					}).Return(nil).Once()
				write.EXPECT().Explain(tc.wantUpdate, 7, "active").Return(tc.rawUpdate).Once()

				execQuery := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, read, write, nil, logs)
				var rows []map[string]any
				require.NoError(t, execQuery.Where("id", 7).Where("status", "active").LockForUpdate().Get(&rows))
				require.Len(t, rows, 1)
				assert.Equal(t, int64(7), rows[0]["id"])
			})

			t.Run("SharedLock_PreviewAndWriteConnectionExecution", func(t *testing.T) {
				preview := dialectQuery(t, tc.driver, "users").Where("id", 7).Where("status", "active").SharedLock()
				assert.Equal(t, tc.wantShared, preview.ToSql().Get())
				assert.Equal(t, []any{7, "active"}, preview.GetBindings())
				assert.Equal(t, tc.rawShared, preview.ToRawSql().Get())

				read := mocksdb.NewBuilder(t)
				write := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				write.EXPECT().SelectContext(mock.Anything, mock.Anything, tc.wantShared, 7, "active").
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*[]map[string]any)) = []map[string]any{{"id": int64(7), "status": "active"}}
					}).Return(nil).Once()
				write.EXPECT().Explain(tc.wantShared, 7, "active").Return(tc.rawShared).Once()

				execQuery := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, read, write, nil, logs)
				var rows []map[string]any
				require.NoError(t, execQuery.Where("id", 7).Where("status", "active").SharedLock().Get(&rows))
				require.Len(t, rows, 1)
			})

			t.Run("CustomLockClause", func(t *testing.T) {
				preview := dialectQuery(t, tc.driver, "users").Where("id", 7).Where("status", "active").Lock(tc.customClause)
				assert.Equal(t, tc.wantCustom, preview.ToSql().Get())
				assert.Equal(t, []any{7, "active"}, preview.GetBindings())
			})
		})
	}
}

func TestDialectFinalSQLMatrix_Paginate(t *testing.T) {
	t.Run("StandardPaginate_StripsSelectAndOrderBindingsInCount", func(t *testing.T) {
		cases := []struct {
			driver    string
			wantCount string
			wantPage2 string
			wantPage1 string
		}{
			{
				driver:    "mysql",
				wantCount: "select count(*) as aggregate from `users` where `status` = ? and `tier` >= ?",
				wantPage2: "select `id`, `name`, ? as tag from `users` where `status` = ? and `tier` >= ? order by `id` desc, case when role = ? then 0 else 1 end limit 10 offset 10",
				wantPage1: "select `id`, `name`, ? as tag from `users` where `status` = ? and `tier` >= ? order by `id` desc, case when role = ? then 0 else 1 end limit 10 offset 0",
			},
			{
				driver:    "postgres",
				wantCount: `select count(*) as aggregate from "users" where "status" = $1 and "tier" >= $2`,
				wantPage2: `select "id", "name", $1 as tag from "users" where "status" = $2 and "tier" >= $3 order by "id" desc, case when role = $4 then 0 else 1 end limit 10 offset 10`,
				wantPage1: `select "id", "name", $1 as tag from "users" where "status" = $2 and "tier" >= $3 order by "id" desc, case when role = $4 then 0 else 1 end limit 10 offset 0`,
			},
			{
				driver:    "sqlite",
				wantCount: `select count(*) as aggregate from "users" where "status" = ? and "tier" >= ?`,
				wantPage2: `select "id", "name", ? as tag from "users" where "status" = ? and "tier" >= ? order by "id" desc, case when role = ? then 0 else 1 end limit 10 offset 10`,
				wantPage1: `select "id", "name", ? as tag from "users" where "status" = ? and "tier" >= ? order by "id" desc, case when role = ? then 0 else 1 end limit 10 offset 0`,
			},
			{
				driver:    "sqlserver",
				wantCount: `select count(*) as aggregate from [users] where [status] = @p1 and [tier] >= @p2`,
				wantPage2: `select [id], [name], @p1 as tag from [users] where [status] = @p2 and [tier] >= @p3 order by [id] desc, case when role = @p4 then 0 else 1 end offset 10 rows fetch next 10 rows only`,
				wantPage1: `select top 10 [id], [name], @p1 as tag from [users] where [status] = @p2 and [tier] >= @p3 order by [id] desc, case when role = @p4 then 0 else 1 end`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.driver, func(t *testing.T) {
				// Page 2 execution: verifies COUNT(*) strips SelectRaw & OrderByRaw bindings, then SELECT binds all 4 in order.
				read := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				read.EXPECT().GetContext(mock.Anything, mock.Anything, tc.wantCount, "active", 2).
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*int64)) = 25
					}).Return(nil).Once()
				read.EXPECT().Explain(tc.wantCount, "active", 2).Return(tc.wantCount).Once()

				read.EXPECT().SelectContext(mock.Anything, mock.Anything, tc.wantPage2, "v1", "active", 2, "admin").
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*[]map[string]any)) = []map[string]any{{"id": int64(15), "name": "Alice", "tag": "v1"}}
					}).Return(nil).Once()
				read.EXPECT().Explain(tc.wantPage2, "v1", "active", 2, "admin").Return(tc.wantPage2).Once()

				q2 := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, read, nil, nil, logs)
				var rows []map[string]any
				var total int64
				err := q2.Select("id", "name").
					SelectRaw("? as tag", "v1").
					Where("status", "active").
					Where("tier", ">=", 2).
					OrderBy("id", "desc").
					OrderByRaw("case when role = ? then 0 else 1 end", "admin").
					Paginate(2, 10, &rows, &total)
				require.NoError(t, err)
				assert.Equal(t, int64(25), total)
				require.Len(t, rows, 1)

				// Page 1 execution (offset 0 -> SQL Server uses TOP 10 instead of OFFSET/FETCH).
				readPage1 := mocksdb.NewBuilder(t)
				logsPage1 := &[]db.TxLog{}
				readPage1.EXPECT().GetContext(mock.Anything, mock.Anything, tc.wantCount, "active", 2).
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*int64)) = 25
					}).Return(nil).Once()
				readPage1.EXPECT().Explain(tc.wantCount, "active", 2).Return(tc.wantCount).Once()

				readPage1.EXPECT().SelectContext(mock.Anything, mock.Anything, tc.wantPage1, "v1", "active", 2, "admin").
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*[]map[string]any)) = []map[string]any{{"id": int64(25), "name": "Bob", "tag": "v1"}}
					}).Return(nil).Once()
				readPage1.EXPECT().Explain(tc.wantPage1, "v1", "active", 2, "admin").Return(tc.wantPage1).Once()

				q1 := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, readPage1, nil, nil, logsPage1)
				var page1Rows []map[string]any
				var page1Total int64
				err = q1.Select("id", "name").
					SelectRaw("? as tag", "v1").
					Where("status", "active").
					Where("tier", ">=", 2).
					OrderBy("id", "desc").
					OrderByRaw("case when role = ? then 0 else 1 end", "admin").
					Paginate(1, 10, &page1Rows, &page1Total)
				require.NoError(t, err)
				assert.Equal(t, int64(25), page1Total)
				require.Len(t, page1Rows, 1)
			})
		}
	})

	t.Run("GroupedHavingPaginate_WrapsAggregateTableSubquery", func(t *testing.T) {
		cases := []struct {
			driver    string
			wantCount string
			wantPage  string
		}{
			{
				driver:    "mysql",
				wantCount: "select count(*) as aggregate from (select `department`, count(*) as members from `users` where `active` = ? group by `department` having count(*) >= ?) as `aggregate_table`",
				wantPage:  "select `department`, count(*) as members from `users` where `active` = ? group by `department` having count(*) >= ? order by max(level) > ? desc limit 5 offset 5",
			},
			{
				driver:    "postgres",
				wantCount: `select count(*) as aggregate from (select "department", count(*) as members from "users" where "active" = $1 group by "department" having count(*) >= $2) as "aggregate_table"`,
				wantPage:  `select "department", count(*) as members from "users" where "active" = $1 group by "department" having count(*) >= $2 order by max(level) > $3 desc limit 5 offset 5`,
			},
			{
				driver:    "sqlite",
				wantCount: `select count(*) as aggregate from (select "department", count(*) as members from "users" where "active" = ? group by "department" having count(*) >= ?) as "aggregate_table"`,
				wantPage:  `select "department", count(*) as members from "users" where "active" = ? group by "department" having count(*) >= ? order by max(level) > ? desc limit 5 offset 5`,
			},
			{
				driver:    "sqlserver",
				wantCount: `select count(*) as aggregate from (select [department], count(*) as members from [users] where [active] = @p1 group by [department] having count(*) >= @p2) as [aggregate_table]`,
				wantPage:  `select [department], count(*) as members from [users] where [active] = @p1 group by [department] having count(*) >= @p2 order by max(level) > @p3 desc offset 5 rows fetch next 5 rows only`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.driver, func(t *testing.T) {
				read := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}

				read.EXPECT().GetContext(mock.Anything, mock.Anything, tc.wantCount, true, 3).
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*int64)) = 8
					}).Return(nil).Once()
				read.EXPECT().Explain(tc.wantCount, true, 3).Return(tc.wantCount).Once()

				read.EXPECT().SelectContext(mock.Anything, mock.Anything, tc.wantPage, true, 3, 5).
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*[]map[string]any)) = []map[string]any{{"department": "eng", "members": int64(4)}}
					}).Return(nil).Once()
				read.EXPECT().Explain(tc.wantPage, true, 3, 5).Return(tc.wantPage).Once()

				q := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, read, nil, nil, logs)
				var rows []map[string]any
				var total int64
				err := q.Select("department").
					SelectRaw("count(*) as members").
					Where("active", true).
					GroupBy("department").
					HavingRaw("count(*) >= ?", 3).
					OrderByRaw("max(level) > ? desc", 5).
					Paginate(2, 5, &rows, &total)
				require.NoError(t, err)
				assert.Equal(t, int64(8), total)
				require.Len(t, rows, 1)
			})
		}
	})

	t.Run("SqlServerUnorderedOffset_InjectsSelectZeroOrder", func(t *testing.T) {
		read := mocksdb.NewBuilder(t)
		logs := &[]db.TxLog{}
		const wantCount = `select count(*) as aggregate from [users] where [active] = @p1`
		const wantPage = `select * from [users] where [active] = @p1 order by (SELECT 0) offset 5 rows fetch next 5 rows only`

		read.EXPECT().GetContext(mock.Anything, mock.Anything, wantCount, true).
			Run(func(_ context.Context, dest any, _ string, _ ...any) {
				*(dest.(*int64)) = 9
			}).Return(nil).Once()
		read.EXPECT().Explain(wantCount, true).Return(wantCount).Once()

		read.EXPECT().SelectContext(mock.Anything, mock.Anything, wantPage, true).
			Run(func(_ context.Context, dest any, _ string, _ ...any) {
				*(dest.(*[]map[string]any)) = []map[string]any{{"id": int64(6)}}
			}).Return(nil).Once()
		read.EXPECT().Explain(wantPage, true).Return(wantPage).Once()

		q := dialectQueryWith(t, "sqlserver", "users", contractsdriver.GrammarOptions{}, read, nil, nil, logs)
		var rows []map[string]any
		var total int64
		require.NoError(t, q.Where("active", true).Paginate(2, 5, &rows, &total))
		assert.Equal(t, int64(9), total)
		require.Len(t, rows, 1)
	})

	t.Run("ZeroCountPaginate_ShortCircuitsPageSelect", func(t *testing.T) {
		for _, tc := range []struct {
			driver    string
			wantCount string
		}{
			{"mysql", "select count(*) as aggregate from `users` where `active` = ?"},
			{"postgres", `select count(*) as aggregate from "users" where "active" = $1`},
			{"sqlite", `select count(*) as aggregate from "users" where "active" = ?`},
			{"sqlserver", `select count(*) as aggregate from [users] where [active] = @p1`},
		} {
			t.Run(tc.driver, func(t *testing.T) {
				read := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				read.EXPECT().GetContext(mock.Anything, mock.Anything, tc.wantCount, true).
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*int64)) = 0
					}).Return(nil).Once()
				read.EXPECT().Explain(tc.wantCount, true).Return(tc.wantCount).Once()

				q := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, read, nil, nil, logs)
				rows := []map[string]any{{"stale": true}}
				var total int64
				require.NoError(t, q.Where("active", true).OrderBy("id", "desc").Paginate(1, 10, &rows, &total))
				assert.Zero(t, total)
				assert.Empty(t, rows)
			})
		}
	})

	t.Run("UnionPaginate_WrapsTempTableAndStripsUnionOrders", func(t *testing.T) {
		for _, tc := range []struct {
			driver    string
			wantCount string
			wantPage  string
		}{
			{
				driver:    "mysql",
				wantCount: "select count(*) as aggregate from ((select `id`, `name` from `users` where `tier` = ?) union (select `id`, `name` from `archived_users` where `tier` = ?)) as `temp_table`",
				wantPage:  "(select `id`, `name` from `users` where `tier` = ?) union (select `id`, `name` from `archived_users` where `tier` = ?) order by `id` asc limit 5 offset 5",
			},
			{
				driver:    "postgres",
				wantCount: `select count(*) as aggregate from ((select "id", "name" from "users" where "tier" = $1) union (select "id", "name" from "archived_users" where "tier" = $2)) as "temp_table"`,
				wantPage:  `(select "id", "name" from "users" where "tier" = $1) union (select "id", "name" from "archived_users" where "tier" = $2) order by "id" asc limit 5 offset 5`,
			},
			{
				driver:    "sqlite",
				wantCount: `select count(*) as aggregate from (select * from (select "id", "name" from "users" where "tier" = ?) union select * from (select "id", "name" from "archived_users" where "tier" = ?)) as "temp_table"`,
				wantPage:  `select * from (select "id", "name" from "users" where "tier" = ?) union select * from (select "id", "name" from "archived_users" where "tier" = ?) order by "id" asc limit 5 offset 5`,
			},
			{
				driver:    "sqlserver",
				wantCount: `select count(*) as aggregate from (select * from (select [id], [name] from [users] where [tier] = @p1) as [temp_table] union select * from (select [id], [name] from [archived_users] where [tier] = @p2) as [temp_table]) as [temp_table]`,
				wantPage:  `select * from (select [id], [name] from [users] where [tier] = @p1) as [temp_table] union select * from (select [id], [name] from [archived_users] where [tier] = @p2) as [temp_table] order by [id] asc offset 5 rows fetch next 5 rows only`,
			},
		} {
			t.Run(tc.driver, func(t *testing.T) {
				read := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				read.EXPECT().GetContext(mock.Anything, mock.Anything, tc.wantCount, "pro", "legacy").
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*int64)) = 12
					}).Return(nil).Once()
				read.EXPECT().Explain(tc.wantCount, "pro", "legacy").Return(tc.wantCount).Once()

				read.EXPECT().SelectContext(mock.Anything, mock.Anything, tc.wantPage, "pro", "legacy").
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*[]map[string]any)) = []map[string]any{{"id": int64(6), "name": "Cara"}}
					}).Return(nil).Once()
				read.EXPECT().Explain(tc.wantPage, "pro", "legacy").Return(tc.wantPage).Once()

				q := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, read, nil, nil, logs)
				var rows []map[string]any
				var total int64
				err := q.Select("id", "name").
					Where("tier", "pro").
					Union(func(sub contractsdb.Query) {
						sub.From("archived_users").Select("id", "name").Where("tier", "legacy")
					}).
					OrderBy("id", "asc").
					Paginate(2, 5, &rows, &total)
				require.NoError(t, err)
				assert.Equal(t, int64(12), total)
				require.Len(t, rows, 1)
			})
		}
	})
}

func TestDialectFinalSQLMatrix_SimplePaginateAndCursorPaginate(t *testing.T) {
	t.Run("SimplePaginate_LimitPlusOneProbe", func(t *testing.T) {
		cases := []struct {
			driver  string
			wantSQL string
		}{
			{
				driver:  "mysql",
				wantSQL: "select * from `users` where `tenant_id` = ? order by `id` asc limit 3 offset 2",
			},
			{
				driver:  "postgres",
				wantSQL: `select * from "users" where "tenant_id" = $1 order by "id" asc limit 3 offset 2`,
			},
			{
				driver:  "sqlite",
				wantSQL: `select * from "users" where "tenant_id" = ? order by "id" asc limit 3 offset 2`,
			},
			{
				driver:  "sqlserver",
				wantSQL: `select * from [users] where [tenant_id] = @p1 order by [id] asc offset 2 rows fetch next 3 rows only`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.driver, func(t *testing.T) {
				read := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				read.EXPECT().SelectContext(mock.Anything, mock.Anything, tc.wantSQL, 42).
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*[]map[string]any)) = []map[string]any{
							{"id": int64(3)},
							{"id": int64(4)},
							{"id": int64(5)},
						}
					}).Return(nil).Once()
				read.EXPECT().Explain(tc.wantSQL, 42).Return(tc.wantSQL).Once()

				q := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, read, nil, nil, logs)
				var rows []map[string]any
				hasMore, err := q.Where("tenant_id", 42).OrderBy("id", "asc").SimplePaginate(2, 2, &rows)
				require.NoError(t, err)
				assert.True(t, hasMore)
				require.Len(t, rows, 2)
				assert.Equal(t, int64(3), rows[0]["id"])
				assert.Equal(t, int64(4), rows[1]["id"])
			})
		}
	})

	t.Run("CursorPaginate_InitialForwardAndBackwardKeyset", func(t *testing.T) {
		cases := []struct {
			driver       string
			wantInitial  string
			wantForward  string
			wantBackward string
		}{
			{
				driver:       "mysql",
				wantInitial:  "select * from `users` where `tenant_id` = ? order by `created_at` asc, `id` desc limit 3",
				wantForward:  "select * from `users` where `tenant_id` = ? and (`created_at` > ? or (`created_at` = ? and (`id` < ?))) order by `created_at` asc, `id` desc limit 3",
				wantBackward: "select * from `users` where `tenant_id` = ? and (`created_at` < ? or (`created_at` = ? and (`id` > ?))) order by `created_at` desc, `id` asc limit 3",
			},
			{
				driver:       "postgres",
				wantInitial:  `select * from "users" where "tenant_id" = $1 order by "created_at" asc, "id" desc limit 3`,
				wantForward:  `select * from "users" where "tenant_id" = $1 and ("created_at" > $2 or ("created_at" = $3 and ("id" < $4))) order by "created_at" asc, "id" desc limit 3`,
				wantBackward: `select * from "users" where "tenant_id" = $1 and ("created_at" < $2 or ("created_at" = $3 and ("id" > $4))) order by "created_at" desc, "id" asc limit 3`,
			},
			{
				driver:       "sqlite",
				wantInitial:  `select * from "users" where "tenant_id" = ? order by "created_at" asc, "id" desc limit 3`,
				wantForward:  `select * from "users" where "tenant_id" = ? and ("created_at" > ? or ("created_at" = ? and ("id" < ?))) order by "created_at" asc, "id" desc limit 3`,
				wantBackward: `select * from "users" where "tenant_id" = ? and ("created_at" < ? or ("created_at" = ? and ("id" > ?))) order by "created_at" desc, "id" asc limit 3`,
			},
			{
				driver:       "sqlserver",
				wantInitial:  `select top 3 * from [users] where [tenant_id] = @p1 order by [created_at] asc, [id] desc`,
				wantForward:  `select top 3 * from [users] where [tenant_id] = @p1 and ([created_at] > @p2 or ([created_at] = @p3 and ([id] < @p4))) order by [created_at] asc, [id] desc`,
				wantBackward: `select top 3 * from [users] where [tenant_id] = @p1 and ([created_at] < @p2 or ([created_at] = @p3 and ([id] > @p4))) order by [created_at] desc, [id] asc`,
			},
		}

		for _, tc := range cases {
			t.Run(tc.driver, func(t *testing.T) {
				// 1. Initial page (empty cursor): probes 3 rows, trims to 2, mints forward NextCursor.
				readInit := mocksdb.NewBuilder(t)
				logsInit := &[]db.TxLog{}
				readInit.EXPECT().SelectContext(mock.Anything, mock.Anything, tc.wantInitial, 9).
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*[]map[string]any)) = []map[string]any{
							{"created_at": "2026-01-01", "id": int64(30)},
							{"created_at": "2026-01-02", "id": int64(20)},
							{"created_at": "2026-01-02", "id": int64(10)},
						}
					}).Return(nil).Once()
				readInit.EXPECT().Explain(tc.wantInitial, 9).Return(tc.wantInitial).Once()

				qInit := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, readInit, nil, nil, logsInit)
				var firstDest []map[string]any
				firstPage, err := qInit.Where("tenant_id", 9).
					OrderBy("created_at", "asc").
					OrderBy("id", "desc").
					CursorPaginate(2, "", &firstDest)
				require.NoError(t, err)
				assert.True(t, firstPage.HasMorePages)
				require.NotNil(t, firstPage.NextCursor)
				assert.Nil(t, firstPage.PreviousCursor)
				require.Len(t, firstPage.Items, 2)
				assert.Equal(t, int64(30), firstPage.Items[0]["id"])
				assert.Equal(t, int64(20), firstPage.Items[1]["id"])
				// dest receives the trimmed display page matching firstPage.Items (not the extra perPage+1 probe row).
				require.Len(t, firstDest, 2)

				// 2. Forward page using minted NextCursor: binds tenant_id + lexicographic keyset ($1..$4 / @p1..@p4).
				readFwd := mocksdb.NewBuilder(t)
				logsFwd := &[]db.TxLog{}
				readFwd.EXPECT().SelectContext(mock.Anything, mock.Anything, tc.wantForward, 9, "2026-01-02", "2026-01-02", json.Number("20")).
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*[]map[string]any)) = []map[string]any{
							{"created_at": "2026-01-02", "id": int64(10)},
							{"created_at": "2026-01-03", "id": int64(5)},
						}
					}).Return(nil).Once()
				readFwd.EXPECT().Explain(tc.wantForward, 9, "2026-01-02", "2026-01-02", json.Number("20")).Return(tc.wantForward).Once()

				qFwd := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, readFwd, nil, nil, logsFwd)
				var secondDest []map[string]any
				secondPage, err := qFwd.Where("tenant_id", 9).
					OrderBy("created_at", "asc").
					OrderBy("id", "desc").
					CursorPaginate(2, *firstPage.NextCursor, &secondDest)
				require.NoError(t, err)
				assert.False(t, secondPage.HasMorePages)
				assert.Nil(t, secondPage.NextCursor)
				require.NotNil(t, secondPage.PreviousCursor)
				require.Len(t, secondDest, 2)

				// 3. Backward page using minted PreviousCursor: flips ORDER BY per column and reverses rows back into display order.
				readBack := mocksdb.NewBuilder(t)
				logsBack := &[]db.TxLog{}
				readBack.EXPECT().SelectContext(mock.Anything, mock.Anything, tc.wantBackward, 9, "2026-01-02", "2026-01-02", json.Number("10")).
					Run(func(_ context.Context, dest any, _ string, _ ...any) {
						*(dest.(*[]map[string]any)) = []map[string]any{
							{"created_at": "2026-01-02", "id": int64(20)},
							{"created_at": "2026-01-01", "id": int64(30)},
						}
					}).Return(nil).Once()
				readBack.EXPECT().Explain(tc.wantBackward, 9, "2026-01-02", "2026-01-02", json.Number("10")).Return(tc.wantBackward).Once()

				qBack := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, readBack, nil, nil, logsBack)
				var backDest []map[string]any
				backPage, err := qBack.Where("tenant_id", 9).
					OrderBy("created_at", "asc").
					OrderBy("id", "desc").
					CursorPaginate(2, *secondPage.PreviousCursor, &backDest)
				require.NoError(t, err)
				require.Len(t, backPage.Items, 2)
				assert.Equal(t, int64(30), backDest[0]["id"])
				assert.Equal(t, int64(20), backDest[1]["id"])
			})
		}
	})
}

func TestDialectFinalSQLMatrix_ForPageAndIdSeeking(t *testing.T) {
	cases := []struct {
		driver       string
		wantForPage  string
		rawForPage   string
		wantBefore   string
		rawBefore    string
		wantAfter    string
		rawAfter     string
		wantAfterNil string
	}{
		{
			driver:       "mysql",
			wantForPage:  "select * from `users` where `active` = ? order by `id` asc limit 10 offset 20",
			rawForPage:   "select * from `users` where `active` = 1 order by `id` asc limit 10 offset 20",
			wantBefore:   "select * from `users` where `active` = ? and `id` < ? order by `id` desc limit 10",
			rawBefore:    "select * from `users` where `active` = 1 and `id` < 50 order by `id` desc limit 10",
			wantAfter:    "select * from `users` where `active` = ? and `id` > ? order by `id` asc limit 10",
			rawAfter:     "select * from `users` where `active` = 1 and `id` > 50 order by `id` asc limit 10",
			wantAfterNil: "select * from `users` where `active` = ? and `user_id` is not null order by `user_id` asc limit 10",
		},
		{
			driver:       "postgres",
			wantForPage:  `select * from "users" where "active" = $1 order by "id" asc limit 10 offset 20`,
			rawForPage:   `select * from "users" where "active" = 1 order by "id" asc limit 10 offset 20`,
			wantBefore:   `select * from "users" where "active" = $1 and "id" < $2 order by "id" desc limit 10`,
			rawBefore:    `select * from "users" where "active" = 1 and "id" < 50 order by "id" desc limit 10`,
			wantAfter:    `select * from "users" where "active" = $1 and "id" > $2 order by "id" asc limit 10`,
			rawAfter:     `select * from "users" where "active" = 1 and "id" > 50 order by "id" asc limit 10`,
			wantAfterNil: `select * from "users" where "active" = $1 and "user_id" is not null order by "user_id" asc limit 10`,
		},
		{
			driver:       "sqlite",
			wantForPage:  `select * from "users" where "active" = ? order by "id" asc limit 10 offset 20`,
			rawForPage:   `select * from "users" where "active" = 1 order by "id" asc limit 10 offset 20`,
			wantBefore:   `select * from "users" where "active" = ? and "id" < ? order by "id" desc limit 10`,
			rawBefore:    `select * from "users" where "active" = 1 and "id" < 50 order by "id" desc limit 10`,
			wantAfter:    `select * from "users" where "active" = ? and "id" > ? order by "id" asc limit 10`,
			rawAfter:     `select * from "users" where "active" = 1 and "id" > 50 order by "id" asc limit 10`,
			wantAfterNil: `select * from "users" where "active" = ? and "user_id" is not null order by "user_id" asc limit 10`,
		},
		{
			driver:       "sqlserver",
			wantForPage:  `select * from [users] where [active] = @p1 order by [id] asc offset 20 rows fetch next 10 rows only`,
			rawForPage:   `select * from [users] where [active] = 1 order by [id] asc offset 20 rows fetch next 10 rows only`,
			wantBefore:   `select top 10 * from [users] where [active] = @p1 and [id] < @p2 order by [id] desc`,
			rawBefore:    `select top 10 * from [users] where [active] = 1 and [id] < 50 order by [id] desc`,
			wantAfter:    `select top 10 * from [users] where [active] = @p1 and [id] > @p2 order by [id] asc`,
			rawAfter:     `select top 10 * from [users] where [active] = 1 and [id] > 50 order by [id] asc`,
			wantAfterNil: `select top 10 * from [users] where [active] = @p1 and [user_id] is not null order by [user_id] asc`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.driver, func(t *testing.T) {
			forPage := dialectQuery(t, tc.driver, "users").Where("active", true).OrderBy("id", "asc").ForPage(3, 10)
			assert.Equal(t, tc.wantForPage, forPage.ToSql().Get())
			assert.Equal(t, tc.rawForPage, forPage.ToRawSql().Get())

			// Pre-existing conflicting OrderBy("id", "asc") must be replaced by ForPageBeforeId's descending order.
			before := dialectQuery(t, tc.driver, "users").Where("active", true).OrderBy("id", "asc").ForPageBeforeId(10, 50)
			assert.Equal(t, tc.wantBefore, before.ToSql().Get())
			assert.Equal(t, []any{true, 50}, before.GetBindings())
			assert.Equal(t, tc.rawBefore, before.ToRawSql().Get())

			// Pre-existing conflicting OrderBy("id", "desc") must be replaced by ForPageAfterId's ascending order.
			after := dialectQuery(t, tc.driver, "users").Where("active", true).OrderBy("id", "desc").ForPageAfterId(10, 50)
			assert.Equal(t, tc.wantAfter, after.ToSql().Get())
			assert.Equal(t, []any{true, 50}, after.GetBindings())
			assert.Equal(t, tc.rawAfter, after.ToRawSql().Get())

			afterNil := dialectQuery(t, tc.driver, "users").Where("active", true).ForPageAfterId(10, nil, "user_id")
			assert.Equal(t, tc.wantAfterNil, afterNil.ToSql().Get())
			assert.Equal(t, []any{true}, afterNil.GetBindings())
		})
	}
}

func TestDialectFinalSQLMatrix_JSONWheres(t *testing.T) {
	type jsonTarget struct {
		name            string
		driver          string
		options         contractsdriver.GrammarOptions
		wantContainsOr  string
		containsArgs    []any
		rawContainsOr   string
		wantDoesnt      string
		doesntArgs      []any
		wantContainsKey string
		wantDoesntKey   string
		wantLength      string
		rawLength       string
		wantPathEq      string
		wantSliceDoesnt string
		sliceDoesntArgs []any
	}

	targets := []jsonTarget{
		{
			name:            "mysql",
			driver:          "mysql",
			wantContainsOr:  "select * from `users` where json_contains(`data`, ?, '$.\"roles\"') or json_contains(`data`, ?, '$.\"roles\"')",
			containsArgs:    []any{`"admin"`, `"editor"`},
			rawContainsOr:   "select * from `users` where json_contains(`data`, '\"admin\"', '$.\"roles\"') or json_contains(`data`, '\"editor\"', '$.\"roles\"')",
			wantDoesnt:      "select * from `users` where not json_contains(`data`, ?, '$.\"roles\"') and `id` = ?",
			doesntArgs:      []any{`"guest"`, 7},
			wantContainsKey: "select * from `users` where ifnull(json_contains_path(`data`, 'one', '$.\"profile\".\"email\"'), 0) and `id` = ?",
			wantDoesntKey:   "select * from `users` where not ifnull(json_contains_path(`data`, 'one', '$.\"profile\".\"phone\"'), 0) and `id` = ?",
			wantLength:      "select * from `users` where json_length(`data`, '$.\"tags\"') >= ? or json_length(`data`, '$.\"tags\"') = ?",
			rawLength:       "select * from `users` where json_length(`data`, '$.\"tags\"') >= 2 or json_length(`data`, '$.\"tags\"') = 0",
			wantPathEq:      "select * from `users` where json_unquote(json_extract(`data`, '$.\"profile\".\"name\"')) = ?",
			wantSliceDoesnt: "select * from `users` where not json_contains(`data`, ?, '$.\"roles\"') and `id` = ?",
			sliceDoesntArgs: []any{`["guest","banned"]`, 7},
		},
		{
			name:            "mariadb",
			driver:          "mysql",
			options:         finalMatrixServerVersionOptions("10.11.8-MariaDB"),
			wantContainsOr:  "select * from `users` where json_contains(`data`, ?, '$.\"roles\"') or json_contains(`data`, ?, '$.\"roles\"')",
			containsArgs:    []any{`"admin"`, `"editor"`},
			rawContainsOr:   "select * from `users` where json_contains(`data`, '\"admin\"', '$.\"roles\"') or json_contains(`data`, '\"editor\"', '$.\"roles\"')",
			wantDoesnt:      "select * from `users` where not json_contains(`data`, ?, '$.\"roles\"') and `id` = ?",
			doesntArgs:      []any{`"guest"`, 7},
			wantContainsKey: "select * from `users` where ifnull(json_contains_path(`data`, 'one', '$.\"profile\".\"email\"'), 0) and `id` = ?",
			wantDoesntKey:   "select * from `users` where not ifnull(json_contains_path(`data`, 'one', '$.\"profile\".\"phone\"'), 0) and `id` = ?",
			wantLength:      "select * from `users` where json_length(`data`, '$.\"tags\"') >= ? or json_length(`data`, '$.\"tags\"') = ?",
			rawLength:       "select * from `users` where json_length(`data`, '$.\"tags\"') >= 2 or json_length(`data`, '$.\"tags\"') = 0",
			wantPathEq:      "select * from `users` where json_value(`data`, '$.\"profile\".\"name\"') = ?",
			wantSliceDoesnt: "select * from `users` where not json_contains(`data`, ?, '$.\"roles\"') and `id` = ?",
			sliceDoesntArgs: []any{`["guest","banned"]`, 7},
		},
		{
			name:            "postgres",
			driver:          "postgres",
			wantContainsOr:  `select * from "users" where ("data"->'roles')::jsonb @> $1 or ("data"->'roles')::jsonb @> $2`,
			containsArgs:    []any{`"admin"`, `"editor"`},
			rawContainsOr:   `select * from "users" where ("data"->'roles')::jsonb @> '"admin"' or ("data"->'roles')::jsonb @> '"editor"'`,
			wantDoesnt:      `select * from "users" where not ("data"->'roles')::jsonb @> $1 and "id" = $2`,
			doesntArgs:      []any{`"guest"`, 7},
			wantContainsKey: `select * from "users" where coalesce(("data"->'profile')::jsonb ? 'email', false) and "id" = $1`,
			wantDoesntKey:   `select * from "users" where not coalesce(("data"->'profile')::jsonb ? 'phone', false) and "id" = $1`,
			wantLength:      `select * from "users" where jsonb_array_length(("data"->'tags')::jsonb) >= $1 or jsonb_array_length(("data"->'tags')::jsonb) = $2`,
			rawLength:       `select * from "users" where jsonb_array_length(("data"->'tags')::jsonb) >= 2 or jsonb_array_length(("data"->'tags')::jsonb) = 0`,
			wantPathEq:      `select * from "users" where "data"->'profile'->>'name' = $1`,
			wantSliceDoesnt: `select * from "users" where not ("data"->'roles')::jsonb @> $1 and "id" = $2`,
			sliceDoesntArgs: []any{`["guest","banned"]`, 7},
		},
		{
			name:            "sqlite",
			driver:          "sqlite",
			wantContainsOr:  `select * from "users" where exists (select 1 from json_each("data", '$."roles"') where "json_each"."value" is ?) or exists (select 1 from json_each("data", '$."roles"') where "json_each"."value" is ?)`,
			containsArgs:    []any{"admin", "editor"},
			rawContainsOr:   `select * from "users" where exists (select 1 from json_each("data", '$."roles"') where "json_each"."value" is 'admin') or exists (select 1 from json_each("data", '$."roles"') where "json_each"."value" is 'editor')`,
			wantDoesnt:      `select * from "users" where not exists (select 1 from json_each("data", '$."roles"') where "json_each"."value" is ?) and "id" = ?`,
			doesntArgs:      []any{"guest", 7},
			wantContainsKey: `select * from "users" where json_type("data", '$."profile"."email"') is not null and "id" = ?`,
			wantDoesntKey:   `select * from "users" where not json_type("data", '$."profile"."phone"') is not null and "id" = ?`,
			wantLength:      `select * from "users" where json_array_length("data", '$."tags"') >= ? or json_array_length("data", '$."tags"') = ?`,
			rawLength:       `select * from "users" where json_array_length("data", '$."tags"') >= 2 or json_array_length("data", '$."tags"') = 0`,
			wantPathEq:      `select * from "users" where json_extract("data", '$."profile"."name"') = ?`,
			wantSliceDoesnt: `select * from "users" where not (exists (select 1 from json_each("data", '$."roles"') where "json_each"."value" is ?) and exists (select 1 from json_each("data", '$."roles"') where "json_each"."value" is ?)) and "id" = ?`,
			sliceDoesntArgs: []any{"guest", "banned", 7},
		},
		{
			name:            "sqlserver",
			driver:          "sqlserver",
			wantContainsOr:  `select * from [users] where @p1 in (select [value] from openjson([data], '$."roles"')) or @p2 in (select [value] from openjson([data], '$."roles"'))`,
			containsArgs:    []any{"admin", "editor"},
			rawContainsOr:   `select * from [users] where 'admin' in (select [value] from openjson([data], '$."roles"')) or 'editor' in (select [value] from openjson([data], '$."roles"'))`,
			wantDoesnt:      `select * from [users] where not @p1 in (select [value] from openjson([data], '$."roles"')) and [id] = @p2`,
			doesntArgs:      []any{"guest", 7},
			wantContainsKey: `select * from [users] where 'email' in (select [key] from openjson([data], '$."profile"')) and [id] = @p1`,
			wantDoesntKey:   `select * from [users] where not 'phone' in (select [key] from openjson([data], '$."profile"')) and [id] = @p1`,
			wantLength:      `select * from [users] where (select count(*) from openjson([data], '$."tags"')) >= @p1 or (select count(*) from openjson([data], '$."tags"')) = @p2`,
			rawLength:       `select * from [users] where (select count(*) from openjson([data], '$."tags"')) >= 2 or (select count(*) from openjson([data], '$."tags"')) = 0`,
			wantPathEq:      `select * from [users] where json_value([data], '$."profile"."name"') = @p1`,
			wantSliceDoesnt: `select * from [users] where not (@p1 in (select [value] from openjson([data], '$."roles"')) and @p2 in (select [value] from openjson([data], '$."roles"'))) and [id] = @p3`,
			sliceDoesntArgs: []any{"guest", "banned", 7},
		},
	}

	for _, tc := range targets {
		t.Run(tc.name, func(t *testing.T) {
			newQ := func() *db.Query {
				return dialectQueryWith(t, tc.driver, "users", tc.options, nil, nil, nil, nil)
			}

			t.Run("WhereJsonContains_And_OrWhereJsonContains", func(t *testing.T) {
				q := newQ().WhereJsonContains("data->roles", "admin").OrWhereJsonContains("data->roles", "editor")
				assert.Equal(t, tc.wantContainsOr, q.ToSql().Get())
				assert.Equal(t, tc.containsArgs, q.GetBindings())
				assert.Equal(t, tc.rawContainsOr, q.ToRawSql().Get())
			})

			t.Run("WhereJsonDoesntContain_And_OrWhereJsonDoesntContain", func(t *testing.T) {
				build := func(q contractsdb.Query) contractsdb.Query {
					return q.WhereJsonDoesntContain("data->roles", "guest").Where("id", 7)
				}
				q := build(newQ())
				assert.Equal(t, tc.wantDoesnt, q.ToSql().Get())
				assert.Equal(t, tc.doesntArgs, q.GetBindings())

				sliceDoesnt := newQ().WhereJsonDoesntContain("data->roles", []string{"guest", "banned"}).Where("id", 7)
				assert.Equal(t, tc.wantSliceDoesnt, sliceDoesnt.ToSql().Get())
				assert.Equal(t, tc.sliceDoesntArgs, sliceDoesnt.GetBindings())
			})

			t.Run("WhereJsonContainsKey_And_OrWhereJsonContainsKey", func(t *testing.T) {
				q := newQ().WhereJsonContainsKey("data->profile->email").Where("id", 7)
				assert.Equal(t, tc.wantContainsKey, q.ToSql().Get())
				assert.Equal(t, []any{7}, q.GetBindings())

				orKey := newQ().Where("id", 7).OrWhereJsonContainsKey("data->profile->email")
				assert.Contains(t, orKey.ToSql().Get(), " or ")
				assert.Equal(t, []any{7}, orKey.GetBindings())
			})

			t.Run("WhereJsonDoesntContainKey_And_OrWhereJsonDoesntContainKey", func(t *testing.T) {
				q := newQ().WhereJsonDoesntContainKey("data->profile->phone").Where("id", 7)
				assert.Equal(t, tc.wantDoesntKey, q.ToSql().Get())
				assert.Equal(t, []any{7}, q.GetBindings())

				orNotKey := newQ().Where("id", 7).OrWhereJsonDoesntContainKey("data->profile->phone")
				assert.Contains(t, orNotKey.ToSql().Get(), " or not ")
				assert.Equal(t, []any{7}, orNotKey.GetBindings())
			})

			t.Run("WhereJsonLength_And_OrWhereJsonLength", func(t *testing.T) {
				q := newQ().WhereJsonLength("data->tags", ">=", 2).OrWhereJsonLength("data->tags", 0)
				assert.Equal(t, tc.wantLength, q.ToSql().Get())
				assert.Equal(t, []any{2, 0}, q.GetBindings())
				assert.Equal(t, tc.rawLength, q.ToRawSql().Get())
			})

			t.Run("WhereJsonSelectorEquality", func(t *testing.T) {
				q := newQ().Where("data->profile->name", "Alice")
				assert.Equal(t, tc.wantPathEq, q.ToSql().Get())
				assert.Equal(t, []any{"Alice"}, q.GetBindings())
			})
		})
	}
}

func TestDialectFinalSQLMatrix_PlaceholderRebindingAndQuotingEdgeCases(t *testing.T) {
	t.Run("Postgres_TrailingBackslash_EscapeString_And_JSONBQuestionOperator", func(t *testing.T) {
		// Bound trailing backslash value: standard SQL string literal does not escape closing quote.
		boundBackslash := dialectQuery(t, "postgres", "users").Where("path", `C:\`).Where("id", 7)
		assert.Equal(t, `select * from "users" where "path" = $1 and "id" = $2`, boundBackslash.ToSql().Get())
		assert.Equal(t, []any{`C:\`, 7}, boundBackslash.GetBindings())
		assert.Equal(t, `select * from "users" where "path" = 'C:\' and "id" = 7`, boundBackslash.ToRawSql().Get())

		// Raw literal trailing backslash `'C:\'` before a real `?` binding.
		rawBackslash := dialectQuery(t, "postgres", "users").WhereRaw(`"path" = 'C:\' and "id" = ?`, []any{7})
		assert.Equal(t, `select * from "users" where "path" = 'C:\' and "id" = $1`, rawBackslash.ToSql().Get())
		assert.Equal(t, []any{7}, rawBackslash.GetBindings())
		assert.Equal(t, `select * from "users" where "path" = 'C:\' and "id" = 7`, rawBackslash.ToRawSql().Get())

		// PostgreSQL E'...' C-style escape string containing `\'` and literal `?` + `$1` text.
		eString := dialectQuery(t, "postgres", "users").WhereRaw(`"note" = E'it\'s ? and $1' and "id" = ?`, []any{7})
		assert.Equal(t, `select * from "users" where "note" = E'it\'s ? and $1' and "id" = $1`, eString.ToSql().Get())
		assert.Equal(t, []any{7}, eString.GetBindings())
		assert.Equal(t, `select * from "users" where "note" = E'it\'s ? and $1' and "id" = 7`, eString.ToRawSql().Get())

		// PostgreSQL JSONB `?` operator escaped via `??` in WhereRaw alongside bound parameters.
		jsonbRaw := dialectQuery(t, "postgres", "users").WhereRaw(`"data" ?? ?`, []any{"key"}).Where("id", 7)
		assert.Equal(t, `select * from "users" where "data" ? $1 and "id" = $2`, jsonbRaw.ToSql().Get())
		assert.Equal(t, []any{"key", 7}, jsonbRaw.GetBindings())
		assert.Equal(t, `select * from "users" where "data" ? 'key' and "id" = 7`, jsonbRaw.ToRawSql().Get())

		// PostgreSQL JSONB `?` operator via fluent Where("data", "?", "key") + double-quoted identifier with `?`.
		jsonbFluent := dialectQuery(t, "postgres", "users").SelectRaw(`1 as "active?"`).Where("data", "?", "key").Where("id", 7)
		assert.Equal(t, `select 1 as "active?" from "users" where "data" ? $1 and "id" = $2`, jsonbFluent.ToSql().Get())
		assert.Equal(t, []any{"key", 7}, jsonbFluent.GetBindings())
		assert.Equal(t, `select 1 as "active?" from "users" where "data" ? 'key' and "id" = 7`, jsonbFluent.ToRawSql().Get())

		// PostgreSQL JSONB `?|` and `?&` operators escaped via `??|` / `??&` against text[] parameters.
		jsonbAnyAll := dialectQuery(t, "postgres", "users").
			WhereRaw(`"data" ??| ?::text[] and "data" ??& ?::text[]`, []any{"{k1,k2}", "{k3}"}).
			Where("id", 7)
		assert.Equal(t, `select * from "users" where "data" ?| $1::text[] and "data" ?& $2::text[] and "id" = $3`, jsonbAnyAll.ToSql().Get())
		assert.Equal(t, []any{"{k1,k2}", "{k3}", 7}, jsonbAnyAll.GetBindings())
		assert.Equal(t, `select * from "users" where "data" ?| '{k1,k2}'::text[] and "data" ?& '{k3}'::text[] and "id" = 7`, jsonbAnyAll.ToRawSql().Get())
	})

	t.Run("Postgres_ArrayConstructorBracketsInToRawSql", func(t *testing.T) {
		// In PostgreSQL, `[...]` is ARRAY constructor / subscript syntax rather than a SQL Server
		// bracket-quoted identifier. ReplacePlaceholders correctly numbers `array[?, ?]` as
		// `array[$1, $2]`, and ToRawSql() must interpolate `$1, $2, $3` inside `array[...]` too.
		arrayConstructor := dialectQuery(t, "postgres", "users").
			WhereRaw(`"data" ??| array[?, ?] and "data" ??& array[?]`, []any{"k1", "k2", "k3"}).
			Where("id", 7)
		assert.Equal(t, `select * from "users" where "data" ?| array[$1, $2] and "data" ?& array[$3] and "id" = $4`, arrayConstructor.ToSql().Get())
		assert.Equal(t, []any{"k1", "k2", "k3", 7}, arrayConstructor.GetBindings())
		assert.Equal(t, `select * from "users" where "data" ?| array['k1', 'k2'] and "data" ?& array['k3'] and "id" = 7`, arrayConstructor.ToRawSql().Get())
	})

	t.Run("Postgres_ScanLexicalDisambiguation_DollarQuotes_Comments_MultiCharOps_And_UnboundRaw", func(t *testing.T) {
		// 1. Zero-binding WhereRaw / SelectRaw / db.Raw containing native JSONB `?` operator alongside
		// outer bound `.Where("id", 7)` must NOT steal `$1` or require `??`.
		unboundRaw := dialectQuery(t, "postgres", "users").
			SelectRaw(`"data" ? 'email' as "has_email"`).
			WhereRaw(`"data" ? 'verified'`, nil).
			Where("id", 7).
			OrderByRaw(`"data" ? 'pinned' desc`)
		assert.Equal(t,
			`select "data" ? 'email' as "has_email" from "users" where "data" ? 'verified' and "id" = $1 order by "data" ? 'pinned' desc`,
			unboundRaw.ToSql().Get(),
		)
		assert.Equal(t, []any{7}, unboundRaw.GetBindings())
		assert.Equal(t,
			`select "data" ? 'email' as "has_email" from "users" where "data" ? 'verified' and "id" = 7 order by "data" ? 'pinned' desc`,
			unboundRaw.ToRawSql().Get(),
		)

		// 2. Unescaped multi-char Postgres `?` operators (`@?`, `?|`, `?&`) mixed with `?` parameters in WhereRaw.
		multiCharOps := dialectQuery(t, "postgres", "users").
			WhereRaw(`"data" @? ? and "data" ?| array[?, ?] and "data" ?& ?::text[]`, []any{"$.profile", "admin", "owner", "{active}"}).
			Where("id", 7)
		assert.Equal(t,
			`select * from "users" where "data" @? $1 and "data" ?| array[$2, $3] and "data" ?& $4::text[] and "id" = $5`,
			multiCharOps.ToSql().Get(),
		)
		assert.Equal(t,
			`select * from "users" where "data" @? '$.profile' and "data" ?| array['admin', 'owner'] and "data" ?& '{active}'::text[] and "id" = 7`,
			multiCharOps.ToRawSql().Get(),
		)

		// 3. Dollar-quoted strings (`$$...$$`, `$json$...$json$`) + line comments + nested block comments
		// containing odd apostrophes `'`, `?`, and `$1`.
		lexical := dialectQuery(t, "postgres", "users").
			SelectRaw("$$it's a ? literal$$ as \"dq\", $json$ {\"q\": \"it's $1 ?\"} $json$ as \"tq\"").
			WhereRaw("/* outer ? /* inner 'it's ?' */ ? */ \"status\" = ? -- user's status?\n", []any{"active"}).
			Where("id", 7)
		assert.Equal(t,
			"select $$it's a ? literal$$ as \"dq\", $json$ {\"q\": \"it's $1 ?\"} $json$ as \"tq\" from \"users\" where /* outer ? /* inner 'it's ?' */ ? */ \"status\" = $1 -- user's status?\n and \"id\" = $2",
			lexical.ToSql().Get(),
		)
		assert.Equal(t,
			"select $$it's a ? literal$$ as \"dq\", $json$ {\"q\": \"it's $1 ?\"} $json$ as \"tq\" from \"users\" where /* outer ? /* inner 'it's ?' */ ? */ \"status\" = 'active' -- user's status?\n and \"id\" = 7",
			lexical.ToRawSql().Get(),
		)

		// 4. Pure zero-binding query containing JSONB `?` operator passes `?` straight through.
		zeroBind := dialectQuery(t, "postgres", "users").WhereRaw(`"data" ? 'email'`, nil)
		assert.Equal(t, `select * from "users" where "data" ? 'email'`, zeroBind.ToSql().Get())
		assert.Equal(t, `select * from "users" where "data" ? 'email'`, zeroBind.ToRawSql().Get())
	})

	t.Run("SqlServer_TrailingBackslash_And_BracketedQuestionMarkIdentifiers", func(t *testing.T) {
		// Bound trailing backslash value on SQL Server.
		boundBackslash := dialectQuery(t, "sqlserver", "users").Where("path", `C:\`).Where("id", 7)
		assert.Equal(t, `select * from [users] where [path] = @p1 and [id] = @p2`, boundBackslash.ToSql().Get())
		assert.Equal(t, []any{`C:\`, 7}, boundBackslash.GetBindings())
		assert.Equal(t, `select * from [users] where [path] = 'C:\' and [id] = 7`, boundBackslash.ToRawSql().Get())

		// Raw literal trailing backslash `'C:\'` before a real `?` binding on SQL Server.
		rawBackslash := dialectQuery(t, "sqlserver", "users").WhereRaw(`[path] = 'C:\' and [id] = ?`, []any{7})
		assert.Equal(t, `select * from [users] where [path] = 'C:\' and [id] = @p1`, rawBackslash.ToSql().Get())
		assert.Equal(t, []any{7}, rawBackslash.GetBindings())
		assert.Equal(t, `select * from [users] where [path] = 'C:\' and [id] = 7`, rawBackslash.ToRawSql().Get())

		// Bracketed alias `[active?]` containing `?` must not consume or shift `@p1`.
		bracketed := dialectQuery(t, "sqlserver", "users").SelectRaw("1 as [active?]").Where("id", 7)
		assert.Equal(t, `select 1 as [active?] from [users] where [id] = @p1`, bracketed.ToSql().Get())
		assert.Equal(t, []any{7}, bracketed.GetBindings())
		assert.Equal(t, `select 1 as [active?] from [users] where [id] = 7`, bracketed.ToRawSql().Get())

		// Escaped closing bracket `]]` + `?` + `@p1` inside bracketed identifier and quoted string literal.
		escapedBracket := dialectQuery(t, "sqlserver", "users").
			SelectRaw("1 as [col]]with?and@p1]").
			WhereRaw(`[path] = 'C:\' and [note] = 'keep ? and @p2' and [id] = ?`, []any{7}).
			Where("name", "O'Reilly?")
		assert.Equal(t, `select 1 as [col]]with?and@p1] from [users] where [path] = 'C:\' and [note] = 'keep ? and @p2' and [id] = @p1 and [name] = @p2`, escapedBracket.ToSql().Get())
		assert.Equal(t, []any{7, "O'Reilly?"}, escapedBracket.GetBindings())
		assert.Equal(t, `select 1 as [col]]with?and@p1] from [users] where [path] = 'C:\' and [note] = 'keep ? and @p2' and [id] = 7 and [name] = 'O''Reilly?'`, escapedBracket.ToRawSql().Get())
	})
}
