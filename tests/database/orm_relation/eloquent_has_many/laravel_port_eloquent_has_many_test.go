package eloquent_has_many

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/support/carbon"
	"github.com/gradii/framework/support/str"
)

// This file ports Laravel's tests/Integration/Database/EloquentHasManyTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, in corpus order, named
// TestEloquentHasMany_<method without the test prefix>, running against a real sqlite database.

// --- models ------------------------------------------------------------------

// ehmUser ports Illuminate\Tests\Integration\Database\EloquentHasManyTestUser.
type ehmUser struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`

	Logins []*ehmLogin `gorm:"-" db:"-"`
	Posts  []*ehmPost  `gorm:"-" db:"-"`
}

func (ehmUser) TableName() string { return "eloquent_has_many_test_users" }

func (ehmUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Logins": contractsorm.HasMany{
			Related:    &ehmLogin{},
			ForeignKey: "eloquent_has_many_test_user_id",
		},
		"Posts": contractsorm.HasMany{
			Related:    &ehmPost{},
			ForeignKey: "eloquent_has_many_test_user_id",
		},
	}
}

// ehmLogin ports Illuminate\Tests\Integration\Database\EloquentHasManyTestLogin.
type ehmLogin struct {
	ID                        uint64           `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	EloquentHasManyTestUserID uint64           `gorm:"column:eloquent_has_many_test_user_id" db:"eloquent_has_many_test_user_id"`
	LoginTime                 *carbon.DateTime `gorm:"column:login_time" db:"login_time"`
}

func (ehmLogin) TableName() string { return "eloquent_has_many_test_logins" }

// ehmPost ports Illuminate\Tests\Integration\Database\EloquentHasManyTestPost.
type ehmPost struct {
	databaseorm.Timestamps
	ID                        uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	EloquentHasManyTestUserID uint64 `gorm:"column:eloquent_has_many_test_user_id" db:"eloquent_has_many_test_user_id"`
	Title                     string `gorm:"column:title" db:"title"`
}

func (ehmPost) TableName() string { return "eloquent_has_many_test_posts" }

// ehmPostIs mirrors Eloquent's Model::is(?Model $model) for two ehmPost instances.
func ehmPostIs(a, b *ehmPost) bool {
	return a != nil && b != nil && a.ID != 0 && a.ID == b.ID && a.TableName() == b.TableName()
}

// --- schema ------------------------------------------------------------------

