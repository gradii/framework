package eloquent_pivot

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasegorm "github.com/gradii/framework/database/gorm"
	relations "github.com/gradii/framework/database/gorm/relations"
	databaseorm "github.com/gradii/framework/database/orm"
)

// This file ports Laravel's tests/Integration/Database/EloquentPivotTest.php (12.x) onto the
// framework ORM: one Go test per Laravel test method, in corpus order, named
// TestEloquentPivot_<method without the test prefix>, running against a real sqlite database.
//
// # Mapping notes
//
//   - Hydrated many-to-many rows in Go populate typed Pivot structs declared on the related model
//     (ContributorPivot / CollaboratorPivot / SubscriptionPivot), while the PivotModel object
//     surface (GetKey, GetQueueableID, GetRelatedKey, GetForeignKey) lives on relations.Pivot as
//     constructed by BelongsToManyQuery.NewPivot / NewExistingPivot (mirroring Eloquent's
//     BelongsToMany::hydratePivotRelation -> newExistingPivot).
//   - Eloquent's `->using(PivotTestSubscription::class)` where PivotTestSubscription declares
//     `protected $attributes = ['status' => 'active']` is expressed via BelongsToManyQuery.Using
//     with a PivotFactory seeding default `status = "active"` underneath incoming attributes, proving
//     that declaration-level Many2Many.PivotValues (e.g. `status = "inactive"`) overrides the custom
//     pivot's default in both NewPivot and Attach.

// --- pivot structs & factories -----------------------------------------------

// epCollaboratorPivot ports PivotTestCollaborator (keyless `collaborators` pivot table).
type epCollaboratorPivot struct {
	UserID      uint64  `gorm:"column:user_id" db:"user_id"`
	ProjectID   uint64  `gorm:"column:project_id" db:"project_id"`
	Permissions *string `gorm:"column:permissions" db:"permissions"`
}

func (epCollaboratorPivot) TableName() string { return "collaborators" }

