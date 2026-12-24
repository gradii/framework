package db

import (
	"context"
	"testing"

	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	"github.com/gradii/framework/database/db"
	mocksdb "github.com/gradii/framework/mocks/database/db"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

type writesSubqueriesSQLResult struct {
	lastInsertID int64
	rowsAffected int64
}

func (r writesSubqueriesSQLResult) LastInsertId() (int64, error) { return r.lastInsertID, nil }
func (r writesSubqueriesSQLResult) RowsAffected() (int64, error) { return r.rowsAffected, nil }

func writesServerVersionOptions(version string) contractsdriver.GrammarOptions {
	return contractsdriver.GrammarOptions{
		ServerVersion: func() (string, error) {
			return version, nil
		},
	}
}

func TestDialectWritesSQL_InsertVariants(t *testing.T) {
	singleRow := map[string]any{"name": "Alice", "age": 30}
	batchRows := []map[string]any{
		{"name": "Alice", "age": 30},
		{"name": "O'Reilly", "age": 40},
	}

	cases := []struct {
		driver               string
		wantSingle           string
		rawSingle            string
		wantBatch            string
		rawBatch             string
		supportsInsertIgnore bool
		wantIgnore           string
		rawIgnore            string
		wantGetID            string
		rawGetID             string
		getIDUsesQuery       bool
		wantUsing            string
		rawUsing             string
		wantIgnoreUsing      string
		rawIgnoreUsing       string
	}{
		{
			driver:               "mysql",
			wantSingle:           "insert into `users` (`age`, `name`) values (?, ?)",
			rawSingle:            "insert into `users` (`age`, `name`) values (30, 'Alice')",
			wantBatch:            "insert into `users` (`age`, `name`) values (?, ?), (?, ?)",
			rawBatch:             "insert into `users` (`age`, `name`) values (30, 'Alice'), (40, 'O''Reilly')",
			supportsInsertIgnore: true,
			wantIgnore:           "insert ignore into `users` (`age`, `name`) values (?, ?), (?, ?)",
			rawIgnore:            "insert ignore into `users` (`age`, `name`) values (30, 'Alice'), (40, 'O''Reilly')",
			wantGetID:            "insert into `users` (`age`, `name`) values (?, ?)",
			rawGetID:             "insert into `users` (`age`, `name`) values (30, 'Alice')",
			getIDUsesQuery:       false,
			wantUsing:            "insert into `users` (`name`, `email`) select `name`, `email` from `archived_users` where `active` = ? and `id` > ?",
			rawUsing:             "insert into `users` (`name`, `email`) select `name`, `email` from `archived_users` where `active` = 1 and `id` > 10",
			wantIgnoreUsing:      "insert ignore into `users` (`name`, `email`) select `name`, `email` from `archived_users` where `active` = ? and `id` > ?",
			rawIgnoreUsing:       "insert ignore into `users` (`name`, `email`) select `name`, `email` from `archived_users` where `active` = 1 and `id` > 10",
		},
		{
			driver:               "postgres",
			wantSingle:           `insert into "users" ("age", "name") values ($1, $2)`,
			rawSingle:            `insert into "users" ("age", "name") values (30, 'Alice')`,
			wantBatch:            `insert into "users" ("age", "name") values ($1, $2), ($3, $4)`,
			rawBatch:             `insert into "users" ("age", "name") values (30, 'Alice'), (40, 'O''Reilly')`,
			supportsInsertIgnore: true,
			wantIgnore:           `insert into "users" ("age", "name") values ($1, $2), ($3, $4) on conflict do nothing`,
			rawIgnore:            `insert into "users" ("age", "name") values (30, 'Alice'), (40, 'O''Reilly') on conflict do nothing`,
			wantGetID:            `insert into "users" ("age", "name") values ($1, $2) returning "user_id"`,
			rawGetID:             `insert into "users" ("age", "name") values (30, 'Alice') returning "user_id"`,
			getIDUsesQuery:       true,
			wantUsing:            `insert into "users" ("name", "email") select "name", "email" from "archived_users" where "active" = $1 and "id" > $2`,
			rawUsing:             `insert into "users" ("name", "email") select "name", "email" from "archived_users" where "active" = 1 and "id" > 10`,
			wantIgnoreUsing:      `insert into "users" ("name", "email") select "name", "email" from "archived_users" where "active" = $1 and "id" > $2 on conflict do nothing`,
			rawIgnoreUsing:       `insert into "users" ("name", "email") select "name", "email" from "archived_users" where "active" = 1 and "id" > 10 on conflict do nothing`,
		},
		{
			driver:               "sqlite",
			wantSingle:           `insert into "users" ("age", "name") values (?, ?)`,
			rawSingle:            `insert into "users" ("age", "name") values (30, 'Alice')`,
			wantBatch:            `insert into "users" ("age", "name") values (?, ?), (?, ?)`,
			rawBatch:             `insert into "users" ("age", "name") values (30, 'Alice'), (40, 'O''Reilly')`,
			supportsInsertIgnore: true,
			wantIgnore:           `insert or ignore into "users" ("age", "name") values (?, ?), (?, ?)`,
			rawIgnore:            `insert or ignore into "users" ("age", "name") values (30, 'Alice'), (40, 'O''Reilly')`,
			wantGetID:            `insert into "users" ("age", "name") values (?, ?)`,
			rawGetID:             `insert into "users" ("age", "name") values (30, 'Alice')`,
			getIDUsesQuery:       false,
			wantUsing:            `insert into "users" ("name", "email") select "name", "email" from "archived_users" where "active" = ? and "id" > ?`,
			rawUsing:             `insert into "users" ("name", "email") select "name", "email" from "archived_users" where "active" = 1 and "id" > 10`,
			wantIgnoreUsing:      `insert or ignore into "users" ("name", "email") select "name", "email" from "archived_users" where "active" = ? and "id" > ?`,
			rawIgnoreUsing:       `insert or ignore into "users" ("name", "email") select "name", "email" from "archived_users" where "active" = 1 and "id" > 10`,
		},
		{
			driver:               "sqlserver",
			wantSingle:           `insert into [users] ([age], [name]) values (@p1, @p2)`,
			rawSingle:            `insert into [users] ([age], [name]) values (30, 'Alice')`,
			wantBatch:            `insert into [users] ([age], [name]) values (@p1, @p2), (@p3, @p4)`,
			rawBatch:             `insert into [users] ([age], [name]) values (30, 'Alice'), (40, 'O''Reilly')`,
			supportsInsertIgnore: false,
			wantGetID:            `insert into [users] ([age], [name]) output inserted.[user_id] values (@p1, @p2)`,
			rawGetID:             `insert into [users] ([age], [name]) output inserted.[user_id] values (30, 'Alice')`,
			getIDUsesQuery:       true,
			wantUsing:            `insert into [users] ([name], [email]) select [name], [email] from [archived_users] where [active] = @p1 and [id] > @p2`,
			rawUsing:             `insert into [users] ([name], [email]) select [name], [email] from [archived_users] where [active] = 1 and [id] > 10`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.driver, func(t *testing.T) {
			t.Run("SingleAndBatchInsert", func(t *testing.T) {
				assert.Equal(t, tc.wantSingle, dialectQuery(t, tc.driver, "users").ToSql().Insert(singleRow))
				assert.Equal(t, tc.rawSingle, dialectQuery(t, tc.driver, "users").ToRawSql().Insert(singleRow))
				assert.Equal(t, tc.wantBatch, dialectQuery(t, tc.driver, "users").ToSql().Insert(batchRows))
				assert.Equal(t, tc.rawBatch, dialectQuery(t, tc.driver, "users").ToRawSql().Insert(batchRows))

				write := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				write.EXPECT().ExecContext(mock.Anything, tc.wantBatch, 30, "Alice", 40, "O'Reilly").
					Return(writesSubqueriesSQLResult{rowsAffected: 2}, nil).Once()
				write.EXPECT().Explain(tc.wantBatch, 30, "Alice", 40, "O'Reilly").Return(tc.rawBatch).Once()

				res, err := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, nil, write, nil, logs).Insert(batchRows)
				require.NoError(t, err)
				assert.Equal(t, int64(2), res.RowsAffected)
			})

			t.Run("InsertOrIgnore", func(t *testing.T) {
				if !tc.supportsInsertIgnore {
					assert.Empty(t, dialectQuery(t, tc.driver, "users").ToSql().InsertOrIgnore(batchRows))
					write := mocksdb.NewBuilder(t)
					logs := &[]db.TxLog{}
					_, err := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, nil, write, nil, logs).InsertOrIgnore(batchRows)
					require.Error(t, err)
					return
				}

				assert.Equal(t, tc.wantIgnore, dialectQuery(t, tc.driver, "users").ToSql().InsertOrIgnore(batchRows))
				assert.Equal(t, tc.rawIgnore, dialectQuery(t, tc.driver, "users").ToRawSql().InsertOrIgnore(batchRows))

				write := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				write.EXPECT().ExecContext(mock.Anything, tc.wantIgnore, 30, "Alice", 40, "O'Reilly").
					Return(writesSubqueriesSQLResult{rowsAffected: 1}, nil).Once()
				write.EXPECT().Explain(tc.wantIgnore, 30, "Alice", 40, "O'Reilly").Return(tc.rawIgnore).Once()

				res, err := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, nil, write, nil, logs).InsertOrIgnore(batchRows)
				require.NoError(t, err)
				assert.Equal(t, int64(1), res.RowsAffected)
			})

			t.Run("InsertGetID", func(t *testing.T) {
				assert.Equal(t, tc.wantGetID, dialectQuery(t, tc.driver, "users").ToSql().InsertGetID(singleRow, "user_id"))
				assert.Equal(t, tc.rawGetID, dialectQuery(t, tc.driver, "users").ToRawSql().InsertGetID(singleRow, "user_id"))

				write := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				if tc.getIDUsesQuery {
					write.EXPECT().GetContext(mock.Anything, mock.Anything, tc.wantGetID, 30, "Alice").
						Run(func(_ context.Context, dest any, _ string, _ ...any) {
							*(dest.(*int64)) = 77
						}).Return(nil).Once()
				} else {
					write.EXPECT().ExecContext(mock.Anything, tc.wantGetID, 30, "Alice").
						Return(writesSubqueriesSQLResult{lastInsertID: 77, rowsAffected: 1}, nil).Once()
				}
				write.EXPECT().Explain(tc.wantGetID, 30, "Alice").Return(tc.rawGetID).Once()

				id, err := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, nil, write, nil, logs).InsertGetID(singleRow, "user_id")
				require.NoError(t, err)
				assert.Equal(t, int64(77), id)
			})

			t.Run("InsertUsing_SubqueryBindings", func(t *testing.T) {
				sub := func(q contractsdb.Query) {
					q.From("archived_users").Select("name", "email").Where("active", true).Where("id", ">", 10)
				}
				assert.Equal(t, tc.wantUsing, dialectQuery(t, tc.driver, "users").ToSql().InsertUsing([]string{"name", "email"}, sub))
				assert.Equal(t, tc.rawUsing, dialectQuery(t, tc.driver, "users").ToRawSql().InsertUsing([]string{"name", "email"}, sub))

				write := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				write.EXPECT().ExecContext(mock.Anything, tc.wantUsing, true, 10).
					Return(writesSubqueriesSQLResult{rowsAffected: 3}, nil).Once()
				write.EXPECT().Explain(tc.wantUsing, true, 10).Return(tc.rawUsing).Once()

				res, err := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, nil, write, nil, logs).
					InsertUsing([]string{"name", "email"}, sub)
				require.NoError(t, err)
				assert.Equal(t, int64(3), res.RowsAffected)

				if !tc.supportsInsertIgnore {
					assert.Empty(t, dialectQuery(t, tc.driver, "users").ToSql().InsertOrIgnoreUsing([]string{"name", "email"}, sub))
					return
				}
				assert.Equal(t, tc.wantIgnoreUsing, dialectQuery(t, tc.driver, "users").ToSql().InsertOrIgnoreUsing([]string{"name", "email"}, sub))
				assert.Equal(t, tc.rawIgnoreUsing, dialectQuery(t, tc.driver, "users").ToRawSql().InsertOrIgnoreUsing([]string{"name", "email"}, sub))
			})
		})
	}
}

