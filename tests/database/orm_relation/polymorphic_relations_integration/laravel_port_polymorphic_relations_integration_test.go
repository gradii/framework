package polymorphic_relations_integration

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	"github.com/gradii/framework/support/carbon"
)

// This file ports Laravel's tests/Database/DatabaseEloquentPolymorphicRelationsIntegrationTest.php
// (12.x) onto the framework ORM: one Go test per Laravel test method, named
// TestPolymorphicRelationsIntegration_<method without the test prefix>.

// --- models ------------------------------------------------------------------

type polyRelationPost struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`

	Tags []*polyRelationTag `gorm:"-"`
}

func (polyRelationPost) TableName() string { return "posts" }

func (polyRelationPost) MorphClass() string { return "EloquentManyToManyPolymorphicTestPost" }

func (polyRelationPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Tags": contractsorm.MorphToMany{
			Related:         &polyRelationTag{},
			Name:            "taggable",
			Table:           "taggables",
			ForeignPivotKey: "taggable_id",
			RelatedPivotKey: "eloquent_many_to_many_polymorphic_test_tag_id",
		},
	}
}

type polyRelationImage struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`

	Tags []*polyRelationTag `gorm:"-"`
}

func (polyRelationImage) TableName() string { return "images" }

func (polyRelationImage) MorphClass() string { return "EloquentManyToManyPolymorphicTestImage" }

func (polyRelationImage) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Tags": contractsorm.MorphToMany{
			Related:         &polyRelationTag{},
			Name:            "taggable",
			Table:           "taggables",
			ForeignPivotKey: "taggable_id",
			RelatedPivotKey: "eloquent_many_to_many_polymorphic_test_tag_id",
		},
	}
}

