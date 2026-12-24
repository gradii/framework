package eloquent_morph_constrain

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
)

// This file ports Laravel's tests/Integration/Database/EloquentMorphConstrainTest.php (12.x) onto
// the framework ORM, running against a real sqlite database.

const (
	emcPostClass  = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphConstrainTest\\Post"
	emcVideoClass = "Illuminate\\Tests\\Integration\\Database\\EloquentMorphConstrainTest\\Video"
)

// --- models ------------------------------------------------------------------

type emcComment struct {
	ID              uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	CommentableType string `gorm:"column:commentable_type" db:"commentable_type"`
	CommentableID   uint64 `gorm:"column:commentable_id" db:"commentable_id"`

	Commentable any `gorm:"-" db:"-"`
}

func (emcComment) TableName() string { return "comments" }

func (emcComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name: "commentable",
			Constrain: map[string]contractsorm.RelationCallback{
				emcPostClass: func(q contractsorm.Query) contractsorm.Query {
					return q.Where("post_visible", true)
				},
				emcVideoClass: func(q contractsorm.Query) contractsorm.Query {
					return q.Where("video_visible", true)
				},
			},
		},
	}
}

type emcPost struct {
	ID          uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	PostVisible bool   `gorm:"column:post_visible" db:"post_visible"`
}

func (emcPost) TableName() string { return "posts" }

type emcVideo struct {
	ID           uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	VideoVisible bool   `gorm:"column:video_visible" db:"video_visible"`
}

func (emcVideo) TableName() string { return "videos" }

// --- ports of the corpus -----------------------------------------------------

func TestEloquentMorphConstrain_MorphConstraints(t *testing.T) {
	morphmap.Reset()
	morphmap.Register(map[string]any{
		emcPostClass:  &emcPost{},
		emcVideoClass: &emcVideo{},
	})
	t.Cleanup(morphmap.Reset)

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table posts (id integer primary key autoincrement, post_visible boolean not null)`,
		`create table videos (id integer primary key autoincrement, video_visible boolean not null)`,
		`create table comments (id integer primary key autoincrement, commentable_type varchar not null, commentable_id integer not null)`,
	)

	post1 := emcPost{PostVisible: true}
	require.NoError(t, cloneRelationQuery(t, query).Create(&post1))
	comment1 := emcComment{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&comment1, "Commentable").(contractsorm.MorphToRelation).Associate(&post1))

	post2 := emcPost{PostVisible: false}
	require.NoError(t, cloneRelationQuery(t, query).WithZero("post_visible").Create(&post2))
	comment2 := emcComment{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&comment2, "Commentable").(contractsorm.MorphToRelation).Associate(&post2))

	video1 := emcVideo{VideoVisible: true}
	require.NoError(t, cloneRelationQuery(t, query).Create(&video1))
	comment3 := emcComment{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&comment3, "Commentable").(contractsorm.MorphToRelation).Associate(&video1))

	video2 := emcVideo{VideoVisible: false}
	require.NoError(t, cloneRelationQuery(t, query).WithZero("video_visible").Create(&video2))
	comment4 := emcComment{}
	require.NoError(t, cloneRelationQuery(t, query).Related(&comment4, "Commentable").(contractsorm.MorphToRelation).Associate(&video2))

	var comments []emcComment
	require.NoError(t, cloneRelationQuery(t, query).Model(&emcComment{}).
		With("Commentable").
		OrderBy("id").
		Get(&comments))

	require.Len(t, comments, 4)

	require.NotNil(t, comments[0].Commentable)
	loadedPost, ok := comments[0].Commentable.(*emcPost)
	require.True(t, ok, "comments[0].Commentable must be *emcPost")
	assert.True(t, loadedPost.PostVisible)

	assert.Nil(t, comments[1].Commentable)

	require.NotNil(t, comments[2].Commentable)
	loadedVideo, ok := comments[2].Commentable.(*emcVideo)
	require.True(t, ok, "comments[2].Commentable must be *emcVideo")
	assert.True(t, loadedVideo.VideoVisible)

	assert.Nil(t, comments[3].Commentable)
}