func TestDialectWritesSQL_Upsert(t *testing.T) {
	rows := []map[string]any{
		{"email": "alice@example.com", "name": "Alice"},
		{"email": "bob@example.com", "name": "Bob"},
	}

	cases := []struct {
		driver       string
		wantColumns  string
		rawColumns   string
		wantBoundMap string
		rawBoundMap  string
	}{
		{
			driver:       "mysql",
			wantColumns:  "insert into `users` (`email`, `name`) values (?, ?), (?, ?) on duplicate key update `name` = values(`name`)",
			rawColumns:   "insert into `users` (`email`, `name`) values ('alice@example.com', 'Alice'), ('bob@example.com', 'Bob') on duplicate key update `name` = values(`name`)",
			wantBoundMap: "insert into `users` (`email`, `name`) values (?, ?), (?, ?) on duplicate key update `name` = ?",
			rawBoundMap:  "insert into `users` (`email`, `name`) values ('alice@example.com', 'Alice'), ('bob@example.com', 'Bob') on duplicate key update `name` = 'Merged'",
		},
		{
			driver:       "postgres",
			wantColumns:  `insert into "users" ("email", "name") values ($1, $2), ($3, $4) on conflict ("email") do update set "name" = "excluded"."name"`,
			rawColumns:   `insert into "users" ("email", "name") values ('alice@example.com', 'Alice'), ('bob@example.com', 'Bob') on conflict ("email") do update set "name" = "excluded"."name"`,
			wantBoundMap: `insert into "users" ("email", "name") values ($1, $2), ($3, $4) on conflict ("email") do update set "name" = $5`,
			rawBoundMap:  `insert into "users" ("email", "name") values ('alice@example.com', 'Alice'), ('bob@example.com', 'Bob') on conflict ("email") do update set "name" = 'Merged'`,
		},
		{
			driver:       "sqlite",
			wantColumns:  `insert into "users" ("email", "name") values (?, ?), (?, ?) on conflict ("email") do update set "name" = "excluded"."name"`,
			rawColumns:   `insert into "users" ("email", "name") values ('alice@example.com', 'Alice'), ('bob@example.com', 'Bob') on conflict ("email") do update set "name" = "excluded"."name"`,
			wantBoundMap: `insert into "users" ("email", "name") values (?, ?), (?, ?) on conflict ("email") do update set "name" = ?`,
			rawBoundMap:  `insert into "users" ("email", "name") values ('alice@example.com', 'Alice'), ('bob@example.com', 'Bob') on conflict ("email") do update set "name" = 'Merged'`,
		},
		{
			driver:       "sqlserver",
			wantColumns:  `merge [users] using (values (@p1, @p2), (@p3, @p4)) [laravel_source] ([email], [name]) on [laravel_source].[email] = [users].[email] when matched then update set [name] = [laravel_source].[name] when not matched then insert ([email], [name]) values ([email], [name]);`,
			rawColumns:   `merge [users] using (values ('alice@example.com', 'Alice'), ('bob@example.com', 'Bob')) [laravel_source] ([email], [name]) on [laravel_source].[email] = [users].[email] when matched then update set [name] = [laravel_source].[name] when not matched then insert ([email], [name]) values ([email], [name]);`,
			wantBoundMap: `merge [users] using (values (@p1, @p2), (@p3, @p4)) [laravel_source] ([email], [name]) on [laravel_source].[email] = [users].[email] when matched then update set [name] = @p5 when not matched then insert ([email], [name]) values ([email], [name]);`,
			rawBoundMap:  `merge [users] using (values ('alice@example.com', 'Alice'), ('bob@example.com', 'Bob')) [laravel_source] ([email], [name]) on [laravel_source].[email] = [users].[email] when matched then update set [name] = 'Merged' when not matched then insert ([email], [name]) values ([email], [name]);`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.driver, func(t *testing.T) {
			assert.Equal(t, tc.wantColumns, dialectQuery(t, tc.driver, "users").ToSql().Upsert(rows, []string{"email"}, []string{"name"}))
			assert.Equal(t, tc.rawColumns, dialectQuery(t, tc.driver, "users").ToRawSql().Upsert(rows, []string{"email"}, []string{"name"}))

			assert.Equal(t, tc.wantBoundMap, dialectQuery(t, tc.driver, "users").ToSql().Upsert(rows, []string{"email"}, map[string]any{"name": "Merged"}))
			assert.Equal(t, tc.rawBoundMap, dialectQuery(t, tc.driver, "users").ToRawSql().Upsert(rows, []string{"email"}, map[string]any{"name": "Merged"}))

			write := mocksdb.NewBuilder(t)
			logs := &[]db.TxLog{}
			write.EXPECT().ExecContext(mock.Anything, tc.wantBoundMap, "alice@example.com", "Alice", "bob@example.com", "Bob", "Merged").
				Return(writesSubqueriesSQLResult{rowsAffected: 2}, nil).Once()
			write.EXPECT().Explain(tc.wantBoundMap, "alice@example.com", "Alice", "bob@example.com", "Bob", "Merged").
				Return(tc.rawBoundMap).Once()

			res, err := dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, nil, write, nil, logs).
				Upsert(rows, []string{"email"}, map[string]any{"name": "Merged"})
			require.NoError(t, err)
			assert.Equal(t, int64(2), res.RowsAffected)
		})
	}
}

