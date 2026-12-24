package eloquent_model_refresh

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	frameworkerrors "github.com/gradii/framework/errors"
	"github.com/gradii/framework/support/carbon"
)

// This file ports Laravel 12.x tests from:
//   1. tests/Integration/Database/EloquentModelRefreshTest.php:
//        - testItRefreshesModelExcludedByGlobalScope
//        - testItRefreshesASoftDeletedModel
//        - testAsPivot
//      Omitted PHP-only attribute-bag state tests (Go structs carry no $original / $previous
//      snapshot tracking): testItSyncsOriginalOnRefresh, testItDoesNotSyncPreviousOnRefresh.
//   2. tests/Integration/Database/EloquentModelTest.php:
//        - testUserCanUpdateNullableDate
//        - testInsertRecordWithReservedWordFieldName
//      Omitted PHP-only attribute-bag state tests (Go structs carry no $dirty / $changes /
//      $previous / discardChanges() bag): testAttributeChanges, testDiscardChanges.

// --- EloquentModelRefreshTest fixtures ---------------------------------------

// refreshPost ports EloquentModelRefreshTest\Post ($table = 'posts', SoftDeletes, timestamps).
// Its upstream global scope (`where('title', '!=', 'mohamed')`) is mounted via ApplyScope("age", ...).
type refreshPost struct {
	databaseorm.Timestamps
	databaseorm.SoftDeletes

	ID    uint   `gorm:"column:id;primaryKey;autoIncrement"`
	Title string `gorm:"column:title"`
}

func (refreshPost) TableName() string { return "posts" }

// asPivotPost ports EloquentModelRefreshTest\AsPivotPost: extends Post with a self-referential
// belongsToMany('post_posts', 'foreign_id', 'related_id')->using(AsPivotPostPivot::class).
type asPivotPost struct {
	databaseorm.Timestamps
	databaseorm.SoftDeletes

	ID       uint             `gorm:"column:id;primaryKey;autoIncrement"`
	Title    string           `gorm:"column:title"`
	Children []*asPivotPost   `gorm:"-"`
	Pivot    asPivotPostPivot `gorm:"-"`
}

func (asPivotPost) TableName() string { return "posts" }

func (asPivotPost) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Children": contractsorm.Many2Many{
			Related:         &asPivotPost{},
			Table:           "post_posts",
			ForeignPivotKey: "foreign_id",
			RelatedPivotKey: "related_id",
			PivotField:      "Pivot",
		},
	}
}

// asPivotPostPivot ports EloquentModelRefreshTest\AsPivotPostPivot ($table = 'post_posts', AsPivot).
// Implementing PivotKeys() gives Fresh/Refresh the AsPivot (foreign_id, related_id) key pair.
type asPivotPostPivot struct {
	ForeignID uint `gorm:"column:foreign_id"`
	RelatedID uint `gorm:"column:related_id"`
}

func (asPivotPostPivot) TableName() string { return "post_posts" }

func (asPivotPostPivot) PivotKeys() []string {
	return []string{"foreign_id", "related_id"}
}

func refreshPostsSchema(t *testing.T, query contractsorm.Query) {
	t.Helper()

	runRelationSchema(t, query,
		`create table posts (id integer primary key autoincrement, title text not null, created_at datetime, updated_at datetime, deleted_at datetime)`,
	)
}

func withRefreshPostAgeScope(t *testing.T, query contractsorm.Query) contractsorm.Query {
	t.Helper()

	return cloneRelationQuery(t, query).ApplyScope("age", func(q contractsorm.Query) contractsorm.Query {
		return q.Where("title", "!=", "mohamed")
	})
}

// --- EloquentModelTest fixtures ----------------------------------------------

// nullableDateModel ports TestModel1 ($table = 'test_model1', $timestamps = false,
// nullable_date cast as datetime), covering both *carbon.DateTime and *time.Time nullable columns.
type nullableDateModel struct {
	ID           uint             `gorm:"column:id;primaryKey;autoIncrement"`
	NullableDate *carbon.DateTime `gorm:"column:nullable_date"`
	NullableTime *time.Time       `gorm:"column:nullable_time"`
}

func (nullableDateModel) TableName() string { return "test_model1" }

// reservedWordAction ports testInsertRecordWithReservedWordFieldName's anonymous actions model
// ($table = 'actions', $timestamps = false), extending the upstream reserved words (start, end,
// analyze) with SQLite/ANSI reserved-word identifiers (order, select, group, from) so any unquoted
// column reference in INSERT, SELECT, WHERE, ORDER BY, or UPDATE fails on SQLite.
type reservedWordAction struct {
	ID      uint64           `gorm:"column:id;primaryKey;autoIncrement"`
	Label   string           `gorm:"column:label"`
	Start   *carbon.DateTime `gorm:"column:start"`
	End     *carbon.DateTime `gorm:"column:end"`
	Analyze bool             `gorm:"column:analyze"`
	Order   int              `gorm:"column:order"`
	Select  string           `gorm:"column:select"`
	Group   string           `gorm:"column:group"`
	From    string           `gorm:"column:from"`
}

