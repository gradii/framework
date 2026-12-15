package eloquent_where_has

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	databasequery "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
)

// This file ports Laravel's tests/Integration/Database/EloquentWhereHasTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, in corpus order, named
// TestEloquentWhereHas_<method without the test prefix>, running against a real sqlite database.
//
// # Mapping notes
//
//   - Post declares `protected $withCount = ['comments'];` in the PHP corpus to verify that default
//     relationship count sub-selects on a related model do not break EXISTS compilation in
//     whereHas / whereRelation. Go models carry no model-level `$withCount`, so User's `Posts`
//     relation attaches `WithCount("Comments")` via OnQuery — exercising the same multi-column
//     default select on the related builder while EXISTS keeps `select *` (or the callback's
//     selectRaw).
//   - QueriesRelationships::whereMorphRelation / orWhereMorphRelation / whereMorphDoesntHaveRelation
//     / orWhereMorphDoesntHaveRelation are 4-line wrappers in Laravel forwarding to
//     whereHasMorph / orWhereHasMorph / whereDoesntHaveMorph / orWhereDoesntHaveMorph with a
//     single-clause `fn ($query) => $query->where($column, $operator, $value)` callback; the Go
//     contract expresses them directly through those four *HasMorph methods.

const eloquentWhereHasPostMorphClass = "Illuminate\\Tests\\Integration\\Database\\EloquentWhereHasTest\\Post"

// --- models ------------------------------------------------------------------

// ewhComment ports Illuminate\Tests\Integration\Database\EloquentWhereHasTest\Comment.
type ewhComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (ewhComment) TableName() string { return "comments" }

func (ewhComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{Name: "commentable"},
	}
}

// ewhPost ports Illuminate\Tests\Integration\Database\EloquentWhereHasTest\Post.
type ewhPost struct {
	ID            uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID        uint64 `gorm:"column:user_id" db:"user_id"`
	Public        bool   `gorm:"column:public" db:"public"`
	CommentsCount int64  `gorm:"column:comments_count;->" db:"comments_count"`

	Comments []*ewhComment `gorm:"-" db:"-"`
	Texts    []*ewhText    `gorm:"-" db:"-"`
	User     *ewhUser      `gorm:"-" db:"-"`
}

func (ewhPost) TableName() string { return "posts" }

func (ewhPost) MorphClass() string { return eloquentWhereHasPostMorphClass }

func (ewhPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Comments": contractsorm.MorphMany{Related: &ewhComment{}, Name: "commentable"},
		"Texts":    contractsorm.HasMany{Related: &ewhText{}, ForeignKey: "post_id"},
		"User":     contractsorm.BelongsTo{Related: &ewhUser{}, ForeignKey: "user_id"},
	}
}

// ewhText ports Illuminate\Tests\Integration\Database\EloquentWhereHasTest\Text.
type ewhText struct {
	ID      uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	PostID  uint64 `gorm:"column:post_id" db:"post_id"`
	Content string `gorm:"column:content" db:"content"`

	Post *ewhPost `gorm:"-" db:"-"`
}

func (ewhText) TableName() string { return "texts" }

func (ewhText) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Post": contractsorm.BelongsTo{Related: &ewhPost{}, ForeignKey: "post_id"},
	}
}