func TestDialectWritesSQL_UpdateJSONPaths(t *testing.T) {
	simplePayload := map[string]any{"data->name": "Alice", "active": true}
	nestedPayload := map[string]any{
		"data->name":    "Alice",
		"data->tags[0]": "go",
		"data->meta":    map[string]any{"tier": "pro"},
		"active":        true,
	}

	cases := []struct {
		name       string
		driver     string
		options    contractsdriver.GrammarOptions
		wantSimple string
		rawSimple  string
		simpleArgs []any
		wantNested string
		nestedArgs []any
	}{
		{
			name:       "mysql",
			driver:     "mysql",
			wantSimple: "update `users` set `active` = ?, `data` = json_set(`data`, '$.\"name\"', ?) where `id` = ?",
			rawSimple:  "update `users` set `active` = 1, `data` = json_set(`data`, '$.\"name\"', 'Alice') where `id` = 7",
			simpleArgs: []any{true, "Alice", 7},
			wantNested: "update `users` set `active` = ?, `data` = json_set(`data`, '$.\"meta\"', cast(? as json)), `data` = json_set(`data`, '$.\"name\"', ?), `data` = json_set(`data`, '$.\"tags\"[0]', ?) where `id` = ?",
			nestedArgs: []any{true, `{"tier":"pro"}`, "Alice", "go", 7},
		},
		{
			name:       "mariadb",
			driver:     "mysql",
			options:    writesServerVersionOptions("10.11.8-MariaDB"),
			wantSimple: "update `users` set `active` = ?, `data` = json_set(`data`, '$.\"name\"', ?) where `id` = ?",
			rawSimple:  "update `users` set `active` = 1, `data` = json_set(`data`, '$.\"name\"', 'Alice') where `id` = 7",
			simpleArgs: []any{true, "Alice", 7},
			wantNested: "update `users` set `active` = ?, `data` = json_set(`data`, '$.\"meta\"', json_query(?, '$')), `data` = json_set(`data`, '$.\"name\"', ?), `data` = json_set(`data`, '$.\"tags\"[0]', ?) where `id` = ?",
			nestedArgs: []any{true, `{"tier":"pro"}`, "Alice", "go", 7},
		},
		{
			name:       "postgres",
			driver:     "postgres",
			wantSimple: `update "users" set "active" = $1, "data" = jsonb_set("data"::jsonb, '{"name"}', $2) where "id" = $3`,
			rawSimple:  `update "users" set "active" = 1, "data" = jsonb_set("data"::jsonb, '{"name"}', '"Alice"') where "id" = 7`,
			simpleArgs: []any{true, `"Alice"`, 7},
			wantNested: `update "users" set "active" = $1, "data" = jsonb_set(jsonb_set(jsonb_set("data"::jsonb, '{"meta"}', $2), '{"name"}', $3), '{"tags",0}', $4) where "id" = $5`,
			nestedArgs: []any{true, `{"tier":"pro"}`, `"Alice"`, `"go"`, 7},
		},
		{
			name:       "sqlite",
			driver:     "sqlite",
			wantSimple: `update "users" set "active" = ?, "data" = json_patch(ifnull("data", json('{}')), json(?)) where "id" = ?`,
			rawSimple:  `update "users" set "active" = 1, "data" = json_patch(ifnull("data", json('{}')), json('{"name":"Alice"}')) where "id" = 7`,
			simpleArgs: []any{true, `{"name":"Alice"}`, 7},
			wantNested: `update "users" set "active" = ?, "data" = json_set(json_set(json_set(ifnull("data", json('{}')), '$."meta"', json(?)), '$."name"', json(?)), '$."tags"[0]', json(?)) where "id" = ?`,
			nestedArgs: []any{true, `{"tier":"pro"}`, `"Alice"`, `"go"`, 7},
		},
		{
			name:       "sqlserver",
			driver:     "sqlserver",
			wantSimple: `update [users] set [active] = @p1, [data] = json_modify([data], '$."name"', @p2) where [id] = @p3`,
			rawSimple:  `update [users] set [active] = 1, [data] = json_modify([data], '$."name"', 'Alice') where [id] = 7`,
			simpleArgs: []any{true, "Alice", 7},
			wantNested: `update [users] set [active] = @p1, [data] = json_modify(json_modify(json_modify([data], '$."meta"', json_query(@p2)), '$."name"', @p3), '$."tags"[0]', @p4) where [id] = @p5`,
			nestedArgs: []any{true, `{"tier":"pro"}`, "Alice", "go", 7},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Run("SimpleJSONPathAndBooleanColumn", func(t *testing.T) {
				preview := dialectQueryWith(t, tc.driver, "users", tc.options, nil, nil, nil, nil).Where("id", 7)
				assert.Equal(t, tc.wantSimple, preview.ToSql().Update(simplePayload))
				assert.Equal(t, tc.rawSimple, preview.ToRawSql().Update(simplePayload))

				write := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				write.EXPECT().ExecContext(mock.Anything, tc.wantSimple, tc.simpleArgs...).
					Return(writesSubqueriesSQLResult{rowsAffected: 1}, nil).Once()
				write.EXPECT().Explain(tc.wantSimple, tc.simpleArgs...).Return(tc.rawSimple).Once()

				res, err := dialectQueryWith(t, tc.driver, "users", tc.options, nil, write, nil, logs).
					Where("id", 7).
					Update(simplePayload)
				require.NoError(t, err)
				assert.Equal(t, int64(1), res.RowsAffected)
			})

			t.Run("NestedObjectAndArrayIndexJSONPaths", func(t *testing.T) {
				preview := dialectQueryWith(t, tc.driver, "users", tc.options, nil, nil, nil, nil).Where("id", 7)
				assert.Equal(t, tc.wantNested, preview.ToSql().Update(nestedPayload))

				write := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				write.EXPECT().ExecContext(mock.Anything, tc.wantNested, tc.nestedArgs...).
					Return(writesSubqueriesSQLResult{rowsAffected: 1}, nil).Once()
				write.EXPECT().Explain(tc.wantNested, tc.nestedArgs...).Return(tc.wantNested).Once()

				res, err := dialectQueryWith(t, tc.driver, "users", tc.options, nil, write, nil, logs).
					Where("id", 7).
					Update(nestedPayload)
				require.NoError(t, err)
				assert.Equal(t, int64(1), res.RowsAffected)
			})
		})
	}
}

