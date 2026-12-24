package db

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdb "github.com/gradii/framework/contracts/database/db"
)

// This file ports Laravel's tests/Integration/Database/DatabaseTransactionsTest.php (12.x) onto
// `contracts/database/db`, running all 4 corpus tests (plus real row persistence / savepoint
// rollback / multi-connection isolation checks) against live sqlite temporary databases.

type txTestObject struct {
	ran  bool
	runs int
}

func (o *txTestObject) handle() {
	o.ran = true
	o.runs++
}

func newTransactionsTestDB(t *testing.T) contractsdb.DB {
	t.Helper()

	conn := newSQLiteIntegrationDB(t, "second_connection")
	runDBSchema(t, conn,
		`create table items (id integer primary key autoincrement, name varchar not null)`,
	)
	runDBSchema(t, conn.Connection("second_connection"),
		`create table items (id integer primary key autoincrement, name varchar not null)`,
	)
	return conn
}

func TestDatabaseTransactions_TransactionCallbacks(t *testing.T) {
	conn := newTransactionsTestDB(t)
	firstObject := &txTestObject{}
	secondObject := &txTestObject{}
	thirdObject := &txTestObject{}

	err := conn.Transaction(func(tx contractsdb.Tx) error {
		if _, err := tx.Table("items").Insert(map[string]any{"name": "outer"}); err != nil {
			return err
		}
		if err := tx.AfterCommit(func() error {
			firstObject.handle()
			return nil
		}); err != nil {
			return err
		}

		return tx.Transaction(func(tx2 contractsdb.Tx) error {
			if _, err := tx2.Table("items").Insert(map[string]any{"name": "inner"}); err != nil {
				return err
			}
			return tx2.AfterCommit(func() error {
				secondObject.handle()
				return nil
			})
		})
	})
	require.NoError(t, err)

	assert.True(t, firstObject.ran)
	assert.True(t, secondObject.ran)
	assert.Equal(t, 1, firstObject.runs)
	assert.Equal(t, 1, secondObject.runs)
	assert.False(t, thirdObject.ran)

	var names []string
	require.NoError(t, conn.Table("items").OrderBy("id").Pluck("name", &names))
	assert.Equal(t, []string{"outer", "inner"}, names)
}

func TestDatabaseTransactions_TransactionCallbacksDoNotInterfereWithOneAnother(t *testing.T) {
	conn := newTransactionsTestDB(t)
	firstObject := &txTestObject{}
	secondObject := &txTestObject{}
	thirdObject := &txTestObject{}

	err := conn.Transaction(func(tx contractsdb.Tx) error { // level 1
		if err := tx.Transaction(func(tx2a contractsdb.Tx) error { // level 2 (committed)
			if _, err := tx2a.Table("items").Insert(map[string]any{"name": "nested_committed"}); err != nil {
				return err
			}
			return tx2a.AfterCommit(func() error {
				firstObject.handle()
				return nil
			})
		}); err != nil {
			return err
		}

		if _, err := tx.Table("items").Insert(map[string]any{"name": "level_1"}); err != nil {
			return err
		}
		if err := tx.AfterCommit(func() error {
			secondObject.handle()
			return nil
		}); err != nil {
			return err
		}

		// Second nested transaction also runs at level 2 and fails; its rollback must discard only
		// its own savepoint rows and callback, leaving sibling level-2 transaction 1 intact.
		nestedErr := tx.Transaction(func(tx2b contractsdb.Tx) error {
			if _, err := tx2b.Table("items").Insert(map[string]any{"name": "nested_rolled_back"}); err != nil {
				return err
			}
			if err := tx2b.AfterCommit(func() error {
				thirdObject.handle()
				return nil
			}); err != nil {
				return err
			}
			return assert.AnError
		})
		require.ErrorIs(t, nestedErr, assert.AnError)

		return nil
	})
	require.NoError(t, err)

	assert.True(t, firstObject.ran)
	assert.True(t, secondObject.ran)
	assert.Equal(t, 1, firstObject.runs)
	assert.Equal(t, 1, secondObject.runs)
	assert.False(t, thirdObject.ran)

	var names []string
	require.NoError(t, conn.Table("items").OrderBy("id").Pluck("name", &names))
	assert.Equal(t, []string{"nested_committed", "level_1"}, names)
}

