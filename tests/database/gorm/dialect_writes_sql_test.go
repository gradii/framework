package gorm

import (
	"database/sql/driver"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasegorm "github.com/gradii/framework/database/gorm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/support/carbon"
	"github.com/gradii/framework/support/str"
	"github.com/gradii/mysql"
	"github.com/gradii/postgres"
	"github.com/gradii/sqlite"
	"github.com/gradii/sqlserver"
)

type dwDialectSpec struct {
	key     string
	driver  string
	dialect func() contractsdriver.Dialect
}

func dwAllDialects() []dwDialectSpec {
	return []dwDialectSpec{
		{key: "mysql", driver: mysql.Name, dialect: func() contractsdriver.Dialect { return mysql.NewDialect() }},
		{key: "postgres", driver: postgres.Name, dialect: func() contractsdriver.Dialect { return postgres.NewDialect() }},
		{key: "sqlite", driver: sqlite.Name, dialect: func() contractsdriver.Dialect { return sqlite.NewDialect() }},
		{key: "sqlserver", driver: sqlserver.Name, dialect: func() contractsdriver.Dialect { return sqlserver.NewDialect() }},
	}
}

func dwStatements(rec *dialectRecorder) []recordedStatement {
	rec.mu.Lock()
	defer rec.mu.Unlock()

	out := make([]recordedStatement, len(rec.stmts))
	copy(out, rec.stmts)
	return out
}

func dwLastStatement(t *testing.T, rec *dialectRecorder) recordedStatement {
	t.Helper()

	stmts := dwStatements(rec)
	require.NotEmpty(t, stmts, "expected at least one recorded SQL statement")
	return stmts[len(stmts)-1]
}

func dwFreezeTime(t *testing.T) time.Time {
	t.Helper()

	frozen := carbon.Parse("2026-04-01 10:20:30")
	carbon.SetTestNow(frozen)
	t.Cleanup(carbon.ClearTestNow)
	return frozen.StdTime()
}

// --- distinct dw* test models (isolated from sibling test files in package gorm) ---

type dwUser struct {
	databaseorm.Model
	databaseorm.SoftDeletes
	Name   string    `gorm:"column:name"`
	Email  string    `gorm:"column:email"`
	Avatar string    `gorm:"column:avatar"`
	Score  int       `gorm:"column:score"`
	Data   string    `gorm:"column:data"`
	Posts  []*dwPost `gorm:"-"`
	Roles  []*dwRole `gorm:"-"`
}

func (dwUser) TableName() string { return "dw_users" }

func (dwUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{
			Related:    &dwPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
		"Roles": contractsorm.Many2Many{
			Related:         &dwRole{},
			Table:           "dw_role_user",
			ForeignPivotKey: "user_id",
			RelatedPivotKey: "role_id",
		},
	}
}

type dwPlainUser struct {
	databaseorm.Model
	Name  string `gorm:"column:name"`
	Email string `gorm:"column:email"`
	Score int    `gorm:"column:score"`
	Data  string `gorm:"column:data"`
}

func (dwPlainUser) TableName() string { return "dw_plain_users" }

type dwNoTsUser struct {
	ID    uint   `gorm:"primaryKey;column:id"`
	Name  string `gorm:"column:name"`
	Email string `gorm:"column:email"`
	Score int    `gorm:"column:score"`
	Data  string `gorm:"column:data"`
}

func (dwNoTsUser) TableName() string { return "dw_nots_users" }

func (dwNoTsUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Roles": contractsorm.Many2Many{
			Related:         &dwRole{},
			Table:           "dw_role_user",
			ForeignPivotKey: "user_id",
			RelatedPivotKey: "role_id",
		},
	}
}

type dwCustomPKEntity struct {
	ID   uint   `gorm:"primaryKey;column:account_id"`
	Name string `gorm:"column:name"`
}

func (dwCustomPKEntity) TableName() string { return "dw_accounts" }

type dwUuidEntity struct {
	databaseorm.HasUuids
	databaseorm.Timestamps
	ID    string `gorm:"primaryKey;column:id"`
	Email string `gorm:"column:email"`
	Name  string `gorm:"column:name"`
}

func (dwUuidEntity) TableName() string { return "dw_uuid_entities" }

type dwUlidEntity struct {
	databaseorm.HasUlids
	ID   string `gorm:"primaryKey;column:id"`
	Name string `gorm:"column:name"`
}

func (dwUlidEntity) TableName() string { return "dw_ulid_entities" }

type dwFillEntity struct {
	databaseorm.Timestamps
	ID    uint   `gorm:"primaryKey;column:id"`
	Email string `gorm:"column:email"`
	Name  string `gorm:"column:name"`
	Role  int    `gorm:"column:role"`
}

func (dwFillEntity) TableName() string { return "dw_fill_entities" }

func (dwFillEntity) DefaultAttributes() map[string]any {
	return map[string]any{"role": 1}
}

type dwPost struct {
	ID     uint   `gorm:"primaryKey;column:id"`
	UserID uint   `gorm:"column:user_id"`
	Title  string `gorm:"column:title"`
}

func (dwPost) TableName() string { return "dw_posts" }

type dwRole struct {
	ID   uint   `gorm:"primaryKey;column:id"`
	Name string `gorm:"column:name"`
}

func (dwRole) TableName() string { return "dw_roles" }

func dwApplyGlobalScopes(q contractsorm.EngineQuery) contractsorm.EngineQuery {
	return q.
		ApplyScope("avatar", func(sc contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sc.Where("avatar", "avatar_scope")
		}).
		ApplyScope("name", func(sc contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sc.Where("name", "name_scope")
		})
}

