package gorm

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"reflect"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/framework/errors"
)

// ---------------------------------------------------------------------------
// Fixtures for deep-review unit tests
// ---------------------------------------------------------------------------

type drConnParent struct {
	ID          uint                  `gorm:"column:id;primaryKey"`
	Name        string                `gorm:"column:name"`
	PlainItems  []*drPlainChild       `gorm:"-"`
	PinnedItems []*drConnChild        `gorm:"-"`
	DeletedAt   databaseorm.DeletedAt `gorm:"column:deleted_at"`
}

func (drConnParent) TableName() string  { return "dr_conn_parents" }
func (drConnParent) Connection() string { return "model_conn" }

func (drConnParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"PlainItems":  contractsorm.HasMany{Related: &drPlainChild{}, ForeignKey: "parent_id"},
		"PinnedItems": contractsorm.HasMany{Related: &drConnChild{}, ForeignKey: "parent_id"},
	}
}

type drPlainChild struct {
	ID       uint   `gorm:"column:id;primaryKey"`
	ParentID uint   `gorm:"column:parent_id"`
	Title    string `gorm:"column:title"`
}

func (drPlainChild) TableName() string { return "dr_plain_children" }

type drConnChild struct {
	ID       uint   `gorm:"column:id;primaryKey"`
	ParentID uint   `gorm:"column:parent_id"`
	Title    string `gorm:"column:title"`
}

func (drConnChild) TableName() string  { return "dr_conn_children" }
func (drConnChild) Connection() string { return "child_conn" }

type drNoTableCounter struct {
	ID    uint   `gorm:"column:id;primaryKey"`
	Name  string `gorm:"column:name"`
	Count int    `gorm:"column:count"`
}

type drTouchOwner struct {
	ID        uint      `gorm:"column:id;primaryKey"`
	UpdatedAt time.Time `gorm:"column:updated_at;autoUpdateTime"`
}

func (drTouchOwner) TableName() string { return "dr_touch_owners" }

type drTouchingItem struct {
	ID        uint                  `gorm:"column:id;primaryKey"`
	OwnerID   uint                  `gorm:"column:owner_id"`
	Name      string                `gorm:"column:name"`
	Owner     *drTouchOwner         `gorm:"-"`
	DeletedAt databaseorm.DeletedAt `gorm:"column:deleted_at"`
}

func (drTouchingItem) TableName() string { return "dr_touching_items" }

func (drTouchingItem) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Owner": contractsorm.BelongsTo{Related: &drTouchOwner{}, ForeignKey: "owner_id", Touches: true},
	}
}

type drUUID [16]byte

func (u drUUID) Value() (driver.Value, error) { return u[:], nil }

type drRawUUID [16]byte

type drRawUUIDModel struct {
	ID   drRawUUID `gorm:"column:id;primaryKey"`
	Name string    `gorm:"column:name"`
}

func (drRawUUIDModel) TableName() string { return "dr_raw_uuid_models" }

type drUUIDModel struct {
	ID   drUUID `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
}

func (drUUIDModel) TableName() string { return "dr_uuid_models" }

type drBytesModel struct {
	ID   []byte `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
}

func (drBytesModel) TableName() string { return "dr_bytes_models" }

type drNullStringKeyModel struct {
	ID   sql.NullString `gorm:"column:id;primaryKey"`
	Name string         `gorm:"column:name"`
}

func (drNullStringKeyModel) TableName() string { return "dr_null_string_models" }

type drMorphParent struct {
	ID            uint   `gorm:"column:id;primaryKey"`
	ImageableType string `gorm:"column:imageable_type"`
	ImageableID   uint   `gorm:"column:imageable_id"`
	AuthorID      uint   `gorm:"column:author_id"`
}

func (drMorphParent) TableName() string { return "dr_morph_parents" }

func (drMorphParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Imageable": contractsorm.MorphTo{
			Name:       "imageable",
			TypeColumn: "imageable_type",
			IDColumn:   "imageable_id",
		},
		"Author": contractsorm.BelongsTo{
			Related:    &drPlainChild{},
			ForeignKey: "author_id",
			OwnerKey:   "id",
		},
	}
}

// errStubEngineQuery embeds an EngineQuery so it satisfies contractsorm.EngineQuery, but is NOT
// an *OrmBuilder and exposes BuilderErr() error — mimicking *errEngineQuery from database/orm.
type errStubEngineQuery struct {
	contractsorm.EngineQuery
	err error
}

func (e *errStubEngineQuery) BuilderErr() error { return e.err }

type errStubWrapper struct {
	inner contractsorm.EngineQuery
}

func (w errStubWrapper) UnwrapBuilder() contractsorm.EngineQuery { return w.inner }

type validBuilderWrapper struct {
	inner contractsorm.EngineQuery
}

