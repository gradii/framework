package gorm

import (
	"context"
	"database/sql/driver"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/errors"
)

func TestEloquentBuilderPort_GetSetQueryAndToBase(t *testing.T) {
	q := newRelQueryWith(t, &softDeleteUser{}).
		Where("name", "alice").
		ApplyScope("active", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sq.Where("email", "alice@example.com")
		}).(*OrmBuilder)

	origQuery := q.GetQuery()
	require.NotNil(t, origQuery)

	base := q.ToBase()
	require.NotNil(t, base)
	assert.NotSame(t, origQuery, base, "ToBase must return an isolated base builder")

	sqlStr, bindings := base.ToSelectSQL()
	assert.Equal(t, `select * from "soft_users" where "name" = ? and "soft_users"."deleted_at" is null and "email" = ?`, sqlStr)
	assert.Equal(t, []any{"alice", "alice@example.com"}, bindings)

	// Receiver remains unmutated after ToBase.
	assert.False(t, q.scopesApplied)
	assert.Len(t, origQuery.State().Wheres, 1)
	assert.Nil(t, origQuery.State().From)

	replacement := querybuilder.NewBuilder(q.queryGrammar, q.components.Processor)
	replacement.From("custom_users", "").Where("id", 99)
	assert.Same(t, q, q.SetQuery(replacement))
	assert.Same(t, replacement, q.GetQuery())
}

func TestEloquentBuilderPort_GetAndSetModel(t *testing.T) {
	q := newRelQuery(t)
	assert.Nil(t, q.GetModel())

	user := &relUser{ID: 42, Name: "bob"}
	assert.Same(t, q, q.SetModel(user))
	assert.Same(t, user, q.GetModel())
}

func TestEloquentBuilderPort_EagerLoadsAccessors(t *testing.T) {
	q := newRelQueryWith(t, &relUser{}).With("Books").With("Roles").(*OrmBuilder)

	loads := q.GetEagerLoads()
	require.Len(t, loads, 2)
	assert.Equal(t, "Books", loads[0].Relation)
	assert.Equal(t, "Roles", loads[1].Relation)

	// Mutating the returned slice does not mutate the builder's internal slice.
	loads[0].Relation = "Mutated"
	assert.Equal(t, "Books", q.GetEagerLoads()[0].Relation)

	custom := []eagerLoadEntry{{Relation: "Profile"}}
	assert.Same(t, q, q.SetEagerLoads(custom))
	custom[0].Relation = "ChangedAfterSet"
	require.Len(t, q.GetEagerLoads(), 1)
	assert.Equal(t, "Profile", q.GetEagerLoads()[0].Relation)

	cleared := q.WithoutEagerLoads().(*OrmBuilder)
	assert.Empty(t, cleared.GetEagerLoads())
}

func TestEloquentBuilderPort_RemovedScopes(t *testing.T) {
	q := newRelQueryWith(t, &softDeleteUser{}).
		ApplyScope("tenant", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sq.Where("tenant_id", 1)
		}).
		ApplyScope("published", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sq.Where("published", true)
		}).
		RemoveScope("tenant").
		WithTrashed().(*OrmBuilder)

	removed := q.RemovedScopes()
	assert.ElementsMatch(t, []string{"tenant", contractsorm.SoftDeletingScope}, removed)

	allRemoved := q.Clone().(*OrmBuilder).RemoveAllScopes().(*OrmBuilder)
	assert.ElementsMatch(t, []string{"tenant", "published", contractsorm.SoftDeletingScope, contractsorm.SoftDeletableHasManyThrough}, allRemoved.RemovedScopes())
}