// TestDialectWrites_ToSqlAndToRawSqlMatrix is the 4-dialect Docker-free counterpart of
// tests/to_sql_test.go, exercising ToSql() and ToRawSql() across MySQL, PostgreSQL, SQLite,
// and SQL Server with SoftDeletes and mounted global scopes.
func TestDialectWrites_ToSqlAndToRawSqlMatrix(t *testing.T) {
	_ = dwFreezeTime(t)

	type expected struct {
		countSql         string
		countRaw         string
		findKeySql       string
		findKeyRaw       string
		firstScopedSql   string
		firstScopedRaw   string
		firstUnscopedSql string
		firstUnscopedRaw string
		pluckSql         string
		pluckRaw         string
		sumSql           string
		sumRaw           string
	}

	wants := map[string]expected{
		"mysql": {
			countSql:         "select count(*) as aggregate from `dw_users` where `id` = ? and `dw_users`.`deleted_at` is null",
			countRaw:         "select count(*) as aggregate from `dw_users` where `id` = 1 and `dw_users`.`deleted_at` is null",
			findKeySql:       "select * from `dw_users` where `dw_users`.`id` = ? and `dw_users`.`deleted_at` is null limit 1",
			findKeyRaw:       "select * from `dw_users` where `dw_users`.`id` = 1 and `dw_users`.`deleted_at` is null limit 1",
			firstScopedSql:   "select * from `dw_users` where `id` = ? and `dw_users`.`deleted_at` is null and `avatar` = ? and `name` = ? limit 1",
			firstScopedRaw:   "select * from `dw_users` where `id` = 1 and `dw_users`.`deleted_at` is null and `avatar` = 'avatar_scope' and `name` = 'name_scope' limit 1",
			firstUnscopedSql: "select * from `dw_users` where `id` = ? limit 1",
			firstUnscopedRaw: "select * from `dw_users` where `id` = 1 limit 1",
			pluckSql:         "select `email` from `dw_users` where `id` = ? and `dw_users`.`deleted_at` is null",
			pluckRaw:         "select `email` from `dw_users` where `id` = 1 and `dw_users`.`deleted_at` is null",
			sumSql:           "select sum(`score`) as aggregate from `dw_users` where `id` = ? and `dw_users`.`deleted_at` is null",
			sumRaw:           "select sum(`score`) as aggregate from `dw_users` where `id` = 1 and `dw_users`.`deleted_at` is null",
		},
		"postgres": {
			countSql:         `select count(*) as aggregate from "dw_users" where "id" = $1 and "dw_users"."deleted_at" is null`,
			countRaw:         `select count(*) as aggregate from "dw_users" where "id" = 1 and "dw_users"."deleted_at" is null`,
			findKeySql:       `select * from "dw_users" where "dw_users"."id" = $1 and "dw_users"."deleted_at" is null limit 1`,
			findKeyRaw:       `select * from "dw_users" where "dw_users"."id" = 1 and "dw_users"."deleted_at" is null limit 1`,
			firstScopedSql:   `select * from "dw_users" where "id" = $1 and "dw_users"."deleted_at" is null and "avatar" = $2 and "name" = $3 limit 1`,
			firstScopedRaw:   `select * from "dw_users" where "id" = 1 and "dw_users"."deleted_at" is null and "avatar" = 'avatar_scope' and "name" = 'name_scope' limit 1`,
			firstUnscopedSql: `select * from "dw_users" where "id" = $1 limit 1`,
			firstUnscopedRaw: `select * from "dw_users" where "id" = 1 limit 1`,
			pluckSql:         `select "email" from "dw_users" where "id" = $1 and "dw_users"."deleted_at" is null`,
			pluckRaw:         `select "email" from "dw_users" where "id" = 1 and "dw_users"."deleted_at" is null`,
			sumSql:           `select sum("score") as aggregate from "dw_users" where "id" = $1 and "dw_users"."deleted_at" is null`,
			sumRaw:           `select sum("score") as aggregate from "dw_users" where "id" = 1 and "dw_users"."deleted_at" is null`,
		},
		"sqlite": {
			countSql:         `select count(*) as aggregate from "dw_users" where "id" = ? and "dw_users"."deleted_at" is null`,
			countRaw:         `select count(*) as aggregate from "dw_users" where "id" = 1 and "dw_users"."deleted_at" is null`,
			findKeySql:       `select * from "dw_users" where "dw_users"."id" = ? and "dw_users"."deleted_at" is null limit 1`,
			findKeyRaw:       `select * from "dw_users" where "dw_users"."id" = 1 and "dw_users"."deleted_at" is null limit 1`,
			firstScopedSql:   `select * from "dw_users" where "id" = ? and "dw_users"."deleted_at" is null and "avatar" = ? and "name" = ? limit 1`,
			firstScopedRaw:   `select * from "dw_users" where "id" = 1 and "dw_users"."deleted_at" is null and "avatar" = 'avatar_scope' and "name" = 'name_scope' limit 1`,
			firstUnscopedSql: `select * from "dw_users" where "id" = ? limit 1`,
			firstUnscopedRaw: `select * from "dw_users" where "id" = 1 limit 1`,
			pluckSql:         `select "email" from "dw_users" where "id" = ? and "dw_users"."deleted_at" is null`,
			pluckRaw:         `select "email" from "dw_users" where "id" = 1 and "dw_users"."deleted_at" is null`,
			sumSql:           `select sum("score") as aggregate from "dw_users" where "id" = ? and "dw_users"."deleted_at" is null`,
			sumRaw:           `select sum("score") as aggregate from "dw_users" where "id" = 1 and "dw_users"."deleted_at" is null`,
		},
		"sqlserver": {
			countSql:         "select count(*) as aggregate from [dw_users] where [id] = @p1 and [dw_users].[deleted_at] is null",
			countRaw:         "select count(*) as aggregate from [dw_users] where [id] = 1 and [dw_users].[deleted_at] is null",
			findKeySql:       "select top 1 * from [dw_users] where [dw_users].[id] = @p1 and [dw_users].[deleted_at] is null",
			findKeyRaw:       "select top 1 * from [dw_users] where [dw_users].[id] = 1 and [dw_users].[deleted_at] is null",
			firstScopedSql:   "select top 1 * from [dw_users] where [id] = @p1 and [dw_users].[deleted_at] is null and [avatar] = @p2 and [name] = @p3",
			firstScopedRaw:   "select top 1 * from [dw_users] where [id] = 1 and [dw_users].[deleted_at] is null and [avatar] = 'avatar_scope' and [name] = 'name_scope'",
			firstUnscopedSql: "select top 1 * from [dw_users] where [id] = @p1",
			firstUnscopedRaw: "select top 1 * from [dw_users] where [id] = 1",
			pluckSql:         "select [email] from [dw_users] where [id] = @p1 and [dw_users].[deleted_at] is null",
			pluckRaw:         "select [email] from [dw_users] where [id] = 1 and [dw_users].[deleted_at] is null",
			sumSql:           "select sum([score]) as aggregate from [dw_users] where [id] = @p1 and [dw_users].[deleted_at] is null",
			sumRaw:           "select sum([score]) as aggregate from [dw_users] where [id] = 1 and [dw_users].[deleted_at] is null",
		},
	}

	for _, spec := range dwAllDialects() {
		t.Run(spec.key, func(t *testing.T) {
			w := wants[spec.key]
			base := newDialectQuery(t, spec.dialect(), spec.driver, nil, &dwUser{})

			assert.Equal(t, w.countSql, base.Clone().Where("id", 1).ToSql().Count())
			assert.Equal(t, w.countRaw, base.Clone().Where("id", 1).ToRawSql().Count())

			assert.Equal(t, w.findKeySql, base.Clone().ToSql().Find(&dwUser{}, 1))
			assert.Equal(t, w.findKeyRaw, base.Clone().ToRawSql().Find(&dwUser{}, 1))

			scoped := dwApplyGlobalScopes(base.Clone()).Where("id", 1)
			assert.Equal(t, w.firstScopedSql, scoped.ToSql().First(&dwUser{}))
			assert.Equal(t, w.firstScopedRaw, scoped.ToRawSql().First(&dwUser{}))

			unscoped := dwApplyGlobalScopes(base.Clone()).Where("id", 1).(*databasegorm.OrmBuilder).RemoveAllScopes()
			assert.Equal(t, w.firstUnscopedSql, unscoped.ToSql().First(&dwUser{}))
			assert.Equal(t, w.firstUnscopedRaw, unscoped.ToRawSql().First(&dwUser{}))

			assert.Equal(t, w.pluckSql, base.Clone().Where("id", 1).ToSql().Pluck("email", &[]string{}))
			assert.Equal(t, w.pluckRaw, base.Clone().Where("id", 1).ToRawSql().Pluck("email", &[]string{}))

			assert.Equal(t, w.sumSql, base.Clone().Where("id", 1).ToSql().Sum("score", dwUser{}))
			assert.Equal(t, w.sumRaw, base.Clone().Where("id", 1).ToRawSql().Sum("score", dwUser{}))
		})
	}
}

// TestDialectWrites_CreateMatrix pins Create SQL compilation, ToRawSql(), and execution for
// single structs, batch slices, custom PK columns, and UUID / ULID string PKs across all 4 dialects.
func TestDialectWrites_CreateMatrix(t *testing.T) {
	_ = dwFreezeTime(t)
	tsRaw := "2026-04-01 10:20:30"

	t.Run("single_struct_and_batch_slice", func(t *testing.T) {
		type wantCase struct {
			singleSql string
			singleRaw string
			batchSql  string
			batchRaw  string
		}

		wants := map[string]wantCase{
			"mysql": {
				singleSql: "insert into `dw_users` (`created_at`, `name`, `updated_at`) values (?, ?, ?)",
				singleRaw: "insert into `dw_users` (`created_at`, `name`, `updated_at`) values ('" + tsRaw + "', 'Alice', '" + tsRaw + "')",
				batchSql:  "insert into `dw_nots_users` (`email`, `name`) values (?, ?), (?, ?)",
				batchRaw:  "insert into `dw_nots_users` (`email`, `name`) values ('a@x.com', 'Alice'), ('b@x.com', 'Bob')",
			},
			"postgres": {
				singleSql: `insert into "dw_users" ("created_at", "name", "updated_at") values ($1, $2, $3) returning "id"`,
				singleRaw: `insert into "dw_users" ("created_at", "name", "updated_at") values ('` + tsRaw + `', 'Alice', '` + tsRaw + `') returning "id"`,
				batchSql:  `insert into "dw_nots_users" ("email", "name") values ($1, $2), ($3, $4) returning "id"`,
				batchRaw:  `insert into "dw_nots_users" ("email", "name") values ('a@x.com', 'Alice'), ('b@x.com', 'Bob') returning "id"`,
			},
			"sqlite": {
				singleSql: `insert into "dw_users" ("created_at", "name", "updated_at") values (?, ?, ?)`,
				singleRaw: `insert into "dw_users" ("created_at", "name", "updated_at") values ('` + tsRaw + `', 'Alice', '` + tsRaw + `')`,
				batchSql:  `insert into "dw_nots_users" ("email", "name") values (?, ?), (?, ?)`,
				batchRaw:  `insert into "dw_nots_users" ("email", "name") values ('a@x.com', 'Alice'), ('b@x.com', 'Bob')`,
			},
			"sqlserver": {
				singleSql: "insert into [dw_users] ([created_at], [name], [updated_at]) output inserted.[id] values (@p1, @p2, @p3)",
				singleRaw: "insert into [dw_users] ([created_at], [name], [updated_at]) output inserted.[id] values ('" + tsRaw + "', 'Alice', '" + tsRaw + "')",
				batchSql:  "insert into [dw_nots_users] ([email], [name]) output inserted.[id] values (@p1, @p2), (@p3, @p4)",
				batchRaw:  "insert into [dw_nots_users] ([email], [name]) output inserted.[id] values ('a@x.com', 'Alice'), ('b@x.com', 'Bob')",
			},
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				w := wants[spec.key]

				qUser, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwUser{})
				rec.returnRows("returning", []string{"id"}, []driver.Value{int64(7)})
				rec.returnRows("output inserted", []string{"id"}, []driver.Value{int64(7)})

				uPreview := dwUser{Name: "Alice"}
				assert.Equal(t, w.singleSql, qUser.Clone().ToSql().Create(&uPreview))
				uRaw := dwUser{Name: "Alice"}
				assert.Equal(t, w.singleRaw, qUser.Clone().ToRawSql().Create(&uRaw))

				uExec := dwUser{Name: "Alice"}
				require.NoError(t, qUser.Clone().Create(&uExec))
				stmt := dwLastStatement(t, rec)
				assert.Equal(t, w.singleSql, stmt.sql)
				require.Len(t, stmt.args, 3)
				assert.Equal(t, "Alice", stmt.args[1])
				if spec.key == "postgres" || spec.key == "sqlserver" {
					assert.Equal(t, uint(7), uExec.ID)
				}

				qBatch := newDialectQuery(t, spec.dialect(), spec.driver, nil, &dwNoTsUser{})
				batch := []dwNoTsUser{
					{Name: "Alice", Email: "a@x.com"},
					{Name: "Bob", Email: "b@x.com"},
				}
				assert.Equal(t, w.batchSql, qBatch.Clone().ToSql().Create(&batch))
				assert.Equal(t, w.batchRaw, qBatch.Clone().ToRawSql().Create(&batch))
			})
		}
	})

	t.Run("custom_primary_key_column", func(t *testing.T) {
		wantsSql := map[string]string{
			"mysql":     "insert into `dw_accounts` (`name`) values (?)",
			"postgres":  `insert into "dw_accounts" ("name") values ($1) returning "account_id"`,
			"sqlite":    `insert into "dw_accounts" ("name") values (?)`,
			"sqlserver": "insert into [dw_accounts] ([name]) output inserted.[account_id] values (@p1)",
		}
		wantsRaw := map[string]string{
			"mysql":     "insert into `dw_accounts` (`name`) values ('Acme')",
			"postgres":  `insert into "dw_accounts" ("name") values ('Acme') returning "account_id"`,
			"sqlite":    `insert into "dw_accounts" ("name") values ('Acme')`,
			"sqlserver": "insert into [dw_accounts] ([name]) output inserted.[account_id] values ('Acme')",
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwCustomPKEntity{})
				rec.returnRows("returning", []string{"account_id"}, []driver.Value{int64(99)})
				rec.returnRows("output inserted", []string{"account_id"}, []driver.Value{int64(99)})

				assert.Equal(t, wantsSql[spec.key], q.Clone().ToSql().Create(&dwCustomPKEntity{Name: "Acme"}))
				assert.Equal(t, wantsRaw[spec.key], q.Clone().ToRawSql().Create(&dwCustomPKEntity{Name: "Acme"}))

				entity := dwCustomPKEntity{Name: "Acme"}
				require.NoError(t, q.Clone().Create(&entity))
				stmt := dwLastStatement(t, rec)
				assert.Equal(t, wantsSql[spec.key], stmt.sql)
				assert.Equal(t, []driver.Value{"Acme"}, stmt.args)
				if spec.key == "postgres" || spec.key == "sqlserver" {
					assert.Equal(t, uint(99), entity.ID)
				}
			})
		}
	})

	t.Run("uuid_and_ulid_string_primary_keys", func(t *testing.T) {
		const fixedUUID = "0195f000-0000-7000-8000-000000000001"
		const fixedULID = "01ARZ3NDEKTSV4RRFFQ69G5FAV"
		const lowerULID = "01arz3ndektsv4rrffq69g5fav"

		wantsUuidSql := map[string]string{
			"mysql":     "insert into `dw_uuid_entities` (`created_at`, `email`, `id`, `name`, `updated_at`) values (?, ?, ?, ?, ?)",
			"postgres":  `insert into "dw_uuid_entities" ("created_at", "email", "id", "name", "updated_at") values ($1, $2, $3, $4, $5) returning "id"`,
			"sqlite":    `insert into "dw_uuid_entities" ("created_at", "email", "id", "name", "updated_at") values (?, ?, ?, ?, ?)`,
			"sqlserver": "insert into [dw_uuid_entities] ([created_at], [email], [id], [name], [updated_at]) output inserted.[id] values (@p1, @p2, @p3, @p4, @p5)",
		}
		wantsUlidSql := map[string]string{
			"mysql":     "insert into `dw_ulid_entities` (`id`, `name`) values (?, ?)",
			"postgres":  `insert into "dw_ulid_entities" ("id", "name") values ($1, $2) returning "id"`,
			"sqlite":    `insert into "dw_ulid_entities" ("id", "name") values (?, ?)`,
			"sqlserver": "insert into [dw_ulid_entities] ([id], [name]) output inserted.[id] values (@p1, @p2)",
		}
		wantsUlidRaw := map[string]string{
			"mysql":     "insert into `dw_ulid_entities` (`id`, `name`) values ('" + lowerULID + "', 'Token')",
			"postgres":  `insert into "dw_ulid_entities" ("id", "name") values ('` + lowerULID + `', 'Token') returning "id"`,
			"sqlite":    `insert into "dw_ulid_entities" ("id", "name") values ('` + lowerULID + `', 'Token')`,
			"sqlserver": "insert into [dw_ulid_entities] ([id], [name]) output inserted.[id] values ('" + lowerULID + "', 'Token')",
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				t.Cleanup(func() {
					str.CreateUuidsNormally()
					str.CreateUlidsNormally()
				})

				// HasUuids Create execution across all 4 dialects.
				str.CreateUuidsUsingSequence([]string{fixedUUID})
				qUuid, recUuid := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwUuidEntity{})
				recUuid.returnRows("returning", []string{"id"}, []driver.Value{fixedUUID})
				recUuid.returnRows("output inserted", []string{"id"}, []driver.Value{fixedUUID})

				uuidRow := dwUuidEntity{Email: "u@x.com", Name: "UUID"}
				require.NoError(t, qUuid.Create(&uuidRow))
				assert.Equal(t, fixedUUID, uuidRow.ID)
				uuidStmt := dwLastStatement(t, recUuid)
				assert.Equal(t, wantsUuidSql[spec.key], uuidStmt.sql)
				require.Len(t, uuidStmt.args, 5)
				assert.Equal(t, "u@x.com", uuidStmt.args[1])
				assert.Equal(t, fixedUUID, uuidStmt.args[2])
				assert.Equal(t, "UUID", uuidStmt.args[3])

				// HasUlids ToSql, ToRawSql, and Create execution across all 4 dialects.
				str.CreateUlidsUsingSequence([]string{fixedULID, fixedULID, fixedULID})
				qUlid, recUlid := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwUlidEntity{})
				recUlid.returnRows("returning", []string{"id"}, []driver.Value{lowerULID})
				recUlid.returnRows("output inserted", []string{"id"}, []driver.Value{lowerULID})

				assert.Equal(t, wantsUlidSql[spec.key], qUlid.Clone().ToSql().Create(&dwUlidEntity{Name: "Token"}))
				assert.Equal(t, wantsUlidRaw[spec.key], qUlid.Clone().ToRawSql().Create(&dwUlidEntity{Name: "Token"}))

				ulidRow := dwUlidEntity{Name: "Token"}
				require.NoError(t, qUlid.Clone().Create(&ulidRow))
				assert.Equal(t, lowerULID, ulidRow.ID)
				ulidStmt := dwLastStatement(t, recUlid)
				assert.Equal(t, wantsUlidSql[spec.key], ulidStmt.sql)
				assert.Equal(t, []driver.Value{lowerULID, "Token"}, ulidStmt.args)
			})
		}
	})
}

