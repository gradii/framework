package has_one

import (
	"context"
	"fmt"
	"path/filepath"
	"testing"

	"github.com/gradii/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	frameworkconfig "github.com/gradii/framework/config"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	databasegorm "github.com/gradii/framework/database/gorm"
	"github.com/gradii/framework/support/str"
	"github.com/gradii/framework/testing/utils"
)

// --- models ------------------------------------------------------------------

type hasOneUser struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	Username string `gorm:"column:username"`

	Phone *hasOnePhone `gorm:"-"`
}

func (hasOneUser) TableName() string { return "users" }

func (hasOneUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Phone": contractsorm.HasOne{Related: &hasOnePhone{}, ForeignKey: "foreign_key", LocalKey: "id"},
	}
}

type hasOnePhone struct {
	ID         uint64 `gorm:"column:id;primaryKey;autoIncrement"`
	ForeignKey uint64 `gorm:"column:foreign_key"`
	Name       string `gorm:"column:name"`
}

func (hasOnePhone) TableName() string { return "phones" }

type hasOneDefaultUser struct {
	ID       uint64       `gorm:"column:id;primaryKey;autoIncrement"`
	Username string       `gorm:"column:username"`
	Phone    *hasOnePhone `gorm:"-"`
}

func (hasOneDefaultUser) TableName() string { return "users" }

func (hasOneDefaultUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Phone": contractsorm.HasOne{Related: &hasOnePhone{}, ForeignKey: "foreign_key", LocalKey: "id", WithDefault: true},
	}
}

type hasOneDynamicDefaultUser struct {
	ID       uint64       `gorm:"column:id;primaryKey;autoIncrement"`
	Username string       `gorm:"column:username"`
	Phone    *hasOnePhone `gorm:"-"`
}

func (hasOneDynamicDefaultUser) TableName() string { return "users" }

func (hasOneDynamicDefaultUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Phone": contractsorm.HasOne{
			Related: &hasOnePhone{}, ForeignKey: "foreign_key", LocalKey: "id",
			WithDefault: func(related, parent any) any {
				related.(*hasOnePhone).Name = "taylor"
				return nil
			},
		},
	}
}

type hasOneDynamicDefaultParentUser struct {
	ID       uint64       `gorm:"column:id;primaryKey;autoIncrement"`
	Username string       `gorm:"column:username"`
	Phone    *hasOnePhone `gorm:"-"`
}

func (hasOneDynamicDefaultParentUser) TableName() string { return "users" }

func (hasOneDynamicDefaultParentUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Phone": contractsorm.HasOne{
			Related: &hasOnePhone{}, ForeignKey: "foreign_key", LocalKey: "id",
			WithDefault: func(related, parent any) any {
				related.(*hasOnePhone).Name = parent.(*hasOneDynamicDefaultParentUser).Username
				return nil
			},
		},
	}
}

type hasOneArrayDefaultUser struct {
	ID       uint64       `gorm:"column:id;primaryKey;autoIncrement"`
	Username string       `gorm:"column:username"`
	Phone    *hasOnePhone `gorm:"-"`
}

func (hasOneArrayDefaultUser) TableName() string { return "users" }

func (hasOneArrayDefaultUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Phone": contractsorm.HasOne{Related: &hasOnePhone{}, ForeignKey: "foreign_key", LocalKey: "id", WithDefault: map[string]any{"name": "taylor"}},
	}
}

// --- schema and seeding ------------------------------------------------------

func hasOneSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table users (id integer primary key autoincrement, username varchar)`,
		`create table phones (id integer primary key autoincrement, foreign_key integer not null, name varchar)`,
	)
}

func hasOneSeedUser(t *testing.T, tx *contractsorm.Tx) hasOneUser {
	t.Helper()

	user := hasOneUser{Username: "taylor"}
	require.NoError(t, tx.Query[hasOneUser]().Create(&user))
	require.NotZero(t, user.ID)

	return user
}

// --- ports of the corpus -----------------------------------------------------

func TestHasOne_HasOneWithDefault(t *testing.T) {
	tx := newRelationQuery(t)
	hasOneSchema(t, tx)

	user := hasOneDefaultUser{Username: "taylor"}
	require.NoError(t, tx.Query[hasOneDefaultUser]().Create(&user))

	require.NoError(t, tx.Query[hasOneDefaultUser]().Load(&user, "Phone"))
	require.NotNil(t, user.Phone, "a missing phone must load the default instance")
	assert.Equal(t, user.ID, user.Phone.ForeignKey)
	assert.Empty(t, user.Phone.Name)

	second := hasOneDefaultUser{Username: "abigail"}
	require.NoError(t, tx.Query[hasOneDefaultUser]().Create(&second))
	phone := hasOnePhone{ForeignKey: user.ID, Name: "phone-1"}
	require.NoError(t, tx.Query[hasOnePhone]().Create(&phone))

	found, err := tx.Query[hasOneDefaultUser]().With("Phone").OrderBy("id", "asc").Get()
	require.NoError(t, err)
	require.Len(t, found, 2)
	require.NotNil(t, found[0].Phone)
	assert.Equal(t, phone.ID, found[0].Phone.ID)
	assert.Equal(t, "phone-1", found[0].Phone.Name)
	require.NotNil(t, found[1].Phone)
	assert.Equal(t, second.ID, found[1].Phone.ForeignKey)
	assert.Empty(t, found[1].Phone.Name)
}

func TestHasOne_HasOneWithDynamicDefault(t *testing.T) {
	tx := newRelationQuery(t)
	hasOneSchema(t, tx)

	user := hasOneDynamicDefaultUser{Username: "taylor"}
	require.NoError(t, tx.Query[hasOneDynamicDefaultUser]().Create(&user))

	require.NoError(t, tx.Query[hasOneDynamicDefaultUser]().Load(&user, "Phone"))
	require.NotNil(t, user.Phone)
	assert.Equal(t, "taylor", user.Phone.Name)
	assert.Equal(t, user.ID, user.Phone.ForeignKey)
}

func TestHasOne_HasOneWithDynamicDefaultUseParentModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasOneSchema(t, tx)

	user := hasOneDynamicDefaultParentUser{Username: "taylor"}
	require.NoError(t, tx.Query[hasOneDynamicDefaultParentUser]().Create(&user))

	require.NoError(t, tx.Query[hasOneDynamicDefaultParentUser]().Load(&user, "Phone"))
	require.NotNil(t, user.Phone)
	assert.Equal(t, "taylor", user.Phone.Name)
	assert.Equal(t, user.ID, user.Phone.ForeignKey)
}

func TestHasOne_HasOneWithArrayDefault(t *testing.T) {
	tx := newRelationQuery(t)
	hasOneSchema(t, tx)

	user := hasOneArrayDefaultUser{Username: "abigail"}
	require.NoError(t, tx.Query[hasOneArrayDefaultUser]().Create(&user))

	require.NoError(t, tx.Query[hasOneArrayDefaultUser]().Load(&user, "Phone"))
	require.NotNil(t, user.Phone)
	assert.Equal(t, "taylor", user.Phone.Name)
	assert.Equal(t, user.ID, user.Phone.ForeignKey)
}

func TestHasOne_MakeMethodDoesNotSaveNewModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasOneSchema(t, tx)

	user := hasOneSeedUser(t, tx)

	phone, err := tx.HasOne[hasOnePhone](&user, "Phone").Make(map[string]any{"name": "taylor"})
	require.NoError(t, err)
	require.NotNil(t, phone)

	assert.Equal(t, "taylor", phone.Name)
	assert.Equal(t, user.ID, phone.ForeignKey, "make pre-sets the foreign key from the parent")
	assert.Zero(t, phone.ID, "make must not persist the instance")

	count, err := tx.Query[hasOnePhone]().Count()
	require.NoError(t, err)
	assert.EqualValues(t, 0, count, "make must not insert a row")
}

func TestHasOne_SaveMethodSetsForeignKeyOnModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasOneSchema(t, tx)

	user := hasOneSeedUser(t, tx)

	phone := hasOnePhone{Name: "taylor"}
	require.NoError(t, tx.HasOne[hasOnePhone](&user, "Phone").Save(&phone))

	assert.Equal(t, user.ID, phone.ForeignKey, "Save must write the parent key into the child's foreign key")
	assert.NotZero(t, phone.ID, "Save must persist the child and read its generated key back")

	reloaded, err := tx.Query[hasOnePhone]().Where("foreign_key", user.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, "taylor", reloaded.Name)
}

func TestHasOne_CreateMethodProperlyCreatesNewModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasOneSchema(t, tx)

	user := hasOneSeedUser(t, tx)

	phone := hasOnePhone{Name: "taylor"}
	require.NoError(t, tx.HasOne[hasOnePhone](&user, "Phone").Create(&phone))

	assert.Equal(t, user.ID, phone.ForeignKey)
	assert.NotZero(t, phone.ID)

	reloaded, err := tx.Query[hasOnePhone]().Where("id", phone.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, "taylor", reloaded.Name)
	assert.Equal(t, user.ID, reloaded.ForeignKey)
}

func TestHasOne_ForceCreateMethodProperlyCreatesNewModel(t *testing.T) {
	tx := newRelationQuery(t)
	hasOneSchema(t, tx)

	user := hasOneSeedUser(t, tx)

	phone := hasOnePhone{Name: "taylor"}
	require.NoError(t, tx.HasOne[hasOnePhone](&user, "Phone").ForceCreate(&phone))

	assert.Equal(t, user.ID, phone.ForeignKey)
	assert.NotZero(t, phone.ID)

	reloaded, err := tx.Query[hasOnePhone]().Where("id", phone.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Equal(t, "taylor", reloaded.Name)
	assert.Equal(t, user.ID, reloaded.ForeignKey)
}

func TestHasOne_EagerConstraintsAreProperlyAdded(t *testing.T) {
	tx := newRelationQuery(t)
	hasOneSchema(t, tx)

	user1 := hasOneUser{ID: 1, Username: "taylor"}
	user2 := hasOneUser{ID: 2, Username: "abigail"}
	require.NoError(t, tx.Query[hasOneUser]().Create(&user1))
	require.NoError(t, tx.Query[hasOneUser]().Create(&user2))

	phone1 := hasOnePhone{ForeignKey: user1.ID, Name: "phone-1"}
	phone2 := hasOnePhone{ForeignKey: user2.ID, Name: "phone-2"}
	require.NoError(t, tx.Query[hasOnePhone]().Create(&phone1))
	require.NoError(t, tx.Query[hasOnePhone]().Create(&phone2))
	require.NoError(t, tx.Query[hasOnePhone]().Create(&hasOnePhone{ForeignKey: 3, Name: "unmatched"}))

	ctx := databasedb.EnableQueryLog(context.Background())

	found, err := tx.WithContext(ctx).Query[hasOneUser]().With("Phone").OrderBy("id", "asc").Get()
	require.NoError(t, err)
	require.Len(t, found, 2)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the parent read and the eager IN read")
	assert.Equal(t, `select * from "phones" where "phones"."foreign_key" in (1, 2)`, logs[1].Query)

	require.NotNil(t, found[0].Phone)
	assert.Equal(t, phone1.ID, found[0].Phone.ID)
	assert.Equal(t, "phone-1", found[0].Phone.Name)

	require.NotNil(t, found[1].Phone)
	assert.Equal(t, phone2.ID, found[1].Phone.ID)
	assert.Equal(t, "phone-2", found[1].Phone.Name)
}

func TestHasOne_ModelsAreProperlyMatchedToParents(t *testing.T) {
	tx := newRelationQuery(t)
	hasOneSchema(t, tx)

	users := make([]hasOneUser, 4)
	for i := range users {
		users[i] = hasOneUser{ID: uint64(i + 1), Username: fmt.Sprintf("user%d", i+1)}
		require.NoError(t, tx.Query[hasOneUser]().Create(&users[i]))
	}

	phones := []hasOnePhone{
		{ForeignKey: users[0].ID, Name: "phone-1"},
		{ForeignKey: users[1].ID, Name: "phone-2"},
		{ForeignKey: users[3].ID, Name: "phone-4"},
	}
	for i := range phones {
		require.NoError(t, tx.Query[hasOnePhone]().Create(&phones[i]))
	}

	found, err := tx.Query[hasOneUser]().With("Phone").Get()
	require.NoError(t, err)
	require.Len(t, found, 4)

	require.NotNil(t, found[0].Phone)
	assert.Equal(t, uint64(1), found[0].Phone.ForeignKey)
	assert.Equal(t, "phone-1", found[0].Phone.Name)

	require.NotNil(t, found[1].Phone)
	assert.Equal(t, uint64(2), found[1].Phone.ForeignKey)
	assert.Equal(t, "phone-2", found[1].Phone.Name)

	assert.Nil(t, found[2].Phone, "the parent without a result must be matched to null")

	require.NotNil(t, found[3].Phone)
	assert.Equal(t, uint64(4), found[3].Phone.ForeignKey)
	assert.Equal(t, "phone-4", found[3].Phone.Name)
}

func TestHasOne_RelationCountQueryCanBeBuilt(t *testing.T) {
	tx := newRelationQuery(t)
	hasOneSchema(t, tx)

	hasCountSQL := tx.Query[hasOneUser]().Has("Phone", "=", 1).ToSql().Get()
	assert.Equal(t, `select * from "users" where (select count(*) from "phones" where "users"."id" = "phones"."foreign_key") = 1`, hasCountSQL)

	withCountSQL := tx.Query[hasOneUser]().WithCount("Phone").ToSql().Get()
	assert.Equal(t, `select "users".*, (select count(*) from "phones" where "users"."id" = "phones"."foreign_key") as "phone_count" from "users"`, withCountSQL)

	user1 := hasOneUser{ID: 1, Username: "taylor"}
	user2 := hasOneUser{ID: 2, Username: "abigail"}
	require.NoError(t, tx.Query[hasOneUser]().Create(&user1))
	require.NoError(t, tx.Query[hasOneUser]().Create(&user2))
	require.NoError(t, tx.Query[hasOnePhone]().Create(&hasOnePhone{ForeignKey: user1.ID, Name: "phone-1"}))

	matched, err := tx.Query[hasOneUser]().Has("Phone", "=", 1).Get()
	require.NoError(t, err)
	require.Len(t, matched, 1)
	assert.Equal(t, user1.ID, matched[0].ID)
}

// --- relation-object is() / isNot() ------------------------------------------

type hasOneConnectedUser struct {
	ID    uint64                `gorm:"column:id;primaryKey;autoIncrement"`
	Phone *hasOneConnectedPhone `gorm:"-"`
}

func (hasOneConnectedUser) TableName() string { return "users" }

func (hasOneConnectedUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Phone": contractsorm.HasOne{Related: &hasOneConnectedPhone{}, ForeignKey: "foreign_key", LocalKey: "id"},
	}
}

type hasOneConnectedPhone struct {
	ID         uint64 `gorm:"column:id;primaryKey"`
	ForeignKey uint64 `gorm:"column:foreign_key"`
}

func (hasOneConnectedPhone) TableName() string  { return "phones" }
func (hasOneConnectedPhone) Connection() string { return "connection" }

type hasOneStringKeyPhone struct {
	ID         uint64 `gorm:"column:id;primaryKey"`
	ForeignKey string `gorm:"column:foreign_key"`
}

func (hasOneStringKeyPhone) TableName() string  { return "phones" }
func (hasOneStringKeyPhone) Connection() string { return "connection" }

type hasOneOtherTablePhone struct {
	ID         uint64 `gorm:"column:id;primaryKey"`
	ForeignKey uint64 `gorm:"column:foreign_key"`
}

func (hasOneOtherTablePhone) TableName() string  { return "phones.two" }
func (hasOneOtherTablePhone) Connection() string { return "connection" }

type hasOneOtherConnPhone struct {
	ID         uint64 `gorm:"column:id;primaryKey"`
	ForeignKey uint64 `gorm:"column:foreign_key"`
}

func (hasOneOtherConnPhone) TableName() string  { return "phones" }
func (hasOneOtherConnPhone) Connection() string { return "connection.two" }

func newConnectedRelationQuery(t *testing.T) *contractsorm.Tx {
	t.Helper()

	tempDir := t.TempDir()
	defaultConn := "orm_relation_" + str.Random(6)
	namedSource := "orm_relation_conn_" + str.Random(6)
	defaultDSN := "file:" + filepath.ToSlash(filepath.Join(tempDir, "relation.db")) + "?_pragma=foreign_keys(1)"
	namedDSN := "file:" + filepath.ToSlash(filepath.Join(tempDir, "connection.db")) + "?_pragma=foreign_keys(1)"

	config := frameworkconfig.NewApplication("")
	config.Add("database.default", defaultConn)
	config.Add("database.pool", map[string]any{"max_open_conns": 1, "max_idle_conns": 1})
	config.Add("database.connections."+defaultConn, map[string]any{
		"driver": sqlite.Name,
		"dsn":    defaultDSN,
		"via": func() (contractsdriver.Driver, error) {
			return sqlite.NewSqlite(config, nil, defaultConn), nil
		},
	})
	config.Add("database.connections."+namedSource, map[string]any{
		"driver": sqlite.Name,
		"dsn":    namedDSN,
		"via": func() (contractsdriver.Driver, error) {
			return sqlite.NewSqlite(config, nil, namedSource), nil
		},
	})
	config.Add("database.connections.connection", map[string]any{
		"driver": sqlite.Name,
		"dsn":    namedDSN,
		"via": func() (contractsdriver.Driver, error) {
			return sqlite.NewSqlite(config, nil, namedSource), nil
		},
	})

	ctx := context.Background()
	log := utils.NewTestLog()

	defaultDB, err := databasedb.BuildDB(ctx, config, log, defaultConn, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, defaultDB.Purge()) })

	namedDB, err := databasedb.BuildDB(ctx, config, log, "connection", nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, namedDB.Purge()) })

	query, _, err := databasegorm.BuildQuery(ctx, config, defaultConn, log, nil, nil)
	require.NoError(t, err)

	return contractsorm.NewTx(query)
}

func TestHasOne_IsNotNull(t *testing.T) {
	tx := newConnectedRelationQuery(t)

	rel := tx.HasOne[hasOneConnectedPhone](&hasOneConnectedUser{ID: 1}, "Phone")
	assert.False(t, rel.Is(nil))
}

func TestHasOne_IsModel(t *testing.T) {
	tx := newConnectedRelationQuery(t)

	rel := tx.HasOne[hasOneConnectedPhone](&hasOneConnectedUser{ID: 1}, "Phone")
	assert.True(t, rel.Is(&hasOneConnectedPhone{ForeignKey: 1}))
}

func TestHasOne_IsModelWithStringRelatedKey(t *testing.T) {
	tx := newConnectedRelationQuery(t)

	rel := tx.HasOne[hasOneConnectedPhone](&hasOneConnectedUser{ID: 1}, "Phone")
	assert.True(t, rel.Unwrap().Is(&hasOneStringKeyPhone{ForeignKey: "1"}))
}

func TestHasOne_IsNotModelWithNullRelatedKey(t *testing.T) {
	tx := newConnectedRelationQuery(t)

	rel := tx.HasOne[hasOneConnectedPhone](&hasOneConnectedUser{ID: 1}, "Phone")
	assert.False(t, rel.Is(&hasOneConnectedPhone{}))
}

func TestHasOne_IsNotModelWithAnotherRelatedKey(t *testing.T) {
	tx := newConnectedRelationQuery(t)

	rel := tx.HasOne[hasOneConnectedPhone](&hasOneConnectedUser{ID: 1}, "Phone")
	assert.False(t, rel.Is(&hasOneConnectedPhone{ForeignKey: 2}))
}

func TestHasOne_IsNotModelWithAnotherTable(t *testing.T) {
	tx := newConnectedRelationQuery(t)

	rel := tx.HasOne[hasOneConnectedPhone](&hasOneConnectedUser{ID: 1}, "Phone")
	assert.False(t, rel.Unwrap().Is(&hasOneOtherTablePhone{ForeignKey: 1}))
}

func TestHasOne_IsNotModelWithAnotherConnection(t *testing.T) {
	tx := newConnectedRelationQuery(t)

	rel := tx.HasOne[hasOneConnectedPhone](&hasOneConnectedUser{ID: 1}, "Phone")
	assert.False(t, rel.Unwrap().Is(&hasOneOtherConnPhone{ForeignKey: 1}))
}
