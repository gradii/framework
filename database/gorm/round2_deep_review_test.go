package gorm

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/hex"
	"io"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedriver "github.com/gradii/framework/database/driver"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/database/query/core"
	"github.com/gradii/framework/errors"
)

// ---------------------------------------------------------------------------
// Recording SQL transport supporting Begin / Commit / Rollback & error hooks
// ---------------------------------------------------------------------------

type r2TxRecord struct {
	begun      int
	committed  int
	rolledBack int
}

type r2RecordedStmt struct {
	sql  string
	args []any
}

type r2ConnRecorder struct {
	tx         r2TxRecord
	statements []r2RecordedStmt
	failExec   func(sql string) error
	queryRows  func(sql string, args []any) ([]string, [][]driver.Value)
}

func (r *r2ConnRecorder) reset() {
	r.tx = r2TxRecord{}
	r.statements = nil
}

type r2TxHandle struct {
	rec *r2ConnRecorder
}

func (tx *r2TxHandle) Commit() error {
	tx.rec.tx.committed++
	return nil
}

func (tx *r2TxHandle) Rollback() error {
	tx.rec.tx.rolledBack++
	return nil
}

type r2DriverConn struct {
	rec *r2ConnRecorder
}

func (c *r2DriverConn) Prepare(string) (driver.Stmt, error) { return nil, driver.ErrSkip }
func (c *r2DriverConn) Close() error                        { return nil }
func (c *r2DriverConn) Begin() (driver.Tx, error) {
	c.rec.tx.begun++
	return &r2TxHandle{rec: c.rec}, nil
}

func (c *r2DriverConn) BeginTx(_ context.Context, _ driver.TxOptions) (driver.Tx, error) {
	c.rec.tx.begun++
	return &r2TxHandle{rec: c.rec}, nil
}

type r2ExecResult struct{}

func (r2ExecResult) LastInsertId() (int64, error) { return 1, nil }
func (r2ExecResult) RowsAffected() (int64, error) { return 1, nil }

func (c *r2DriverConn) ExecContext(_ context.Context, query string, named []driver.NamedValue) (driver.Result, error) {
	args := make([]any, len(named))
	for i, nv := range named {
		args[i] = nv.Value
	}
	c.rec.statements = append(c.rec.statements, r2RecordedStmt{sql: query, args: args})
	if c.rec.failExec != nil {
		if err := c.rec.failExec(query); err != nil {
			return nil, err
		}
	}
	return r2ExecResult{}, nil
}

func (c *r2DriverConn) QueryContext(_ context.Context, query string, named []driver.NamedValue) (driver.Rows, error) {
	args := make([]any, len(named))
	for i, nv := range named {
		args[i] = nv.Value
	}
	c.rec.statements = append(c.rec.statements, r2RecordedStmt{sql: query, args: args})
	if c.rec.queryRows != nil {
		if cols, data := c.rec.queryRows(query, args); len(cols) > 0 {
			return &r2SliceRows{cols: cols, rows: data}, nil
		}
	}
	return &r2SliceRows{cols: []string{"id"}}, nil
}

type r2SliceRows struct {
	cols []string
	rows [][]driver.Value
	idx  int
}

func (r *r2SliceRows) Columns() []string { return r.cols }
func (r *r2SliceRows) Close() error      { return nil }
func (r *r2SliceRows) Next(dest []driver.Value) error {
	if r.idx >= len(r.rows) {
		return io.EOF
	}
	copy(dest, r.rows[r.idx])
	r.idx++
	return nil
}

type r2Connector struct {
	rec *r2ConnRecorder
}

func (c r2Connector) Connect(context.Context) (driver.Conn, error) {
	return &r2DriverConn{rec: c.rec}, nil
}
func (c r2Connector) Driver() driver.Driver { return nil }

type r2TestGrammar struct {
	*querybuilder.BaseGrammar
}

func (g *r2TestGrammar) CompileInsertOrIgnore(b core.Query, values []map[string]any) string {
	return "insert or ignore" + g.CompileInsert(b, values)[len("insert"):]
}

func (g *r2TestGrammar) CompileUpsert(b core.Query, values []map[string]any, _ []string, _ []core.UpsertUpdate) string {
	return g.CompileInsert(b, values)
}

func newR2Builder(t *testing.T, connName, dialect string) (*OrmBuilder, *r2ConnRecorder) {
	t.Helper()
	rec := &r2ConnRecorder{}
	db := sql.OpenDB(r2Connector{rec: rec})
	t.Cleanup(func() { _ = db.Close() })

	grammar := &r2TestGrammar{BaseGrammar: querybuilder.NewBaseGrammar("")}
	components := databasedriver.QueryComponents{
		Grammar:   grammar,
		Processor: querybuilder.NewProcessor(""),
	}
	cfg := contractsdatabase.Config{Driver: dialect, Connection: connName}
	return NewOrmBuilder(context.Background(), nil, cfg, db, nil, nil, nil, nil, nil, components), rec
}

// ---------------------------------------------------------------------------
// S-C1: Cross-Connection Parent Writes & Parent-Anchored Transactions
// ---------------------------------------------------------------------------

type r2CrossAuthor struct {
	ID   uint   `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
}

func (r2CrossAuthor) TableName() string  { return "r2_authors" }
func (r2CrossAuthor) Connection() string { return "author_conn" }

type r2CrossVideo struct {
	ID    uint   `gorm:"column:id;primaryKey"`
	Title string `gorm:"column:title"`
}

func (r2CrossVideo) TableName() string  { return "r2_videos" }
func (r2CrossVideo) Connection() string { return "video_conn" }

type r2CrossTag struct {
	ID   uint   `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
}

