package inverse_relation_has_many

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/support/carbon"
)

// --- models ------------------------------------------------------------------

type inverseHasManyUser struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`

	Posts     []*inverseHasManyPost `gorm:"-"`
	LastPost  *inverseHasManyPost   `gorm:"-"`
	FirstPost *inverseHasManyPost   `gorm:"-"`
}

func (inverseHasManyUser) TableName() string { return "test_users" }

func (inverseHasManyUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{Related: &inverseHasManyPost{}, ForeignKey: "user_id", Inverse: "User"},
		"LastPost": contractsorm.HasOne{
			Related: &inverseHasManyPost{}, ForeignKey: "user_id", Inverse: "User",
			OnQuery: contractsorm.Rel[inverseHasManyPost](func(q contractsorm.Query[inverseHasManyPost]) contractsorm.Query[inverseHasManyPost] {
				return q.LatestOfMany()
			}),
		},
		"FirstPost": contractsorm.HasOne{Related: &inverseHasManyPost{}, ForeignKey: "user_id", Inverse: "User"},
	}
}

type inverseHasManyPost struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	UserID    uint             `gorm:"column:user_id"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`

	User *inverseHasManyUser `gorm:"-"`
}

func (inverseHasManyPost) TableName() string { return "test_posts" }

func (inverseHasManyPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"User": contractsorm.BelongsTo{Related: &inverseHasManyUser{}, ForeignKey: "user_id"},
	}
}

// --- schema and seeding ------------------------------------------------------

func inverseHasManySchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table test_users (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table test_posts (id integer primary key autoincrement, user_id integer not null, created_at datetime null, updated_at datetime null)`,
	)
}

func inverseHasManySeedUser(t *testing.T, tx *contractsorm.Tx, id uint) inverseHasManyUser {
	t.Helper()

	user := inverseHasManyUser{ID: id}
	require.NoError(t, cloneEngineQuery(t, tx).Model(&user).Create(map[string]any{"id": id}))

	return user
}

func inverseHasManySeedUserWithPosts(t *testing.T, tx *contractsorm.Tx, id uint, count int) (inverseHasManyUser, []*inverseHasManyPost) {
	t.Helper()

	user := inverseHasManySeedUser(t, tx, id)

	posts := make([]*inverseHasManyPost, 0, count)
	for i := 0; i < count; i++ {
		post := inverseHasManyPost{UserID: user.ID}
		require.NoError(t, tx.Query[inverseHasManyPost]().Create(&post))
		require.NotZero(t, post.ID)
		posts = append(posts, &post)
	}

	return user, posts
}

func inverseHasManyLoadUser(t *testing.T, tx *contractsorm.Tx, post *inverseHasManyPost) *inverseHasManyUser {
	t.Helper()

	require.NoError(t, tx.Query[inverseHasManyPost]().Load(post, "User"))
	require.NotNil(t, post.User)

	return post.User
}

func inverseHasManyAssertChaperoned(t *testing.T, post *inverseHasManyPost, user *inverseHasManyUser) {
	t.Helper()

	assert.Equal(t, user.ID, post.UserID)
	require.NotNil(t, post.User, "the inverse declaration must link the child back to the parent")
	assert.Same(t, user, post.User)
}

// --- ports of the corpus -----------------------------------------------------

func TestInverseRelationHasMany_HasManyInverseRelationIsProperlySetToParentWhenLazyLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	for id := uint(1); id <= 3; id++ {
		inverseHasManySeedUserWithPosts(t, tx, id, 3)
	}

	users, err := tx.Query[inverseHasManyUser]().Get()
	require.NoError(t, err)
	require.Len(t, users, 3)

	for i := range users {
		assert.Nil(t, users[i].Posts)

		require.NoError(t, tx.Query[inverseHasManyUser]().Load(&users[i], "Posts"))
		require.Len(t, users[i].Posts, 3)

		for _, post := range users[i].Posts {
			inverseHasManyAssertChaperoned(t, post, &users[i])
		}
	}
}

func TestInverseRelationHasMany_HasManyInverseRelationIsProperlySetToParentWhenEagerLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	for id := uint(1); id <= 3; id++ {
		inverseHasManySeedUserWithPosts(t, tx, id, 3)
	}

	users, err := tx.Query[inverseHasManyUser]().With("Posts").Get()
	require.NoError(t, err)
	require.Len(t, users, 3)

	for i := range users {
		require.Len(t, users[i].Posts, 3)

		for _, post := range users[i].Posts {
			inverseHasManyAssertChaperoned(t, post, &users[i])
		}
	}
}

