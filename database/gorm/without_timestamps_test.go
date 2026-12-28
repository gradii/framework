package gorm

import (
	"database/sql/driver"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
)

// withoutTimestampsUser carries the framework's own Timestamps, so the query scope and the
// per-instance flag have a model whose automatic columns they suspend.
type withoutTimestampsUser struct {
	databaseorm.Timestamps

	ID    uint                     `gorm:"column:id;primaryKey"`
	Label string                   `gorm:"column:label"`
	Items []*withoutTimestampsItem `gorm:"-"`
}

func (withoutTimestampsUser) TableName() string { return "review_timestamps" }

func (withoutTimestampsUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Items": contractsorm.HasMany{
			Related:    &withoutTimestampsItem{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
	}
}

type withoutTimestampsItem struct {
	databaseorm.Timestamps

	ID     uint   `gorm:"column:id;primaryKey"`
	UserID uint   `gorm:"column:user_id"`
	Title  string `gorm:"column:title"`
}

func (withoutTimestampsItem) TableName() string { return "review_timestamp_items" }

type wtObserver struct {
	creating atomic.Int64
	updating atomic.Int64
	saving   atomic.Int64
}

func (o *wtObserver) Retrieved(contractsorm.Event) error     { return nil }
func (o *wtObserver) Creating(contractsorm.Event) error      { o.creating.Add(1); return nil }
func (o *wtObserver) Created(contractsorm.Event) error       { return nil }
func (o *wtObserver) Updating(contractsorm.Event) error      { o.updating.Add(1); return nil }
func (o *wtObserver) Updated(contractsorm.Event) error       { return nil }
func (o *wtObserver) Saving(contractsorm.Event) error        { o.saving.Add(1); return nil }
func (o *wtObserver) Saved(contractsorm.Event) error         { return nil }
func (o *wtObserver) Deleting(contractsorm.Event) error      { return nil }
func (o *wtObserver) Deleted(contractsorm.Event) error       { return nil }
func (o *wtObserver) ForceDeleting(contractsorm.Event) error { return nil }
func (o *wtObserver) ForceDeleted(contractsorm.Event) error  { return nil }

// WithoutTimestamps returns an immutable derived query handle that suspends automatic stamping,
// chains idempotently, preserves caller-supplied timestamp values, and leaves the original query
// untouched.
func TestWithoutTimestampsImmutableChaining(t *testing.T) {
	model := &withoutTimestampsUser{ID: 1, Label: "seed"}
	query := compiledQuery(t, model)

	assignments, err := query.updateAssignments(map[string]any{"label": "first"})
	require.NoError(t, err)
	assert.Contains(t, assignments, "updated_at")
	assert.True(t, query.UsesTimestamps())

	qNoTs := query.WithoutTimestamps().(*OrmBuilder)
	assert.True(t, query.UsesTimestamps(), "original query must remain timestamp-enabled")
	assert.False(t, qNoTs.UsesTimestamps(), "derived query must disable automatic timestamps")

	suspended, err := qNoTs.updateAssignments(map[string]any{"label": "second"})
	require.NoError(t, err)
	assert.NotContains(t, suspended, "updated_at")

	chained := qNoTs.WithoutTimestamps().(*OrmBuilder)
	assert.False(t, chained.UsesTimestamps())
	nested, err := chained.updateAssignments(map[string]any{"label": "third"})
	require.NoError(t, err)
	assert.NotContains(t, nested, "updated_at")

	// Only the automatic stamp is suspended: a value the caller supplied is still written.
	explicit, err := qNoTs.updateAssignments(map[string]any{"label": "fourth", "updated_at": "manual"})
	require.NoError(t, err)
	assert.Equal(t, "manual", explicit["updated_at"])

	// Original query continues stamping updated_at normally.
	stillStamped, err := query.updateAssignments(map[string]any{"label": "fifth"})
	require.NoError(t, err)
	assert.Contains(t, stillStamped, "updated_at")
}