func TestEloquentBuilderPort_AfterQueryCallbacks(t *testing.T) {
	t.Run("invoked on Get and isolated across clones", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, &relUser{})
		rec.returnRows(`from "rel_users"`, []string{"id", "name"},
			[]driver.Value{int64(1), "alice"},
			[]driver.Value{int64(2), "bob"},
		)

		var hookOrder []string
		q.AfterQuery(func(dest any) error {
			users, ok := dest.(*[]relUser)
			require.True(t, ok)
			for i := range *users {
				(*users)[i].Name += "_1"
			}
			hookOrder = append(hookOrder, "first")
			return nil
		})

		cloned := q.Clone().(*OrmBuilder)
		cloned.AfterQuery(func(_ any) error {
			hookOrder = append(hookOrder, "cloned_only")
			return nil
		})

		var got []relUser
		require.NoError(t, q.Get(&got))
		require.Len(t, got, 2)
		assert.Equal(t, "alice_1", got[0].Name)
		assert.Equal(t, "bob_1", got[1].Name)
		assert.Equal(t, []string{"first"}, hookOrder, "clone's AfterQuery must not leak back onto original")
	})

	t.Run("propagates callback error", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, &relUser{})
		rec.returnRows(`from "rel_users"`, []string{"id", "name"}, []driver.Value{int64(1), "alice"})

		q.AfterQuery(func(_ any) error {
			return errors.OrmQueryConditionRequired
		})

		var got []relUser
		err := q.Get(&got)
		assert.ErrorIs(t, err, errors.OrmQueryConditionRequired)
	})
}

func TestEloquentBuilderPort_OnClone(t *testing.T) {
	q := newRelQueryWith(t, &relUser{})
	cloneCount := 0
	q.OnClone(func(cloned contractsorm.EngineQuery) {
		cloneCount++
		cloned.Where("cloned_gen", cloneCount)
	})

	c1 := q.Clone().(*OrmBuilder)
	assert.Equal(t, 1, cloneCount)
	assert.Empty(t, q.GetQuery().State().Wheres, "original builder must remain untouched")

	sql1, bindings1, err := c1.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, `select * from "rel_users" where "cloned_gen" = ?`, sql1)
	assert.Equal(t, []any{1}, bindings1)

	c2 := c1.Clone().(*OrmBuilder)
	assert.Equal(t, 2, cloneCount)
	sql2, bindings2, err := c2.compileSelect()
	require.NoError(t, err)
	assert.Equal(t, `select * from "rel_users" where "cloned_gen" = ? and "cloned_gen" = ?`, sql2)
	assert.Equal(t, []any{1, 2}, bindings2)
}

func TestEloquentBuilderPort_OnDelete(t *testing.T) {
	q, _ := newRecordingRelQuery(t, &relUser{})

	var capturedSQL string
	var capturedBindings []any
	q.OnDelete(func(delQuery contractsorm.EngineQuery) (*contractsdb.Result, error) {
		ob := delQuery.(*OrmBuilder)
		sqlStr, bindings, err := ob.compileSelect()
		if err != nil {
			return nil, err
		}
		capturedSQL = sqlStr
		capturedBindings = bindings
		return &contractsdb.Result{RowsAffected: 7}, nil
	})

	res, err := q.Delete(&relUser{ID: 42})
	require.NoError(t, err)
	assert.Equal(t, int64(7), res.RowsAffected)
	assert.Equal(t, `select * from "rel_users" where "id" = ?`, capturedSQL)
	assert.Equal(t, []any{uint(42)}, capturedBindings)
}

func TestEloquentBuilderPort_LocksEnableUseWritePdo(t *testing.T) {
	base := newRelQueryWith(t, &relUser{})
	assert.False(t, base.GetQuery().State().UseWritePdo)

	forUpdate := base.Clone().LockForUpdate().(*OrmBuilder)
	assert.True(t, forUpdate.GetQuery().State().UseWritePdo)

	shared := base.Clone().SharedLock().(*OrmBuilder)
	assert.True(t, shared.GetQuery().State().UseWritePdo)
}

type ebpLookupSource struct {
	Name string `gorm:"column:name"`
}

type ebpRichDest struct {
	ID       uint    `gorm:"column:id;primaryKey"`
	Age      int     `gorm:"column:age"`
	Extra    string  `gorm:"column:extra"`
	Name     string  `gorm:"column:name"`
	Nickname *string `gorm:"column:nickname"`
	Token    []byte  `gorm:"column:token"`
}

func (ebpRichDest) TableName() string { return "ebp_rich_dests" }

type ebpBadTypeSource struct {
	Age string `gorm:"column:age"`
}

type ebpHasOneParent struct {
	ID      uint            `gorm:"column:id;primaryKey"`
	Profile *ebpHasOneChild `gorm:"-"`
	Latest  *ebpHasOneChild `gorm:"-"`
}

