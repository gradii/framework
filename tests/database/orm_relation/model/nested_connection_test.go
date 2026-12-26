package model

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/gradii/sqlite"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	frameworkconfig "github.com/gradii/framework/config"
	"github.com/gradii/framework/contracts/binding"
	contractsdriver "github.com/gradii/framework/contracts/database/driver"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/framework/contracts/foundation"
	"github.com/gradii/framework/database"
	frameworkdb "github.com/gradii/framework/database/db"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/database/orm/morphmap"
	"github.com/gradii/framework/foundation/json"
	mocksfoundation "github.com/gradii/framework/mocks/foundation"
	"github.com/gradii/framework/support/str"
	"github.com/gradii/framework/testing/utils"
)

// nestedConnGrandchild declares NO Connection(); when eager-loaded under nestedConnChild ("conn2"),
// it must inherit "conn2" rather than falling back to the outer parent's "conn1" or database.default.
type nestedConnGrandchild struct {
	ID      uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ChildID uint64 `gorm:"column:child_id" db:"child_id"`
	Name    string `gorm:"column:name" db:"name"`
}

func (nestedConnGrandchild) TableName() string { return "nested_conn_grandchildren" }

// nestedConnDirectChild declares NO Connection(); when loaded directly under a parent, it must
// inherit that parent builder's connection ("conn1" for nestedConnParent, or "second_connection"
// when queried via orm.Connection("second_connection")).
type nestedConnDirectChild struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ParentID uint64 `gorm:"column:parent_id" db:"parent_id"`
	Name     string `gorm:"column:name" db:"name"`
}

func (nestedConnDirectChild) TableName() string { return "nested_conn_direct_children" }

// nestedConnThrough is the intermediate table model for nestedConnParent's ThroughChild relation.
type nestedConnThrough struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ParentID uint64 `gorm:"column:parent_id" db:"parent_id"`
}

func (nestedConnThrough) TableName() string { return "nested_conn_throughs" }

// nestedConnChild is pinned to "conn2" and nested-loads nestedConnGrandchild (no Connection()).
type nestedConnChild struct {
	ID            uint64                  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	ParentID      uint64                  `gorm:"column:parent_id" db:"parent_id"`
	ThroughID     uint64                  `gorm:"column:through_id" db:"through_id"`
	Name          string                  `gorm:"column:name" db:"name"`
	Grandchild    *nestedConnGrandchild   `gorm:"-" db:"-"`
	Grandchildren []*nestedConnGrandchild `gorm:"-" db:"-"`
}

func (nestedConnChild) TableName() string  { return "nested_conn_children" }
func (nestedConnChild) Connection() string { return "conn2" }

func (nestedConnChild) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Grandchild":    contractsorm.HasOne{Related: &nestedConnGrandchild{}, ForeignKey: "child_id"},
		"Grandchildren": contractsorm.HasMany{Related: &nestedConnGrandchild{}, ForeignKey: "child_id"},
	}
}

// nestedConnParent is pinned to "conn1" and loads Child ("conn2" -> Grandchild with no Connection())
// alongside DirectChild (no Connection(), so it inherits "conn1") and MorphTarget (MorphTo -> "conn2").
type nestedConnParent struct {
	ID              uint64                 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	TargetType      string                 `gorm:"column:target_type" db:"target_type"`
	TargetID        uint64                 `gorm:"column:target_id" db:"target_id"`
	Name            string                 `gorm:"column:name" db:"name"`
	Child           *nestedConnChild       `gorm:"-" db:"-"`
	Children        []*nestedConnChild     `gorm:"-" db:"-"`
	Many2Many       []*nestedConnChild     `gorm:"-" db:"-"`
	ThroughChildren []*nestedConnChild     `gorm:"-" db:"-"`
	DirectChild     *nestedConnDirectChild `gorm:"-" db:"-"`
	Target          any                    `gorm:"-" db:"-"`
}

func (nestedConnParent) TableName() string  { return "nested_conn_parents" }
func (nestedConnParent) Connection() string { return "conn1" }

