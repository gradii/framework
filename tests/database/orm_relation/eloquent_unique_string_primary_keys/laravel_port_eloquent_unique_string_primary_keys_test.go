package eloquent_unique_string_primary_keys

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/support/str"
)

// This file ports Laravel's tests/Integration/Database/EloquentUniqueStringPrimaryKeysTest.php
// (12.x) onto the framework ORM: all 9 upstream tests, kept in corpus order, against SQLite.

// --- models & observers ------------------------------------------------------

// modelWithUuidPrimaryKey ports ModelWithUuidPrimaryKey ($table = 'users', HasUuids,
// uniqueIds = [$this->getKeyName(), 'foo', 'bar']).
type modelWithUuidPrimaryKey struct {
	databaseorm.HasUuids
	databaseorm.Timestamps

	ID  string `gorm:"column:id;primaryKey"`
	Foo string `gorm:"column:foo"`
	Bar string `gorm:"column:bar"`
}

func (modelWithUuidPrimaryKey) TableName() string { return "users" }

func (modelWithUuidPrimaryKey) UniqueIds() []string {
	return []string{"id", "foo", "bar"}
}

// modelUpsertWithUuidPrimaryKey ports ModelUpsertWithUuidPrimaryKey ($table = 'foo', HasUuids,
// uniqueIds = [$this->getKeyName()]).
type modelUpsertWithUuidPrimaryKey struct {
	databaseorm.HasUuids
	databaseorm.Timestamps

	ID    string `gorm:"column:id;primaryKey"`
	Email string `gorm:"column:email"`
	Name  string `gorm:"column:name"`
}

func (modelUpsertWithUuidPrimaryKey) TableName() string { return "foo" }

func (modelUpsertWithUuidPrimaryKey) UniqueIds() []string {
	return []string{"id"}
}

// modelWithUlidPrimaryKey ports ModelWithUlidPrimaryKey ($table = 'posts', HasUlids,
// uniqueIds = [$this->getKeyName(), 'foo', 'bar']).
type modelWithUlidPrimaryKey struct {
	databaseorm.HasUlids
	databaseorm.Timestamps

	ID  string `gorm:"column:id;primaryKey"`
	Foo string `gorm:"column:foo"`
	Bar string `gorm:"column:bar"`
}

func (modelWithUlidPrimaryKey) TableName() string { return "posts" }

func (modelWithUlidPrimaryKey) UniqueIds() []string {
	return []string{"id", "foo", "bar"}
}

// modelWithoutUuidPrimaryKey ports ModelWithoutUuidPrimaryKey ($table = 'songs', HasUuids,
// auto-increment integer primary key 'id', uniqueIds = ['foo', 'bar']).
type modelWithoutUuidPrimaryKey struct {
	databaseorm.HasUuids
	databaseorm.Timestamps

	ID  uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	Foo string `gorm:"column:foo"`
	Bar string `gorm:"column:bar"`
}

func (modelWithoutUuidPrimaryKey) TableName() string { return "songs" }

func (modelWithoutUuidPrimaryKey) UniqueIds() []string {
	return []string{"foo", "bar"}
}

// modelWithCustomUuidPrimaryKeyName ports ModelWithCustomUuidPrimaryKeyName ($table = 'pictures',
// HasUuids, $primaryKey = 'uuid', default uniqueIds()).
type modelWithCustomUuidPrimaryKeyName struct {
	databaseorm.HasUuids
	databaseorm.Timestamps

	Uuid string `gorm:"column:uuid;primaryKey"`
}

func (modelWithCustomUuidPrimaryKeyName) TableName() string { return "pictures" }

// uniqueIdEventRecorder records every write-lifecycle event fired on an observed model, allowing
// the *Quietly ports to assert that neither SaveQuietly nor WithoutEvents fires model events while
// unique string IDs are still generated and persisted.
type uniqueIdEventRecorder struct {
	events []contractsorm.EventType
}

func (o *uniqueIdEventRecorder) Saving(contractsorm.Event) error {
	o.events = append(o.events, contractsorm.EventSaving)
	return nil
}

func (o *uniqueIdEventRecorder) Creating(contractsorm.Event) error {
	o.events = append(o.events, contractsorm.EventCreating)
	return nil
}

func (o *uniqueIdEventRecorder) Created(contractsorm.Event) error {
	o.events = append(o.events, contractsorm.EventCreated)
	return nil
}

