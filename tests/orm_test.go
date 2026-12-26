package tests

import (
	"context"
	"errors"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
	"github.com/stretchr/testify/suite"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databasedb "github.com/gradii/framework/database/db"
	frameworkerrors "github.com/gradii/framework/errors"
	"github.com/gradii/postgres"
	"github.com/gradii/sqlite"
)

type OrmSuite struct {
	suite.Suite
	orm               *contractsorm.Orm
	defaultConnection string
	queries           map[string]*TestQuery
}

func TestOrmSuite(t *testing.T) {
	t.Parallel()
	suite.Run(t, &OrmSuite{
		queries: make(map[string]*TestQuery),
	})
}

func (s *OrmSuite) SetupSuite() {
	s.defaultConnection = postgres.Name
	s.queries = NewTestQueryBuilder().All("", false)
}

func (s *OrmSuite) SetupTest() {
	for _, query := range s.queries {
		query.CreateTable(TestTableRoles)
	}

	s.orm = newOrm(s.queries[s.defaultConnection], s.queries)
}

func (s *OrmSuite) TearDownSuite() {
	if s.queries[sqlite.Name] != nil {
		docker, err := s.queries[sqlite.Name].Driver().Docker()
		s.NoError(err)
		s.NoError(docker.Shutdown())
	}
}

func (s *OrmSuite) TestConnection() {
	for connection := range s.queries {
		orm := s.orm.Connection(connection)
		s.NotNil(orm)
		s.Equal(connection, orm.Name())
		s.Equal(s.queries[connection].Driver().Pool().Writers[0].Database, orm.DatabaseName())
	}
}

func TestOrmConnectionConcurrentSafe(t *testing.T) {
	postgresTestQuery := NewTestQueryBuilder().Postgres("", false)
	sqliteTestQuery := NewTestQueryBuilder().Sqlite("", false)

	docker, err := sqliteTestQuery.Driver().Docker()
	require.NoError(t, err)
	defer func() {
		require.NoError(t, docker.Shutdown())
	}()

	sqliteConfig := sqliteTestQuery.Driver().Pool().Writers[0]
	sqliteConnection := sqliteConfig.Connection
	postgresConnection := postgresTestQuery.Driver().Pool().Writers[0].Connection

	mockDatabaseConfig(postgresTestQuery.MockConfig(), sqliteConfig)

	schema := newSchema(postgresTestQuery, map[string]*TestQuery{
		postgresConnection: postgresTestQuery,
	})

	n := 20
	var wg sync.WaitGroup
	wg.Add(n)

	var mu sync.Mutex
	results := make([]*contractsorm.Orm, 0, n)

	start := make(chan struct{})
	for i := 0; i < n; i++ {
		go func() {
			<-start
			defer wg.Done()
			orm := schema.Orm().Connection(sqliteConnection)
			mu.Lock()
			results = append(results, orm)
			mu.Unlock()
		}()
	}

	close(start)
	wg.Wait()

	require.Len(t, results, n)
	for _, orm := range results {
		require.NotNil(t, orm)
		require.Equal(t, sqliteConnection, orm.Name())
		require.Equal(t, sqliteConfig.Database, orm.DatabaseName())
	}
}

func (s *OrmSuite) TestDB() {
	db, err := s.orm.DB()
	s.NotNil(db)
	s.Nil(err)

	for connection := range s.queries {
		db, err := s.orm.Connection(connection).DB()
		s.NotNil(db)
		s.Nil(err)
	}
}

func (s *OrmSuite) TestQuery() {
	s.NotNil(s.orm.Query[Role]())

	s.NotPanics(func() {
		for i := 0; i < 5; i++ {
			go func() {
				_, _ = s.orm.Query[Role]().Find(1)
			}()
		}
	})

	for connection := range s.queries {
		s.NotNil(s.orm.Connection(connection).Query[Role]())
	}
}

func (s *OrmSuite) TestQueryLog() {
	ctx := databasedb.EnableQueryLog(context.Background())

	role := Role{Name: "query_log_product"}
	s.NoError(s.orm.WithContext(ctx).Query[Role]().Create(&role))
	s.True(role.ID > 0)

	role1, err := s.orm.WithContext(ctx).Query[Role]().Where("name", "query_log_product").First()
	s.NoError(err)
	s.Require().NotNil(role1)
	s.True(role1.ID > 0)

	queryLogs := databasedb.GetQueryLog(ctx)
	s.Require().Equal(2, len(queryLogs))
	s.Contains(queryLogs[0].Query, "insert into \"roles\" (\"created_at\", \"name\", \"updated_at\") values ('")
	s.Contains(queryLogs[0].Query, "'query_log_product', '")
	s.True(queryLogs[0].Time > 0)
	s.Equal("select * from \"roles\" where \"name\" = 'query_log_product' limit 1", queryLogs[1].Query)
	s.True(queryLogs[1].Time > 0)

	ctx = databasedb.DisableQueryLog(ctx)

	role2 := Role{Name: "query_log_product2"}
	s.NoError(s.orm.WithContext(ctx).Query[Role]().Create(&role2))

	queryLogs = databasedb.GetQueryLog(ctx)
	s.Equal(0, len(queryLogs))
}