func TestWithoutTimestampsAndWithoutEventsAcrossOrmTxQueryAndRelations(t *testing.T) {
	builder, ormHandle, rec := newParityEnv(t)

	obs := &wtObserver{}
	ormHandle.Observe(&withoutTimestampsUser{}, obs)
	ormHandle.Observe(&withoutTimestampsItem{}, obs)

	// 1. *Orm.WithoutTimestamps() and *Orm.WithoutEvents() immutability & chaining
	noTsOrm := ormHandle.WithoutTimestamps()
	quietOrm := ormHandle.WithoutEvents()
	bothOrm := ormHandle.WithoutTimestamps().WithoutEvents().WithoutTouching()

	assert.True(t, ormHandle.Query[withoutTimestampsUser]().UsesTimestamps())
	assert.False(t, noTsOrm.Query[withoutTimestampsUser]().UsesTimestamps())
	assert.False(t, bothOrm.Query[withoutTimestampsUser]().UsesTimestamps())

	rec.reset()
	require.NoError(t, noTsOrm.Query[withoutTimestampsUser]().Create(&withoutTimestampsUser{Label: "no_ts_orm"}))
	require.NotEmpty(t, rec.snapshot())
	assert.Equal(t, `insert into "review_timestamps" ("label") values (?)`, rec.snapshot()[0].sql)
	assert.Equal(t, int64(1), obs.creating.Load(), "WithoutTimestamps alone still fires events")

	obs.creating.Store(0)
	rec.reset()
	require.NoError(t, quietOrm.Query[withoutTimestampsUser]().Create(&withoutTimestampsUser{Label: "quiet_orm"}))
	require.NotEmpty(t, rec.snapshot())
	assert.Contains(t, rec.snapshot()[0].sql, `"created_at"`)
	assert.Equal(t, int64(0), obs.creating.Load(), "WithoutEvents suppresses events")

	rec.reset()
	require.NoError(t, bothOrm.Query[withoutTimestampsUser]().Create(&withoutTimestampsUser{Label: "both_orm"}))
	require.NotEmpty(t, rec.snapshot())
	assert.Equal(t, `insert into "review_timestamps" ("label") values (?)`, rec.snapshot()[0].sql)
	assert.Equal(t, int64(0), obs.creating.Load(), "chained WithoutTimestamps().WithoutEvents() suppresses both")

	// Original ormHandle is untouched (stamps timestamps and fires events).
	rec.reset()
	require.NoError(t, ormHandle.Query[withoutTimestampsUser]().Create(&withoutTimestampsUser{Label: "loud_orm"}))
	require.NotEmpty(t, rec.snapshot())
	assert.Contains(t, rec.snapshot()[0].sql, `"created_at"`)
	assert.Equal(t, int64(1), obs.creating.Load())

	// 2. Query[T].WithoutEvents() and Query[T].WithoutTimestamps() leave base Query[T] untouched
	baseQ := ormHandle.Query[withoutTimestampsUser]()
	derivedQuietQ := baseQ.WithoutEvents()
	derivedNoTsQ := baseQ.WithoutTimestamps()

	assert.True(t, baseQ.UsesTimestamps())
	assert.False(t, derivedNoTsQ.UsesTimestamps())

	obs.creating.Store(0)
	require.NoError(t, derivedQuietQ.Create(&withoutTimestampsUser{Label: "q_quiet"}))
	assert.Equal(t, int64(0), obs.creating.Load())

	require.NoError(t, baseQ.Create(&withoutTimestampsUser{Label: "q_base_still_loud"}))
	assert.Equal(t, int64(1), obs.creating.Load(), "Query[T].WithoutEvents() must not mutate baseQ in place")

	// 3. Relation wrappers preserve concrete RelationQuery type and remain immutable on WithoutEvents/WithoutTimestamps
	parent := &withoutTimestampsUser{ID: 7, Label: "parent"}
	relBase := ormHandle.HasMany[withoutTimestampsItem](parent, "Items")
	relNoTs := relBase.WithoutTimestamps()
	relQuiet := relBase.WithoutEvents()

	_, isHasManyNoTs := relNoTs.Unwrap().(contractsorm.HasManyRelation)
	_, isHasManyQuiet := relQuiet.Unwrap().(contractsorm.HasManyRelation)
	assert.True(t, isHasManyNoTs, "WithoutTimestamps must preserve HasManyRelation wrapper")
	assert.True(t, isHasManyQuiet, "WithoutEvents must preserve HasManyRelation wrapper")
	assert.True(t, relBase.UsesTimestamps())
	assert.False(t, relNoTs.UsesTimestamps())

	obs.creating.Store(0)
	rec.reset()
	require.NoError(t, relNoTs.WithoutEvents().Create(&withoutTimestampsItem{Title: "child_no_ts_quiet"}))
	assert.Equal(t, int64(0), obs.creating.Load())
	require.NotEmpty(t, rec.snapshot())
	assert.Equal(t, `insert into "review_timestamp_items" ("title", "user_id") values (?, ?)`, rec.snapshot()[0].sql)

	// Base relation query still stamps timestamps and fires events!
	rec.reset()
	require.NoError(t, relBase.Create(&withoutTimestampsItem{Title: "child_loud_stamped"}))
	assert.Equal(t, int64(1), obs.creating.Load(), "relBase must remain loud after relBase.WithoutEvents()")
	require.NotEmpty(t, rec.snapshot())
	assert.Contains(t, rec.snapshot()[0].sql, `"created_at"`)

	// 4. (*Tx).WithoutTimestamps() and Copy-on-Write Observe isolation
	tx, err := ormHandle.BeginTransaction()
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()

	noTsTx := tx.WithoutTimestamps()
	assert.True(t, tx.Query[withoutTimestampsUser]().UsesTimestamps())
	assert.False(t, noTsTx.Query[withoutTimestampsUser]().UsesTimestamps())

	localObs := &wtObserver{}
	txWithObs := tx.Observe(&withoutTimestampsUser{}, localObs)
	require.NoError(t, tx.Query[withoutTimestampsUser]().Create(&withoutTimestampsUser{Label: "tx_orig"}))
	assert.Equal(t, int64(0), localObs.creating.Load(), "(*Tx).Observe must not leak onto original *Tx")
	require.NoError(t, txWithObs.Query[withoutTimestampsUser]().Create(&withoutTimestampsUser{Label: "tx_observed"}))
	assert.Equal(t, int64(1), localObs.creating.Load())

	q1 := ormHandle.Query[withoutTimestampsUser]()
	qObs := &wtObserver{}
	q2 := q1.Observe(qObs)
	require.NoError(t, q1.Create(&withoutTimestampsUser{Label: "q1_unobserved"}))
	assert.Equal(t, int64(0), qObs.creating.Load(), "Query[T].Observe must not leak onto q1")
	require.NoError(t, q2.Create(&withoutTimestampsUser{Label: "q2_observed"}))
	assert.Equal(t, int64(1), qObs.creating.Load())

	r1 := ormHandle.HasMany[withoutTimestampsItem](parent, "Items")
	rObs := &wtObserver{}
	r2 := r1.Observe(rObs)
	require.NoError(t, r1.Create(&withoutTimestampsItem{Title: "r1_unobserved"}))
	assert.Equal(t, int64(0), rObs.creating.Load(), "relationChain.Observe must not leak onto r1")
	require.NoError(t, r2.Create(&withoutTimestampsItem{Title: "r2_observed"}))
	assert.Equal(t, int64(1), rObs.creating.Load())

	_ = builder
}

