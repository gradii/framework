package eloquent_touch_parent_with_global_scope

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/support/carbon"
	"github.com/gradii/framework/support/str"
)

// This file ports Laravel's tests/Integration/Database/EloquentTouchParentWithGlobalScopeTest.php
// (12.x) onto the framework ORM: one Go test per Laravel test method, named
// TestEloquentTouchParentWithGlobalScope_<method without the test prefix>, running against a real
// sqlite database.
//
// # Scope mapping
//
// Post's `addGlobalScope('age', fn ($builder) => $builder->join('comments', 'comments.post_id',
// '=', 'posts.id'))` is mounted as the named scope "age" on Post queries (Fresh) and on Comment's
// touched BelongsTo Post relation (OnQuery). Fresh and Relation::touch / touchOwners must bypass
// the global join scope so a post with zero comments still reads back via Fresh and touching the
// parent via Comment creation updates `posts.updated_at` without compiling an invalid joined UPDATE.

// etpgsAgeScope mirrors Post's `addGlobalScope('age', ...)` join scope.
func etpgsAgeScope(q contractsorm.Query) contractsorm.Query {
	return q.Join("comments", "comments.post_id", "=", "posts.id")
}

// --- models ------------------------------------------------------------------

// etpgsPost ports Illuminate\Tests\Integration\Database\EloquentTouchParentWithGlobalScopeTest\Post.
type etpgsPost struct {
	databaseorm.Timestamps
	ID    uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Title string `gorm:"column:title" db:"title"`

	Comments []*etpgsComment `gorm:"-" db:"-"`
}

func (etpgsPost) TableName() string { return "posts" }

func (etpgsPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Comments": contractsorm.HasMany{
			Related:    &etpgsComment{},
			ForeignKey: "post_id",
		},
	}
}

// etpgsComment ports Illuminate\Tests\Integration\Database\EloquentTouchParentWithGlobalScopeTest\Comment.
type etpgsComment struct {
	databaseorm.Timestamps
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	PostID uint64 `gorm:"column:post_id" db:"post_id"`
	Title  string `gorm:"column:title" db:"title"`

	Post *etpgsPost `gorm:"-" db:"-"`
}

func (etpgsComment) TableName() string { return "comments" }

func (etpgsComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Post": contractsorm.BelongsTo{
			Related:    &etpgsPost{},
			ForeignKey: "post_id",
			Touches:    true,
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.ApplyScope("age", etpgsAgeScope)
			},
		},
	}
}

// --- schema ------------------------------------------------------------------

func etpgsSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table posts (id integer primary key autoincrement, title varchar not null, created_at datetime null, updated_at datetime null)`,
		`create table comments (id integer primary key autoincrement, post_id integer not null, title varchar not null, created_at datetime null, updated_at datetime null)`,
	)

	return query
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentTouchParentWithGlobalScope_BasicCreateAndRetrieve(t *testing.T) {
	query := etpgsSetup(t)

	post := etpgsPost{
		Title: str.Random(16),
		Timestamps: databaseorm.Timestamps{
			UpdatedAt: carbon.NewDateTime(carbon.Parse("2016-10-10 10:10:10")),
		},
	}
	require.NoError(t, cloneRelationQuery(t, query).Create(&post))

	var freshBefore etpgsPost
	require.NoError(t, cloneRelationQuery(t, query).
		Model(&etpgsPost{}).
		ApplyScope("age", etpgsAgeScope).
		Fresh(&post, &freshBefore))
	require.NotNil(t, freshBefore.UpdatedAt)
	assert.Equal(t, "2016-10-10", freshBefore.UpdatedAt.ToDateString())

	comment := etpgsComment{Title: str.Random(16)}
	rel, ok := cloneRelationQuery(t, query).Related(&post, "Comments").(contractsorm.HasManyRelation)
	require.True(t, ok)
	require.NoError(t, rel.Create(&comment))

	var freshAfter etpgsPost
	require.NoError(t, cloneRelationQuery(t, query).
		Model(&etpgsPost{}).
		ApplyScope("age", etpgsAgeScope).
		Fresh(&post, &freshAfter))
	require.NotNil(t, freshAfter.UpdatedAt)
	assert.NotEqual(t, "2016-10-10", freshAfter.UpdatedAt.ToDateString())
}