func (r2CrossTag) TableName() string  { return "r2_tags" }
func (r2CrossTag) Connection() string { return "tag_conn" }

type r2CrossArticle struct {
	ID              uint           `gorm:"column:id;primaryKey"`
	AuthorID        uint           `gorm:"column:author_id"`
	CommentableType string         `gorm:"column:commentable_type"`
	CommentableID   uint           `gorm:"column:commentable_id"`
	UpdatedAt       time.Time      `gorm:"column:updated_at;autoUpdateTime"`
	Author          *r2CrossAuthor `gorm:"-"`
	Tags            []*r2CrossTag  `gorm:"-"`
}

func (r2CrossArticle) TableName() string { return "r2_articles" }

func (r2CrossArticle) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Author": contractsorm.BelongsTo{
			Related:    &r2CrossAuthor{},
			ForeignKey: "author_id",
			OwnerKey:   "id",
		},
		"Commentable": contractsorm.MorphTo{
			Name:       "commentable",
			TypeColumn: "commentable_type",
			IDColumn:   "commentable_id",
		},
		"Tags": contractsorm.Many2Many{
			Related:         &r2CrossTag{},
			Table:           "r2_article_tag",
			ForeignPivotKey: "article_id",
			RelatedPivotKey: "tag_id",
			Touches:         true,
		},
	}
}

func TestRound2_SC1_CrossConnectionParentWritesAndTransactions(t *testing.T) {
	morphmap.Reset()
	t.Cleanup(morphmap.Reset)
	morphmap.Register(map[string]any{
		"r2_author": &r2CrossAuthor{},
		"r2_video":  &r2CrossVideo{},
	})

	parentQ, parentRec := newR2Builder(t, "parent_conn", "sqlite")
	authorQ, authorRec := newR2Builder(t, "author_conn", "sqlite")
	videoQ, videoRec := newR2Builder(t, "video_conn", "sqlite")
	tagQ, tagRec := newR2Builder(t, "tag_conn", "sqlite")
	explicitQ, explicitRec := newR2Builder(t, "explicit_conn", "sqlite")

	for _, b := range []*OrmBuilder{parentQ, authorQ, videoQ, tagQ, explicitQ} {
		b.queries["parent_conn"] = parentQ
		b.queries["author_conn"] = authorQ
		b.queries["video_conn"] = videoQ
		b.queries["tag_conn"] = tagQ
		b.queries["explicit_conn"] = explicitQ
	}

	resetAll := func() {
		parentRec.reset()
		authorRec.reset()
		videoRec.reset()
		tagRec.reset()
		explicitRec.reset()
	}

	t.Run("BelongsTo Associate and Dissociate persist parent on parent connection, not related connection", func(t *testing.T) {
		resetAll()
		article := &r2CrossArticle{ID: 10}
		bt, ok := parentQ.Related(article, "Author").(contractsorm.BelongsToRelation)
		require.True(t, ok)

		require.NoError(t, bt.Associate(&r2CrossAuthor{ID: 77}))
		assert.Equal(t, uint(77), article.AuthorID)
		require.Len(t, parentRec.statements, 1)
		assert.Contains(t, parentRec.statements[0].sql, `update "r2_articles"`)
		assert.Empty(t, authorRec.statements, "BelongsTo Associate must NOT save parent on related author_conn")

		resetAll()
		require.NoError(t, bt.Dissociate())
		assert.Equal(t, uint(0), article.AuthorID)
		require.Len(t, parentRec.statements, 1)
		assert.Contains(t, parentRec.statements[0].sql, `update "r2_articles"`)
		assert.Empty(t, authorRec.statements, "BelongsTo Dissociate must NOT save parent on related author_conn")
	})

	t.Run("BelongsTo Associate honors explicitConnection pinned on parent session", func(t *testing.T) {
		resetAll()
		pinned := explicitQ.clone().SetExplicitConnection(true)
		article := &r2CrossArticle{ID: 11}
		bt, ok := pinned.Related(article, "Author").(contractsorm.BelongsToRelation)
		require.True(t, ok)

		require.NoError(t, bt.Associate(&r2CrossAuthor{ID: 88}))
		require.Len(t, explicitRec.statements, 1)
		assert.Contains(t, explicitRec.statements[0].sql, `update "r2_articles"`)
		assert.Empty(t, authorRec.statements)
		assert.Empty(t, parentRec.statements)
	})

	t.Run("MorphTo Associate and Disassociate persist parent on parent connection even after OrmRelationModelMismatch or OrmMorphTypeUnknown", func(t *testing.T) {
		// Case 1: parent currently points to r2_author (author_conn); typed MorphTo validates against r2CrossVideo (OrmRelationModelMismatch).
		resetAll()
		article := &r2CrossArticle{ID: 12, CommentableType: "r2_author", CommentableID: 3}
		rawRel := parentQ.Related(article, "Commentable")
		validator, ok := rawRel.(interface {
			ValidateTypedRelation([]contractsorm.RelationKind, string, reflect.Type) (contractsorm.RelationQuery, bool)
		})
		require.True(t, ok)
		rewrapped, _ := validator.ValidateTypedRelation([]contractsorm.RelationKind{contractsorm.KindMorphTo}, "MorphTo", reflect.TypeFor[r2CrossVideo]())
		mt, ok := rewrapped.(contractsorm.MorphToRelation)
		require.True(t, ok)

		require.NoError(t, mt.Associate(&r2CrossVideo{ID: 55}))
		assert.Equal(t, "r2_video", article.CommentableType)
		assert.Equal(t, uint(55), article.CommentableID)
		require.Len(t, parentRec.statements, 1)
		assert.Contains(t, parentRec.statements[0].sql, `update "r2_articles"`)
		assert.Empty(t, authorRec.statements, "must NOT save parent on previous morph target's author_conn")
		assert.Empty(t, videoRec.statements, "must NOT save parent on new morph target's video_conn")

		// Case 2: parent has unknown morph type (OrmMorphTypeUnknown) -> Disassociate still writes to parent_conn.
		resetAll()
		unknownArticle := &r2CrossArticle{ID: 13, CommentableType: "ghost_type", CommentableID: 9}
		mtUnknown, ok := parentQ.Related(unknownArticle, "Commentable").(contractsorm.MorphToRelation)
		require.True(t, ok)
		require.NoError(t, mtUnknown.Disassociate())
		assert.Equal(t, "", unknownArticle.CommentableType)
		assert.Equal(t, uint(0), unknownArticle.CommentableID)
		require.Len(t, parentRec.statements, 1)
		assert.Contains(t, parentRec.statements[0].sql, `update "r2_articles"`)
	})

	t.Run("BelongsToMany TouchIfTouching and AttachOrFail anchor parent touch and transaction on parent connection", func(t *testing.T) {
		resetAll()
		article := &r2CrossArticle{ID: 21}
		m2m, ok := parentQ.Related(article, "Tags").(contractsorm.BelongsToManyRelation)
		require.True(t, ok)

		// AttachOrFail: BEGIN + Touch UPDATE + COMMIT on parent_conn; pivot INSERT on tag_conn!
		require.NoError(t, m2m.AttachOrFail([]any{uint(5)}))
		assert.Equal(t, 1, parentRec.tx.begun)
		assert.Equal(t, 1, parentRec.tx.committed)
		assert.Equal(t, 0, parentRec.tx.rolledBack)
		assert.Equal(t, 0, tagRec.tx.begun, "OrFail transaction must open on parent_conn, not related tag_conn")
		require.Len(t, tagRec.statements, 1)
		assert.Contains(t, tagRec.statements[0].sql, `insert into "r2_article_tag"`)
		require.Len(t, parentRec.statements, 1)
		assert.Contains(t, parentRec.statements[0].sql, `update "r2_articles" set "updated_at" = ?`)

		// AttachOrFail rollback on failure rolls back parent_conn's transaction.
		resetAll()
		tagRec.failExec = func(string) error { return errors.OrmUniqueConstraintViolation }
		defer func() { tagRec.failExec = nil }()

		err := m2m.AttachOrFail([]any{uint(5)})
		require.Error(t, err)
		assert.Equal(t, 1, parentRec.tx.begun)
		assert.Equal(t, 0, parentRec.tx.committed)
		assert.Equal(t, 1, parentRec.tx.rolledBack)
	})
}