func (ebpHasOneParent) TableName() string { return "ebp_parents" }

func (ebpHasOneParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Profile": contractsorm.HasOne{
			Related:    &ebpHasOneChild{},
			ForeignKey: "parent_id",
			LocalKey:   "id",
		},
		"Latest": contractsorm.HasOne{
			Related:    &ebpHasOneChild{},
			ForeignKey: "parent_id",
			LocalKey:   "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.(*OrmBuilder).Clone().LatestOfMany()
			},
		},
	}
}

type ebpHasOneChild struct {
	ID       uint `gorm:"column:id;primaryKey"`
	ParentID uint `gorm:"column:parent_id"`
	Featured bool `gorm:"column:featured"`
	Status   int  `gorm:"column:status"`
}

func (ebpHasOneChild) TableName() string { return "ebp_children" }

func TestEloquentBuilderPort_FirstOrNewAssignFindConditionRegressions(t *testing.T) {
	t.Run("cross-struct find with fewer fields and different layout does not panic or misindex", func(t *testing.T) {
		q, _ := newRecordingRelQuery(t, nil)
		var dest ebpRichDest
		require.NotPanics(t, func() {
			err := q.FirstOrNew(&dest, ebpLookupSource{Name: "alice"}, map[string]any{"age": 30})
			require.NoError(t, err)
		})
		assert.Equal(t, "alice", dest.Name)
		assert.Equal(t, 30, dest.Age)
		assert.Empty(t, dest.Extra)
	})

	t.Run("explicit nil and byte slice in lookup map override pending attributes", func(t *testing.T) {
		q, _ := newRecordingRelQuery(t, &ebpRichDest{})
		q.WithAttributes(map[string]any{"nickname": "guest", "age": 18})

		var dest ebpRichDest
		err := q.FirstOrNew(&dest, map[string]any{
			"name":     "bob",
			"nickname": nil,
			"token":    []byte{0xde, 0xad, 0xbe, 0xef},
		})
		require.NoError(t, err)
		assert.Equal(t, "bob", dest.Name)
		assert.Equal(t, 18, dest.Age)
		assert.Nil(t, dest.Nickname, "explicit nil in lookup attributes must clear pending attribute")
		assert.Equal(t, []byte{0xde, 0xad, 0xbe, 0xef}, dest.Token, "[]byte lookup value must be assigned")
	})

	t.Run("incompatible field type in struct find surfaces conversion error", func(t *testing.T) {
		q, _ := newRecordingRelQuery(t, nil)
		var dest ebpRichDest
		err := q.FirstOrNew(&dest, ebpBadTypeSource{Age: "not_an_int"})
		assert.ErrorIs(t, err, errors.OrmFieldTypeMismatch)
	})
}

func TestEloquentBuilderPort_CallScopeWithContextAndOnCloneSafety(t *testing.T) {
	type ctxKey struct{}
	t.Run("scope returning WithContext derivative groups at originalWhereCount and leaves no leaked tracker", func(t *testing.T) {
		ctx := context.WithValue(context.Background(), ctxKey{}, "v")
		q := newRelQueryWith(t, &relUser{}).
			Where("a", 1).
			OrWhere("b", 2).
			Scopes(func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sq.(*OrmBuilder).WithContext(ctx).Where("c", 3)
			}).(*OrmBuilder)

		assert.Empty(t, q.onCloneCallbacks, "temporary scope tracker must not leak onto WithContext derivative")
		sqlStr, bindings, err := q.compileSelect()
		require.NoError(t, err)
		assert.Equal(t, `select * from "rel_users" where ("a" = ? or "b" = ?) and "c" = ?`, sqlStr)
		assert.Equal(t, []any{1, 2, 3}, bindings)
	})

	t.Run("scope registering OnClone preserves user callback and isolates shallow copies", func(t *testing.T) {
		base := newRelQueryWith(t, nil)
		baseCalled := 0
		base.OnClone(func(contractsorm.EngineQuery) { baseCalled++ })

		shallow := base.forTarget(&relUser{})
		scopeCloneCalled := 0
		scoped := shallow.Scopes(func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sq.(*OrmBuilder).OnClone(func(contractsorm.EngineQuery) { scopeCloneCalled++ }).Where("x", 1)
		}).(*OrmBuilder)

		assert.Len(t, base.onCloneCallbacks, 1, "shallow copy Scopes must not mutate base onCloneCallbacks")
		assert.Len(t, scoped.onCloneCallbacks, 2, "user OnClone registered inside scope must survive")

		_ = scoped.Clone()
		assert.Equal(t, 1, baseCalled)
		assert.Equal(t, 1, scopeCloneCalled)
	})
}

