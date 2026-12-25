package has_many_through_create_or_first

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/support/carbon"
)

// --- models ------------------------------------------------------------------

type hasManyThroughCreateOrFirstParent struct {
	ID uint `gorm:"column:id;primaryKey;autoIncrement"`

	Children []*hasManyThroughCreateOrFirstChild `gorm:"-"`
}

func (hasManyThroughCreateOrFirstParent) TableName() string { return "parent" }

func (hasManyThroughCreateOrFirstParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Children": contractsorm.HasManyThrough{
			Related: &hasManyThroughCreateOrFirstChild{}, Through: &hasManyThroughCreateOrFirstPivot{},
			FirstKey: "parent_id", SecondKey: "pivot_id",
		},
	}
}

type hasManyThroughCreateOrFirstPivot struct {
	ID       uint `gorm:"column:id;primaryKey;autoIncrement"`
	ParentID uint `gorm:"column:parent_id"`
}

func (hasManyThroughCreateOrFirstPivot) TableName() string { return "pivot" }

type hasManyThroughCreateOrFirstChild struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	PivotID   uint             `gorm:"column:pivot_id"`
	Attr      string           `gorm:"column:attr"`
	Val       string           `gorm:"column:val"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`
}

func (hasManyThroughCreateOrFirstChild) TableName() string { return "child" }

func hasManyThroughCreateOrFirstSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table parent (id integer primary key autoincrement)`,
		`create table pivot (id integer primary key autoincrement, parent_id integer not null)`,
		`create table child (id integer primary key autoincrement, pivot_id integer null, attr varchar not null, val varchar not null, created_at datetime null, updated_at datetime null)`,
	)
}

func hasManyThroughCreateOrFirstFreezeNow(t *testing.T) *carbon.Carbon {
	t.Helper()

	now := carbon.Parse("2023-01-01 00:00:00")
	carbon.SetTestNow(now)
	t.Cleanup(carbon.ClearTestNow)

	return now
}

func hasManyThroughCreateOrFirstSeedPivot(t *testing.T, tx *contractsorm.Tx, id, parentID uint) {
	t.Helper()

	require.NoError(t, cloneEngineQuery(t, tx).Model(&hasManyThroughCreateOrFirstPivot{}).Create(map[string]any{
		"id": id, "parent_id": parentID,
	}))
}

func hasManyThroughCreateOrFirstSeedChild(t *testing.T, tx *contractsorm.Tx, id, pivotID uint, attr, val string, now *carbon.Carbon) hasManyThroughCreateOrFirstChild {
	t.Helper()

	child := hasManyThroughCreateOrFirstChild{
		ID:        id,
		PivotID:   pivotID,
		Attr:      attr,
		Val:       val,
		CreatedAt: carbon.NewDateTime(now),
		UpdatedAt: carbon.NewDateTime(now),
	}
	require.NoError(t, tx.Query[hasManyThroughCreateOrFirstChild]().Create(&child))

	return child
}

func hasManyThroughCreateOrFirstStageCreatedJustNow(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table race_gate (armed integer not null)`,
		`insert into race_gate (armed) values (1)`,
		`create trigger child_created_just_now before insert on child when (select armed from race_gate) = 1 begin update race_gate set armed = 0; insert into child (id, pivot_id, attr, val, created_at, updated_at) values (789, 456, 'foo', 'bar', '2023-01-01 00:00:00', '2023-01-01 00:00:00'); select raise(fail, 'UNIQUE constraint failed: child.pivot_id, child.attr'); end`,
	)
}

// --- ports of the corpus -----------------------------------------------------