func (o *uniqueIdEventRecorder) Saved(contractsorm.Event) error {
	o.events = append(o.events, contractsorm.EventSaved)
	return nil
}

func (o *uniqueIdEventRecorder) Updating(contractsorm.Event) error {
	o.events = append(o.events, contractsorm.EventUpdating)
	return nil
}

func (o *uniqueIdEventRecorder) Updated(contractsorm.Event) error {
	o.events = append(o.events, contractsorm.EventUpdated)
	return nil
}

func (o *uniqueIdEventRecorder) Deleted(contractsorm.Event) error      { return nil }
func (o *uniqueIdEventRecorder) ForceDeleted(contractsorm.Event) error { return nil }

func registerUniqueIdObserver(t *testing.T, query contractsorm.Query, model any, observer contractsorm.Observer) {
	t.Helper()

	obs, ok := query.(contractsorm.QueryWithObserver)
	require.True(t, ok, "the ORM query must support Observe")
	obs.Observe(model, observer)
}

// --- schema ------------------------------------------------------------------

func uniqueStringPrimaryKeysSchema(t *testing.T, query contractsorm.Query) {
	t.Helper()

	runRelationSchema(t, query,
		`create table users (id text primary key, foo text not null, bar text not null, created_at datetime, updated_at datetime)`,
		`create table foo (id text primary key, email text not null unique, name text not null, created_at datetime, updated_at datetime)`,
		`create table posts (id text primary key, foo text not null, bar text not null, created_at datetime, updated_at datetime)`,
		`create table songs (id integer primary key autoincrement, foo text not null, bar text not null, created_at datetime, updated_at datetime)`,
		`create table pictures (uuid text primary key, created_at datetime, updated_at datetime)`,
	)
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentUniqueStringPrimaryKeys_ModelWithUuidPrimaryKeyCanBeCreated(t *testing.T) {
	query := newRelationQuery(t)
	uniqueStringPrimaryKeysSchema(t, query)

	user := modelWithUuidPrimaryKey{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	assert.True(t, str.Of(user.ID).IsUuid(), "expected valid UUID for id, got %q", user.ID)
	assert.True(t, str.Of(user.Foo).IsUuid(), "expected valid UUID for foo, got %q", user.Foo)
	assert.True(t, str.Of(user.Bar).IsUuid(), "expected valid UUID for bar, got %q", user.Bar)
	assert.NotEqual(t, user.ID, user.Foo)
	assert.NotEqual(t, user.Foo, user.Bar)

	var reloaded modelWithUuidPrimaryKey
	require.NoError(t, cloneRelationQuery(t, query).Where("id", user.ID).First(&reloaded))
	assert.Equal(t, user.ID, reloaded.ID)
	assert.Equal(t, user.Foo, reloaded.Foo)
	assert.Equal(t, user.Bar, reloaded.Bar)
}

func TestEloquentUniqueStringPrimaryKeys_ModelWithUlidPrimaryKeyCanBeCreated(t *testing.T) {
	query := newRelationQuery(t)
	uniqueStringPrimaryKeysSchema(t, query)

	post := modelWithUlidPrimaryKey{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&post))

	assert.True(t, str.Of(post.ID).IsUlid(), "expected valid ULID for id, got %q", post.ID)
	assert.True(t, str.Of(post.Foo).IsUlid(), "expected valid ULID for foo, got %q", post.Foo)
	assert.True(t, str.Of(post.Bar).IsUlid(), "expected valid ULID for bar, got %q", post.Bar)

	var reloaded modelWithUlidPrimaryKey
	require.NoError(t, cloneRelationQuery(t, query).Where("id", post.ID).First(&reloaded))
	assert.Equal(t, post.ID, reloaded.ID)
	assert.Equal(t, post.Foo, reloaded.Foo)
	assert.Equal(t, post.Bar, reloaded.Bar)
}

func TestEloquentUniqueStringPrimaryKeys_ModelWithoutUuidPrimaryKeyCanBeCreated(t *testing.T) {
	query := newRelationQuery(t)
	uniqueStringPrimaryKeysSchema(t, query)

	song := modelWithoutUuidPrimaryKey{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&song))

	assert.NotZero(t, song.ID)
	assert.True(t, str.Of(song.Foo).IsUuid(), "expected valid UUID for foo, got %q", song.Foo)
	assert.True(t, str.Of(song.Bar).IsUuid(), "expected valid UUID for bar, got %q", song.Bar)

	var reloaded modelWithoutUuidPrimaryKey
	require.NoError(t, cloneRelationQuery(t, query).Where("id", song.ID).First(&reloaded))
	assert.Equal(t, song.ID, reloaded.ID)
	assert.Equal(t, song.Foo, reloaded.Foo)
	assert.Equal(t, song.Bar, reloaded.Bar)
}