// epContributorPivot ports PivotTestContributor (incrementing `id` on `contributors` pivot table).
type epContributorPivot struct {
	ID          uint64  `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID      uint64  `gorm:"column:user_id" db:"user_id"`
	ProjectID   uint64  `gorm:"column:project_id" db:"project_id"`
	Permissions *string `gorm:"column:permissions" db:"permissions"`
}

func (epContributorPivot) TableName() string { return "contributors" }

// epSubscriptionPivot ports PivotTestSubscription (`subscriptions` pivot table with `status`).
type epSubscriptionPivot struct {
	UserID    uint64 `gorm:"column:user_id" db:"user_id"`
	ProjectID uint64 `gorm:"column:project_id" db:"project_id"`
	Status    string `gorm:"column:status" db:"status"`
}

func (epSubscriptionPivot) TableName() string { return "subscriptions" }

// epSubscriptionPivotFactory mirrors `->using(PivotTestSubscription::class)` with
// `protected $attributes = ['status' => 'active']`: default attributes sit underneath the
// attributes merged by NewPivot.
func epSubscriptionPivotFactory(builder relations.Builder) contractsorm.PivotFactory {
	return func(parent any, attributes map[string]any, table string, exists bool) (contractsorm.PivotModel, error) {
		merged := map[string]any{
			"status": "active",
		}
		for k, v := range attributes {
			merged[k] = v
		}
		return relations.FromRawAttributes(builder, parent, merged, table, exists)
	}
}

// --- models ------------------------------------------------------------------

// epUser ports Illuminate\Tests\Integration\Database\PivotTestUser.
type epUser struct {
	databaseorm.Timestamps
	ID    uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Email string `gorm:"column:email" db:"email"`

	CollaboratorPivot epCollaboratorPivot `gorm:"-" db:"-"`
	ContributorPivot  epContributorPivot  `gorm:"-" db:"-"`

	ActiveSubscriptions   []*epProject `gorm:"-" db:"-"`
	InactiveSubscriptions []*epProject `gorm:"-" db:"-"`
}

func (epUser) TableName() string { return "users" }

func (epUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"ActiveSubscriptions": contractsorm.Many2Many{
			Related:         &epProject{},
			Table:           "subscriptions",
			ForeignPivotKey: "user_id",
			RelatedPivotKey: "project_id",
			PivotField:      "Pivot",
			PivotValues: []contractsorm.PivotValue{
				{Column: "status", Value: "active"},
			},
			OnPivotQuery: func(q contractsorm.PivotQuery) contractsorm.PivotQuery {
				return q.Where("status", "active")
			},
		},
		"InactiveSubscriptions": contractsorm.Many2Many{
			Related:         &epProject{},
			Table:           "subscriptions",
			ForeignPivotKey: "user_id",
			RelatedPivotKey: "project_id",
			PivotField:      "Pivot",
			PivotValues: []contractsorm.PivotValue{
				{Column: "status", Value: "inactive"},
			},
			OnPivotQuery: func(q contractsorm.PivotQuery) contractsorm.PivotQuery {
				return q.Where("status", "inactive")
			},
		},
	}
}

// epProject ports Illuminate\Tests\Integration\Database\PivotTestProject.
type epProject struct {
	databaseorm.Timestamps
	ID   uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name string `gorm:"column:name" db:"name"`

	Pivot epSubscriptionPivot `gorm:"-" db:"-"`

	Collaborators []*epUser `gorm:"-" db:"-"`
	Contributors  []*epUser `gorm:"-" db:"-"`
}

func (epProject) TableName() string { return "projects" }

func (epProject) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Collaborators": contractsorm.Many2Many{
			Related:         &epUser{},
			Table:           "collaborators",
			ForeignPivotKey: "project_id",
			RelatedPivotKey: "user_id",
			PivotField:      "CollaboratorPivot",
		},
		"Contributors": contractsorm.Many2Many{
			Related:         &epUser{},
			Table:           "contributors",
			ForeignPivotKey: "project_id",
			RelatedPivotKey: "user_id",
			PivotField:      "ContributorPivot",
		},
	}
}

// --- schema ------------------------------------------------------------------

func epSetup(t *testing.T) *contractsorm.Tx {
	t.Helper()

	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table users (id integer primary key autoincrement, email varchar not null, created_at datetime null, updated_at datetime null)`,
		`create table projects (id integer primary key autoincrement, name varchar not null, created_at datetime null, updated_at datetime null)`,
		`create table collaborators (user_id integer not null, project_id integer not null, permissions text null)`,
		`create table contributors (id integer primary key autoincrement, user_id integer not null, project_id integer not null, permissions text null)`,
		`create table subscriptions (user_id integer not null, project_id integer not null, status varchar not null)`,
	)

	return tx
}

// --- ports of the corpus -----------------------------------------------------

