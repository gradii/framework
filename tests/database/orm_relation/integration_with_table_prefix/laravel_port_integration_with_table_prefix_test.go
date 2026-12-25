package integration_with_table_prefix

import (
	"context"
	"path/filepath"
	"testing"

	frameworkconfig "github.com/gradii/framework/config"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	frameworkdb "github.com/gradii/framework/database/db"
	databasegorm "github.com/gradii/framework/database/gorm"
	"github.com/gradii/framework/support/carbon"
	"github.com/gradii/framework/support/str"
	"github.com/gradii/framework/testing/utils"

	"github.com/gradii/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type integrationWithTablePrefixUser struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	Email     string           `gorm:"column:email"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`
}

func (integrationWithTablePrefixUser) TableName() string { return "users" }

func newPrefixedRelationQuery(t *testing.T) *contractsorm.Tx {
	t.Helper()

	connection := "integration_with_table_prefix_" + str.Random(6)
	dsn := "file:" + filepath.ToSlash(filepath.Join(t.TempDir(), "relation.db")) + "?_pragma=foreign_keys(1)"

	config := frameworkconfig.NewApplication("")
	config.Add("database.default", connection)
	config.Add("database.pool", map[string]any{"max_open_conns": 1, "max_idle_conns": 1})
	config.Add("database.connections."+connection, map[string]any{
		"driver": sqlite.Name,
		"dsn":    dsn,
		"prefix": "prefix_",
		"via": func() (contractsdriver.Driver, error) {
			return sqlite.NewSqlite(config, nil, connection), nil
		},
	})

	ctx := context.Background()
	log := utils.NewTestLog()

	db, err := frameworkdb.BuildDB(ctx, config, log, connection, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, db.Purge()) })

	query, _, err := databasegorm.BuildQuery(ctx, config, connection, log, nil, nil)
	require.NoError(t, err)

	return contractsorm.NewTx(query)
}

func integrationWithTablePrefixSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table "prefix_users" ("id" integer primary key autoincrement not null, "email" varchar not null, "created_at" datetime, "updated_at" datetime)`,
		`create table "prefix_friends" ("user_id" integer not null, "friend_id" integer not null)`,
		`create table "prefix_posts" ("id" integer primary key autoincrement not null, "user_id" integer not null, "parent_id" integer, "name" varchar not null, "created_at" datetime, "updated_at" datetime)`,
		`create table "prefix_photos" ("id" integer primary key autoincrement not null, "imageable_type" varchar not null, "imageable_id" integer not null, "name" varchar not null, "created_at" datetime, "updated_at" datetime)`,
		`create index "photos_imageable_type_imageable_id_index" on "prefix_photos" ("imageable_type", "imageable_id")`,
	)
}

func TestIntegrationWithTablePrefix_BasicModelHydration(t *testing.T) {
	tx := newPrefixedRelationQuery(t)
	integrationWithTablePrefixSchema(t, tx)

	taylor := integrationWithTablePrefixUser{Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationWithTablePrefixUser]().Create(&taylor))
	require.NotZero(t, taylor.ID, "the prefixed insert must read the generated key back")

	abigail := integrationWithTablePrefixUser{Email: "abigailotwell@gmail.com"}
	require.NoError(t, tx.Query[integrationWithTablePrefixUser]().Create(&abigail))
	require.NotZero(t, abigail.ID, "the prefixed insert must read the generated key back")

	models, err := tx.Query[integrationWithTablePrefixUser]().
		Raw("SELECT * FROM prefix_users WHERE email = ?", "abigailotwell@gmail.com").
		Get()
	require.NoError(t, err)

	require.Len(t, models, 1)
	assert.Equal(t, "abigailotwell@gmail.com", models[0].Email)
}