// TestDialectWrites_FillAndInsertFamily exercises FillAndInsert, FillAndInsertOrIgnore, and
// FillAndInsertGetId across all 4 real external dialects via newRecordingDialectQuery.
func TestDialectWrites_FillAndInsertFamily(t *testing.T) {
	frozen := dwFreezeTime(t)

	t.Run("fill_and_insert", func(t *testing.T) {
		wants := map[string]string{
			"mysql":     "insert into `dw_fill_entities` (`created_at`, `email`, `name`, `role`, `updated_at`) values (?, ?, ?, ?, ?), (?, ?, ?, ?, ?)",
			"postgres":  `insert into "dw_fill_entities" ("created_at", "email", "name", "role", "updated_at") values ($1, $2, $3, $4, $5), ($6, $7, $8, $9, $10)`,
			"sqlite":    `insert into "dw_fill_entities" ("created_at", "email", "name", "role", "updated_at") values (?, ?, ?, ?, ?), (?, ?, ?, ?, ?)`,
			"sqlserver": "insert into [dw_fill_entities] ([created_at], [email], [name], [role], [updated_at]) values (@p1, @p2, @p3, @p4, @p5), (@p6, @p7, @p8, @p9, @p10)",
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwFillEntity{})
				_, err := q.WithAttributes(map[string]any{"role": 2}, false).FillAndInsert([]map[string]any{
					{"email": "a@x.com", "name": "Alice"},
					{"email": "b@x.com", "name": "Bob", "role": 9},
				})
				require.NoError(t, err)

				stmts := dwStatements(rec)
				require.Len(t, stmts, 1)
				assert.Equal(t, wants[spec.key], stmts[0].sql)
				assert.Equal(t, []driver.Value{
					frozen, "a@x.com", "Alice", int64(2), frozen,
					frozen, "b@x.com", "Bob", int64(9), frozen,
				}, stmts[0].args)
			})
		}
	})

	t.Run("fill_and_insert_or_ignore", func(t *testing.T) {
		wants := map[string]string{
			"mysql":    "insert ignore into `dw_fill_entities` (`email`, `name`, `role`) values (?, ?, ?), (?, ?, ?)",
			"postgres": `insert into "dw_fill_entities" ("email", "name", "role") values ($1, $2, $3), ($4, $5, $6) on conflict do nothing`,
			"sqlite":   `insert or ignore into "dw_fill_entities" ("email", "name", "role") values (?, ?, ?), (?, ?, ?)`,
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwFillEntity{})
				var execErr error
				err := q.WithoutTimestamps(func() error {
					_, execErr = q.FillAndInsertOrIgnore([]map[string]any{
						{"email": "a@x.com", "name": "Alice"},
						{"email": "b@x.com", "name": "Bob", "role": 5},
					})
					return execErr
				})

				if spec.key == "sqlserver" {
					require.Error(t, err)
					assert.ErrorContains(t, err, "does not support")
					assert.Empty(t, dwStatements(rec))
					return
				}

				require.NoError(t, err)
				stmts := dwStatements(rec)
				require.Len(t, stmts, 1)
				assert.Equal(t, wants[spec.key], stmts[0].sql)
				assert.Equal(t, []driver.Value{
					"a@x.com", "Alice", int64(1),
					"b@x.com", "Bob", int64(5),
				}, stmts[0].args)
			})
		}
	})

	t.Run("fill_and_insert_get_id", func(t *testing.T) {
		wants := map[string]string{
			"mysql":     "insert into `dw_fill_entities` (`created_at`, `email`, `name`, `role`, `updated_at`) values (?, ?, ?, ?, ?)",
			"postgres":  `insert into "dw_fill_entities" ("created_at", "email", "name", "role", "updated_at") values ($1, $2, $3, $4, $5) returning "id"`,
			"sqlite":    `insert into "dw_fill_entities" ("created_at", "email", "name", "role", "updated_at") values (?, ?, ?, ?, ?)`,
			"sqlserver": "insert into [dw_fill_entities] ([created_at], [email], [name], [role], [updated_at]) output inserted.[id] values (@p1, @p2, @p3, @p4, @p5)",
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwFillEntity{})
				rec.returnRows("returning", []string{"id"}, []driver.Value{int64(42)})
				rec.returnRows("output inserted", []string{"id"}, []driver.Value{int64(42)})

				gotID, err := q.FillAndInsertGetId(map[string]any{"email": "id@x.com", "name": "Keyed"})
				require.NoError(t, err)

				stmts := dwStatements(rec)
				require.Len(t, stmts, 1)
				assert.Equal(t, wants[spec.key], stmts[0].sql)
				assert.Equal(t, []driver.Value{frozen, "id@x.com", "Keyed", int64(1), frozen}, stmts[0].args)
				if spec.key == "postgres" || spec.key == "sqlserver" {
					assert.Equal(t, int64(42), gotID)
				}
			})
		}
	})
}