func (nestedConnParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Child":    contractsorm.HasOne{Related: &nestedConnChild{}, ForeignKey: "parent_id"},
		"Children": contractsorm.HasMany{Related: &nestedConnChild{}, ForeignKey: "parent_id"},
		"Many2Many": contractsorm.Many2Many{
			Related:         &nestedConnChild{},
			Table:           "nested_conn_parent_child",
			ForeignPivotKey: "parent_id",
			RelatedPivotKey: "child_id",
		},
		"ThroughChildren": contractsorm.HasManyThrough{
			Related:   &nestedConnChild{},
			Through:   &nestedConnThrough{},
			FirstKey:  "parent_id",
			SecondKey: "through_id",
		},
		"DirectChild": contractsorm.HasOne{Related: &nestedConnDirectChild{}, ForeignKey: "parent_id"},
		"Target":      contractsorm.MorphTo{Name: "target", TypeColumn: "target_type", IDColumn: "target_id"},
	}
}

// nestedNoConnParent declares NO Connection(), so orm.Connection("second_connection") controls its
// connection and every no-connection child relation it loads.
type nestedNoConnParent struct {
	ID          uint64                 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name        string                 `gorm:"column:name" db:"name"`
	Child       *nestedConnChild       `gorm:"-" db:"-"`
	DirectChild *nestedConnDirectChild `gorm:"-" db:"-"`
}

func (nestedNoConnParent) TableName() string { return "nested_conn_parents" }

func (nestedNoConnParent) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Child":       contractsorm.HasOne{Related: &nestedConnChild{}, ForeignKey: "parent_id"},
		"DirectChild": contractsorm.HasOne{Related: &nestedConnDirectChild{}, ForeignKey: "parent_id"},
	}
}

func newFourConnectionOrm(t *testing.T) *contractsorm.Orm {
	t.Helper()

	tempDir := t.TempDir()
	defaultConn := "orm_default_" + str.Random(6)

	config := frameworkconfig.NewApplication("")
	config.Add("database.default", defaultConn)
	config.Add("database.pool", map[string]any{"max_open_conns": 1, "max_idle_conns": 1})

	names := []string{defaultConn, "conn1", "conn2", "second_connection"}
	for _, name := range names {
		connName := name
		dsn := "file:" + filepath.ToSlash(filepath.Join(tempDir, connName+".db")) + "?_pragma=foreign_keys(1)"
		config.Add("database.connections."+connName, map[string]any{
			"driver": sqlite.Name,
			"dsn":    dsn,
			"via": func() (contractsdriver.Driver, error) {
				return sqlite.NewSqlite(config, nil, connName), nil
			},
		})
	}

	log := utils.NewTestLog()
	var factory func(foundation.Application) (any, error)
	mockApp := &mocksfoundation.Application{}
	mockApp.EXPECT().GetJson().Return(json.New()).Maybe()
	mockApp.EXPECT().MakeConfig().Return(config).Maybe()
	mockApp.EXPECT().MakeLog().Return(log).Maybe()
	mockApp.EXPECT().MakeTelemetry().Return(nil).Maybe()
	mockApp.EXPECT().Fresh(mock.Anything).Maybe()
	mockApp.EXPECT().Singleton(mock.Anything, mock.Anything).Run(func(key any, callback func(foundation.Application) (any, error)) {
		if key == binding.Orm {
			factory = callback
		}
	})
	(&database.ServiceProvider{}).Register(mockApp)
	require.NotNil(t, factory)

	ctx := context.Background()
	for _, name := range names {
		db, err := frameworkdb.BuildDB(ctx, config, log, name, nil)
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, db.Purge()) })
	}

	rawOrm, err := factory(mockApp)
	require.NoError(t, err)
	engine, ok := rawOrm.(contractsorm.Engine)
	require.True(t, ok)
	orm := contractsorm.Wrap(engine)
	require.NotNil(t, orm)

	return orm
}

