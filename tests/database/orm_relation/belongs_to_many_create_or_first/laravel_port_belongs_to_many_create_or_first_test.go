package belongs_to_many_create_or_first

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	frameworkdb "github.com/gradii/framework/database/db"
	"github.com/gradii/framework/support/carbon"
)

// This file ports Laravel's tests/Database/DatabaseEloquentBelongsToManyCreateOrFirstTest.php
// (12.x) onto the framework ORM: one Go test per applicable Laravel test method, named
// TestBelongsToManyCreateOrFirst_<method without the test prefix>.
//
// The corpus drives a Mockery-mocked connection (whose insert / select / update expectations pin
// the compiled SQL) and, in two tests, a Mockery partial relation (whose method-call expectations
// pin the delegation). None of its tests run against a real database. The port therefore runs
// every scenario against the harness sqlite database through tx.BelongsToMany (the Go
// BelongsToMany write surface), pinning each statement the corpus's expectations describe;
// the two scenarios whose assertion is the Mockery partial method call itself are omitted as
// PHP-only. Every SQL string the corpus pins was measured with the oracle
// (.claude/laravel-oracle/oracle.php against illuminate/database v12.55.1), not recalled:
//
//   - pivot-joined relation read (firstOrCreate's relation-scoped first(), createOrFirst's final
//     fallback): select "related_table".*, "pivot_table"."source_id" as "pivot_source_id",
//     "pivot_table"."related_id" as "pivot_related_id" from "related_table" inner join
//     "pivot_table" on "related_table"."id" = "pivot_table"."related_id" where
//     "pivot_table"."source_id" = ? and ("attr" = ?) limit 1
//   - plain related read (firstOrCreate's global first(), createOrFirst's post-violation read):
//     select * from "related_table" where ("attr" = ?) limit 1
//   - related insert (createOrFirst's try, firstOrCreate's create):
//     insert into "related_table" ("attr", "val", "updated_at", "created_at") values (?, ?, ?, ?)
//   - pivot insert (attach): insert into "pivot_table" ("related_id", "source_id") values (?, ?)
//   - related update (updateOrCreate): update "related_table" set "val" = ?, "updated_at" = ?
//     where "id" = ?
//
// Laravel's setUp freezes the clock at 2023-01-01 00:00:00 (Carbon::setTestNow). The Go side has
// the same facility - support/carbon.SetTestNow, which the ORM's insert stamping reads
// (database/gorm stamps autoCreateTime/autoUpdateTime fields with carbon.Now()) - and the tests
// below freeze it to reproduce the corpus timestamps.

func TestBelongsToManyCreateOrFirst_CreateOrFirstMethodCreatesNewRelated(t *testing.T) {
	now := freezeBelongsToManyCreateOrFirstClock(t)
	tx := newRelationQuery(t)
	belongsToManyCreateOrFirstSchema(t, tx)

	source := &belongsToManyCreateOrFirstSource{ID: 123}
	result, err := tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").CreateOrFirst(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	require.NotZero(t, result.ID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)
	belongsToManyCreateOrFirstAssertFrozen(t, now, result.CreatedAt, "result.created_at")
	belongsToManyCreateOrFirstAssertFrozen(t, now, result.UpdatedAt, "result.updated_at")
	assert.Zero(t, result.Pivot, "the create path must not hydrate the pivot")

	pivots := belongsToManyCreateOrFirstPivotRows(t, tx)
	require.Len(t, pivots, 1)
	assert.Equal(t, uint64(123), pivots[0].SourceID)
	assert.Equal(t, result.ID, pivots[0].RelatedID)
	assert.Equal(t, int64(1), belongsToManyCreateOrFirstCount(t, tx), "createOrFirst must insert exactly one related row")
}