func (reservedWordAction) TableName() string { return "actions" }

// --- EloquentModelRefreshTest ports ------------------------------------------

func TestEloquentModelRefresh_ItRefreshesModelExcludedByGlobalScope(t *testing.T) {
	query := newRelationQuery(t)
	refreshPostsSchema(t, query)
	scoped := withRefreshPostAgeScope(t, query)

	post := refreshPost{Title: "mohamed"}
	require.NoError(t, cloneRelationQuery(t, scoped).Create(&post))
	require.NotZero(t, post.ID)

	// Confirm the mounted global scope excludes the row on normal reads.
	visibleCount, err := cloneRelationQuery(t, scoped).Model(&refreshPost{}).Where("id", post.ID).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(0), visibleCount)

	// Mutate local struct field to verify Refresh re-reads the database row in place while skipping
	// all mounted global scopes.
	post.Title = "local-unsaved"
	require.NoError(t, cloneRelationQuery(t, scoped).Refresh(&post))
	assert.Equal(t, "mohamed", post.Title)
}

func TestEloquentModelRefresh_ItRefreshesASoftDeletedModel(t *testing.T) {
	query := newRelationQuery(t)
	refreshPostsSchema(t, query)
	scoped := withRefreshPostAgeScope(t, query)

	post := refreshPost{Title: "said"}
	require.NoError(t, cloneRelationQuery(t, scoped).Create(&post))
	require.NotZero(t, post.ID)

	var found refreshPost
	require.NoError(t, cloneRelationQuery(t, scoped).Find(&found, post.ID))
	_, err := cloneRelationQuery(t, scoped).Delete(&found)
	require.NoError(t, err)

	assert.False(t, post.DeletedAt.Valid, "in-memory post before refresh must not yet be marked trashed")

	require.NoError(t, cloneRelationQuery(t, scoped).Refresh(&post))

	assert.True(t, post.DeletedAt.Valid, "refresh must succeed on a soft-deleted row and populate DeletedAt")
}

func TestEloquentModelRefresh_AsPivot(t *testing.T) {
	query := newRelationQuery(t)
	refreshPostsSchema(t, query)
	runRelationSchema(t, query,
		`create table post_posts (id integer primary key autoincrement, foreign_id integer not null, related_id integer not null)`,
	)
	scoped := withRefreshPostAgeScope(t, query)

	post := asPivotPost{Title: "parent"}
	require.NoError(t, cloneRelationQuery(t, scoped).Create(&post))

	child := asPivotPost{Title: "child"}
	require.NoError(t, cloneRelationQuery(t, scoped).Create(&child))

	rel := cloneRelationQuery(t, scoped).Related(&post, "Children").(contractsorm.BelongsToManyRelation)
	require.NoError(t, rel.Attach([]any{child.ID}))

	require.NoError(t, cloneRelationQuery(t, scoped).Load(&post, "Children"))
	require.Len(t, post.Children, 1)

	firstChild := post.Children[0]
	assert.Equal(t, child.ID, firstChild.ID)
	assert.Equal(t, post.ID, firstChild.Pivot.ForeignID)
	assert.Equal(t, child.ID, firstChild.Pivot.RelatedID)

	// Update the child row in the database, then Refresh the hydrated related model (carrying its
	// AsPivot struct): Refresh must re-read the child without attempting to reload the non-relation
	// Pivot struct.
	_, err := cloneRelationQuery(t, scoped).Model(&asPivotPost{}).Where("id", child.ID).Update("title", "child-refreshed")
	require.NoError(t, err)

	require.NoError(t, cloneRelationQuery(t, scoped).Refresh(firstChild))
	assert.Equal(t, "child-refreshed", firstChild.Title)
	assert.Equal(t, post.ID, firstChild.Pivot.ForeignID)
	assert.Equal(t, child.ID, firstChild.Pivot.RelatedID)

	// Refresh directly on the PivotKeyed hydrated pivot instance itself re-reads from post_posts
	// matched on (foreign_id, related_id), and reports OrmRecordNotFound once detached.
	require.NoError(t, cloneRelationQuery(t, scoped).Refresh(&firstChild.Pivot))
	assert.Equal(t, post.ID, firstChild.Pivot.ForeignID)
	assert.Equal(t, child.ID, firstChild.Pivot.RelatedID)

	_, err = rel.Detach(child.ID)
	require.NoError(t, err)
	err = cloneRelationQuery(t, scoped).Refresh(&firstChild.Pivot)
	assert.ErrorIs(t, err, frameworkerrors.OrmRecordNotFound)
}

