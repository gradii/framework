package eloquent_where

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databasegorm "github.com/gradii/framework/database/gorm"
	databasequery "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/errors"
)

// This file ports Laravel's tests/Integration/Database/EloquentWhereTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, in corpus order, named
// TestEloquentWhere_<method without the test prefix>, running against a real sqlite database.
//
// # Mapping notes
//
//   - Eloquent's $model->is($other) compares class, table, connection, and primary key; Go models
//     are concrete typed structs bound to the harness sqlite connection, so equality on the full
//     hydrated row (and non-zero primary key) asserts the same identity plus every stored column.
//   - Eloquent convenience composites whose Go contract form is the underlying two-call builder
//     chain follow the builder port's convention (see TestBuilder_FindSoleMethod in
//     tests/database/orm_relation/builder/laravel_port_builder_test.go):
//       * firstWhere(...)            -> Where(...).First(&dest) / OrWhere(...).First(&dest)
//       * soleValue('name')          -> Select("name").Sole(&dest)
//       * chunkMap(cb, 1)            -> Chunk(1, &page, ...) collecting the mapped slice
//       * whereIntegerInRaw / NotIn  -> ob.GetQuery().WhereIntegerInRaw / WhereIntegerNotInRaw
//                                       followed by ob.Get(&users) (mirroring Eloquent\Builder's
//                                       __call passthru onto its inner Query\Builder)

// --- model & schema ----------------------------------------------------------

// eloquentWhereUser ports Illuminate\Tests\Integration\Database\UserWhereTest (`$timestamps = false`).
type eloquentWhereUser struct {
	ID      uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name    string `gorm:"column:name" db:"name"`
	Email   string `gorm:"column:email" db:"email"`
	Address string `gorm:"column:address" db:"address"`
}

func (eloquentWhereUser) TableName() string { return "users" }