// ---------------------------------------------------------------------------
// S-C2: SqlTx() and BindSqlTx(tx) Seam on OrmBuilder
// ---------------------------------------------------------------------------

func TestRound2_SC2_SqlTxAndBindSqlTx(t *testing.T) {
	defaultQ, _ := newR2Builder(t, "default", "sqlite")
	altQ, altRec := newR2Builder(t, "model_conn", "sqlite")
	defaultQ.queries["model_conn"] = altQ

	assert.Nil(t, defaultQ.SqlTx())
	assert.Same(t, defaultQ, defaultQ.BindSqlTx(nil))

	txQuery, err := altQ.BeginTransaction()
	require.NoError(t, err)
	txBuilder := txQuery.(*OrmBuilder)
	rawTx := txBuilder.SqlTx()
	require.NotNil(t, rawTx)
	assert.Equal(t, 1, altRec.tx.begun)

	// Binding rawTx onto a query targeting drConnParent (Connection() == "model_conn") binds connection first and shares rawTx.
	shared := defaultQ.Model(&drConnParent{}).(*OrmBuilder).BindSqlTx(rawTx).(*OrmBuilder)
	assert.Equal(t, "model_conn", shared.dbConfig.Connection)
	assert.Same(t, rawTx, shared.SqlTx())
	assert.True(t, shared.InTransaction())

	require.NoError(t, txBuilder.Rollback())
	assert.Equal(t, 1, altRec.tx.rolledBack)
}

// ---------------------------------------------------------------------------
// S-H3: Session Flags Propagation Across Helpers & Event
// ---------------------------------------------------------------------------

type r2EventCounterObserver struct {
	retrieved atomic.Int64
	updating  atomic.Int64
	saving    atomic.Int64
}

func (o *r2EventCounterObserver) Retrieved(contractsorm.Event) error {
	o.retrieved.Add(1)
	return nil
}
func (o *r2EventCounterObserver) Creating(contractsorm.Event) error      { return nil }
func (o *r2EventCounterObserver) Created(contractsorm.Event) error       { return nil }
func (o *r2EventCounterObserver) Updating(contractsorm.Event) error      { o.updating.Add(1); return nil }
func (o *r2EventCounterObserver) Updated(contractsorm.Event) error       { return nil }
func (o *r2EventCounterObserver) Saving(contractsorm.Event) error        { o.saving.Add(1); return nil }
func (o *r2EventCounterObserver) Saved(contractsorm.Event) error         { return nil }
func (o *r2EventCounterObserver) Deleting(contractsorm.Event) error      { return nil }
func (o *r2EventCounterObserver) Deleted(contractsorm.Event) error       { return nil }
func (o *r2EventCounterObserver) ForceDeleting(contractsorm.Event) error { return nil }
func (o *r2EventCounterObserver) ForceDeleted(contractsorm.Event) error  { return nil }