func TestBelongsToManyCreateOrFirst_CreateOrFirstMethodAssociatesExistingRelated(t *testing.T) {
	now := freezeBelongsToManyCreateOrFirstClock(t)
	tx := newRelationQuery(t)
	belongsToManyCreateOrFirstSchema(t, tx)

	seed := belongsToManyCreateOrFirstRelated{ID: 456, Attr: "foo", Val: "bar"}
	require.NoError(t, tx.Query[belongsToManyCreateOrFirstRelated]().Create(&seed))

	source := &belongsToManyCreateOrFirstSource{ID: 123}
	result, err := tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").CreateOrFirst(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, uint64(456), result.ID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)
	belongsToManyCreateOrFirstAssertFrozen(t, now, result.CreatedAt, "result.created_at")
	belongsToManyCreateOrFirstAssertFrozen(t, now, result.UpdatedAt, "result.updated_at")
	assert.Zero(t, result.Pivot, "the read-back path must not hydrate the pivot")

	pivots := belongsToManyCreateOrFirstPivotRows(t, tx)
	require.Len(t, pivots, 1)
	assert.Equal(t, uint64(123), pivots[0].SourceID)
	assert.Equal(t, uint64(456), pivots[0].RelatedID)
	assert.Equal(t, int64(1), belongsToManyCreateOrFirstCount(t, tx), "the failed insert must not leave a second related row")
}