func (w validBuilderWrapper) UnwrapBuilder() contractsorm.EngineQuery { return w.inner }

// ---------------------------------------------------------------------------
// C1: Explicit Connection Override & In-Transaction Connection Pinning
// ---------------------------------------------------------------------------

func TestDeepReview_C1_ExplicitConnectionAndInTransactionPinning(t *testing.T) {
	defaultBuilder, defaultRec := newRecordingRelQuery(t, nil)
	defaultBuilder.dbConfig.Connection = "default_conn"

	modelConnBuilder, modelRec := newRecordingRelQuery(t, nil)
	modelConnBuilder.dbConfig.Connection = "model_conn"

	childConnBuilder, childRec := newRecordingRelQuery(t, nil)
	childConnBuilder.dbConfig.Connection = "child_conn"

	defaultBuilder.queries["model_conn"] = modelConnBuilder
	defaultBuilder.queries["child_conn"] = childConnBuilder

	t.Run("non-explicit query switches to model declared Connection()", func(t *testing.T) {
		q := defaultBuilder.clone()
		bound := q.WithTargetModel(reflect.TypeFor[drConnParent]()).(*OrmBuilder)
		assert.Equal(t, "model_conn", bound.dbConfig.Connection)
	})

	t.Run("explicitConnection pins top-level queries, clones, closures, Fresh, UpdateOrCreate while allowing child relations to resolve", func(t *testing.T) {
		explicit := defaultBuilder.clone().SetExplicitConnection(true)

		// WithTargetModel / Clone / WithContext / Where(closure) all preserve explicitConnection.
		targeted := explicit.WithTargetModel(reflect.TypeFor[drConnParent]()).(*OrmBuilder)
		assert.Equal(t, "default_conn", targeted.dbConfig.Connection)
		assert.True(t, targeted.explicitConnection)

		withCtx := targeted.WithContext(context.Background()).(*OrmBuilder)
		assert.Equal(t, "default_conn", withCtx.dbConfig.Connection)
		assert.True(t, withCtx.explicitConnection)

		cloned := withCtx.Clone().(*OrmBuilder)
		assert.Equal(t, "default_conn", cloned.dbConfig.Connection)
		assert.True(t, cloned.explicitConnection)

		nested := cloned.Where(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
			assert.True(t, sub.(*OrmBuilder).explicitConnection)
			return sub.Where("name", "pinned")
		}).(*OrmBuilder)
		assert.Equal(t, "default_conn", nested.bindConnection().dbConfig.Connection)

		// Read executes on defaultRec, NOT modelRec.
		defaultRec.statements = nil
		modelRec.statements = nil
		var rows []drConnParent
		require.NoError(t, nested.Get(&rows))
		assert.NotEmpty(t, defaultRec.statements)
		assert.Empty(t, modelRec.statements)

		// Fresh executes on defaultRec, NOT modelRec.
		defaultRec.statements = nil
		var freshDest drConnParent
		require.NoError(t, explicit.Fresh(&drConnParent{ID: 5}, &freshDest))
		assert.Len(t, defaultRec.statements, 1)
		assert.Empty(t, modelRec.statements)

		// Child relation WITHOUT Connection() inherits explicit parent's connection ("default_conn").
		plainRel, ok := ormBuilderOf(targeted.Related(&drConnParent{ID: 1}, "PlainItems"))
		require.True(t, ok)
		assert.Equal(t, "default_conn", plainRel.dbConfig.Connection)
		assert.False(t, plainRel.explicitConnection)

		// Child relation WITH Connection() = "child_conn" switches onto "child_conn".
		pinnedRel, ok := ormBuilderOf(targeted.Related(&drConnParent{ID: 1}, "PinnedItems"))
		require.True(t, ok)
		assert.Equal(t, "child_conn", pinnedRel.dbConfig.Connection)
		_ = childRec
	})

	t.Run("InTransaction pins refreshConnection onto active transaction connection", func(t *testing.T) {
		txBuilder := defaultBuilder.clone()
		txBuilder.tx = &sql.Tx{} // marks InTransaction() == true when txManager == nil
		require.True(t, txBuilder.InTransaction())

		rebound, err := txBuilder.Model(&drConnParent{}).(*OrmBuilder).refreshConnection()
		require.NoError(t, err)
		assert.Same(t, txBuilder, rebound)
		assert.Equal(t, "default_conn", rebound.dbConfig.Connection)
	})
}

// ---------------------------------------------------------------------------
// H3: (*OrmBuilder).NewSessionQuery() for Multi-Model *Tx Isolation
// ---------------------------------------------------------------------------

