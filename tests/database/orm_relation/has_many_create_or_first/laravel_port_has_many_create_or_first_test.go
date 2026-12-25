package has_many_create_or_first

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/support/carbon"
)

// --- models ------------------------------------------------------------------

type hasManyCreateOrFirstParent struct {
	ID uint `gorm:"column:id;primaryKey;autoIncrement"`
}

func (hasManyCreateOrFirstParent) TableName() string { return "parent_table" }

func (hasManyCreateOrFirstParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Children": contractsorm.HasMany{Related: &hasManyCreateOrFirstChild{}, ForeignKey: "parent_id"},
	}
}

type hasManyCreateOrFirstChild struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	ParentID  uint             `gorm:"column:parent_id"`
	Attr      string           `gorm:"column:attr"`
	Val       string           `gorm:"column:val"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`
}

func (hasManyCreateOrFirstChild) TableName() string { return "child_table" }

// --- schema and seeding ------------------------------------------------------

func hasManyCreateOrFirstSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table parent_table (id integer primary key autoincrement)`,
		`create table child_table (id integer primary key autoincrement, parent_id integer not null references parent_table(id), attr varchar not null, val varchar not null, created_at datetime null, updated_at datetime null)`,
		`create unique index child_table_parent_id_attr_unique on child_table (parent_id, attr)`,
	)
}

func hasManyCreateOrFirstFreezeNow(t *testing.T) *carbon.Carbon {
	t.Helper()

	now := carbon.Parse("2023-01-01 00:00:00")
	carbon.SetTestNow(now)
	t.Cleanup(carbon.ClearTestNow)

	return now
}

func hasManyCreateOrFirstStageCreatedJustNow(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table race_gate (armed integer not null)`,
		`insert into race_gate (armed) values (1)`,
		`create trigger child_table_created_just_now before insert on child_table when (select armed from race_gate) = 1 begin update race_gate set armed = 0; insert into child_table (id, parent_id, attr, val, created_at, updated_at) values (456, 123, 'foo', 'bar', '2023-01-01 00:00:00', '2023-01-01 00:00:00'); select raise(fail, 'UNIQUE constraint failed: child_table.parent_id, child_table.attr'); end`,
	)
}

func hasManyCreateOrFirstSeedParent(t *testing.T, tx *contractsorm.Tx, id uint) hasManyCreateOrFirstParent {
	t.Helper()

	parent := hasManyCreateOrFirstParent{ID: id}
	require.NoError(t, cloneEngineQuery(t, tx).Model(&parent).Create(map[string]any{"id": id}))

	return parent
}

func hasManyCreateOrFirstSeedChild(t *testing.T, tx *contractsorm.Tx, id, parentID uint, attr, val string, now *carbon.Carbon) hasManyCreateOrFirstChild {
	t.Helper()

	child := hasManyCreateOrFirstChild{
		ID:        id,
		ParentID:  parentID,
		Attr:      attr,
		Val:       val,
		CreatedAt: carbon.NewDateTime(now),
		UpdatedAt: carbon.NewDateTime(now),
	}
	require.NoError(t, tx.Query[hasManyCreateOrFirstChild]().Create(&child))

	return child
}

// --- ports of the corpus -----------------------------------------------------

