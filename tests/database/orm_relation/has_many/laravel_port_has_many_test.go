package has_many

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
)

// --- models ------------------------------------------------------------------

type hasManyUser struct {
	ID    uint64         `gorm:"column:id;primaryKey;autoIncrement"`
	Items []*hasManyItem `gorm:"-"`
}

func (hasManyUser) TableName() string { return "users" }

func (hasManyUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Items": contractsorm.HasMany{Related: &hasManyItem{}, ForeignKey: "foreign_key"},
	}
}

type hasManyItem struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	ForeignKey uint64 `gorm:"column:foreign_key"`
	Name       string `gorm:"column:name"`
	Label      string `gorm:"column:label"`
}

func (hasManyItem) TableName() string { return "items" }

type hasManyStringUser struct {
	ID    string               `gorm:"column:id;primaryKey"`
	Items []*hasManyStringItem `gorm:"-"`
}

func (hasManyStringUser) TableName() string { return "string_users" }

func (hasManyStringUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Items": contractsorm.HasMany{Related: &hasManyStringItem{}, ForeignKey: "foreign_key", LocalKey: "id"},
	}
}

type hasManyStringItem struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	ForeignKey string `gorm:"column:foreign_key"`
	Name       string `gorm:"column:name"`
}

func (hasManyStringItem) TableName() string { return "string_items" }

// --- schema and seeding ------------------------------------------------------

func hasManySchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table users (id integer primary key autoincrement)`,
		`create table items (id integer primary key autoincrement, foreign_key integer, name text, label text)`,
	)
}

func hasManySeedUser(t *testing.T, tx *contractsorm.Tx, id uint64) hasManyUser {
	t.Helper()

	user := hasManyUser{ID: id}
	require.NoError(t, cloneEngineQuery(t, tx).Model(&user).Create(map[string]any{"id": id}))

	return user
}

func hasManySeedItem(t *testing.T, tx *contractsorm.Tx, user *hasManyUser, item hasManyItem) hasManyItem {
	t.Helper()

	require.NoError(t, tx.HasMany[hasManyItem](user, "Items").Create(&item))

	return item
}

func hasManyAllItems(t *testing.T, tx *contractsorm.Tx) []hasManyItem {
	t.Helper()

	items, err := tx.Query[hasManyItem]().Get()
	require.NoError(t, err)

	return items
}

// --- ports of the corpus -----------------------------------------------------

func TestHasMany_MakeMethodDoesNotSaveNewModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)

	item, err := tx.HasMany[hasManyItem](&user, "Items").Make(map[string]any{"name": "taylor"})
	require.NoError(t, err)
	require.NotNil(t, item)

	assert.Equal(t, "taylor", item.Name)
	assert.Equal(t, uint64(1), item.ForeignKey)
	assert.Zero(t, item.ID, "make must not persist the instance")
	assert.Empty(t, hasManyAllItems(t, tx), "make must not insert a row")
}

func TestHasMany_MakeManyCreatesARelatedModelForEachRecord(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)

	items, err := tx.HasMany[hasManyItem](&user, "Items").MakeMany(
		[]map[string]any{{"name": "taylor"}, {"name": "colin"}})
	require.NoError(t, err)

	require.Len(t, items, 2, "one unsaved instance per record, in record order")
	assert.Equal(t, "taylor", items[0].Name)
	assert.Equal(t, "colin", items[1].Name)
	assert.Equal(t, uint64(1), items[0].ForeignKey)
	assert.Equal(t, uint64(1), items[1].ForeignKey)
	assert.Zero(t, items[0].ID)
	assert.Zero(t, items[1].ID)
	assert.Empty(t, hasManyAllItems(t, tx), "makeMany must not insert any row")
}

func TestHasMany_CreateMethodProperlyCreatesNewModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)

	created := hasManyItem{Name: "taylor"}
	require.NoError(t, tx.HasMany[hasManyItem](&user, "Items").Create(&created))

	assert.NotZero(t, created.ID)
	assert.Equal(t, "taylor", created.Name)
	assert.Equal(t, uint64(1), created.ForeignKey)

	rows := hasManyAllItems(t, tx)
	require.Len(t, rows, 1)
	assert.Equal(t, "taylor", rows[0].Name)
	assert.Equal(t, uint64(1), rows[0].ForeignKey)
}

func TestHasMany_ForceCreateMethodProperlyCreatesNewModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)

	created := hasManyItem{Name: "taylor"}
	require.NoError(t, tx.HasMany[hasManyItem](&user, "Items").ForceCreate(&created))

	assert.NotZero(t, created.ID)
	assert.Equal(t, "taylor", created.Name)
	assert.Equal(t, uint64(1), created.ForeignKey)

	rows := hasManyAllItems(t, tx)
	require.Len(t, rows, 1)
	assert.Equal(t, "taylor", rows[0].Name)
	assert.Equal(t, uint64(1), rows[0].ForeignKey)
}

func TestHasMany_FindOrNewMethodFindsModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)
	seeded := hasManySeedItem(t, tx, &user, hasManyItem{Name: "taylor"})

	dest, err := tx.HasMany[hasManyItem](&user, "Items").FindOrNew(seeded.ID)
	require.NoError(t, err)
	require.NotNil(t, dest)

	assert.Equal(t, seeded.ID, dest.ID)
	assert.Equal(t, "taylor", dest.Name)
	assert.Equal(t, uint64(1), dest.ForeignKey)

	assert.Len(t, hasManyAllItems(t, tx), 1)
}

func TestHasMany_FindOrNewMethodReturnsNewModelWithForeignKeySet(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)

	dest, err := tx.HasMany[hasManyItem](&user, "Items").FindOrNew(uint64(999))
	require.NoError(t, err)
	require.NotNil(t, dest)

	assert.Zero(t, dest.ID)
	assert.Equal(t, uint64(1), dest.ForeignKey)

	assert.Empty(t, hasManyAllItems(t, tx))
}

func TestHasMany_FirstOrNewMethodFindsFirstModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)
	seeded := hasManySeedItem(t, tx, &user, hasManyItem{Name: "taylor"})

	dest, err := tx.HasMany[hasManyItem](&user, "Items").FirstOrNew(map[string]any{"name": "taylor"})
	require.NoError(t, err)
	require.NotNil(t, dest)

	assert.Equal(t, seeded.ID, dest.ID)
	assert.Equal(t, "taylor", dest.Name)
	assert.Equal(t, uint64(1), dest.ForeignKey)

	assert.Len(t, hasManyAllItems(t, tx), 1)
}

func TestHasMany_FirstOrNewMethodWithValuesFindsFirstModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)
	seeded := hasManySeedItem(t, tx, &user, hasManyItem{Name: "taylor"})

	dest, err := tx.HasMany[hasManyItem](&user, "Items").FirstOrNew(map[string]any{"name": "taylor"}, map[string]any{"label": "qux"})
	require.NoError(t, err)
	require.NotNil(t, dest)

	assert.Equal(t, seeded.ID, dest.ID)
	assert.Equal(t, "taylor", dest.Name)
	assert.Empty(t, dest.Label, "the values are not applied to a found model")

	assert.Len(t, hasManyAllItems(t, tx), 1)
}

func TestHasMany_FirstOrNewMethodReturnsNewModelWithForeignKeySet(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)

	dest, err := tx.HasMany[hasManyItem](&user, "Items").FirstOrNew(map[string]any{"name": "taylor"})
	require.NoError(t, err)
	require.NotNil(t, dest)

	assert.Equal(t, "taylor", dest.Name)
	assert.Equal(t, uint64(1), dest.ForeignKey)
	assert.Zero(t, dest.ID, "the new instance must not be persisted")
	assert.Empty(t, hasManyAllItems(t, tx))
}

func TestHasMany_FirstOrNewMethodWithValuesCreatesNewModelWithForeignKeySet(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)

	dest, err := tx.HasMany[hasManyItem](&user, "Items").FirstOrNew(
		map[string]any{"name": "taylor"}, map[string]any{"label": "qux"})
	require.NoError(t, err)
	require.NotNil(t, dest)

	assert.Equal(t, "taylor", dest.Name)
	assert.Equal(t, "qux", dest.Label)
	assert.Equal(t, uint64(1), dest.ForeignKey)
	assert.Zero(t, dest.ID)
	assert.Empty(t, hasManyAllItems(t, tx))
}

func TestHasMany_FirstOrCreateMethodFindsFirstModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)
	seeded := hasManySeedItem(t, tx, &user, hasManyItem{Name: "taylor"})

	dest, err := tx.HasMany[hasManyItem](&user, "Items").FirstOrCreate(map[string]any{"name": "taylor"})
	require.NoError(t, err)
	require.NotNil(t, dest)

	assert.Equal(t, seeded.ID, dest.ID)
	assert.Equal(t, "taylor", dest.Name)
	assert.Equal(t, uint64(1), dest.ForeignKey)

	assert.Len(t, hasManyAllItems(t, tx), 1)
}

func TestHasMany_FirstOrCreateMethodWithValuesFindsFirstModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)
	seeded := hasManySeedItem(t, tx, &user, hasManyItem{Name: "taylor"})

	dest, err := tx.HasMany[hasManyItem](&user, "Items").FirstOrCreate(map[string]any{"name": "taylor"}, map[string]any{"label": "qux"})
	require.NoError(t, err)
	require.NotNil(t, dest)

	assert.Equal(t, seeded.ID, dest.ID)
	assert.Equal(t, "taylor", dest.Name)
	assert.Empty(t, dest.Label, "the values are not applied to a found model")

	assert.Len(t, hasManyAllItems(t, tx), 1)
}

func TestHasMany_FirstOrCreateMethodCreatesNewModelWithForeignKeySet(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)

	dest, err := tx.HasMany[hasManyItem](&user, "Items").FirstOrCreate(map[string]any{"name": "taylor"})
	require.NoError(t, err)
	require.NotNil(t, dest)

	require.NotZero(t, dest.ID, "the created row's key must be read back")
	assert.Equal(t, uint64(1), dest.ForeignKey)

	rows := hasManyAllItems(t, tx)
	require.Len(t, rows, 1)
	assert.Equal(t, "taylor", rows[0].Name)
	assert.Equal(t, uint64(1), rows[0].ForeignKey)
}

func TestHasMany_FirstOrCreateMethodWithValuesCreatesNewModelWithForeignKeySet(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)

	dest, err := tx.HasMany[hasManyItem](&user, "Items").FirstOrCreate(
		map[string]any{"name": "taylor"}, map[string]any{"label": "qux"})
	require.NoError(t, err)
	require.NotNil(t, dest)

	require.NotZero(t, dest.ID)
	assert.Equal(t, "qux", dest.Label, "values are overlaid on the created instance")
	assert.Equal(t, uint64(1), dest.ForeignKey)

	rows := hasManyAllItems(t, tx)
	require.Len(t, rows, 1)
	assert.Equal(t, "taylor", rows[0].Name)
	assert.Equal(t, "qux", rows[0].Label)
	assert.Equal(t, uint64(1), rows[0].ForeignKey)
}

func TestHasMany_CreateOrFirstMethodWithValuesFindsFirstModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)
	runRelationSchema(t, tx, `create unique index items_foreign_key_name_unique on items (foreign_key, name)`)
	seeded := hasManySeedItem(t, tx, &user, hasManyItem{Name: "taylor", Label: "bar"})

	dest, err := tx.HasMany[hasManyItem](&user, "Items").CreateOrFirst(
		map[string]any{"name": "taylor"}, map[string]any{"label": "qux"})
	require.NoError(t, err)
	require.NotNil(t, dest)

	assert.Equal(t, seeded.ID, dest.ID, "the insert lost the race and the write-PDO re-read returned the winner")
	assert.Equal(t, "bar", dest.Label, "the values live on the insert; the winning row comes back untouched")
	assert.Len(t, hasManyAllItems(t, tx), 1)
}

func TestHasMany_CreateOrFirstMethodCreatesNewModelWithForeignKeySet(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)

	dest, err := tx.HasMany[hasManyItem](&user, "Items").CreateOrFirst(map[string]any{"name": "taylor"})
	require.NoError(t, err)
	require.NotNil(t, dest)

	require.NotZero(t, dest.ID, "a successful insert returns the created model")
	assert.Equal(t, uint64(1), dest.ForeignKey)

	rows := hasManyAllItems(t, tx)
	require.Len(t, rows, 1)
	assert.Equal(t, "taylor", rows[0].Name)
	assert.Equal(t, uint64(1), rows[0].ForeignKey)
}

func TestHasMany_CreateOrFirstMethodWithValuesCreatesNewModelWithForeignKeySet(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)

	dest, err := tx.HasMany[hasManyItem](&user, "Items").CreateOrFirst(
		map[string]any{"name": "taylor"}, map[string]any{"label": "qux"})
	require.NoError(t, err)
	require.NotNil(t, dest)

	require.NotZero(t, dest.ID)
	assert.Equal(t, "qux", dest.Label, "values are part of the insert")
	assert.Equal(t, uint64(1), dest.ForeignKey)

	rows := hasManyAllItems(t, tx)
	require.Len(t, rows, 1)
	assert.Equal(t, "taylor", rows[0].Name)
	assert.Equal(t, "qux", rows[0].Label)
}

func TestHasMany_UpdateOrCreateMethodFindsFirstModelAndUpdates(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)
	seeded := hasManySeedItem(t, tx, &user, hasManyItem{Name: "taylor"})

	dest, err := tx.HasMany[hasManyItem](&user, "Items").UpdateOrCreate(map[string]any{"name": "taylor"}, map[string]any{"label": "bar"})
	require.NoError(t, err)
	require.NotNil(t, dest)

	assert.Equal(t, seeded.ID, dest.ID)
	assert.Equal(t, "bar", dest.Label)

	rows := hasManyAllItems(t, tx)
	require.Len(t, rows, 1)
	assert.Equal(t, seeded.ID, rows[0].ID)
	assert.Equal(t, "bar", rows[0].Label)
}

func TestHasMany_UpdateOrCreateMethodCreatesNewModelWithForeignKeySet(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)

	dest, err := tx.HasMany[hasManyItem](&user, "Items").UpdateOrCreate(
		map[string]any{"name": "taylor"}, map[string]any{"label": "bar"})
	require.NoError(t, err)
	require.NotNil(t, dest)

	require.NotZero(t, dest.ID, "the created row's key must be read back")
	assert.Equal(t, "bar", dest.Label)

	rows := hasManyAllItems(t, tx)
	require.Len(t, rows, 1)
	assert.Equal(t, "taylor", rows[0].Name)
	assert.Equal(t, "bar", rows[0].Label)
	assert.Equal(t, uint64(1), rows[0].ForeignKey)
}

func TestHasMany_RelationUpsertFillsForeignKey(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)
	runRelationSchema(t, tx, `create unique index items_name_unique on items (name)`)

	_, err := tx.HasMany[hasManyItem](&user, "Items").Upsert(
		[]map[string]any{{"name": "foo3", "label": "bar"}}, []string{"name"}, []string{"label"})
	require.NoError(t, err)

	stored, err := tx.Query[hasManyItem]().Where("name", "foo3").First()
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, "bar", stored.Label)
	assert.Equal(t, uint64(1), stored.ForeignKey, "upsert must fill the parent key into every row")

	_, err = tx.HasMany[hasManyItem](&user, "Items").Upsert(
		[]map[string]any{{"name": "foo3", "label": "bar"}, {"label": "bar2", "name": "foo2"}},
		[]string{"name"}, []string{"label"})
	require.NoError(t, err)

	stored, err = tx.Query[hasManyItem]().Where("name", "foo3").First()
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, "bar", stored.Label)
	assert.Equal(t, uint64(1), stored.ForeignKey)

	second, err := tx.Query[hasManyItem]().Where("name", "foo2").First()
	require.NoError(t, err)
	require.NotNil(t, second)
	assert.Equal(t, "bar2", second.Label)
	assert.Equal(t, uint64(1), second.ForeignKey)
	assert.Len(t, hasManyAllItems(t, tx), 2)
}

func TestHasMany_RelationIsProperlyInitialized(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	hasManySeedUser(t, tx, 1)

	found, err := tx.Query[hasManyUser]().With("Items").Get()
	require.NoError(t, err)
	require.Len(t, found, 1)

	assert.NotNil(t, found[0].Items)
	assert.Empty(t, found[0].Items)
}

func TestHasMany_EagerConstraintsAreProperlyAdded(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)

	user1 := hasManySeedUser(t, tx, 1)
	user2 := hasManySeedUser(t, tx, 2)

	item1 := hasManySeedItem(t, tx, &user1, hasManyItem{Name: "one"})
	item2 := hasManySeedItem(t, tx, &user2, hasManyItem{Name: "two"})
	require.NoError(t, tx.Query[hasManyItem]().Create(&hasManyItem{ForeignKey: 3, Name: "unmatched"}))

	ctx := databasedb.EnableQueryLog(context.Background())

	found, err := tx.WithContext(ctx).Query[hasManyUser]().With("Items").OrderBy("id", "asc").Get()
	require.NoError(t, err)
	require.Len(t, found, 2)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the parent read and the eager IN read")
	assert.Equal(t, `select * from "items" where "items"."foreign_key" in (1, 2)`, logs[1].Query)

	require.Len(t, found[0].Items, 1)
	assert.Equal(t, item1.ID, found[0].Items[0].ID)
	assert.Equal(t, uint64(1), found[0].Items[0].ForeignKey)

	require.Len(t, found[1].Items, 1)
	assert.Equal(t, item2.ID, found[1].Items[0].ID)
	assert.Equal(t, uint64(2), found[1].Items[0].ForeignKey)
}

func TestHasMany_EagerConstraintsAreProperlyAddedWithStringKey(t *testing.T) {
	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table string_users (id text primary key)`,
		`create table string_items (id integer primary key autoincrement, foreign_key text, name text)`,
	)

	require.NoError(t, tx.Query[hasManyStringUser]().Create(&hasManyStringUser{ID: "user-1"}))
	require.NoError(t, tx.Query[hasManyStringUser]().Create(&hasManyStringUser{ID: "user-2"}))

	item1 := hasManyStringItem{ForeignKey: "user-1", Name: "one"}
	item2 := hasManyStringItem{ForeignKey: "user-2", Name: "two"}
	require.NoError(t, tx.Query[hasManyStringItem]().Create(&item1))
	require.NoError(t, tx.Query[hasManyStringItem]().Create(&item2))
	require.NoError(t, tx.Query[hasManyStringItem]().Create(&hasManyStringItem{ForeignKey: "user-3", Name: "unmatched"}))

	ctx := databasedb.EnableQueryLog(context.Background())

	found, err := tx.WithContext(ctx).Query[hasManyStringUser]().With("Items").OrderBy("id", "asc").Get()
	require.NoError(t, err)
	require.Len(t, found, 2)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the parent read and the string-keyed eager IN read")
	assert.Equal(t, `select * from "string_items" where "string_items"."foreign_key" in ('user-1', 'user-2')`, logs[1].Query)

	require.Len(t, found[0].Items, 1)
	assert.Equal(t, item1.ID, found[0].Items[0].ID)
	assert.Equal(t, "user-1", found[0].Items[0].ForeignKey)

	require.Len(t, found[1].Items, 1)
	assert.Equal(t, item2.ID, found[1].Items[0].ID)
	assert.Equal(t, "user-2", found[1].Items[0].ForeignKey)
}