func TestDialectWritesSQL_UpdateAndDeleteWithJoinsOrderLimit(t *testing.T) {
	cases := []struct {
		driver          string
		wantUpdateJoin  string
		updateJoinArgs  []any
		wantUpdateLimit string
		updateLimitArgs []any
		wantDeleteJoin  string
		deleteJoinArgs  []any
		wantDeleteLimit string
		deleteLimitArgs []any
	}{
		{
			driver:          "mysql",
			wantUpdateJoin:  "update `users` inner join `orders` on `users`.`id` = `orders`.`user_id` and `orders`.`state` = ? set `tier` = ? where `users`.`active` = ?",
			updateJoinArgs:  []any{"paid", "gold", false},
			wantUpdateLimit: "update `users` set `archived` = ? where `active` = ? order by `created_at` asc limit 5",
			updateLimitArgs: []any{true, false},
			wantDeleteJoin:  "delete `users` from `users` inner join `orders` on `users`.`id` = `orders`.`user_id` and `orders`.`state` = ? where `users`.`active` = ?",
			deleteJoinArgs:  []any{"cancelled", false},
			wantDeleteLimit: "delete from `users` where `active` = ? order by `id` asc limit 10",
			deleteLimitArgs: []any{false},
		},
		{
			driver:          "postgres",
			wantUpdateJoin:  `update "users" set "tier" = $1 where "ctid" in (select "users"."ctid" from "users" inner join "orders" on "users"."id" = "orders"."user_id" and "orders"."state" = $2 where "users"."active" = $3)`,
			updateJoinArgs:  []any{"gold", "paid", false},
			wantUpdateLimit: `update "users" set "archived" = $1 where "ctid" in (select "users"."ctid" from "users" where "active" = $2 order by "created_at" asc limit 5)`,
			updateLimitArgs: []any{true, false},
			wantDeleteJoin:  `delete from "users" where "ctid" in (select "users"."ctid" from "users" inner join "orders" on "users"."id" = "orders"."user_id" and "orders"."state" = $1 where "users"."active" = $2)`,
			deleteJoinArgs:  []any{"cancelled", false},
			wantDeleteLimit: `delete from "users" where "ctid" in (select "users"."ctid" from "users" where "active" = $1 order by "id" asc limit 10)`,
			deleteLimitArgs: []any{false},
		},
		{
			driver:          "sqlite",
			wantUpdateJoin:  `update "users" set "tier" = ? where "rowid" in (select "users"."rowid" from "users" inner join "orders" on "users"."id" = "orders"."user_id" and "orders"."state" = ? where "users"."active" = ?)`,
			updateJoinArgs:  []any{"gold", "paid", false},
			wantUpdateLimit: `update "users" set "archived" = ? where "rowid" in (select "users"."rowid" from "users" where "active" = ? order by "created_at" asc limit 5)`,
			updateLimitArgs: []any{true, false},
			wantDeleteJoin:  `delete from "users" where "rowid" in (select "users"."rowid" from "users" inner join "orders" on "users"."id" = "orders"."user_id" and "orders"."state" = ? where "users"."active" = ?)`,
			deleteJoinArgs:  []any{"cancelled", false},
			wantDeleteLimit: `delete from "users" where "rowid" in (select "users"."rowid" from "users" where "active" = ? order by "id" asc limit 10)`,
			deleteLimitArgs: []any{false},
		},
		{
			driver:          "sqlserver",
			wantUpdateJoin:  `update [users] set [tier] = @p1 from [users] inner join [orders] on [users].[id] = [orders].[user_id] and [orders].[state] = @p2 where [users].[active] = @p3`,
			updateJoinArgs:  []any{"gold", "paid", false},
			wantUpdateLimit: `update [users] set [archived] = @p1 where [active] = @p2`,
			updateLimitArgs: []any{true, false},
			wantDeleteJoin:  `delete [users] from [users] inner join [orders] on [users].[id] = [orders].[user_id] and [orders].[state] = @p1 where [users].[active] = @p2`,
			deleteJoinArgs:  []any{"cancelled", false},
			wantDeleteLimit: `delete top (10) from [users] where [active] = @p1`,
			deleteLimitArgs: []any{false},
		},
	}

	for _, tc := range cases {
		t.Run(tc.driver, func(t *testing.T) {
			t.Run("UpdateWithJoin", func(t *testing.T) {
				buildJoin := func(q contractsdb.Query) contractsdb.Query {
					return q.Join("orders", func(j contractsdb.JoinClause) contractsdb.JoinClause {
						return j.On("users.id", "=", "orders.user_id").Where("orders.state", "paid")
					}).Where("users.active", false)
				}

				assert.Equal(t, tc.wantUpdateJoin, buildJoin(dialectQuery(t, tc.driver, "users")).ToSql().Update(map[string]any{"tier": "gold"}))

				write := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				write.EXPECT().ExecContext(mock.Anything, tc.wantUpdateJoin, tc.updateJoinArgs...).
					Return(writesSubqueriesSQLResult{rowsAffected: 2}, nil).Once()
				write.EXPECT().Explain(tc.wantUpdateJoin, tc.updateJoinArgs...).Return(tc.wantUpdateJoin).Once()

				res, err := buildJoin(dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, nil, write, nil, logs)).
					Update(map[string]any{"tier": "gold"})
				require.NoError(t, err)
				assert.Equal(t, int64(2), res.RowsAffected)
			})

			t.Run("UpdateWithOrderByAndLimit", func(t *testing.T) {
				buildLimit := func(q contractsdb.Query) contractsdb.Query {
					return q.Where("active", false).OrderBy("created_at", "asc").Limit(5)
				}

				assert.Equal(t, tc.wantUpdateLimit, buildLimit(dialectQuery(t, tc.driver, "users")).ToSql().Update(map[string]any{"archived": true}))

				write := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				write.EXPECT().ExecContext(mock.Anything, tc.wantUpdateLimit, tc.updateLimitArgs...).
					Return(writesSubqueriesSQLResult{rowsAffected: 5}, nil).Once()
				write.EXPECT().Explain(tc.wantUpdateLimit, tc.updateLimitArgs...).Return(tc.wantUpdateLimit).Once()

				res, err := buildLimit(dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, nil, write, nil, logs)).
					Update(map[string]any{"archived": true})
				require.NoError(t, err)
				assert.Equal(t, int64(5), res.RowsAffected)
			})

			t.Run("DeleteWithJoin", func(t *testing.T) {
				buildDeleteJoin := func(q contractsdb.Query) contractsdb.Query {
					return q.Join("orders", func(j contractsdb.JoinClause) contractsdb.JoinClause {
						return j.On("users.id", "=", "orders.user_id").Where("orders.state", "cancelled")
					}).Where("users.active", false)
				}

				assert.Equal(t, tc.wantDeleteJoin, buildDeleteJoin(dialectQuery(t, tc.driver, "users")).ToSql().Delete())

				write := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				write.EXPECT().ExecContext(mock.Anything, tc.wantDeleteJoin, tc.deleteJoinArgs...).
					Return(writesSubqueriesSQLResult{rowsAffected: 3}, nil).Once()
				write.EXPECT().Explain(tc.wantDeleteJoin, tc.deleteJoinArgs...).Return(tc.wantDeleteJoin).Once()

				res, err := buildDeleteJoin(dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, nil, write, nil, logs)).
					Delete()
				require.NoError(t, err)
				assert.Equal(t, int64(3), res.RowsAffected)
			})

			t.Run("DeleteWithOrderByAndLimit", func(t *testing.T) {
				buildDeleteLimit := func(q contractsdb.Query) contractsdb.Query {
					return q.Where("active", false).OrderBy("id", "asc").Limit(10)
				}

				assert.Equal(t, tc.wantDeleteLimit, buildDeleteLimit(dialectQuery(t, tc.driver, "users")).ToSql().Delete())

				write := mocksdb.NewBuilder(t)
				logs := &[]db.TxLog{}
				write.EXPECT().ExecContext(mock.Anything, tc.wantDeleteLimit, tc.deleteLimitArgs...).
					Return(writesSubqueriesSQLResult{rowsAffected: 4}, nil).Once()
				write.EXPECT().Explain(tc.wantDeleteLimit, tc.deleteLimitArgs...).Return(tc.wantDeleteLimit).Once()

				res, err := buildDeleteLimit(dialectQueryWith(t, tc.driver, "users", contractsdriver.GrammarOptions{}, nil, write, nil, logs)).
					Delete()
				require.NoError(t, err)
				assert.Equal(t, int64(4), res.RowsAffected)
			})
		})
	}

	t.Run("Postgres_UpdateFromWithJoinAndWhereReordersBindings", func(t *testing.T) {
		build := func(q contractsdb.Query) contractsdb.Query {
			return q.Join("orders", func(j contractsdb.JoinClause) contractsdb.JoinClause {
				return j.On("users.id", "=", "orders.user_id").Where("orders.state", "paid")
			}).Where("users.active", false)
		}
		const wantSQL = `update "users" set "tier" = $1 from "orders" where "users"."active" = $2 and "users"."id" = "orders"."user_id" and "orders"."state" = $3`
		const wantRaw = `update "users" set "tier" = 'gold' from "orders" where "users"."active" = 0 and "users"."id" = "orders"."user_id" and "orders"."state" = 'paid'`

		assert.Equal(t, wantSQL, build(dialectQuery(t, "postgres", "users")).ToSql().UpdateFrom(map[string]any{"tier": "gold"}))
		assert.Equal(t, wantRaw, build(dialectQuery(t, "postgres", "users")).ToRawSql().UpdateFrom(map[string]any{"tier": "gold"}))

		write := mocksdb.NewBuilder(t)
		logs := &[]db.TxLog{}
		write.EXPECT().ExecContext(mock.Anything, wantSQL, "gold", false, "paid").
			Return(writesSubqueriesSQLResult{rowsAffected: 2}, nil).Once()
		write.EXPECT().Explain(wantSQL, "gold", false, "paid").Return(wantRaw).Once()

		res, err := build(dialectQueryWith(t, "postgres", "users", contractsdriver.GrammarOptions{}, nil, write, nil, logs)).
			UpdateFrom(map[string]any{"tier": "gold"})
		require.NoError(t, err)
		assert.Equal(t, int64(2), res.RowsAffected)
	})
}