func (s *OrmSuite) TestFactory() {
	s.NotNil(s.orm.Factory())

	for connection := range s.queries {
		s.NotNil(s.orm.Connection(connection).Factory())
	}
}

func (s *OrmSuite) TestObserve() {
	s.orm.Observe(Role{}, &UserObserver{})

	for connection := range s.queries {
		role := Role{Name: "observer_name"}
		s.EqualError(s.orm.Connection(connection).Query[Role]().Create(&role), "error")
	}
}

func (s *OrmSuite) TestTransactionSuccess() {
	for connection := range s.queries {
		role := Role{Name: "transaction_success_role", Avatar: "transaction_success_avatar"}
		role1 := Role{Name: "transaction_success_role1", Avatar: "transaction_success_avatar1"}
		s.Nil(s.orm.Connection(connection).Transaction(func(tx *contractsorm.Tx) error {
			s.Nil(tx.Query[Role]().Create(&role))
			s.Nil(tx.Query[Role]().Create(&role1))

			return nil
		}))

		role2, err := s.orm.Connection(connection).Query[Role]().Find(role.ID)
		s.Nil(err)
		s.NotNil(role2)
		role3, err := s.orm.Connection(connection).Query[Role]().Find(role1.ID)
		s.Nil(err)
		s.NotNil(role3)
	}
}

func (s *OrmSuite) TestTransactionError() {
	for connection := range s.queries {
		s.NotNil(s.orm.Connection(connection).Transaction(func(tx *contractsorm.Tx) error {
			role := Role{Name: "transaction_error_role", Avatar: "transaction_error_avatar"}
			s.Nil(tx.Query[Role]().Create(&role))

			role1 := Role{Name: "transaction_error_role1", Avatar: "transaction_error_avatar1"}
			s.Nil(tx.Query[Role]().Create(&role1))

			return errors.New("error")
		}))

		roles, err := s.orm.Connection(connection).Query[Role]().Get()
		s.Nil(err)
		s.Equal(0, len(roles))
	}
}

func (s *OrmSuite) TestTransactionPanic() {
	for connection := range s.queries {
		err := s.orm.Connection(connection).Transaction(func(tx *contractsorm.Tx) error {
			role := Role{Name: "transaction_error_role", Avatar: "transaction_error_avatar"}
			s.Nil(tx.Query[Role]().Create(&role))

			role1 := Role{Name: "transaction_error_role1", Avatar: "transaction_error_avatar1"}
			s.Nil(tx.Query[Role]().Create(&role1))

			panic(1)
		})

		s.Equal(frameworkerrors.DatabaseTransactionPanic.Args(1), err)

		roles, err := s.orm.Connection(connection).Query[Role]().Get()
		s.Nil(err)
		s.Equal(0, len(roles))
	}
}

func (s *OrmSuite) TestWithContext() {
	s.orm.Observe(Role{}, &UserObserver{})
	ctx := context.WithValue(context.Background(), testContextKey, "with_context_goravel")
	role := Role{Name: "with_context_name"}

	// Call Query directly
	err := s.orm.WithContext(ctx).Query[Role]().Create(&role)
	s.Nil(err)
	s.Equal("with_context_name", role.Name)
	s.Equal("with_context_goravel", role.Avatar)

	// Call Connection, then call WithContext
	for connection := range s.queries {
		role.ID = 0
		role.Avatar = ""
		err := s.orm.Connection(connection).WithContext(ctx).Query[Role]().Create(&role)
		s.Nil(err)
		s.Equal("with_context_name", role.Name)
		s.Equal("with_context_goravel", role.Avatar)
	}

	// Call WithContext, then call Connection
	for connection := range s.queries {
		role.ID = 0
		role.Avatar = ""
		err := s.orm.WithContext(ctx).Connection(connection).Query[Role]().Create(&role)
		s.Nil(err)
		s.Equal("with_context_name", role.Name)
		s.Equal("with_context_goravel", role.Avatar)
	}
}
