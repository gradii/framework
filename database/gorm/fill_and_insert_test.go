package gorm

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdatabase "github.com/gradii/framework/contracts/database"
	databaseorm "github.com/gradii/framework/database/orm"
	databasetypes "github.com/gradii/framework/database/types"
	"github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
	"github.com/gradii/framework/support/str"
)

type fiRole int

const (
	fiRoleUser  fiRole = 1
	fiRoleAdmin fiRole = 3
)

type fiUser struct {
	ID        uint64           `gorm:"column:id;primaryKey;autoIncrement"`
	Email     string           `gorm:"column:email"`
	Birthday  *carbon.DateTime `gorm:"column:birthday"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`
}

func (fiUser) TableName() string { return "fi_users" }

type fiUuidModel struct {
	databaseorm.HasUuids
	databaseorm.Timestamps

	ID   int64  `gorm:"column:id;primaryKey;autoIncrement"`
	UUID string `gorm:"column:uuid"`
	Name string `gorm:"column:name"`
	Role fiRole `gorm:"column:role"`
}

func (fiUuidModel) TableName() string    { return "fi_uuid_users" }
func (fiUuidModel) UsesTimestamps() bool { return false }
func (fiUuidModel) UniqueIds() []string  { return []string{"uuid"} }
func (fiUuidModel) DefaultAttributes() map[string]any {
	return map[string]any{"role": fiRoleUser}
}