func TestDialectSubqueriesSQL_MultiClauseBindingReordering(t *testing.T) {
	// Clauses are intentionally attached out of SQL component order (Where -> GroupBy/Having ->
	// FromSub -> JoinSub -> AddSelect/SelectSub -> WhereIn -> WhereExists) to prove GetBindings(),
	// ToSql().Get() ($1..$7 / @p1..@p7), ToRawSql().Get(), and SelectContext align every parameter
	// strictly in final SQL positional order.
	attachAllSevenClauses := func(q contractsdb.Query) contractsdb.Query {
		return q.
			Where("u.score", ">", func(sub contractsdb.Query) {
				sub.From("benchmarks").SelectRaw("avg(score)").Where("region", "b4_where_sub")
			}).
			GroupBy("u.id").
			Having("u.id", ">", "b7_having").
			FromSub(func(sub contractsdb.Query) {
				sub.From("users").Where("tenant", "b2_from_sub")
			}, "u").
			JoinSub(func(sub contractsdb.Query) {
				sub.From("orders").Select("user_id").Where("status", "b3_join_sub")
			}, "o", "u.id", "=", "o.user_id").
			AddSelect("u.id").
			SelectSub(func(sub contractsdb.Query) {
				sub.From("badges").SelectRaw("count(*)").Where("kind", "b1_select_sub")
			}, "badge_count").
			WhereIn("u.id", func(sub contractsdb.Query) {
				sub.From("memberships").Select("user_id").Where("plan", "b5_wherein_sub")
			}).
			WhereExists(func(sub contractsdb.Query) {
				sub.From("sessions").WhereColumn("sessions.user_id", "u.id").Where("ip", "b6_exists_sub")
			})
	}

	wantBindings := []any{
		"b1_select_sub",
		"b2_from_sub",
		"b3_join_sub",
		"b4_where_sub",
		"b5_wherein_sub",
		"b6_exists_sub",
		"b7_having",
	}

	cases := []struct {
		driver  string
		wantSQL string
		wantRaw string
	}{
		{
			driver:  "mysql",
			wantSQL: "select `u`.`id`, (select count(*) from `badges` where `kind` = ?) as `badge_count` from (select * from `users` where `tenant` = ?) as `u` inner join (select `user_id` from `orders` where `status` = ?) as `o` on `u`.`id` = `o`.`user_id` where `u`.`score` > (select avg(score) from `benchmarks` where `region` = ?) and `u`.`id` in (select `user_id` from `memberships` where `plan` = ?) and exists (select * from `sessions` where `sessions`.`user_id` = `u`.`id` and `ip` = ?) group by `u`.`id` having `u`.`id` > ?",
			wantRaw: "select `u`.`id`, (select count(*) from `badges` where `kind` = 'b1_select_sub') as `badge_count` from (select * from `users` where `tenant` = 'b2_from_sub') as `u` inner join (select `user_id` from `orders` where `status` = 'b3_join_sub') as `o` on `u`.`id` = `o`.`user_id` where `u`.`score` > (select avg(score) from `benchmarks` where `region` = 'b4_where_sub') and `u`.`id` in (select `user_id` from `memberships` where `plan` = 'b5_wherein_sub') and exists (select * from `sessions` where `sessions`.`user_id` = `u`.`id` and `ip` = 'b6_exists_sub') group by `u`.`id` having `u`.`id` > 'b7_having'",
		},
		{
			driver:  "postgres",
			wantSQL: `select "u"."id", (select count(*) from "badges" where "kind" = $1) as "badge_count" from (select * from "users" where "tenant" = $2) as "u" inner join (select "user_id" from "orders" where "status" = $3) as "o" on "u"."id" = "o"."user_id" where "u"."score" > (select avg(score) from "benchmarks" where "region" = $4) and "u"."id" in (select "user_id" from "memberships" where "plan" = $5) and exists (select * from "sessions" where "sessions"."user_id" = "u"."id" and "ip" = $6) group by "u"."id" having "u"."id" > $7`,
			wantRaw: `select "u"."id", (select count(*) from "badges" where "kind" = 'b1_select_sub') as "badge_count" from (select * from "users" where "tenant" = 'b2_from_sub') as "u" inner join (select "user_id" from "orders" where "status" = 'b3_join_sub') as "o" on "u"."id" = "o"."user_id" where "u"."score" > (select avg(score) from "benchmarks" where "region" = 'b4_where_sub') and "u"."id" in (select "user_id" from "memberships" where "plan" = 'b5_wherein_sub') and exists (select * from "sessions" where "sessions"."user_id" = "u"."id" and "ip" = 'b6_exists_sub') group by "u"."id" having "u"."id" > 'b7_having'`,
		},
		{
			driver:  "sqlite",
			wantSQL: `select "u"."id", (select count(*) from "badges" where "kind" = ?) as "badge_count" from (select * from "users" where "tenant" = ?) as "u" inner join (select "user_id" from "orders" where "status" = ?) as "o" on "u"."id" = "o"."user_id" where "u"."score" > (select avg(score) from "benchmarks" where "region" = ?) and "u"."id" in (select "user_id" from "memberships" where "plan" = ?) and exists (select * from "sessions" where "sessions"."user_id" = "u"."id" and "ip" = ?) group by "u"."id" having "u"."id" > ?`,
			wantRaw: `select "u"."id", (select count(*) from "badges" where "kind" = 'b1_select_sub') as "badge_count" from (select * from "users" where "tenant" = 'b2_from_sub') as "u" inner join (select "user_id" from "orders" where "status" = 'b3_join_sub') as "o" on "u"."id" = "o"."user_id" where "u"."score" > (select avg(score) from "benchmarks" where "region" = 'b4_where_sub') and "u"."id" in (select "user_id" from "memberships" where "plan" = 'b5_wherein_sub') and exists (select * from "sessions" where "sessions"."user_id" = "u"."id" and "ip" = 'b6_exists_sub') group by "u"."id" having "u"."id" > 'b7_having'`,
		},
		{
			driver:  "sqlserver",
			wantSQL: `select [u].[id], (select count(*) from [badges] where [kind] = @p1) as [badge_count] from (select * from [users] where [tenant] = @p2) as [u] inner join (select [user_id] from [orders] where [status] = @p3) as [o] on [u].[id] = [o].[user_id] where [u].[score] > (select avg(score) from [benchmarks] where [region] = @p4) and [u].[id] in (select [user_id] from [memberships] where [plan] = @p5) and exists (select * from [sessions] where [sessions].[user_id] = [u].[id] and [ip] = @p6) group by [u].[id] having [u].[id] > @p7`,
			wantRaw: `select [u].[id], (select count(*) from [badges] where [kind] = 'b1_select_sub') as [badge_count] from (select * from [users] where [tenant] = 'b2_from_sub') as [u] inner join (select [user_id] from [orders] where [status] = 'b3_join_sub') as [o] on [u].[id] = [o].[user_id] where [u].[score] > (select avg(score) from [benchmarks] where [region] = 'b4_where_sub') and [u].[id] in (select [user_id] from [memberships] where [plan] = 'b5_wherein_sub') and exists (select * from [sessions] where [sessions].[user_id] = [u].[id] and [ip] = 'b6_exists_sub') group by [u].[id] having [u].[id] > 'b7_having'`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.driver, func(t *testing.T) {
			q := attachAllSevenClauses(dialectQuery(t, tc.driver, "ignored"))
			assert.Equal(t, wantBindings, q.GetBindings())
			assert.Equal(t, tc.wantSQL, q.ToSql().Get())
			assert.Equal(t, tc.wantRaw, q.ToRawSql().Get())

			read := mocksdb.NewBuilder(t)
			logs := &[]db.TxLog{}
			read.EXPECT().SelectContext(mock.Anything, mock.Anything, tc.wantSQL, wantBindings...).
				Run(func(_ context.Context, dest any, _ string, _ ...any) {
					*(dest.(*[]map[string]any)) = []map[string]any{{"id": int64(1), "badge_count": int64(4)}}
				}).Return(nil).Once()
			read.EXPECT().Explain(tc.wantSQL, wantBindings...).Return(tc.wantRaw).Once()

			execQ := attachAllSevenClauses(dialectQueryWith(t, tc.driver, "ignored", contractsdriver.GrammarOptions{}, read, nil, nil, logs))
			var rows []map[string]any
			require.NoError(t, execQ.Get(&rows))
			require.Len(t, rows, 1)
		})
	}
}

