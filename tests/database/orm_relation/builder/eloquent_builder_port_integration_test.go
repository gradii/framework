package builder

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasegorm "github.com/gradii/framework/database/gorm"
	databaseorm "github.com/gradii/framework/database/orm"
)

type ebpIntOrder struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Customer string `gorm:"column:customer" db:"customer"`
	Amount   int64  `gorm:"column:amount" db:"amount"`
	Paid     bool   `gorm:"column:paid" db:"paid"`
}

func (ebpIntOrder) TableName() string { return "ebp_int_orders" }

type ebpIntNameFilter struct {
	Name string `gorm:"column:name"`
}

type ebpIntProfile struct {
	ID       uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Age      int     `gorm:"column:age" db:"age"`
	Bio      string  `gorm:"column:bio" db:"bio"`
	Name     string  `gorm:"column:name" db:"name"`
	Nickname *string `gorm:"column:nickname" db:"nickname"`
	Token    []byte  `gorm:"column:token" db:"token"`
}

func (ebpIntProfile) TableName() string { return "ebp_int_profiles" }

type ebpIntUser struct {
	ID         uint64                `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name       string                `gorm:"column:name" db:"name"`
	AuditNote  string                `gorm:"column:audit_note" db:"audit_note"`
	DeletedAt  databaseorm.DeletedAt `gorm:"column:deleted_at" db:"deleted_at"`
	Card       *ebpIntCard           `gorm:"-" db:"-"`
	LatestCard *ebpIntCard           `gorm:"-" db:"-"`
	Logo       *ebpIntLogo           `gorm:"-" db:"-"`
	LatestLogo *ebpIntLogo           `gorm:"-" db:"-"`
	FirstLeaf  *ebpIntLeaf           `gorm:"-" db:"-"`
	LatestLeaf *ebpIntLeaf           `gorm:"-" db:"-"`
}

func (ebpIntUser) TableName() string { return "ebp_int_users" }

func (ebpIntUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Card": contractsorm.HasOne{
			Related:    &ebpIntCard{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
		"LatestCard": contractsorm.HasOne{
			Related:    &ebpIntCard{},
			ForeignKey: "user_id",
			LocalKey:   "id",
			OnQuery: contractsorm.Rel[ebpIntCard](func(q contractsorm.Query[ebpIntCard]) contractsorm.Query[ebpIntCard] {
				return q.Clone().LatestOfMany()
			}),
		},
		"Logo": contractsorm.MorphOne{
			Related: &ebpIntLogo{},
			Name:    "logoable",
		},
		"LatestLogo": contractsorm.MorphOne{
			Related: &ebpIntLogo{},
			Name:    "logoable",
			OnQuery: contractsorm.Rel[ebpIntLogo](func(q contractsorm.Query[ebpIntLogo]) contractsorm.Query[ebpIntLogo] {
				return q.Clone().LatestOfMany()
			}),
		},
		"FirstLeaf": contractsorm.HasOneThrough{
			Related:        &ebpIntLeaf{},
			Through:        &ebpIntMid{},
			FirstKey:       "user_id",
			SecondKey:      "mid_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
		},
		"LatestLeaf": contractsorm.HasOneThrough{
			Related:        &ebpIntLeaf{},
			Through:        &ebpIntMid{},
			FirstKey:       "user_id",
			SecondKey:      "mid_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
			OnQuery: contractsorm.Rel[ebpIntLeaf](func(q contractsorm.Query[ebpIntLeaf]) contractsorm.Query[ebpIntLeaf] {
				return q.Clone().LatestOfMany()
			}),
		},
	}
}

type ebpIntCard struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID   uint64 `gorm:"column:user_id" db:"user_id"`
	Label    string `gorm:"column:label" db:"label"`
	Featured bool   `gorm:"column:featured" db:"featured"`
	Active   int    `gorm:"column:active" db:"active"`
}

func (ebpIntCard) TableName() string { return "ebp_int_cards" }

type ebpIntLogo struct {
	ID           uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	LogoableID   uint64 `gorm:"column:logoable_id" db:"logoable_id"`
	LogoableType string `gorm:"column:logoable_type" db:"logoable_type"`
	URL          string `gorm:"column:url" db:"url"`
	Featured     bool   `gorm:"column:featured" db:"featured"`
	Active       int    `gorm:"column:active" db:"active"`
}

func (ebpIntLogo) TableName() string { return "ebp_int_logos" }

type ebpIntMid struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID uint64 `gorm:"column:user_id" db:"user_id"`
}

func (ebpIntMid) TableName() string { return "ebp_int_mids" }

type ebpIntLeaf struct {
	ID       uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	MidID    uint64 `gorm:"column:mid_id" db:"mid_id"`
	Title    string `gorm:"column:title" db:"title"`
	Featured bool   `gorm:"column:featured" db:"featured"`
	Active   int    `gorm:"column:active" db:"active"`
}

func (ebpIntLeaf) TableName() string { return "ebp_int_leaves" }

func TestEloquentBuilderPortIntegration_RawAggregatesAndPagination(t *testing.T) {
	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table ebp_int_orders (id integer primary key autoincrement, customer text, amount integer, paid boolean)`,
	)

	seed := []ebpIntOrder{
		{Customer: "alice", Amount: 10, Paid: true},
		{Customer: "bob", Amount: 20, Paid: true},
		{Customer: "carol", Amount: 30, Paid: true},
		{Customer: "dave", Amount: 99, Paid: false},
	}
	for i := range seed {
		require.NoError(t, tx.Query[ebpIntOrder]().Create(&seed[i]))
	}

	raw := tx.Query[ebpIntOrder]().Raw("SELECT id, customer, amount FROM ebp_int_orders WHERE paid = ? ORDER BY id;", true)

	cnt, err := raw.Clone().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(3), cnt)

	var sum, minVal, maxVal int64
	require.NoError(t, raw.Clone().Sum("amount", &sum))
	assert.Equal(t, int64(60), sum)

	require.NoError(t, raw.Clone().Min("amount", &minVal))
	assert.Equal(t, int64(10), minVal)

	require.NoError(t, raw.Clone().Max("amount", &maxVal))
	assert.Equal(t, int64(30), maxVal)

	exists, err := raw.Clone().Exists()
	require.NoError(t, err)
	assert.True(t, exists)

	noMatch, err := tx.Query[ebpIntOrder]().Raw("SELECT id FROM ebp_int_orders WHERE amount > ?", 500).Exists()
	require.NoError(t, err)
	assert.False(t, noMatch)

	page, total, err := raw.Clone().Paginate(1, 2)
	require.NoError(t, err)
	assert.Equal(t, int64(3), total)
	// Raw SQL runs verbatim without adding LIMIT, while total is counted accurately from the derived table.
	assert.Len(t, page, 3)
}