// ehmSetup mirrors EloquentHasManyTest::afterRefreshingDatabase().
func ehmSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table eloquent_has_many_test_users (id integer primary key autoincrement)`,
		`create table eloquent_has_many_test_posts (id integer primary key autoincrement, eloquent_has_many_test_user_id integer not null, title varchar not null unique, created_at datetime null, updated_at datetime null)`,
		`create table eloquent_has_many_test_logins (id integer primary key autoincrement, eloquent_has_many_test_user_id integer not null, login_time timestamp not null)`,
	)

	return query
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentHasMany_CanGetHasOneFromHasManyRelationship(t *testing.T) {
	query := ehmSetup(t)

	user := ehmUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	login := ehmLogin{LoginTime: carbon.NewDateTime(carbon.Now())}
	loginsRel, ok := cloneRelationQuery(t, query).Related(&user, "Logins").(contractsorm.HasManyRelation)
	require.True(t, ok)
	require.NoError(t, loginsRel.Create(&login))

	oneRel := cloneRelationQuery(t, query).Related(&user, "Logins").(contractsorm.HasManyRelation).One()
	require.NotNil(t, oneRel)
	_, isHasOne := any(oneRel).(contractsorm.HasOneRelation)
	assert.True(t, isHasOne)
}

func TestEloquentHasMany_HasOneRelationshipFromHasMany(t *testing.T) {
	query := ehmSetup(t)

	user := ehmUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	middleLogin := ehmLogin{
		EloquentHasManyTestUserID: user.ID,
		LoginTime:                 carbon.NewDateTime(carbon.Parse("2020-09-29")),
	}
	require.NoError(t, cloneRelationQuery(t, query).Create(&middleLogin))

	latestLogin := ehmLogin{
		EloquentHasManyTestUserID: user.ID,
		LoginTime:                 carbon.NewDateTime(carbon.Parse("2023-03-14")),
	}
	require.NoError(t, cloneRelationQuery(t, query).Create(&latestLogin))

	oldestLogin := ehmLogin{
		EloquentHasManyTestUserID: user.ID,
		LoginTime:                 carbon.NewDateTime(carbon.Parse("2010-01-01")),
	}
	require.NoError(t, cloneRelationQuery(t, query).Create(&oldestLogin))

	// Mirrors `$this->logins()->one()->oldestOfMany('login_time')` and
	// `$this->logins()->one()->latestOfMany('login_time')` on EloquentHasManyTestUser.
	oldestOne := cloneRelationQuery(t, query).Related(&user, "Logins").(contractsorm.HasManyRelation).One()
	oldestOne.OldestOfMany("login_time")
	var gotOldest ehmLogin
	require.NoError(t, oldestOne.GetResults(&gotOldest))

	latestOne := cloneRelationQuery(t, query).Related(&user, "Logins").(contractsorm.HasManyRelation).One()
	latestOne.LatestOfMany("login_time")
	var gotLatest ehmLogin
	require.NoError(t, latestOne.GetResults(&gotLatest))

	assert.Equal(t, oldestLogin.ID, gotOldest.ID)
	assert.Equal(t, latestLogin.ID, gotLatest.ID)
}

func TestEloquentHasMany_FirstOrCreate(t *testing.T) {
	query := ehmSetup(t)

	user := ehmUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	post1 := ehmPost{Title: str.Random(16)}
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "Posts").(contractsorm.HasManyRelation).Create(&post1))

	var post2 ehmPost
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "Posts").(contractsorm.HasManyRelation).FirstOrCreate(
		&post2,
		map[string]any{"title": post1.Title},
	))

	assert.True(t, ehmPostIs(&post1, &post2))

	var posts []ehmPost
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "Posts").Get(&posts))
	assert.Len(t, posts, 1)
}

func TestEloquentHasMany_FirstOrCreateWithinTransaction(t *testing.T) {
	query := ehmSetup(t)

	user := ehmUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	post1 := ehmPost{Title: str.Random(16)}
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "Posts").(contractsorm.HasManyRelation).Create(&post1))

	tx, err := cloneRelationQuery(t, query).BeginTransaction()
	require.NoError(t, err)

	var post2 ehmPost
	require.NoError(t, tx.Related(&user, "Posts").(contractsorm.HasManyRelation).FirstOrCreate(
		&post2,
		map[string]any{"title": post1.Title},
	))
	assert.True(t, ehmPostIs(&post1, &post2))

	require.NoError(t, tx.Commit())

	var posts []ehmPost
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "Posts").Get(&posts))
	assert.Len(t, posts, 1)
}

func TestEloquentHasMany_CreateOrFirst(t *testing.T) {
	query := ehmSetup(t)

	user := ehmUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	var post1 ehmPost
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "Posts").(contractsorm.HasManyRelation).CreateOrFirst(
		&post1,
		map[string]any{"title": str.Random(16)},
	))

	var post2 ehmPost
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "Posts").(contractsorm.HasManyRelation).CreateOrFirst(
		&post2,
		map[string]any{"title": post1.Title},
	))

	assert.True(t, ehmPostIs(&post1, &post2))

	var posts []ehmPost
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "Posts").Get(&posts))
	assert.Len(t, posts, 1)
}

func TestEloquentHasMany_CreateOrFirstWithinTransaction(t *testing.T) {
	query := ehmSetup(t)

	user := ehmUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	post1 := ehmPost{Title: str.Random(16)}
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "Posts").(contractsorm.HasManyRelation).Create(&post1))

	tx, err := cloneRelationQuery(t, query).BeginTransaction()
	require.NoError(t, err)

	var post2 ehmPost
	require.NoError(t, tx.Related(&user, "Posts").(contractsorm.HasManyRelation).CreateOrFirst(
		&post2,
		map[string]any{"title": post1.Title},
	))
	assert.True(t, ehmPostIs(&post1, &post2))

	require.NoError(t, tx.Commit())

	var posts []ehmPost
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "Posts").Get(&posts))
	assert.Len(t, posts, 1)
}