func TestDeepReview_H3_NewSessionQueryIsolation(t *testing.T) {
	base, _ := newRecordingRelQuery(t, &drConnParent{})
	base.dbConfig.Connection = "tx_conn"
	otherConn, _ := newRecordingRelQuery(t, nil)
	otherConn.dbConfig.Connection = "model_conn"
	base.queries["model_conn"] = otherConn

	fakeTx := &sql.Tx{}
	base.tx = fakeTx
	base.txManager, base.txRecord = newOrmTxManager(fakeTx)
	base.withoutEvents = true
	base.withoutTimestamps = 2
	base.withoutTouch = true
	base.explicitConnection = true
	base.UseWritePdo()
	base.Where("name", "dirty").Select("id").OrderBy("id").Limit(5).With("PlainItems").
		ApplyScope("s", func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
			return q.Where("id", ">", 0)
		})

	s1 := base.NewSessionQuery().(*OrmBuilder)
	require.NotNil(t, s1)
	assert.Nil(t, s1.model)
	assert.Nil(t, s1.targetModel)
	assert.Same(t, fakeTx, s1.tx)
	assert.Same(t, base.txManager, s1.txManager)
	assert.Same(t, base.txRecord, s1.txRecord)
	assert.True(t, s1.InTransaction())
	assert.True(t, s1.withoutEvents)
	assert.Equal(t, 2, s1.withoutTimestamps)
	assert.True(t, s1.withoutTouch)
	assert.True(t, s1.explicitConnection)
	assert.True(t, s1.query.State().UseWritePdo)
	assert.Empty(t, s1.query.State().Wheres)
	assert.Empty(t, s1.query.State().Columns)
	assert.Empty(t, s1.query.State().Orders)
	assert.Nil(t, s1.query.State().Limit)
	assert.Empty(t, s1.scopes)
	assert.Empty(t, s1.eagerLoad)

	// Multi-model queries spawned from the same tx session stay completely isolated and pinned to tx.
	qParent := base.NewSessionQuery().(*OrmBuilder).WithTargetModel(reflect.TypeFor[drConnParent]()).Where("id", 1).(*OrmBuilder)
	qChild := base.NewSessionQuery().(*OrmBuilder).WithTargetModel(reflect.TypeFor[drConnChild]()).Where("title", "hello").(*OrmBuilder)

	assert.Equal(t, "tx_conn", qParent.dbConfig.Connection)
	assert.Equal(t, "tx_conn", qChild.dbConfig.Connection)

	sqlParent, bindsParent, err := qParent.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, `select * from "dr_conn_parents" where "id" = ? and "dr_conn_parents"."deleted_at" is null`, sqlParent)
	assert.Equal(t, []any{1}, bindsParent)

	sqlChild, bindsChild, err := qChild.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, `select * from "dr_conn_children" where "title" = ?`, sqlChild)
	assert.Equal(t, []any{"hello"}, bindsChild)

	// Deferred error propagates to NewSessionQuery.
	errored := base.clone()
	errored.withError(errors.OrmQueryTypeMustBeStruct.Args("int"))
	sErr := errored.NewSessionQuery().(*OrmBuilder)
	assert.ErrorIs(t, sErr.err(), errors.OrmQueryTypeMustBeStruct)
}

// ---------------------------------------------------------------------------
// C2 & M3: BuilderErr() Propagation & Having Subquery Adaptation
// ---------------------------------------------------------------------------