func TestEloquentBuilderPort_OnDeleteDecoupledFromTrashedAndSafeInCallback(t *testing.T) {
	q, rec := newRecordingRelQuery(t, &softDeleteUser{})
	rec.returnRows(`select count(*)`, []string{"aggregate"}, []driver.Value{int64(3)})

	var (
		interceptCalls int
		selectSQL      string
		selectBindings []any
	)
	q.OnDelete(func(delQuery contractsorm.EngineQuery) (*contractsdb.Result, error) {
		interceptCalls++
		ob := delQuery.(*OrmBuilder)
		_, err := ob.Count()
		if err != nil {
			return nil, err
		}
		selectSQL, selectBindings, err = ob.compileSelect()
		if err != nil {
			return nil, err
		}
		return &contractsdb.Result{RowsAffected: 1}, nil
	})

	// Dual-key Model(&u1).Delete(&u2) with Count() + compileSelect() inside callback.
	res, err := q.Clone().(*OrmBuilder).SetModel(&softDeleteUser{ID: 10}).Delete(&softDeleteUser{ID: 20})
	require.NoError(t, err)
	assert.Equal(t, 1, interceptCalls)
	assert.Equal(t, int64(1), res.RowsAffected)
	assert.Equal(t, `select * from "soft_users" where "id" = ? and "id" = ? and "soft_users"."deleted_at" is null`, selectSQL)
	assert.Equal(t, []any{uint(20), uint(10)}, selectBindings)

	// Trashed modifiers and SoftDeletingScope remounts must never clobber user OnDelete.
	trashed := q.Clone().WithTrashed().OnlyTrashed().WithoutTrashed().(*OrmBuilder)
	res2, err := trashed.Delete(&softDeleteUser{ID: 30})
	require.NoError(t, err)
	assert.Equal(t, 2, interceptCalls)
	assert.Equal(t, int64(1), res2.RowsAffected)
}

func TestEloquentBuilderPort_EagerHasOneConstraintPrecedesCallback(t *testing.T) {
	t.Run("plain HasOne With callback OrWhere plus Scopes groups with leading eager WhereIn", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, &ebpHasOneParent{})
		rec.returnRows(`from "ebp_parents"`, []string{"id"}, []driver.Value{int64(1)}, []driver.Value{int64(2)})

		var parents []ebpHasOneParent
		err := q.With("Profile", func(cq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return cq.OrWhere("featured", true).Scopes(func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sq.Where("status", 1)
			})
		}).Get(&parents)
		require.NoError(t, err)
		require.GreaterOrEqual(t, rec.count(), 2)
		assert.Equal(t,
			`select * from "ebp_children" where ("ebp_children"."parent_id" in (?, ?) or "featured" = ?) and "status" = ?`,
			rec.at(t, 1).sql,
		)
	})

	t.Run("OfMany OnQuery returning cloned builder still places eager IN inside aggregate subquery", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, &ebpHasOneParent{})
		rec.returnRows(`from "ebp_parents"`, []string{"id"}, []driver.Value{int64(1)}, []driver.Value{int64(2)})

		var parents []ebpHasOneParent
		err := q.With("Latest").Get(&parents)
		require.NoError(t, err)
		require.GreaterOrEqual(t, rec.count(), 2)
		assert.Equal(t,
			`select "ebp_children".* from "ebp_children" inner join (select MAX("ebp_children"."id") as "id_aggregate", "ebp_children"."parent_id" from "ebp_children" where "ebp_children"."parent_id" in (1, 2) group by "ebp_children"."parent_id") as "latest" on "latest"."id_aggregate" = "ebp_children"."id" and "latest"."parent_id" = "ebp_children"."parent_id"`,
			rec.at(t, 1).sql,
		)
	})
}