// ewhUser ports Illuminate\Tests\Integration\Database\EloquentWhereHasTest\User.
type ewhUser struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`

	Posts []*ewhPost `gorm:"-" db:"-"`
}

func (ewhUser) TableName() string { return "users" }

func (ewhUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{
			Related:    &ewhPost{},
			ForeignKey: "user_id",
			// Mirrors `protected $withCount = ['comments'];` on Post in the corpus.
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.WithCount("Comments")
			},
		},
	}
}

func init() {
	morphmap.Register(map[string]any{
		eloquentWhereHasPostMorphClass: &ewhPost{},
	})
}

// --- schema & seeding --------------------------------------------------------

// ewhSetup mirrors EloquentWhereHasTest::afterRefreshingDatabase(): creates the four tables and
// seeds user 1 (public post -> comment 1, text 'test') and user 2 (non-public post -> comment 2,
// text 'test2') using the corpus's associate() + save() flow.
func ewhSetup(t *testing.T) (contractsorm.Query, contractsdb.DB) {
	t.Helper()

	morphmap.Register(map[string]any{
		eloquentWhereHasPostMorphClass: &ewhPost{},
	})

	query, db := newRelationQueryAndDB(t)
	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement)`,
		`create table posts (id integer primary key autoincrement, user_id integer not null, public boolean not null)`,
		`create table texts (id integer primary key autoincrement, post_id integer not null, content text not null)`,
		`create table comments (id integer primary key autoincrement, commentable_type varchar not null, commentable_id integer not null)`,
	)

	user1 := ewhUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user1))
	post1 := ewhPost{Public: true}
	require.NoError(t, cloneRelationQuery(t, query).WithZero("public").Related(&post1, "User").(contractsorm.BelongsToRelation).Associate(&user1))
	comment1 := ewhComment{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&comment1, "Commentable").(contractsorm.MorphToRelation).Associate(&post1))
	text1 := ewhText{Content: "test"}
	require.NoError(t, cloneRelationQuery(t, query).Related(&text1, "Post").(contractsorm.BelongsToRelation).Associate(&post1))

	user2 := ewhUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user2))
	post2 := ewhPost{Public: false}
	// Create with WithZero("public") after setting user_id so SQLite's NOT NULL `public` column
	// receives explicit false (0).
	post2.UserID = user2.ID
	require.NoError(t, cloneRelationQuery(t, query).WithZero("public").Save(&post2))
	comment2 := ewhComment{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&comment2, "Commentable").(contractsorm.MorphToRelation).Associate(&post2))
	text2 := ewhText{Content: "test2"}
	require.NoError(t, cloneRelationQuery(t, query).Related(&text2, "Post").(contractsorm.BelongsToRelation).Associate(&post2))

	return query, db
}

type ewhCallbackCase struct {
	name             string
	callbackEloquent contractsorm.RelationCallback
	callbackQuery    func(contractsorm.Query) func(*databasequery.Builder) *databasequery.Builder
}

// ewhDataProviderWhereRelationCallback ports EloquentWhereHasTest::dataProviderWhereRelationCallback().
func ewhDataProviderWhereRelationCallback() []ewhCallbackCase {
	makeCase := func(name string, value bool) ewhCallbackCase {
		return ewhCallbackCase{
			name: name,
			callbackEloquent: func(builder contractsorm.Query) contractsorm.Query {
				return builder.SelectRaw("id").Where("public", value)
			},
			callbackQuery: func(ormQuery contractsorm.Query) func(*databasequery.Builder) *databasequery.Builder {
				hasMany := ormQuery.Related(&ewhUser{}, "Posts").(contractsorm.HasManyRelation)
				parentKey := hasMany.GetQualifiedParentKeyName()
				foreignKey := hasMany.GetQualifiedForeignKeyName()

				return func(builder *databasequery.Builder) *databasequery.Builder {
					builder.From("posts", "").AddSelect("*").WhereColumn(
						parentKey,
						"=",
						foreignKey,
						core.BooleanAnd,
					)
					builder.SelectRaw("id", nil).Where("public", value)
					return builder
				}
			},
		}
	}

	return []ewhCallbackCase{
		makeCase("Find user with post.public = true", true),
		makeCase("Find user with post.public = false", false),
	}
}

func ewhUserIDs(users []ewhUser) []uint64 {
	ids := make([]uint64, len(users))
	for i, u := range users {
		ids[i] = u.ID
	}
	return ids
}

func ewhCommentIDs(comments []ewhComment) []uint64 {
	ids := make([]uint64, len(comments))
	for i, c := range comments {
		ids[i] = c.ID
	}
	return ids
}

// --- ports of the corpus (in exact PHP method order) -------------------------