func TestHasManyCreateOrFirst_CreateOrFirstMethodCreatesNewRecord(t *testing.T) {
	now := hasManyCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyCreateOrFirstSchema(t, tx)

	parent := hasManyCreateOrFirstSeedParent(t, tx, 123)

	result, err := tx.HasMany[hasManyCreateOrFirstChild](&parent, "Children").CreateOrFirst(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	require.NotZero(t, result.ID, "a successful insert returns the created model")
	assert.Equal(t, uint(123), result.ParentID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)
	require.NotNil(t, result.CreatedAt)
	require.NotNil(t, result.UpdatedAt)
	assert.True(t, result.CreatedAt.StdTime().Equal(now.StdTime()))
	assert.True(t, result.UpdatedAt.StdTime().Equal(now.StdTime()))

	rows, err := tx.Query[hasManyCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyCreateOrFirst_CreateOrFirstMethodRetrievesExistingRecord(t *testing.T) {
	now := hasManyCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyCreateOrFirstSchema(t, tx)

	parent := hasManyCreateOrFirstSeedParent(t, tx, 123)
	seeded := hasManyCreateOrFirstSeedChild(t, tx, 456, 123, "foo", "bar", now)

	result, err := tx.HasMany[hasManyCreateOrFirstChild](&parent, "Children").CreateOrFirst(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, seeded.ID, result.ID, "the insert lost the race and the re-read returned the winner")
	assert.Equal(t, uint(123), result.ParentID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)

	rows, err := tx.Query[hasManyCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyCreateOrFirst_FirstOrCreateMethodCreatesNewRecord(t *testing.T) {
	now := hasManyCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyCreateOrFirstSchema(t, tx)

	parent := hasManyCreateOrFirstSeedParent(t, tx, 123)

	result, err := tx.HasMany[hasManyCreateOrFirstChild](&parent, "Children").FirstOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	require.NotZero(t, result.ID, "the created row's key must be read back")
	assert.Equal(t, uint(123), result.ParentID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)
	require.NotNil(t, result.CreatedAt)
	require.NotNil(t, result.UpdatedAt)
	assert.True(t, result.CreatedAt.StdTime().Equal(now.StdTime()))
	assert.True(t, result.UpdatedAt.StdTime().Equal(now.StdTime()))

	rows, err := tx.Query[hasManyCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyCreateOrFirst_FirstOrCreateMethodRetrievesExistingRecord(t *testing.T) {
	now := hasManyCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyCreateOrFirstSchema(t, tx)

	parent := hasManyCreateOrFirstSeedParent(t, tx, 123)
	seeded := hasManyCreateOrFirstSeedChild(t, tx, 456, 123, "foo", "bar", now)

	result, err := tx.HasMany[hasManyCreateOrFirstChild](&parent, "Children").FirstOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, seeded.ID, result.ID)
	assert.Equal(t, uint(123), result.ParentID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)
	require.NotNil(t, result.CreatedAt)
	require.NotNil(t, result.UpdatedAt)
	assert.True(t, result.CreatedAt.StdTime().Equal(now.StdTime()))
	assert.True(t, result.UpdatedAt.StdTime().Equal(now.StdTime()))

	rows, err := tx.Query[hasManyCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyCreateOrFirst_FirstOrCreateMethodRetrievesRecordCreatedJustNow(t *testing.T) {
	now := hasManyCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyCreateOrFirstSchema(t, tx)

	parent := hasManyCreateOrFirstSeedParent(t, tx, 123)
	hasManyCreateOrFirstStageCreatedJustNow(t, tx)

	result, err := tx.HasMany[hasManyCreateOrFirstChild](&parent, "Children").FirstOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, uint(456), result.ID, "the write-PDO re-read must return the winner of the race")
	assert.Equal(t, uint(123), result.ParentID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)
	require.NotNil(t, result.CreatedAt)
	require.NotNil(t, result.UpdatedAt)
	assert.True(t, result.CreatedAt.StdTime().Equal(now.StdTime()))
	assert.True(t, result.UpdatedAt.StdTime().Equal(now.StdTime()))

	rows, err := tx.Query[hasManyCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyCreateOrFirst_UpdateOrCreateMethodCreatesNewRecord(t *testing.T) {
	hasManyCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyCreateOrFirstSchema(t, tx)

	parent := hasManyCreateOrFirstSeedParent(t, tx, 123)

	result, err := tx.HasMany[hasManyCreateOrFirstChild](&parent, "Children").UpdateOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	require.NotZero(t, result.ID, "the created row's key must be read back")
	assert.Equal(t, uint(123), result.ParentID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)

	reloaded, err := tx.Query[hasManyCreateOrFirstChild]().Where("id", result.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, "foo", reloaded.Attr)
	assert.Equal(t, "bar", reloaded.Val)
	assert.Equal(t, uint(123), reloaded.ParentID)

	rows, err := tx.Query[hasManyCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyCreateOrFirst_UpdateOrCreateMethodUpdatesExistingRecord(t *testing.T) {
	now := hasManyCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyCreateOrFirstSchema(t, tx)

	parent := hasManyCreateOrFirstSeedParent(t, tx, 123)
	seeded := hasManyCreateOrFirstSeedChild(t, tx, 456, 123, "foo", "bar", now)

	result, err := tx.HasMany[hasManyCreateOrFirstChild](&parent, "Children").UpdateOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, seeded.ID, result.ID)
	assert.Equal(t, uint(123), result.ParentID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "baz", result.Val)
	require.NotNil(t, result.UpdatedAt)
	assert.True(t, result.UpdatedAt.StdTime().Equal(now.StdTime()))

	reloaded, err := tx.Query[hasManyCreateOrFirstChild]().Where("id", 456).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, "foo", reloaded.Attr)
	assert.Equal(t, "baz", reloaded.Val)
	require.NotNil(t, reloaded.CreatedAt)
	require.NotNil(t, reloaded.UpdatedAt)
	assert.True(t, reloaded.CreatedAt.StdTime().Equal(now.StdTime()))
	assert.True(t, reloaded.UpdatedAt.StdTime().Equal(now.StdTime()))

	rows, err := tx.Query[hasManyCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyCreateOrFirst_UpdateOrCreateMethodUpdatesRecordCreatedJustNow(t *testing.T) {
	now := hasManyCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyCreateOrFirstSchema(t, tx)

	parent := hasManyCreateOrFirstSeedParent(t, tx, 123)
	hasManyCreateOrFirstStageCreatedJustNow(t, tx)

	result, err := tx.HasMany[hasManyCreateOrFirstChild](&parent, "Children").UpdateOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, uint(456), result.ID)
	assert.Equal(t, "baz", result.Val)
	require.NotNil(t, result.UpdatedAt)
	assert.True(t, result.UpdatedAt.StdTime().Equal(now.StdTime()))

	reloaded, err := tx.Query[hasManyCreateOrFirstChild]().Where("id", 456).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, "foo", reloaded.Attr)
	assert.Equal(t, "baz", reloaded.Val)
	assert.Equal(t, uint(123), reloaded.ParentID)

	rows, err := tx.Query[hasManyCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}