func TestModel_NestedEagerLoadInheritsChildConnectionAndPreservesConnectionOverride(t *testing.T) {
	orm := newFourConnectionOrm(t)

	morphmap.Reset()
	databaseorm.MorphMap(map[string]any{"nested_child": &nestedConnChild{}})
	t.Cleanup(morphmap.Reset)

	seed := func(o *contractsorm.Orm, label string) {
		q := contractsorm.NewTx(o.Engine().NewQuery())
		runRelationSchema(t, q,
			`create table nested_conn_parents (id integer primary key autoincrement, target_type text, target_id integer not null default 0, name text)`,
			`create table nested_conn_throughs (id integer primary key autoincrement, parent_id integer not null default 0)`,
			`create table nested_conn_children (id integer primary key autoincrement, parent_id integer not null default 0, through_id integer not null default 0, name text)`,
			`create table nested_conn_parent_child (id integer primary key autoincrement, parent_id integer not null, child_id integer not null)`,
			`create table nested_conn_grandchildren (id integer primary key autoincrement, child_id integer not null default 0, name text)`,
			`create table nested_conn_direct_children (id integer primary key autoincrement, parent_id integer not null default 0, name text)`,
		)
		_, err := q.Exec(`insert into nested_conn_parents (id, target_type, target_id, name) values (1, 'nested_child', 1, ?)`, label+"_parent")
		require.NoError(t, err)
		_, err = q.Exec(`insert into nested_conn_throughs (id, parent_id) values (1, 1)`)
		require.NoError(t, err)
		_, err = q.Exec(`insert into nested_conn_children (id, parent_id, through_id, name) values (1, 1, 1, ?)`, label+"_child")
		require.NoError(t, err)
		_, err = q.Exec(`insert into nested_conn_parent_child (id, parent_id, child_id) values (1, 1, 1)`)
		require.NoError(t, err)
		_, err = q.Exec(`insert into nested_conn_grandchildren (id, child_id, name) values (1, 1, ?)`, label+"_grandchild")
		require.NoError(t, err)
		_, err = q.Exec(`insert into nested_conn_direct_children (id, parent_id, name) values (1, 1, ?)`, label+"_direct")
		require.NoError(t, err)
	}

	seed(orm, "default")
	seed(orm.Connection("conn1"), "conn1")
	seed(orm.Connection("conn2"), "conn2")
	seed(orm.Connection("second_connection"), "second_connection")

	// 1. Parent (conn1) -> With("Child.Grandchild", "Children.Grandchildren", "Many2Many.Grandchild",
	//    "ThroughChildren.Grandchild", "Target.Grandchild", "DirectChild"):
	//    Parent & DirectChild read from conn1, Child / Many2Many / ThroughChildren / MorphTo Target
	//    read from conn2, and Grandchild (declaring no Connection()) inherits Child's conn2.
	eagerParent, err := orm.Query[nestedConnParent]().
		With(
			"Child.Grandchild",
			"Children.Grandchildren",
			"Many2Many.Grandchild",
			"ThroughChildren.Grandchild",
			"Target.Grandchild",
			"DirectChild",
		).
		Where("id", 1).
		First()
	require.NoError(t, err)
	require.NotNil(t, eagerParent)
	assert.Equal(t, "conn1_parent", eagerParent.Name)
	require.NotNil(t, eagerParent.Child)
	assert.Equal(t, "conn2_child", eagerParent.Child.Name)
	require.NotNil(t, eagerParent.Child.Grandchild)
	assert.Equal(t, "conn2_grandchild", eagerParent.Child.Grandchild.Name)
	require.Len(t, eagerParent.Children, 1)
	assert.Equal(t, "conn2_child", eagerParent.Children[0].Name)
	require.Len(t, eagerParent.Children[0].Grandchildren, 1)
	assert.Equal(t, "conn2_grandchild", eagerParent.Children[0].Grandchildren[0].Name)
	require.Len(t, eagerParent.Many2Many, 1)
	assert.Equal(t, "conn2_child", eagerParent.Many2Many[0].Name)
	require.NotNil(t, eagerParent.Many2Many[0].Grandchild)
	assert.Equal(t, "conn2_grandchild", eagerParent.Many2Many[0].Grandchild.Name)
	require.Len(t, eagerParent.ThroughChildren, 1)
	assert.Equal(t, "conn2_child", eagerParent.ThroughChildren[0].Name)
	require.NotNil(t, eagerParent.ThroughChildren[0].Grandchild)
	assert.Equal(t, "conn2_grandchild", eagerParent.ThroughChildren[0].Grandchild.Name)
	morphChild, ok := eagerParent.Target.(*nestedConnChild)
	require.True(t, ok)
	assert.Equal(t, "conn2_child", morphChild.Name)
	require.NotNil(t, morphChild.Grandchild)
	assert.Equal(t, "conn2_grandchild", morphChild.Grandchild.Name)
	require.NotNil(t, eagerParent.DirectChild)
	assert.Equal(t, "conn1_direct", eagerParent.DirectChild.Name)

	// 2. Lazy Load and Related from default orm.Query() onto a Parent declaring conn1:
	//    Load resolves Parent's conn1 for DirectChild while Child -> Grandchild resolves onto conn2.
	lazyParent := nestedConnParent{ID: 1, TargetType: "nested_child", TargetID: 1}
	require.NoError(t, orm.Query[nestedConnParent]().Load(&lazyParent, "Child.Grandchild", "DirectChild"))
	require.NotNil(t, lazyParent.Child)
	assert.Equal(t, "conn2_child", lazyParent.Child.Name)
	require.NotNil(t, lazyParent.Child.Grandchild)
	assert.Equal(t, "conn2_grandchild", lazyParent.Child.Grandchild.Name)
	require.NotNil(t, lazyParent.DirectChild)
	assert.Equal(t, "conn1_direct", lazyParent.DirectChild.Name)

	relatedDirect, err := orm.HasOne[nestedConnDirectChild](&lazyParent, "DirectChild").First()
	require.NoError(t, err)
	require.NotNil(t, relatedDirect)
	assert.Equal(t, "conn1_direct", relatedDirect.Name)

	// 3. Explicit orm.Connection("second_connection") override is NEVER clobbered:
	//    No-connection Parent and DirectChild stay on "second_connection" even when loaded alongside
	//    Child ("conn2") -> Grandchild (no Connection(), inherits "conn2").
	secondEager, err := orm.Connection("second_connection").Query[nestedNoConnParent]().
		With("Child.Grandchild", "DirectChild").
		Where("id", 1).
		First()
	require.NoError(t, err)
	require.NotNil(t, secondEager)
	assert.Equal(t, "second_connection_parent", secondEager.Name)
	require.NotNil(t, secondEager.Child)
	assert.Equal(t, "conn2_child", secondEager.Child.Name)
	require.NotNil(t, secondEager.Child.Grandchild)
	assert.Equal(t, "conn2_grandchild", secondEager.Child.Grandchild.Name)
	require.NotNil(t, secondEager.DirectChild)
	assert.Equal(t, "second_connection_direct", secondEager.DirectChild.Name)

	secondLazy := nestedNoConnParent{ID: 1}
	require.NoError(t, orm.Connection("second_connection").Query[nestedNoConnParent]().Load(&secondLazy, "Child.Grandchild", "DirectChild"))
	require.NotNil(t, secondLazy.Child)
	assert.Equal(t, "conn2_child", secondLazy.Child.Name)
	require.NotNil(t, secondLazy.Child.Grandchild)
	assert.Equal(t, "conn2_grandchild", secondLazy.Child.Grandchild.Name)
	require.NotNil(t, secondLazy.DirectChild)
	assert.Equal(t, "second_connection_direct", secondLazy.DirectChild.Name)

	secondRelatedDirect, err := orm.Connection("second_connection").HasOne[nestedConnDirectChild](&secondLazy, "DirectChild").First()
	require.NoError(t, err)
	require.NotNil(t, secondRelatedDirect)
	assert.Equal(t, "second_connection_direct", secondRelatedDirect.Name)

	// 4. Explicit orm.Connection("second_connection") override MUST ALSO override a model's own
	//    Connection() ("conn1" on nestedConnParent), while child relations declaring their own
	//    Connection() ("conn2" on Child) still load from "conn2" and transactions stay pinned to
	//    "second_connection".
	explicitOverModelConn, err := orm.Connection("second_connection").Query[nestedConnParent]().
		With("Child.Grandchild", "DirectChild").
		Where("id", 1).
		First()
	require.NoError(t, err)
	require.NotNil(t, explicitOverModelConn)
	assert.Equal(t, "second_connection_parent", explicitOverModelConn.Name)
	require.NotNil(t, explicitOverModelConn.DirectChild)
	assert.Equal(t, "second_connection_direct", explicitOverModelConn.DirectChild.Name)
	require.NotNil(t, explicitOverModelConn.Child)
	assert.Equal(t, "conn2_child", explicitOverModelConn.Child.Name)
	require.NotNil(t, explicitOverModelConn.Child.Grandchild)
	assert.Equal(t, "conn2_grandchild", explicitOverModelConn.Child.Grandchild.Name)

	sentinelErr := assert.AnError
	err = orm.Connection("second_connection").Transaction(func(tx *contractsorm.Tx) error {
		created := &nestedConnParent{Name: "tx_second_conn_parent"}
		if createErr := tx.Query[nestedConnParent]().Create(created); createErr != nil {
			return createErr
		}
		direct := &nestedConnDirectChild{ParentID: created.ID, Name: "tx_second_conn_direct"}
		if createErr := tx.Query[nestedConnDirectChild]().Create(direct); createErr != nil {
			return createErr
		}
		// Inside tx, row is visible on second_connection and absent on conn1.
		inTx, findErr := tx.Query[nestedConnParent]().Find(created.ID)
		if findErr != nil {
			return findErr
		}
		require.NotNil(t, inTx)
		assert.Equal(t, "tx_second_conn_parent", inTx.Name)

		conn1Count, countErr := orm.Connection("conn1").Query[nestedConnParent]().Where("name", "tx_second_conn_parent").Count()
		if countErr != nil {
			return countErr
		}
		assert.Zero(t, conn1Count)
		return sentinelErr
	})
	require.ErrorIs(t, err, sentinelErr)

	rolledBackCount, err := orm.Connection("second_connection").Query[nestedConnParent]().Where("name", "tx_second_conn_parent").Count()
	require.NoError(t, err)
	assert.Zero(t, rolledBackCount)

	// 5. S-C1: Cross-connection MorphTo Associate & Dissociate must persist parent updates on the
	//    parent's connection ("second_connection"), NEVER on the related child's connection ("conn2")
	//    or the parent model's overridden Connection() ("conn1").
	childOnConn2 := &nestedConnChild{ID: 77, Name: "conn2_target_77"}
	require.NoError(t, orm.Connection("conn2").Query[nestedConnChild]().Create(childOnConn2))

	require.NoError(t, orm.Connection("second_connection").MorphTo[nestedConnChild](explicitOverModelConn, "Target").Dissociate())
	afterDissocSecond, err := orm.Connection("second_connection").Query[nestedConnParent]().Find(1)
	require.NoError(t, err)
	require.NotNil(t, afterDissocSecond)
	assert.Zero(t, afterDissocSecond.TargetID)
	assert.Empty(t, afterDissocSecond.TargetType)

	// conn1 row 1 must remain untouched.
	untouchedConn1, err := orm.Connection("conn1").Query[nestedConnParent]().Find(1)
	require.NoError(t, err)
	require.NotNil(t, untouchedConn1)
	assert.Equal(t, uint64(1), untouchedConn1.TargetID)

	require.NoError(t, orm.Connection("second_connection").MorphTo[nestedConnChild](afterDissocSecond, "Target").Associate(childOnConn2))
	afterAssocSecond, err := orm.Connection("second_connection").Query[nestedConnParent]().With("Target").Find(1)
	require.NoError(t, err)
	require.NotNil(t, afterAssocSecond)
	assert.Equal(t, uint64(77), afterAssocSecond.TargetID)
	assert.Equal(t, "nested_child", afterAssocSecond.TargetType)
	assocTarget, ok := afterAssocSecond.Target.(*nestedConnChild)
	require.True(t, ok)
	assert.Equal(t, "conn2_target_77", assocTarget.Name)
}