func TestRound2_SH3_SessionFlagsPropagation(t *testing.T) {
	q, rec := newR2Builder(t, "primary", "sqlite")
	altQ, _ := newR2Builder(t, "model_conn", "sqlite")
	childQ, _ := newR2Builder(t, "child_conn", "sqlite")
	q.queries["model_conn"] = altQ
	q.queries["child_conn"] = childQ

	obs := &r2EventCounterObserver{}
	q.Observe(&drConnParent{}, obs)
	q.Observe(&drPlainChild{}, obs)
	q.Observe(&drConnChild{}, obs)

	flagged := q.clone()
	flagged.withoutEvents = true
	flagged.withoutTimestamps = 1
	flagged.withoutTouch = true
	flagged.explicitConnection = true

	t.Run("relatedQuery and zeroRowQuery propagate session flags while allowing child connection switching", func(t *testing.T) {
		relPlain := flagged.relatedQuery(&drPlainChild{}).(*OrmBuilder)
		assert.True(t, relPlain.withoutEvents)
		assert.Equal(t, 1, relPlain.withoutTimestamps)
		assert.True(t, relPlain.withoutTouch)
		assert.False(t, relPlain.explicitConnection)
		assert.Equal(t, "primary", relPlain.dbConfig.Connection)

		relPinned := flagged.relatedQuery(&drConnChild{}).(*OrmBuilder)
		assert.True(t, relPinned.withoutEvents)
		assert.Equal(t, 1, relPinned.withoutTimestamps)
		assert.True(t, relPinned.withoutTouch)
		assert.Equal(t, "child_conn", relPinned.dbConfig.Connection)

		zeroQ := flagged.zeroRowQuery().(*OrmBuilder)
		assert.True(t, zeroQ.withoutEvents)
		assert.Equal(t, 1, zeroQ.withoutTimestamps)
		assert.True(t, zeroQ.withoutTouch)
		assert.True(t, zeroQ.explicitConnection)
	})

	t.Run("Event.Tx and Event.EngineQuery preserve session flags via NewSessionQuery", func(t *testing.T) {
		ev := NewEvent(flagged, &drConnParent{}, &drConnParent{ID: 1})
		eq := ev.EngineQuery().(*OrmBuilder)
		assert.True(t, eq.withoutEvents)
		assert.Equal(t, 1, eq.withoutTimestamps)
		assert.True(t, eq.withoutTouch)
		assert.True(t, eq.explicitConnection)

		tx := ev.Tx()
		txInner := tx.EngineQuery().(*OrmBuilder)
		assert.True(t, txInner.withoutEvents)
		assert.Equal(t, 1, txInner.withoutTimestamps)
		assert.True(t, txInner.withoutTouch)
		assert.True(t, txInner.explicitConnection)
	})

	t.Run("freshReadQuery, reloadLoadedRelations, Row.Scan, and LoadMorph honor withoutEvents and explicitConnection", func(t *testing.T) {
		fq, _, _, stored, err := flagged.freshReadQuery(&drConnParent{ID: 3}, nil)
		require.NoError(t, err)
		require.True(t, stored)
		assert.True(t, fq.withoutEvents)
		assert.True(t, fq.explicitConnection)

		rec.queryRows = func(string, []any) ([]string, [][]driver.Value) {
			return []string{"id", "parent_id", "title"}, [][]driver.Value{{int64(9), int64(3), "child"}}
		}
		defer func() { rec.queryRows = nil }()

		parentWithLoaded := &drConnParent{ID: 3, PlainItems: []*drPlainChild{}}
		require.NoError(t, flagged.reloadLoadedRelations(parentWithLoaded))
		assert.Equal(t, int64(0), obs.retrieved.Load(), "reloadLoadedRelations must suppress retrieved events when withoutEvents is true")

		row := &Row{
			query: flagged.With("PlainItems").(*OrmBuilder),
			row:   map[string]any{"id": int64(3), "name": "parent"},
		}
		var scanned drConnParent
		require.NoError(t, row.Scan(&scanned))
		assert.Equal(t, int64(0), obs.retrieved.Load(), "Row.Scan eager load must suppress retrieved events when withoutEvents is true")

		morphmap.Reset()
		t.Cleanup(morphmap.Reset)
		morphmap.Register(map[string]any{"dr_conn_parent": &drConnParent{}})

		type morphHolder struct {
			ID         uint   `gorm:"column:id;primaryKey"`
			TargetType string `gorm:"column:target_type"`
			TargetID   uint   `gorm:"column:target_id"`
			Target     any    `gorm:"-"`
		}
		holder := &r2LoadMorphComment{
			ID:              1,
			CommentableType: "dr_conn_parent",
			CommentableID:   3,
			Commentable:     &drConnParent{ID: 3},
		}
		_ = morphHolder{}
		require.NoError(t, flagged.LoadMorph(holder, "Commentable", map[string]any{
			"dr_conn_parent": "PlainItems",
		}))
		assert.Equal(t, int64(0), obs.retrieved.Load(), "LoadMorph must suppress retrieved events when withoutEvents is true")
	})

	t.Run("UpdateOrCreateRelation Many2Many branch preserves withoutEvents on saver", func(t *testing.T) {
		tagBuilder, tagRec := newR2Builder(t, "tag_conn", "sqlite")
		tagObs := &r2EventCounterObserver{}
		tagBuilder.Observe(&r2CrossTag{}, tagObs)
		tagBuilder.withoutEvents = true

		// Simulate level-1 attached hit so UpdateOrCreateRelation overlays values and saves dest.
		call := 0
		tagRec.queryRows = func(string, []any) ([]string, [][]driver.Value) {
			call++
			if call == 1 {
				return []string{"id", "name", "pivot_article_id", "pivot_tag_id"}, [][]driver.Value{{int64(8), "old", int64(1), int64(8)}}
			}
			return nil, nil
		}

		article := &r2CrossArticle{ID: 1}
		var tag r2CrossTag
		require.NoError(t, tagBuilder.UpdateOrCreateRelation(article, "Tags", map[string]any{"name": "old"}, map[string]any{"name": "new"}, &tag))
		assert.Equal(t, "new", tag.Name)
		assert.Equal(t, int64(0), tagObs.saving.Load(), "UpdateOrCreateRelation Many2Many saver must honor withoutEvents")
		assert.Equal(t, int64(0), tagObs.updating.Load(), "UpdateOrCreateRelation Many2Many saver must honor withoutEvents")
	})
}

