package gorm

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/framework/errors"
)

type lmAuthor struct {
	ID   uint   `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
}

func (lmAuthor) TableName() string { return "lm_authors" }

type lmTag struct {
	ID         uint   `gorm:"column:id;primaryKey"`
	TaggableID uint   `gorm:"column:taggable_id"`
	TaggableTp string `gorm:"column:taggable_type"`
	Label      string `gorm:"column:label"`
}

func (lmTag) TableName() string { return "lm_tags" }

type lmPost struct {
	databaseorm.SoftDeletes

	ID        uint      `gorm:"column:id;primaryKey"`
	AuthorID  uint      `gorm:"column:author_id"`
	Title     string    `gorm:"column:title"`
	Author    *lmAuthor `gorm:"-"`
	Tags      []*lmTag  `gorm:"-"`
	TagsCount int       `gorm:"-:migration"`
}

func (lmPost) TableName() string { return "lm_posts" }

func (lmPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Author": contractsorm.BelongsTo{Related: &lmAuthor{}, ForeignKey: "author_id"},
		"Tags":   contractsorm.MorphMany{Related: &lmTag{}, Name: "taggable"},
	}
}

type lmVideo struct {
	ID         uint      `gorm:"column:id;primaryKey"`
	ProducerID uint      `gorm:"column:producer_id"`
	URL        string    `gorm:"column:url"`
	Owner      *lmAuthor `gorm:"-"`
	Author     *lmAuthor `gorm:"-"`
	Likes      []*lmLike `gorm:"-"`
	LikesCount int       `gorm:"-:migration"`
	VipCount   int       `gorm:"column:vip_count;-:migration"`
}

func (lmVideo) TableName() string { return "lm_videos" }

func (lmVideo) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Owner":  contractsorm.BelongsTo{Related: &lmAuthor{}, ForeignKey: "producer_id"},
		"Author": contractsorm.BelongsTo{Related: &lmAuthor{}, ForeignKey: "producer_id"},
		"Likes":  contractsorm.MorphMany{Related: &lmLike{}, Name: "likeable"},
	}
}

type lmLike struct {
	ID           uint      `gorm:"column:id;primaryKey"`
	LikeableID   uint      `gorm:"column:likeable_id"`
	LikeableType string    `gorm:"column:likeable_type"`
	Likeable     any       `gorm:"-"`
	AuthorID     uint      `gorm:"column:author_id"`
	Author       *lmAuthor `gorm:"-"`
}

func (lmLike) TableName() string { return "lm_likes" }

func (lmLike) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Likeable": contractsorm.MorphTo{Name: "likeable"},
		"Author":   contractsorm.BelongsTo{Related: &lmAuthor{}, ForeignKey: "author_id"},
	}
}

func newLoadMorphTestQuery(t *testing.T, model any) (*OrmBuilder, *recordingSQLDriver) {
	t.Helper()

	morphmap.Reset()
	morphmap.Register(map[string]any{
		"lm_post":  &lmPost{},
		"lm_video": &lmVideo{},
	})
	t.Cleanup(morphmap.Reset)

	recorder := &recordingSQLDriver{}
	sqlDB := sql.OpenDB(recordingConnector{driver: recorder})
	t.Cleanup(func() { _ = sqlDB.Close() })

	q := NewOrmBuilder(context.Background(), nil, contractsdatabase.Config{}, sqlDB, nil, nil, nil, nil, nil)
	if model != nil {
		q.model = model
	}

	return q, recorder
}

func TestLoadMorph_GroupsByTypeAndSupportsDestShapesAndKeyForms(t *testing.T) {
	t.Run("value slice pointer *[]Model with alias and struct-name keys", func(t *testing.T) {
		q, rec := newLoadMorphTestQuery(t, nil)
		rec.returnRows(`from "lm_tags"`, []string{"id", "taggable_id", "taggable_type", "label"},
			[]driver.Value{int64(10), int64(1), "lm_post", "go"},
		)
		rec.returnRows(`from "lm_authors"`, []string{"id", "name"},
			[]driver.Value{int64(7), "Director"},
		)

		existingAuthor := &lmAuthor{ID: 3, Name: "Kept"}
		likes := []lmLike{
			{ID: 1, Likeable: &lmPost{ID: 1, AuthorID: 3, Title: "P1", Author: existingAuthor}},
			{ID: 2, Likeable: nil}, // nil target skipped
			{ID: 3, Likeable: &lmVideo{ID: 2, ProducerID: 7, URL: "v://2"}},
		}

		err := q.LoadMorph(&likes, "Likeable", map[string]any{
			"lm_post": []string{"Tags"},
			"lmVideo": "Owner", // matched by struct name
		})
		require.NoError(t, err)
		require.Equal(t, 2, rec.count())
		assert.Equal(t, `select * from "lm_tags" where "lm_tags"."taggable_id" in (?) and "lm_tags"."taggable_type" = ?`, rec.at(t, 0).sql)
		assert.Equal(t, []driver.Value{int64(1), "lm_post"}, rec.at(t, 0).args)
		assert.Equal(t, `select * from "lm_authors" where "lm_authors"."id" in (?)`, rec.at(t, 1).sql)
		assert.Equal(t, []driver.Value{int64(7)}, rec.at(t, 1).args)

		post := likes[0].Likeable.(*lmPost)
		assert.Same(t, existingAuthor, post.Author, "already-loaded relations must remain intact")
		require.Len(t, post.Tags, 1)
		assert.Equal(t, "go", post.Tags[0].Label)

		video := likes[2].Likeable.(*lmVideo)
		require.NotNil(t, video.Owner)
		assert.Equal(t, "Director", video.Owner.Name)
	})

	t.Run("single model *Model and []*Model slice with callback constraint", func(t *testing.T) {
		q, rec := newLoadMorphTestQuery(t, nil)
		rec.returnRows(`from "lm_tags"`, []string{"id", "taggable_id", "taggable_type", "label"},
			[]driver.Value{int64(11), int64(5), "lm_post", "pinned"},
		)

		single := &lmLike{ID: 1, Likeable: &lmPost{ID: 5, Title: "Solo"}}
		require.NoError(t, q.LoadMorph(single, "Likeable", map[string]any{
			"lm_posts": map[string]contractsorm.RelationCallback{ // matched by table name
				"Tags": func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.Where("label", "pinned")
				},
			},
		}))
		require.Equal(t, 1, rec.count())
		assert.Equal(t, `select * from "lm_tags" where "lm_tags"."taggable_id" in (?) and "lm_tags"."taggable_type" = ? and "label" = ?`, rec.at(t, 0).sql)
		assert.Equal(t, []driver.Value{int64(5), "lm_post", "pinned"}, rec.at(t, 0).args)
		require.Len(t, single.Likeable.(*lmPost).Tags, 1)

		// []*Model slice passed directly (unconfigured type is a no-op)
		ptrSlice := []*lmLike{{ID: 2, Likeable: &lmVideo{ID: 9}}}
		require.NoError(t, q.LoadMorph(ptrSlice, "Likeable", map[string]any{
			"lm_post": "Tags",
		}))
		assert.Equal(t, 1, rec.count(), "unconfigured morph type must issue zero queries")
	})
}

func TestLoadMorphCount_PreservesFieldsSupportsAliasesAndSoftDeletedTargets(t *testing.T) {
	q, rec := newLoadMorphTestQuery(t, nil)
	rec.returnRows(`from "lm_posts"`, []string{"id", "tags_count"},
		[]driver.Value{int64(1), int64(4)},
	)
	rec.returnRows(`from "lm_videos"`, []string{"id", "likes_count", "vip_count"},
		[]driver.Value{int64(2), int64(7), int64(2)},
	)

	keptAuthor := &lmAuthor{ID: 9, Name: "Preserved"}
	// Two separate pointers with the same ID (1), including a soft-deleted in-memory post:
	postA := &lmPost{ID: 1, Title: "KeepTitle", Author: keptAuthor}
	postB := &lmPost{ID: 1, Title: "SecondRef"}
	video := &lmVideo{ID: 2, URL: "https://example.test/v"}

	likes := []*lmLike{
		{ID: 1, Likeable: postA},
		{ID: 2, Likeable: video},
		{ID: 3, Likeable: postB},
	}

	err := q.LoadMorphCount(&likes, "Likeable", map[string]any{
		"lm_post": []string{"Tags"},
		"lm_video": []any{
			"Likes",
			contractsorm.RelationCount{
				Name:  "Likes",
				Alias: "vip_count",
				Callback: func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.Where("author_id", 99)
				},
			},
		},
	})
	require.NoError(t, err)
	require.Equal(t, 2, rec.count())

	// Note: outer query on soft-deletable lm_posts must NOT append `"lm_posts"."deleted_at" is null`
	// (mirroring Model::newModelQuery()), and integer keys use WhereIntegerInRaw (`in (1, 1)`).
	assert.Equal(t, `select "id", (select count(*) from "lm_tags" where "lm_posts"."id" = "lm_tags"."taggable_id" and "lm_tags"."taggable_type" = ?) as "tags_count" from "lm_posts" where "lm_posts"."id" in (1, 1)`, rec.at(t, 0).sql)
	assert.Equal(t, []driver.Value{"lm_post"}, rec.at(t, 0).args)

	assert.Equal(t, `select "id", (select count(*) from "lm_likes" where "lm_videos"."id" = "lm_likes"."likeable_id" and "lm_likes"."likeable_type" = ?) as "likes_count", (select count(*) from "lm_likes" where "lm_videos"."id" = "lm_likes"."likeable_id" and "lm_likes"."likeable_type" = ? and "author_id" = ?) as "vip_count" from "lm_videos" where "lm_videos"."id" in (2)`, rec.at(t, 1).sql)
	assert.Equal(t, []driver.Value{"lm_video", "lm_video", int64(99)}, rec.at(t, 1).args)

	assert.Equal(t, 4, postA.TagsCount)
	assert.Equal(t, 4, postB.TagsCount, "all target instances sharing the primary key must receive the count")
	assert.Equal(t, "KeepTitle", postA.Title)
	assert.Same(t, keptAuthor, postA.Author)
	assert.Equal(t, 7, video.LikesCount)
	assert.Equal(t, 2, video.VipCount)
	assert.Equal(t, "https://example.test/v", video.URL)
}

func TestLoadMorph_ValidationAndErrors(t *testing.T) {
	q, _ := newLoadMorphTestQuery(t, nil)

	assert.ErrorIs(t, q.LoadMorph(&lmLike{}, "", nil), errors.OrmQueryEmptyRelation)
	assert.ErrorIs(t, q.LoadMorphCount(&lmLike{}, "", nil), errors.OrmQueryEmptyRelation)

	assert.ErrorIs(t, q.LoadMorph(nil, "Likeable", nil), errors.OrmQueryModelNotPointer)
	assert.ErrorIs(t, q.LoadMorph(lmLike{}, "Likeable", nil), errors.OrmQueryModelNotPointer)
	assert.ErrorIs(t, q.LoadMorph([]lmLike{}, "Likeable", nil), errors.OrmQueryModelNotPointer)
	var typedNil *lmLike
	assert.ErrorIs(t, q.LoadMorph(typedNil, "Likeable", nil), errors.OrmQueryModelNotPointer)

	assert.ErrorIs(t, q.LoadMorph(&lmLike{}, "UnknownRel", nil), errors.OrmRelationNotFound)
	assert.ErrorIs(t, q.LoadMorph(&lmLike{}, "Author", nil), errors.OrmWhereMorphedToNotMorphTo)
	assert.ErrorIs(t, q.LoadMorphCount(&lmLike{}, "Author", nil), errors.OrmWhereMorphedToNotMorphTo)

	like := &lmLike{ID: 1, Likeable: &lmVideo{ID: 2}}
	assert.ErrorIs(t, q.LoadMorphCount(like, "Likeable", map[string]any{"lm_video": 12345}), errors.OrmRelationInvalidArgument)

	sticky := q.clone().withError(errors.OrmQueryConditionRequired)
	assert.ErrorIs(t, sticky.LoadMorph(like, "Likeable", nil), errors.OrmQueryConditionRequired)
	assert.ErrorIs(t, sticky.LoadMorphCount(like, "Likeable", nil), errors.OrmQueryConditionRequired)
}

func TestLoadAndLoadMissing_SliceAndMorphInterfaceSupport(t *testing.T) {
	q, rec := newLoadMorphTestQuery(t, nil)
	rec.returnRows(`from "lm_authors"`, []string{"id", "name"},
		[]driver.Value{int64(20), "Alice"},
	)

	// LoadMissing on slice of values: first element already has Author, second does not -> only ID 20 queried!
	posts := []lmPost{
		{ID: 1, AuthorID: 10, Author: &lmAuthor{ID: 10, Name: "Preloaded"}},
		{ID: 2, AuthorID: 20, Author: nil},
	}
	require.NoError(t, q.LoadMissing(&posts, "Author"))
	require.Equal(t, 1, rec.count())
	assert.Equal(t, []driver.Value{int64(20)}, rec.at(t, 0).args)
	assert.Equal(t, "Preloaded", posts[0].Author.Name)
	require.NotNil(t, posts[1].Author)
	assert.Equal(t, "Alice", posts[1].Author.Name)

	// LoadMissing on already-loaded MorphTo `any` field must not re-query.
	alreadyMorph := &lmLike{ID: 1, LikeableID: 1, LikeableType: "lm_post", Likeable: &lmPost{ID: 1}}
	require.NoError(t, q.LoadMissing(alreadyMorph, "Likeable"))
	assert.Equal(t, 1, rec.count())

	// Mixed-bucket nested eager load in loadMorphTo (`With("Likeable.Owner")` when only one or both carry Owner).
	q2, rec2 := newLoadMorphTestQuery(t, &lmLike{})
	rec2.returnRows(`from "lm_posts"`, []string{"id", "author_id", "title"},
		[]driver.Value{int64(1), int64(31), "P"},
	)
	rec2.returnRows(`from "lm_videos"`, []string{"id", "producer_id", "url"},
		[]driver.Value{int64(2), int64(42), "V"},
	)
	rec2.returnRows(`from "lm_authors"`, []string{"id", "name"},
		[]driver.Value{int64(31), "PostAuthor"},
		[]driver.Value{int64(42), "VideoOwner"},
	)

	mixedLikes := []lmLike{
		{ID: 1, LikeableID: 1, LikeableType: "lm_post"},
		{ID: 2, LikeableID: 2, LikeableType: "lm_video"},
	}
	require.NoError(t, q2.Load(&mixedLikes, "Likeable.Author"))
	assert.Equal(t, 4, rec2.count(), "2 bucket reads + 2 per-bucket nested Author reads")
	assert.Equal(t, "P", mixedLikes[0].Likeable.(*lmPost).Title)
	require.NotNil(t, mixedLikes[0].Likeable.(*lmPost).Author)
	assert.Equal(t, "PostAuthor", mixedLikes[0].Likeable.(*lmPost).Author.Name)
	assert.Equal(t, "V", mixedLikes[1].Likeable.(*lmVideo).URL)
	require.NotNil(t, mixedLikes[1].Likeable.(*lmVideo).Author)
	assert.Equal(t, "VideoOwner", mixedLikes[1].Likeable.(*lmVideo).Author.Name)
}

func TestLoadMorph_LazyLoadsUnloadedMorphToTargets(t *testing.T) {
	t.Run("LoadMorph lazy-loads only unloaded MorphTo targets before loading per-type relations", func(t *testing.T) {
		q, rec := newLoadMorphTestQuery(t, nil)
		rec.returnRows(`from "lm_videos"`, []string{"id", "producer_id", "url"},
			[]driver.Value{int64(2), int64(7), "v://lazy"},
		)
		rec.returnRows(`from "lm_tags"`, []string{"id", "taggable_id", "taggable_type", "label"},
			[]driver.Value{int64(10), int64(1), "lm_post", "eager"},
		)
		rec.returnRows(`from "lm_authors"`, []string{"id", "name"},
			[]driver.Value{int64(7), "LazyDirector"},
		)

		likes := []lmLike{
			// Already loaded: must NOT re-query lm_posts!
			{ID: 1, LikeableID: 1, LikeableType: "lm_post", Likeable: &lmPost{ID: 1, Title: "PreloadedPost"}},
			// Unloaded: must lazy-load lm_videos first, then load Owner!
			{ID: 2, LikeableID: 2, LikeableType: "lm_video", Likeable: nil},
		}

		err := q.LoadMorph(&likes, "Likeable", map[string]any{
			"lm_post":  []string{"Tags"},
			"lm_video": []string{"Owner"},
		})
		require.NoError(t, err)
		require.Equal(t, 3, rec.count(), "1 lazy MorphTo load for lm_videos + 1 Tags load + 1 Owner load")

		post := likes[0].Likeable.(*lmPost)
		assert.Equal(t, "PreloadedPost", post.Title)
		require.Len(t, post.Tags, 1)
		assert.Equal(t, "eager", post.Tags[0].Label)

		require.NotNil(t, likes[1].Likeable)
		video := likes[1].Likeable.(*lmVideo)
		assert.Equal(t, "v://lazy", video.URL)
		require.NotNil(t, video.Owner)
		assert.Equal(t, "LazyDirector", video.Owner.Name)
	})

	t.Run("LoadMorphCount lazy-loads unloaded MorphTo target before counting", func(t *testing.T) {
		q, rec := newLoadMorphTestQuery(t, nil)
		rec.returnRows(`select * from "lm_posts"`, []string{"id", "author_id", "title"},
			[]driver.Value{int64(1), int64(3), "LazyCountPost"},
		)
		rec.returnRows(`as "tags_count" from "lm_posts"`, []string{"id", "tags_count"},
			[]driver.Value{int64(1), int64(5)},
		)

		like := &lmLike{ID: 1, LikeableID: 1, LikeableType: "lm_post"}
		require.NoError(t, q.LoadMorphCount(like, "Likeable", map[string]any{
			"lm_post": []string{"Tags"},
		}))
		require.Equal(t, 2, rec.count())
		require.NotNil(t, like.Likeable)
		post := like.Likeable.(*lmPost)
		assert.Equal(t, "LazyCountPost", post.Title)
		assert.Equal(t, 5, post.TagsCount)
	})
}
