package irregular_plural

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/support/carbon"
)

// --- models ------------------------------------------------------------------

type irregularPluralHuman struct {
	databaseorm.Timestamps

	ID      uint                    `gorm:"column:id;primaryKey;autoIncrement"`
	Email   string                  `gorm:"column:email"`
	Tokens  []*irregularPluralToken `gorm:"-"`
	Mottoes []*irregularPluralMotto `gorm:"-"`
}

func (irregularPluralHuman) TableName() string { return "irregular_plural_humans" }

func (irregularPluralHuman) MorphClass() string { return "IrregularPluralHuman" }

func (irregularPluralHuman) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"IrregularPluralTokens": contractsorm.Many2Many{
			Related:         &irregularPluralToken{},
			Table:           "irregular_plural_human_irregular_plural_token",
			ForeignPivotKey: "irregular_plural_token_id",
			RelatedPivotKey: "irregular_plural_human_id",
			Touches:         true,
		},
		"Mottoes": contractsorm.MorphToMany{
			Related:         &irregularPluralMotto{},
			Name:            "cool_motto",
			Table:           "cool_mottoes",
			TypeColumn:      "cool_motto_type",
			ForeignPivotKey: "cool_motto_id",
			RelatedPivotKey: "irregular_plural_motto_id",
		},
	}
}

type irregularPluralToken struct {
	ID    uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Title string `gorm:"column:title"`
}

func (irregularPluralToken) TableName() string { return "irregular_plural_tokens" }

type irregularPluralMotto struct {
	ID   uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Name string `gorm:"column:name"`
}

func (irregularPluralMotto) TableName() string { return "irregular_plural_mottoes" }

// --- schema ------------------------------------------------------------------

func irregularPluralSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table irregular_plural_humans (id integer primary key autoincrement, email varchar not null unique, created_at datetime null, updated_at datetime null)`,
		`create table irregular_plural_tokens (id integer primary key autoincrement, title varchar not null)`,
		`create table irregular_plural_human_irregular_plural_token (irregular_plural_human_id integer not null, irregular_plural_token_id integer not null)`,
		`create table irregular_plural_mottoes (id integer primary key autoincrement, name varchar not null)`,
		`create table cool_mottoes (irregular_plural_motto_id integer not null, cool_motto_id integer not null, cool_motto_type varchar not null)`,
	)
}

// --- ports of the corpus -----------------------------------------------------

func TestIrregularPlural_ItTouchesTheParentWithAnIrregularPlural(t *testing.T) {
	tx := newRelationQuery(t)
	irregularPluralSchema(t, tx)

	carbon.SetTestNow(carbon.Parse("2018-05-01 12:13:14"))
	t.Cleanup(carbon.ClearTestNow)

	human := irregularPluralHuman{Email: "taylorotwell@gmail.com"}
	require.NoError(t, tx.Query[irregularPluralHuman]().Create(&human))

	token := irregularPluralToken{Title: "The title"}
	require.NoError(t, tx.Query[irregularPluralToken]().Create(&token))

	reloaded, err := tx.Query[irregularPluralHuman]().First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)

	carbon.SetTestNow(carbon.Parse("2018-05-01 15:16:17"))

	_, err = tx.Many2Many[irregularPluralToken](reloaded, "IrregularPluralTokens").Sync([]any{token.ID})
	require.NoError(t, err)

	refreshed, err := tx.Query[irregularPluralHuman]().Where("id", reloaded.ID).First()
	require.NoError(t, err)
	require.NotNil(t, refreshed)

	require.NotNil(t, refreshed.CreatedAt)
	require.NotNil(t, refreshed.UpdatedAt)
	assert.Equal(t, "2018-05-01 12:13:14", refreshed.CreatedAt.ToDateTimeString())
	assert.Equal(t, "2018-05-01 15:16:17", refreshed.UpdatedAt.ToDateTimeString())
}

func TestIrregularPlural_ItPluralizesMorphToManyRelationships(t *testing.T) {
	tx := newRelationQuery(t)
	irregularPluralSchema(t, tx)

	human := irregularPluralHuman{Email: "bobby@example.com"}
	require.NoError(t, tx.Query[irregularPluralHuman]().Create(&human))

	motto := irregularPluralMotto{Name: "Real eyes realize real lies"}
	require.NoError(t, tx.MorphToMany[irregularPluralMotto](&human, "Mottoes").Create(&motto))

	found, err := tx.Query[irregularPluralMotto]().First()
	require.NoError(t, err)
	require.NotNil(t, found)
	assert.Equal(t, "Real eyes realize real lies", found.Name)
}