func TestEloquentBuilderPort_RawSQLAggregatesAndPaginationCount(t *testing.T) {
	q, rec := newRecordingRelQuery(t, &relUser{})
	rec.returnRows(`as "temp_table"`, []string{"aggregate"}, []driver.Value{int64(5)})
	rec.returnRows(`as "aggregate_table"`, []string{"aggregate"}, []driver.Value{int64(2)})
	rec.returnRows(`SELECT id, name FROM rel_users`, []string{"id", "name"},
		[]driver.Value{int64(1), "alice"},
		[]driver.Value{int64(2), "bob"},
	)

	raw := q.Raw("SELECT id, name FROM rel_users WHERE active = ?;", true).(*OrmBuilder)

	cnt, err := raw.Count()
	require.NoError(t, err)
	assert.Equal(t, int64(5), cnt)
	assert.Equal(t, `select count(*) as aggregate from (SELECT id, name FROM rel_users WHERE active = ?) as "temp_table"`, rec.at(t, 0).sql)
	assert.Equal(t, driverBindings([]any{true}), rec.at(t, 0).args)

	var users []relUser
	var total int64
	require.NoError(t, raw.Paginate(1, 10, &users, &total))
	assert.Equal(t, int64(2), total)
	assert.Len(t, users, 2)
	assert.Equal(t, `select count(*) as aggregate from (SELECT id, name FROM rel_users WHERE active = ?) as "aggregate_table"`, rec.at(t, 1).sql)
}

type ebpMorphLogo struct {
	ID           uint   `gorm:"column:id;primaryKey"`
	LogoableID   uint   `gorm:"column:logoable_id"`
	LogoableType string `gorm:"column:logoable_type"`
	Featured     bool   `gorm:"column:featured"`
	Status       int    `gorm:"column:status"`
}

func (ebpMorphLogo) TableName() string { return "ebp_morph_logos" }

type ebpThroughMid struct {
	ID       uint `gorm:"column:id;primaryKey"`
	ParentID uint `gorm:"column:parent_id"`
}

func (ebpThroughMid) TableName() string { return "ebp_through_mids" }

type ebpThroughLeaf struct {
	ID       uint `gorm:"column:id;primaryKey"`
	MidID    uint `gorm:"column:mid_id"`
	Featured bool `gorm:"column:featured"`
	Status   int  `gorm:"column:status"`
}

func (ebpThroughLeaf) TableName() string { return "ebp_through_leaves" }

type ebpFullParent struct {
	ID                uint            `gorm:"column:id;primaryKey"`
	Name              string          `gorm:"column:name"`
	Logo              *ebpMorphLogo   `gorm:"-"`
	LatestLogo        *ebpMorphLogo   `gorm:"-"`
	FirstLeaf         *ebpThroughLeaf `gorm:"-"`
	LatestThroughLeaf *ebpThroughLeaf `gorm:"-"`
	InvChildren       []*ebpInvChild  `gorm:"-"`
}

func (ebpFullParent) TableName() string { return "ebp_full_parents" }

func (ebpFullParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Logo": contractsorm.MorphOne{
			Related: &ebpMorphLogo{},
			Name:    "logoable",
		},
		"LatestLogo": contractsorm.MorphOne{
			Related: &ebpMorphLogo{},
			Name:    "logoable",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.(*OrmBuilder).Clone().LatestOfMany()
			},
		},
		"FirstLeaf": contractsorm.HasOneThrough{
			Related:        &ebpThroughLeaf{},
			Through:        &ebpThroughMid{},
			FirstKey:       "parent_id",
			SecondKey:      "mid_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
		},
		"LatestThroughLeaf": contractsorm.HasOneThrough{
			Related:        &ebpThroughLeaf{},
			Through:        &ebpThroughMid{},
			FirstKey:       "parent_id",
			SecondKey:      "mid_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
			OnQuery: func(q contractsorm.EngineQuery) contractsorm.EngineQuery {
				return q.(*OrmBuilder).Clone().LatestOfMany()
			},
		},
		"InvChildren": contractsorm.HasMany{
			Related:    &ebpInvChild{},
			ForeignKey: "parent_id",
			LocalKey:   "id",
			Inverse:    "Parent",
		},
	}
}

