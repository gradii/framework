package factory

// This file ports the applicable subset of Laravel's tests/Database/DatabaseEloquentFactoryTest.php
// (12.x) onto Goravel's minimal orm.Factory contract (database/factory: Count, Create,
// CreateQuietly, and Make).
//
// # Which Laravel calls map to which Go calls
//
// A model satisfies factory.Model by returning, from Factory(), a factory whose Definition() is the
// default attribute map keyed by Go field name; database/factory.FactoryImpl offers Count(n) /
// Create / CreateQuietly / Make over a query handle:
//
//   - new()->create() / new()->createOne() / times(n)->create()  ->  Create, with Count(n) for the counted form
//   - new()->create(['name' => ...]) / set('name', ...)->create()  ->  Create with an attribute map
//   - createMany(list)  ->  one Create per list record (the Go factory has no createMany)
//   - make() / makeOne()  ->  Make;  all()  ->  Find
//
// Laravel factory features outside Goravel's minimal contract — raw(), lazy(), sequences,
// has()/for()/hasAttached(), recycle(), afterMaking()/afterCreating() callbacks, withoutParents(),
// trashed(), insert(), and PHP class-name factory resolution — have no Go counterpart and are
// intentionally omitted rather than skipped.
//
// # SQL
//
// The corpus asserts behaviour, not compiled SQL: no test pins a SQL string. The oracle
// (.claude/laravel-oracle/oracle.php against illuminate/database v12.55.1) was nevertheless used to
// measure the statement a factory-created users row compiles to —
//
//	insert into "users" ("name", "options", "created_at", "updated_at") values (?, ?, ?, ?)
//
// — which is the column set the ported Create path writes: the definition's name/options plus the
// model's automatic timestamps. Laravel inserts one row per model (timed creations and createMany
// loop save()), and Count(n).Create(&slice) likewise executes one insert per row.

import (
	"testing"

	"github.com/brianvoe/gofakeit/v7"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsfactory "github.com/gradii/framework/contracts/database/factory"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
	frameworkfactory "github.com/gradii/framework/database/factory"
	"github.com/gradii/framework/support/carbon"
)

// --- models ------------------------------------------------------------------