func TestBelongsToManyCreateOrFirst_FirstOrCreateMethodRetrievesExistingRelatedAlreadyAssociated(t *testing.T) {
	tx := newRelationQuery(t)
	belongsToManyCreateOrFirstSchema(t, tx)

	seed := belongsToManyCreateOrFirstRelated{ID: 456, Attr: "foo", Val: "bar"}
	require.NoError(t, tx.Query[belongsToManyCreateOrFirstRelated]().Create(&seed))
	source := &belongsToManyCreateOrFirstSource{ID: 123}
	require.NoError(t, tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").Attach([]any{uint64(456)}))

	result, err := tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").FirstOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, uint64(456), result.ID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)
	assert.Equal(t, uint64(123), result.Pivot.SourceID, "the relation read must hydrate the pivot")
	assert.Equal(t, uint64(456), result.Pivot.RelatedID)

	pivots := belongsToManyCreateOrFirstPivotRows(t, tx)
	require.Len(t, pivots, 1)
	assert.Equal(t, int64(1), belongsToManyCreateOrFirstCount(t, tx), "the attached hit must not insert")
}

func TestBelongsToManyCreateOrFirst_CreateOrFirstMethodRetrievesExistingRelatedAssociatedJustNow(t *testing.T) {
	tx := newRelationQuery(t)
	belongsToManyCreateOrFirstSchema(t, tx)

	seed := belongsToManyCreateOrFirstRelated{ID: 456, Attr: "foo", Val: "bar"}
	require.NoError(t, tx.Query[belongsToManyCreateOrFirstRelated]().Create(&seed))
	source := &belongsToManyCreateOrFirstSource{ID: 123}
	require.NoError(t, tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").Attach([]any{uint64(456)}))

	ctx := frameworkdb.EnableQueryLog(context.Background())
	result, err := tx.WithContext(ctx).BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").CreateOrFirst(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, uint64(456), result.ID)
	assert.Equal(t, uint64(123), result.Pivot.SourceID, "the second catch must re-read through the pivot join")
	assert.Equal(t, uint64(456), result.Pivot.RelatedID)

	pivots := belongsToManyCreateOrFirstPivotRows(t, tx)
	require.Len(t, pivots, 1)
	assert.Equal(t, int64(1), belongsToManyCreateOrFirstCount(t, tx), "no related row may be inserted on the violation path")

	insertAt := -1
	for i, l := range frameworkdb.GetQueryLog(ctx) {
		if strings.HasPrefix(l.Query, `insert into "pivot_table"`) {
			insertAt = i
		}
	}
	assert.NotEqual(t, -1, insertAt, "the second catch attempts the pivot insert — no existence pre-read (round 6, oracle D1)")
}

func TestBelongsToManyCreateOrFirst_FirstOrCreateMethodRetrievesExistingRelatedAndAssociatesIt(t *testing.T) {
	tx := newRelationQuery(t)
	belongsToManyCreateOrFirstSchema(t, tx)

	seed := belongsToManyCreateOrFirstRelated{ID: 456, Attr: "foo", Val: "bar"}
	require.NoError(t, tx.Query[belongsToManyCreateOrFirstRelated]().Create(&seed))

	source := &belongsToManyCreateOrFirstSource{ID: 123}
	result, err := tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").FirstOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "bar"})
	require.NoError(t, err)
	require.NotNil(t, result)

	assert.Equal(t, uint64(456), result.ID)
	assert.Equal(t, "foo", result.Attr)
	assert.Equal(t, "bar", result.Val)
	assert.Zero(t, result.Pivot, "the attach path must not hydrate the pivot")

	pivots := belongsToManyCreateOrFirstPivotRows(t, tx)
	require.Len(t, pivots, 1)
	assert.Equal(t, uint64(123), pivots[0].SourceID)
	assert.Equal(t, uint64(456), pivots[0].RelatedID)
	assert.Equal(t, int64(1), belongsToManyCreateOrFirstCount(t, tx), "the attach must not insert a related row")
}

func TestBelongsToManyCreateOrFirst_UpdateOrCreateMethodUpdatesExistingRelated(t *testing.T) {
	now := freezeBelongsToManyCreateOrFirstClock(t)
	tx := newRelationQuery(t)
	belongsToManyCreateOrFirstSchema(t, tx)

	seed := belongsToManyCreateOrFirstRelated{ID: 456, Attr: "foo", Val: "bar"}
	require.NoError(t, tx.Query[belongsToManyCreateOrFirstRelated]().Create(&seed))

	source := &belongsToManyCreateOrFirstSource{ID: 123}
	updated, err := tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").UpdateOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	require.NotNil(t, updated)

	assert.Equal(t, uint64(456), updated.ID)
	assert.Equal(t, "foo", updated.Attr)
	assert.Equal(t, "baz", updated.Val)
	belongsToManyCreateOrFirstAssertFrozen(t, now, updated.CreatedAt, "updated.created_at")
	belongsToManyCreateOrFirstAssertFrozen(t, now, updated.UpdatedAt, "updated.updated_at")

	stored, err := tx.Query[belongsToManyCreateOrFirstRelated]().Where("id", 456).First()
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, "foo", stored.Attr)
	assert.Equal(t, "baz", stored.Val)
	belongsToManyCreateOrFirstAssertFrozen(t, now, stored.CreatedAt, "stored.created_at")
	belongsToManyCreateOrFirstAssertFrozen(t, now, stored.UpdatedAt, "stored.updated_at")
	assert.Equal(t, int64(1), belongsToManyCreateOrFirstCount(t, tx), "the update path must not insert")

	pivots := belongsToManyCreateOrFirstPivotRows(t, tx)
	require.Len(t, pivots, 1, "updateOrCreate must attach a found-but-unattached related row")
	assert.Equal(t, uint64(123), pivots[0].SourceID)
	assert.Equal(t, uint64(456), pivots[0].RelatedID)
	assert.Zero(t, updated.Pivot, "the attach path must not hydrate the pivot")
}

func TestBelongsToManyCreateOrFirst_UpdateOrCreateMethodUpdatesAnAttachedRelated(t *testing.T) {
	now := freezeBelongsToManyCreateOrFirstClock(t)
	tx := newRelationQuery(t)
	belongsToManyCreateOrFirstSchema(t, tx)

	seed := belongsToManyCreateOrFirstRelated{ID: 456, Attr: "foo", Val: "bar"}
	require.NoError(t, tx.Query[belongsToManyCreateOrFirstRelated]().Create(&seed))
	source := &belongsToManyCreateOrFirstSource{ID: 123}
	require.NoError(t, tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").Attach([]any{uint64(456)}))

	updated, err := tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").UpdateOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	require.NotNil(t, updated)

	assert.Equal(t, uint64(456), updated.ID)
	assert.Equal(t, "foo", updated.Attr)
	assert.Equal(t, "baz", updated.Val)
	assert.Equal(t, uint64(123), updated.Pivot.SourceID, "an attached hit comes through the pivot-joined read, pivot hydrated")
	assert.Equal(t, uint64(456), updated.Pivot.RelatedID)
	belongsToManyCreateOrFirstAssertFrozen(t, now, updated.CreatedAt, "updated.created_at")
	belongsToManyCreateOrFirstAssertFrozen(t, now, updated.UpdatedAt, "updated.updated_at")

	stored, err := tx.Query[belongsToManyCreateOrFirstRelated]().Where("id", 456).First()
	require.NoError(t, err)
	require.NotNil(t, stored)
	assert.Equal(t, "baz", stored.Val)

	pivots := belongsToManyCreateOrFirstPivotRows(t, tx)
	require.Len(t, pivots, 1, "an attached hit must not write a second pivot row")
	assert.Equal(t, uint64(123), pivots[0].SourceID)
	assert.Equal(t, uint64(456), pivots[0].RelatedID)
	assert.Equal(t, int64(1), belongsToManyCreateOrFirstCount(t, tx), "the update path must not insert")
}

func TestBelongsToManyCreateOrFirst_UpdateOrCreateMethodCreatesNewRelatedAndAttaches(t *testing.T) {
	now := freezeBelongsToManyCreateOrFirstClock(t)
	tx := newRelationQuery(t)
	belongsToManyCreateOrFirstSchema(t, tx)

	source := &belongsToManyCreateOrFirstSource{ID: 123}
	created, err := tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").UpdateOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	require.NotNil(t, created)

	require.NotZero(t, created.ID)
	assert.Equal(t, "foo", created.Attr)
	assert.Equal(t, "baz", created.Val)
	belongsToManyCreateOrFirstAssertFrozen(t, now, created.CreatedAt, "created.created_at")
	belongsToManyCreateOrFirstAssertFrozen(t, now, created.UpdatedAt, "created.updated_at")
	assert.Zero(t, created.Pivot, "the create path must not hydrate the pivot")

	pivots := belongsToManyCreateOrFirstPivotRows(t, tx)
	require.Len(t, pivots, 1, "the fresh create must be attached")
	assert.Equal(t, uint64(123), pivots[0].SourceID)
	assert.Equal(t, created.ID, pivots[0].RelatedID)
	assert.Equal(t, int64(1), belongsToManyCreateOrFirstCount(t, tx), "updateOrCreate must insert exactly one related row")
}

// --- models and helpers for the ported test -------------------------------------------------

type belongsToManyCreateOrFirstRelated struct {
	ID        uint64                          `gorm:"column:id;primaryKey;autoIncrement"`
	Attr      string                          `gorm:"column:attr"`
	Val       string                          `gorm:"column:val"`
	CreatedAt *carbon.DateTime                `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime                `gorm:"autoUpdateTime;column:updated_at"`
	Pivot     belongsToManyCreateOrFirstPivot `gorm:"-"`
}

func (belongsToManyCreateOrFirstRelated) TableName() string { return "related_table" }

type belongsToManyCreateOrFirstPivot struct {
	SourceID  uint64 `gorm:"column:source_id"`
	RelatedID uint64 `gorm:"column:related_id"`
}

func (belongsToManyCreateOrFirstPivot) TableName() string { return "pivot_table" }

type belongsToManyCreateOrFirstPivotRow struct {
	SourceID  uint64 `gorm:"column:source_id"`
	RelatedID uint64 `gorm:"column:related_id"`
}

func (belongsToManyCreateOrFirstPivotRow) TableName() string { return "pivot_table" }

type belongsToManyCreateOrFirstSource struct {
	ID      uint64                               `gorm:"column:id;primaryKey;autoIncrement"`
	Related []*belongsToManyCreateOrFirstRelated `gorm:"-"`
}

func (belongsToManyCreateOrFirstSource) TableName() string { return "source_table" }

func (belongsToManyCreateOrFirstSource) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Related": contractsorm.Many2Many{
			Related:         &belongsToManyCreateOrFirstRelated{},
			Table:           "pivot_table",
			ForeignPivotKey: "source_id",
			RelatedPivotKey: "related_id",
		},
	}
}

func belongsToManyCreateOrFirstSchema(t *testing.T, tx *contractsorm.Tx) {
	t.Helper()

	runRelationSchema(t, tx, belongsToManyCreateOrFirstSchemaStatements()...)
}

func belongsToManyCreateOrFirstSchemaStatements() []string {
	return []string{
		`create table source_table (id integer primary key autoincrement)`,
		`create table related_table (id integer primary key autoincrement, attr text, val text, created_at datetime null, updated_at datetime null)`,
		`create unique index related_table_attr_unique on related_table (attr)`,
		`create table pivot_table (source_id integer not null, related_id integer not null)`,
		`create unique index pivot_table_source_related_unique on pivot_table (source_id, related_id)`,
	}
}

func freezeBelongsToManyCreateOrFirstClock(t *testing.T) *carbon.Carbon {
	t.Helper()

	now := carbon.Parse("2023-01-01 00:00:00")
	carbon.SetTestNow(now)
	t.Cleanup(carbon.ClearTestNow)

	return now
}

func belongsToManyCreateOrFirstCount(t *testing.T, tx *contractsorm.Tx) int64 {
	t.Helper()

	count, err := tx.Query[belongsToManyCreateOrFirstRelated]().Count()
	require.NoError(t, err)

	return count
}

func belongsToManyCreateOrFirstPivotRows(t *testing.T, tx *contractsorm.Tx) []belongsToManyCreateOrFirstPivotRow {
	t.Helper()

	rows, err := tx.Query[belongsToManyCreateOrFirstPivotRow]().Get()
	require.NoError(t, err)

	return rows
}

func belongsToManyCreateOrFirstAssertFrozen(t *testing.T, now *carbon.Carbon, value *carbon.DateTime, label string) {
	t.Helper()

	require.NotNil(t, value, label+": the model must carry a timestamp")
	assert.True(t, now.StdTime().Equal(value.StdTime()), label+": want the frozen 2023-01-01 00:00:00, got %s", value.StdTime())
}

// --- verifier follow-ups ---------------------------------------------------------------------

func TestBelongsToManyCreateOrFirst_UpdateOrCreateStatementOrder(t *testing.T) {
	freezeBelongsToManyCreateOrFirstClock(t)
	tx := newRelationQuery(t)
	belongsToManyCreateOrFirstSchema(t, tx)

	ctxFor := func() (context.Context, *contractsorm.Tx) {
		ctx := frameworkdb.EnableQueryLog(context.Background())
		return ctx, tx.WithContext(ctx)
	}
	updates := func(ctx context.Context) int {
		n := 0
		for _, l := range frameworkdb.GetQueryLog(ctx) {
			if strings.HasPrefix(l.Query, `update "related_table"`) {
				n++
			}
		}
		return n
	}

	// Attached hit: the pivot-joined read, then exactly one update — no pivot write.
	seed := belongsToManyCreateOrFirstRelated{ID: 456, Attr: "foo", Val: "bar"}
	require.NoError(t, tx.Query[belongsToManyCreateOrFirstRelated]().Create(&seed))
	source := &belongsToManyCreateOrFirstSource{ID: 123}
	require.NoError(t, tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").Attach([]any{uint64(456)}))
	ctx, wtx := ctxFor()
	_, err := wtx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").UpdateOrCreate(map[string]any{"attr": "foo"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	logs := frameworkdb.GetQueryLog(ctx)
	require.NotEmpty(t, logs, "the query log must capture the relation write")
	assert.Contains(t, logs[0].Query, `inner join "pivot_table"`, "the attached hit starts with the pivot-joined relation read")
	assert.Equal(t, 1, updates(ctx), "an attached hit issues exactly one update")

	// Unattached hit: the attach (pivot insert) precedes the single update.
	_, err = tx.Exec(`delete from pivot_table`)
	require.NoError(t, err)
	_, err = tx.Exec(`update "related_table" set "val" = 'bar' where "id" = 456`)
	require.NoError(t, err)
	ctx2, wtx2 := ctxFor()
	_, err = wtx2.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").UpdateOrCreate(map[string]any{"attr": "foo"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	insertAt, updateAt := -1, -1
	for i, l := range frameworkdb.GetQueryLog(ctx2) {
		if strings.HasPrefix(l.Query, `insert into "pivot_table"`) {
			insertAt = i
		}
		if strings.HasPrefix(l.Query, `update "related_table"`) {
			updateAt = i
		}
	}
	require.NotEqual(t, -1, insertAt, "the unattached hit must attach")
	require.NotEqual(t, -1, updateAt, "the unattached hit must update")
	assert.Less(t, insertAt, updateAt, "the attach precedes the update (probe updateOrCreate.unattached)")
	assert.Equal(t, 1, updates(ctx2), "the unattached hit issues exactly one update")

	// An unattached hit whose values change nothing: the attach still runs.
	_, err = tx.Exec(`delete from pivot_table`)
	require.NoError(t, err)
	ctx2b, wtx2b := ctxFor()
	_, err = wtx2b.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").UpdateOrCreate(map[string]any{"attr": "foo"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	assert.Equal(t, 1, updates(ctx2b), "without loaded-value tracking the fill/save always updates")
	attachInserts := 0
	for _, l := range frameworkdb.GetQueryLog(ctx2b) {
		if strings.HasPrefix(l.Query, `insert into "pivot_table"`) {
			attachInserts++
		}
	}
	assert.Equal(t, 1, attachInserts, "the attach still runs")

	// Miss: no update follows the create — wasRecentlyCreated = true skips the fill/save.
	_, err = tx.Exec(`delete from pivot_table`)
	require.NoError(t, err)
	_, err = tx.Exec(`delete from related_table`)
	require.NoError(t, err)
	ctx3, wtx3 := ctxFor()
	_, err = wtx3.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").UpdateOrCreate(map[string]any{"attr": "new"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	assert.Equal(t, 0, updates(ctx3), "a fresh create writes no trailing update (wasRecentlyCreated = true)")
	attachedPivot := false
	for _, l := range frameworkdb.GetQueryLog(ctx3) {
		if strings.HasPrefix(l.Query, `insert into "pivot_table"`) {
			attachedPivot = true
		}
	}
	assert.True(t, attachedPivot, "the fresh create is still attached")
}

// uoRaceObserver races a related-row insert in front of the model's own insert, so createOrFirst's
// try hits the related-table unique constraint and the read-back branch runs.
type uoRaceObserver struct {
	fired  int
	insert string
}

func (o *uoRaceObserver) Created(contractsorm.Event) error      { return nil }
func (o *uoRaceObserver) Updated(contractsorm.Event) error      { return nil }
func (o *uoRaceObserver) Deleted(contractsorm.Event) error      { return nil }
func (o *uoRaceObserver) ForceDeleted(contractsorm.Event) error { return nil }

func (o *uoRaceObserver) Creating(e contractsorm.Event) error {
	o.fired++
	if o.fired == 1 {
		_, err := e.Tx().Exec(o.insert)
		return err
	}
	return nil
}

func TestBelongsToManyCreateOrFirst_UpdateOrCreateFillsAUniqueConstraintReadBack(t *testing.T) {
	now := freezeBelongsToManyCreateOrFirstClock(t)
	tx := newRelationQuery(t)
	belongsToManyCreateOrFirstSchema(t, tx)

	observable, ok := tx.EngineQuery().(contractsorm.QueryWithObserver)
	require.True(t, ok, "the ORM query must support observers")
	race := &uoRaceObserver{
		insert: `insert into related_table (id, attr, val, created_at, updated_at) values (999,'race','old','2023-01-01 00:00:00','2023-01-01 00:00:00')`,
	}
	observable.Observe(&belongsToManyCreateOrFirstRelated{}, race)

	source := &belongsToManyCreateOrFirstSource{ID: 123}
	got, err := tx.BelongsToMany[belongsToManyCreateOrFirstRelated](source, "Related").UpdateOrCreate(
		map[string]any{"attr": "race"}, map[string]any{"val": "won"})
	require.NoError(t, err)
	require.NotNil(t, got)

	require.Equal(t, 1, race.fired, "the related insert must have raced the unique constraint")
	require.Equal(t, uint64(999), got.ID, "the read-back row is the one the violation named")
	assert.Equal(t, "won", got.Val, "wasRecentlyCreated = false, so the read-back is filled and saved (BelongsToMany.php:709-712)")
	assert.Zero(t, got.Pivot, "the read-back comes from the plain related read: no pivot")
	belongsToManyCreateOrFirstAssertFrozen(t, now, got.UpdatedAt, "got.updated_at")

	pivots := belongsToManyCreateOrFirstPivotRows(t, tx)
	require.Len(t, pivots, 1, "the read-back is attached")
	assert.Equal(t, uint64(999), pivots[0].RelatedID)
	assert.Equal(t, int64(1), belongsToManyCreateOrFirstCount(t, tx), "no second related row")
}

type uoTouchOwner struct {
	ID        uint64           `gorm:"column:id;primaryKey"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`
}

func (uoTouchOwner) TableName() string { return "uo_touch_owners" }

type uoTouchRelated struct {
	ID        uint64           `gorm:"column:id;primaryKey;autoIncrement"`
	Attr      string           `gorm:"column:attr"`
	Val       string           `gorm:"column:val"`
	OwnerID   uint64           `gorm:"column:owner_id"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at"`
}

func (uoTouchRelated) TableName() string { return "uo_touch_related" }

func (uoTouchRelated) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Owner": contractsorm.BelongsTo{Related: &uoTouchOwner{}, ForeignKey: "owner_id", Touches: true},
	}
}

