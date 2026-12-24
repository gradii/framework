package eloquent_update

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/support/str"
)

// This file ports Laravel's tests/Integration/Database/EloquentUpdateTest.php (12.x) onto the
// framework ORM: one Go test per applicable Laravel test method, named
// TestEloquentUpdate_<method without the test prefix>, kept in corpus order.
//
// The corpus's afterRefreshingDatabase() creates three tables: `test_model1` (id, nullable name,
// nullable title, no timestamps), `test_model2` (id, name, nullable job, softDeletes, timestamps),
// and `test_model3` (id, counter, softDeletes, timestamps). Tests covering PHP-only or
// intentionally unported divergences (WHERE-less `Latest("id").Limit(3).Update(...)` refused by
// OrmMissingWhereClause, `Model::increment` vs `Query.Increment` global-scope and in-memory field
// behavior, and plain structs keeping no `getOriginal`/`getChanges`/`getPrevious` attribute
// snapshots) are omitted rather than weakened.

// --- models ------------------------------------------------------------------

// testUpdateModel1 ports TestUpdateModel1 ($table = 'test_model1', $timestamps = false).
type testUpdateModel1 struct {
	ID    uint    `gorm:"column:id;primaryKey;autoIncrement"`
	Name  *string `gorm:"column:name"`
	Title *string `gorm:"column:title"`
}

func (testUpdateModel1) TableName() string { return "test_model1" }

// testUpdateModel2 ports TestUpdateModel2 ($table = 'test_model2', SoftDeletes).
type testUpdateModel2 struct {
	databaseorm.SoftDeletes
	databaseorm.Timestamps

	ID   uint    `gorm:"column:id;primaryKey;autoIncrement"`
	Name string  `gorm:"column:name"`
	Job  *string `gorm:"column:job"`
}

func (testUpdateModel2) TableName() string { return "test_model2" }

// testUpdateModel3 ports TestUpdateModel3 ($table = 'test_model3', SoftDeletes).
type testUpdateModel3 struct {
	databaseorm.SoftDeletes
	databaseorm.Timestamps

	ID      uint `gorm:"column:id;primaryKey;autoIncrement"`
	Counter int  `gorm:"column:counter"`
}

func (testUpdateModel3) TableName() string { return "test_model3" }

func strPtr(v string) *string { return &v }

// --- schema ------------------------------------------------------------------

func eloquentUpdateSchema(t *testing.T, query contractsorm.Query) {
	t.Helper()

	runRelationSchema(t, query,
		`create table test_model1 (id integer primary key autoincrement, name text, title text)`,
		`create table test_model2 (id integer primary key autoincrement, name text not null, job text, deleted_at datetime, created_at datetime, updated_at datetime)`,
		`create table test_model3 (id integer primary key autoincrement, counter integer not null, deleted_at datetime, created_at datetime, updated_at datetime)`,
	)
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentUpdate_BasicUpdate(t *testing.T) {
	query := newRelationQuery(t)
	eloquentUpdateSchema(t, query)

	row := testUpdateModel1{
		Name:  strPtr(str.Random(16)),
		Title: strPtr("Ms."),
	}
	require.NoError(t, cloneRelationQuery(t, query).Create(&row))

	_, err := cloneRelationQuery(t, query).Model(&testUpdateModel1{}).Where("title", "Ms.").Delete()
	require.NoError(t, err)

	var all []testUpdateModel1
	require.NoError(t, cloneRelationQuery(t, query).Model(&testUpdateModel1{}).Get(&all))
	assert.Empty(t, all)
}

func TestEloquentUpdate_UpdatedAtWithJoins(t *testing.T) {
	query := newRelationQuery(t)
	eloquentUpdateSchema(t, query)

	m1 := testUpdateModel1{
		Name:  strPtr("Abdul"),
		Title: strPtr("Mr."),
	}
	require.NoError(t, cloneRelationQuery(t, query).Create(&m1))

	m2 := testUpdateModel2{
		Name: str.Random(16),
	}
	require.NoError(t, cloneRelationQuery(t, query).Create(&m2))

	_, err := cloneRelationQuery(t, query).Model(&testUpdateModel2{}).
		Join("test_model1", func(join contractsorm.Query) contractsorm.Query {
			return join.WhereColumn("test_model1.id", "=", "test_model2.id").
				Where("test_model1.title", "=", "Mr.")
		}).
		Update(map[string]any{"test_model2.name": "Abdul", "job": "Engineer"})
	require.NoError(t, err)

	var record testUpdateModel2
	require.NoError(t, cloneRelationQuery(t, query).Find(&record, 1))
	require.NotNil(t, record.Job)
	assert.Equal(t, "Engineer: Abdul", *record.Job+": "+record.Name)
}

func TestEloquentUpdate_SoftDeleteWithJoins(t *testing.T) {
	query := newRelationQuery(t)
	eloquentUpdateSchema(t, query)

	m1 := testUpdateModel1{
		Name:  strPtr(str.Random(16)),
		Title: strPtr("Mr."),
	}
	require.NoError(t, cloneRelationQuery(t, query).Create(&m1))

	m2 := testUpdateModel2{
		Name: str.Random(16),
	}
	require.NoError(t, cloneRelationQuery(t, query).Create(&m2))

	_, err := cloneRelationQuery(t, query).Model(&testUpdateModel2{}).
		Join("test_model1", func(join contractsorm.Query) contractsorm.Query {
			return join.WhereColumn("test_model1.id", "=", "test_model2.id").
				Where("test_model1.title", "=", "Mr.")
		}).
		Delete()
	require.NoError(t, err)

	var all []testUpdateModel2
	require.NoError(t, cloneRelationQuery(t, query).Model(&testUpdateModel2{}).Get(&all))
	assert.Empty(t, all)
}

func TestEloquentUpdate_Increment(t *testing.T) {
	query := newRelationQuery(t)
	eloquentUpdateSchema(t, query)

	live := testUpdateModel3{Counter: 0}
	require.NoError(t, cloneRelationQuery(t, query).WithZero("counter").Create(&live))

	deleted := testUpdateModel3{Counter: 0}
	require.NoError(t, cloneRelationQuery(t, query).WithZero("counter").Create(&deleted))
	_, err := cloneRelationQuery(t, query).Delete(&deleted)
	require.NoError(t, err)

	_, err = cloneRelationQuery(t, query).Model(&testUpdateModel3{}).Increment("counter")
	require.NoError(t, err)

	var models []testUpdateModel3
	require.NoError(t, cloneRelationQuery(t, query).Model(&testUpdateModel3{}).
		RemoveScope(contractsorm.SoftDeletingScope).
		OrderBy("id").
		Get(&models))
	require.Len(t, models, 2)
	assert.Equal(t, 1, models[0].Counter)
	assert.Equal(t, 0, models[1].Counter)
}