// TestDialectWrites_SaveAndUpdateMatrix exercises Save (insert vs keyed update), plain Update
// (with auto updated_at, explicit nil updated_at, and WithoutTimestamps), aliased table Update,
// Update with Join and OrderBy+Limit, and JSON-path Update across MySQL, MariaDB, Postgres,
// SQLite, and SQL Server.
func TestDialectWrites_SaveAndUpdateMatrix(t *testing.T) {
	frozen := dwFreezeTime(t)
	tsRaw := "2026-04-01 10:20:30"

	t.Run("save_insert_vs_keyed_update", func(t *testing.T) {
		type wantCase struct {
			insertSql string
			insertRaw string
			updateSql string
			updateRaw string
		}

		wants := map[string]wantCase{
			"mysql": {
				insertSql: "insert into `dw_users` (`created_at`, `name`, `updated_at`) values (?, ?, ?)",
				insertRaw: "insert into `dw_users` (`created_at`, `name`, `updated_at`) values ('" + tsRaw + "', 'Fresh', '" + tsRaw + "')",
				updateSql: "update `dw_users` set `avatar` = ?, `name` = ?, `updated_at` = ? where `dw_users`.`deleted_at` is null and `id` = ?",
				updateRaw: "update `dw_users` set `avatar` = '', `name` = 'Saved', `updated_at` = '" + tsRaw + "' where `dw_users`.`deleted_at` is null and `id` = 5",
			},
			"postgres": {
				insertSql: `insert into "dw_users" ("created_at", "name", "updated_at") values ($1, $2, $3) returning "id"`,
				insertRaw: `insert into "dw_users" ("created_at", "name", "updated_at") values ('` + tsRaw + `', 'Fresh', '` + tsRaw + `') returning "id"`,
				updateSql: `update "dw_users" set "avatar" = $1, "name" = $2, "updated_at" = $3 where "dw_users"."deleted_at" is null and "id" = $4`,
				updateRaw: `update "dw_users" set "avatar" = '', "name" = 'Saved', "updated_at" = '` + tsRaw + `' where "dw_users"."deleted_at" is null and "id" = 5`,
			},
			"sqlite": {
				insertSql: `insert into "dw_users" ("created_at", "name", "updated_at") values (?, ?, ?)`,
				insertRaw: `insert into "dw_users" ("created_at", "name", "updated_at") values ('` + tsRaw + `', 'Fresh', '` + tsRaw + `')`,
				updateSql: `update "dw_users" set "avatar" = ?, "name" = ?, "updated_at" = ? where "dw_users"."deleted_at" is null and "id" = ?`,
				updateRaw: `update "dw_users" set "avatar" = '', "name" = 'Saved', "updated_at" = '` + tsRaw + `' where "dw_users"."deleted_at" is null and "id" = 5`,
			},
			"sqlserver": {
				insertSql: "insert into [dw_users] ([created_at], [name], [updated_at]) output inserted.[id] values (@p1, @p2, @p3)",
				insertRaw: "insert into [dw_users] ([created_at], [name], [updated_at]) output inserted.[id] values ('" + tsRaw + "', 'Fresh', '" + tsRaw + "')",
				updateSql: "update [dw_users] set [avatar] = @p1, [name] = @p2, [updated_at] = @p3 where [dw_users].[deleted_at] is null and [id] = @p4",
				updateRaw: "update [dw_users] set [avatar] = '', [name] = 'Saved', [updated_at] = '" + tsRaw + "' where [dw_users].[deleted_at] is null and [id] = 5",
			},
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				w := wants[spec.key]
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwUser{})
				rec.returnRows("returning", []string{"id"}, []driver.Value{int64(11)})
				rec.returnRows("output inserted", []string{"id"}, []driver.Value{int64(11)})

				assert.Equal(t, w.insertSql, q.Clone().ToSql().Save(&dwUser{Name: "Fresh"}))
				assert.Equal(t, w.insertRaw, q.Clone().ToRawSql().Save(&dwUser{Name: "Fresh"}))

				keyed := dwUser{Model: databaseorm.Model{ID: 5}, Name: "Saved"}
				assert.Equal(t, w.updateSql, q.Clone().WithZero("avatar").ToSql().Save(&keyed))
				assert.Equal(t, w.updateRaw, q.Clone().WithZero("avatar").ToRawSql().Save(&keyed))

				require.NoError(t, q.Clone().WithZero("avatar").Save(&keyed))
				stmt := dwLastStatement(t, rec)
				assert.Equal(t, w.updateSql, stmt.sql)
				assert.Equal(t, []driver.Value{"", "Saved", frozen, int64(5)}, stmt.args)
			})
		}
	})

	t.Run("plain_update_with_timestamps_explicit_null_and_without_timestamps", func(t *testing.T) {
		type wantCase struct {
			autoTsSql string
			autoTsRaw string
			nullTsRaw string
			noTsSql   string
			noTsRaw   string
		}

		wants := map[string]wantCase{
			"mysql": {
				autoTsSql: "update `dw_users` set `name` = ?, `updated_at` = ? where `id` = ? and `dw_users`.`deleted_at` is null",
				autoTsRaw: "update `dw_users` set `name` = 'bar', `updated_at` = '" + tsRaw + "' where `id` = 1 and `dw_users`.`deleted_at` is null",
				nullTsRaw: "update `dw_users` set `name` = 'bar', `updated_at` = NULL where `id` = 1 and `dw_users`.`deleted_at` is null",
				noTsSql:   "update `dw_users` set `name` = ? where `id` = ? and `dw_users`.`deleted_at` is null",
				noTsRaw:   "update `dw_users` set `name` = 'bar' where `id` = 1 and `dw_users`.`deleted_at` is null",
			},
			"postgres": {
				autoTsSql: `update "dw_users" set "name" = $1, "updated_at" = $2 where "id" = $3 and "dw_users"."deleted_at" is null`,
				autoTsRaw: `update "dw_users" set "name" = 'bar', "updated_at" = '` + tsRaw + `' where "id" = 1 and "dw_users"."deleted_at" is null`,
				nullTsRaw: `update "dw_users" set "name" = 'bar', "updated_at" = NULL where "id" = 1 and "dw_users"."deleted_at" is null`,
				noTsSql:   `update "dw_users" set "name" = $1 where "id" = $2 and "dw_users"."deleted_at" is null`,
				noTsRaw:   `update "dw_users" set "name" = 'bar' where "id" = 1 and "dw_users"."deleted_at" is null`,
			},
			"sqlite": {
				autoTsSql: `update "dw_users" set "name" = ?, "updated_at" = ? where "id" = ? and "dw_users"."deleted_at" is null`,
				autoTsRaw: `update "dw_users" set "name" = 'bar', "updated_at" = '` + tsRaw + `' where "id" = 1 and "dw_users"."deleted_at" is null`,
				nullTsRaw: `update "dw_users" set "name" = 'bar', "updated_at" = NULL where "id" = 1 and "dw_users"."deleted_at" is null`,
				noTsSql:   `update "dw_users" set "name" = ? where "id" = ? and "dw_users"."deleted_at" is null`,
				noTsRaw:   `update "dw_users" set "name" = 'bar' where "id" = 1 and "dw_users"."deleted_at" is null`,
			},
			"sqlserver": {
				autoTsSql: "update [dw_users] set [name] = @p1, [updated_at] = @p2 where [id] = @p3 and [dw_users].[deleted_at] is null",
				autoTsRaw: "update [dw_users] set [name] = 'bar', [updated_at] = '" + tsRaw + "' where [id] = 1 and [dw_users].[deleted_at] is null",
				nullTsRaw: "update [dw_users] set [name] = 'bar', [updated_at] = NULL where [id] = 1 and [dw_users].[deleted_at] is null",
				noTsSql:   "update [dw_users] set [name] = @p1 where [id] = @p2 and [dw_users].[deleted_at] is null",
				noTsRaw:   "update [dw_users] set [name] = 'bar' where [id] = 1 and [dw_users].[deleted_at] is null",
			},
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				w := wants[spec.key]
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwUser{})

				assert.Equal(t, w.autoTsSql, q.Clone().Where("id", 1).ToSql().Update("name", "bar"))
				assert.Equal(t, w.autoTsRaw, q.Clone().Where("id", 1).ToRawSql().Update("name", "bar"))
				assert.Equal(t, w.nullTsRaw, q.Clone().Where("id", 1).ToRawSql().Update(map[string]any{"name": "bar", "updated_at": nil}))

				_, err := q.Clone().Where("id", 1).Update(map[string]any{"name": "bar"})
				require.NoError(t, err)
				stmt := dwLastStatement(t, rec)
				assert.Equal(t, w.autoTsSql, stmt.sql)
				assert.Equal(t, []driver.Value{"bar", frozen, int64(1)}, stmt.args)

				qNoTs, recNoTs := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwUser{})
				err = qNoTs.WithoutTimestamps(func() error {
					assert.Equal(t, w.noTsSql, qNoTs.Clone().Where("id", 1).ToSql().Update(map[string]any{"name": "bar"}))
					assert.Equal(t, w.noTsRaw, qNoTs.Clone().Where("id", 1).ToRawSql().Update(map[string]any{"name": "bar"}))
					_, innerErr := qNoTs.Where("id", 1).Update(map[string]any{"name": "bar"})
					return innerErr
				})
				require.NoError(t, err)
				stmtNoTs := dwLastStatement(t, recNoTs)
				assert.Equal(t, w.noTsSql, stmtNoTs.sql)
				assert.Equal(t, []driver.Value{"bar", int64(1)}, stmtNoTs.args)
			})
		}
	})

	t.Run("aliased_table_update", func(t *testing.T) {
		wantsSql := map[string]string{
			"mysql":     "update `dw_users` as `u` set `name` = ?, `updated_at` = ? where `u`.`id` = ?",
			"postgres":  `update "dw_users" as "u" set "name" = $1, "updated_at" = $2 where "u"."id" = $3`,
			"sqlite":    `update "dw_users" as "u" set "name" = ?, "updated_at" = ? where "u"."id" = ?`,
			"sqlserver": "update [dw_users] as [u] set [name] = @p1, [updated_at] = @p2 where [u].[id] = @p3",
		}
		wantsRaw := map[string]string{
			"mysql":     "update `dw_users` as `u` set `name` = 'bar', `updated_at` = '" + tsRaw + "' where `u`.`id` = 1",
			"postgres":  `update "dw_users" as "u" set "name" = 'bar', "updated_at" = '` + tsRaw + `' where "u"."id" = 1`,
			"sqlite":    `update "dw_users" as "u" set "name" = 'bar', "updated_at" = '` + tsRaw + `' where "u"."id" = 1`,
			"sqlserver": "update [dw_users] as [u] set [name] = 'bar', [updated_at] = '" + tsRaw + "' where [u].[id] = 1",
		}
		wantsJoinedAliasSql := map[string]string{
			"mysql":     "update `dw_nots_users` as `u` inner join `dw_posts` as `p` on `u`.`id` = `p`.`user_id` set `name` = ? where `u`.`id` = ?",
			"postgres":  `update "dw_nots_users" as "u" set "name" = $1 where "ctid" in (select "u"."ctid" from "dw_nots_users" as "u" inner join "dw_posts" as "p" on "u"."id" = "p"."user_id" where "u"."id" = $2)`,
			"sqlite":    `update "dw_nots_users" as "u" set "name" = ? where "rowid" in (select "u"."rowid" from "dw_nots_users" as "u" inner join "dw_posts" as "p" on "u"."id" = "p"."user_id" where "u"."id" = ?)`,
			"sqlserver": "update [u] set [name] = @p1 from [dw_nots_users] as [u] inner join [dw_posts] as [p] on [u].[id] = [p].[user_id] where [u].[id] = @p2",
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwPlainUser{})
				aliased := q.Table("dw_users as u").Where("u.id", 1)

				assert.Equal(t, wantsSql[spec.key], aliased.ToSql().Update(map[string]any{"name": "bar"}))
				assert.Equal(t, wantsRaw[spec.key], aliased.ToRawSql().Update(map[string]any{"name": "bar"}))

				_, err := aliased.Update(map[string]any{"name": "bar"})
				require.NoError(t, err)
				stmt := dwLastStatement(t, rec)
				assert.Equal(t, wantsSql[spec.key], stmt.sql)
				assert.Equal(t, []driver.Value{"bar", frozen, int64(1)}, stmt.args)

				qJoin, recJoin := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwNoTsUser{})
				joinedAlias := qJoin.Table("dw_nots_users as u").
					Join("dw_posts as p", "u.id", "=", "p.user_id").
					Where("u.id", 1)
				assert.Equal(t, wantsJoinedAliasSql[spec.key], joinedAlias.ToSql().Update(map[string]any{"name": "bar"}))
				_, err = joinedAlias.Update(map[string]any{"name": "bar"})
				require.NoError(t, err)
				stmtJoin := dwLastStatement(t, recJoin)
				assert.Equal(t, wantsJoinedAliasSql[spec.key], stmtJoin.sql)
				assert.Equal(t, []driver.Value{"bar", int64(1)}, stmtJoin.args)
			})
		}
	})

	t.Run("update_with_join_and_order_limit", func(t *testing.T) {
		wantsJoinSql := map[string]string{
			"mysql":     "update `dw_nots_users` inner join `dw_posts` on `dw_nots_users`.`id` = `dw_posts`.`user_id` set `name` = ? where `dw_posts`.`title` = ?",
			"postgres":  `update "dw_nots_users" set "name" = $1 where "ctid" in (select "dw_nots_users"."ctid" from "dw_nots_users" inner join "dw_posts" on "dw_nots_users"."id" = "dw_posts"."user_id" where "dw_posts"."title" = $2)`,
			"sqlite":    `update "dw_nots_users" set "name" = ? where "rowid" in (select "dw_nots_users"."rowid" from "dw_nots_users" inner join "dw_posts" on "dw_nots_users"."id" = "dw_posts"."user_id" where "dw_posts"."title" = ?)`,
			"sqlserver": "update [dw_nots_users] set [name] = @p1 from [dw_nots_users] inner join [dw_posts] on [dw_nots_users].[id] = [dw_posts].[user_id] where [dw_posts].[title] = @p2",
		}

		wantsOrderLimitSql := map[string]string{
			"mysql":    "update `dw_nots_users` set `name` = ? where `score` > ? order by `id` desc limit 3",
			"postgres": `update "dw_nots_users" set "name" = $1 where "ctid" in (select "dw_nots_users"."ctid" from "dw_nots_users" where "score" > $2 order by "id" desc limit 3)`,
			"sqlite":   `update "dw_nots_users" set "name" = ? where "rowid" in (select "dw_nots_users"."rowid" from "dw_nots_users" where "score" > ? order by "id" desc limit 3)`,
		}

		// Laravel 12.x MySqlGrammar::compileUpdate only appends ORDER BY / LIMIT in
		// compileUpdateWithoutJoins (MySQL forbids ORDER BY / LIMIT in multi-table UPDATE ... JOIN),
		// and SqlServerGrammar::compileUpdateWithJoins likewise emits UPDATE ... FROM ... JOIN,
		// whereas Postgres (ctid IN (...)) and SQLite (rowid IN (...)) place ORDER BY / LIMIT inside
		// the membership subquery.
		wantsJoinOrderLimitSql := map[string]string{
			"mysql":     "update `dw_nots_users` inner join `dw_posts` on `dw_nots_users`.`id` = `dw_posts`.`user_id` set `name` = ? where `dw_posts`.`title` = ?",
			"postgres":  `update "dw_nots_users" set "name" = $1 where "ctid" in (select "dw_nots_users"."ctid" from "dw_nots_users" inner join "dw_posts" on "dw_nots_users"."id" = "dw_posts"."user_id" where "dw_posts"."title" = $2 order by "dw_nots_users"."id" asc limit 2)`,
			"sqlite":    `update "dw_nots_users" set "name" = ? where "rowid" in (select "dw_nots_users"."rowid" from "dw_nots_users" inner join "dw_posts" on "dw_nots_users"."id" = "dw_posts"."user_id" where "dw_posts"."title" = ? order by "dw_nots_users"."id" asc limit 2)`,
			"sqlserver": "update [dw_nots_users] set [name] = @p1 from [dw_nots_users] inner join [dw_posts] on [dw_nots_users].[id] = [dw_posts].[user_id] where [dw_posts].[title] = @p2",
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwNoTsUser{})

				joined := q.Clone().
					Join("dw_posts", "dw_nots_users.id", "=", "dw_posts.user_id").
					Where("dw_posts.title", "featured")
				assert.Equal(t, wantsJoinSql[spec.key], joined.ToSql().Update(map[string]any{"name": "author"}))

				_, err := joined.Update(map[string]any{"name": "author"})
				require.NoError(t, err)
				stmtJoin := dwLastStatement(t, rec)
				assert.Equal(t, wantsJoinSql[spec.key], stmtJoin.sql)
				assert.Equal(t, []driver.Value{"author", "featured"}, stmtJoin.args)

				if wantOL, ok := wantsOrderLimitSql[spec.key]; ok {
					olQuery := q.Clone().Where("score", ">", 10).OrderBy("id", "desc").Limit(3)
					assert.Equal(t, wantOL, olQuery.ToSql().Update(map[string]any{"name": "top"}))

					_, err = olQuery.Update(map[string]any{"name": "top"})
					require.NoError(t, err)
					stmtOL := dwLastStatement(t, rec)
					assert.Equal(t, wantOL, stmtOL.sql)
					assert.Equal(t, []driver.Value{"top", int64(10)}, stmtOL.args)
				}

				if wantJOL, ok := wantsJoinOrderLimitSql[spec.key]; ok {
					jolQuery := q.Clone().
						Join("dw_posts", "dw_nots_users.id", "=", "dw_posts.user_id").
						Where("dw_posts.title", "featured").
						OrderBy("dw_nots_users.id", "asc").
						Limit(2)
					assert.Equal(t, wantJOL, jolQuery.ToSql().Update(map[string]any{"name": "top_author"}))

					_, err = jolQuery.Update(map[string]any{"name": "top_author"})
					require.NoError(t, err)
					stmtJOL := dwLastStatement(t, rec)
					assert.Equal(t, wantJOL, stmtJOL.sql)
					assert.Equal(t, []driver.Value{"top_author", "featured"}, stmtJOL.args)
				}
			})
		}
	})

	t.Run("update_json_path_attributes_across_mysql_mariadb_postgres_sqlite_sqlserver", func(t *testing.T) {
		type jsonCase struct {
			name     string
			driver   string
			dialect  contractsdriver.Dialect
			attrs    map[string]any
			wantSql  string
			wantRaw  string
			wantArgs []driver.Value
		}

		cases := []jsonCase{
			{
				name:     "mysql_nested_object_path",
				driver:   mysql.Name,
				dialect:  mysql.NewDialect(),
				attrs:    map[string]any{"data->profile->name": "Alice"},
				wantSql:  "update `dw_nots_users` set `data` = json_set(`data`, '$.\"profile\".\"name\"', ?) where `id` = ?",
				wantRaw:  "update `dw_nots_users` set `data` = json_set(`data`, '$.\"profile\".\"name\"', 'Alice') where `id` = 1",
				wantArgs: []driver.Value{"Alice", int64(1)},
			},
			{
				name:     "mariadb_nested_object_path",
				driver:   mysql.Name,
				dialect:  mysql.NewDialect("MariaDB"),
				attrs:    map[string]any{"data->profile->name": "Alice"},
				wantSql:  "update `dw_nots_users` set `data` = json_set(`data`, '$.\"profile\".\"name\"', ?) where `id` = ?",
				wantRaw:  "update `dw_nots_users` set `data` = json_set(`data`, '$.\"profile\".\"name\"', 'Alice') where `id` = 1",
				wantArgs: []driver.Value{"Alice", int64(1)},
			},
			{
				name:     "postgres_jsonb_set",
				driver:   postgres.Name,
				dialect:  postgres.NewDialect(),
				attrs:    map[string]any{"data->profile->name": "Alice"},
				wantSql:  `update "dw_nots_users" set "data" = jsonb_set("data"::jsonb, '{"profile","name"}', $1) where "id" = $2`,
				wantRaw:  `update "dw_nots_users" set "data" = jsonb_set("data"::jsonb, '{"profile","name"}', '"Alice"') where "id" = 1`,
				wantArgs: []driver.Value{`"Alice"`, int64(1)},
			},
			{
				name:     "sqlite_grouped_json_patch",
				driver:   sqlite.Name,
				dialect:  sqlite.NewDialect(),
				attrs:    map[string]any{"data->profile->name": "Alice"},
				wantSql:  `update "dw_nots_users" set "data" = json_patch(ifnull("data", json('{}')), json(?)) where "id" = ?`,
				wantRaw:  `update "dw_nots_users" set "data" = json_patch(ifnull("data", json('{}')), json('{"profile":{"name":"Alice"}}')) where "id" = 1`,
				wantArgs: []driver.Value{`{"profile":{"name":"Alice"}}`, int64(1)},
			},
			{
				name:     "sqlite_array_index_json_set",
				driver:   sqlite.Name,
				dialect:  sqlite.NewDialect(),
				attrs:    map[string]any{"data->profiles[0]->name": "Alice"},
				wantSql:  `update "dw_nots_users" set "data" = json_set(ifnull("data", json('{}')), '$."profiles"[0]."name"', json(?)) where "id" = ?`,
				wantRaw:  `update "dw_nots_users" set "data" = json_set(ifnull("data", json('{}')), '$."profiles"[0]."name"', json('"Alice"')) where "id" = 1`,
				wantArgs: []driver.Value{`"Alice"`, int64(1)},
			},
			{
				name:     "sqlserver_json_modify",
				driver:   sqlserver.Name,
				dialect:  sqlserver.NewDialect(),
				attrs:    map[string]any{"data->profile->name": "Alice"},
				wantSql:  `update [dw_nots_users] set [data] = json_modify([data], '$."profile"."name"', @p1) where [id] = @p2`,
				wantRaw:  `update [dw_nots_users] set [data] = json_modify([data], '$."profile"."name"', 'Alice') where [id] = 1`,
				wantArgs: []driver.Value{"Alice", int64(1)},
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, tc.dialect, tc.driver, &dwNoTsUser{})
				target := q.Where("id", 1)

				assert.Equal(t, tc.wantSql, target.ToSql().Update(tc.attrs))
				assert.Equal(t, tc.wantRaw, target.ToRawSql().Update(tc.attrs))

				_, err := target.Update(tc.attrs)
				require.NoError(t, err)
				stmt := dwLastStatement(t, rec)
				assert.Equal(t, tc.wantSql, stmt.sql)
				assert.Equal(t, tc.wantArgs, stmt.args)
			})
		}
	})
}