func TestEloquentWhereHas_WhereRelationCallback(t *testing.T) {
	for _, tc := range ewhDataProviderWhereRelationCallback() {
		t.Run(tc.name, func(t *testing.T) {
			query, db := ewhSetup(t)

			userWhereRelation := cloneRelationQuery(t, query).Model(&ewhUser{}).WhereRelation("Posts", tc.callbackEloquent)
			userWhereHas := cloneRelationQuery(t, query).Model(&ewhUser{}).WhereHas("Posts", tc.callbackEloquent)
			dbQuery := db.Table("users").WhereExists(tc.callbackQuery(cloneRelationQuery(t, query)))

			var dummy []ewhUser
			assert.Equal(t, userWhereRelation.ToSql().Get(&dummy), dbQuery.ToSql().Get())
			assert.Equal(t, userWhereRelation.ToSql().Get(&dummy), userWhereHas.ToSql().Get(&dummy))
			assert.Equal(t, userWhereHas.ToSql().Get(&dummy), dbQuery.ToSql().Get())

			var firstRel, firstHas, firstDB ewhUser
			require.NoError(t, userWhereRelation.First(&firstRel))
			require.NoError(t, userWhereHas.First(&firstHas))
			require.NoError(t, dbQuery.First(&firstDB))
			require.NotZero(t, firstRel.ID)

			assert.Equal(t, firstRel.ID, firstDB.ID)
			assert.Equal(t, firstRel.ID, firstHas.ID)
			assert.Equal(t, firstHas.ID, firstDB.ID)
		})
	}
}

func TestEloquentWhereHas_OrWhereRelationCallback(t *testing.T) {
	for _, tc := range ewhDataProviderWhereRelationCallback() {
		t.Run(tc.name, func(t *testing.T) {
			query, db := ewhSetup(t)

			userOrWhereRelation := cloneRelationQuery(t, query).Model(&ewhUser{}).OrWhereRelation("Posts", tc.callbackEloquent)
			userOrWhereHas := cloneRelationQuery(t, query).Model(&ewhUser{}).OrWhereHas("Posts", tc.callbackEloquent)
			dbQuery := db.Table("users").OrWhereExists(tc.callbackQuery(cloneRelationQuery(t, query)))

			var dummy []ewhUser
			assert.Equal(t, userOrWhereRelation.ToSql().Get(&dummy), dbQuery.ToSql().Get())
			assert.Equal(t, userOrWhereRelation.ToSql().Get(&dummy), userOrWhereHas.ToSql().Get(&dummy))
			assert.Equal(t, userOrWhereHas.ToSql().Get(&dummy), dbQuery.ToSql().Get())

			var firstRel, firstHas, firstDB ewhUser
			require.NoError(t, userOrWhereRelation.First(&firstRel))
			require.NoError(t, userOrWhereHas.First(&firstHas))
			require.NoError(t, dbQuery.First(&firstDB))
			require.NotZero(t, firstRel.ID)

			assert.Equal(t, firstRel.ID, firstDB.ID)
			assert.Equal(t, firstRel.ID, firstHas.ID)
			assert.Equal(t, firstHas.ID, firstDB.ID)
		})
	}
}