func TestSharedOrmBuilderAndSelfJoinConcurrency(t *testing.T) {
	_, ormHandle, rec := newParityEnv(t)
	rec.queryRows = func(_ string, _ []any) ([]string, [][]driver.Value) {
		return []string{"id", "label"}, [][]driver.Value{{int64(1), "alpha"}}
	}

	// Deterministic per-tree selfJoinAliasCount across combined WithCount + SelectSub + nested WhereHas
	qSelf := compiledQuery(t, &selfRefPost{}).
		WithCount("ChildPosts").
		SelectSub(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sub.Model(&selfRefPost{}).Select("id").Has("ParentPost")
		}, "sub_parent_id").
		Has("ChildPosts.ChildPosts.ChildPosts").(*OrmBuilder)

	sql1, _, err := qSelf.compileSelect()
	require.NoError(t, err)
	sql2, _, err := qSelf.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, sql1, sql2, "repeated compilation of the same query must produce deterministic self-join aliases")
	assert.Contains(t, sql1, `as "laravel_reserved_0"`)
	assert.Contains(t, sql1, `as "laravel_reserved_1"`)
	assert.Contains(t, sql1, `as "laravel_reserved_2"`)
	assert.Contains(t, sql1, `as "laravel_reserved_3"`)

	// Concurrent goroutines sharing one unowned baseQuery and one shared *Tx without data races
	baseQuery := ormHandle.Query[withoutTimestampsUser]().Where("id", ">", 0)
	tx, err := ormHandle.BeginTransaction()
	require.NoError(t, err)
	defer func() { _ = tx.Rollback() }()
	sharedTxQuery := tx.Query[withoutTimestampsUser]().Where("id", ">", 0)

	const workers = 16
	var wg sync.WaitGroup
	wg.Add(workers * 4)
	for i := range workers {
		go func(idx int) {
			defer wg.Done()
			_, gErr := baseQuery.Get("id", "label")
			assert.NoError(t, gErr)
			_, pErr := baseQuery.PluckValues[string]("label")
			assert.NoError(t, pErr)
			_ = baseQuery.ToSql().Get()
			_ = idx
		}(i)

		go func(idx int) {
			defer wg.Done()
			_, fErr := baseQuery.Clone().First()
			assert.NoError(t, fErr)
			cErr := baseQuery.WithoutTimestamps().WithoutEvents().Create(&withoutTimestampsUser{Label: "concurrent"})
			assert.NoError(t, cErr)
			_, uErr := baseQuery.WithoutTimestamps().Update(map[string]any{"label": "updated"})
			assert.NoError(t, uErr)
			_ = idx
		}(i)

		go func() {
			defer wg.Done()
			_, fcErr := sharedTxQuery.FirstOrCreate(map[string]any{"label": "alpha"}, map[string]any{"label": "alpha"})
			assert.NoError(t, fcErr)
			_, ucErr := sharedTxQuery.WithoutTimestamps().UpdateOrCreate(map[string]any{"label": "alpha"}, map[string]any{"label": "beta"})
			assert.NoError(t, ucErr)
		}()

		go func() {
			defer wg.Done()
			s, _, sErr := compiledQuery(t, &selfRefPost{}).Has("ChildPosts.ChildPosts.ChildPosts").(*OrmBuilder).compileSelect()
			assert.NoError(t, sErr)
			assert.Contains(t, s, `"laravel_reserved_0"`)
			assert.Contains(t, s, `"laravel_reserved_1"`)
		}()
	}
	wg.Wait()
}