// TestDialectWrites_DeleteRestoreForceDeleteAndShortcuts exercises Delete (hard vs soft),
// Restore (omitting SoftDeletingScope), ForceDelete (omitting SoftDeletingScope & mounted scopes
// while preserving OnlyTrashed and WhereHas), Increment, Decrement, and Touch across all 4 dialects.
func TestDialectWrites_DeleteRestoreForceDeleteAndShortcuts(t *testing.T) {
	frozen := dwFreezeTime(t)
	tsRaw := "2026-04-01 10:20:30"

	t.Run("hard_delete_vs_soft_delete", func(t *testing.T) {
		type wantCase struct {
			hardSql string
			hardRaw string
			softSql string
			softRaw string
		}

		wants := map[string]wantCase{
			"mysql": {
				hardSql: "delete from `dw_plain_users` where `id` = ?",
				hardRaw: "delete from `dw_plain_users` where `id` = 3",
				softSql: "update `dw_users` set `deleted_at` = ?, `updated_at` = ? where `id` = ? and `dw_users`.`deleted_at` is null",
				softRaw: "update `dw_users` set `deleted_at` = '" + tsRaw + "', `updated_at` = '" + tsRaw + "' where `id` = 3 and `dw_users`.`deleted_at` is null",
			},
			"postgres": {
				hardSql: `delete from "dw_plain_users" where "id" = $1`,
				hardRaw: `delete from "dw_plain_users" where "id" = 3`,
				softSql: `update "dw_users" set "deleted_at" = $1, "updated_at" = $2 where "id" = $3 and "dw_users"."deleted_at" is null`,
				softRaw: `update "dw_users" set "deleted_at" = '` + tsRaw + `', "updated_at" = '` + tsRaw + `' where "id" = 3 and "dw_users"."deleted_at" is null`,
			},
			"sqlite": {
				hardSql: `delete from "dw_plain_users" where "id" = ?`,
				hardRaw: `delete from "dw_plain_users" where "id" = 3`,
				softSql: `update "dw_users" set "deleted_at" = ?, "updated_at" = ? where "id" = ? and "dw_users"."deleted_at" is null`,
				softRaw: `update "dw_users" set "deleted_at" = '` + tsRaw + `', "updated_at" = '` + tsRaw + `' where "id" = 3 and "dw_users"."deleted_at" is null`,
			},
			"sqlserver": {
				hardSql: "delete from [dw_plain_users] where [id] = @p1",
				hardRaw: "delete from [dw_plain_users] where [id] = 3",
				softSql: "update [dw_users] set [deleted_at] = @p1, [updated_at] = @p2 where [id] = @p3 and [dw_users].[deleted_at] is null",
				softRaw: "update [dw_users] set [deleted_at] = '" + tsRaw + "', [updated_at] = '" + tsRaw + "' where [id] = 3 and [dw_users].[deleted_at] is null",
			},
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				w := wants[spec.key]

				qHard, recHard := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwPlainUser{})
				assert.Equal(t, w.hardSql, qHard.Clone().Where("id", 3).ToSql().Delete(&dwPlainUser{}))
				assert.Equal(t, w.hardRaw, qHard.Clone().Where("id", 3).ToRawSql().Delete(&dwPlainUser{}))
				_, err := qHard.Where("id", 3).Delete(&dwPlainUser{})
				require.NoError(t, err)
				stmtHard := dwLastStatement(t, recHard)
				assert.Equal(t, w.hardSql, stmtHard.sql)
				assert.Equal(t, []driver.Value{int64(3)}, stmtHard.args)

				qSoft, recSoft := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwUser{})
				assert.Equal(t, w.softSql, qSoft.Clone().Where("id", 3).ToSql().Delete(&dwUser{}))
				assert.Equal(t, w.softRaw, qSoft.Clone().Where("id", 3).ToRawSql().Delete(&dwUser{}))
				_, err = qSoft.Where("id", 3).Delete(&dwUser{})
				require.NoError(t, err)
				stmtSoft := dwLastStatement(t, recSoft)
				assert.Equal(t, w.softSql, stmtSoft.sql)
				assert.Equal(t, []driver.Value{frozen, frozen, int64(3)}, stmtSoft.args)
			})
		}
	})

	t.Run("restore_omits_soft_deleting_scope", func(t *testing.T) {
		wants := map[string]string{
			"mysql":     "update `dw_users` set `deleted_at` = ?, `updated_at` = ? where `id` = ? and `avatar` = ?",
			"postgres":  `update "dw_users" set "deleted_at" = $1, "updated_at" = $2 where "id" = $3 and "avatar" = $4`,
			"sqlite":    `update "dw_users" set "deleted_at" = ?, "updated_at" = ? where "id" = ? and "avatar" = ?`,
			"sqlserver": "update [dw_users] set [deleted_at] = @p1, [updated_at] = @p2 where [id] = @p3 and [avatar] = @p4",
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwUser{})
				scoped := q.ApplyScope("avatar", func(sc contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sc.Where("avatar", "kept")
				}).Where("id", 9)

				_, err := scoped.Restore(&dwUser{})
				require.NoError(t, err)
				stmt := dwLastStatement(t, rec)
				assert.Equal(t, wants[spec.key], stmt.sql)
				assert.NotContains(t, stmt.sql, "deleted_at` is null")
				assert.NotContains(t, stmt.sql, `"deleted_at" is null`)
				assert.NotContains(t, stmt.sql, "[deleted_at] is null")
				assert.Equal(t, []driver.Value{nil, frozen, int64(9), "kept"}, stmt.args)
			})
		}
	})

	t.Run("force_delete_omits_scopes_and_preserves_only_trashed_and_where_has", func(t *testing.T) {
		type wantCase struct {
			scopedSql        string
			scopedRaw        string
			onlyTrashedWhere string
			onlyTrashedRaw   string
		}

		wants := map[string]wantCase{
			"mysql": {
				scopedSql:        "delete from `dw_users` where `id` = ?",
				scopedRaw:        "delete from `dw_users` where `id` = 4",
				onlyTrashedWhere: "delete from `dw_users` where `dw_users`.`deleted_at` is not null and exists (select * from `dw_posts` where `dw_users`.`id` = `dw_posts`.`user_id` and `title` = ?)",
				onlyTrashedRaw:   "delete from `dw_users` where `dw_users`.`deleted_at` is not null and exists (select * from `dw_posts` where `dw_users`.`id` = `dw_posts`.`user_id` and `title` = 'stale')",
			},
			"postgres": {
				scopedSql:        `delete from "dw_users" where "id" = $1`,
				scopedRaw:        `delete from "dw_users" where "id" = 4`,
				onlyTrashedWhere: `delete from "dw_users" where "dw_users"."deleted_at" is not null and exists (select * from "dw_posts" where "dw_users"."id" = "dw_posts"."user_id" and "title" = $1)`,
				onlyTrashedRaw:   `delete from "dw_users" where "dw_users"."deleted_at" is not null and exists (select * from "dw_posts" where "dw_users"."id" = "dw_posts"."user_id" and "title" = 'stale')`,
			},
			"sqlite": {
				scopedSql:        `delete from "dw_users" where "id" = ?`,
				scopedRaw:        `delete from "dw_users" where "id" = 4`,
				onlyTrashedWhere: `delete from "dw_users" where "dw_users"."deleted_at" is not null and exists (select * from "dw_posts" where "dw_users"."id" = "dw_posts"."user_id" and "title" = ?)`,
				onlyTrashedRaw:   `delete from "dw_users" where "dw_users"."deleted_at" is not null and exists (select * from "dw_posts" where "dw_users"."id" = "dw_posts"."user_id" and "title" = 'stale')`,
			},
			"sqlserver": {
				scopedSql:        "delete from [dw_users] where [id] = @p1",
				scopedRaw:        "delete from [dw_users] where [id] = 4",
				onlyTrashedWhere: "delete from [dw_users] where [dw_users].[deleted_at] is not null and exists (select * from [dw_posts] where [dw_users].[id] = [dw_posts].[user_id] and [title] = @p1)",
				onlyTrashedRaw:   "delete from [dw_users] where [dw_users].[deleted_at] is not null and exists (select * from [dw_posts] where [dw_users].[id] = [dw_posts].[user_id] and [title] = 'stale')",
			},
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				w := wants[spec.key]
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwUser{})

				scoped := dwApplyGlobalScopes(q.Clone()).Where("id", 4)
				assert.Equal(t, w.scopedSql, scoped.ToSql().ForceDelete(&dwUser{}))
				assert.Equal(t, w.scopedRaw, scoped.ToRawSql().ForceDelete(&dwUser{}))

				_, err := scoped.ForceDelete(&dwUser{})
				require.NoError(t, err)
				stmtScoped := dwLastStatement(t, rec)
				assert.Equal(t, w.scopedSql, stmtScoped.sql)
				assert.Equal(t, []driver.Value{int64(4)}, stmtScoped.args)

				trashedWithPosts := dwApplyGlobalScopes(q.Clone()).
					OnlyTrashed().
					WhereHas("Posts", contractsorm.Rel[dwPost](func(sub contractsorm.Query[dwPost]) contractsorm.Query[dwPost] {
						return sub.Where("title", "stale")
					}))
				assert.Equal(t, w.onlyTrashedWhere, trashedWithPosts.ToSql().ForceDelete(&dwUser{}))
				assert.Equal(t, w.onlyTrashedRaw, trashedWithPosts.ToRawSql().ForceDelete(&dwUser{}))

				_, err = trashedWithPosts.ForceDelete(&dwUser{})
				require.NoError(t, err)
				stmtTrashed := dwLastStatement(t, rec)
				assert.Equal(t, w.onlyTrashedWhere, stmtTrashed.sql)
				assert.Equal(t, []driver.Value{"stale"}, stmtTrashed.args)
			})
		}
	})

	t.Run("increment_decrement_and_touch", func(t *testing.T) {
		type wantCase struct {
			incSql   string
			decSql   string
			touchSql string
		}

		wants := map[string]wantCase{
			"mysql": {
				incSql:   "update `dw_users` set `name` = ?, `score` = `score` + 5, `updated_at` = ? where `id` = ? and `dw_users`.`deleted_at` is null",
				decSql:   "update `dw_users` set `score` = `score` - 2, `updated_at` = ? where `id` = ? and `dw_users`.`deleted_at` is null",
				touchSql: "update `dw_users` set `updated_at` = ? where `id` = ? and `dw_users`.`deleted_at` is null",
			},
			"postgres": {
				incSql:   `update "dw_users" set "name" = $1, "score" = "score" + 5, "updated_at" = $2 where "id" = $3 and "dw_users"."deleted_at" is null`,
				decSql:   `update "dw_users" set "score" = "score" - 2, "updated_at" = $1 where "id" = $2 and "dw_users"."deleted_at" is null`,
				touchSql: `update "dw_users" set "updated_at" = $1 where "id" = $2 and "dw_users"."deleted_at" is null`,
			},
			"sqlite": {
				incSql:   `update "dw_users" set "name" = ?, "score" = "score" + 5, "updated_at" = ? where "id" = ? and "dw_users"."deleted_at" is null`,
				decSql:   `update "dw_users" set "score" = "score" - 2, "updated_at" = ? where "id" = ? and "dw_users"."deleted_at" is null`,
				touchSql: `update "dw_users" set "updated_at" = ? where "id" = ? and "dw_users"."deleted_at" is null`,
			},
			"sqlserver": {
				incSql:   "update [dw_users] set [name] = @p1, [score] = [score] + 5, [updated_at] = @p2 where [id] = @p3 and [dw_users].[deleted_at] is null",
				decSql:   "update [dw_users] set [score] = [score] - 2, [updated_at] = @p1 where [id] = @p2 and [dw_users].[deleted_at] is null",
				touchSql: "update [dw_users] set [updated_at] = @p1 where [id] = @p2 and [dw_users].[deleted_at] is null",
			},
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				w := wants[spec.key]
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwUser{})

				_, err := q.Clone().Where("id", 7).Increment("score", 5, map[string]any{"name": "vip"})
				require.NoError(t, err)
				stmtInc := dwLastStatement(t, rec)
				assert.Equal(t, w.incSql, stmtInc.sql)
				assert.Equal(t, []driver.Value{"vip", frozen, int64(7)}, stmtInc.args)

				_, err = q.Clone().Where("id", 7).Decrement("score", 2)
				require.NoError(t, err)
				stmtDec := dwLastStatement(t, rec)
				assert.Equal(t, w.decSql, stmtDec.sql)
				assert.Equal(t, []driver.Value{frozen, int64(7)}, stmtDec.args)

				_, err = q.Clone().Where("id", 7).Touch()
				require.NoError(t, err)
				stmtTouch := dwLastStatement(t, rec)
				assert.Equal(t, w.touchSql, stmtTouch.sql)
				assert.Equal(t, []driver.Value{frozen, int64(7)}, stmtTouch.args)
			})
		}
	})
}