func TestEloquentPivot_PivotConvenientHelperReturnExpectedResult(t *testing.T) {
	tx := epSetup(t)

	user := epUser{Email: "taylor@laravel.com"}
	require.NoError(t, tx.Query[epUser]().Create(&user))
	user2 := epUser{Email: "ralph@ralphschindler.com"}
	require.NoError(t, tx.Query[epUser]().Create(&user2))
	project := epProject{Name: "Test Project"}
	require.NoError(t, tx.Query[epProject]().Create(&project))

	require.NoError(t, tx.Many2Many[epUser](&project, "Contributors").Attach([]any{user.ID}))
	require.NoError(t, tx.Many2Many[epUser](&project, "Collaborators").Attach([]any{user2.ID}))

	require.NoError(t, tx.Query[epProject]().Load(&project, "Contributors"))
	require.Len(t, project.Contributors, 1)
	hydratedContributor := project.Contributors[0].ContributorPivot
	contributorAttrs := map[string]any{
		"id":         hydratedContributor.ID,
		"project_id": hydratedContributor.ProjectID,
		"user_id":    hydratedContributor.UserID,
	}
	if hydratedContributor.Permissions != nil {
		contributorAttrs["permissions"] = *hydratedContributor.Permissions
	}
	contributorModel, err := tx.Many2Many[epUser](&project, "Contributors").NewExistingPivot(contributorAttrs)
	require.NoError(t, err)
	contributorPivot, ok := contributorModel.(*relations.Pivot)
	require.True(t, ok)
	assert.EqualValues(t, 1, contributorPivot.GetKey())
	assert.EqualValues(t, 1, contributorPivot.GetQueueableID())
	assert.Equal(t, "user_id", contributorPivot.GetRelatedKey())
	assert.Equal(t, "project_id", contributorPivot.GetForeignKey())

	require.NoError(t, tx.Query[epProject]().Load(&project, "Collaborators"))
	require.Len(t, project.Collaborators, 1)
	hydratedCollaborator := project.Collaborators[0].CollaboratorPivot
	collaboratorAttrs := map[string]any{
		"project_id": hydratedCollaborator.ProjectID,
		"user_id":    hydratedCollaborator.UserID,
	}
	if hydratedCollaborator.Permissions != nil {
		collaboratorAttrs["permissions"] = *hydratedCollaborator.Permissions
	}
	collaboratorModel, err := tx.Many2Many[epUser](&project, "Collaborators").NewExistingPivot(collaboratorAttrs)
	require.NoError(t, err)
	collaboratorPivot, ok := collaboratorModel.(*relations.Pivot)
	require.True(t, ok)
	assert.Nil(t, collaboratorPivot.GetKey())
	assert.Equal(t, "project_id:1:user_id:2", collaboratorPivot.GetQueueableID())
	assert.Equal(t, "user_id", collaboratorPivot.GetRelatedKey())
	assert.Equal(t, "project_id", collaboratorPivot.GetForeignKey())
}

func TestEloquentPivot_PivotValuesCanBeSetFromRelationDefinition(t *testing.T) {
	tx := epSetup(t)
	builder, ok := tx.EngineQuery().(*databasegorm.OrmBuilder)
	require.True(t, ok)
	factory := epSubscriptionPivotFactory(builder)

	user := epUser{Email: "taylor@laravel.com"}
	require.NoError(t, tx.Query[epUser]().Create(&user))
	active := epProject{Name: "Active Project"}
	require.NoError(t, tx.Query[epProject]().Create(&active))
	inactive := epProject{Name: "Inactive Project"}
	require.NoError(t, tx.Query[epProject]().Create(&inactive))

	activePivot, err := tx.Many2Many[epProject](&user, "ActiveSubscriptions").
		Using(factory).
		NewPivot(nil, false)
	require.NoError(t, err)
	assert.Equal(t, "active", activePivot.Attributes()["status"])

	inactivePivot, err := tx.Many2Many[epProject](&user, "InactiveSubscriptions").
		Using(factory).
		NewPivot(nil, false)
	require.NoError(t, err)
	assert.Equal(t, "inactive", inactivePivot.Attributes()["status"])

	require.NoError(t, tx.Many2Many[epProject](&user, "ActiveSubscriptions").Attach([]any{active.ID}))
	require.NoError(t, tx.Many2Many[epProject](&user, "InactiveSubscriptions").Attach([]any{inactive.ID}))

	require.NoError(t, tx.Query[epUser]().Load(&user, "ActiveSubscriptions"))
	require.Len(t, user.ActiveSubscriptions, 1)
	assert.Equal(t, "active", user.ActiveSubscriptions[0].Pivot.Status)

	require.NoError(t, tx.Query[epUser]().Load(&user, "InactiveSubscriptions"))
	require.Len(t, user.InactiveSubscriptions, 1)
	assert.Equal(t, "inactive", user.InactiveSubscriptions[0].Pivot.Status)
}