type r2LoadMorphComment struct {
	ID              uint   `gorm:"column:id;primaryKey"`
	CommentableType string `gorm:"column:commentable_type"`
	CommentableID   uint   `gorm:"column:commentable_id"`
	Commentable     any    `gorm:"-"`
}

func (r2LoadMorphComment) TableName() string { return "r2_lm_comments" }

func (r2LoadMorphComment) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name:       "commentable",
			TypeColumn: "commentable_type",
			IDColumn:   "commentable_id",
		},
	}
}

// ---------------------------------------------------------------------------
// S-H5: Uncomparable Value-Struct Models (with slice/map fields)
// ---------------------------------------------------------------------------

type r2UncomparableModel struct {
	ID              uint           `gorm:"column:id;primaryKey"`
	Name            string         `gorm:"column:name"`
	CommentableType string         `gorm:"column:commentable_type"`
	CommentableID   uint           `gorm:"column:commentable_id"`
	Tags            []string       `gorm:"-"`
	Meta            map[string]any `gorm:"-"`
}

func (r2UncomparableModel) TableName() string { return "r2_uncomparable_models" }

func (r2UncomparableModel) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Commentable": contractsorm.MorphTo{
			Name:       "commentable",
			TypeColumn: "commentable_type",
			IDColumn:   "commentable_id",
		},
	}
}

func TestRound2_SH5_UncomparableValueStructModelNeverPanics(t *testing.T) {
	morphmap.Reset()
	t.Cleanup(morphmap.Reset)
	morphmap.Register(map[string]any{"dr_plain": &drPlainChild{}})

	q, rec := newR2Builder(t, "primary", "sqlite")
	rec.queryRows = func(string, []any) ([]string, [][]driver.Value) {
		return []string{"commentable_type"}, [][]driver.Value{{"dr_plain"}}
	}

	uncomp := r2UncomparableModel{Name: "val", Tags: []string{"a"}, Meta: map[string]any{"k": 1}}

	assert.NotPanics(t, func() {
		built := q.clone().Model(uncomp).
			Where(func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
				return sub.Where("name", "alice")
			}).
			Where([]any{
				[]any{func(sub contractsorm.EngineQuery) contractsorm.EngineQuery {
					return sub.Where("id", ">", 0)
				}},
			}).
			WhereHasMorph("Commentable", []any{"*"})

		sqlStr, _, err := built.(*OrmBuilder).compileSelect()
		require.NoError(t, err)
		assert.Contains(t, sqlStr, `from "r2_uncomparable_models"`)
	})
}

// ---------------------------------------------------------------------------
// S-H6: Binary [16]byte, *[]byte, and Pointer-Receiver Valuer Keys
// ---------------------------------------------------------------------------

type r2PtrHexUUID [16]byte

func (u *r2PtrHexUUID) Value() (driver.Value, error) {
	if u == nil {
		return nil, nil
	}
	return hex.EncodeToString(u[:]), nil
}

func (u *r2PtrHexUUID) Scan(src any) error {
	switch v := src.(type) {
	case string:
		b, err := hex.DecodeString(v)
		if err != nil {
			return err
		}
		copy(u[:], b)
		return nil
	case []byte:
		copy(u[:], v)
		return nil
	}
	return nil
}

type r2BinaryChild struct {
	ID       uint   `gorm:"column:id;primaryKey"`
	ParentID []byte `gorm:"column:parent_id"`
	Title    string `gorm:"column:title"`
}

func (r2BinaryChild) TableName() string { return "r2_binary_children" }

type r2BinaryParent struct {
	ID       [16]byte         `gorm:"column:id;primaryKey"`
	OptBytes *[]byte          `gorm:"column:opt_bytes"`
	HexKey   r2PtrHexUUID     `gorm:"column:hex_key"`
	OptHex   *r2PtrHexUUID    `gorm:"column:opt_hex"`
	Name     string           `gorm:"column:name"`
	Children []*r2BinaryChild `gorm:"-"`
}

func (r2BinaryParent) TableName() string { return "r2_binary_parents" }

func (r2BinaryParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Children": contractsorm.HasMany{
			Related:    &r2BinaryChild{},
			ForeignKey: "parent_id",
			LocalKey:   "id",
		},
	}
}