func TestEloquentWhereHas_WhereDoesntRelationCallback(t *testing.T) {
	for _, tc := range ewhDataProviderWhereRelationCallback() {
		t.Run(tc.name, func(t *testing.T) {
			query, db := ewhSetup(t)

			userWhereDoesntRelation := cloneRelationQuery(t, query).Model(&ewhUser{}).WhereDoesntHaveRelation("Posts", tc.callbackEloquent)
			userWhereHas := cloneRelationQuery(t, query).Model(&ewhUser{}).WhereDoesntHave("Posts", tc.callbackEloquent)
			dbQuery := db.Table("users").WhereNotExists(tc.callbackQuery(cloneRelationQuery(t, query)))

			var dummy []ewhUser
			assert.Equal(t, userWhereDoesntRelation.ToSql().Get(&dummy), dbQuery.ToSql().Get())
			assert.Equal(t, userWhereDoesntRelation.ToSql().Get(&dummy), userWhereHas.ToSql().Get(&dummy))
			assert.Equal(t, userWhereHas.ToSql().Get(&dummy), dbQuery.ToSql().Get())

			var firstRel, firstHas, firstDB ewhUser
			require.NoError(t, userWhereDoesntRelation.First(&firstRel))
			require.NoError(t, userWhereHas.First(&firstHas))
			require.NoError(t, dbQuery.First(&firstDB))
			require.NotZero(t, firstRel.ID)

			assert.Equal(t, firstRel.ID, firstDB.ID)
			assert.Equal(t, firstRel.ID, firstHas.ID)
			assert.Equal(t, firstHas.ID, firstDB.ID)
		})
	}
}

func TestEloquentWhereHas_OrWhereDoesntRelationCallback(t *testing.T) {
	for _, tc := range ewhDataProviderWhereRelationCallback() {
		t.Run(tc.name, func(t *testing.T) {
			query, db := ewhSetup(t)

			userOrWhereDoesntRelation := cloneRelationQuery(t, query).Model(&ewhUser{}).OrWhereDoesntHaveRelation("Posts", tc.callbackEloquent)
			userOrWhereHas := cloneRelationQuery(t, query).Model(&ewhUser{}).OrWhereDoesntHave("Posts", tc.callbackEloquent)
			dbQuery := db.Table("users").OrWhereNotExists(tc.callbackQuery(cloneRelationQuery(t, query)))

			var dummy []ewhUser
			assert.Equal(t, userOrWhereDoesntRelation.ToSql().Get(&dummy), dbQuery.ToSql().Get())
			assert.Equal(t, userOrWhereDoesntRelation.ToSql().Get(&dummy), userOrWhereHas.ToSql().Get(&dummy))
			assert.Equal(t, userOrWhereHas.ToSql().Get(&dummy), dbQuery.ToSql().Get())

			var firstRel, firstHas, firstDB ewhUser
			require.NoError(t, userOrWhereDoesntRelation.First(&firstRel))
			require.NoError(t, userOrWhereHas.First(&firstHas))
			require.NoError(t, dbQuery.First(&firstDB))
			require.NotZero(t, firstRel.ID)

			assert.Equal(t, firstRel.ID, firstDB.ID)
			assert.Equal(t, firstRel.ID, firstHas.ID)
			assert.Equal(t, firstHas.ID, firstDB.ID)
		})
	}
}

func TestEloquentWhereHas_WhereRelation(t *testing.T) {
	query, _ := ewhSetup(t)

	var users []ewhUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ewhUser{}).
		WhereRelation("Posts", "public", true).
		Get(&users))
	assert.Equal(t, []uint64{1}, ewhUserIDs(users))
}

func TestEloquentWhereHas_OrWhereRelation(t *testing.T) {
	query, _ := ewhSetup(t)

	var users []ewhUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ewhUser{}).
		WhereRelation("Posts", "public", true).
		OrWhereRelation("Posts", "public", false).
		Get(&users))
	assert.Equal(t, []uint64{1, 2}, ewhUserIDs(users))
}

func TestEloquentWhereHas_NestedWhereRelation(t *testing.T) {
	query, _ := ewhSetup(t)

	var users []ewhUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ewhUser{}).
		WhereRelation("Posts.Texts", "content", "test").
		Get(&users))
	assert.Equal(t, []uint64{1}, ewhUserIDs(users))
}

func TestEloquentWhereHas_NestedOrWhereRelation(t *testing.T) {
	query, _ := ewhSetup(t)

	var users []ewhUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ewhUser{}).
		WhereRelation("Posts.Texts", "content", "test").
		OrWhereRelation("Posts.Texts", "content", "test2").
		Get(&users))
	assert.Equal(t, []uint64{1, 2}, ewhUserIDs(users))
}