type ebpInvChild struct {
	ID       uint           `gorm:"column:id;primaryKey"`
	ParentID uint           `gorm:"column:parent_id"`
	Tag      string         `gorm:"column:tag"`
	Parent   *ebpFullParent `gorm:"-"`
}

func (ebpInvChild) TableName() string { return "ebp_inv_children" }

func (ebpInvChild) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Parent": contractsorm.BelongsTo{
			Related:    &ebpFullParent{},
			ForeignKey: "parent_id",
			OwnerKey:   "id",
		},
	}
}

func TestEloquentBuilderPort_EagerMorphOneAndHasOneThroughCallbackGrouping(t *testing.T) {
	t.Run("plain MorphOne With callback OrWhere plus Scopes groups with leading IN and morph_type", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, &ebpFullParent{})
		rec.returnRows(`from "ebp_full_parents"`, []string{"id"}, []driver.Value{int64(1)}, []driver.Value{int64(2)})

		var parents []ebpFullParent
		err := q.With("Logo", func(cq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return cq.OrWhere("featured", true).Scopes(func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sq.Where("status", 1)
			})
		}).Get(&parents)
		require.NoError(t, err)
		require.GreaterOrEqual(t, rec.count(), 2)
		assert.Equal(t,
			`select * from "ebp_morph_logos" where ("ebp_morph_logos"."logoable_id" in (?, ?) and "ebp_morph_logos"."logoable_type" = ? or "featured" = ?) and "status" = ?`,
			rec.at(t, 1).sql,
		)
		assert.Equal(t, driverBindings([]any{uint(1), uint(2), "ebp_full_parents", true, 1}), rec.at(t, 1).args)
	})

	t.Run("OfMany MorphOne OnQuery returning cloned builder places IN and morph_type inside aggregate", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, &ebpFullParent{})
		rec.returnRows(`from "ebp_full_parents"`, []string{"id"}, []driver.Value{int64(1)}, []driver.Value{int64(2)})

		var parents []ebpFullParent
		require.NoError(t, q.With("LatestLogo").Get(&parents))
		require.GreaterOrEqual(t, rec.count(), 2)
		assert.Equal(t,
			`select "ebp_morph_logos".* from "ebp_morph_logos" inner join (select MAX("ebp_morph_logos"."id") as "id_aggregate", "ebp_morph_logos"."logoable_id", "ebp_morph_logos"."logoable_type" from "ebp_morph_logos" where "ebp_morph_logos"."logoable_id" in (1, 2) and "ebp_morph_logos"."logoable_type" = ? group by "ebp_morph_logos"."logoable_id", "ebp_morph_logos"."logoable_type") as "latest_logo" on "latest_logo"."id_aggregate" = "ebp_morph_logos"."id" and "latest_logo"."logoable_type" = "ebp_morph_logos"."logoable_type" and "latest_logo"."logoable_id" = "ebp_morph_logos"."logoable_id"`,
			rec.at(t, 1).sql,
		)
	})

	t.Run("plain HasOneThrough With callback OrWhere plus Scopes groups with leading through IN", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, &ebpFullParent{})
		rec.returnRows(`from "ebp_full_parents"`, []string{"id"}, []driver.Value{int64(1)}, []driver.Value{int64(2)})

		var parents []ebpFullParent
		err := q.With("FirstLeaf", func(cq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return cq.OrWhere("featured", true).Scopes(func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sq.Where("status", 1)
			})
		}).Get(&parents)
		require.NoError(t, err)
		require.GreaterOrEqual(t, rec.count(), 2)
		assert.Equal(t,
			`select "ebp_through_leaves".*, "ebp_through_mids"."parent_id" as "laravel_through_key" from "ebp_through_leaves" inner join "ebp_through_mids" on "ebp_through_mids"."id" = "ebp_through_leaves"."mid_id" where ("ebp_through_mids"."parent_id" in (?, ?) or "featured" = ?) and "status" = ?`,
			rec.at(t, 1).sql,
		)
	})

	t.Run("OfMany HasOneThrough OnQuery returning cloned builder places through IN inside aggregate", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, &ebpFullParent{})
		rec.returnRows(`from "ebp_full_parents"`, []string{"id"}, []driver.Value{int64(1)}, []driver.Value{int64(2)})

		var parents []ebpFullParent
		require.NoError(t, q.With("LatestThroughLeaf").Get(&parents))
		require.GreaterOrEqual(t, rec.count(), 2)
		assert.Equal(t,
			`select "ebp_through_leaves".*, "ebp_through_mids"."parent_id" as "laravel_through_key" from "ebp_through_leaves" inner join "ebp_through_mids" on "ebp_through_mids"."id" = "ebp_through_leaves"."mid_id" inner join (select MAX("ebp_through_leaves"."id") as "id_aggregate", "ebp_through_mids"."parent_id" from "ebp_through_leaves" inner join "ebp_through_mids" on "ebp_through_mids"."id" = "ebp_through_leaves"."mid_id" where "ebp_through_mids"."parent_id" in (1, 2) group by "ebp_through_mids"."parent_id") as "latest_through_leaf" on "latest_through_leaf"."id_aggregate" = "ebp_through_leaves"."id" and "latest_through_leaf"."parent_id" = "ebp_through_mids"."parent_id"`,
			rec.at(t, 1).sql,
		)
	})
}