type r2PtrHexKeyModel struct {
	ID   r2PtrHexUUID `gorm:"column:id;primaryKey"`
	Name string       `gorm:"column:name"`
}

func (r2PtrHexKeyModel) TableName() string { return "r2_ptr_hex_models" }

func TestRound2_SH6_BinaryAndPointerValuerKeyNormalization(t *testing.T) {
	rawID := [16]byte{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11, 12, 13, 14, 15, 16}
	hexID := r2PtrHexUUID(rawID)
	wantHex := hex.EncodeToString(rawID[:])

	t.Run("normalizeBinaryKeyValue handles typed-nil, *[]byte, [16]byte, and pointer-receiver Valuer", func(t *testing.T) {
		var nilHex *r2PtrHexUUID
		var nilBytes *[]byte
		assert.Nil(t, normalizeBinaryKeyValue(nilHex))
		assert.Nil(t, normalizeBinaryKeyValue(nilBytes))

		sliceBytes := []byte{0xaa, 0xbb}
		assert.Equal(t, []byte{0xaa, 0xbb}, normalizeBinaryKeyValue(&sliceBytes))
		assert.Equal(t, rawID[:], normalizeBinaryKeyValue(rawID))
		assert.Equal(t, rawID[:], normalizeBinaryKeyValue(&rawID))

		normValuer := normalizeBinaryKeyValue(hexID)
		valuer, ok := normValuer.(driver.Valuer)
		require.True(t, ok, "value of pointer-receiver Valuer must normalize to driver.Valuer")
		v, err := valuer.Value()
		require.NoError(t, err)
		assert.Equal(t, wantHex, v)
	})

	t.Run("Create omits unset zero [16]byte columns and binds non-zero [16]byte / *[]byte / pointer-receiver Valuer cleanly", func(t *testing.T) {
		q, rec := newR2Builder(t, "primary", "sqlite")

		// Zero ID and zero fields omitted; non-zero Name written.
		require.NoError(t, q.clone().Create(&r2BinaryParent{Name: "unset_binary"}))
		require.Len(t, rec.statements, 1)
		assert.Equal(t, `insert into "r2_binary_parents" ("name") values (?)`, rec.statements[0].sql)

		// Set [16]byte ID and *[]byte bind as []byte (not [16]uint8 or *[]uint8), and HexKey binds via pointer Valuer.
		rec.reset()
		payload := []byte{7, 8, 9}
		require.NoError(t, q.clone().Create(&r2BinaryParent{
			ID:       rawID,
			OptBytes: &payload,
			HexKey:   hexID,
			Name:     "full_binary",
		}))
		require.Len(t, rec.statements, 1)
		for _, arg := range rec.statements[0].args {
			rv := reflect.ValueOf(arg)
			if rv.IsValid() {
				assert.NotEqual(t, reflect.Array, rv.Kind(), "driver args must never contain raw Go arrays")
				assert.False(t, rv.Kind() == reflect.Pointer && rv.Type() == reflect.TypeFor[*[]byte](), "driver args must unwrap *[]byte")
			}
		}
	})

	t.Run("Pointer-receiver Valuer primary key matches between Create, Find, and Destroy", func(t *testing.T) {
		q, rec := newR2Builder(t, "primary", "sqlite")
		require.NoError(t, q.clone().Create(&r2PtrHexKeyModel{ID: hexID, Name: "alice"}))
		require.Len(t, rec.statements, 1)
		assert.Equal(t, []any{wantHex, "alice"}, rec.statements[0].args)

		rec.reset()
		var found r2PtrHexKeyModel
		require.NoError(t, q.clone().Find(&found, hexID))
		require.Len(t, rec.statements, 1)
		assert.Equal(t, []any{wantHex}, rec.statements[0].args)

		rec.reset()
		rec.queryRows = func(string, []any) ([]string, [][]driver.Value) {
			return []string{"id", "name"}, [][]driver.Value{{wantHex, "alice"}}
		}
		deleted, err := q.clone().Model(&r2PtrHexKeyModel{}).Destroy(hexID)
		require.NoError(t, err)
		assert.Equal(t, int64(1), deleted)
		require.Len(t, rec.statements, 2)
		assert.Equal(t, []any{wantHex}, rec.statements[0].args)
		assert.Equal(t, []any{wantHex}, rec.statements[1].args)
	})

	t.Run("derefKeyValue and dictKey normalize [16]byte keys for EagerLoader matching", func(t *testing.T) {
		assert.Equal(t, rawID[:], derefKeyValue(rawID))
		assert.Equal(t, rawID[:], derefKeyValue(&rawID))
		assert.Equal(t, dictKey(rawID[:]), dictKey(rawID))
		assert.Equal(t, wantHex, derefKeyValue(hexID))

		var nilHex *r2PtrHexUUID
		assert.Nil(t, derefKeyValue(nilHex))

		q, rec := newR2Builder(t, "primary", "sqlite")
		rec.queryRows = func(string, []any) ([]string, [][]driver.Value) {
			return []string{"id", "parent_id", "title"}, [][]driver.Value{{int64(99), rawID[:], "c1"}}
		}
		parent := &r2BinaryParent{ID: rawID, Name: "p1"}
		require.NoError(t, q.clone().Load(parent, "Children"))
		require.Len(t, rec.statements, 1)
		assert.Equal(t, []any{rawID[:]}, rec.statements[0].args, "eager loader must normalize [16]byte parent key to []byte for SQL binding")
		require.Len(t, parent.Children, 1)
		assert.Equal(t, "c1", parent.Children[0].Title)
	})
}