func TestDatabaseTransactions_TransactionsDoNotAffectDifferentConnections(t *testing.T) {
	conn := newTransactionsTestDB(t)
	firstObject := &txTestObject{}
	secondObject := &txTestObject{}
	thirdObject := &txTestObject{}

	err := conn.Transaction(func(tx contractsdb.Tx) error {
		if err := tx.Transaction(func(tx2 contractsdb.Tx) error {
			if _, err := tx2.Table("items").Insert(map[string]any{"name": "conn1_nested"}); err != nil {
				return err
			}
			return tx2.AfterCommit(func() error {
				secondObject.handle()
				return nil
			})
		}); err != nil {
			return err
		}

		if _, err := tx.Table("items").Insert(map[string]any{"name": "conn1_root"}); err != nil {
			return err
		}
		if err := tx.AfterCommit(func() error {
			firstObject.handle()
			return nil
		}); err != nil {
			return err
		}

		secondErr := conn.Connection("second_connection").Transaction(func(txSecond contractsdb.Tx) error {
			if _, err := txSecond.Table("items").Insert(map[string]any{"name": "conn2_rolled_back"}); err != nil {
				return err
			}
			if err := txSecond.AfterCommit(func() error {
				thirdObject.handle()
				return nil
			}); err != nil {
				return err
			}
			return assert.AnError
		})
		require.ErrorIs(t, secondErr, assert.AnError)

		return nil
	})
	require.NoError(t, err)

	assert.True(t, firstObject.ran)
	assert.True(t, secondObject.ran)
	assert.False(t, thirdObject.ran)

	var conn1Names []string
	require.NoError(t, conn.Table("items").OrderBy("id").Pluck("name", &conn1Names))
	assert.Equal(t, []string{"conn1_nested", "conn1_root"}, conn1Names)

	conn2Count, err := conn.Connection("second_connection").Table("items").Count()
	require.NoError(t, err)
	assert.Zero(t, conn2Count)
}

func TestDatabaseTransactions_AfterRollbackCallbacksAreExecuted(t *testing.T) {
	conn := newTransactionsTestDB(t)
	afterCommitRan := false
	afterRollbackRan := false

	err := conn.Transaction(func(tx contractsdb.Tx) error {
		if _, err := tx.Table("items").Insert(map[string]any{"name": "rolled_back"}); err != nil {
			return err
		}
		if err := tx.AfterCommit(func() error {
			afterCommitRan = true
			return nil
		}); err != nil {
			return err
		}
		if err := tx.AfterRollBack(func() error {
			afterRollbackRan = true
			return nil
		}); err != nil {
			return err
		}
		return assert.AnError
	})
	require.ErrorIs(t, err, assert.AnError)

	assert.False(t, afterCommitRan)
	assert.True(t, afterRollbackRan)

	count, err := conn.Table("items").Count()
	require.NoError(t, err)
	assert.Zero(t, count)
}

func TestDatabaseTransactions_ExplicitBeginCommitAndNestedSavepointRollback(t *testing.T) {
	conn := newTransactionsTestDB(t)

	tx1, err := conn.BeginTransaction()
	require.NoError(t, err)
	assert.Equal(t, 1, tx1.TransactionLevel())

	_, err = tx1.Table("items").Insert(map[string]any{"name": "kept"})
	require.NoError(t, err)

	tx2, err := tx1.BeginTransaction()
	require.NoError(t, err)
	assert.Equal(t, 2, tx2.TransactionLevel())

	_, err = tx2.Table("items").Insert(map[string]any{"name": "discarded"})
	require.NoError(t, err)
	require.NoError(t, tx2.Rollback())
	assert.Equal(t, 1, tx1.TransactionLevel())

	require.NoError(t, tx1.Commit())

	var names []string
	require.NoError(t, conn.Table("items").OrderBy("id").Pluck("name", &names))
	assert.Equal(t, []string{"kept"}, names)
}