func TestEloquentBuilderPort_AfterQueryAllReadTerminalsAndEmptySlice(t *testing.T) {
	t.Run("Get empty slice invokes AfterQuery while First miss does not", func(t *testing.T) {
		q, _ := newRecordingRelQuery(t, &relUser{})
		getCalls := 0
		q.AfterQuery(func(dest any) error {
			getCalls++
			users, ok := dest.(*[]relUser)
			require.True(t, ok)
			assert.Empty(t, *users)
			return nil
		})

		var empty []relUser
		require.NoError(t, q.Clone().Get(&empty))
		assert.Equal(t, 1, getCalls, "Builder::get() runs applyAfterQueryCallbacks even on empty collection")

		firstQ, _ := newRecordingRelQuery(t, &relUser{})
		firstCalls := 0
		firstQ.AfterQuery(func(any) error {
			firstCalls++
			return nil
		})
		var miss relUser
		require.NoError(t, firstQ.First(&miss))
		assert.Zero(t, firstCalls, "First on 0 rows must not invoke AfterQuery on unfound struct")
	})

	t.Run("First found, Get with columns, FindMany, FindOr, FindOrFail, Sole, CursorPaginate", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, &relUser{})
		rec.returnRows(`from "rel_users"`, []string{"id", "name"}, []driver.Value{int64(7), "taylor"})

		q.AfterQuery(func(dest any) error {
			switch v := dest.(type) {
			case *relUser:
				v.Name += "_aq"
			case *[]relUser:
				for i := range *v {
					(*v)[i].Name += "_aq"
				}
			}
			return nil
		})

		var uFirst relUser
		require.NoError(t, q.Clone().First(&uFirst))
		assert.Equal(t, "taylor_aq", uFirst.Name)

		var uCols []relUser
		require.NoError(t, q.Clone().Get(&uCols, "id", "name"))
		require.Len(t, uCols, 1)
		assert.Equal(t, "taylor_aq", uCols[0].Name)

		var uMany []relUser
		require.NoError(t, q.Clone().FindMany(&uMany, []any{uint(7)}))
		require.Len(t, uMany, 1)
		assert.Equal(t, "taylor_aq", uMany[0].Name)

		var uFindOr relUser
		require.NoError(t, q.Clone().FindOr(&uFindOr, uint(7), func() error { return nil }))
		assert.Equal(t, "taylor_aq", uFindOr.Name)

		var uFindOrFail relUser
		require.NoError(t, q.Clone().FindOrFail(&uFindOrFail, uint(7)))
		assert.Equal(t, "taylor_aq", uFindOrFail.Name)

		var uSole relUser
		require.NoError(t, q.Clone().Sole(&uSole))
		assert.Equal(t, "taylor_aq", uSole.Name)

		var uCursor []relUser
		_, err := q.Clone().OrderBy("id").CursorPaginate(10, "", &uCursor)
		require.NoError(t, err)
		require.Len(t, uCursor, 1)
		assert.Equal(t, "taylor_aq", uCursor[0].Name)
	})

	t.Run("ApplyScope dynamically registering AfterQuery and coexistence with WithoutChaperone", func(t *testing.T) {
		q, rec := newRecordingRelQuery(t, &ebpFullParent{})
		rec.returnRows(`from "ebp_inv_children"`, []string{"id", "parent_id", "tag"},
			[]driver.Value{int64(11), int64(5), "raw"},
		)

		parent := &ebpFullParent{ID: 5, Name: "owner"}
		rel := q.Related(parent, "InvChildren").(contractsorm.HasManyRelation).WithoutChaperone()
		ob, ok := ormBuilderOf(rel)
		require.True(t, ok)

		ob.ApplyScope("stamp", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			sq.(*OrmBuilder).AfterQuery(func(dest any) error {
				rows, ok := dest.(*[]ebpInvChild)
				require.True(t, ok)
				for i := range *rows {
					(*rows)[i].Tag += "_scoped"
				}
				return nil
			})
			return sq
		})

		var children []ebpInvChild
		require.NoError(t, rel.Get(&children))
		require.Len(t, children, 1)
		assert.Nil(t, children[0].Parent, "WithoutChaperone must suppress inverse write-back")
		assert.Equal(t, "raw_scoped", children[0].Tag, "user/scope AfterQuery must still run")
	})
}