func TestEloquentBuilderPortIntegration_FirstOrCreateCrossStructNilAndBinary(t *testing.T) {
	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table ebp_int_profiles (id integer primary key autoincrement, age integer, bio text, name text unique, nickname text, token blob)`,
	)

	// 1. Cross-struct FirstOrCreate miss + UpdateOrCreate hit.
	created, err := tx.Query[ebpIntProfile]().FirstOrCreate(ebpIntNameFilter{Name: "alice"}, map[string]any{"age": 25, "bio": "v1"})
	require.NoError(t, err)
	require.NotNil(t, created)
	assert.NotZero(t, created.ID)
	assert.Equal(t, "alice", created.Name)
	assert.Equal(t, 25, created.Age)

	updated, err := tx.Query[ebpIntProfile]().UpdateOrCreate(ebpIntNameFilter{Name: "alice"}, map[string]any{"bio": "v2"})
	require.NoError(t, err)
	require.NotNil(t, updated)
	assert.Equal(t, created.ID, updated.ID)
	assert.Equal(t, "v2", updated.Bio)

	// 2. WithAttributes overridden by explicit nil and []byte in lookup attributes.
	qWithPending := tx.Query[ebpIntProfile]().
		WithAttributes(map[string]any{"nickname": "guest", "age": 18}, false)
	binDest, err := qWithPending.FirstOrCreate(map[string]any{
		"name":     "bob",
		"nickname": nil,
		"token":    []byte{0xca, 0xfe, 0xba, 0xbe},
	})
	require.NoError(t, err)
	require.NotNil(t, binDest)
	assert.NotZero(t, binDest.ID)
	assert.Nil(t, binDest.Nickname)
	assert.Equal(t, []byte{0xca, 0xfe, 0xba, 0xbe}, binDest.Token)

	reloaded, err := tx.Query[ebpIntProfile]().Where("id", binDest.ID).First()
	require.NoError(t, err)
	require.NotNil(t, reloaded)
	assert.Nil(t, reloaded.Nickname, "persisted nickname column must be NULL")
	assert.Equal(t, []byte{0xca, 0xfe, 0xba, 0xbe}, reloaded.Token)
	assert.Equal(t, 18, reloaded.Age)
}

func TestEloquentBuilderPortIntegration_HooksScopesOnDeleteAndEagerLoads(t *testing.T) {
	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table ebp_int_users (id integer primary key autoincrement, name text, audit_note text, deleted_at datetime)`,
		`create table ebp_int_cards (id integer primary key autoincrement, user_id integer, label text, featured boolean, active integer)`,
		`create table ebp_int_logos (id integer primary key autoincrement, logoable_id integer, logoable_type text, url text, featured boolean, active integer)`,
		`create table ebp_int_mids (id integer primary key autoincrement, user_id integer)`,
		`create table ebp_int_leaves (id integer primary key autoincrement, mid_id integer, title text, featured boolean, active integer)`,
	)

	u1 := ebpIntUser{Name: "u1"}
	u2 := ebpIntUser{Name: "u2"}
	require.NoError(t, tx.Query[ebpIntUser]().Create(&u1))
	require.NoError(t, tx.Query[ebpIntUser]().Create(&u2))

	// Seed HasOne cards, MorphOne logos, and HasOneThrough mids/leaves.
	require.NoError(t, tx.Query[ebpIntCard]().Create(&ebpIntCard{UserID: u1.ID, Label: "c1_old", Active: 1}))
	require.NoError(t, tx.Query[ebpIntCard]().Create(&ebpIntCard{UserID: u1.ID, Label: "c1_new", Active: 1}))
	require.NoError(t, tx.Query[ebpIntCard]().Create(&ebpIntCard{UserID: 999, Label: "featured_inactive", Featured: true, Active: 0}))

	require.NoError(t, tx.Query[ebpIntLogo]().Create(&ebpIntLogo{LogoableID: u1.ID, LogoableType: "ebp_int_users", URL: "l1_old", Active: 1}))
	require.NoError(t, tx.Query[ebpIntLogo]().Create(&ebpIntLogo{LogoableID: u1.ID, LogoableType: "ebp_int_users", URL: "l1_new", Active: 1}))
	require.NoError(t, tx.Query[ebpIntLogo]().Create(&ebpIntLogo{LogoableID: 999, LogoableType: "otherType", URL: "featured_inactive", Featured: true, Active: 0}))

	m1 := ebpIntMid{UserID: u1.ID}
	mOther := ebpIntMid{UserID: 999}
	require.NoError(t, tx.Query[ebpIntMid]().Create(&m1))
	require.NoError(t, tx.Query[ebpIntMid]().Create(&mOther))
	require.NoError(t, tx.Query[ebpIntLeaf]().Create(&ebpIntLeaf{MidID: m1.ID, Title: "leaf_old", Active: 1}))
	require.NoError(t, tx.Query[ebpIntLeaf]().Create(&ebpIntLeaf{MidID: m1.ID, Title: "leaf_new", Active: 1}))
	require.NoError(t, tx.Query[ebpIntLeaf]().Create(&ebpIntLeaf{MidID: mOther.ID, Title: "leaf_featured_inactive", Featured: true, Active: 0}))

	t.Run("AfterQuery runs on Get (non-empty and empty), Chunk, Lazy, and skips First miss", func(t *testing.T) {
		ob := cloneEngineQuery(t, tx).Model(&ebpIntUser{}).(*databasegorm.OrmBuilder)
		emptySliceCalls := 0
		ob.AfterQuery(func(dest any) error {
			switch v := dest.(type) {
			case *[]ebpIntUser:
				if len(*v) == 0 {
					emptySliceCalls++
				}
				for i := range *v {
					(*v)[i].Name += "!"
				}
			case *ebpIntUser:
				v.Name += "!"
			}
			return nil
		})

		all, err := contractsorm.FromQuery[ebpIntUser](ob.Clone()).OrderBy("id").Get()
		require.NoError(t, err)
		require.Len(t, all, 2)
		assert.Equal(t, "u1!", all[0].Name)
		assert.Equal(t, "u2!", all[1].Name)

		none, err := contractsorm.FromQuery[ebpIntUser](ob.Clone()).Where("name", "nobody").Get()
		require.NoError(t, err)
		assert.Empty(t, none)
		assert.Equal(t, 1, emptySliceCalls)

		missCalls := 0
		obMiss := cloneEngineQuery(t, tx).Model(&ebpIntUser{}).(*databasegorm.OrmBuilder)
		obMiss.AfterQuery(func(any) error {
			missCalls++
			return nil
		})
		miss, err := contractsorm.FromQuery[ebpIntUser](obMiss).Where("name", "nobody").First()
		require.NoError(t, err)
		assert.Nil(t, miss)
		assert.Zero(t, missCalls)

		var chunkNames []string
		require.NoError(t, contractsorm.FromQuery[ebpIntUser](ob.Clone()).OrderBy("id").Chunk(1, func(page []ebpIntUser, _ int) error {
			for _, u := range page {
				chunkNames = append(chunkNames, u.Name)
			}
			return nil
		}))
		assert.Equal(t, []string{"u1!", "u2!"}, chunkNames)

		var lazyNames []string
		require.NoError(t, contractsorm.FromQuery[ebpIntUser](ob.Clone()).OrderBy("id").Lazy(func(lazyItem *ebpIntUser, _ int) error {
			lazyNames = append(lazyNames, lazyItem.Name)
			return nil
		}, 1))
		assert.Equal(t, []string{"u1!", "u2!"}, lazyNames)
	})

	t.Run("OnClone, WithoutEagerLoads, RemovedScopes, ToBase, and scope WithContext", func(t *testing.T) {
		ob := cloneEngineQuery(t, tx).Model(&ebpIntUser{}).With("Card").(*databasegorm.OrmBuilder)
		cloneTriggered := 0
		ob.OnClone(func(c contractsorm.EngineQuery) {
			cloneTriggered++
			c.Where("name", "u1")
		})

		cloned := ob.Clone().(*databasegorm.OrmBuilder)
		assert.Equal(t, 1, cloneTriggered)
		assert.Len(t, cloned.GetEagerLoads(), 1)
		cloned.WithoutEagerLoads()
		assert.Empty(t, cloned.GetEagerLoads())

		ctx := context.WithValue(context.Background(), struct{}{}, 1)
		scoped := cloned.Where("name", "u1").OrWhere("name", "u2").Scopes(func(sq contractsorm.EngineQuery) contractsorm.EngineQuery {
			return sq.(*databasegorm.OrmBuilder).WithContext(ctx).Where("id", u2.ID)
		}).RemoveScope(contractsorm.SoftDeletingScope).(*databasegorm.OrmBuilder)
		assert.Contains(t, scoped.RemovedScopes(), contractsorm.SoftDeletingScope)
		assert.Equal(t, 1, cloneTriggered, "WithContext inside scope must not trigger user OnClone")

		var matched []ebpIntUser
		require.NoError(t, scoped.Get(&matched))
		require.Len(t, matched, 1)
		assert.Equal(t, u2.ID, matched[0].ID)

		baseSQL, baseBindings := scoped.ToBase().ToSelectSQL()
		assert.Contains(t, baseSQL, `from "ebp_int_users"`)
		assert.Len(t, baseBindings, 4)
	})

	t.Run("OnDelete custom interceptor survives trashed modifiers and runs on live SQLite", func(t *testing.T) {
		ob := cloneEngineQuery(t, tx).Model(&ebpIntUser{}).(*databasegorm.OrmBuilder)
		ob.OnDelete(func(dq contractsorm.EngineQuery) (*contractsdb.Result, error) {
			cnt, err := dq.Count()
			if err != nil {
				return nil, err
			}
			if cnt == 0 {
				return &contractsdb.Result{}, nil
			}
			return dq.Update("audit_note", "intercepted")
		})

		res, err := ob.Clone().WithTrashed().WithoutTrashed().Delete(&ebpIntUser{ID: u1.ID})
		require.NoError(t, err)
		assert.Equal(t, int64(1), res.RowsAffected)

		check, err := tx.Query[ebpIntUser]().Where("id", u1.ID).First()
		require.NoError(t, err)
		require.NotNil(t, check)
		assert.Equal(t, "intercepted", check.AuditNote)
		assert.False(t, check.DeletedAt.Valid, "row must not be soft-deleted when custom OnDelete intercepted")
	})

	t.Run("Eager loading HasOne, MorphOne, and HasOneThrough with OrWhere+Scopes and OfMany", func(t *testing.T) {
		loaded, err := tx.Query[ebpIntUser]().
			OrderBy("id").
			WithRel[ebpIntCard]("Card", func(cq contractsorm.Query[ebpIntCard]) contractsorm.Query[ebpIntCard] {
				return cq.OrWhere("featured", true).Scopes(func(sq contractsorm.Query[ebpIntCard]) contractsorm.Query[ebpIntCard] {
					return sq.Where("active", 1)
				})
			}).
			With("LatestCard").
			WithRel[ebpIntLogo]("Logo", func(cq contractsorm.Query[ebpIntLogo]) contractsorm.Query[ebpIntLogo] {
				return cq.OrWhere("featured", true).Scopes(func(sq contractsorm.Query[ebpIntLogo]) contractsorm.Query[ebpIntLogo] {
					return sq.Where("active", 1)
				})
			}).
			With("LatestLogo").
			WithRel[ebpIntLeaf]("FirstLeaf", func(cq contractsorm.Query[ebpIntLeaf]) contractsorm.Query[ebpIntLeaf] {
				return cq.OrWhere("featured", true).Scopes(func(sq contractsorm.Query[ebpIntLeaf]) contractsorm.Query[ebpIntLeaf] {
					return sq.Where("active", 1)
				})
			}).
			With("LatestLeaf").
			Get()
		require.NoError(t, err)
		require.Len(t, loaded, 2)

		// u1 gets active rows; inactive featured rows (active=0) must be excluded by the outer AND scope!
		require.NotNil(t, loaded[0].Card)
		assert.Equal(t, 1, loaded[0].Card.Active)
		require.NotNil(t, loaded[0].LatestCard)
		assert.Equal(t, "c1_new", loaded[0].LatestCard.Label)

		require.NotNil(t, loaded[0].Logo)
		assert.Equal(t, 1, loaded[0].Logo.Active)
		require.NotNil(t, loaded[0].LatestLogo)
		assert.Equal(t, "l1_new", loaded[0].LatestLogo.URL)

		require.NotNil(t, loaded[0].FirstLeaf)
		assert.Equal(t, 1, loaded[0].FirstLeaf.Active)
		require.NotNil(t, loaded[0].LatestLeaf)
		assert.Equal(t, "leaf_new", loaded[0].LatestLeaf.Title)

		// u2 has no related rows; had OrWhere leaked past `AND active = 1`, featured_inactive would have matched or errored.
		assert.Nil(t, loaded[1].Card)
		assert.Nil(t, loaded[1].LatestCard)
		assert.Nil(t, loaded[1].Logo)
		assert.Nil(t, loaded[1].LatestLogo)
		assert.Nil(t, loaded[1].FirstLeaf)
		assert.Nil(t, loaded[1].LatestLeaf)
	})
}