func TestHasManyThroughCreateOrFirst_CreateOrFirstMethodCreatesNewRecord(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}

	result, err := tx.HasManyThrough[hasManyThroughCreateOrFirstChild](&parent, "Children").CreateOrFirst(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	require.NotZero(t, result.ID, "a successful insert returns the created model")
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)
	require.NotNil(t, result.CreatedAt)
	require.NotNil(t, result.UpdatedAt)
	assert.True(t, result.CreatedAt.StdTime().Equal(now.StdTime()))
	assert.True(t, result.UpdatedAt.StdTime().Equal(now.StdTime()))

	rows, err := tx.Query[hasManyThroughCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyThroughCreateOrFirst_CreateOrFirstMethodRetrievesExistingRecord(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	runRelationSchema(t, tx, `create unique index child_attr_unique on child (attr)`)
	hasManyThroughCreateOrFirstSeedPivot(t, tx, 456, 123)
	seeded := hasManyThroughCreateOrFirstSeedChild(t, tx, 789, 456, "foo", "bar", now)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}
	result, err := tx.HasManyThrough[hasManyThroughCreateOrFirstChild](&parent, "Children").CreateOrFirst(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, seeded.ID, result.ID, "the insert lost the race and the re-read returned the winner")
	assert.Equal(t, uint(456), result.PivotID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)

	rows, err := tx.Query[hasManyThroughCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyThroughCreateOrFirst_FirstOrCreateMethodCreatesNewRecord(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}

	result, err := tx.HasManyThrough[hasManyThroughCreateOrFirstChild](&parent, "Children").FirstOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	require.NotZero(t, result.ID, "the created row's key must be read back")
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)
	require.NotNil(t, result.CreatedAt)
	require.NotNil(t, result.UpdatedAt)
	assert.True(t, result.CreatedAt.StdTime().Equal(now.StdTime()))
	assert.True(t, result.UpdatedAt.StdTime().Equal(now.StdTime()))

	rows, err := tx.Query[hasManyThroughCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyThroughCreateOrFirst_FirstOrCreateMethodRetrievesExistingRecord(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	hasManyThroughCreateOrFirstSeedPivot(t, tx, 456, 123)
	seeded := hasManyThroughCreateOrFirstSeedChild(t, tx, 789, 456, "foo", "bar", now)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}
	result, err := tx.HasManyThrough[hasManyThroughCreateOrFirstChild](&parent, "Children").FirstOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, seeded.ID, result.ID, "the joined lookup returns the row untouched")
	assert.Equal(t, uint(456), result.PivotID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)

	rows, err := tx.Query[hasManyThroughCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyThroughCreateOrFirst_FirstOrCreateMethodRetrievesRecordCreatedJustNow(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	runRelationSchema(t, tx, `create unique index child_attr_unique on child (attr)`)
	hasManyThroughCreateOrFirstSeedPivot(t, tx, 456, 123)
	hasManyThroughCreateOrFirstStageCreatedJustNow(t, tx)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}
	result, err := tx.HasManyThrough[hasManyThroughCreateOrFirstChild](&parent, "Children").FirstOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, uint(789), result.ID, "the catch's re-read must return the winner of the race")
	assert.Equal(t, uint(456), result.PivotID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)
	require.NotNil(t, result.CreatedAt)
	require.NotNil(t, result.UpdatedAt)
	assert.True(t, result.CreatedAt.StdTime().Equal(now.StdTime()))

	rows, err := tx.Query[hasManyThroughCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyThroughCreateOrFirst_UpdateOrCreateMethodCreatesNewRecord(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}

	result, err := tx.HasManyThrough[hasManyThroughCreateOrFirstChild](&parent, "Children").UpdateOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	require.NotNil(t, result)

	require.NotZero(t, result.ID, "the created row's key must be read back")
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "baz", result.Val)
	require.NotNil(t, result.CreatedAt)
	assert.True(t, result.CreatedAt.StdTime().Equal(now.StdTime()))

	reloaded, err := tx.Query[hasManyThroughCreateOrFirstChild]().Where("id", result.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, "foo", reloaded.Attr)
	assert.Equal(t, "baz", reloaded.Val)

	rows, err := tx.Query[hasManyThroughCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyThroughCreateOrFirst_UpdateOrCreateMethodUpdatesExistingRecord(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	hasManyThroughCreateOrFirstSeedPivot(t, tx, 456, 123)
	seeded := hasManyThroughCreateOrFirstSeedChild(t, tx, 789, 456, "foo", "bar", now)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}
	result, err := tx.HasManyThrough[hasManyThroughCreateOrFirstChild](&parent, "Children").UpdateOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, seeded.ID, result.ID)
	assert.Equal(t, uint(456), result.PivotID)
	assert.Equal(t, "baz", result.Val, "the found row is filled with the values and saved")

	reloaded, err := tx.Query[hasManyThroughCreateOrFirstChild]().Where("id", seeded.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, "foo", reloaded.Attr)
	assert.Equal(t, "baz", reloaded.Val)
	assert.Equal(t, uint(456), reloaded.PivotID)

	rows, err := tx.Query[hasManyThroughCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}

func TestHasManyThroughCreateOrFirst_UpdateOrCreateMethodUpdatesRecordCreatedJustNow(t *testing.T) {
	now := hasManyThroughCreateOrFirstFreezeNow(t)
	tx := newRelationQuery(t)
	hasManyThroughCreateOrFirstSchema(t, tx)

	runRelationSchema(t, tx, `create unique index child_attr_unique on child (attr)`)
	hasManyThroughCreateOrFirstSeedPivot(t, tx, 456, 123)
	hasManyThroughCreateOrFirstStageCreatedJustNow(t, tx)

	parent := hasManyThroughCreateOrFirstParent{ID: 123}
	result, err := tx.HasManyThrough[hasManyThroughCreateOrFirstChild](&parent, "Children").FirstOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, uint(789), result.ID)
	assert.Equal(t, uint(456), result.PivotID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)
	require.NotNil(t, result.CreatedAt)
	assert.True(t, result.CreatedAt.StdTime().Equal(now.StdTime()))

	rows, err := tx.Query[hasManyThroughCreateOrFirstChild]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, int64(1), rows)
}
