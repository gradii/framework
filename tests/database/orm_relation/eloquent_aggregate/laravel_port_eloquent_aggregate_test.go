package eloquent_aggregate

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasegorm "github.com/gradii/framework/database/gorm"
)

// This file ports Laravel's tests/Integration/Database/EloquentAggregateTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, named
// TestEloquentAggregate_<method without the test prefix>, kept in corpus order.
//
// The corpus's afterRefreshingDatabase() creates a single `users` table (id, c, name, nullable
// balance) with timestamps disabled on UserAggregateTest.

// --- models ------------------------------------------------------------------

// userAggregateTest ports UserAggregateTest ($table = 'users', $timestamps = false).
type userAggregateTest struct {
	ID      uint   `gorm:"column:id;primaryKey;autoIncrement"`
	C       int    `gorm:"column:c"`
	Name    string `gorm:"column:name"`
	Balance *int   `gorm:"column:balance"`
}

func (userAggregateTest) TableName() string { return "users" }

func intPtr(v int) *int { return &v }

// --- schema and seeding ------------------------------------------------------

func eloquentAggregateSchema(t *testing.T, query contractsorm.Query) {
	t.Helper()

	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement, c integer not null, name text not null, balance integer)`,
	)
}

func seedUserAggregateRow(t *testing.T, query contractsorm.Query, c int, name string, balance *int) {
	t.Helper()

	row := userAggregateTest{
		C:       c,
		Name:    name,
		Balance: balance,
	}
	require.NoError(t, cloneRelationQuery(t, query).WithZero("c", "name", "balance").Create(&row))
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentAggregate_MinMax(t *testing.T) {
	query := newRelationQuery(t)
	eloquentAggregateSchema(t, query)

	seedUserAggregateRow(t, query, 1, "test-name1", intPtr(-1))
	seedUserAggregateRow(t, query, 2, "test-name2", intPtr(-1))
	seedUserAggregateRow(t, query, 3, "test-name3", intPtr(0))
	seedUserAggregateRow(t, query, 4, "test-name4", intPtr(+1))
	seedUserAggregateRow(t, query, 5, "test-name5", intPtr(+2))
	seedUserAggregateRow(t, query, 6, "test-name5", nil)

	var minAll *int64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Min("balance", &minAll))
	require.NotNil(t, minAll)
	assert.Equal(t, int64(-1), *minAll)

	var minNone *int64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Where("name", "no-name").Min("balance", &minNone))
	assert.Nil(t, minNone)

	var minGt3 *int64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Where("c", ">", 3).Min("balance", &minGt3))
	require.NotNil(t, minGt3)
	assert.Equal(t, int64(1), *minGt3)

	var maxAll *int64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Max("balance", &maxAll))
	require.NotNil(t, maxAll)
	assert.Equal(t, int64(2), *maxAll)

	var maxNone *int64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Where("name", "no-name").Max("balance", &maxNone))
	assert.Nil(t, maxNone)

	var maxLt4 *int64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Where("c", "<", 4).Max("balance", &maxLt4))
	require.NotNil(t, maxLt4)
	assert.Equal(t, int64(0), *maxLt4)
}

func TestEloquentAggregate_Avg(t *testing.T) {
	query := newRelationQuery(t)
	eloquentAggregateSchema(t, query)

	seedUserAggregateRow(t, query, 1, "test-name1", intPtr(-10))
	seedUserAggregateRow(t, query, 2, "test-name2", intPtr(-10))
	seedUserAggregateRow(t, query, 3, "test-name3", intPtr(0))
	seedUserAggregateRow(t, query, 4, "test-name4", intPtr(+10))
	seedUserAggregateRow(t, query, 5, "test-name5", intPtr(+20))
	seedUserAggregateRow(t, query, 6, "test-name5", nil)

	var avgAll *float64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Avg("balance", &avgAll))
	require.NotNil(t, avgAll)
	assert.Equal(t, float64(2), *avgAll)

	var avgNone *float64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Where("name", "no-name").Avg("balance", &avgNone))
	assert.Nil(t, avgNone)

	var avgGt3 *float64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Where("c", ">", 3).Avg("balance", &avgGt3))
	require.NotNil(t, avgGt3)
	assert.Equal(t, float64(15), *avgGt3)

	// Laravel's average() is a one-line alias for avg() (`return $this->avg($column);`); Query.Avg
	// is the single Go entry point and runs the corpus's remaining assertions (including c < 3).
	var averageAll *float64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Avg("balance", &averageAll))
	require.NotNil(t, averageAll)
	assert.Equal(t, float64(2), *averageAll)

	var averageNone *float64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Where("name", "no-name").Avg("balance", &averageNone))
	assert.Nil(t, averageNone)

	var averageLt3 *float64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Where("c", "<", 3).Avg("balance", &averageLt3))
	require.NotNil(t, averageLt3)
	assert.Equal(t, float64(-10), *averageLt3)
}

func TestEloquentAggregate_Sum(t *testing.T) {
	query := newRelationQuery(t)
	eloquentAggregateSchema(t, query)

	seedUserAggregateRow(t, query, 1, "name-1", intPtr(-11))
	seedUserAggregateRow(t, query, 2, "name-2", intPtr(-10))
	seedUserAggregateRow(t, query, 3, "name-3", intPtr(0))
	seedUserAggregateRow(t, query, 4, "name-4", intPtr(+12))
	seedUserAggregateRow(t, query, 5, "name-5", nil)

	var sumAll int64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Sum("balance", &sumAll))
	assert.Equal(t, int64(-9), sumAll)

	var emptyPtr *int64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Where("name", "no-name").Sum("balance", &emptyPtr))
	require.NotNil(t, emptyPtr)
	assert.Equal(t, int64(0), *emptyPtr)

	var emptyVal int64 = -1
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Where("name", "no-name").Sum("balance", &emptyVal))
	assert.Equal(t, int64(0), emptyVal)

	var sumGt1 int64
	require.NoError(t, cloneRelationQuery(t, query).Model(&userAggregateTest{}).Where("c", ">", 1).Sum("balance", &sumGt1))
	assert.Equal(t, int64(2), sumGt1)
}

func TestEloquentAggregate_NumericAggregate(t *testing.T) {
	query := newRelationQuery(t)
	eloquentAggregateSchema(t, query)

	seedUserAggregateRow(t, query, 1, "name-1", intPtr(40))
	seedUserAggregateRow(t, query, 2, "name-2", intPtr(-40))
	seedUserAggregateRow(t, query, 3, "name-3", intPtr(0))
	seedUserAggregateRow(t, query, 4, "name-4", intPtr(20))
	seedUserAggregateRow(t, query, 5, "name-5", nil)

	sumVal, err := cloneRelationQuery(t, query).Model(&userAggregateTest{}).(*databasegorm.OrmBuilder).NumericAggregate("sum", "balance")
	require.NoError(t, err)
	assert.Equal(t, int64(20), sumVal)

	// When calculating the average, rows with NULL values are excluded.
	avgVal, err := cloneRelationQuery(t, query).Model(&userAggregateTest{}).(*databasegorm.OrmBuilder).NumericAggregate("avg", "balance")
	require.NoError(t, err)
	assert.EqualValues(t, 5, avgVal)

	maxVal, err := cloneRelationQuery(t, query).Model(&userAggregateTest{}).(*databasegorm.OrmBuilder).NumericAggregate("max", "balance")
	require.NoError(t, err)
	assert.Equal(t, int64(40), maxVal)

	minVal, err := cloneRelationQuery(t, query).Model(&userAggregateTest{}).(*databasegorm.OrmBuilder).NumericAggregate("min", "balance")
	require.NoError(t, err)
	assert.Equal(t, int64(-40), minVal)
}