// factoryUser ports FactoryTestUser's table shape: an auto-incrementing id, a name, nullable
// options and timestamps.
type factoryUser struct {
	ID        uint             `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name      string           `gorm:"column:name" db:"name"`
	Options   *string          `gorm:"column:options" db:"options"`
	CreatedAt *carbon.DateTime `gorm:"autoCreateTime;column:created_at" db:"created_at"`
	UpdatedAt *carbon.DateTime `gorm:"autoUpdateTime;column:updated_at" db:"updated_at"`
}

func (factoryUser) TableName() string { return "users" }

func (factoryUser) Factory() contractsfactory.Factory { return factoryUserFactory{} }

// factoryUserFactory ports FactoryTestUserFactory::definition(): a faker name and a null options.
type factoryUserFactory struct{}

func (factoryUserFactory) Definition() map[string]any {
	faker := gofakeit.New(0)

	return map[string]any{
		"Name":    faker.Name(),
		"Options": nil,
	}
}

// factorySchema mirrors the corpus setUp's createSchema() — the five tables every test in the
// Laravel suite migrates first, in sqlite DDL.
func factorySchema(t *testing.T, query contractsorm.Query) {
	t.Helper()

	runRelationSchema(t, query,
		`create table users (id integer primary key autoincrement, name varchar not null, options varchar null, created_at datetime null, updated_at datetime null)`,
		`create table posts (id integer primary key autoincrement, user_id integer not null, title varchar not null, deleted_at datetime null, created_at datetime null, updated_at datetime null)`,
		`create table comments (id integer primary key autoincrement, commentable_id integer not null, commentable_type varchar not null, user_id integer not null, body varchar not null, deleted_at datetime null, created_at datetime null, updated_at datetime null)`,
		`create table roles (id integer primary key autoincrement, name varchar not null, created_at datetime null, updated_at datetime null)`,
		`create table role_user (role_id integer not null, user_id integer not null, admin varchar not null default 'N')`,
	)
}

// --- ported tests -------------------------------------------------------------

// Ports test_basic_model_can_be_created: every creation form persists a model through the Go
// factory (create/createOne/set/createMany/times -> Create, with Count for the counted forms).
func TestFactory_BasicModelCanBeCreated(t *testing.T) {
	query := newRelationQuery(t)
	factorySchema(t, query)

	fa := frameworkfactory.NewFactoryImpl(cloneRelationQuery(t, query))

	// $user = FactoryTestUserFactory::new()->create();
	var user factoryUser
	require.NoError(t, fa.Create(&user))
	require.NotZero(t, user.ID, "create must persist the model and read the generated key back")

	// $user = FactoryTestUserFactory::new()->createOne();
	var userOne factoryUser
	require.NoError(t, fa.Create(&userOne))
	require.NotZero(t, userOne.ID)

	// $user = FactoryTestUserFactory::new()->create(['name' => 'Taylor Otwell']);
	var taylor factoryUser
	require.NoError(t, fa.Create(&taylor, map[string]any{"Name": "Taylor Otwell"}))
	assert.Equal(t, "Taylor Otwell", taylor.Name)

	// $user = FactoryTestUserFactory::new()->set('name', 'Taylor Otwell')->create();
	var setTaylor factoryUser
	require.NoError(t, fa.Create(&setTaylor, map[string]any{"Name": "Taylor Otwell"}))
	assert.Equal(t, "Taylor Otwell", setTaylor.Name)

	// $users = FactoryTestUserFactory::new()->createMany([['name' => 'Taylor Otwell'],
	// ['name' => 'Jeffrey Way']]);  The Go factory has no createMany: one Create per record is the
	// same persistence step Laravel loops, and the corpus asserts only the collection and its count.
	var many []factoryUser
	for _, name := range []string{"Taylor Otwell", "Jeffrey Way"} {
		var created factoryUser
		require.NoError(t, fa.Create(&created, map[string]any{"Name": name}))
		many = append(many, created)
	}
	require.Len(t, many, 2)
	require.NotZero(t, many[0].ID)

	// $users = FactoryTestUserFactory::new()->createMany(2);
	var counted []factoryUser
	require.NoError(t, fa.Count(2).Create(&counted))
	require.Len(t, counted, 2)
	require.NotZero(t, counted[0].ID)

	// $users = FactoryTestUserFactory::times(2)->createMany();  (asserted twice in the corpus)
	var twice []factoryUser
	require.NoError(t, fa.Count(2).Create(&twice))
	require.Len(t, twice, 2)
	require.NotZero(t, twice[0].ID)

	var twiceAgain []factoryUser
	require.NoError(t, fa.Count(2).Create(&twiceAgain))
	require.Len(t, twiceAgain, 2)
	require.NotZero(t, twiceAgain[0].ID)

	// $users = FactoryTestUserFactory::times(3)->createMany([two records]);  The list caps the
	// count, so two models are created; the port creates one model per record, the same rows.
	var capped []factoryUser
	for _, name := range []string{"Taylor Otwell", "Jeffrey Way"} {
		var created factoryUser
		require.NoError(t, fa.Create(&created, map[string]any{"Name": name}))
		capped = append(capped, created)
	}
	require.Len(t, capped, 2)
	require.NotZero(t, capped[0].ID)

	// $users = FactoryTestUserFactory::new()->createMany();
	var single []factoryUser
	require.NoError(t, fa.Create(&single))
	require.Len(t, single, 1)
	require.NotZero(t, single[0].ID)

	// $users = FactoryTestUserFactory::times(10)->create();
	var ten []factoryUser
	require.NoError(t, fa.Count(10).Create(&ten))
	require.Len(t, ten, 10)
}

// Ports test_make_creates_unpersisted_model_instance: Make fills a model from the definition
// without persisting it, so the table stays empty.
func TestFactory_MakeCreatesUnpersistedModelInstance(t *testing.T) {
	query := newRelationQuery(t)
	factorySchema(t, query)

	fa := frameworkfactory.NewFactoryImpl(cloneRelationQuery(t, query))

	// $user = FactoryTestUserFactory::new()->makeOne();
	var user factoryUser
	require.NoError(t, fa.Make(&user))
	assert.Zero(t, user.ID)
	assert.NotEmpty(t, user.Name)

	// $user = FactoryTestUserFactory::new()->make(['name' => 'Taylor Otwell']);
	var taylor factoryUser
	require.NoError(t, fa.Make(&taylor, map[string]any{"Name": "Taylor Otwell"}))
	assert.Equal(t, "Taylor Otwell", taylor.Name)

	// $this->assertCount(0, FactoryTestUser::all());
	var users []factoryUser
	require.NoError(t, cloneRelationQuery(t, query).Find(&users))
	assert.Len(t, users, 0)
}