type fiPrimaryUlidModel struct {
	databaseorm.HasUlids
	databaseorm.Timestamps

	ID   string `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
}

func (fiPrimaryUlidModel) TableName() string    { return "fi_ulid_items" }
func (fiPrimaryUlidModel) UsesTimestamps() bool { return false }

type fiJSONModel struct {
	databaseorm.Timestamps

	ID      int64                 `gorm:"column:id;primaryKey"`
	Payload databasetypes.JSONMap `gorm:"column:payload;type:json"`
	RawDoc  databasetypes.JSON    `gorm:"column:raw_doc;type:json"`
}

func (fiJSONModel) TableName() string    { return "fi_json_docs" }
func (fiJSONModel) UsesTimestamps() bool { return false }

func newFillInsertTestQuery(t *testing.T, model any) (*OrmBuilder, *recordingSQLDriver) {
	t.Helper()

	recorder := &recordingSQLDriver{}
	sqlDB := sql.OpenDB(recordingConnector{driver: recorder})
	t.Cleanup(func() { _ = sqlDB.Close() })

	var conds Conditions
	if model != nil {
		conds.model = model
	}

	return NewOrmBuilder(context.Background(), nil, contractsdatabase.Config{}, sqlDB, nil, nil, nil, nil, &conds, nil), recorder
}

func TestFillAndInsert_TimestampsExplicitNullAndPrecedence(t *testing.T) {
	carbon.SetTestNow(carbon.Parse("2025-03-15T07:32:00Z"))
	t.Cleanup(carbon.ClearTestNow)

	q, rec := newFillInsertTestQuery(t, &fiUser{})
	callerRow := map[string]any{"email": "a@x.com", "created_at": nil}
	res, err := q.FillAndInsert([]map[string]any{
		callerRow,
		{"email": "b@x.com", "birthday": "1987-11-01", "created_at": "2025-01-02T02:00:55"},
	})
	require.NoError(t, err)
	assert.NotNil(t, res)
	assert.Len(t, callerRow, 2, "caller map must not be mutated in place")

	require.Equal(t, 1, rec.count())
	stmt := rec.at(t, 0)
	assert.Equal(t, `insert into "fi_users" ("birthday", "created_at", "email", "updated_at") values (?, ?, ?, ?), (?, ?, ?, ?)`, stmt.sql)
	require.Len(t, stmt.args, 8)
	assert.Nil(t, stmt.args[0], "row 0 omitted birthday -> padded as NULL")
	assert.Nil(t, stmt.args[1], "row 0 explicit created_at: nil -> preserved as NULL")
	assert.Equal(t, "a@x.com", stmt.args[2])
	assert.Equal(t, time.Date(2025, time.March, 15, 7, 32, 0, 0, time.UTC), stmt.args[3])
	assert.Equal(t, carbon.Parse("1987-11-01").StdTime(), stmt.args[4])
	assert.Equal(t, carbon.Parse("2025-01-02T02:00:55").StdTime(), stmt.args[5])
	assert.Equal(t, "b@x.com", stmt.args[6])
	assert.Equal(t, time.Date(2025, time.March, 15, 7, 32, 0, 0, time.UTC), stmt.args[7])
}

func TestFillAndInsert_WithoutTimestampsAndWithAttributesPrecedence(t *testing.T) {
	t.Cleanup(str.CreateUuidsNormally)
	str.CreateUuidsUsingSequence([]string{
		"00000000-0000-7000-0000-000000000000",
		"11111111-0000-7000-0000-000000000000",
	})

	q, rec := newFillInsertTestQuery(t, &fiUuidModel{})
	// DefaultAttributes has role=1; WithAttributes sets role=2; row 1 overrides role=3 while row 0 inherits 2.
	_, err := q.WithAttributes(map[string]any{"role": 2}, false).FillAndInsert([]map[string]any{
		{"name": "Row0"},
		{"name": "Row1", "role": fiRoleAdmin, "uuid": "custom-uuid"},
	})
	require.NoError(t, err)
	require.Equal(t, 1, rec.count())
	stmt := rec.at(t, 0)
	assert.Equal(t, `insert into "fi_uuid_users" ("name", "role", "uuid") values (?, ?, ?), (?, ?, ?)`, stmt.sql)
	assert.Equal(t, []driver.Value{
		"Row0", int64(2), "00000000-0000-7000-0000-000000000000",
		"Row1", int64(3), "custom-uuid",
	}, stmt.args)

	// WithoutTimestamps suspends created_at / updated_at on timestamped models.
	qUser, recUser := newFillInsertTestQuery(t, &fiUser{})
	err = qUser.WithoutTimestamps(func() error {
		_, innerErr := qUser.FillAndInsert(map[string]any{"email": "{{EMAIL_5xpmp4o3}}"})
		return innerErr
	})
	require.NoError(t, err)
	require.Equal(t, 1, recUser.count())
	assert.Equal(t, `insert into "fi_users" ("email") values (?)`, recUser.at(t, 0).sql)
}

func TestFillAndInsert_JSONCoercionAndEmptyNoOp(t *testing.T) {
	q, rec := newFillInsertTestQuery(t, &fiJSONModel{})

	// Empty inputs execute 0 SQL statements.
	res, err := q.FillAndInsert([]map[string]any{})
	require.NoError(t, err)
	assert.Zero(t, res.RowsAffected)
	res, err = q.FillAndInsertOrIgnore(nil)
	require.NoError(t, err)
	assert.Zero(t, res.RowsAffected)
	assert.Equal(t, 0, rec.count())

	type meta struct {
		Tag string `json:"tag"`
	}
	_, err = q.FillAndInsert([]map[string]any{
		{
			"id":      1,
			"payload": map[string]any{"k": "v"},
			"raw_doc": []string{"a", "b"},
		},
		{
			"id":      2,
			"payload": meta{Tag: "go"},
			"raw_doc": meta{Tag: "raw"},
		},
	})
	require.NoError(t, err)
	require.Equal(t, 1, rec.count())
	stmt := rec.at(t, 0)
	assert.Equal(t, `insert into "fi_json_docs" ("id", "payload", "raw_doc") values (?, ?, ?), (?, ?, ?)`, stmt.sql)
	assert.Equal(t, []driver.Value{
		int64(1), `{"k":"v"}`, `["a","b"]`,
		int64(2), `{"tag":"go"}`, `{"tag":"raw"}`,
	}, stmt.args)
}

func TestFillAndInsertGetId_AndHasUlidsCreateAndMakeDefaults(t *testing.T) {
	t.Cleanup(func() {
		str.CreateUuidsNormally()
		str.CreateUlidsNormally()
	})
	str.CreateUuidsUsingSequence([]string{"00000000-0000-7000-0000-000000000000"})
	str.CreateUlidsUsingSequence([]string{"01ARZ3NDEKTSV4RRFFQ69G5FAV"})

	q, rec := newFillInsertTestQuery(t, &fiUuidModel{})
	rec.returnLastInsertID(42)

	gotID, err := q.FillAndInsertGetId(map[string]any{"name": "Taylor"})
	require.NoError(t, err)
	assert.Equal(t, int64(42), gotID)
	require.Equal(t, 1, rec.count())
	assert.Equal(t, `insert into "fi_uuid_users" ("name", "role", "uuid") values (?, ?, ?)`, rec.at(t, 0).sql)
	assert.Equal(t, []driver.Value{"Taylor", int64(1), "00000000-0000-7000-0000-000000000000"}, rec.at(t, 0).args)

	// HasUlids on primary key during Create stamps lowercase ULID onto struct in memory and SQL.
	qUlid, recUlid := newFillInsertTestQuery(t, nil)
	item := fiPrimaryUlidModel{Name: "Widget"}
	require.NoError(t, qUlid.Create(&item))
	assert.Equal(t, "01arz3ndektsv4rrffq69g5fav", item.ID)
	require.Equal(t, 1, recUlid.count())
	assert.Equal(t, `insert into "fi_ulid_items" ("id", "name") values (?, ?)`, recUlid.at(t, 0).sql)
	assert.Equal(t, []driver.Value{"01arz3ndektsv4rrffq69g5fav", "Widget"}, recUlid.at(t, 0).args)

	// Make seeds DefaultAttributes underneath WithAttributes and explicit attributes.
	var made fiUuidModel
	require.NoError(t, q.Make(&made, map[string]any{"name": "Made"}))
	assert.Equal(t, fiRoleUser, made.Role)
	assert.Equal(t, "Made", made.Name)

	// ApplyPendingAttributes alone (used on existing-model SaveRelation) must NOT apply DefaultAttributes,
	// so an already-persisted model whose field is intentionally 0 keeps 0 on Save.
	existing := fiUuidModel{ID: 7, Name: "Existing", Role: 0}
	require.NoError(t, q.ApplyPendingAttributes(&existing))
	assert.Equal(t, fiRole(0), existing.Role)

	// Struct-slice FillAndInsert on a model-less query must not leak conditions.model onto the receiver.
	qModelLess, _ := newFillInsertTestQuery(t, nil)
	_, err = qModelLess.FillAndInsert([]fiUuidModel{{Name: "NoLeak", UUID: "11111111-1111-7111-8111-111111111111"}})
	require.NoError(t, err)
	assert.Nil(t, qModelLess.conditions.model, "FillAndInsert must not mutate receiver conditions.model")
}

func TestFillAndInsert_Errors(t *testing.T) {
	qNoModel, _ := newFillInsertTestQuery(t, nil)
	_, err := qNoModel.FillAndInsert(map[string]any{"name": "x"})
	assert.ErrorIs(t, err, errors.OrmQueryInvalidModel)

	q, _ := newFillInsertTestQuery(t, &fiUuidModel{})
	// Base grammar does not support INSERT OR IGNORE (SQL Server / base).
	_, err = q.FillAndInsertOrIgnore(map[string]any{"name": "x"})
	require.Error(t, err)

	// FillAndInsertGetId rejects slices and nil.
	_, err = q.FillAndInsertGetId([]map[string]any{{"name": "x"}})
	assert.ErrorIs(t, err, errors.DatabaseUnsupportedType)
	_, err = q.FillAndInsertGetId(nil)
	assert.ErrorIs(t, err, errors.DatabaseUnsupportedType)
}