// The per-instance flag — Eloquent's $timestamps = false — suspends the same way, Query.UsesTimestamps
// reports it, and a suspended insert drops the unset automatic columns so the database's own default
// applies, exactly as Eloquent's insert carries no such attribute.
func TestWithoutTimestampsPerInstanceFlag(t *testing.T) {
	flagged := &withoutTimestampsUser{ID: 1}
	flagged.Disabled = true
	query := compiledQuery(t, flagged)

	assert.False(t, query.UsesTimestamps())

	assignments, err := query.updateAssignments(map[string]any{"label": "skipped"})
	require.NoError(t, err)
	assert.NotContains(t, assignments, "updated_at")

	flaggedInsert := &withoutTimestampsUser{Label: "new"}
	flaggedInsert.Disabled = true
	records, err := compiledQuery(t, flaggedInsert).insertRecords(flaggedInsert)
	require.NoError(t, err)
	require.Len(t, records, 1)
	assert.NotContains(t, records[0], "created_at")
	assert.NotContains(t, records[0], "updated_at")

	// A model that does not carry the flag keeps stamping.
	plain := &withoutTimestampsUser{Label: "new"}
	stamped, err := compiledQuery(t, plain).insertRecords(plain)
	require.NoError(t, err)
	require.Len(t, stamped, 1)
	assert.Contains(t, stamped[0], "created_at")
	assert.Contains(t, stamped[0], "updated_at")
}

// Upsert on an ignored model leaves updated-at out of the update list, like Eloquent's
// addTimestampsToUpsertValues / addUpdatedAtToUpsertColumns.
func TestWithoutTimestampsUpsertSkipsTheUpdatedAtColumn(t *testing.T) {
	flagged := &withoutTimestampsUser{ID: 1}
	flagged.Disabled = true
	query := compiledQuery(t, flagged)

	records := []map[string]any{{"label": "row"}}

	updates, insertOnly, err := query.upsertUpdates(records, nil)
	require.NoError(t, err)
	assert.False(t, insertOnly)
	for _, update := range updates {
		assert.NotEqual(t, "updated_at", update.Column)
	}

	updates, insertOnly, err = query.upsertUpdates(records, []any{map[string]any{"label": "row"}})
	require.NoError(t, err)
	assert.False(t, insertOnly)
	for _, update := range updates {
		assert.NotEqual(t, "updated_at", update.Column)
	}
}

// Touch on a model that ignores timestamps touches nothing, like Eloquent's Builder::touch.
func TestWithoutTimestampsTouchTouchesNothing(t *testing.T) {
	flagged := &withoutTimestampsUser{ID: 1}
	flagged.Disabled = true
	query := compiledQuery(t, flagged).Where("id", 1).(*OrmBuilder)

	result, err := query.Touch()
	require.NoError(t, err)
	assert.Zero(t, result.RowsAffected)
}