func TestDialectSubqueriesSQL_JoinLateralAndLeftJoinLateral(t *testing.T) {
	attachLateral := func(q contractsdb.Query) contractsdb.Query {
		return q.
			Select("users.id", "latest_orders.total", "latest_notes.body").
			Where("users.active", true).
			JoinLateral(func(sub contractsdb.Query) {
				sub.From("orders").
					Select("total").
					WhereColumn("orders.user_id", "users.id").
					Where("orders.state", "paid").
					OrderByDesc("orders.id").
					Limit(1)
			}, "latest_orders").
			LeftJoinLateral(func(sub contractsdb.Query) {
				sub.From("notes").
					Select("body").
					WhereColumn("notes.user_id", "users.id").
					Where("notes.visibility", "public").
					OrderByDesc("notes.id").
					Limit(1)
			}, "latest_notes")
	}

	// Join bindings come before outer Where bindings in SQL component order ("join" -> "where").
	wantBindings := []any{"paid", "public", true}

	t.Run("postgres", func(t *testing.T) {
		q := attachLateral(dialectQuery(t, "postgres", "users"))
		const wantSQL = `select "users"."id", "latest_orders"."total", "latest_notes"."body" from "users" inner join lateral (select "total" from "orders" where "orders"."user_id" = "users"."id" and "orders"."state" = $1 order by "orders"."id" desc limit 1) as "latest_orders" on true left join lateral (select "body" from "notes" where "notes"."user_id" = "users"."id" and "notes"."visibility" = $2 order by "notes"."id" desc limit 1) as "latest_notes" on true where "users"."active" = $3`
		const wantRaw = `select "users"."id", "latest_orders"."total", "latest_notes"."body" from "users" inner join lateral (select "total" from "orders" where "orders"."user_id" = "users"."id" and "orders"."state" = 'paid' order by "orders"."id" desc limit 1) as "latest_orders" on true left join lateral (select "body" from "notes" where "notes"."user_id" = "users"."id" and "notes"."visibility" = 'public' order by "notes"."id" desc limit 1) as "latest_notes" on true where "users"."active" = 1`
		assert.Equal(t, wantBindings, q.GetBindings())
		assert.Equal(t, wantSQL, q.ToSql().Get())
		assert.Equal(t, wantRaw, q.ToRawSql().Get())
	})

	t.Run("mysql_8_0_14_plus", func(t *testing.T) {
		q := attachLateral(dialectQueryWith(t, "mysql", "users", writesServerVersionOptions("8.0.14"), nil, nil, nil, nil))
		const wantSQL = "select `users`.`id`, `latest_orders`.`total`, `latest_notes`.`body` from `users` inner join lateral (select `total` from `orders` where `orders`.`user_id` = `users`.`id` and `orders`.`state` = ? order by `orders`.`id` desc limit 1) as `latest_orders` on true left join lateral (select `body` from `notes` where `notes`.`user_id` = `users`.`id` and `notes`.`visibility` = ? order by `notes`.`id` desc limit 1) as `latest_notes` on true where `users`.`active` = ?"
		const wantRaw = "select `users`.`id`, `latest_orders`.`total`, `latest_notes`.`body` from `users` inner join lateral (select `total` from `orders` where `orders`.`user_id` = `users`.`id` and `orders`.`state` = 'paid' order by `orders`.`id` desc limit 1) as `latest_orders` on true left join lateral (select `body` from `notes` where `notes`.`user_id` = `users`.`id` and `notes`.`visibility` = 'public' order by `notes`.`id` desc limit 1) as `latest_notes` on true where `users`.`active` = 1"
		assert.Equal(t, wantBindings, q.GetBindings())
		assert.Equal(t, wantSQL, q.ToSql().Get())
		assert.Equal(t, wantRaw, q.ToRawSql().Get())
	})

	t.Run("sqlserver_cross_and_outer_apply", func(t *testing.T) {
		q := attachLateral(dialectQuery(t, "sqlserver", "users"))
		const wantSQL = `select [users].[id], [latest_orders].[total], [latest_notes].[body] from [users] cross apply (select top 1 [total] from [orders] where [orders].[user_id] = [users].[id] and [orders].[state] = @p1 order by [orders].[id] desc) as [latest_orders] outer apply (select top 1 [body] from [notes] where [notes].[user_id] = [users].[id] and [notes].[visibility] = @p2 order by [notes].[id] desc) as [latest_notes] where [users].[active] = @p3`
		const wantRaw = `select [users].[id], [latest_orders].[total], [latest_notes].[body] from [users] cross apply (select top 1 [total] from [orders] where [orders].[user_id] = [users].[id] and [orders].[state] = 'paid' order by [orders].[id] desc) as [latest_orders] outer apply (select top 1 [body] from [notes] where [notes].[user_id] = [users].[id] and [notes].[visibility] = 'public' order by [notes].[id] desc) as [latest_notes] where [users].[active] = 1`
		assert.Equal(t, wantBindings, q.GetBindings())
		assert.Equal(t, wantSQL, q.ToSql().Get())
		assert.Equal(t, wantRaw, q.ToRawSql().Get())
	})

	t.Run("mariadb_and_sqlite_reject_lateral", func(t *testing.T) {
		mariadbQ := attachLateral(dialectQueryWith(t, "mysql", "users", writesServerVersionOptions("10.11.8-MariaDB"), nil, nil, nil, nil))
		assert.Empty(t, mariadbQ.ToSql().Get())

		sqliteQ := attachLateral(dialectQuery(t, "sqlite", "users"))
		assert.Empty(t, sqliteQ.ToSql().Get())
	})
}