// TestDialectWrites_UpsertMatrix verifies Upsert SQL compilation + rebound placeholders across
// MySQL, Postgres, SQLite, and SQL Server, including auto-timestamp handling (stamping created_at
// and updated_at while excluding created_at from updates) and exclusion of auto-generated HasUuids
// primary keys from default conflict update columns.
func TestDialectWrites_UpsertMatrix(t *testing.T) {
	frozen := dwFreezeTime(t)

	t.Run("timestamped_upsert_across_4_dialects", func(t *testing.T) {
		wants := map[string]string{
			"mysql": "insert into `dw_plain_users` (`created_at`, `email`, `name`, `score`, `updated_at`) values (?, ?, ?, ?, ?), (?, ?, ?, ?, ?) " +
				"on duplicate key update `email` = values(`email`), `name` = values(`name`), `score` = values(`score`), `updated_at` = values(`updated_at`)",
			"postgres": `insert into "dw_plain_users" ("created_at", "email", "name", "score", "updated_at") values ($1, $2, $3, $4, $5), ($6, $7, $8, $9, $10) ` +
				`on conflict ("email") do update set "email" = "excluded"."email", "name" = "excluded"."name", "score" = "excluded"."score", "updated_at" = "excluded"."updated_at"`,
			"sqlite": `insert into "dw_plain_users" ("created_at", "email", "name", "score", "updated_at") values (?, ?, ?, ?, ?), (?, ?, ?, ?, ?) ` +
				`on conflict ("email") do update set "email" = "excluded"."email", "name" = "excluded"."name", "score" = "excluded"."score", "updated_at" = "excluded"."updated_at"`,
			"sqlserver": "merge [dw_plain_users] using (values (@p1, @p2, @p3, @p4, @p5), (@p6, @p7, @p8, @p9, @p10)) [laravel_source] ([created_at], [email], [name], [score], [updated_at]) " +
				"on [laravel_source].[email] = [dw_plain_users].[email] " +
				"when matched then update set [email] = [laravel_source].[email], [name] = [laravel_source].[name], [score] = [laravel_source].[score], [updated_at] = [laravel_source].[updated_at] " +
				"when not matched then insert ([created_at], [email], [name], [score], [updated_at]) values ([created_at], [email], [name], [score], [updated_at]);",
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwPlainUser{})
				rows := []map[string]any{
					{"email": "a@x.com", "name": "Alice", "score": 10},
					{"email": "b@x.com", "name": "Bob", "score": 20},
				}

				_, err := q.Upsert(rows, []string{"email"})
				require.NoError(t, err)

				stmt := dwLastStatement(t, rec)
				assert.Equal(t, wants[spec.key], stmt.sql)
				assert.Equal(t, []driver.Value{
					frozen, "a@x.com", "Alice", int64(10), frozen,
					frozen, "b@x.com", "Bob", int64(20), frozen,
				}, stmt.args)
			})
		}
	})

	t.Run("has_uuids_pk_excluded_from_default_update_columns", func(t *testing.T) {
		const uuid1 = "0195f000-0000-7000-8000-000000000101"

		wants := map[string]string{
			"mysql": "insert into `dw_uuid_entities` (`created_at`, `email`, `id`, `name`, `updated_at`) values (?, ?, ?, ?, ?) " +
				"on duplicate key update `email` = values(`email`), `name` = values(`name`), `updated_at` = values(`updated_at`)",
			"postgres": `insert into "dw_uuid_entities" ("created_at", "email", "id", "name", "updated_at") values ($1, $2, $3, $4, $5) ` +
				`on conflict ("email") do update set "email" = "excluded"."email", "name" = "excluded"."name", "updated_at" = "excluded"."updated_at"`,
			"sqlite": `insert into "dw_uuid_entities" ("created_at", "email", "id", "name", "updated_at") values (?, ?, ?, ?, ?) ` +
				`on conflict ("email") do update set "email" = "excluded"."email", "name" = "excluded"."name", "updated_at" = "excluded"."updated_at"`,
			"sqlserver": "merge [dw_uuid_entities] using (values (@p1, @p2, @p3, @p4, @p5)) [laravel_source] ([created_at], [email], [id], [name], [updated_at]) " +
				"on [laravel_source].[email] = [dw_uuid_entities].[email] " +
				"when matched then update set [email] = [laravel_source].[email], [name] = [laravel_source].[name], [updated_at] = [laravel_source].[updated_at] " +
				"when not matched then insert ([created_at], [email], [id], [name], [updated_at]) values ([created_at], [email], [id], [name], [updated_at]);",
		}

		for _, spec := range dwAllDialects() {
			t.Run(spec.key, func(t *testing.T) {
				t.Cleanup(str.CreateUuidsNormally)
				str.CreateUuidsUsingSequence([]string{uuid1})

				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwUuidEntity{})
				_, err := q.Upsert([]map[string]any{
					{"email": "uuid@x.com", "name": "KeepExistingID"},
				}, []string{"email"})
				require.NoError(t, err)

				stmt := dwLastStatement(t, rec)
				assert.Equal(t, wants[spec.key], stmt.sql)
				assert.Equal(t, []driver.Value{frozen, "uuid@x.com", uuid1, "KeepExistingID", frozen}, stmt.args)
			})
		}
	})
}