// eloquentWhereSchema mirrors EloquentWhereTest::afterRefreshingDatabase().
func eloquentWhereSchema(t *testing.T, query contractsorm.Query) {
	t.Helper()

	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement, name varchar not null, email varchar not null, address varchar not null)`,
	)
}

func eloquentWhereCreateUser(t *testing.T, query contractsorm.Query, name, email, address string) eloquentWhereUser {
	t.Helper()

	user := eloquentWhereUser{
		Name:    name,
		Email:   email,
		Address: address,
	}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))
	require.NotZero(t, user.ID)

	return user
}

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentWhere_WhereAndWhereOrBehavior(t *testing.T) {
	query := newRelationQuery(t)
	eloquentWhereSchema(t, query)

	firstUser := eloquentWhereCreateUser(t, query, "test-name", "test-email", "test-address")
	secondUser := eloquentWhereCreateUser(t, query, "test-name1", "test-email1", "test-address1")

	var got eloquentWhereUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", "=", firstUser.Name).First(&got))
	assert.Equal(t, firstUser, got)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", firstUser.Name).First(&got))
	assert.Equal(t, firstUser, got)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", firstUser.Name).Where("email", firstUser.Email).First(&got))
	assert.Equal(t, firstUser, got)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", firstUser.Name).Where("email", secondUser.Email).First(&got))
	assert.Zero(t, got.ID)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", "wrong-name").OrWhere("email", secondUser.Email).First(&got))
	assert.Equal(t, secondUser, got)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where(map[string]any{"name": "test-name", "email": "test-email"}).First(&got))
	assert.Equal(t, firstUser, got)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where(map[string]any{"name": "test-name", "email": "test-email1"}).First(&got))
	assert.Zero(t, got.ID)

	// Laravel: UserWhereTest::where(['name' => 'wrong-name', 'email' => 'test-email1'], null, null, 'or')->first()
	// passes boolean 'or' into addArrayOfWheres, which is OrWhere(map[string]any{...}).
	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		OrWhere(map[string]any{"name": "wrong-name", "email": "test-email1"}).First(&got))
	assert.Equal(t, secondUser, got)

	count, err := cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where(map[string]any{"name": "test-name", "email": "test-email1"}).
		OrWhere(map[string]any{"name": "test-name1", "address": "wrong-address"}).
		Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), count)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where(map[string]any{"name": "test-name", "email": "test-email1"}).
		OrWhere(map[string]any{"name": "test-name1", "address": "wrong-address"}).
		First(&got))
	assert.Equal(t, secondUser, got)
}

func TestEloquentWhere_WhereNot(t *testing.T) {
	query := newRelationQuery(t)
	eloquentWhereSchema(t, query)

	firstUser := eloquentWhereCreateUser(t, query, "test-name", "test-email", "test-address")
	secondUser := eloquentWhereCreateUser(t, query, "test-name1", "test-email1", "test-address1")

	var got eloquentWhereUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		WhereNot(func(q contractsorm.Query) contractsorm.Query {
			return q.Where("name", "=", firstUser.Name)
		}).First(&got))
	assert.Equal(t, secondUser, got)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", firstUser.Name).
		WhereNot(func(q contractsorm.Query) contractsorm.Query {
			return q.Where("email", secondUser.Email)
		}).First(&got))
	assert.Equal(t, firstUser, got)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", "wrong-name").
		OrWhereNot(func(q contractsorm.Query) contractsorm.Query {
			return q.Where("email", firstUser.Email)
		}).First(&got))
	assert.Equal(t, secondUser, got)
}

func TestEloquentWhere_WhereIn(t *testing.T) {
	query := newRelationQuery(t)
	eloquentWhereSchema(t, query)

	user1 := eloquentWhereCreateUser(t, query, "test-name1", "test-email1", "test-address1")
	user2 := eloquentWhereCreateUser(t, query, "test-name2", "test-email2", "test-address2")
	_ = eloquentWhereCreateUser(t, query, "test-name2", "test-email3", "test-address3")

	var got eloquentWhereUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		WhereIn("id", []int{2}).First(&got))
	assert.Equal(t, user2, got)

	var users []eloquentWhereUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		WhereIn("id", []int{1, 2, 22}).Get(&users))
	require.Len(t, users, 2)
	assert.Equal(t, user1, users[0])
	assert.Equal(t, user2, users[1])

	users = nil
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		WhereIn("email", []string{"test-email1", "test-email2"}).Get(&users))
	require.Len(t, users, 2)
	assert.Equal(t, user1, users[0])
	assert.Equal(t, user2, users[1])

	users = nil
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		WhereIn("id", []int{1}).
		OrWhereIn("email", []string{"test-email1", "test-email2"}).
		Get(&users))
	require.Len(t, users, 2)
	assert.Equal(t, user1, users[0])
	assert.Equal(t, user2, users[1])
}

func TestEloquentWhere_WhereInCanAcceptQueryable(t *testing.T) {
	query := newRelationQuery(t)
	eloquentWhereSchema(t, query)

	_ = eloquentWhereCreateUser(t, query, "test-name1", "test-email1", "test-address1")
	user2 := eloquentWhereCreateUser(t, query, "test-name2", "test-email2", "test-address2")
	user3 := eloquentWhereCreateUser(t, query, "test-name2", "test-email3", "test-address3")

	// 1. Eloquent\Builder subquery instance.
	subEloquent := cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).Select("name").Where("id", ">", 1)
	var users []eloquentWhereUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		WhereIn("name", subEloquent).Get(&users))
	require.Len(t, users, 2)
	assert.Equal(t, user2, users[0])
	assert.Equal(t, user3, users[1])

	// 2. Query\Builder closure (`function (Builder $query) { $query->select('name')->where('id', '>', 1); }`).
	users = nil
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		WhereIn("name", func(sub *databasequery.Builder) *databasequery.Builder {
			return sub.Select("name").Where("id", ">", 1)
		}).Get(&users))
	require.Len(t, users, 2)
	assert.Equal(t, user2, users[0])
	assert.Equal(t, user3, users[1])

	// 3. DB::table('users')->select('name')->where('id', '=', 1) passed to whereNotIn.
	ob := cloneRelationQuery(t, query).(*databasegorm.OrmBuilder)
	subTable := databasequery.NewBuilder(ob.GetQuery().Grammar()).From("users", "").Select("name").Where("id", "=", 1)
	users = nil
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		WhereNotIn("name", subTable).Get(&users))
	require.Len(t, users, 2)
	assert.Equal(t, user2, users[0])
	assert.Equal(t, user3, users[1])
}

func TestEloquentWhere_WhereIntegerInRaw(t *testing.T) {
	query := newRelationQuery(t)
	eloquentWhereSchema(t, query)

	user1 := eloquentWhereCreateUser(t, query, "test-name1", "test-email1", "test-address1")
	user2 := eloquentWhereCreateUser(t, query, "test-name2", "test-email2", "test-address2")
	user3 := eloquentWhereCreateUser(t, query, "test-name2", "test-email3", "test-address3")

	// Eloquent forwards whereIntegerInRaw / whereIntegerNotInRaw onto its underlying Query\Builder
	// via __call; in Go that inner builder is accessed explicitly via GetQuery().
	q1 := cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).(*databasegorm.OrmBuilder)
	q1.GetQuery().WhereIntegerInRaw("id", []any{1, 2, 5}, core.BooleanAnd, false)
	var users []eloquentWhereUser
	assert.Equal(t, `select * from "users" where "id" in (1, 2, 5)`, q1.ToSql().Get(&users))
	require.NoError(t, q1.Get(&users))
	require.Len(t, users, 2)
	assert.Equal(t, user1, users[0])
	assert.Equal(t, user2, users[1])

	q2 := cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).(*databasegorm.OrmBuilder)
	q2.GetQuery().WhereIntegerNotInRaw("id", []any{2}, core.BooleanAnd)
	users = nil
	assert.Equal(t, `select * from "users" where "id" not in (2)`, q2.ToSql().Get(&users))
	require.NoError(t, q2.Get(&users))
	require.Len(t, users, 2)
	assert.Equal(t, user1, users[0])
	assert.Equal(t, user3, users[1])

	q3 := cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).(*databasegorm.OrmBuilder)
	q3.GetQuery().WhereIntegerInRaw("id", []any{"1", "2"}, core.BooleanAnd, false)
	users = nil
	assert.Equal(t, `select * from "users" where "id" in (1, 2)`, q3.ToSql().Get(&users))
	require.NoError(t, q3.Get(&users))
	require.Len(t, users, 2)
	assert.Equal(t, user1, users[0])
	assert.Equal(t, user2, users[1])
}

func TestEloquentWhere_FirstWhere(t *testing.T) {
	query := newRelationQuery(t)
	eloquentWhereSchema(t, query)

	firstUser := eloquentWhereCreateUser(t, query, "test-name", "test-email", "test-address")
	secondUser := eloquentWhereCreateUser(t, query, "test-name1", "test-email1", "test-address1")

	// Laravel's Builder::firstWhere(...) is `$this->where(...)->first()`; the Go contract expresses
	// it as the two-call Where/OrWhere + First chain.
	var got eloquentWhereUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", "=", firstUser.Name).First(&got))
	assert.Equal(t, firstUser, got)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", firstUser.Name).First(&got))
	assert.Equal(t, firstUser, got)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", firstUser.Name).Where("email", firstUser.Email).First(&got))
	assert.Equal(t, firstUser, got)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", firstUser.Name).Where("email", secondUser.Email).First(&got))
	assert.Zero(t, got.ID)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where(map[string]any{"name": "test-name", "email": "test-email"}).First(&got))
	assert.Equal(t, firstUser, got)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where(map[string]any{"name": "test-name", "email": "test-email1"}).First(&got))
	assert.Zero(t, got.ID)

	got = eloquentWhereUser{}
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		OrWhere(map[string]any{"name": "wrong-name", "email": "test-email1"}).First(&got))
	assert.Equal(t, secondUser, got)
}

func TestEloquentWhere_Sole(t *testing.T) {
	query := newRelationQuery(t)
	eloquentWhereSchema(t, query)

	expected := eloquentWhereCreateUser(t, query, "test-name", "test-email", "test-address")

	var got eloquentWhereUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", "test-name").Sole(&got))
	assert.Equal(t, expected, got)
}

func TestEloquentWhere_SoleFailsForMultipleRecords(t *testing.T) {
	query := newRelationQuery(t)
	eloquentWhereSchema(t, query)

	_ = eloquentWhereCreateUser(t, query, "test-name", "test-email", "test-address")
	_ = eloquentWhereCreateUser(t, query, "test-name", "other-email", "other-address")

	var got eloquentWhereUser
	err := cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", "test-name").Sole(&got)
	require.Error(t, err)
	assert.ErrorIs(t, err, errors.OrmMultipleRecordsFound)
	assert.EqualError(t, err, errors.OrmMultipleRecordsFound.Args(2).Error())
}

func TestEloquentWhere_SoleFailsIfNoRecords(t *testing.T) {
	query := newRelationQuery(t)
	eloquentWhereSchema(t, query)

	// Laravel catches ModelNotFoundException and inspects getModel(); in Go Sole reports the
	// errors.OrmRecordNotFound sentinel when zero rows match (matching TestBuilder_FindSoleMethod).
	var got eloquentWhereUser
	err := cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", "test-name").Sole(&got)
	require.Error(t, err)
	assert.ErrorIs(t, err, errors.OrmRecordNotFound)
}

func TestEloquentWhere_SoleValue(t *testing.T) {
	query := newRelationQuery(t)
	eloquentWhereSchema(t, query)

	_ = eloquentWhereCreateUser(t, query, "test-name", "test-email", "test-address")

	// Laravel's Builder::soleValue('name') is `$this->sole(['name'])->name`; the Go chain is
	// Select("name").Sole(&got).
	var got eloquentWhereUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&eloquentWhereUser{}).
		Where("name", "test-name").Select("name").Sole(&got))
	assert.Equal(t, "test-name", got.Name)
}

func TestEloquentWhere_ChunkMap(t *testing.T) {
	query := newRelationQuery(t)
	eloquentWhereSchema(t, query)

	_ = eloquentWhereCreateUser(t, query, "first-name", "first-email", "first-address")
	_ = eloquentWhereCreateUser(t, query, "second-name", "second-email", "second-address")

	ctx := databasedb.EnableQueryLog(context.Background())
	withContext, ok := cloneRelationQuery(t, query).(contractsorm.QueryWithContext)
	require.True(t, ok, "the ORM query must support WithContext")

	// Laravel's BuildsQueries::chunkMap($cb, 1) walks $this->chunk(1, ...) and pushes $cb($user)
	// onto the result list, issuing 3 offset/limit page queries (2 rows + 1 empty terminator page).
	var results []string
	var page []eloquentWhereUser
	require.NoError(t, withContext.WithContext(ctx).Model(&eloquentWhereUser{}).
		OrderBy("id").
		Chunk(1, &page, func(_ int) error {
			for _, user := range page {
				results = append(results, user.Name)
			}
			return nil
		}))

	require.Len(t, results, 2)
	assert.Equal(t, "first-name", results[0])
	assert.Equal(t, "second-name", results[1])
	assert.Len(t, databasedb.GetQueryLog(ctx), 3)
}
