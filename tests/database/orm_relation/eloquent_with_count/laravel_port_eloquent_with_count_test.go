package eloquent_with_count

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasegorm "github.com/gradii/framework/database/gorm"
)

// This file ports Laravel's tests/Integration/Database/EloquentWithCountTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, in corpus order, named
// TestEloquentWithCount_<method without the test prefix>, running against a real sqlite database.
//
// # Scope & $withCount mapping
//
// The Go ORM mounts named scopes on builder/relation queries via ApplyScope(name, fn) and removes
// them via RemoveScope(name) (see tests/database/orm_relation/global_scopes/):
//
//   - Model2's `protected $withCount = ['threes']` and `addGlobalScope('app', fn => $b->latest())`
//     are mounted on Model1's `Twos` relation via OnQuery (`q.WithCount("Threes").ApplyScope("app", ...)`).
//     Note table `two` carries no `created_at` column, so executing `withCount('twos')` against
//     sqlite also proves the count subquery strips `latest()`'s `order by "created_at" desc` and
//     never leaks `threes_count`'s select bindings into the outer query.
//   - Model3's `addGlobalScope('app', fn => $b->where('id', '>', 0))` is mounted on Model2's
//     `Threes` relation via OnQuery.
//   - Model4's `addGlobalScope('app', fn => $b->where('id', '>', 1))` is mounted on Model1's
//     `Fours` relation via OnQuery, while `AllFours` mounts and removes `"app"` (`RemoveScope("app")`),
//     mirroring `$this->fours()->withoutGlobalScopes()`.

// --- models ------------------------------------------------------------------

func ewcModel2AppScope(q contractsorm.Query[ewcModel2]) contractsorm.Query[ewcModel2] {
	return q.Latest()
}

func ewcModel3AppScope(q contractsorm.Query[ewcModel3]) contractsorm.Query[ewcModel3] {
	return q.Where("id", ">", 0)
}

func ewcModel4AppScope(q contractsorm.Query[ewcModel4]) contractsorm.Query[ewcModel4] {
	return q.Where("id", ">", 1)
}

// ewcModel1 ports Illuminate\Tests\Integration\Database\EloquentWithCountTest\Model1 (`$table = 'one'`).
type ewcModel1 struct {
	ID            uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	TwosCount     *int64 `gorm:"column:twos_count;->" db:"twos_count"`
	FoursCount    *int64 `gorm:"column:fours_count;->" db:"fours_count"`
	AllFoursCount *int64 `gorm:"column:all_fours_count;->" db:"all_fours_count"`

	Twos     []*ewcModel2 `gorm:"-" db:"-"`
	Fours    []*ewcModel4 `gorm:"-" db:"-"`
	AllFours []*ewcModel4 `gorm:"-" db:"-"`
}

func (ewcModel1) TableName() string { return "one" }

func (ewcModel1) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Twos": contractsorm.HasMany{
			Related:    &ewcModel2{},
			ForeignKey: "one_id",
			OnQuery: contractsorm.Rel[ewcModel2](func(q contractsorm.Query[ewcModel2]) contractsorm.Query[ewcModel2] {
				return q.WithCount("Threes").ApplyScope("app", ewcModel2AppScope)
			}),
		},
		"Fours": contractsorm.HasMany{
			Related:    &ewcModel4{},
			ForeignKey: "one_id",
			OnQuery: contractsorm.Rel[ewcModel4](func(q contractsorm.Query[ewcModel4]) contractsorm.Query[ewcModel4] {
				return q.ApplyScope("app", ewcModel4AppScope)
			}),
		},
		"AllFours": contractsorm.HasMany{
			Related:    &ewcModel4{},
			ForeignKey: "one_id",
			OnQuery: contractsorm.Rel[ewcModel4](func(q contractsorm.Query[ewcModel4]) contractsorm.Query[ewcModel4] {
				return q.ApplyScope("app", ewcModel4AppScope).RemoveScope("app")
			}),
		},
	}
}

// ewcModel2 ports Illuminate\Tests\Integration\Database\EloquentWithCountTest\Model2 (`$table = 'two'`).
type ewcModel2 struct {
	ID          uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	OneID       uint64 `gorm:"column:one_id" db:"one_id"`
	ThreesCount *int64 `gorm:"column:threes_count;->" db:"threes_count"`

	Threes []*ewcModel3 `gorm:"-" db:"-"`
}

func (ewcModel2) TableName() string { return "two" }