type polyRelationTag struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`

	Posts  []*polyRelationPost  `gorm:"-"`
	Images []*polyRelationImage `gorm:"-"`
}

func (polyRelationTag) TableName() string { return "tags" }

func (polyRelationTag) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.MorphedByMany{
			Related:         &polyRelationPost{},
			Name:            "taggable",
			Table:           "taggables",
			ForeignPivotKey: "eloquent_many_to_many_polymorphic_test_tag_id",
			RelatedPivotKey: "taggable_id",
		},
		"Images": contractsorm.MorphedByMany{
			Related:         &polyRelationImage{},
			Name:            "taggable",
			Table:           "taggables",
			ForeignPivotKey: "eloquent_many_to_many_polymorphic_test_tag_id",
			RelatedPivotKey: "taggable_id",
		},
	}
}

type polyRelationPivot struct {
	TagID        uint   `gorm:"column:eloquent_many_to_many_polymorphic_test_tag_id"`
	TaggableID   uint   `gorm:"column:taggable_id"`
	TaggableType string `gorm:"column:taggable_type"`
}

func (polyRelationPivot) TableName() string { return "taggables" }

// --- schema and seeding ------------------------------------------------------

func polyRelationSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx,
		`create table posts (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table images (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table tags (id integer primary key autoincrement, created_at datetime null, updated_at datetime null)`,
		`create table taggables (eloquent_many_to_many_polymorphic_test_tag_id integer not null, taggable_id integer not null, taggable_type varchar not null)`,
	)
}

func polyRelationCreatePost(t *testing.T, tx *contractsorm.Tx) polyRelationPost {
	t.Helper()

	post := polyRelationPost{}
	require.NoError(t, tx.Query[polyRelationPost]().Create(&post))
	require.NotZero(t, post.ID, "Create must read the generated key back")

	return post
}

func polyRelationCreateImage(t *testing.T, tx *contractsorm.Tx) polyRelationImage {
	t.Helper()

	image := polyRelationImage{}
	require.NoError(t, tx.Query[polyRelationImage]().Create(&image))
	require.NotZero(t, image.ID, "Create must read the generated key back")

	return image
}

func polyRelationCreateTag(t *testing.T, tx *contractsorm.Tx) polyRelationTag {
	t.Helper()

	tag := polyRelationTag{}
	require.NoError(t, tx.Query[polyRelationTag]().Create(&tag))
	require.NotZero(t, tag.ID, "Create must read the generated key back")

	return tag
}

func polyRelationAttach(t *testing.T, tx *contractsorm.Tx, parent any, id uint) {
	t.Helper()

	require.NoError(t, tx.MorphToMany[polyRelationTag](parent, "Tags").Attach([]any{id}))
}

// --- ports of the corpus -----------------------------------------------------

func TestPolymorphicRelationsIntegration_Creation(t *testing.T) {
	tx := newRelationQuery(t)
	polyRelationSchema(t, tx)

	post := polyRelationCreatePost(t, tx)
	image := polyRelationCreateImage(t, tx)
	tag := polyRelationCreateTag(t, tx)
	tag2 := polyRelationCreateTag(t, tx)

	polyRelationAttach(t, tx, &post, tag.ID)
	polyRelationAttach(t, tx, &post, tag2.ID)
	polyRelationAttach(t, tx, &image, tag.ID)

	require.NoError(t, tx.Query[polyRelationPost]().Load(&post, "Tags"))
	assert.Len(t, post.Tags, 2)

	require.NoError(t, tx.Query[polyRelationImage]().Load(&image, "Tags"))
	assert.Len(t, image.Tags, 1)

	require.NoError(t, tx.Query[polyRelationTag]().Load(&tag, "Posts"))
	assert.Len(t, tag.Posts, 1)

	require.NoError(t, tx.Query[polyRelationTag]().Load(&tag, "Images"))
	assert.Len(t, tag.Images, 1)

	require.NoError(t, tx.Query[polyRelationTag]().Load(&tag2, "Posts"))
	assert.Len(t, tag2.Posts, 1)

	require.NoError(t, tx.Query[polyRelationTag]().Load(&tag2, "Images"))
	assert.Len(t, tag2.Images, 0)

	// Also exercise typed MorphedByMany[R] queries directly against tag and tag2.
	tagPosts, err := tx.MorphedByMany[polyRelationPost](&tag, "Posts").Get()
	require.NoError(t, err)
	assert.Len(t, tagPosts, 1)
	tag2Images, err := tx.MorphedByMany[polyRelationImage](&tag2, "Images").Get()
	require.NoError(t, err)
	assert.Empty(t, tag2Images)

	pivots, err := tx.Query[polyRelationPivot]().Get()
	require.NoError(t, err)
	assert.ElementsMatch(t, []polyRelationPivot{
		{TagID: tag.ID, TaggableID: post.ID, TaggableType: "EloquentManyToManyPolymorphicTestPost"},
		{TagID: tag2.ID, TaggableID: post.ID, TaggableType: "EloquentManyToManyPolymorphicTestPost"},
		{TagID: tag.ID, TaggableID: image.ID, TaggableType: "EloquentManyToManyPolymorphicTestImage"},
	}, pivots)
}

func TestPolymorphicRelationsIntegration_EagerLoading(t *testing.T) {
	tx := newRelationQuery(t)
	polyRelationSchema(t, tx)

	post := polyRelationCreatePost(t, tx)
	tag := polyRelationCreateTag(t, tx)
	polyRelationAttach(t, tx, &post, tag.ID)

	posts, err := tx.Query[polyRelationPost]().With("Tags").Where("id", 1).Get()
	require.NoError(t, err)
	require.Len(t, posts, 1)

	tags, err := tx.Query[polyRelationTag]().With("Posts").Where("id", 1).Get()
	require.NoError(t, err)
	require.Len(t, tags, 1)

	require.Len(t, posts[0].Tags, 1)
	require.Len(t, tags[0].Posts, 1)
	assert.Equal(t, tag.ID, posts[0].Tags[0].ID)
	assert.Equal(t, post.ID, tags[0].Posts[0].ID)
}

func TestPolymorphicRelationsIntegration_ChunkById(t *testing.T) {
	tx := newRelationQuery(t)
	polyRelationSchema(t, tx)

	post := polyRelationCreatePost(t, tx)
	tag := polyRelationCreateTag(t, tx)
	tag2 := polyRelationCreateTag(t, tx)
	tag3 := polyRelationCreateTag(t, tx)
	polyRelationAttach(t, tx, &post, tag.ID)
	polyRelationAttach(t, tx, &post, tag2.ID)
	polyRelationAttach(t, tx, &post, tag3.ID)

	ctx := databasedb.EnableQueryLog(context.Background())

	callbacks, total := 0, 0
	require.NoError(t, tx.WithContext(ctx).MorphToMany[polyRelationTag](&post, "Tags").ChunkById(2, func(tags []polyRelationTag, page int) error {
		callbacks++
		total += len(tags)
		require.Equal(t, callbacks, page, "the callback's page is the 1-based page number")

		ids := make([]uint, 0, len(tags))
		for _, item := range tags {
			ids = append(ids, item.ID)
		}

		switch callbacks {
		case 1:
			require.Equal(t, []uint{tag.ID, tag2.ID}, ids, "page 1 carries tags 1 and 2")
		case 2:
			require.Equal(t, []uint{tag3.ID}, ids, "page 2 carries tag 3")
		}

		return nil
	}))
	assert.Equal(t, 2, callbacks, "chunkById(2) fires the callback once per page")
	assert.Equal(t, 3, total, "the walk scans all three attached tags")

	logs := databasedb.GetQueryLog(ctx)
	require.Len(t, logs, 2, "chunkById(2) over three attached tags issues two page statements")
	assert.Equal(t, `select "tags".*, "taggables"."taggable_id" as "pivot_taggable_id", "taggables"."eloquent_many_to_many_polymorphic_test_tag_id" as "pivot_eloquent_many_to_many_polymorphic_test_tag_id", "taggables"."taggable_type" as "pivot_taggable_type" from "tags" inner join "taggables" ON "taggables"."eloquent_many_to_many_polymorphic_test_tag_id" = "tags"."id" where "taggables"."taggable_id" = 1 and "taggables"."taggable_type" = 'EloquentManyToManyPolymorphicTestPost' and "tags"."id" is not null order by "tags"."id" asc limit 2`, logs[0].Query)
	assert.Equal(t, `select "tags".*, "taggables"."taggable_id" as "pivot_taggable_id", "taggables"."eloquent_many_to_many_polymorphic_test_tag_id" as "pivot_eloquent_many_to_many_polymorphic_test_tag_id", "taggables"."taggable_type" as "pivot_taggable_type" from "tags" inner join "taggables" ON "taggables"."eloquent_many_to_many_polymorphic_test_tag_id" = "tags"."id" where "taggables"."taggable_id" = 1 and "taggables"."taggable_type" = 'EloquentManyToManyPolymorphicTestPost' and "tags"."id" > 2 order by "tags"."id" asc limit 2`, logs[1].Query)
}