func TestEloquentUniqueStringPrimaryKeys_ModelWithCustomUuidPrimaryKeyNameCanBeCreated(t *testing.T) {
	query := newRelationQuery(t)
	uniqueStringPrimaryKeysSchema(t, query)

	picture := modelWithCustomUuidPrimaryKeyName{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&picture))

	assert.True(t, str.Of(picture.Uuid).IsUuid(), "expected valid UUID for uuid, got %q", picture.Uuid)

	var reloaded modelWithCustomUuidPrimaryKeyName
	require.NoError(t, cloneRelationQuery(t, query).Where("uuid", picture.Uuid).First(&reloaded))
	assert.Equal(t, picture.Uuid, reloaded.Uuid)
}

func TestEloquentUniqueStringPrimaryKeys_ModelWithUuidPrimaryKeyCanBeCreatedQuietly(t *testing.T) {
	query := newRelationQuery(t)
	uniqueStringPrimaryKeysSchema(t, query)

	recorder := &uniqueIdEventRecorder{}
	registerUniqueIdObserver(t, query, &modelWithUuidPrimaryKey{}, recorder)

	user := modelWithUuidPrimaryKey{}
	require.NoError(t, cloneRelationQuery(t, query).SaveQuietly(&user))
	assert.Empty(t, recorder.events, "SaveQuietly must not dispatch model events")

	assert.True(t, str.Of(user.ID).IsUuid(), "expected valid UUID for id, got %q", user.ID)
	assert.True(t, str.Of(user.Foo).IsUuid(), "expected valid UUID for foo, got %q", user.Foo)
	assert.True(t, str.Of(user.Bar).IsUuid(), "expected valid UUID for bar, got %q", user.Bar)

	var reloaded modelWithUuidPrimaryKey
	require.NoError(t, cloneRelationQuery(t, query).Where("id", user.ID).First(&reloaded))
	assert.Equal(t, user.ID, reloaded.ID)
	assert.Equal(t, user.Foo, reloaded.Foo)
	assert.Equal(t, user.Bar, reloaded.Bar)
}

func TestEloquentUniqueStringPrimaryKeys_ModelWithUlidPrimaryKeyCanBeCreatedQuietly(t *testing.T) {
	query := newRelationQuery(t)
	uniqueStringPrimaryKeysSchema(t, query)

	recorder := &uniqueIdEventRecorder{}
	registerUniqueIdObserver(t, query, &modelWithUlidPrimaryKey{}, recorder)

	post := modelWithUlidPrimaryKey{}
	require.NoError(t, cloneRelationQuery(t, query).SaveQuietly(&post))
	assert.Empty(t, recorder.events, "SaveQuietly must not dispatch model events")

	assert.True(t, str.Of(post.ID).IsUlid(), "expected valid ULID for id, got %q", post.ID)
	assert.True(t, str.Of(post.Foo).IsUlid(), "expected valid ULID for foo, got %q", post.Foo)
	assert.True(t, str.Of(post.Bar).IsUlid(), "expected valid ULID for bar, got %q", post.Bar)

	var reloaded modelWithUlidPrimaryKey
	require.NoError(t, cloneRelationQuery(t, query).Where("id", post.ID).First(&reloaded))
	assert.Equal(t, post.ID, reloaded.ID)
	assert.Equal(t, post.Foo, reloaded.Foo)
	assert.Equal(t, post.Bar, reloaded.Bar)
}