func TestInverseRelationHasMany_HasLatestOfManyInverseRelationIsProperlySetToParentWhenLazyLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	newest := map[uint]uint{}
	for id := uint(1); id <= 3; id++ {
		_, posts := inverseHasManySeedUserWithPosts(t, tx, id, 3)
		newest[id] = posts[len(posts)-1].ID
	}

	users, err := tx.Query[inverseHasManyUser]().Get()
	require.NoError(t, err)
	require.Len(t, users, 3)

	for i := range users {
		assert.Nil(t, users[i].LastPost)

		require.NoError(t, tx.Query[inverseHasManyUser]().Load(&users[i], "LastPost"))
		require.NotNil(t, users[i].LastPost)

		assert.Equal(t, newest[users[i].ID], users[i].LastPost.ID)

		inverseHasManyAssertChaperoned(t, users[i].LastPost, &users[i])
	}
}

func TestInverseRelationHasMany_HasLatestOfManyInverseRelationIsProperlySetToParentWhenEagerLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	newest := map[uint]uint{}
	for id := uint(1); id <= 3; id++ {
		_, posts := inverseHasManySeedUserWithPosts(t, tx, id, 3)
		newest[id] = posts[len(posts)-1].ID
	}

	users, err := tx.Query[inverseHasManyUser]().With("LastPost").Get()
	require.NoError(t, err)
	require.Len(t, users, 3)

	for i := range users {
		require.NotNil(t, users[i].LastPost)

		assert.Equal(t, newest[users[i].ID], users[i].LastPost.ID)

		inverseHasManyAssertChaperoned(t, users[i].LastPost, &users[i])
	}
}

func TestInverseRelationHasMany_OneOfManyInverseRelationIsProperlySetToParentWhenLazyLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	oldest := map[uint]uint{}
	for id := uint(1); id <= 3; id++ {
		_, posts := inverseHasManySeedUserWithPosts(t, tx, id, 3)
		oldest[id] = posts[0].ID
	}

	users, err := tx.Query[inverseHasManyUser]().Get()
	require.NoError(t, err)
	require.Len(t, users, 3)

	for i := range users {
		assert.Nil(t, users[i].FirstPost)

		require.NoError(t, tx.Query[inverseHasManyUser]().Load(&users[i], "FirstPost"))
		require.NotNil(t, users[i].FirstPost)

		assert.Equal(t, oldest[users[i].ID], users[i].FirstPost.ID)

		inverseHasManyAssertChaperoned(t, users[i].FirstPost, &users[i])
	}
}

func TestInverseRelationHasMany_OneOfManyInverseRelationIsProperlySetToParentWhenEagerLoaded(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	oldest := map[uint]uint{}
	for id := uint(1); id <= 3; id++ {
		_, posts := inverseHasManySeedUserWithPosts(t, tx, id, 3)
		oldest[id] = posts[0].ID
	}

	users, err := tx.Query[inverseHasManyUser]().With("FirstPost").Get()
	require.NoError(t, err)
	require.Len(t, users, 3)

	for i := range users {
		require.NotNil(t, users[i].FirstPost)

		assert.Equal(t, oldest[users[i].ID], users[i].FirstPost.ID)

		inverseHasManyAssertChaperoned(t, users[i].FirstPost, &users[i])
	}
}

func TestInverseRelationHasMany_HasManyInverseRelationIsProperlySetToParentWhenMakingMany(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	user := inverseHasManySeedUser(t, tx, 1)

	posts, err := tx.HasMany[inverseHasManyPost](&user, "Posts").MakeMany([]map[string]any{{}, {}, {}})
	require.NoError(t, err)
	require.Len(t, posts, 3)

	for i := range posts {
		assert.Zero(t, posts[i].ID, "makeMany() builds the children without persisting them")
		inverseHasManyAssertChaperoned(t, &posts[i], &user)
	}
}

func TestInverseRelationHasMany_HasManyInverseRelationIsProperlySetToParentWhenCreatingMany(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	user := inverseHasManySeedUser(t, tx, 1)

	posts := make([]inverseHasManyPost, 3)
	require.NoError(t, tx.HasMany[inverseHasManyPost](&user, "Posts").CreateMany(posts))

	for i := range posts {
		require.NotZero(t, posts[i].ID)
		inverseHasManyAssertChaperoned(t, &posts[i], &user)
	}
}

func TestInverseRelationHasMany_HasManyInverseRelationIsProperlySetToParentWhenCreatingManyQuietly(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	user := inverseHasManySeedUser(t, tx, 1)

	posts := make([]inverseHasManyPost, 3)
	require.NoError(t, tx.HasMany[inverseHasManyPost](&user, "Posts").CreateManyQuietly(posts))

	for i := range posts {
		require.NotZero(t, posts[i].ID)
		inverseHasManyAssertChaperoned(t, &posts[i], &user)
	}
}

