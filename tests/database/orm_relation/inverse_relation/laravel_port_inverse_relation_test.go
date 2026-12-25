package inverse_relation

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/errors"
)

// --- models ------------------------------------------------------------------

type inverseRelationUser struct {
	ID         uint64                 `gorm:"column:id;primaryKey;autoIncrement"`
	Name       string                 `gorm:"column:name"`
	Posts      []*inverseRelationPost `gorm:"-"`
	PlainPosts []*inverseRelationPost `gorm:"-"`
	BadPosts   []*inverseRelationPost `gorm:"-"`
}

func (inverseRelationUser) TableName() string { return "users" }

func (inverseRelationUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts":      contractsorm.HasMany{Related: &inverseRelationPost{}, ForeignKey: "user_id", Inverse: "User"},
		"PlainPosts": contractsorm.HasMany{Related: &inverseRelationPost{}, ForeignKey: "user_id"},
		"BadPosts":   contractsorm.HasMany{Related: &inverseRelationPost{}, ForeignKey: "user_id", Inverse: "Nope"},
	}
}

type inverseRelationPost struct {
	ID     uint64               `gorm:"column:id;primaryKey;autoIncrement"`
	UserID uint64               `gorm:"column:user_id"`
	User   *inverseRelationUser `gorm:"-"`
}

func (inverseRelationPost) TableName() string { return "posts" }

func (inverseRelationPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"User": contractsorm.BelongsTo{Related: &inverseRelationUser{}, ForeignKey: "user_id"},
	}
}

// --- schema and seeding ------------------------------------------------------

func inverseRelationSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table users (id integer primary key autoincrement, name text)`,
		`create table posts (id integer primary key autoincrement, user_id integer not null)`,
	)
}

func inverseRelationSeed(t *testing.T, tx *contractsorm.Tx, count int) inverseRelationUser {
	t.Helper()

	user := inverseRelationUser{Name: "parent"}
	require.NoError(t, tx.Query[inverseRelationUser]().Create(&user))
	require.NotZero(t, user.ID, "Create must read the generated key back")

	for i := 0; i < count; i++ {
		post := inverseRelationPost{UserID: user.ID}
		require.NoError(t, tx.Query[inverseRelationPost]().Create(&post))
		require.NotZero(t, post.ID)
	}

	return user
}

// --- ports of the corpus -----------------------------------------------------

func TestInverseRelation_BuilderCallbackIsNotSetIfInverseRelationshipDoesNotExist(t *testing.T) {
	tx := newRelationQuery(t)
	inverseRelationSchema(t, tx)

	user := inverseRelationSeed(t, tx, 1)

	err := tx.Query[inverseRelationUser]().Load(&user, "BadPosts")

	require.Error(t, err)
	assert.ErrorIs(t, err, errors.OrmRelationNotFound)
	assert.Contains(t, err.Error(), `relation "Nope" not found on model`)
	assert.Nil(t, user.BadPosts, "a failed resolution loads nothing")
}

func TestInverseRelation_WithoutInverseMethodRemovesInverseRelation(t *testing.T) {
	tx := newRelationQuery(t)

	many := tx.HasMany[inverseRelationPost](&inverseRelationUser{}, "Posts")
	rawMany, ok := many.Unwrap().(contractsorm.HasManyRelation)
	require.True(t, ok, "Posts must materialize as the has-many leaf")

	plain := tx.HasMany[inverseRelationPost](&inverseRelationUser{}, "PlainPosts")
	assert.Equal(t, "", plain.GetInverseRelationship(), "a relation declared without an inverse must read none")

	assert.Equal(t, "User", many.GetInverseRelationship())

	cleared := many.WithoutInverse()
	require.Same(t, rawMany, cleared.Unwrap())
	assert.Equal(t, "", cleared.GetInverseRelationship(), "the inverse state must read none after withoutInverse")
}

func TestInverseRelation_BuilderCallbackAppliesInverseRelationToAllModelsInResult(t *testing.T) {
	tx := newRelationQuery(t)
	inverseRelationSchema(t, tx)

	user := inverseRelationSeed(t, tx, 5)

	require.NoError(t, tx.Query[inverseRelationUser]().Load(&user, "Posts"))
	require.Len(t, user.Posts, 5)

	for _, post := range user.Posts {
		require.NotNil(t, post.User, "every model in the result must carry the parent as its inverse relation")
		assert.Same(t, &user, post.User)
	}
}

func TestInverseRelation_InverseRelationIsNotSetIfInverseRelationIsUnset(t *testing.T) {
	tx := newRelationQuery(t)
	inverseRelationSchema(t, tx)

	user := inverseRelationSeed(t, tx, 5)

	require.NoError(t, tx.Query[inverseRelationUser]().Load(&user, "Posts"))
	require.Len(t, user.Posts, 5)
	for _, post := range user.Posts {
		assert.Same(t, &user, post.User)
	}

	require.NoError(t, tx.Query[inverseRelationUser]().Load(&user, "PlainPosts"))
	require.Len(t, user.PlainPosts, 5)
	for _, post := range user.PlainPosts {
		assert.Nil(t, post.User)
	}
}

func TestInverseRelation_RelationQueryReadAppliesInverseRelationToAllModelsInResult(t *testing.T) {
	tx := newRelationQuery(t)
	inverseRelationSchema(t, tx)

	user := inverseRelationSeed(t, tx, 5)

	posts, err := tx.HasMany[inverseRelationPost](&user, "Posts").Get()
	require.NoError(t, err)
	require.Len(t, posts, 5)

	for i := range posts {
		require.NotNil(t, posts[i].User, "every model in the result must carry the parent as its inverse relation")
		assert.Same(t, &user, posts[i].User)
	}
}
