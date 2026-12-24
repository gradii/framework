package soft_deleting_scope_and_trait

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	frameworkerrors "github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
)

// This file ports Laravel 12.x tests from:
//   1. tests/Database/DatabaseSoftDeletingScopeTest.php:
//        - testApplyingScopeToABuilder
//        - testRestoreExtension
//        - testWithTrashedExtension
//        - testOnlyTrashedExtension
//        - testWithoutTrashedExtension
//      Omitted unported builder macros (not exposed on contractsorm.Query):
//        - testRestoreOrCreateExtension (restoreOrCreate)
//        - testCreateOrRestoreExtension (createOrRestore)
//   2. tests/Database/DatabaseSoftDeletingTraitTest.php:
//        - testDeleteSetsSoftDeletedColumn
//        - testRestore
//        - testRestoreCancel
//
// Upstream uses Mockery expectations over Eloquent\Builder and SoftDeletes stubs; here each test
// verifies both the compiled SQL via ToSql() and the end-to-end execution against SQLite using
// databaseorm.SoftDeletes and contractsorm.SoftDeletingScope.

var errRestoreCanceled = frameworkerrors.New("restore canceled by restoring event")

// --- models & observers ------------------------------------------------------

type softDeletingUser struct {
	databaseorm.Timestamps
	databaseorm.SoftDeletes

	ID   uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Name string `gorm:"column:name"`
}

func (softDeletingUser) TableName() string { return "users" }

type restoreEventObserver struct {
	cancelRestoring bool
	events          []contractsorm.EventType
}

func (o *restoreEventObserver) Created(contractsorm.Event) error      { return nil }
func (o *restoreEventObserver) Updated(contractsorm.Event) error      { return nil }
func (o *restoreEventObserver) Deleted(contractsorm.Event) error      { return nil }
func (o *restoreEventObserver) ForceDeleted(contractsorm.Event) error { return nil }

func (o *restoreEventObserver) Restoring(contractsorm.Event) error {
	o.events = append(o.events, contractsorm.EventRestoring)
	if o.cancelRestoring {
		return errRestoreCanceled
	}
	return nil
}

func (o *restoreEventObserver) Restored(contractsorm.Event) error {
	o.events = append(o.events, contractsorm.EventRestored)
	return nil
}

func registerSoftDeleteObserver(t *testing.T, query contractsorm.Query, model any, observer contractsorm.Observer) {
	t.Helper()

	obs, ok := query.(contractsorm.QueryWithObserver)
	require.True(t, ok, "the ORM query must support Observe")
	obs.Observe(model, observer)
}

