package console

import (
	"database/sql"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/gradii/framework/contracts/database"
	"github.com/gradii/framework/contracts/database/driver"
	"github.com/gradii/framework/contracts/database/orm"
	querybuilder "github.com/gradii/framework/database/query"
	"github.com/gradii/framework/errors"
	mocksconfig "github.com/gradii/framework/mocks/config"
	mocksconsole "github.com/gradii/framework/mocks/console"
	mocksdb "github.com/gradii/framework/mocks/database/db"
	mocksorm "github.com/gradii/framework/mocks/database/orm"
	mocksschema "github.com/gradii/framework/mocks/database/schema"
)

func TestShowCommand(t *testing.T) {
	var (
		mockContext *mocksconsole.Context
		mockConfig  *mocksconfig.Config
		mockSchema  *mocksschema.Schema
		mockOrm     *mocksorm.Engine
		mockDB      *mocksdb.Tx
		mockDBQuery *mocksdb.Query
	)

	beforeEach := func() {
		mockContext = mocksconsole.NewContext(t)
		mockConfig = mocksconfig.NewConfig(t)
		mockSchema = mocksschema.NewSchema(t)
		mockOrm = mocksorm.NewEngine(t)
		mockDB = mocksdb.NewTx(t)
		mockDBQuery = mocksdb.NewQuery(t)
	}
	successCaseExpected := [][2]string{
		{"<fg=green;op=bold>test</>", ""},
		{"Database", "db"},
		{"Host", "host"},
		{"Port", "1234"},
		{"Username", "username"},
		{"Open Connections", "0"},
		{"Tables", "1"},
		{"Total Size", "0.001 MB"},
		{"<fg=green;op=bold>Tables</>", "<fg=yellow;op=bold>Size (MB)</>"},
		{"test", "0.001"},
		{"<fg=green;op=bold>Views</>", "<fg=yellow;op=bold>Rows</>"},
		{"test", "0"},
	}

	// The same detail lines for the case below, whose catalog view name already carries the
	// connection prefix: the view row shows the name exactly as the catalog reports it.
	prefixedViewCaseExpected := slices.Clone(successCaseExpected)
	prefixedViewCaseExpected[len(prefixedViewCaseExpected)-1] = [2]string{"goravel_view", "0"}
	tests := []struct {
		name  string
		setup func()
	}{
		{
			name: "invalid argument",
			setup: func() {
				mockContext.EXPECT().Argument(0).Return("test").Once()
				mockContext.EXPECT().Error("No arguments expected for 'db:show' command, got 'test'.").Once()
			},
		},
		{
			name: "get tables failed",
			setup: func() {
				// Handle
				mockContext.EXPECT().Argument(0).Return("").Once()
				mockContext.EXPECT().Option("database").Return("test").Once()
				mockSchema.EXPECT().Connection("test").Return(mockSchema).Once()
				mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
				mockOrm.EXPECT().Config().Return(database.Config{
					Database: "db",
					Driver:   "test",
					Host:     "host",
					Port:     1234,
					Username: "username",
				}).Once()

				// getDataBaseInfo
				mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
				mockOrm.EXPECT().DB().Return(&sql.DB{}, nil).Once()

				// Handle
				mockSchema.EXPECT().GetTables().Return(nil, assert.AnError).Once()
				mockContext.EXPECT().Error(assert.AnError.Error()).Once()
			},
		},
		{
			name: "get views failed",
			setup: func() {
				mockContext.EXPECT().Argument(0).Return("").Once()
				mockContext.EXPECT().Option("database").Return("test").Once()
				mockSchema.EXPECT().Connection("test").Return(mockSchema).Once()
				mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
				mockOrm.EXPECT().Config().Return(database.Config{
					Database: "db",
					Driver:   "test",
					Host:     "host",
					Port:     1234,
					Username: "username",
				}).Once()

				// getDataBaseInfo
				mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
				mockOrm.EXPECT().DB().Return(&sql.DB{}, nil).Once()

				// Handle
				mockSchema.EXPECT().GetTables().Return(nil, nil).Once()
				mockContext.EXPECT().OptionBool("views").Return(true).Once()
				mockSchema.EXPECT().GetViews().Return(nil, assert.AnError).Once()
				mockContext.EXPECT().Error(assert.AnError.Error()).Once()
			},
		},
		{
			name: "success",
			setup: func() {
				mockContext.EXPECT().Argument(0).Return("").Once()
				mockContext.EXPECT().Option("database").Return("test").Once()
				mockSchema.EXPECT().Connection("test").Return(mockSchema).Once()
				mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
				mockOrm.EXPECT().Config().Return(database.Config{
					Database: "db",
					Driver:   "test",
					Host:     "host",
					Port:     1234,
					Username: "username",
				}).Once()

				// getDataBaseInfo
				mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
				mockOrm.EXPECT().DB().Return(&sql.DB{}, nil).Once()

				// Handle
				mockSchema.EXPECT().GetTables().Return([]driver.Table{
					{Name: "test", Size: 1024},
				}, nil).Once()
				mockContext.EXPECT().OptionBool("views").Return(true).Once()
				mockSchema.EXPECT().GetViews().Return([]driver.View{
					{Name: "test"},
				}, nil).Once()
				mockSchema.EXPECT().DB().Return(mockDB).Once()
				mockDB.EXPECT().Query().Return(mockDBQuery).Once()
				mockDBQuery.EXPECT().From(querybuilder.Raw("test")).Return(mockDBQuery).Once()

				mockDBQuery.EXPECT().Count().Return(int64(0), nil).Once()
				mockContext.EXPECT().NewLine().Times(4)
				for i := range successCaseExpected {
					mockContext.EXPECT().TwoColumnDetail(successCaseExpected[i][0], successCaseExpected[i][1]).Once()
				}
			},
		},
		{
			name: "success with a prefixed catalog view name",
			setup: func() {
				mockContext.EXPECT().Argument(0).Return("").Once()
				mockContext.EXPECT().Option("database").Return("test").Once()
				mockSchema.EXPECT().Connection("test").Return(mockSchema).Once()
				mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
				mockOrm.EXPECT().Config().Return(database.Config{
					Database: "db",
					Driver:   "test",
					Host:     "host",
					Port:     1234,
					Username: "username",
					Prefix:   "goravel_",
				}).Once()

				// getDataBaseInfo
				mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
				mockOrm.EXPECT().DB().Return(&sql.DB{}, nil).Once()

				// Handle
				mockSchema.EXPECT().GetTables().Return([]driver.Table{
					{Name: "test", Size: 1024},
				}, nil).Once()
				mockContext.EXPECT().OptionBool("views").Return(true).Once()
				// GetViews reports the DB-catalog name, which already carries the connection prefix
				// (tests/schema_test.go asserts views[0].Name == "goravel_view").
				mockSchema.EXPECT().GetViews().Return([]driver.View{
					{Name: "goravel_view"},
				}, nil).Once()
				mockSchema.EXPECT().DB().Return(mockDB).Once()
				mockDB.EXPECT().Query().Return(mockDBQuery).Once()
				// The catalog name goes in as an already-qualified expression, so it is rendered
				// verbatim: the connection prefix is neither stripped nor applied a second time.
				mockDBQuery.EXPECT().From(querybuilder.Raw("goravel_view")).Return(mockDBQuery).Once()

				mockDBQuery.EXPECT().Count().Return(int64(0), nil).Once()
				mockContext.EXPECT().NewLine().Times(4)
				for i := range prefixedViewCaseExpected {
					mockContext.EXPECT().TwoColumnDetail(prefixedViewCaseExpected[i][0], prefixedViewCaseExpected[i][1]).Once()
				}
			},
		},
	}

	// A view created outside the framework need not carry the connection prefix at all. Laravel's
	// withoutTablePrefix addresses the catalog name verbatim, so the count must be issued against
	// "external_view" and not against "goravel_external_view", which does not exist.
	unprefixedViewCaseExpected := slices.Clone(successCaseExpected)
	unprefixedViewCaseExpected[len(unprefixedViewCaseExpected)-1] = [2]string{"external_view", "0"}
	tests = append(tests, struct {
		name  string
		setup func()
	}{
		name: "success with an unprefixed catalog view name",
		setup: func() {
			mockContext.EXPECT().Argument(0).Return("").Once()
			mockContext.EXPECT().Option("database").Return("test").Once()
			mockSchema.EXPECT().Connection("test").Return(mockSchema).Once()
			mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
			mockOrm.EXPECT().Config().Return(database.Config{
				Database: "db",
				Driver:   "test",
				Host:     "host",
				Port:     1234,
				Username: "username",
				Prefix:   "goravel_",
			}).Once()

			mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
			mockOrm.EXPECT().DB().Return(&sql.DB{}, nil).Once()

			mockSchema.EXPECT().GetTables().Return([]driver.Table{
				{Name: "test", Size: 1024},
			}, nil).Once()
			mockContext.EXPECT().OptionBool("views").Return(true).Once()
			mockSchema.EXPECT().GetViews().Return([]driver.View{
				{Name: "external_view"},
			}, nil).Once()
			mockSchema.EXPECT().DB().Return(mockDB).Once()
			mockDB.EXPECT().Query().Return(mockDBQuery).Once()
			mockDBQuery.EXPECT().From(querybuilder.Raw("external_view")).Return(mockDBQuery).Once()

			mockDBQuery.EXPECT().Count().Return(int64(0), nil).Once()
			mockContext.EXPECT().NewLine().Times(4)
			for i := range unprefixedViewCaseExpected {
				mockContext.EXPECT().TwoColumnDetail(unprefixedViewCaseExpected[i][0], unprefixedViewCaseExpected[i][1]).Once()
			}
		},
	})

	viewDetailBeforeQuery := successCaseExpected[:len(successCaseExpected)-1]
	tests = append(tests,
		struct {
			name  string
			setup func()
		}{
			name: "views with nil schema.DB()",
			setup: func() {
				mockContext.EXPECT().Argument(0).Return("").Once()
				mockContext.EXPECT().Option("database").Return("test").Once()
				mockSchema.EXPECT().Connection("test").Return(mockSchema).Once()
				mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
				mockOrm.EXPECT().Config().Return(database.Config{
					Database: "db",
					Driver:   "test",
					Host:     "host",
					Port:     1234,
					Username: "username",
				}).Once()
				mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
				mockOrm.EXPECT().DB().Return(&sql.DB{}, nil).Once()
				mockSchema.EXPECT().GetTables().Return([]driver.Table{
					{Name: "test", Size: 1024},
				}, nil).Once()
				mockContext.EXPECT().OptionBool("views").Return(true).Once()
				mockSchema.EXPECT().GetViews().Return([]driver.View{
					{Name: "test"},
				}, nil).Once()
				mockContext.EXPECT().NewLine().Times(3)
				for i := range viewDetailBeforeQuery {
					mockContext.EXPECT().TwoColumnDetail(viewDetailBeforeQuery[i][0], viewDetailBeforeQuery[i][1]).Once()
				}
				mockSchema.EXPECT().DB().Return(nil).Once()
				mockContext.EXPECT().Error(errors.DatabaseConnectionIsNil.Error()).Once()
			},
		},
		struct {
			name  string
			setup func()
		}{
			name: "views with nil dbConn.Query()",
			setup: func() {
				mockContext.EXPECT().Argument(0).Return("").Once()
				mockContext.EXPECT().Option("database").Return("test").Once()
				mockSchema.EXPECT().Connection("test").Return(mockSchema).Once()
				mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
				mockOrm.EXPECT().Config().Return(database.Config{
					Database: "db",
					Driver:   "test",
					Host:     "host",
					Port:     1234,
					Username: "username",
				}).Once()
				mockSchema.EXPECT().Orm().Return(orm.Wrap(mockOrm)).Once()
				mockOrm.EXPECT().DB().Return(&sql.DB{}, nil).Once()
				mockSchema.EXPECT().GetTables().Return([]driver.Table{
					{Name: "test", Size: 1024},
				}, nil).Once()
				mockContext.EXPECT().OptionBool("views").Return(true).Once()
				mockSchema.EXPECT().GetViews().Return([]driver.View{
					{Name: "test"},
				}, nil).Once()
				mockContext.EXPECT().NewLine().Times(3)
				for i := range viewDetailBeforeQuery {
					mockContext.EXPECT().TwoColumnDetail(viewDetailBeforeQuery[i][0], viewDetailBeforeQuery[i][1]).Once()
				}
				mockSchema.EXPECT().DB().Return(mockDB).Once()
				mockDB.EXPECT().Query().Return(nil).Once()
				mockContext.EXPECT().Error(errors.DatabaseConnectionIsNil.Error()).Once()
			},
		},
	)

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			beforeEach()
			test.setup()
			command := NewShowCommand(mockConfig, mockSchema)
			assert.NoError(t, command.Handle(mockContext))
		})
	}

	t.Run("does not mutate singleton r.schema when switching connection", func(t *testing.T) {
		rootSchema := mocksschema.NewSchema(t)
		otherSchema := mocksschema.NewSchema(t)
		ctx := mocksconsole.NewContext(t)
		ormEngine := mocksorm.NewEngine(t)

		ctx.EXPECT().Argument(0).Return("").Once()
		ctx.EXPECT().Option("database").Return("analytics").Once()
		rootSchema.EXPECT().Connection("analytics").Return(otherSchema).Once()
		otherSchema.EXPECT().Orm().Return(orm.Wrap(ormEngine)).Twice()
		ormEngine.EXPECT().Config().Return(database.Config{
			Database: "analytics_db",
			Driver:   "postgres",
		}).Once()
		ormEngine.EXPECT().DB().Return(&sql.DB{}, nil).Once()
		otherSchema.EXPECT().GetTables().Return(nil, assert.AnError).Once()
		ctx.EXPECT().Error(assert.AnError.Error()).Once()

		command := NewShowCommand(mocksconfig.NewConfig(t), rootSchema)
		assert.NoError(t, command.Handle(ctx))
		assert.Same(t, rootSchema, command.schema)
	})
}