// --- EloquentModelTest ports -------------------------------------------------

func TestEloquentModel_UserCanUpdateNullableDate(t *testing.T) {
	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table test_model1 (id integer primary key autoincrement, nullable_date datetime, nullable_time datetime)`,
	)

	user := nullableDateModel{
		NullableDate: nil,
		NullableTime: nil,
	}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))
	require.NotZero(t, user.ID)

	var created nullableDateModel
	require.NoError(t, cloneRelationQuery(t, query).Find(&created, user.ID))
	assert.Nil(t, created.NullableDate)
	assert.Nil(t, created.NullableTime)

	// Update from NULL to non-nil timestamp values and read back.
	nowCarbon := carbon.Parse("2025-06-15 14:30:00")
	stdTime := time.Date(2025, time.June, 15, 14, 30, 0, 0, time.UTC)
	user.NullableDate = carbon.NewDateTime(nowCarbon)
	user.NullableTime = &stdTime
	require.NoError(t, cloneRelationQuery(t, query).Save(&user))

	var updated nullableDateModel
	require.NoError(t, cloneRelationQuery(t, query).Find(&updated, user.ID))
	require.NotNil(t, updated.NullableDate)
	assert.Equal(t, nowCarbon.ToDateString(), updated.NullableDate.ToDateString())
	require.NotNil(t, updated.NullableTime)
	assert.Equal(t, "2025-06-15", updated.NullableTime.UTC().Format("2006-01-02"))

	// Update back to nil using WithZero and read back to confirm NULL is persisted.
	user.NullableDate = nil
	user.NullableTime = nil
	require.NoError(t, cloneRelationQuery(t, query).WithZero("nullable_date", "nullable_time").Save(&user))

	var cleared nullableDateModel
	require.NoError(t, cloneRelationQuery(t, query).Find(&cleared, user.ID))
	assert.Nil(t, cleared.NullableDate)
	assert.Nil(t, cleared.NullableTime)
}

func TestEloquentModel_InsertRecordWithReservedWordFieldName(t *testing.T) {
	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table actions (
			id integer primary key autoincrement,
			label text not null,
			"start" datetime not null,
			"end" datetime,
			"analyze" boolean not null,
			"order" integer not null,
			"select" text not null,
			"group" text not null,
			"from" text not null
		)`,
	)

	startVal := carbon.NewDateTime(carbon.Parse("2023-01-01 00:00:00"))
	endVal := carbon.NewDateTime(carbon.Parse("2024-01-01 00:00:00"))
	action := reservedWordAction{
		Label:   "test",
		Start:   startVal,
		End:     endVal,
		Analyze: true,
		Order:   1,
		Select:  "all",
		Group:   "admins",
		From:    "cli",
	}
	require.NoError(t, cloneRelationQuery(t, query).Create(&action))
	require.NotZero(t, action.ID)

	var found reservedWordAction
	require.NoError(t, cloneRelationQuery(t, query).
		Where("label", "test").
		Where("start", startVal).
		Where("end", endVal).
		Where("analyze", true).
		Where("order", 1).
		Where("select", "all").
		Where("group", "admins").
		Where("from", "cli").
		OrderBy("order", "asc").
		First(&found))

	assert.Equal(t, action.ID, found.ID)
	assert.Equal(t, "test", found.Label)
	require.NotNil(t, found.Start)
	assert.Equal(t, "2023-01-01 00:00:00", found.Start.ToDateTimeString())
	require.NotNil(t, found.End)
	assert.Equal(t, "2024-01-01 00:00:00", found.End.ToDateTimeString())
	assert.True(t, found.Analyze)
	assert.Equal(t, 1, found.Order)
	assert.Equal(t, "all", found.Select)
	assert.Equal(t, "admins", found.Group)
	assert.Equal(t, "cli", found.From)

	// Verify reserved-word updates and Refresh also identifier-quote properly.
	_, err := cloneRelationQuery(t, query).
		Model(&reservedWordAction{}).
		Where("order", 1).
		Update(map[string]any{"select": "subset", "group": "editors", "from": "api"})
	require.NoError(t, err)

	require.NoError(t, cloneRelationQuery(t, query).Refresh(&found))
	assert.Equal(t, "subset", found.Select)
	assert.Equal(t, "editors", found.Group)
	assert.Equal(t, "api", found.From)
}