// ---------------------------------------------------------------------------
// S-M3: Primary-Key Detection Consistency (Untagged ID & *BaseModel Embeds)
// ---------------------------------------------------------------------------

type r2PlainIDUser struct {
	ID        uint                  `gorm:"column:id"`
	Name      string                `gorm:"column:name"`
	DeletedAt databaseorm.DeletedAt `gorm:"column:deleted_at"`
}

func (r2PlainIDUser) TableName() string { return "r2_plain_users" }

type r2EmbeddedBase struct {
	Code string `gorm:"column:code;primaryKey"`
}

type r2PtrEmbedModel struct {
	*r2EmbeddedBase
	Name string `gorm:"column:name"`
}

func (r2PtrEmbedModel) TableName() string { return "r2_ptr_embed_models" }

func TestRound2_SM3_PrimaryKeyConsistencyAcrossSaveAndDelete(t *testing.T) {
	q, rec := newR2Builder(t, "primary", "sqlite")
	obs := &r2EventCounterObserver{}
	q.Observe(&r2PlainIDUser{}, obs)

	t.Run("Save and ToSql.Save on untagged ID model run UPDATE when ID != 0 and INSERT when ID == 0", func(t *testing.T) {
		assert.Equal(
			t,
			`insert into "r2_plain_users" ("name") values (?)`,
			q.clone().ToSql().Save(&r2PlainIDUser{ID: 0, Name: "new"}),
		)
		assert.Equal(
			t,
			`update "r2_plain_users" set "name" = ? where "r2_plain_users"."deleted_at" is null and "id" = ?`,
			q.clone().ToSql().Save(&r2PlainIDUser{ID: 5, Name: "existing"}),
		)

		rec.reset()
		require.NoError(t, q.clone().Save(&r2PlainIDUser{ID: 5, Name: "existing"}))
		require.Len(t, rec.statements, 1)
		assert.Contains(t, rec.statements[0].sql, `update "r2_plain_users" set "name" = ? where "r2_plain_users"."deleted_at" is null and "id" = ?`)
		assert.Equal(t, int64(1), obs.updating.Load())
	})

	t.Run("Save, ToSql.Save, and touchIdentityOf support anonymous *BaseModel pointer embeds", func(t *testing.T) {
		assert.Equal(
			t,
			`insert into "r2_ptr_embed_models" ("name") values (?)`,
			q.clone().ToSql().Save(&r2PtrEmbedModel{Name: "fresh"}),
		)
		assert.Equal(
			t,
			`update "r2_ptr_embed_models" set "name" = ? where "code" = ?`,
			q.clone().ToSql().Save(&r2PtrEmbedModel{r2EmbeddedBase: &r2EmbeddedBase{Code: "abc"}, Name: "saved"}),
		)

		id := touchIdentityOf(&r2PtrEmbedModel{r2EmbeddedBase: &r2EmbeddedBase{Code: "abc"}})
		require.NotNil(t, id)
		assert.Equal(t, "abc", id.key)
		assert.Nil(t, touchIdentityOf(&r2PtrEmbedModel{}))
	})
}

// ---------------------------------------------------------------------------
// S-M4: ToSql Effective Driver, Cross-Connection touchRelationUpdate, & Table Alias Stripping
// ---------------------------------------------------------------------------

type r2PgModel struct {
	ID   uint   `gorm:"column:id;primaryKey"`
	Name string `gorm:"column:name"`
}

func (r2PgModel) TableName() string  { return "r2_pg_models" }
func (r2PgModel) Connection() string { return "pg_conn" }

type r2CrossTouchOwner struct {
	ID        uint      `gorm:"column:id;primaryKey"`
	UpdatedAt time.Time `gorm:"column:updated_at;autoUpdateTime"`
}

func (r2CrossTouchOwner) TableName() string  { return "r2_cross_touch_owners" }
func (r2CrossTouchOwner) Connection() string { return "owner_conn" }

type r2CrossTouchChild struct {
	ID      uint               `gorm:"column:id;primaryKey"`
	OwnerID uint               `gorm:"column:owner_id"`
	Title   string             `gorm:"column:title"`
	Owner   *r2CrossTouchOwner `gorm:"-"`
}

func (r2CrossTouchChild) TableName() string { return "r2_cross_touch_children" }

func (r2CrossTouchChild) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Owner": contractsorm.BelongsTo{
			Related:    &r2CrossTouchOwner{},
			ForeignKey: "owner_id",
			OwnerKey:   "id",
			Touches:    true,
		},
	}
}