// TestDialectWrites_BelongsToManyPivotWrites verifies BelongsToMany pivot writes (Attach,
// AttachWithPivot, Sync, Detach, UpdateExistingPivot) final compiled SQL and rebound execution
// args across all 4 real external dialects via newRecordingDialectQuery.
func TestDialectWrites_BelongsToManyPivotWrites(t *testing.T) {
	type pivotWant struct {
		attachSql      string
		attachPivotSql string
		syncSelectSql  string
		syncDeleteSql  string
		syncInsertSql  string
		detachIdsSql   string
		detachAllSql   string
		updatePivotSql string
	}

	wants := map[string]pivotWant{
		"mysql": {
			attachSql:      "insert into `dw_role_user` (`role_id`, `user_id`) values (?, ?), (?, ?)",
			attachPivotSql: "insert into `dw_role_user` (`note`, `role_id`, `user_id`) values (?, ?, ?), (?, ?, ?)",
			syncSelectSql:  "select * from `dw_role_user` where `dw_role_user`.`user_id` = ?",
			syncDeleteSql:  "delete from `dw_role_user` where `dw_role_user`.`user_id` = ? and `dw_role_user`.`role_id` in (?)",
			syncInsertSql:  "insert into `dw_role_user` (`role_id`, `user_id`) values (?, ?)",
			detachIdsSql:   "delete from `dw_role_user` where `dw_role_user`.`user_id` = ? and `dw_role_user`.`role_id` in (?, ?)",
			detachAllSql:   "delete from `dw_role_user` where `dw_role_user`.`user_id` = ?",
			updatePivotSql: "update `dw_role_user` set `note` = ? where `dw_role_user`.`user_id` = ? and `dw_role_user`.`role_id` in (?)",
		},
		"postgres": {
			attachSql:      `insert into "dw_role_user" ("role_id", "user_id") values ($1, $2), ($3, $4)`,
			attachPivotSql: `insert into "dw_role_user" ("note", "role_id", "user_id") values ($1, $2, $3), ($4, $5, $6)`,
			syncSelectSql:  `select * from "dw_role_user" where "dw_role_user"."user_id" = $1`,
			syncDeleteSql:  `delete from "dw_role_user" where "dw_role_user"."user_id" = $1 and "dw_role_user"."role_id" in ($2)`,
			syncInsertSql:  `insert into "dw_role_user" ("role_id", "user_id") values ($1, $2)`,
			detachIdsSql:   `delete from "dw_role_user" where "dw_role_user"."user_id" = $1 and "dw_role_user"."role_id" in ($2, $3)`,
			detachAllSql:   `delete from "dw_role_user" where "dw_role_user"."user_id" = $1`,
			updatePivotSql: `update "dw_role_user" set "note" = $1 where "dw_role_user"."user_id" = $2 and "dw_role_user"."role_id" in ($3)`,
		},
		"sqlite": {
			attachSql:      `insert into "dw_role_user" ("role_id", "user_id") values (?, ?), (?, ?)`,
			attachPivotSql: `insert into "dw_role_user" ("note", "role_id", "user_id") values (?, ?, ?), (?, ?, ?)`,
			syncSelectSql:  `select * from "dw_role_user" where "dw_role_user"."user_id" = ?`,
			syncDeleteSql:  `delete from "dw_role_user" where "dw_role_user"."user_id" = ? and "dw_role_user"."role_id" in (?)`,
			syncInsertSql:  `insert into "dw_role_user" ("role_id", "user_id") values (?, ?)`,
			detachIdsSql:   `delete from "dw_role_user" where "dw_role_user"."user_id" = ? and "dw_role_user"."role_id" in (?, ?)`,
			detachAllSql:   `delete from "dw_role_user" where "dw_role_user"."user_id" = ?`,
			updatePivotSql: `update "dw_role_user" set "note" = ? where "dw_role_user"."user_id" = ? and "dw_role_user"."role_id" in (?)`,
		},
		"sqlserver": {
			attachSql:      "insert into [dw_role_user] ([role_id], [user_id]) values (@p1, @p2), (@p3, @p4)",
			attachPivotSql: "insert into [dw_role_user] ([note], [role_id], [user_id]) values (@p1, @p2, @p3), (@p4, @p5, @p6)",
			syncSelectSql:  "select * from [dw_role_user] where [dw_role_user].[user_id] = @p1",
			syncDeleteSql:  "delete from [dw_role_user] where [dw_role_user].[user_id] = @p1 and [dw_role_user].[role_id] in (@p2)",
			syncInsertSql:  "insert into [dw_role_user] ([role_id], [user_id]) values (@p1, @p2)",
			detachIdsSql:   "delete from [dw_role_user] where [dw_role_user].[user_id] = @p1 and [dw_role_user].[role_id] in (@p2, @p3)",
			detachAllSql:   "delete from [dw_role_user] where [dw_role_user].[user_id] = @p1",
			updatePivotSql: "update [dw_role_user] set [note] = @p1 where [dw_role_user].[user_id] = @p2 and [dw_role_user].[role_id] in (@p3)",
		},
	}

	parent := &dwNoTsUser{ID: 7, Name: "Owner"}

	for _, spec := range dwAllDialects() {
		t.Run(spec.key, func(t *testing.T) {
			w := wants[spec.key]

			t.Run("attach", func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwNoTsUser{})
				rel := contractsorm.NewTx(q).BelongsToMany[dwRole](parent, "Roles")

				require.NoError(t, rel.Attach([]any{10, 20}))
				stmts := dwStatements(rec)
				require.Len(t, stmts, 1)
				assert.Equal(t, w.attachSql, stmts[0].sql)
				assert.Equal(t, []driver.Value{int64(10), int64(7), int64(20), int64(7)}, stmts[0].args)
			})

			t.Run("attach_with_pivot", func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwNoTsUser{})
				rel := contractsorm.NewTx(q).BelongsToMany[dwRole](parent, "Roles")

				require.NoError(t, rel.AttachWithPivot(map[any]map[string]any{
					20: {"note": "editor"},
					10: {"note": "admin"},
				}))
				stmts := dwStatements(rec)
				require.Len(t, stmts, 1)
				assert.Equal(t, w.attachPivotSql, stmts[0].sql)
				assert.Equal(t, []driver.Value{
					"admin", int64(10), int64(7),
					"editor", int64(20), int64(7),
				}, stmts[0].args)
			})

			t.Run("sync", func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwNoTsUser{})
				rec.returnRows("select * from", []string{"user_id", "role_id"},
					[]driver.Value{int64(7), int64(10)},
					[]driver.Value{int64(7), int64(20)},
				)
				rel := contractsorm.NewTx(q).BelongsToMany[dwRole](parent, "Roles")

				res, err := rel.Sync([]any{20, 30})
				require.NoError(t, err)
				assert.Equal(t, []any{uint(30)}, res.Attached)
				assert.Equal(t, []any{uint(10)}, res.Detached)

				stmts := dwStatements(rec)
				require.Len(t, stmts, 3)
				assert.Equal(t, w.syncSelectSql, stmts[0].sql)
				assert.Equal(t, []driver.Value{int64(7)}, stmts[0].args)
				assert.Equal(t, w.syncDeleteSql, stmts[1].sql)
				assert.Equal(t, []driver.Value{int64(7), int64(10)}, stmts[1].args)
				assert.Equal(t, w.syncInsertSql, stmts[2].sql)
				assert.Equal(t, []driver.Value{int64(30), int64(7)}, stmts[2].args)
			})

			t.Run("detach_ids_and_all", func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwNoTsUser{})
				rel := contractsorm.NewTx(q).BelongsToMany[dwRole](parent, "Roles")

				_, err := rel.Detach(10, 20)
				require.NoError(t, err)
				_, err = rel.Detach()
				require.NoError(t, err)

				stmts := dwStatements(rec)
				require.Len(t, stmts, 2)
				assert.Equal(t, w.detachIdsSql, stmts[0].sql)
				assert.Equal(t, []driver.Value{int64(7), int64(10), int64(20)}, stmts[0].args)
				assert.Equal(t, w.detachAllSql, stmts[1].sql)
				assert.Equal(t, []driver.Value{int64(7)}, stmts[1].args)
			})

			t.Run("update_existing_pivot", func(t *testing.T) {
				q, rec := newRecordingDialectQuery(t, spec.dialect(), spec.driver, &dwNoTsUser{})
				rel := contractsorm.NewTx(q).BelongsToMany[dwRole](parent, "Roles")

				_, err := rel.UpdateExistingPivot(10, map[string]any{"note": "lead"})
				require.NoError(t, err)

				stmts := dwStatements(rec)
				require.Len(t, stmts, 1)
				assert.Equal(t, w.updatePivotSql, stmts[0].sql)
				assert.Equal(t, []driver.Value{"lead", int64(7), int64(10)}, stmts[0].args)
			})
		})
	}

	// Ensure databasegorm package reference stays exercised for NewToSql parity checks.
	_ = databasegorm.NewToSql
}
