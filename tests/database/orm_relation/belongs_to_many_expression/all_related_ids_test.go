package belongs_to_many_expression

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
)

// This file ports EloquentBelongsToManyTest::testCanRetrieveRelatedIds (Laravel's
// tests/Integration/Database/EloquentBelongsToManyTest.php:1016): $post->tags()->allRelatedIds()
// queries the pivot table directly (`$this->newPivotQuery()->pluck($this->relatedPivotKey)`),
// replaying the relation's pivot wheres (OnPivotQuery and any call-time WherePivot* clauses) ahead
// of the parent key (and morph type) predicates, without joining the related table.
func TestBelongsToManyExpression_AllRelatedIds(t *testing.T) {
	query := newRelationQuery(t)
	belongsToManyExpressionSchema(t, query)
	belongsToManyExpressionSeedData(t, query)

	post := belongsToManyExpressionFirstPost(t, query)

	// $post->tags()->allRelatedIds(): post 1 is attached to tags 1 and 2 (types t1 / t2). The
	// pivot rows' order follows the sqlite plan over a map-ordered sync, so the ids are compared
	// as a set.
	relation, ok := cloneRelationQuery(t, query).Related(&post, "Tags").(contractsorm.BelongsToManyRelation)
	require.True(t, ok, "Related must return a many-to-many relation object")

	ids := []uint{}
	require.NoError(t, relation.AllRelatedIds(&ids))
	assert.ElementsMatch(t, []uint{1, 2}, ids)

	// $post->tags()->wherePivot('type', 't1')->allRelatedIds(): the call-time pivot constraint
	// replays onto the fresh pivot query and narrows the plucked ids to tag 1.
	scoped, ok := cloneRelationQuery(t, query).Related(&post, "Tags").(contractsorm.BelongsToManyRelation)
	require.True(t, ok, "Related must return a many-to-many relation object")

	scopedIDs := []uint{}
	require.NoError(t, scoped.WherePivot("type", "t1").AllRelatedIds(&scopedIDs))
	assert.Equal(t, []uint{1}, scopedIDs)
}

type allRelatedIdsCorpusPost struct {
	ID    uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Title string `gorm:"column:title"`

	Tags []*allRelatedIdsCorpusTag `gorm:"-"`
}

func (allRelatedIdsCorpusPost) TableName() string { return "posts" }

func (allRelatedIdsCorpusPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Tags": contractsorm.Many2Many{
			Related:         &allRelatedIdsCorpusTag{},
			Table:           "posts_tags",
			ForeignPivotKey: "post_id",
			RelatedPivotKey: "tag_id",
			OnPivotQuery: func(q contractsorm.PivotQuery) contractsorm.PivotQuery {
				return q.Where("flag", "<>", "exclude")
			},
		},
	}
}

type allRelatedIdsCorpusTag struct {
	ID   uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Name string `gorm:"column:name"`
}

func (allRelatedIdsCorpusTag) TableName() string { return "tags" }

// TestBelongsToManyExpression_AllRelatedIdsWithMissingRelatedRow ports Laravel's
// EloquentBelongsToManyTest::testCanRetrieveRelatedIds verbatim: three pivot rows are inserted for
// post 1 — tag_id 1 (flag ”), tag_id 2 (flag 'exclude', filtered out by OnPivotQuery) and
// tag_id 3 (flag ”, orphan pivot row with no row in tags) — while tags holds only ids 1 and 2.
// Because AllRelatedIds reads the pivot table directly without joining tags, it returns [1, 3].
func TestBelongsToManyExpression_AllRelatedIdsWithMissingRelatedRow(t *testing.T) {
	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table posts (id integer primary key autoincrement, title varchar not null)`,
		`create table tags (id integer primary key autoincrement, name varchar not null)`,
		`create table posts_tags (post_id integer not null, tag_id integer not null, flag varchar not null default '')`,
	)

	post := allRelatedIdsCorpusPost{Title: "First Post"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&post))
	require.Equal(t, uint(1), post.ID)

	tag1 := allRelatedIdsCorpusTag{Name: "excluded"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&tag1))
	tag2 := allRelatedIdsCorpusTag{Name: "included"}
	require.NoError(t, cloneRelationQuery(t, query).Create(&tag2))

	require.NoError(t, cloneRelationQuery(t, query).Table("posts_tags").Create([]map[string]any{
		{"post_id": post.ID, "tag_id": 1, "flag": ""},
		{"post_id": post.ID, "tag_id": 2, "flag": "exclude"},
		{"post_id": post.ID, "tag_id": 3, "flag": ""},
	}))

	relation, ok := cloneRelationQuery(t, query).Related(&post, "Tags").(contractsorm.BelongsToManyRelation)
	require.True(t, ok, "Related must return a many-to-many relation object")

	ids := []uint{}
	require.NoError(t, relation.AllRelatedIds(&ids))
	assert.Equal(t, []uint{1, 3}, ids)
}