func TestInverseRelationHasMany_HasManyInverseRelationIsProperlySetToParentWhenSavingMany(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	user := inverseHasManySeedUser(t, tx, 1)

	posts := make([]inverseHasManyPost, 3)
	require.NoError(t, tx.HasMany[inverseHasManyPost](&user, "Posts").SaveMany(posts))

	for i := range posts {
		require.NotZero(t, posts[i].ID)
		inverseHasManyAssertChaperoned(t, &posts[i], &user)
	}
}

func TestInverseRelationHasMany_HasManyInverseRelationIsProperlySetToParentWhenUpdatingMany(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	user := inverseHasManySeedUser(t, tx, 1)

	posts := make([]inverseHasManyPost, 0, 3)
	for id := uint(2); id <= 4; id++ {
		other := inverseHasManySeedUser(t, tx, id)
		post := inverseHasManyPost{UserID: other.ID}
		require.NoError(t, tx.Query[inverseHasManyPost]().Create(&post))
		posts = append(posts, post)
	}

	for i := range posts {
		assert.NotEqual(t, user.ID, inverseHasManyLoadUser(t, tx, &posts[i]).ID)
	}

	require.NoError(t, tx.HasMany[inverseHasManyPost](&user, "Posts").SaveMany(posts))

	for i := range posts {
		inverseHasManyAssertChaperoned(t, &posts[i], &user)
	}
}

// --- relation read path (HasMany / HasOne) -----------------------------------

func TestInverseRelationHasMany_HasManyInverseRelationIsSetOnRelationQueryGet(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	user, _ := inverseHasManySeedUserWithPosts(t, tx, 1, 3)

	posts, err := tx.HasMany[inverseHasManyPost](&user, "Posts").Get()
	require.NoError(t, err)
	require.Len(t, posts, 3)

	for i := range posts {
		inverseHasManyAssertChaperoned(t, &posts[i], &user)
	}
}

func TestInverseRelationHasMany_HasManyInverseRelationIsSetOnRelationQueryFirst(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	user, _ := inverseHasManySeedUserWithPosts(t, tx, 1, 3)

	post, err := tx.HasMany[inverseHasManyPost](&user, "Posts").First()
	require.NoError(t, err)
	require.NotNil(t, post)

	inverseHasManyAssertChaperoned(t, post, &user)
}

func TestInverseRelationHasMany_LatestOfManyInverseRelationIsSetOnRelationQueryFirst(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	user, posts := inverseHasManySeedUserWithPosts(t, tx, 1, 3)
	newest := posts[len(posts)-1].ID

	last, err := tx.HasOne[inverseHasManyPost](&user, "LastPost").First()
	require.NoError(t, err)
	require.NotNil(t, last)
	assert.Equal(t, newest, last.ID)

	inverseHasManyAssertChaperoned(t, last, &user)
}

func TestInverseRelationHasMany_HasManyInverseRelationIsSetOnConstrainedRelationQueryGet(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	user, _ := inverseHasManySeedUserWithPosts(t, tx, 1, 3)

	posts, err := tx.HasMany[inverseHasManyPost](&user, "Posts").Where("id", ">", 0).Get()
	require.NoError(t, err)
	require.Len(t, posts, 3)

	for i := range posts {
		inverseHasManyAssertChaperoned(t, &posts[i], &user)
	}
}

func TestInverseRelationHasMany_WidenedRelationQueryLinksEveryReturnedRow(t *testing.T) {
	tx := newRelationQuery(t)
	inverseHasManySchema(t, tx)

	userA, _ := inverseHasManySeedUserWithPosts(t, tx, 1, 3)
	userB, _ := inverseHasManySeedUserWithPosts(t, tx, 2, 2)

	all, err := tx.HasMany[inverseHasManyPost](&userA, "Posts").OrWhere("user_id", userB.ID).Get()
	require.NoError(t, err)
	require.Len(t, all, 5)

	linkedToA, linkedToB := 0, 0
	for i := range all {
		require.NotNil(t, all[i].User, "every row of the widened result must carry the parent as its inverse relation")
		assert.Same(t, &userA, all[i].User)

		switch all[i].UserID {
		case userA.ID:
			linkedToA++
		case userB.ID:
			linkedToB++
		}
	}
	assert.Equal(t, 3, linkedToA, "the result holds the parent's own rows")
	assert.Equal(t, 2, linkedToB, "and the other parent's rows the widening added")
}
