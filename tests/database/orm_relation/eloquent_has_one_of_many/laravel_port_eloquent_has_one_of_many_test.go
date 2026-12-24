package eloquent_has_one_of_many

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
	"github.com/gradii/framework/support/carbon"
)

// This file ports Laravel's tests/Integration/Database/EloquentHasOneOfManyTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, in corpus order, named
// TestEloquentHasOneOfMany_<method without the test prefix>, running against a real sqlite database.

// --- models ------------------------------------------------------------------

// ehoomUser ports Illuminate\Tests\Integration\Database\EloquentHasOneOfManyTest\User.
type ehoomUser struct {
	ID uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`

	LatestLogin                     *ehoomLogin   `gorm:"-" db:"-"`
	States                          []*ehoomState `gorm:"-" db:"-"`
	LatestUpdatedState              *ehoomState   `gorm:"-" db:"-"`
	OldestUpdatedState              *ehoomState   `gorm:"-" db:"-"`
	LatestUpdatedLatestCreatedState *ehoomState   `gorm:"-" db:"-"`
	OldestUpdatedOldestCreatedState *ehoomState   `gorm:"-" db:"-"`
}

func (ehoomUser) TableName() string { return "users" }

func (ehoomUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"LatestLogin": contractsorm.HasOne{
			Related:    &ehoomLogin{},
			ForeignKey: "user_id",
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.OfMany("", "")
			},
		},
		"States": contractsorm.HasMany{
			Related:    &ehoomState{},
			ForeignKey: "user_id",
		},
		"LatestUpdatedState": contractsorm.HasOne{
			Related:    &ehoomState{},
			ForeignKey: "user_id",
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.OfMany("updated_at", "max")
			},
		},
		"OldestUpdatedState": contractsorm.HasOne{
			Related:    &ehoomState{},
			ForeignKey: "user_id",
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.OfMany("updated_at", "min")
			},
		},
		"LatestUpdatedLatestCreatedState": contractsorm.HasOne{
			Related:    &ehoomState{},
			ForeignKey: "user_id",
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.OfManyColumns([]contractsorm.OfManyColumn{
					{Column: "updated_at", Aggregate: "max"},
					{Column: "created_at", Aggregate: "max"},
				})
			},
		},
		"OldestUpdatedOldestCreatedState": contractsorm.HasOne{
			Related:    &ehoomState{},
			ForeignKey: "user_id",
			OnQuery: func(q contractsorm.Query) contractsorm.Query {
				return q.OfManyColumns([]contractsorm.OfManyColumn{
					{Column: "updated_at", Aggregate: "min"},
					{Column: "created_at", Aggregate: "min"},
				})
			},
		},
	}
}

// ehoomLogin ports Illuminate\Tests\Integration\Database\EloquentHasOneOfManyTest\Login.
type ehoomLogin struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID uint64 `gorm:"column:user_id" db:"user_id"`
}

func (ehoomLogin) TableName() string { return "logins" }

// ehoomState ports Illuminate\Tests\Integration\Database\EloquentHasOneOfManyTest\State.
type ehoomState struct {
	databaseorm.Timestamps
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	State  string `gorm:"column:state" db:"state"`
	Type   string `gorm:"column:type" db:"type"`
	UserID uint64 `gorm:"column:user_id" db:"user_id"`
}

func (ehoomState) TableName() string { return "states" }

// ehoomLoginObserver counts retrieved events fired for ehoomLogin, mirroring
// `User::getEventDispatcher()->listen('eloquent.retrieved:*', ...)`.
type ehoomLoginObserver struct {
	retrieved *int
}

func (ehoomLoginObserver) Created(contractsorm.Event) error      { return nil }
func (ehoomLoginObserver) Updated(contractsorm.Event) error      { return nil }
func (ehoomLoginObserver) Deleted(contractsorm.Event) error      { return nil }
func (ehoomLoginObserver) ForceDeleted(contractsorm.Event) error { return nil }
func (o *ehoomLoginObserver) Retrieved(contractsorm.Event) error {
	*o.retrieved++
	return nil
}

// --- schema ------------------------------------------------------------------

func ehoomSetup(t *testing.T) contractsorm.Query {
	t.Helper()

	query := newRelationQuery(t)
	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement)`,
		`create table logins (id integer primary key autoincrement, user_id integer not null)`,
		`create table states (id integer primary key autoincrement, state varchar not null, type varchar not null, user_id integer not null, created_at datetime null, updated_at datetime null)`,
	)

	return query
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentHasOneOfMany_ItOnlyEagerLoadsRequiredModels(t *testing.T) {
	query := ehoomSetup(t)

	retrievedLogins := 0
	withObserver, ok := query.(contractsorm.QueryWithObserver)
	require.True(t, ok, "the ORM query must support Observe")
	withObserver.Observe(&ehoomLogin{}, &ehoomLoginObserver{retrieved: &retrievedLogins})

	user1 := ehoomUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user1))
	require.NoError(t, cloneRelationQuery(t, query).Related(&user1, "LatestLogin").(contractsorm.HasOneRelation).Create(&ehoomLogin{}))
	require.NoError(t, cloneRelationQuery(t, query).Related(&user1, "LatestLogin").(contractsorm.HasOneRelation).Create(&ehoomLogin{}))

	user2 := ehoomUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user2))
	require.NoError(t, cloneRelationQuery(t, query).Related(&user2, "LatestLogin").(contractsorm.HasOneRelation).Create(&ehoomLogin{}))
	require.NoError(t, cloneRelationQuery(t, query).Related(&user2, "LatestLogin").(contractsorm.HasOneRelation).Create(&ehoomLogin{}))

	var users []ehoomUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ehoomUser{}).With("LatestLogin").Get(&users))
	require.Len(t, users, 2)
	require.NotNil(t, users[0].LatestLogin)
	require.NotNil(t, users[1].LatestLogin)

	assert.Equal(t, 2, retrievedLogins)
}