func TestEloquentBuilderPort_EdgeBranches(t *testing.T) {
	t.Run("assignFindCondition two-element pair handles value, nil, byte slice, and skips raw/expression", func(t *testing.T) {
		q, _ := newRecordingRelQuery(t, &ebpRichDest{})
		q.WithAttributes(map[string]any{"nickname": "guest"})

		var d1 ebpRichDest
		require.NoError(t, q.Clone().FirstOrNew(&d1, []any{"nickname", nil}))
		assert.Nil(t, d1.Nickname)

		var d2 ebpRichDest
		require.NoError(t, q.Clone().FirstOrNew(&d2, []any{"token", []byte{1, 2, 3}}))
		assert.Equal(t, []byte{1, 2, 3}, d2.Token)

		var d3 ebpRichDest
		require.NoError(t, q.Clone().FirstOrNew(&d3, []any{"name = ?", "ignored"}))
		assert.Empty(t, d3.Name)

		var d4 ebpRichDest
		require.NoError(t, q.Clone().FirstOrNew(&d4, []any{"name", querybuilder.Raw("'expr'")}))
		assert.Empty(t, d4.Name)
	})

	t.Run("OnClone passes exact cloned pointer and WithContext does not trigger user OnClone", func(t *testing.T) {
		q := newRelQueryWith(t, &relUser{})
		called := 0
		var seenClone contractsorm.EngineQuery
		q.OnClone(func(c contractsorm.EngineQuery) {
			called++
			seenClone = c
		})

		cloned := q.Clone()
		assert.Equal(t, 1, called)
		assert.Same(t, cloned, seenClone)

		assert.Equal(t, `select * from "rel_users"`, q.ToSql().Get(&[]relUser{}))
		assert.Equal(t, `select * from "rel_users"`, cloned.ToSql().Get(&[]relUser{}))
		assert.Equal(t, 1, called, "ToSql preview must not fire user OnClone callbacks")

		_ = q.WithContext(context.Background())
		_ = q.Scopes(func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sq.(*OrmBuilder).WithContext(context.Background()).Where("name", "x")
		})
		assert.Equal(t, 1, called, "WithContext and internal callScope COW must not fire user OnClone callbacks")
	})

	t.Run("WithAggregate leaves outer Columns untouched when callback compilation fails", func(t *testing.T) {
		q := newRelQueryWith(t, &relUser{})
		got := q.WithCount(contractsorm.RelationCount{
			Name: "Books",
			Callback: func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sq.WhereIn("id", nil)
			},
		}).(*OrmBuilder)

		assert.ErrorIs(t, got.err(), errors.QueryNilValueListNotAllowed)
		assert.Empty(t, got.GetQuery().State().Columns, "outer Columns must stay empty when WithCount fails")

		q2 := newRelQueryWith(t, &relUser{})
		got2 := q2.WithMax("Books", "id", func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sq.WhereIn("id", nil)
		}).(*OrmBuilder)

		assert.ErrorIs(t, got2.err(), errors.QueryNilValueListNotAllowed)
		assert.Empty(t, got2.GetQuery().State().Columns, "outer Columns must stay empty when WithMax fails")
	})
}