func TestRound2_SM4_ToSqlEffectiveDriverTouchConnectionAndTableAliasStripping(t *testing.T) {
	t.Run("ToSql renders Postgres $1 placeholders when default sqlite query targets Postgres model", func(t *testing.T) {
		sqliteQ, _ := newR2Builder(t, "default", "sqlite")
		pgQ, _ := newR2Builder(t, "pg_conn", "postgres")
		sqliteQ.queries["pg_conn"] = pgQ

		var dest r2PgModel
		gotSelect := sqliteQ.clone().Where("name", "alice").ToSql().First(&dest)
		assert.Equal(t, `select * from "r2_pg_models" where "name" = $1 limit 1`, gotSelect)

		gotSave := sqliteQ.clone().ToSql().Save(&r2PgModel{ID: 7, Name: "bob"})
		assert.Equal(t, `update "r2_pg_models" set "name" = $1 where "id" = $2`, gotSave)
	})

	t.Run("touchRelationUpdate executes on related model connection outside transactions", func(t *testing.T) {
		childQ, childRec := newR2Builder(t, "child_conn", "sqlite")
		ownerQ, ownerRec := newR2Builder(t, "owner_conn", "sqlite")
		childQ.queries["owner_conn"] = ownerQ

		require.NoError(t, childQ.clone().Save(&r2CrossTouchChild{ID: 3, OwnerID: 9, Title: "edited"}))
		require.Len(t, childRec.statements, 1)
		assert.Contains(t, childRec.statements[0].sql, `update "r2_cross_touch_children"`)
		require.GreaterOrEqual(t, len(ownerRec.statements), 1)
		assert.Contains(t, ownerRec.statements[0].sql, `update "r2_cross_touch_owners" set "updated_at" = ? where "r2_cross_touch_owners"."id" = ?`)
	})

	t.Run("Table('tbl as alias') strips top-level alias on INSERT, FillAndInsert, Upsert, UpdateOrCreate/IncrementOrCreate, and Destroy", func(t *testing.T) {
		assert.Equal(t, "users", stripTableAlias("users as u"))
		assert.Equal(t, "users", stripTableAlias("users   AS   u"))
		assert.Equal(t, "canvas", stripTableAlias("canvas"))

		q, rec := newR2Builder(t, "primary", "sqlite")

		// 1. Create / ToSql().Create
		assert.Equal(
			t,
			`insert into "dr_plain_children" ("parent_id", "title") values (?, ?)`,
			q.clone().Table("dr_plain_children as c").ToSql().Create(&drPlainChild{ParentID: 1, Title: "hi"}),
		)
		aliased := q.clone().Table("dr_plain_children as c")
		require.NoError(t, aliased.Create(&drPlainChild{ParentID: 1, Title: "hi"}))
		assert.Equal(t, `insert into "dr_plain_children" ("parent_id", "title") values (?, ?)`, rec.statements[0].sql)
		assert.Equal(t, "dr_plain_children as c", aliased.(*OrmBuilder).declaredTable(), "receiver From must be preserved after Create")

		// 2. FillAndInsert, FillAndInsertOrIgnore, & FillAndInsertGetId
		rec.reset()
		_, err := q.clone().Model(&drPlainChild{}).Table("dr_plain_children AS c").FillAndInsert([]map[string]any{{"parent_id": 1, "title": "batch"}})
		require.NoError(t, err)
		assert.Equal(t, `insert into "dr_plain_children" ("parent_id", "title") values (?, ?)`, rec.statements[0].sql)

		rec.reset()
		_, err = q.clone().Model(&drPlainChild{}).Table("dr_plain_children AS c").FillAndInsertOrIgnore([]map[string]any{{"parent_id": 1, "title": "batch"}})
		require.NoError(t, err)
		assert.Equal(t, `insert or ignore into "dr_plain_children" ("parent_id", "title") values (?, ?)`, rec.statements[0].sql)

		rec.reset()
		gotID, err := q.clone().Model(&drPlainChild{}).Table("dr_plain_children AS c").FillAndInsertGetId(map[string]any{"parent_id": 1, "title": "single"})
		require.NoError(t, err)
		assert.Equal(t, int64(1), gotID)
		assert.Equal(t, `insert into "dr_plain_children" ("parent_id", "title") values (?, ?)`, rec.statements[0].sql)

		// 3. Upsert
		rec.reset()
		_, err = q.clone().Model(&drPlainChild{}).Table("dr_plain_children as c").Upsert(
			[]map[string]any{{"id": 1, "parent_id": 2, "title": "up"}},
			[]string{"id"},
			[]string{"title"},
		)
		require.NoError(t, err)
		assert.Contains(t, rec.statements[0].sql, `insert into "dr_plain_children"`)
		assert.NotContains(t, rec.statements[0].sql, `as "c"`)

		// 4. UpdateOrCreate (via modelSaveQuery -> modelIncrementQuery)
		rec.reset()
		rec.queryRows = func(string, []any) ([]string, [][]driver.Value) {
			return []string{"id", "parent_id", "title"}, [][]driver.Value{{int64(4), int64(1), "old"}}
		}
		var uocDest drPlainChild
		require.NoError(t, q.clone().Table("dr_plain_children as c").UpdateOrCreate(&uocDest, map[string]any{"c.id": 4}, map[string]any{"title": "updated"}))
		require.Len(t, rec.statements, 2)
		assert.Contains(t, rec.statements[0].sql, `from "dr_plain_children" as "c"`)
		assert.Equal(t, `update "dr_plain_children" set "parent_id" = ?, "title" = ? where "id" = ?`, rec.statements[1].sql)

		// 5. Destroy (readQuery keeps alias; per-row delQuery strips alias)
		rec.reset()
		rec.queryRows = func(string, []any) ([]string, [][]driver.Value) {
			return []string{"id", "parent_id", "title"}, [][]driver.Value{{int64(4), int64(1), "old"}}
		}
		n, err := q.clone().Model(&drPlainChild{}).Table("dr_plain_children as c").Where("c.parent_id", 1).Destroy(4)
		require.NoError(t, err)
		assert.Equal(t, int64(1), n)
		require.Len(t, rec.statements, 2)
		assert.Contains(t, rec.statements[0].sql, `from "dr_plain_children" as "c"`)
		assert.Contains(t, rec.statements[0].sql, `"id" in (?)`)
		assert.Equal(t, `delete from "dr_plain_children" where "id" = ?`, rec.statements[1].sql)
	})
}