func TestDeepReview_C2_M3_BuilderErrPropagationAndHavingSubqueries(t *testing.T) {
	sentinel := errors.OrmQueryTypeMustBeStruct.Args("int")
	makeErrQuery := func(t *testing.T) contractsorm.EngineQuery {
		return &errStubEngineQuery{EngineQuery: newRelQuery(t), err: sentinel}
	}
	makeWrappedErr := func(t *testing.T) errStubWrapper {
		return errStubWrapper{inner: makeErrQuery(t)}
	}

	t.Run("subqueries in Where, WhereIn, SelectSub, and Having propagate BuilderErr instead of QuerySubqueryTypeInvalid", func(t *testing.T) {
		for _, sub := range []any{makeErrQuery(t), makeWrappedErr(t)} {
			qRHS := newRelQueryWith(t, &drPlainChild{}).Where("id", "=", sub).(*OrmBuilder)
			_, _, err := qRHS.compileSelect()
			assert.ErrorIs(t, err, sentinel)
			assert.NotErrorIs(t, err, errors.QuerySubqueryTypeInvalid)

			qLHS := newRelQueryWith(t, &drPlainChild{}).Where(sub, "=", 1).(*OrmBuilder)
			_, _, err = qLHS.compileSelect()
			assert.ErrorIs(t, err, sentinel)
			assert.NotErrorIs(t, err, errors.QuerySubqueryTypeInvalid)

			qIn := newRelQueryWith(t, &drPlainChild{}).WhereIn("id", sub).(*OrmBuilder)
			_, _, err = qIn.compileSelect()
			assert.ErrorIs(t, err, sentinel)
			assert.NotErrorIs(t, err, errors.QuerySubqueryTypeInvalid)

			qSel := newRelQueryWith(t, &drPlainChild{}).SelectSub(sub, "sub_col").(*OrmBuilder)
			_, _, err = qSel.compileSelect()
			assert.ErrorIs(t, err, sentinel)
			assert.NotErrorIs(t, err, errors.QuerySubqueryTypeInvalid)

			qHav := newRelQueryWith(t, &drPlainChild{}).GroupBy("parent_id").Having("count(*)", ">", sub).(*OrmBuilder)
			_, _, err = qHav.compileSelect()
			assert.ErrorIs(t, err, sentinel)
			assert.NotErrorIs(t, err, errors.QuerySubqueryTypeInvalid)
		}
	})

	t.Run("Having adapts EngineQuery and UnwrapBuilder subqueries cleanly", func(t *testing.T) {
		sub := newRelQueryWith(t, &drPlainChild{}).SelectRaw("count(*)").Where("title", "min")
		q1 := newRelQueryWith(t, &drConnParent{}).WithTrashed().GroupBy("id").Having("count(*)", ">", sub).(*OrmBuilder)
		sql1, binds1, err := q1.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "dr_conn_parents" group by "id" having "count(*)" > (select count(*) from "dr_plain_children" where "title" = ?)`, sql1)
		assert.Equal(t, []any{"min"}, binds1)

		wrappedSub := validBuilderWrapper{inner: sub}
		q2 := newRelQueryWith(t, &drConnParent{}).WithTrashed().GroupBy("id").Having("count(*)", ">=", wrappedSub).(*OrmBuilder)
		sql2, binds2, err := q2.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "dr_conn_parents" group by "id" having "count(*)" >= (select count(*) from "dr_plain_children" where "title" = ?)`, sql2)
		assert.Equal(t, []any{"min"}, binds2)
	})

	t.Run("WhereHas, WithCount, nested Where, Join, Scopes, and Eager With callbacks propagate BuilderErr", func(t *testing.T) {
		errQ := makeErrQuery(t)

		qHas := newRelQueryWith(t, &drConnParent{}).WhereHas("PlainItems", func(contractsorm.EngineQuery) contractsorm.EngineQuery {
			return errQ
		}).(*OrmBuilder)
		_, _, err := qHas.compileSelect()
		assert.ErrorIs(t, err, sentinel)

		qCount := newRelQueryWith(t, &drConnParent{}).WithCount(contractsorm.RelationCount{
			Name: "PlainItems",
			Callback: func(contractsorm.EngineQuery) contractsorm.EngineQuery {
				return errQ
			},
		}).(*OrmBuilder)
		assert.ErrorIs(t, qCount.err(), sentinel)

		qNested := newRelQueryWith(t, &drPlainChild{}).Where(func(contractsorm.EngineQuery) contractsorm.EngineQuery {
			return errQ
		}).(*OrmBuilder)
		assert.ErrorIs(t, qNested.err(), sentinel)

		qJoin := newRelQueryWith(t, &drPlainChild{}).Join("other", func(contractsorm.EngineQuery) contractsorm.EngineQuery {
			return errQ
		}).(*OrmBuilder)
		_, _, err = qJoin.compileSelect()
		assert.ErrorIs(t, err, sentinel)

		qScope := newRelQueryWith(t, &drPlainChild{}).Scopes(func(contractsorm.EngineQuery) contractsorm.EngineQuery {
			return errQ
		}).(*OrmBuilder)
		assert.ErrorIs(t, qScope.err(), sentinel)

		qEager, rec := newRecordingRelQuery(t, &drConnParent{})
		qEager.SetExplicitConnection(true)
		rec.returnRows(`from "dr_conn_parents"`, []string{"id", "name"}, []driver.Value{int64(1), "p1"})
		var parents []drConnParent
		err = qEager.With("PlainItems", func(contractsorm.EngineQuery) contractsorm.EngineQuery {
			return errQ
		}).Get(&parents)
		assert.ErrorIs(t, err, sentinel)
	})
}

// ---------------------------------------------------------------------------
// C3: Multi-Model & Unpersisted Delete / ForceDelete / Restore Safety
// ---------------------------------------------------------------------------

type drRestoreObserver struct {
	contractsorm.Observer
	restoringIDs []uint
	restoredIDs  []uint
}

func (o *drRestoreObserver) Created(contractsorm.Event) error      { return nil }
func (o *drRestoreObserver) Updated(contractsorm.Event) error      { return nil }
func (o *drRestoreObserver) Deleted(contractsorm.Event) error      { return nil }
func (o *drRestoreObserver) ForceDeleted(contractsorm.Event) error { return nil }
func (o *drRestoreObserver) Restoring(e contractsorm.Event) error {
	// Record non-nil model triggers
	o.restoringIDs = append(o.restoringIDs, 1)
	_ = e
	return nil
}
func (o *drRestoreObserver) Restored(e contractsorm.Event) error {
	o.restoredIDs = append(o.restoredIDs, 1)
	_ = e
	return nil
}