func TestEloquentWhereHas_WhereMorphRelation(t *testing.T) {
	query, _ := ewhSetup(t)

	// Laravel's whereMorphRelation('commentable', '*', 'public', true) delegates directly to
	// whereHasMorph('commentable', '*', fn ($q) => $q->where('public', true)).
	var comments []ewhComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&ewhComment{}).
		WhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("public", true)
		}).
		Get(&comments))
	assert.Equal(t, []uint64{1}, ewhCommentIDs(comments))
}

func TestEloquentWhereHas_OrWhereMorphRelation(t *testing.T) {
	query, _ := ewhSetup(t)

	var comments []ewhComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&ewhComment{}).
		WhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("public", true)
		}).
		OrWhereHasMorph("Commentable", []any{"*"}, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("public", false)
		}).
		Get(&comments))
	assert.Equal(t, []uint64{1, 2}, ewhCommentIDs(comments))
}

func TestEloquentWhereHas_WhereDoesntHaveRelation(t *testing.T) {
	query, _ := ewhSetup(t)

	var users []ewhUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ewhUser{}).
		WhereDoesntHaveRelation("Posts", "public", true).
		Get(&users))
	assert.Equal(t, []uint64{2}, ewhUserIDs(users))
}

func TestEloquentWhereHas_OrWhereDoesntHaveRelation(t *testing.T) {
	query, _ := ewhSetup(t)

	var users []ewhUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ewhUser{}).
		WhereDoesntHaveRelation("Posts", "public", true).
		OrWhereDoesntHaveRelation("Posts", "public", false).
		Get(&users))
	assert.Equal(t, []uint64{1, 2}, ewhUserIDs(users))
}

func TestEloquentWhereHas_NestedWhereDoesntHaveRelation(t *testing.T) {
	query, _ := ewhSetup(t)

	var users []ewhUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ewhUser{}).
		WhereDoesntHaveRelation("Posts.Texts", "content", "test").
		Get(&users))
	assert.Equal(t, []uint64{2}, ewhUserIDs(users))
}

func TestEloquentWhereHas_NestedOrWhereDoesntHaveRelation(t *testing.T) {
	query, _ := ewhSetup(t)

	var users []ewhUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ewhUser{}).
		WhereDoesntHaveRelation("Posts.Texts", "content", "test").
		OrWhereDoesntHaveRelation("Posts.Texts", "content", "test2").
		Get(&users))
	assert.Equal(t, []uint64{1, 2}, ewhUserIDs(users))
}

func TestEloquentWhereHas_WhereMorphDoesntHaveRelation(t *testing.T) {
	query, _ := ewhSetup(t)

	var comments []ewhComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&ewhComment{}).
		WhereDoesntHaveMorph("Commentable", []any{"*"}, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("public", true)
		}).
		Get(&comments))
	assert.Equal(t, []uint64{2}, ewhCommentIDs(comments))
}

func TestEloquentWhereHas_OrWhereMorphDoesntHaveRelation(t *testing.T) {
	query, _ := ewhSetup(t)

	var comments []ewhComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&ewhComment{}).
		WhereDoesntHaveMorph("Commentable", []any{"*"}, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("public", true)
		}).
		OrWhereDoesntHaveMorph("Commentable", []any{"*"}, func(q contractsorm.Query) contractsorm.Query {
			return q.Where("public", false)
		}).
		Get(&comments))
	assert.Equal(t, []uint64{1, 2}, ewhCommentIDs(comments))
}

func TestEloquentWhereHas_WithCount(t *testing.T) {
	query, _ := ewhSetup(t)

	// User's Posts relation mounts WithCount("Comments") in OnQuery (mirroring Post's
	// `protected $withCount = ['comments'];`), proving EXISTS compilation succeeds and returns [1].
	var users []ewhUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ewhUser{}).
		WhereHas("Posts", func(q contractsorm.Query) contractsorm.Query {
			return q.Where("public", true)
		}).
		Get(&users))
	assert.Equal(t, []uint64{1}, ewhUserIDs(users))
}