func softDeletingSchema(t *testing.T, query contractsorm.Query) {
	t.Helper()

	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement, name text not null, created_at datetime, updated_at datetime, deleted_at datetime)`,
	)
}

// seedActiveAndTrashedUsers inserts one active row and one soft-deleted row into users.
func seedActiveAndTrashedUsers(t *testing.T, query contractsorm.Query) (active softDeletingUser, trashed softDeletingUser) {
	t.Helper()

	active = softDeletingUser{Name: "active"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&active))

	trashed = softDeletingUser{Name: "trashed"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&trashed))
	_, err := cloneRelationQuery(t, query).Delete(&trashed)
	require.NoError(t, err)

	return active, trashed
}

// --- DatabaseSoftDeletingScopeTest ports -------------------------------------

func TestSoftDeletingScope_ApplyingScopeToABuilder(t *testing.T) {
	query := newRelationQuery(t)
	softDeletingSchema(t, query)
	active, trashed := seedActiveAndTrashedUsers(t, query)

	var users []softDeletingUser
	defaultSQL := cloneRelationQuery(t, query).Model(&softDeletingUser{}).ToSql().Get(&users)
	assert.Equal(t, `select * from "users" where "users"."deleted_at" is null`, defaultSQL)

	require.NoError(t, cloneRelationQuery(t, query).Model(&softDeletingUser{}).OrderBy("id").Get(&users))
	require.Len(t, users, 1)
	assert.Equal(t, active.ID, users[0].ID)

	// Removing contractsorm.SoftDeletingScope drops the automatic "deleted_at is null" predicate
	// while preserving any other mounted scope.
	unscopedSQL := cloneRelationQuery(t, query).
		Model(&softDeletingUser{}).
		RemoveScope(contractsorm.SoftDeletingScope).
		ToSql().
		Get(&users)
	assert.Equal(t, `select * from "users"`, unscopedSQL)

	var allUsers []softDeletingUser
	require.NoError(t, cloneRelationQuery(t, query).
		Model(&softDeletingUser{}).
		RemoveScope(contractsorm.SoftDeletingScope).
		OrderBy("id").
		Get(&allUsers))
	require.Len(t, allUsers, 2)
	assert.Equal(t, active.ID, allUsers[0].ID)
	assert.Equal(t, trashed.ID, allUsers[1].ID)
	assert.True(t, allUsers[1].DeletedAt.Valid)
}

func TestSoftDeletingScope_RestoreExtension(t *testing.T) {
	// Laravel's SoftDeletingScope::addRestore registers Builder::restore() as:
	//   $builder->withTrashed();
	//   return $builder->update([$builder->getModel()->getDeletedAtColumn() => null]);
	// Calling Restore() on a builder query must therefore implicitly apply WithTrashed() and clear
	// deleted_at back to NULL on matching soft-deleted rows without requiring the caller to chain
	// WithTrashed() manually beforehand.
	query := newRelationQuery(t)
	softDeletingSchema(t, query)
	active, trashed := seedActiveAndTrashedUsers(t, query)

	res, err := cloneRelationQuery(t, query).
		Model(&softDeletingUser{}).
		Where("id", trashed.ID).
		Restore()
	require.NoError(t, err)
	assert.Equal(t, int64(1), res.RowsAffected)

	var visible []softDeletingUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&softDeletingUser{}).OrderBy("id").Get(&visible))
	require.Len(t, visible, 2)
	assert.Equal(t, active.ID, visible[0].ID)
	assert.Equal(t, trashed.ID, visible[1].ID)
	assert.False(t, visible[1].DeletedAt.Valid)
}

func TestSoftDeletingScope_WithTrashedExtension(t *testing.T) {
	query := newRelationQuery(t)
	softDeletingSchema(t, query)
	active, trashed := seedActiveAndTrashedUsers(t, query)

	var users []softDeletingUser
	sqlStr := cloneRelationQuery(t, query).Model(&softDeletingUser{}).WithTrashed().ToSql().Get(&users)
	assert.Equal(t, `select * from "users"`, sqlStr)

	// WithTrashed removes only SoftDeletingScope, leaving other mounted global scopes intact.
	scopedSQL := cloneRelationQuery(t, query).
		Model(&softDeletingUser{}).
		ApplyScope("named_filter", func(q contractsorm.Query) contractsorm.Query {
			return q.Where("name", "!=", "excluded")
		}).
		WithTrashed().
		ToSql().
		Get(&users)
	assert.Equal(t, `select * from "users" where "name" != ?`, scopedSQL)

	require.NoError(t, cloneRelationQuery(t, query).Model(&softDeletingUser{}).WithTrashed().OrderBy("id").Get(&users))
	require.Len(t, users, 2)
	assert.Equal(t, active.ID, users[0].ID)
	assert.False(t, users[0].DeletedAt.Valid)
	assert.Equal(t, trashed.ID, users[1].ID)
	assert.True(t, users[1].DeletedAt.Valid)
}

func TestSoftDeletingScope_OnlyTrashedExtension(t *testing.T) {
	query := newRelationQuery(t)
	softDeletingSchema(t, query)
	_, trashed := seedActiveAndTrashedUsers(t, query)

	var users []softDeletingUser
	sqlStr := cloneRelationQuery(t, query).Model(&softDeletingUser{}).OnlyTrashed().ToSql().Get(&users)
	assert.Equal(t, `select * from "users" where "users"."deleted_at" is not null`, sqlStr)

	require.NoError(t, cloneRelationQuery(t, query).Model(&softDeletingUser{}).OnlyTrashed().Get(&users))
	require.Len(t, users, 1)
	assert.Equal(t, trashed.ID, users[0].ID)
	assert.True(t, users[0].DeletedAt.Valid)
}

func TestSoftDeletingScope_WithoutTrashedExtension(t *testing.T) {
	query := newRelationQuery(t)
	softDeletingSchema(t, query)
	active, _ := seedActiveAndTrashedUsers(t, query)

	var users []softDeletingUser
	directSQL := cloneRelationQuery(t, query).Model(&softDeletingUser{}).WithoutTrashed().ToSql().Get(&users)
	assert.Equal(t, `select * from "users" where "users"."deleted_at" is null`, directSQL)

	// Chaining WithoutTrashed() after WithTrashed() restores the explicit "deleted_at is null" filter.
	chainedSQL := cloneRelationQuery(t, query).
		Model(&softDeletingUser{}).
		WithTrashed().
		WithoutTrashed().
		ToSql().
		Get(&users)
	assert.Equal(t, `select * from "users" where "users"."deleted_at" is null`, chainedSQL)

	require.NoError(t, cloneRelationQuery(t, query).
		Model(&softDeletingUser{}).
		WithTrashed().
		WithoutTrashed().
		Get(&users))
	require.Len(t, users, 1)
	assert.Equal(t, active.ID, users[0].ID)
	assert.False(t, users[0].DeletedAt.Valid)
}

// --- DatabaseSoftDeletingTraitTest ports -------------------------------------

func TestSoftDeletingTrait_DeleteSetsSoftDeletedColumn(t *testing.T) {
	query := newRelationQuery(t)
	softDeletingSchema(t, query)

	createdTime := carbon.Parse("2025-01-10 08:00:00")
	deletedTime := carbon.Parse("2025-01-10 09:30:00")
	carbon.SetTestNow(createdTime)
	t.Cleanup(carbon.ClearTestNow)

	user := softDeletingUser{Name: "Taylor"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))
	require.NotZero(t, user.ID)

	// Advance clock so soft-delete stamping of both deleted_at and updated_at is observable.
	carbon.SetTestNow(deletedTime)
	res, err := cloneRelationQuery(t, query).Delete(&user)
	require.NoError(t, err)
	assert.Equal(t, int64(1), res.RowsAffected)

	// Default scope hides the row, while WithTrashed() finds it in DB with deleted_at and updated_at stamped.
	visibleCount, err := cloneRelationQuery(t, query).Model(&softDeletingUser{}).Where("id", user.ID).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(0), visibleCount)

	var trashedRow softDeletingUser
	require.NoError(t, cloneRelationQuery(t, query).WithTrashed().Find(&trashedRow, user.ID))
	require.True(t, trashedRow.DeletedAt.Valid)
	assert.Equal(t, deletedTime.ToDateTimeString(), carbon.FromStdTime(trashedRow.DeletedAt.Time).ToDateTimeString())
	require.NotNil(t, trashedRow.UpdatedAt)
	assert.Equal(t, deletedTime.ToDateTimeString(), trashedRow.UpdatedAt.ToDateTimeString())

	// When timestamps are disabled on the model/query, Delete stamps deleted_at without touching updated_at.
	carbon.SetTestNow(createdTime)
	noTsUser := softDeletingUser{Name: "Abigail"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&noTsUser))

	carbon.SetTestNow(deletedTime)
	noTsQuery := cloneRelationQuery(t, query)
	require.NoError(t, noTsQuery.WithoutTimestamps(func() error {
		_, delErr := noTsQuery.Delete(&noTsUser)
		return delErr
	}))

	var noTsTrashed softDeletingUser
	require.NoError(t, cloneRelationQuery(t, query).WithTrashed().Find(&noTsTrashed, noTsUser.ID))
	require.True(t, noTsTrashed.DeletedAt.Valid)
	assert.Equal(t, deletedTime.ToDateTimeString(), carbon.FromStdTime(noTsTrashed.DeletedAt.Time).ToDateTimeString())
	require.NotNil(t, noTsTrashed.UpdatedAt)
	assert.Equal(t, createdTime.ToDateTimeString(), noTsTrashed.UpdatedAt.ToDateTimeString())
}

func TestSoftDeletingTrait_Restore(t *testing.T) {
	query := newRelationQuery(t)
	softDeletingSchema(t, query)

	user := softDeletingUser{Name: "Taylor"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))
	_, err := cloneRelationQuery(t, query).Delete(&user)
	require.NoError(t, err)

	observer := &restoreEventObserver{}
	registerSoftDeleteObserver(t, query, &softDeletingUser{}, observer)

	res, err := cloneRelationQuery(t, query).Restore(&user)
	require.NoError(t, err)
	assert.Equal(t, int64(1), res.RowsAffected)
	assert.Equal(t, []contractsorm.EventType{
		contractsorm.EventRestoring,
		contractsorm.EventRestored,
	}, observer.events)

	var restored softDeletingUser
	require.NoError(t, cloneRelationQuery(t, query).Find(&restored, user.ID))
	assert.Equal(t, user.ID, restored.ID)
	assert.False(t, restored.DeletedAt.Valid, "Restore must set deleted_at back to NULL")
}

func TestSoftDeletingTrait_RestoreCancel(t *testing.T) {
	query := newRelationQuery(t)
	softDeletingSchema(t, query)

	user := softDeletingUser{Name: "Taylor"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))
	_, err := cloneRelationQuery(t, query).Delete(&user)
	require.NoError(t, err)

	observer := &restoreEventObserver{cancelRestoring: true}
	registerSoftDeleteObserver(t, query, &softDeletingUser{}, observer)

	// Test both direct Restore(&user) and WithTrashed().Restore(&user): in both cases returning an
	// error from EventRestoring must abort before the UPDATE executes and must not fire EventRestored.
	res, err := cloneRelationQuery(t, query).Restore(&user)
	require.ErrorIs(t, err, errRestoreCanceled)
	assert.Nil(t, res)
	assert.Equal(t, []contractsorm.EventType{contractsorm.EventRestoring}, observer.events)

	visibleCount, err := cloneRelationQuery(t, query).Model(&softDeletingUser{}).Where("id", user.ID).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(0), visibleCount)

	var stillTrashed softDeletingUser
	require.NoError(t, cloneRelationQuery(t, query).OnlyTrashed().Find(&stillTrashed, user.ID))
	assert.Equal(t, user.ID, stillTrashed.ID)
	assert.True(t, stillTrashed.DeletedAt.Valid)

	observer.events = nil
	res, err = cloneRelationQuery(t, query).WithTrashed().Restore(&user)
	require.ErrorIs(t, err, errRestoreCanceled)
	assert.Nil(t, res)
	assert.Equal(t, []contractsorm.EventType{contractsorm.EventRestoring}, observer.events)

	// Row must still remain soft-deleted in the database.
	visibleCount, err = cloneRelationQuery(t, query).Model(&softDeletingUser{}).Where("id", user.ID).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(0), visibleCount)

	stillTrashed = softDeletingUser{}
	require.NoError(t, cloneRelationQuery(t, query).OnlyTrashed().Find(&stillTrashed, user.ID))
	assert.Equal(t, user.ID, stillTrashed.ID)
	assert.True(t, stillTrashed.DeletedAt.Valid)
}
