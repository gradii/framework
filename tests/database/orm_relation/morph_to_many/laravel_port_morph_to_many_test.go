package morph_to_many

import (
	"context"
	"database/sql"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	querybuilder "github.com/gradii/framework/database/query"
)

// This file ports Laravel's tests/Database/DatabaseEloquentMorphToManyTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, named
// TestMorphToMany_<method without the test prefix>.

// --- models ------------------------------------------------------------------

type morphToManyPost struct {
	ID   uint              `gorm:"column:id;primaryKey;autoIncrement"`
	Tags []*morphToManyTag `gorm:"-"`
}

func (morphToManyPost) TableName() string { return "posts" }

func (morphToManyPost) MorphClass() string { return "post" }

func (morphToManyPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Tags": contractsorm.MorphToMany{
			Related:         &morphToManyTag{},
			Name:            "taggable",
			Table:           "taggables",
			ForeignPivotKey: "taggable_id",
			RelatedPivotKey: "tag_id",
			ParentKey:       "id",
			RelatedKey:      "id",
		},
	}
}

type morphToManyVideo struct {
	ID   uint              `gorm:"column:id;primaryKey;autoIncrement"`
	Tags []*morphToManyTag `gorm:"-"`
}

func (morphToManyVideo) TableName() string { return "videos" }

func (morphToManyVideo) MorphClass() string { return "video" }

func (morphToManyVideo) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Tags": contractsorm.MorphToMany{
			Related:         &morphToManyTag{},
			Name:            "taggable",
			Table:           "taggables",
			ForeignPivotKey: "taggable_id",
			RelatedPivotKey: "tag_id",
			ParentKey:       "id",
			RelatedKey:      "id",
		},
	}
}

type morphToManyTag struct {
	ID uint `gorm:"column:id;primaryKey;autoIncrement"`
}

func (morphToManyTag) TableName() string { return "tags" }

type morphToManyTaggableRow struct {
	TaggableID   uint           `gorm:"column:taggable_id"`
	TaggableType string         `gorm:"column:taggable_type"`
	TagID        uint           `gorm:"column:tag_id"`
	Foo          sql.NullString `gorm:"column:foo"`
}

func (morphToManyTaggableRow) TableName() string { return "taggables" }

// --- schema and seeding ------------------------------------------------------

func morphToManySchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table posts (id integer primary key autoincrement)`,
		`create table videos (id integer primary key autoincrement)`,
		`create table tags (id integer primary key autoincrement)`,
		`create table taggables (taggable_id integer not null, taggable_type varchar not null, tag_id integer not null, foo varchar null)`,
	)
}

func morphToManySeedPost(t *testing.T, tx *contractsorm.Tx, id uint) morphToManyPost {
	t.Helper()

	post := morphToManyPost{ID: id}
	_, err := tx.Query[morphToManyPost]().FillAndInsert(map[string]any{"id": id})
	require.NoError(t, err)

	return post
}

func morphToManySeedVideo(t *testing.T, tx *contractsorm.Tx, id uint) morphToManyVideo {
	t.Helper()

	video := morphToManyVideo{ID: id}
	_, err := tx.Query[morphToManyVideo]().FillAndInsert(map[string]any{"id": id})
	require.NoError(t, err)

	return video
}

func morphToManySeedTag(t *testing.T, tx *contractsorm.Tx, id uint) morphToManyTag {
	t.Helper()

	tag := morphToManyTag{ID: id}
	_, err := tx.Query[morphToManyTag]().FillAndInsert(map[string]any{"id": id})
	require.NoError(t, err)

	return tag
}

func morphToManyAttach(t *testing.T, tx *contractsorm.Tx, parent any, ids ...any) {
	t.Helper()

	require.NoError(t, tx.MorphToMany[morphToManyTag](parent, "Tags").Attach(ids))
}

func morphToManyPivotRows(t *testing.T, tx *contractsorm.Tx) []morphToManyTaggableRow {
	t.Helper()

	rows, err := tx.Query[morphToManyTaggableRow]().OrderBy("tag_id").Get()
	require.NoError(t, err)

	return rows
}

// --- ports of the corpus -----------------------------------------------------

func TestMorphToMany_EagerConstraintsAreProperlyAdded(t *testing.T) {
	tx := newRelationQuery(t)
	morphToManySchema(t, tx)

	post1 := morphToManySeedPost(t, tx, 1)
	post2 := morphToManySeedPost(t, tx, 2)
	video1 := morphToManySeedVideo(t, tx, 1)
	_ = morphToManySeedTag(t, tx, 1)
	_ = morphToManySeedTag(t, tx, 2)
	_ = morphToManySeedTag(t, tx, 3)

	morphToManyAttach(t, tx, &post1, uint(1))
	morphToManyAttach(t, tx, &post2, uint(2))
	morphToManyAttach(t, tx, &video1, uint(3))

	posts, err := tx.Query[morphToManyPost]().With("Tags").OrderBy("id").Get()
	require.NoError(t, err)
	require.Len(t, posts, 2)

	require.Len(t, posts[0].Tags, 1)
	assert.Equal(t, uint(1), posts[0].Tags[0].ID)

	require.Len(t, posts[1].Tags, 1)
	assert.Equal(t, uint(2), posts[1].Tags[0].ID)
}

func TestMorphToMany_AttachInsertsPivotTableRecord(t *testing.T) {
	tx := newRelationQuery(t)
	morphToManySchema(t, tx)

	post := morphToManySeedPost(t, tx, 1)
	_ = morphToManySeedTag(t, tx, 2)

	require.NoError(t, tx.MorphToMany[morphToManyTag](&post, "Tags").
		AttachWithPivot(map[any]map[string]any{uint(2): {"foo": "bar"}}))

	rows := morphToManyPivotRows(t, tx)
	require.Len(t, rows, 1)
	assert.Equal(t, uint(1), rows[0].TaggableID)
	assert.Equal(t, "post", rows[0].TaggableType)
	assert.Equal(t, uint(2), rows[0].TagID)
	assert.Equal(t, sql.NullString{String: "bar", Valid: true}, rows[0].Foo)
}

func TestMorphToMany_DetachRemovesPivotTableRecord(t *testing.T) {
	tx := newRelationQuery(t)
	morphToManySchema(t, tx)

	post := morphToManySeedPost(t, tx, 1)
	video := morphToManySeedVideo(t, tx, 1)
	_ = morphToManySeedTag(t, tx, 1)
	_ = morphToManySeedTag(t, tx, 2)
	_ = morphToManySeedTag(t, tx, 3)
	_ = morphToManySeedTag(t, tx, 4)
	morphToManyAttach(t, tx, &post, uint(1), uint(2), uint(3), uint(4))
	morphToManyAttach(t, tx, &video, uint(1))

	affected, err := tx.MorphToMany[morphToManyTag](&post, "Tags").Detach(uint(1), uint(2), uint(3))
	require.NoError(t, err)
	assert.Equal(t, int64(3), affected)

	rows := morphToManyPivotRows(t, tx)
	require.Len(t, rows, 2)
	assert.Equal(t, uint(1), rows[0].TaggableID)
	assert.Equal(t, "video", rows[0].TaggableType)
	assert.Equal(t, uint(1), rows[0].TagID)
	assert.Equal(t, uint(1), rows[1].TaggableID)
	assert.Equal(t, "post", rows[1].TaggableType)
	assert.Equal(t, uint(4), rows[1].TagID)
}

func TestMorphToMany_DetachMethodClearsAllPivotRecordsWhenNoIDsAreGiven(t *testing.T) {
	tx := newRelationQuery(t)
	morphToManySchema(t, tx)

	postOne := morphToManySeedPost(t, tx, 1)
	postTwo := morphToManySeedPost(t, tx, 2)
	video := morphToManySeedVideo(t, tx, 1)
	_ = morphToManySeedTag(t, tx, 1)
	_ = morphToManySeedTag(t, tx, 2)
	_ = morphToManySeedTag(t, tx, 3)
	_ = morphToManySeedTag(t, tx, 9)
	morphToManyAttach(t, tx, &postOne, uint(1), uint(2), uint(3))
	morphToManyAttach(t, tx, &postTwo, uint(9))
	morphToManyAttach(t, tx, &video, uint(1))

	affected, err := tx.MorphToMany[morphToManyTag](&postOne, "Tags").Detach()
	require.NoError(t, err)
	assert.Equal(t, int64(3), affected)

	rows := morphToManyPivotRows(t, tx)
	require.Len(t, rows, 2)
	assert.Equal(t, uint(1), rows[0].TaggableID)
	assert.Equal(t, "video", rows[0].TaggableType)
	assert.Equal(t, uint(1), rows[0].TagID)
	assert.Equal(t, uint(2), rows[1].TaggableID)
	assert.Equal(t, "post", rows[1].TaggableType)
	assert.Equal(t, uint(9), rows[1].TagID)
}

func TestMorphToMany_QueryExpressionCanBePassedToDifferentPivotQueryBuilderClauses(t *testing.T) {
	tx := newRelationQuery(t)
	morphToManySchema(t, tx)

	post := morphToManySeedPost(t, tx, 1)

	expression := querybuilder.Expression{Value: "CONCAT(foo, '_', bar)"}
	relation := tx.MorphToMany[morphToManyTag](&post, "Tags").
		WherePivot(expression, "=", "pivot_value").
		WithPivotValue(expression, "pivot_value").
		WherePivotBetween(expression, "pivot_value", "pivot_value").
		WherePivotIn(expression, []any{"pivot_value"}).
		WherePivotNull(expression).
		OrderByPivot(expression)

	assert.Equal(t, `select "tags".*, "taggables"."taggable_id" as "pivot_taggable_id", "taggables"."tag_id" as "pivot_tag_id", "taggables"."taggable_type" as "pivot_taggable_type" from "tags" inner join "taggables" ON "taggables"."tag_id" = "tags"."id" where "taggables"."taggable_id" = ? and "taggables"."taggable_type" = ? and CONCAT(foo, '_', bar) = ? and CONCAT(foo, '_', bar) = ? and CONCAT(foo, '_', bar) between ? and ? and CONCAT(foo, '_', bar) in (?) and CONCAT(foo, '_', bar) is null order by CONCAT(foo, '_', bar) asc`, relation.ToSql().Get())
}

func TestMorphToMany_EagerLimitPartitionsByThePivotParentKey(t *testing.T) {
	tx := newRelationQuery(t)
	morphToManySchema(t, tx)

	post1 := morphToManySeedPost(t, tx, 1)
	post2 := morphToManySeedPost(t, tx, 2)
	_ = morphToManySeedTag(t, tx, 1)
	_ = morphToManySeedTag(t, tx, 2)
	_ = morphToManySeedTag(t, tx, 3)

	morphToManyAttach(t, tx, &post1, uint(1), uint(2), uint(3))
	morphToManyAttach(t, tx, &post2, uint(1), uint(2), uint(3))

	ctx := databasedb.EnableQueryLog(context.Background())

	posts, err := tx.WithContext(ctx).Query[morphToManyPost]().OrderBy("id").
		WithRel("Tags", func(q contractsorm.Query[morphToManyTag]) contractsorm.Query[morphToManyTag] { return q.Limit(2) }).
		Get()
	require.NoError(t, err)
	require.Len(t, posts, 2)

	require.Len(t, posts[0].Tags, 2)
	require.Len(t, posts[1].Tags, 2)

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "the parent read and the joined eager read")
	assert.Equal(t,
		`select * from (select "tags".*, "taggables"."taggable_id" as "pivot_taggable_id", "taggables"."tag_id" as "pivot_tag_id", "taggables"."taggable_type" as "pivot_taggable_type", row_number() over (partition by "taggables"."taggable_id") as "laravel_row" from "tags" inner join "taggables" ON "taggables"."tag_id" = "tags"."id" where "taggables"."taggable_id" in (1, 2) and "taggables"."taggable_type" = 'post') as "laravel_table" where "laravel_row" <= 2 order by "laravel_row"`,
		logs[1].Query)
}