func TestHasMany_ModelsAreProperlyMatchedToParents(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)

	user1 := hasManySeedUser(t, tx, 1)
	user2 := hasManySeedUser(t, tx, 2)
	hasManySeedUser(t, tx, 3)

	result1 := hasManySeedItem(t, tx, &user1, hasManyItem{Name: "one"})
	result2 := hasManySeedItem(t, tx, &user2, hasManyItem{Name: "two"})
	result3 := hasManySeedItem(t, tx, &user2, hasManyItem{Name: "three"})

	found, err := tx.Query[hasManyUser]().With("Items").Get()
	require.NoError(t, err)
	require.Len(t, found, 3)

	require.Len(t, found[0].Items, 1)
	assert.Equal(t, result1.ID, found[0].Items[0].ID)
	assert.Equal(t, uint64(1), found[0].Items[0].ForeignKey)

	require.Len(t, found[1].Items, 2)
	assert.Equal(t, result2.ID, found[1].Items[0].ID)
	assert.Equal(t, result3.ID, found[1].Items[1].ID)
	assert.Equal(t, uint64(2), found[1].Items[0].ForeignKey)
	assert.Equal(t, uint64(2), found[1].Items[1].ForeignKey)

	assert.Empty(t, found[2].Items)
}

func TestHasMany_CreateManyCreatesARelatedModelForEachRecord(t *testing.T) {
	tx := newRelationQuery(t)
	hasManySchema(t, tx)
	user := hasManySeedUser(t, tx, 1)

	instances := []hasManyItem{{Name: "taylor"}, {Name: "colin"}}
	require.NoError(t, tx.HasMany[hasManyItem](&user, "Items").CreateMany(instances))

	require.Len(t, instances, 2)
	assert.NotZero(t, instances[0].ID)
	assert.Equal(t, "taylor", instances[0].Name)
	assert.Equal(t, uint64(1), instances[0].ForeignKey)
	assert.NotZero(t, instances[1].ID)
	assert.Equal(t, "colin", instances[1].Name)
	assert.Equal(t, uint64(1), instances[1].ForeignKey)

	rows := hasManyAllItems(t, tx)
	require.Len(t, rows, 2)
	assert.Equal(t, instances[0].ID, rows[0].ID)
	assert.Equal(t, instances[1].ID, rows[1].ID)
}