func TestDeepReview_C3_DeleteForceDeleteRestoreSafety(t *testing.T) {
	t.Run("normalizeDeleteDests rejects nil, primitives, maps, and mixed model types", func(t *testing.T) {
		q, _ := newRecordingRelQuery(t, nil)
		var typedNil *drTouchingItem

		for _, badArgs := range [][]any{
			{nil},
			{typedNil},
			{5},
			{"id = ?", 5},
			{map[string]any{"id": 1}},
			{&drTouchingItem{ID: 1}, &drPlainChild{ID: 2}},
		} {
			_, err := q.clone().Delete(badArgs...)
			assert.ErrorIs(t, err, errors.OrmQueryInvalidModel)

			_, err = q.clone().ForceDelete(badArgs...)
			assert.ErrorIs(t, err, errors.OrmQueryInvalidModel)

			_, err = q.clone().Restore(badArgs...)
			assert.ErrorIs(t, err, errors.OrmQueryInvalidModel)

			assert.Empty(t, q.clone().ToSql().Delete(badArgs...))
			assert.Empty(t, q.clone().ToSql().ForceDelete(badArgs...))
		}
	})

	t.Run("0-arg and unpersisted soft-delete Delete/ForceDelete/Restore reject missing WHERE without SoftDeletingScope bypass", func(t *testing.T) {
		base, rec := newRecordingRelQuery(t, nil)
		qTarget := base.WithTargetModel(reflect.TypeFor[drTouchingItem]()).(*OrmBuilder)

		// 0-arg Query[SoftModel]().Delete()
		_, err := qTarget.clone().Delete()
		assert.ErrorIs(t, err, errors.OrmMissingWhereClause)
		assert.Empty(t, qTarget.clone().ToSql().Delete())

		// 0-arg Model(&SoftModel{}).Delete() (unpersisted zero ID)
		qModel := base.clone().Model(&drTouchingItem{}).(*OrmBuilder)
		_, err = qModel.clone().Delete()
		assert.ErrorIs(t, err, errors.OrmMissingWhereClause)
		assert.Empty(t, qModel.clone().ToSql().Delete())

		// Unpersisted single & multi-model Delete / ForceDelete / Restore
		for _, dests := range [][]any{
			{&drTouchingItem{}},
			{&drTouchingItem{}, &drTouchingItem{}},
		} {
			_, err = qTarget.clone().Delete(dests...)
			assert.ErrorIs(t, err, errors.OrmMissingWhereClause)

			_, err = qTarget.clone().ForceDelete(dests...)
			assert.ErrorIs(t, err, errors.OrmMissingWhereClause)

			_, err = qTarget.clone().Restore(dests...)
			assert.ErrorIs(t, err, errors.OrmMissingWhereClause)

			assert.Empty(t, qTarget.clone().ToSql().Delete(dests...))
			assert.Empty(t, qTarget.clone().ToSql().ForceDelete(dests...))
		}

		// 0-arg ForceDelete() and Restore() without Where
		_, err = qTarget.clone().ForceDelete()
		assert.ErrorIs(t, err, errors.OrmMissingWhereClause)
		_, err = qTarget.clone().Restore()
		assert.ErrorIs(t, err, errors.OrmMissingWhereClause)

		assert.Empty(t, rec.statements, "no statement must execute when missing WHERE")
	})

	t.Run("Model(&u1).Delete(&u1, &u2) does not append redundant AND id = u1.ID", func(t *testing.T) {
		q, _ := newRecordingRelQuery(t, nil)
		u1 := &drTouchingItem{ID: 10}
		u2 := &drTouchingItem{ID: 20}

		delSQL := q.clone().Model(u1).ToSql().Delete(u1, u2)
		assert.Equal(t, `update "dr_touching_items" set "deleted_at" = ? where "dr_touching_items"."deleted_at" is null and "id" in (?, ?)`, delSQL)

		forceSQL := q.clone().Model(u1).ToSql().ForceDelete(u1, u2)
		assert.Equal(t, `delete from "dr_touching_items" where "id" in (?, ?)`, forceSQL)
	})

	t.Run("unpersisted dest with explicit Where skips touchOwners and Restore events while persisted dest fires them", func(t *testing.T) {
		obs := &drRestoreObserver{}
		q, rec := newRecordingRelQuery(t, nil)
		q.Observe(&drTouchingItem{}, obs)

		// Unpersisted dest + explicit Where: should NOT touch owner 99 and should NOT fire Restoring/Restored.
		unpersisted := &drTouchingItem{OwnerID: 99}
		_, err := q.clone().Where("id", 7).Delete(unpersisted)
		require.NoError(t, err)
		for _, stmt := range rec.statements {
			assert.NotContains(t, stmt.sql, `update "dr_touch_owners"`, "unpersisted dest must not trigger touchOwners")
		}

		rec.statements = nil
		_, err = q.clone().Where("id", 7).ForceDelete(unpersisted)
		require.NoError(t, err)
		for _, stmt := range rec.statements {
			assert.NotContains(t, stmt.sql, `update "dr_touch_owners"`, "unpersisted dest must not trigger touchOwners on ForceDelete")
		}

		_, err = q.clone().Where("id", 7).Restore(unpersisted)
		require.NoError(t, err)
		assert.Empty(t, obs.restoringIDs, "unpersisted dest must not fire Restoring")
		assert.Empty(t, obs.restoredIDs, "unpersisted dest must not fire Restored")

		// Persisted dest fires Restoring and Restored.
		persisted := &drTouchingItem{ID: 7, OwnerID: 99}
		_, err = q.clone().Restore(persisted)
		require.NoError(t, err)
		assert.Len(t, obs.restoringIDs, 1)
		assert.Len(t, obs.restoredIDs, 1)
	})
}

