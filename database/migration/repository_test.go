package migration

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	contractsdatabase "github.com/gradii/framework/contracts/database"
	contractsdb "github.com/gradii/framework/contracts/database/db"
	"github.com/gradii/framework/contracts/database/migration"
	databasedb "github.com/gradii/framework/database/db"
	"github.com/gradii/framework/errors"
	mocksdb "github.com/gradii/framework/mocks/database/db"
	mocksdriver "github.com/gradii/framework/mocks/database/driver"
	mocksschema "github.com/gradii/framework/mocks/database/schema"
)

func TestRepository_NilAndUnconfiguredDBGuards(t *testing.T) {
	assertAllDBMethodsReturnConnectionIsNil := func(t *testing.T, repo *Repository) {
		t.Helper()

		assert.ErrorIs(t, repo.Delete("2024_create_users"), errors.DatabaseConnectionIsNil)

		files, err := repo.GetLast()
		assert.Nil(t, files)
		assert.ErrorIs(t, err, errors.DatabaseConnectionIsNil)

		files, err = repo.GetMigrations()
		assert.Nil(t, files)
		assert.ErrorIs(t, err, errors.DatabaseConnectionIsNil)

		files, err = repo.GetMigrationsByBatch(1)
		assert.Nil(t, files)
		assert.ErrorIs(t, err, errors.DatabaseConnectionIsNil)

		files, err = repo.GetMigrationsByStep(1)
		assert.Nil(t, files)
		assert.ErrorIs(t, err, errors.DatabaseConnectionIsNil)

		next, err := repo.GetNextBatchNumber()
		assert.Zero(t, next)
		assert.ErrorIs(t, err, errors.DatabaseConnectionIsNil)

		ran, err := repo.GetRan()
		assert.Nil(t, ran)
		assert.ErrorIs(t, err, errors.DatabaseConnectionIsNil)

		assert.ErrorIs(t, repo.Log("2024_create_users", 1), errors.DatabaseConnectionIsNil)

		last, err := repo.GetLastBatchNumber()
		assert.Zero(t, last)
		assert.ErrorIs(t, err, errors.DatabaseConnectionIsNil)
	}

	t.Run("nil schema", func(t *testing.T) {
		repo := NewRepository(nil, "migrations")
		assertAllDBMethodsReturnConnectionIsNil(t, repo)
		assert.ErrorIs(t, repo.CreateRepository(), errors.DatabaseConnectionIsNil)
		assert.ErrorIs(t, repo.DeleteRepository(), errors.DatabaseConnectionIsNil)
		assert.False(t, repo.RepositoryExists())
	})

	t.Run("schema.DB() returns nil", func(t *testing.T) {
		mockSchema := mocksschema.NewSchema(t)
		mockSchema.EXPECT().DB().Return(nil).Times(9)

		repo := NewRepository(mockSchema, "migrations")
		assertAllDBMethodsReturnConnectionIsNil(t, repo)
	})

	t.Run("conn.Table returns nil", func(t *testing.T) {
		mockSchema := mocksschema.NewSchema(t)
		mockTx := mocksdb.NewTx(t)
		mockSchema.EXPECT().DB().Return(mockTx).Times(9)
		mockTx.EXPECT().Table("migrations").Return(nil).Times(9)

		repo := NewRepository(mockSchema, "migrations")
		assertAllDBMethodsReturnConnectionIsNil(t, repo)
	})

	t.Run("unconfigured *db.DB connection", func(t *testing.T) {
		pool := contractsdatabase.Pool{
			Writers: []contractsdatabase.Config{{Driver: "custom_test_driver", Connection: "default", Database: ""}},
		}
		driver := mocksdriver.NewDriver(t)
		driver.EXPECT().Pool().Return(pool)
		driver.EXPECT().Grammar().Return(nil)

		unconfiguredDB, err := databasedb.NewDB(context.Background(), nil, driver, nil, nil, nil)
		require.NoError(t, err)

		mockSchema := mocksschema.NewSchema(t)
		mockSchema.EXPECT().DB().Return(unconfiguredDB).Times(9)

		repo := NewRepository(mockSchema, "migrations")
		assertAllDBMethodsReturnConnectionIsNil(t, repo)
	})
}

func TestRepository_QueryOperations(t *testing.T) {
	mockSchema := mocksschema.NewSchema(t)
	mockTx := mocksdb.NewTx(t)
	mockQuery := mocksdb.NewQuery(t)

	repo := NewRepository(mockSchema, "migrations")

	mockSchema.EXPECT().DB().Return(mockTx).Once()
	mockTx.EXPECT().Table("migrations").Return(mockQuery).Once()
	mockQuery.EXPECT().Insert(map[string]any{"migration": "m1", "batch": 1}).Return(&contractsdb.Result{RowsAffected: 1}, nil).Once()
	require.NoError(t, repo.Log("m1", 1))

	mockSchema.EXPECT().DB().Return(mockTx).Once()
	mockTx.EXPECT().Table("migrations").Return(mockQuery).Once()
	mockQuery.EXPECT().Where("migration", "m1").Return(mockQuery).Once()
	mockQuery.EXPECT().Delete().Return(&contractsdb.Result{RowsAffected: 1}, nil).Once()
	require.NoError(t, repo.Delete("m1"))

	mockSchema.EXPECT().DB().Return(mockTx).Twice()
	mockTx.EXPECT().Table("migrations").Return(mockQuery).Twice()
	mockQuery.EXPECT().Max("batch", mock.Anything).Run(func(_ string, dest any) {
		v := 2
		*(dest.(**int)) = &v
	}).Return(nil).Once()
	mockQuery.EXPECT().Where("batch", 2).Return(mockQuery).Once()
	mockQuery.EXPECT().OrderByDesc("migration").Return(mockQuery).Once()
	mockQuery.EXPECT().Get(mock.Anything).Run(func(dest any) {
		*(dest.(*[]migration.File)) = []migration.File{{Migration: "m2", Batch: 2}}
	}).Return(nil).Once()

	last, err := repo.GetLast()
	require.NoError(t, err)
	assert.Equal(t, []migration.File{{Migration: "m2", Batch: 2}}, last)
}