type uoTouchSource struct {
	ID      uint64            `gorm:"column:id;primaryKey;autoIncrement"`
	Related []*uoTouchRelated `gorm:"-"`
}

func (uoTouchSource) TableName() string { return "uo_touch_source" }

func (uoTouchSource) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Related": contractsorm.Many2Many{
			Related:         &uoTouchRelated{},
			Table:           "uo_touch_pivot",
			ForeignPivotKey: "source_id",
			RelatedPivotKey: "related_id",
		},
	}
}

func TestBelongsToManyCreateOrFirst_UpdateOrCreateDoesNotTouchTheRelatedModelsOwners(t *testing.T) {
	freezeBelongsToManyCreateOrFirstClock(t)
	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table uo_touch_owners (id integer primary key, updated_at datetime null)`,
		`create table uo_touch_source (id integer primary key autoincrement)`,
		`create table uo_touch_related (id integer primary key autoincrement, attr text, val text, owner_id integer null, created_at datetime null, updated_at datetime null)`,
		`create unique index uo_touch_related_attr_uq on uo_touch_related (attr)`,
		`create table uo_touch_pivot (source_id integer not null, related_id integer not null)`,
		`create unique index uo_touch_pivot_uq on uo_touch_pivot (source_id, related_id)`,
	)
	_, err := tx.Exec(`insert into uo_touch_owners (id, updated_at) values (1, '2022-01-01 00:00:00')`)
	require.NoError(t, err)
	_, err = tx.Exec(`insert into uo_touch_related (id, attr, val, owner_id) values (456, 'foo', 'bar', 1)`)
	require.NoError(t, err)
	source := &uoTouchSource{ID: 123}
	require.NoError(t, tx.BelongsToMany[uoTouchRelated](source, "Related").Attach([]any{uint64(456)}))

	updated, err := tx.BelongsToMany[uoTouchRelated](source, "Related").UpdateOrCreate(
		map[string]any{"attr": "foo"}, map[string]any{"val": "baz"})
	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, "baz", updated.Val)

	owner, err := tx.Query[uoTouchOwner]().Where("id", 1).First()
	require.NoError(t, err)
	require.NotNil(t, owner)
	require.NotNil(t, owner.UpdatedAt, "the owner's updated_at must still be the seeded value")
	assert.True(t, owner.UpdatedAt.StdTime().Equal(carbon.Parse("2022-01-01 00:00:00").StdTime()),
		"updateOrCreate saves with touch=false: the related model's own $touches owner is not stamped, got %s", owner.UpdatedAt.StdTime())
}