func (ewcModel2) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Threes": contractsorm.HasMany{
			Related:    &ewcModel3{},
			ForeignKey: "two_id",
			OnQuery: contractsorm.Rel[ewcModel3](func(q contractsorm.Query[ewcModel3]) contractsorm.Query[ewcModel3] {
				return q.ApplyScope("app", ewcModel3AppScope)
			}),
		},
	}
}

// ewcModel3 ports Illuminate\Tests\Integration\Database\EloquentWithCountTest\Model3 (`$table = 'three'`).
type ewcModel3 struct {
	ID    uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	TwoID uint64 `gorm:"column:two_id" db:"two_id"`
}

func (ewcModel3) TableName() string { return "three" }

// ewcModel4 ports Illuminate\Tests\Integration\Database\EloquentWithCountTest\Model4 (`$table = 'four'`).
type ewcModel4 struct {
	ID    uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	OneID uint64 `gorm:"column:one_id" db:"one_id"`
}

func (ewcModel4) TableName() string { return "four" }

// --- schema ------------------------------------------------------------------

// ewcSchema mirrors EloquentWithCountTest::afterRefreshingDatabase().
func ewcSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table one (id integer primary key autoincrement)`,
		`create table two (id integer primary key autoincrement, one_id integer not null)`,
		`create table three (id integer primary key autoincrement, two_id integer not null)`,
		`create table four (id integer primary key autoincrement, one_id integer not null)`,
	)
}

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentWithCount_ItBasic(t *testing.T) {
	tx := newRelationQuery(t)
	ewcSchema(t, tx)

	one := ewcModel1{}
	require.NoError(t, tx.Query[ewcModel1]().Create(&one))

	two := ewcModel2{}
	require.NoError(t, tx.HasMany[ewcModel2](&one, "Twos").Create(&two))

	three := ewcModel3{}
	require.NoError(t, tx.HasMany[ewcModel3](&two, "Threes").Create(&three))

	results, err := tx.Query[ewcModel1]().
		WithCountRel[ewcModel2]("Twos", "", func(q contractsorm.Query[ewcModel2]) contractsorm.Query[ewcModel2] {
		return q.Where("id", ">=", 1)
	}).
		Get()
	require.NoError(t, err)

	require.Len(t, results, 1)
	assert.Equal(t, uint64(1), results[0].ID)
	require.NotNil(t, results[0].TwosCount)
	assert.Equal(t, int64(1), *results[0].TwosCount)
}

func TestEloquentWithCount_GlobalScopes(t *testing.T) {
	tx := newRelationQuery(t)
	ewcSchema(t, tx)

	one := ewcModel1{}
	require.NoError(t, tx.Query[ewcModel1]().Create(&one))

	four := ewcModel4{}
	require.NoError(t, tx.HasMany[ewcModel4](&one, "Fours").Create(&four))

	result, err := tx.Query[ewcModel1]().
		WithCount("Fours").
		First()
	require.NoError(t, err)
	require.NotNil(t, result)
	require.NotNil(t, result.FoursCount)
	assert.Equal(t, int64(0), *result.FoursCount)

	resultAll, err := tx.Query[ewcModel1]().
		WithCount("AllFours").
		First()
	require.NoError(t, err)
	require.NotNil(t, resultAll)
	require.NotNil(t, resultAll.AllFoursCount)
	assert.Equal(t, int64(1), *resultAll.AllFoursCount)
}

func TestEloquentWithCount_SortingScopes(t *testing.T) {
	tx := newRelationQuery(t)
	ewcSchema(t, tx)

	one := ewcModel1{}
	require.NoError(t, tx.Query[ewcModel1]().Create(&one))

	two := ewcModel2{}
	require.NoError(t, tx.HasMany[ewcModel2](&one, "Twos").Create(&two))

	withCountBuilder := tx.Query[ewcModel1]().WithCount("Twos")
	innerQuery := withCountBuilder.Unwrap().(*databasegorm.OrmBuilder).GetQuery()

	assert.Nil(t, innerQuery.State().Orders)
	assert.Empty(t, innerQuery.GetRawBindings()["order"])

	// Also execute against sqlite: table `two` has no `created_at` column, proving Model2's
	// `latest()` scope ordering was stripped from the correlated count subquery as well.
	results, err := withCountBuilder.Get()
	require.NoError(t, err)
	require.Len(t, results, 1)
	require.NotNil(t, results[0].TwosCount)
	assert.Equal(t, int64(1), *results[0].TwosCount)
}
