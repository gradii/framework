package has_many_through_soft_delete

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/support/carbon"
)

type tchCountry struct {
	ID         uint       `gorm:"column:id;primaryKey;autoIncrement"`
	Name       string     `gorm:"column:name"`
	Posts      []*tchPost `gorm:"-"`
	PlainPosts []*tchPost `gorm:"-"`
}

func (tchCountry) TableName() string { return "countries" }

func (tchCountry) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts":      contractsorm.HasManyThrough{Related: &tchPost{}, Through: &tchUser{}},
		"PlainPosts": contractsorm.HasManyThrough{Related: &tchPost{}, Through: &tchPlainUser{}},
	}
}

type tchUser struct {
	databaseorm.SoftDeletes

	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	CountryID uint             `gorm:"column:country_id"`
	Email     string           `gorm:"column:email"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`
}

func (tchUser) TableName() string { return "users" }

type tchPlainUser struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	CountryID uint             `gorm:"column:country_id"`
	Email     string           `gorm:"column:email"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`
}

func (tchPlainUser) TableName() string { return "users" }

type tchPost struct {
	ID     uint   `gorm:"column:id;primaryKey;autoIncrement"`
	UserID uint   `gorm:"column:user_id"`
	Title  string `gorm:"column:title"`
}

func (tchPost) TableName() string { return "posts" }

func tchSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table countries (id integer primary key autoincrement, name varchar not null)`,
		`create table users (id integer primary key autoincrement, country_id integer not null, email varchar not null, created_at datetime null, updated_at datetime null, deleted_at datetime null)`,
		`create table posts (id integer primary key autoincrement, user_id integer not null, title varchar not null)`,
	)
}

func tchSeed(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	require.NoError(t, tx.Query[tchCountry]().Create(&tchCountry{ID: 1, Name: "United States of America"}))
	require.NoError(t, tx.Query[tchUser]().Create(&tchUser{ID: 1, CountryID: 1, Email: "u1@example.com"}))
	require.NoError(t, tx.Query[tchUser]().Create(&tchUser{ID: 2, CountryID: 1, Email: "u2@example.com"}))
	require.NoError(t, tx.Query[tchPost]().Create(&tchPost{UserID: 1, Title: "A title"}))
	require.NoError(t, tx.Query[tchPost]().Create(&tchPost{UserID: 2, Title: "B title"}))

	soft, err := tx.Query[tchUser]().Where("id", 2).First()
	require.NoError(t, err)
	require.NotNil(t, soft)
	_, err = tx.Query[tchUser]().Delete(soft)
	require.NoError(t, err)
}

func TestHasManyThroughThroughSoftDeletes_HidesRelatedOfSoftDeletedThrough(t *testing.T) {
	tx := newRelationQuery(t)
	tchSchema(t, tx)
	tchSeed(t, tx)

	country, err := tx.Query[tchCountry]().First()
	require.NoError(t, err)
	require.NotNil(t, country)
	require.NoError(t, tx.Query[tchCountry]().Load(country, "Posts"))

	require.Len(t, country.Posts, 1, "the soft-deleted through row's post must be filtered")
	assert.Equal(t, "A title", country.Posts[0].Title)
}

func TestHasManyThroughThroughSoftDeletes_EagerHidesRelatedOfSoftDeletedThrough(t *testing.T) {
	tx := newRelationQuery(t)
	tchSchema(t, tx)
	tchSeed(t, tx)

	found, err := tx.Query[tchCountry]().With("Posts").Get()
	require.NoError(t, err)
	require.Len(t, found, 1)
	require.Len(t, found[0].Posts, 1, "the eager read must filter the soft-deleted through row too")
	assert.Equal(t, "A title", found[0].Posts[0].Title)
}

func TestHasManyThroughThroughSoftDeletes_PlainThroughIgnoresTheSoftDelete(t *testing.T) {
	tx := newRelationQuery(t)
	tchSchema(t, tx)
	tchSeed(t, tx)

	country, err := tx.Query[tchCountry]().First()
	require.NoError(t, err)
	require.NotNil(t, country)
	require.NoError(t, tx.Query[tchCountry]().Load(country, "PlainPosts"))

	require.Len(t, country.PlainPosts, 2, "a plain through model ignores the soft delete")
}

func TestHasManyThroughThroughSoftDeletes_ExistsSeesTheFilter(t *testing.T) {
	tx := newRelationQuery(t)
	tchSchema(t, tx)
	tchSeed(t, tx)

	require.NoError(t, tx.Query[tchCountry]().Create(&tchCountry{ID: 2, Name: "Canada"}))
	require.NoError(t, tx.Query[tchUser]().Create(&tchUser{ID: 3, CountryID: 2, Email: "u3@example.com"}))
	require.NoError(t, tx.Query[tchPost]().Create(&tchPost{UserID: 3, Title: "C title"}))
	soft, err := tx.Query[tchUser]().Where("id", 3).First()
	require.NoError(t, err)
	require.NotNil(t, soft)
	_, err = tx.Query[tchUser]().Delete(soft)
	require.NoError(t, err)

	exists, err := tx.HasManyThrough[tchPost](&tchCountry{ID: 2}, "Posts").Exists()
	require.NoError(t, err)
	assert.False(t, exists, "exists() must not see a post whose through row is soft-deleted")

	exists, err = tx.HasManyThrough[tchPost](&tchCountry{ID: 1}, "Posts").Exists()
	require.NoError(t, err)
	assert.True(t, exists, "exists() must see a post whose through row is live")
}

func TestHasManyThroughThroughSoftDeletes_WithTrashedParentsIncludesTheThroughRows(t *testing.T) {
	tx := newRelationQuery(t)
	tchSchema(t, tx)
	tchSeed(t, tx)

	// Lazy: the typed relation builder's switch.
	posts, err := tx.HasManyThrough[tchPost](&tchCountry{ID: 1}, "Posts").WithTrashedParents().Get()
	require.NoError(t, err)
	require.Len(t, posts, 2, "withTrashedParents must include the soft-deleted through row's post")
	assert.ElementsMatch(t, []string{"A title", "B title"}, []string{posts[0].Title, posts[1].Title})

	// Eager: the callback receives the relation object and its withTrashedParents reaches the child.
	found, err := tx.Query[tchCountry]().
		With("Posts", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.(contractsorm.HasManyThroughRelation).WithTrashedParents()
		}).Get()
	require.NoError(t, err)
	require.Len(t, found, 1)
	require.Len(t, found[0].Posts, 2, "the eager withTrashedParents must include the soft-deleted through row's post")
}