func TestEloquentUniqueStringPrimaryKeys_ModelWithoutUuidPrimaryKeyCanBeCreatedQuietly(t *testing.T) {
	query := newRelationQuery(t)
	uniqueStringPrimaryKeysSchema(t, query)

	recorder := &uniqueIdEventRecorder{}
	registerUniqueIdObserver(t, query, &modelWithoutUuidPrimaryKey{}, recorder)

	song := modelWithoutUuidPrimaryKey{}
	require.NoError(t, cloneRelationQuery(t, query).SaveQuietly(&song))
	assert.Empty(t, recorder.events, "SaveQuietly must not dispatch model events")

	assert.NotZero(t, song.ID)
	assert.True(t, str.Of(song.Foo).IsUuid(), "expected valid UUID for foo, got %q", song.Foo)
	assert.True(t, str.Of(song.Bar).IsUuid(), "expected valid UUID for bar, got %q", song.Bar)

	var reloaded modelWithoutUuidPrimaryKey
	require.NoError(t, cloneRelationQuery(t, query).Where("id", song.ID).First(&reloaded))
	assert.Equal(t, song.ID, reloaded.ID)
	assert.Equal(t, song.Foo, reloaded.Foo)
	assert.Equal(t, song.Bar, reloaded.Bar)
}

func TestEloquentUniqueStringPrimaryKeys_ModelWithCustomUuidPrimaryKeyNameCanBeCreatedQuietly(t *testing.T) {
	query := newRelationQuery(t)
	uniqueStringPrimaryKeysSchema(t, query)

	recorder := &uniqueIdEventRecorder{}
	registerUniqueIdObserver(t, query, &modelWithCustomUuidPrimaryKeyName{}, recorder)

	picture := modelWithCustomUuidPrimaryKeyName{}
	require.NoError(t, cloneRelationQuery(t, query).SaveQuietly(&picture))
	assert.Empty(t, recorder.events, "SaveQuietly must not dispatch model events")

	assert.True(t, str.Of(picture.Uuid).IsUuid(), "expected valid UUID for uuid, got %q", picture.Uuid)

	var reloaded modelWithCustomUuidPrimaryKeyName
	require.NoError(t, cloneRelationQuery(t, query).Where("uuid", picture.Uuid).First(&reloaded))
	assert.Equal(t, picture.Uuid, reloaded.Uuid)
}

func TestEloquentUniqueStringPrimaryKeys_UpsertWithUuidPrimaryKey(t *testing.T) {
	query := newRelationQuery(t)
	uniqueStringPrimaryKeysSchema(t, query)

	first := modelUpsertWithUuidPrimaryKey{Email: "foo", Name: "bar"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&first))
	require.True(t, str.Of(first.ID).IsUuid())

	second := modelUpsertWithUuidPrimaryKey{Name: "bar1", Email: "foo2"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&second))
	require.True(t, str.Of(second.ID).IsUuid())

	_, err := cloneRelationQuery(t, query).
		Model(&modelUpsertWithUuidPrimaryKey{}).
		Upsert([]map[string]any{
			{"email": "foo3", "name": "bar"},
			{"name": "bar2", "email": "foo2"},
		}, []string{"email"})
	require.NoError(t, err)

	count, err := cloneRelationQuery(t, query).Model(&modelUpsertWithUuidPrimaryKey{}).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(3), count)

	var rows []modelUpsertWithUuidPrimaryKey
	require.NoError(t, cloneRelationQuery(t, query).Model(&modelUpsertWithUuidPrimaryKey{}).OrderBy("email").Get(&rows))
	require.Len(t, rows, 3)

	// Row 0: 'foo' untouched.
	assert.Equal(t, "foo", rows[0].Email)
	assert.Equal(t, "bar", rows[0].Name)
	assert.Equal(t, first.ID, rows[0].ID)
	assert.True(t, str.Of(rows[0].ID).IsUuid())

	// Row 1: 'foo2' updated in place; in Eloquent\Builder::upsert, default $update columns are
	// taken from array_keys(array_first($values)) before addUniqueIdsToUpsertValues injects 'id',
	// so the existing row's UUID primary key is preserved rather than overwritten on conflict.
	assert.Equal(t, "foo2", rows[1].Email)
	assert.Equal(t, "bar2", rows[1].Name)
	assert.True(t, str.Of(rows[1].ID).IsUuid())
	assert.Equal(t, second.ID, rows[1].ID, "upsert without explicit update columns must not overwrite existing row's auto-generated UUID primary key")

	// Row 2: 'foo3' newly inserted with a generated UUID primary key.
	assert.Equal(t, "foo3", rows[2].Email)
	assert.Equal(t, "bar", rows[2].Name)
	assert.True(t, str.Of(rows[2].ID).IsUuid())
}