func TestEloquentHasOneOfMany_ItGetsCorrectResultUsingAtLeastTwoAggregatesDistinctFromId(t *testing.T) {
	query := ehoomSetup(t)

	user := ehoomUser{}
	require.NoError(t, cloneRelationQuery(t, query).Create(&user))

	latestState := ehoomState{
		State: "state",
		Type:  "type",
		Timestamps: databaseorm.Timestamps{
			CreatedAt: carbon.NewDateTime(carbon.Parse("2023-01-01 00:00:00")),
			UpdatedAt: carbon.NewDateTime(carbon.Parse("2023-01-03 00:00:00")),
		},
	}
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "States").(contractsorm.HasManyRelation).Create(&latestState))

	oldestState := ehoomState{
		State: "state",
		Type:  "type",
		Timestamps: databaseorm.Timestamps{
			CreatedAt: carbon.NewDateTime(carbon.Parse("2023-01-01 00:00:00")),
			UpdatedAt: carbon.NewDateTime(carbon.Parse("2023-01-02 00:00:00")),
		},
	}
	require.NoError(t, cloneRelationQuery(t, query).Related(&user, "States").(contractsorm.HasManyRelation).Create(&oldestState))

	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "OldestUpdatedState"))
	require.NoError(t, cloneRelationQuery(t, query).Load(&user, "OldestUpdatedOldestCreatedState"))
	require.NotNil(t, user.OldestUpdatedState)
	require.NotNil(t, user.OldestUpdatedOldestCreatedState)
	assert.Equal(t, oldestState.ID, user.OldestUpdatedState.ID)
	assert.Equal(t, oldestState.ID, user.OldestUpdatedOldestCreatedState.ID)

	var users []ehoomUser
	require.NoError(t, cloneRelationQuery(t, query).Model(&ehoomUser{}).
		With("LatestUpdatedState", "LatestUpdatedLatestCreatedState").
		Get(&users))
	require.Len(t, users, 1)
	require.NotNil(t, users[0].LatestUpdatedState)
	require.NotNil(t, users[0].LatestUpdatedLatestCreatedState)
	assert.Equal(t, latestState.ID, users[0].LatestUpdatedState.ID)
	assert.Equal(t, latestState.ID, users[0].LatestUpdatedLatestCreatedState.ID)
}