// ---------------------------------------------------------------------------
// H4: Table("custom") Propagation
// ---------------------------------------------------------------------------

func TestDeepReview_H4_CustomTablePropagation(t *testing.T) {
	t.Run("UpdateOrCreate and IncrementOrCreate propagate Table(custom) on found path without TableName()", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, nil)
		rec.returnRows(`from "custom_counters"`, []string{"id", "name", "count"}, []driver.Value{int64(3), "hits", int64(10)})

		var counter drNoTableCounter
		err := q.clone().Table("custom_counters").UpdateOrCreate(&counter, map[string]any{"name": "hits"}, map[string]any{"count": 42})
		require.NoError(t, err)
		assert.Equal(t, uint(3), counter.ID)
		assert.Equal(t, 42, counter.Count)
		require.Len(t, rec.statements, 2)
		assert.Contains(t, rec.statements[1].sql, `update "custom_counters" set "count" = ?, "name" = ? where "id" = ?`)

		rec.statements = nil
		rec.returnRows(`from "custom_counters"`, []string{"id", "name", "count"}, []driver.Value{int64(3), "hits", int64(10)})
		var incCounter drNoTableCounter
		err = q.clone().Table("custom_counters").IncrementOrCreate(&incCounter, map[string]any{"name": "hits"}, "count", 1, 5)
		require.NoError(t, err)
		assert.Equal(t, 15, incCounter.Count)
		require.Len(t, rec.statements, 2)
		assert.Contains(t, rec.statements[1].sql, `update "custom_counters" set "count" = "count" + 5 where "id" = ?`)
	})

	t.Run("Fresh and Refresh propagate Table(custom) without TableName()", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, nil)
		rec.returnRows(`from "custom_counters"`, []string{"id", "name", "count"}, []driver.Value{int64(9), "fresh_name", int64(77)})

		orig := &drNoTableCounter{ID: 9, Name: "stale", Count: 1}
		var freshDest drNoTableCounter
		require.NoError(t, q.clone().Table("custom_counters").Fresh(orig, &freshDest))
		assert.Equal(t, "fresh_name", freshDest.Name)
		assert.Equal(t, 77, freshDest.Count)
		assert.Contains(t, rec.statements[0].sql, `select * from "custom_counters" where "id" = ? limit 1`)

		rec.statements = nil
		rec.canned = nil
		rec.returnRows(`from "custom_counters"`, []string{"id", "name", "count"}, []driver.Value{int64(9), "refreshed_name", int64(88)})
		require.NoError(t, q.clone().Table("custom_counters").Refresh(orig))
		assert.Equal(t, "refreshed_name", orig.Name)
		assert.Equal(t, 88, orig.Count)
		assert.Contains(t, rec.statements[0].sql, `select * from "custom_counters" where "id" = ? limit 1`)
	})

	t.Run("WhereHas, WhereHasMorph, distinctMorphTypes, WhereBelongsTo, WhereMorphedTo, and QualifyColumn respect Table(custom) and Table(t as alias)", func(t *testing.T) {
		morphmap.Reset()
		t.Cleanup(morphmap.Reset)
		morphmap.Register(map[string]any{
			"plain_child": &drPlainChild{},
		})

		// QualifyColumn
		qAlias := newRelQueryWith(t, &drMorphParent{}).Table("dr_morph_parents as mp").(*OrmBuilder)
		assert.Equal(t, "mp.author_id", qAlias.QualifyColumn("AuthorID"))

		qCustom := newRelQueryWith(t, &drMorphParent{}).Table("archived_morph_parents").(*OrmBuilder)
		assert.Equal(t, "archived_morph_parents.author_id", qCustom.QualifyColumn("AuthorID"))

		// WhereBelongsTo
		sqlBT, bindsBT, err := qAlias.clone().WhereBelongsTo(&drPlainChild{ID: 12}, "Author").(*OrmBuilder).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "dr_morph_parents" as "mp" where "mp"."author_id" in (?)`, sqlBT)
		assert.Equal(t, []any{uint(12)}, bindsBT)

		// WhereMorphedTo
		sqlMT, bindsMT, err := qAlias.clone().WhereMorphedTo("Imageable", &drPlainChild{ID: 34}).(*OrmBuilder).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "dr_morph_parents" as "mp" where (("mp"."imageable_type" = ? and "mp"."imageable_id" in (?)))`, sqlMT)
		assert.Equal(t, []any{"plain_child", uint(34)}, bindsMT)

		// WhereHas with Table("dr_conn_parents as cp")
		qHas := newRelQueryWith(t, &drConnParent{}).WithTrashed().Table("dr_conn_parents as cp").WhereHas("PlainItems").(*OrmBuilder)
		sqlHas, _, err := qHas.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "dr_conn_parents" as "cp" where exists (select * from "dr_plain_children" where "cp"."id" = "dr_plain_children"."parent_id")`, sqlHas)

		// Auto MorphTo WhereHas ("*") runs distinctMorphTypes against Table("archived_morph_parents as amp")
		qAutoMorph, rec := newRecordingRelQuery(t, &drMorphParent{})
		rec.returnRows(`from "archived_morph_parents"`, []string{"imageable_type"}, []driver.Value{"plain_child"})
		sqlAuto, bindsAuto, err := qAutoMorph.Table("archived_morph_parents as amp").WhereHas("Imageable").(*OrmBuilder).compileSelect()
		require.NoError(t, err)
		require.Len(t, rec.statements, 1)
		assert.Contains(t, rec.statements[0].sql, `select distinct "imageable_type" from "archived_morph_parents" as "amp"`)
		assert.Equal(t, `select * from "archived_morph_parents" as "amp" where (("amp"."imageable_type" = ? and exists (select * from "dr_plain_children" where "amp"."imageable_id" = "dr_plain_children"."id")))`, sqlAuto)
		assert.Equal(t, []any{"plain_child"}, bindsAuto)

		// Default self-referential WhereHas without Table() still aliases inner table with laravel_reserved_N
		qSelf := newRelQueryWith(t, &dwcNode{}).WithTrashed().WhereHas("Children").(*OrmBuilder)
		sqlSelf, _, err := qSelf.compileSelect()
		require.NoError(t, err)
		assert.Regexp(t, regexp.MustCompile(`^select \* from "nodes" where exists \(select \* from "nodes" as "laravel_reserved_\d+" where "nodes"\."id" = "laravel_reserved_\d+"\."parent_id" and "laravel_reserved_\d+"\."deleted_at" is null\)$`), sqlSelf)
	})
}

// ---------------------------------------------------------------------------
// H6: Nil-Callback Guard in (*OrmBuilder).When
// ---------------------------------------------------------------------------

func TestDeepReview_H6_WhenNilGuards(t *testing.T) {
	q := newRelQueryWith(t, &drPlainChild{})

	assert.Same(t, q, q.When(true, nil))
	assert.Same(t, q, q.When(false, nil, nil))
	assert.Same(t, q, q.When(true, func(contractsorm.EngineQuery) contractsorm.EngineQuery { return nil }))
	assert.Same(t, q, q.When(false, nil, func(contractsorm.EngineQuery) contractsorm.EngineQuery {
		var typedNil *OrmBuilder
		return typedNil
	}))
}

// ---------------------------------------------------------------------------
// H7: keyValues ([N]byte UUID & driver.Valuer), Find Limit(1), ToSql.Find scopes, emptyKeyValue
// ---------------------------------------------------------------------------

func TestDeepReview_H7_KeysFindScopesAndEmptyKeyValue(t *testing.T) {
	u1 := drUUID{1, 2, 3, 4}
	u2 := drUUID{5, 6, 7, 8}

	t.Run("WhereKey and Find handle [16]byte UUID arrays and sql.NullString Valuer keys as scalars and lists", func(t *testing.T) {
		qUUID := newRelQueryWith(t, &drUUIDModel{})
		sqlSingle, bindsSingle, err := qUUID.clone().WhereKey(u1).(*OrmBuilder).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "dr_uuid_models" where "dr_uuid_models"."id" = ?`, sqlSingle)
		assert.Equal(t, []any{u1}, bindsSingle)

		sqlList, bindsList, err := qUUID.clone().WhereKey([]drUUID{u1, u2}).(*OrmBuilder).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "dr_uuid_models" where "dr_uuid_models"."id" in (?, ?)`, sqlList)
		assert.Equal(t, []any{u1, u2}, bindsList)

		// Raw [16]byte without driver.Valuer is normalized to []byte for scalar and IN-list queries.
		raw1 := drRawUUID{9, 8, 7, 6}
		raw2 := drRawUUID{5, 4, 3, 2}
		qRawUUID := newRelQueryWith(t, &drRawUUIDModel{})
		sqlRawSingle, bindsRawSingle, err := qRawUUID.clone().WhereKey(raw1).(*OrmBuilder).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "dr_raw_uuid_models" where "dr_raw_uuid_models"."id" = ?`, sqlRawSingle)
		assert.Equal(t, []any{raw1[:]}, bindsRawSingle)

		sqlRawList, bindsRawList, err := qRawUUID.clone().WhereKey([]drRawUUID{raw1, raw2}).(*OrmBuilder).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "dr_raw_uuid_models" where "dr_raw_uuid_models"."id" in (?, ?)`, sqlRawList)
		assert.Equal(t, []any{raw1[:], raw2[:]}, bindsRawList)

		ns1 := sql.NullString{String: "k1", Valid: true}
		ns2 := sql.NullString{String: "k2", Valid: true}
		qNS := newRelQueryWith(t, &drNullStringKeyModel{})
		sqlNSSingle, bindsNSSingle, err := qNS.clone().WhereKey(ns1).(*OrmBuilder).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "dr_null_string_models" where "dr_null_string_models"."id" = ?`, sqlNSSingle)
		assert.Equal(t, []any{ns1}, bindsNSSingle)

		sqlNSList, bindsNSList, err := qNS.clone().WhereKey([]sql.NullString{ns1, ns2}).(*OrmBuilder).compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "dr_null_string_models" where "dr_null_string_models"."id" in (?, ?)`, sqlNSList)
		assert.Equal(t, []any{ns1, ns2}, bindsNSList)
	})

	t.Run("Find, FindFound, FindOrFail, and ToSql.Find omit Limit(1) for slice dests and apply scopes", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, &drConnParent{})
		q.SetExplicitConnection(true)
		q.ApplyScope("tenant", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sq.Where("name", "acme")
		})

		var single drConnParent
		var list []drConnParent

		// ToSql.Find applies mounted scopes + SoftDeletingScope, and only adds limit 1 for non-slice dest.
		assert.Equal(t,
			`select * from "dr_conn_parents" where "dr_conn_parents"."id" = ? and "dr_conn_parents"."deleted_at" is null and "name" = ? limit 1`,
			q.ToSql().Find(&single, 7),
		)
		assert.Equal(t,
			`select * from "dr_conn_parents" where "dr_conn_parents"."id" = ? and "dr_conn_parents"."deleted_at" is null and "name" = ?`,
			q.ToSql().Find(&list, 7),
		)

		// Runtime Find, FindFound, FindOrFail on slice dest do NOT add limit 1.
		rec.statements = nil
		require.NoError(t, q.clone().Find(&list, "id > 0"))
		require.Len(t, rec.statements, 1)
		assert.NotContains(t, rec.statements[0].sql, "limit 1")

		rec.statements = nil
		_, err := q.clone().FindFound(&list, "id > 0")
		require.NoError(t, err)
		require.Len(t, rec.statements, 1)
		assert.NotContains(t, rec.statements[0].sql, "limit 1")

		rec.statements = nil
		_ = q.clone().FindOrFail(&list, "id > 0")
		require.Len(t, rec.statements, 1)
		assert.NotContains(t, rec.statements[0].sql, "limit 1")
	})

	t.Run("emptyKeyValue recognizes zero []byte, zero [16]byte UUID, and zero struct PKs in Fresh", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, nil)

		var outUUID drUUIDModel
		found, err := q.clone().FreshFound(&drUUIDModel{}, &outUUID)
		require.NoError(t, err)
		assert.False(t, found)

		var outBytes drBytesModel
		found, err = q.clone().FreshFound(&drBytesModel{ID: []byte{}}, &outBytes)
		require.NoError(t, err)
		assert.False(t, found)

		var outNS drNullStringKeyModel
		found, err = q.clone().FreshFound(&drNullStringKeyModel{}, &outNS)
		require.NoError(t, err)
		assert.False(t, found)
		assert.Empty(t, rec.statements, "zero binary/array/struct keys must short-circuit as unstored")

		// Non-zero UUID executes SELECT with limit 1
		found, err = q.clone().FreshFound(&drUUIDModel{ID: u1}, &outUUID)
		require.NoError(t, err)
		assert.False(t, found)
		assert.Len(t, rec.statements, 1)
		assert.Contains(t, rec.statements[0].sql, `select * from "dr_uuid_models" where "id" = ? limit 1`)
	})
}
