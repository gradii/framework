package belongs_to_many_expression

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	querybuilder "github.com/gradii/framework/database/query"
)

// This file ports Laravel's tests/Database/DatabaseEloquentBelongsToManyExpressionTest.php (12.x)
// onto the framework ORM: one Go test per Laravel test method, named
// TestBelongsToManyExpression_<method without the test prefix>.

// --- models ------------------------------------------------------------------

// belongsToManyExpressionPost ports DatabaseEloquentBelongsToManyExpressionTestTestPost: a table
// with only an auto-incrementing id and no timestamps.
type belongsToManyExpressionPost struct {
	ID uint `gorm:"column:id;primaryKey;autoIncrement"`

	Tags []*belongsToManyExpressionTag `gorm:"-"`
}

func (belongsToManyExpressionPost) TableName() string { return "posts" }

// Relations declares the corpus's tags(): morphToMany(Tag, 'taggable', 'taggables', 'taggable_id',
// 'tag_id', 'id', 'id').
func (belongsToManyExpressionPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Tags": contractsorm.MorphToMany{
			Related:         &belongsToManyExpressionTag{},
			Name:            "taggable",
			Table:           "taggables",
			ForeignPivotKey: "taggable_id",
			RelatedPivotKey: "tag_id",
			ParentKey:       "id",
			RelatedKey:      "id",
		},
	}
}

// belongsToManyExpressionTag ports DatabaseEloquentBelongsToManyExpressionTestTestTag: a table with
// only an auto-incrementing id and no timestamps.
type belongsToManyExpressionTag struct {
	ID uint `gorm:"column:id;primaryKey;autoIncrement"`
}

func (belongsToManyExpressionTag) TableName() string { return "tags" }

// belongsToManyExpressionTagDefaultScope is the Go stand-in for the corpus's
// Tag::addGlobalScope('default', static fn () => throw ...): a scope that throws, mounted by the
// tests on the relation query (ApplyScope).
func belongsToManyExpressionTagDefaultScope(contractsorm.Query[belongsToManyExpressionTag]) contractsorm.Query[belongsToManyExpressionTag] {
	panic("Default global scope.")
}

// --- schema and seeding ------------------------------------------------------

func belongsToManyExpressionSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table posts (id integer primary key autoincrement)`,
		`create table tags (id integer primary key autoincrement)`,
		`create table taggables (tag_id integer not null, taggable_id integer not null, type varchar(10) not null, taggable_type varchar not null)`,
	)
}

func belongsToManyExpressionSeedData(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	for id := uint(1); id <= 2; id++ {
		post := belongsToManyExpressionPost{ID: id}
		require.NoError(t, cloneEngineQuery(t, tx).Model(&post).Create(map[string]any{"id": id}))
	}
	for id := uint(1); id <= 3; id++ {
		tag := belongsToManyExpressionTag{ID: id}
		require.NoError(t, cloneEngineQuery(t, tx).Model(&tag).Create(map[string]any{"id": id}))
	}

	p1 := belongsToManyExpressionPost{ID: 1}
	_, err := tx.BelongsToMany[belongsToManyExpressionTag](&p1, "Tags").SyncWithPivot(map[any]map[string]any{
		uint(1): {"type": "t1"},
		uint(2): {"type": "t2"},
	})
	require.NoError(t, err)

	p2 := belongsToManyExpressionPost{ID: 2}
	_, err = tx.BelongsToMany[belongsToManyExpressionTag](&p2, "Tags").SyncWithPivot(map[any]map[string]any{
		uint(2): {"type": "t2"},
		uint(3): {"type": "t3"},
	})
	require.NoError(t, err)
}

// belongsToManyExpressionFirstPost ports Post::query()->firstOrFail(): the first posts row.
func belongsToManyExpressionFirstPost(t *testing.T, tx *contractsorm.Tx) belongsToManyExpressionPost {
	t.Helper()

	post, err := tx.Query[belongsToManyExpressionPost]().FirstOrFail()
	require.NoError(t, err)
	require.NotNil(t, post)

	return *post
}

// --- ports of the corpus -----------------------------------------------------

func TestBelongsToManyExpression_AmbiguousColumnsExpression(t *testing.T) {
	tx := newRelationQuery(t)
	belongsToManyExpressionSchema(t, tx)
	belongsToManyExpressionSeedData(t, tx)

	post := belongsToManyExpressionFirstPost(t, tx)

	// Laravel: tags()->wherePivotNotIn(new Expression("tag_id || '_' || type"), ['1_t1'])->get().
	tags, err := tx.BelongsToMany[belongsToManyExpressionTag](&post, "Tags").
		WherePivotNotIn(querybuilder.Expression{Value: "tag_id || '_' || type"}, []any{"1_t1"}).
		Get()
	require.NoError(t, err)

	require.Len(t, tags, 1)
	assert.Equal(t, uint(2), tags[0].ID)
}

func TestBelongsToManyExpression_QualifiedColumnExpression(t *testing.T) {
	tx := newRelationQuery(t)
	belongsToManyExpressionSchema(t, tx)
	belongsToManyExpressionSeedData(t, tx)

	// The corpus loads post 2 by key; the port reads the same row through FirstOrFail.
	post, err := tx.Query[belongsToManyExpressionPost]().Where("id", 2).FirstOrFail()
	require.NoError(t, err)
	require.NotNil(t, post)

	// Laravel: tags()->wherePivotNotIn(
	//     new Expression("taggables.tag_id || '_' || taggables.type"), ['2_t2'])->get().
	tags, err := tx.BelongsToMany[belongsToManyExpressionTag](post, "Tags").
		WherePivotNotIn(querybuilder.Expression{Value: "taggables.tag_id || '_' || taggables.type"}, []any{"2_t2"}).
		Get()
	require.NoError(t, err)

	require.Len(t, tags, 1)
	assert.Equal(t, uint(3), tags[0].ID)
}

func TestBelongsToManyExpression_GlobalScopesAreAppliedToBelongsToManyRelation(t *testing.T) {
	tx := newRelationQuery(t)
	belongsToManyExpressionSchema(t, tx)
	belongsToManyExpressionSeedData(t, tx)

	post := belongsToManyExpressionFirstPost(t, tx)

	var recovered any
	func() {
		defer func() { recovered = recover() }()
		_, _ = tx.BelongsToMany[belongsToManyExpressionTag](&post, "Tags").
			ApplyScope("default", belongsToManyExpressionTagDefaultScope).Get()
	}()

	require.NotNil(t, recovered, "the relation's mounted scope must run when the relation is read")
	assert.Equal(t, "Default global scope.", recovered)
}

func TestBelongsToManyExpression_GlobalScopesCanBeRemovedFromBelongsToManyRelation(t *testing.T) {
	tx := newRelationQuery(t)
	belongsToManyExpressionSchema(t, tx)
	belongsToManyExpressionSeedData(t, tx)

	post := belongsToManyExpressionFirstPost(t, tx)

	tags, err := tx.BelongsToMany[belongsToManyExpressionTag](&post, "Tags").
		ApplyScope("default", belongsToManyExpressionTagDefaultScope).
		RemoveScope("default").Get()
	require.NoError(t, err)
	assert.NotEmpty(t, tags)
}
