package orm_transactions

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsdb "github.com/gradii/framework/contracts/database/db"
	contractsorm "github.com/gradii/framework/contracts/database/orm"
)

// txUser ports fedaco's transaction-with-models User ($table = 'users', no timestamps) with a
// HasMany Posts relation and a unique email column for exercising CreateOrFirst savepoints.
type txUser struct {
	ID    uint64    `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name  string    `gorm:"column:name" db:"name"`
	Email string    `gorm:"column:email" db:"email"`
	Posts []*txPost `gorm:"-" db:"-"`
}

func (txUser) TableName() string { return "users" }

func (txUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Posts": contractsorm.HasMany{
			Related:    &txPost{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
	}
}

// txPost ports fedaco's transaction-with-models Post ($table = 'posts', no timestamps).
type txPost struct {
	ID      uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID  uint64 `gorm:"column:user_id" db:"user_id"`
	Title   string `gorm:"column:title" db:"title"`
	Content string `gorm:"column:content" db:"content"`
}

func (txPost) TableName() string { return "posts" }

func setupTxModelTables(t *testing.T, ormInstance *contractsorm.Orm) {
	t.Helper()

	runTransactionSchema(t, ormInstance,
		`create table users (id integer primary key autoincrement, name text not null, email text not null unique)`,
		`create table posts (id integer primary key autoincrement, user_id integer not null, title text not null, content text not null, foreign key (user_id) references users(id))`,
	)
}

func TestOrmTransaction_CommitPersistsModelAndRelationCreates(t *testing.T) {
	ormInstance, _ := newTransactionHarness(t)
	setupTxModelTables(t, ormInstance)

	err := ormInstance.Transaction(func(tx *contractsorm.Tx) error {
		assert.True(t, tx.InTransaction(), "tx inside Transaction callback must report InTransaction() == true")

		alice := txUser{Name: "Alice", Email: "alice@example.com"}
		if err := tx.Query[txUser]().Create(&alice); err != nil {
			return err
		}
		require.NotZero(t, alice.ID)

		firstPost := txPost{Title: "First Post", Content: "Hello World"}
		if err := tx.HasMany[txPost](&alice, "Posts").Create(&firstPost); err != nil {
			return err
		}
		require.Equal(t, alice.ID, firstPost.UserID)

		// Verify multi-model uncommitted writes across tx.Query[txUser]() and tx.Query[txPost]()
		// are immediately visible inside tx.
		inTxUsers, err := tx.Query[txUser]().With("Posts").Get()
		if err != nil {
			return err
		}
		require.Len(t, inTxUsers, 1)
		require.Len(t, inTxUsers[0].Posts, 1)
		assert.Equal(t, "First Post", inTxUsers[0].Posts[0].Title)

		inTxPosts, err := tx.Query[txPost]().Get()
		if err != nil {
			return err
		}
		require.Len(t, inTxPosts, 1)
		assert.Equal(t, alice.ID, inTxPosts[0].UserID)

		return nil
	})
	require.NoError(t, err)

	// Verify data persisted after transaction commit.
	users, err := ormInstance.Query[txUser]().With("Posts").Get()
	require.NoError(t, err)
	require.Len(t, users, 1)
	assert.Equal(t, "Alice", users[0].Name)
	assert.Equal(t, "alice@example.com", users[0].Email)
	require.Len(t, users[0].Posts, 1)
	assert.Equal(t, "First Post", users[0].Posts[0].Title)
	assert.Equal(t, "Hello World", users[0].Posts[0].Content)
}

func TestOrmTransaction_RollbackOnErrorRevertsAllModelAndRelationWrites(t *testing.T) {
	ormInstance, _ := newTransactionHarness(t)
	setupTxModelTables(t, ormInstance)

	baseline := txUser{Name: "Baseline", Email: "baseline@example.com"}
	require.NoError(t, ormInstance.Query[txUser]().Create(&baseline))

	txErr := ormInstance.Transaction(func(tx *contractsorm.Tx) error {
		charlie := txUser{Name: "Charlie", Email: "charlie@example.com"}
		if err := tx.Query[txUser]().Create(&charlie); err != nil {
			return err
		}

		post := txPost{Title: "Rolled Back Post", Content: "Should never persist"}
		if err := tx.HasMany[txPost](&charlie, "Posts").Create(&post); err != nil {
			return err
		}

		if _, err := tx.Query[txUser]().Where("id", baseline.ID).Update("email", "mutated@example.com"); err != nil {
			return err
		}

		// Verify all mutations across both models are visible inside tx prior to error return.
		count, err := tx.Query[txUser]().Count()
		if err != nil {
			return err
		}
		assert.Equal(t, int64(2), count)

		postCount, err := tx.Query[txPost]().Count()
		if err != nil {
			return err
		}
		assert.Equal(t, int64(1), postCount)

		return assert.AnError
	})
	require.ErrorIs(t, txErr, assert.AnError)

	// Verify Charlie, Charlie's post, and Baseline's email update were all rolled back.
	users, err := ormInstance.Query[txUser]().OrderBy("id").Get()
	require.NoError(t, err)
	require.Len(t, users, 1)
	assert.Equal(t, "Baseline", users[0].Name)
	assert.Equal(t, "baseline@example.com", users[0].Email)

	postCount, err := ormInstance.Query[txPost]().Count()
	require.NoError(t, err)
	assert.Zero(t, postCount)
}

func TestOrmTransaction_SaveUpdateDeleteVisibilityCommitAndRollback(t *testing.T) {
	ormInstance, _ := newTransactionHarness(t)
	setupTxModelTables(t, ormInstance)

	removable := txUser{Name: "Removable", Email: "remove@example.com"}
	require.NoError(t, ormInstance.Query[txUser]().Create(&removable))

	// 1. Manual BeginTransaction + Commit path: Save (insert + update), Update, Delete.
	var savedID uint64
	manualTx, err := ormInstance.BeginTransaction()
	require.NoError(t, err)
	assert.True(t, manualTx.InTransaction())

	u1 := txUser{Name: "User1", Email: "user1@example.com"}
	require.NoError(t, manualTx.Query[txUser]().Save(&u1))
	require.NotZero(t, u1.ID)
	savedID = u1.ID

	// Keyed Save updates the uncommitted row inside the same transaction.
	u1.Name = "User1Saved"
	require.NoError(t, manualTx.Query[txUser]().Save(&u1))

	// Query Update mutates email inside tx.
	_, err = manualTx.Query[txUser]().Where("id", u1.ID).Update("email", "updated1@example.com")
	require.NoError(t, err)

	// Delete pre-existing row inside tx.
	_, err = manualTx.Query[txUser]().Delete(&removable)
	require.NoError(t, err)

	check, err := manualTx.Query[txUser]().Where("id", u1.ID).First()
	require.NoError(t, err)
	require.NotNil(t, check)
	assert.Equal(t, "User1Saved", check.Name)
	assert.Equal(t, "updated1@example.com", check.Email)

	remaining, err := manualTx.Query[txUser]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(1), remaining)

	require.NoError(t, manualTx.Commit())

	committed, err := ormInstance.Query[txUser]().Get()
	require.NoError(t, err)
	require.Len(t, committed, 1)
	assert.Equal(t, savedID, committed[0].ID)
	assert.Equal(t, "User1Saved", committed[0].Name)
	assert.Equal(t, "updated1@example.com", committed[0].Email)

	// 2. Rollback path: Save update, Delete, and new Create all revert on error.
	err = ormInstance.Transaction(func(tx *contractsorm.Tx) error {
		mutated := committed[0]
		mutated.Name = "DiscardedSave"
		if err := tx.Query[txUser]().Save(&mutated); err != nil {
			return err
		}
		if _, err := tx.Query[txUser]().Where("id", savedID).Delete(); err != nil {
			return err
		}
		count, err := tx.Query[txUser]().Count()
		if err != nil {
			return err
		}
		assert.Zero(t, count)

		return assert.AnError
	})
	require.ErrorIs(t, err, assert.AnError)

	afterRollback, err := ormInstance.Query[txUser]().Where("id", savedID).First()
	require.NoError(t, err)
	require.NotNil(t, afterRollback)
	assert.Equal(t, "User1Saved", afterRollback.Name)
	assert.Equal(t, "updated1@example.com", afterRollback.Email)
}

func TestOrmTransaction_FirstOrCreateCreateOrFirstAndUpdateOrCreate(t *testing.T) {
	ormInstance, _ := newTransactionHarness(t)
	setupTxModelTables(t, ormInstance)

	// Seed one existing user so CreateOrFirst hits the unique constraint inside tx (exercising
	// withSavepointIfNeeded inside an active transaction without poisoning subsequent writes).
	existing := txUser{Name: "Existing", Email: "existing@example.com"}
	require.NoError(t, ormInstance.Query[txUser]().Create(&existing))

	// 1. Commit path.
	require.NoError(t, ormInstance.Transaction(func(tx *contractsorm.Tx) error {
		// FirstOrCreate creates missing row, then finds the uncommitted row on second call.
		focCreated, err := tx.Query[txUser]().FirstOrCreate(
			map[string]any{"email": "foc@example.com"},
			map[string]any{"name": "FirstCreated"},
		)
		if err != nil {
			return err
		}
		require.NotNil(t, focCreated)
		require.NotZero(t, focCreated.ID)

		focFound, err := tx.Query[txUser]().FirstOrCreate(
			map[string]any{"email": "foc@example.com"},
			map[string]any{"name": "IgnoredName"},
		)
		if err != nil {
			return err
		}
		require.NotNil(t, focFound)
		assert.Equal(t, focCreated.ID, focFound.ID)
		assert.Equal(t, "FirstCreated", focFound.Name)

		// CreateOrFirst on duplicate email recovers via savepoint and reads back existing row.
		cofExisting, err := tx.Query[txUser]().CreateOrFirst(
			map[string]any{"email": "existing@example.com"},
			map[string]any{"name": "DuplicateAttempt"},
		)
		if err != nil {
			return err
		}
		require.NotNil(t, cofExisting)
		assert.Equal(t, existing.ID, cofExisting.ID)
		assert.Equal(t, "Existing", cofExisting.Name)

		// CreateOrFirst on fresh email inserts cleanly in the still-healthy transaction.
		cofFresh, err := tx.Query[txUser]().CreateOrFirst(
			map[string]any{"email": "cof@example.com"},
			map[string]any{"name": "CreatedFirst"},
		)
		if err != nil {
			return err
		}
		require.NotNil(t, cofFresh)
		require.NotZero(t, cofFresh.ID)

		// UpdateOrCreate updates the uncommitted foc@example.com row and creates uoc@example.com.
		uocUpdated, err := tx.Query[txUser]().UpdateOrCreate(
			map[string]any{"email": "foc@example.com"},
			map[string]any{"name": "UpdatedViaUOC"},
		)
		if err != nil {
			return err
		}
		require.NotNil(t, uocUpdated)
		assert.Equal(t, focCreated.ID, uocUpdated.ID)
		assert.Equal(t, "UpdatedViaUOC", uocUpdated.Name)

		uocCreated, err := tx.Query[txUser]().UpdateOrCreate(
			map[string]any{"email": "uoc@example.com"},
			map[string]any{"name": "CreatedViaUOC"},
		)
		if err != nil {
			return err
		}
		require.NotNil(t, uocCreated)
		require.NotZero(t, uocCreated.ID)

		return nil
	}))

	persisted, err := ormInstance.Query[txUser]().OrderBy("id").Get()
	require.NoError(t, err)
	require.Len(t, persisted, 4)
	assert.Equal(t, []string{"Existing", "UpdatedViaUOC", "CreatedFirst", "CreatedViaUOC"}, []string{
		persisted[0].Name,
		persisted[1].Name,
		persisted[2].Name,
		persisted[3].Name,
	})

	// 2. Rollback path: FirstOrCreate, CreateOrFirst, and UpdateOrCreate all revert on error.
	err = ormInstance.Transaction(func(tx *contractsorm.Tx) error {
		if _, err := tx.Query[txUser]().FirstOrCreate(map[string]any{"email": "rb1@example.com"}, map[string]any{"name": "RB1"}); err != nil {
			return err
		}
		if _, err := tx.Query[txUser]().CreateOrFirst(map[string]any{"email": "rb2@example.com"}, map[string]any{"name": "RB2"}); err != nil {
			return err
		}
		if _, err := tx.Query[txUser]().UpdateOrCreate(map[string]any{"email": "existing@example.com"}, map[string]any{"name": "MutatedExisting"}); err != nil {
			return err
		}

		return assert.AnError
	})
	require.ErrorIs(t, err, assert.AnError)

	countAfterRollback, err := ormInstance.Query[txUser]().Count()
	require.NoError(t, err)
	assert.Equal(t, int64(4), countAfterRollback)

	existingReloaded, err := ormInstance.Query[txUser]().Where("id", existing.ID).First()
	require.NoError(t, err)
	require.NotNil(t, existingReloaded)
	assert.Equal(t, "Existing", existingReloaded.Name)
}

func TestOrmTransaction_PanicRollsBackAndPropagatesError(t *testing.T) {
	ormInstance, _ := newTransactionHarness(t)
	setupTxModelTables(t, ormInstance)

	err := ormInstance.Transaction(func(tx *contractsorm.Tx) error {
		u := txUser{Name: "Panicking", Email: "panic@example.com"}
		require.NoError(t, tx.Query[txUser]().Create(&u))
		p := txPost{Title: "Panic Post", Content: "Must roll back"}
		require.NoError(t, tx.HasMany[txPost](&u, "Posts").Create(&p))

		panic("simulated failure inside orm transaction")
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "simulated failure inside orm transaction")

	userCount, err := ormInstance.Query[txUser]().Count()
	require.NoError(t, err)
	assert.Zero(t, userCount)

	postCount, err := ormInstance.Query[txPost]().Count()
	require.NoError(t, err)
	assert.Zero(t, postCount)
}

func TestOrmTransaction_NestedSavepointRollbackPreservesOuterModelAndRelationWrites(t *testing.T) {
	ormInstance, _ := newTransactionHarness(t)
	setupTxModelTables(t, ormInstance)

	err := ormInstance.Transaction(func(tx *contractsorm.Tx) error {
		// 1. Outer write BEFORE nested savepoints.
		outerBefore := txUser{Name: "OuterBefore", Email: "before@example.com"}
		if err := tx.Query[txUser]().Create(&outerBefore); err != nil {
			return err
		}
		outerBeforePost := txPost{Title: "OuterBeforePost", Content: "Kept"}
		if err := tx.HasMany[txPost](&outerBefore, "Posts").Create(&outerBeforePost); err != nil {
			return err
		}

		// 2a. Open manual nested transaction (savepoint) and roll back inner model + relation writes.
		innerTx, err := tx.BeginTransaction()
		if err != nil {
			return err
		}

		innerUser := txUser{Name: "InnerRolledBack", Email: "inner@example.com"}
		if err := innerTx.Query[txUser]().Create(&innerUser); err != nil {
			return err
		}
		innerPost := txPost{Title: "InnerDiscardedPost", Content: "Discarded"}
		if err := innerTx.HasMany[txPost](&innerUser, "Posts").Create(&innerPost); err != nil {
			return err
		}

		if err := innerTx.Rollback(); err != nil {
			return err
		}

		// 2b. Nested tx.Transaction(func(sub *Tx) error) savepoint rollback on error.
		nestedErr := tx.Transaction(func(sub *contractsorm.Tx) error {
			subUser := txUser{Name: "SubCallbackRolledBack", Email: "sub-cb@example.com"}
			if err := sub.Query[txUser]().Create(&subUser); err != nil {
				return err
			}
			subPost := txPost{Title: "SubCallbackDiscardedPost", Content: "Discarded"}
			if err := sub.HasMany[txPost](&subUser, "Posts").Create(&subPost); err != nil {
				return err
			}
			return assert.AnError
		})
		require.ErrorIs(t, nestedErr, assert.AnError)

		// 3. Subsequent outer write AFTER inner savepoint rollbacks must still succeed and commit cleanly.
		outerAfter := txUser{Name: "OuterAfter", Email: "after@example.com"}
		if err := tx.Query[txUser]().Create(&outerAfter); err != nil {
			return err
		}
		outerAfterPost := txPost{Title: "OuterAfterPost", Content: "Also Kept"}
		if err := tx.HasMany[txPost](&outerAfter, "Posts").Create(&outerAfterPost); err != nil {
			return err
		}

		return nil
	})
	require.NoError(t, err, "inner savepoint rollback must not poison outer ORM transaction")

	users, err := ormInstance.Query[txUser]().With("Posts").OrderBy("id").Get()
	require.NoError(t, err)
	require.Len(t, users, 2, "only outer earlier and subsequent writes must commit; inner savepoint writes must revert")
	assert.Equal(t, "OuterBefore", users[0].Name)
	require.Len(t, users[0].Posts, 1)
	assert.Equal(t, "OuterBeforePost", users[0].Posts[0].Title)

	assert.Equal(t, "OuterAfter", users[1].Name)
	require.Len(t, users[1].Posts, 1)
	assert.Equal(t, "OuterAfterPost", users[1].Posts[0].Title)
}

func TestOrmTransaction_MultiConnectionOrmIsolation(t *testing.T) {
	ormInstance, _, conn1, conn2 := newMultiConnectionTransactionHarness(t)
	setupTxModelTables(t, ormInstance.Connection(conn1))
	setupTxModelTables(t, ormInstance.Connection(conn2))

	// Seed baseline row in conn1 to verify conn1 rollback restores conn1 without touching conn2.
	conn1Baseline := txUser{Name: "Conn1Baseline", Email: "c1-base@example.com"}
	require.NoError(t, ormInstance.Connection(conn1).Query[txUser]().Create(&conn1Baseline))

	// Run nested/interleaved transactions across conn1 (rolls back) and conn2 (commits).
	err := ormInstance.Connection(conn1).Transaction(func(tx1 *contractsorm.Tx) error {
		c1Temp := txUser{Name: "Conn1Discarded", Email: "c1-temp@example.com"}
		if err := tx1.Query[txUser]().Create(&c1Temp); err != nil {
			return err
		}
		c1Post := txPost{Title: "Conn1DiscardedPost", Content: "Rolled back"}
		if err := tx1.HasMany[txPost](&c1Temp, "Posts").Create(&c1Post); err != nil {
			return err
		}

		// Commit an independent ORM transaction on conn2 while conn1's transaction is open.
		if err := ormInstance.Connection(conn2).Transaction(func(tx2 *contractsorm.Tx) error {
			c2User := txUser{Name: "Conn2Committed", Email: "c2-ok@example.com"}
			if err := tx2.Query[txUser]().Create(&c2User); err != nil {
				return err
			}
			c2Post := txPost{Title: "Conn2CommittedPost", Content: "Persisted in conn2"}
			return tx2.HasMany[txPost](&c2User, "Posts").Create(&c2Post)
		}); err != nil {
			return err
		}

		// Abort conn1 transaction.
		return assert.AnError
	})
	require.ErrorIs(t, err, assert.AnError)

	// Verify conn1 rolled back cleanly to its baseline row with 0 posts.
	conn1Users, err := ormInstance.Connection(conn1).Query[txUser]().With("Posts").Get()
	require.NoError(t, err)
	require.Len(t, conn1Users, 1)
	assert.Equal(t, "Conn1Baseline", conn1Users[0].Name)
	assert.Empty(t, conn1Users[0].Posts)

	conn1PostCount, err := ormInstance.Connection(conn1).Query[txPost]().Count()
	require.NoError(t, err)
	assert.Zero(t, conn1PostCount)

	// Verify conn2's committed user and post remain completely intact.
	conn2Users, err := ormInstance.Connection(conn2).Query[txUser]().With("Posts").Get()
	require.NoError(t, err)
	require.Len(t, conn2Users, 1)
	assert.Equal(t, "Conn2Committed", conn2Users[0].Name)
	require.Len(t, conn2Users[0].Posts, 1)
	assert.Equal(t, "Conn2CommittedPost", conn2Users[0].Posts[0].Title)
}

func TestOrmTransaction_MultiConnectionDBHooksAndOrmIsolationNeverCrossFire(t *testing.T) {
	// Ports fedaco's database-transactions-manager.spec.ts multi-connection transaction level and
	// callback isolation rules onto real file-backed SQLite connections shared by DB and ORM.
	ormInstance, dbInstance, conn1, conn2 := newMultiConnectionTransactionHarness(t)
	setupTxModelTables(t, ormInstance.Connection(conn1))
	setupTxModelTables(t, ormInstance.Connection(conn2))

	db1 := dbInstance.Connection(conn1)
	db2 := dbInstance.Connection(conn2)

	var events []string

	// Port: "callback is executed if no transactions"
	require.NoError(t, db1.AfterCommit(func() error {
		events = append(events, "conn1:no-tx-immediate")
		return nil
	}))
	assert.Equal(t, []string{"conn1:no-tx-immediate"}, events)
	events = nil

	// Begin concurrent transactions + nested savepoints on conn1 and conn2.
	tx1Root, err := db1.BeginTransaction()
	require.NoError(t, err)
	assert.Equal(t, 1, tx1Root.TransactionLevel())
	_, err = tx1Root.Table("users").Insert(map[string]any{"name": "DB1Root", "email": "db1-root@example.com"})
	require.NoError(t, err)
	require.NoError(t, tx1Root.AfterCommit(func() error {
		events = append(events, "conn1:root:commit")
		return nil
	}))
	require.NoError(t, tx1Root.AfterRollBack(func() error {
		events = append(events, "conn1:root:rollback")
		return nil
	}))

	tx1Nested, err := tx1Root.BeginTransaction()
	require.NoError(t, err)
	assert.Equal(t, 2, tx1Nested.TransactionLevel())
	_, err = tx1Nested.Table("users").Insert(map[string]any{"name": "DB1Nested", "email": "db1-nested@example.com"})
	require.NoError(t, err)
	require.NoError(t, tx1Nested.AfterCommit(func() error {
		events = append(events, "conn1:nested:commit")
		return nil
	}))
	require.NoError(t, tx1Nested.AfterRollBack(func() error {
		events = append(events, "conn1:nested:rollback")
		return nil
	}))

	tx2Root, err := db2.BeginTransaction()
	require.NoError(t, err)
	assert.Equal(t, 1, tx2Root.TransactionLevel())
	_, err = tx2Root.Table("users").Insert(map[string]any{"name": "DB2Root", "email": "db2-root@example.com"})
	require.NoError(t, err)
	require.NoError(t, tx2Root.AfterCommit(func() error {
		events = append(events, "conn2:root:commit")
		return nil
	}))
	require.NoError(t, tx2Root.AfterRollBack(func() error {
		events = append(events, "conn2:root:rollback")
		return nil
	}))

	tx2Nested, err := tx2Root.BeginTransaction()
	require.NoError(t, err)
	assert.Equal(t, 2, tx2Nested.TransactionLevel())
	_, err = tx2Nested.Table("users").Insert(map[string]any{"name": "DB2Nested", "email": "db2-nested@example.com"})
	require.NoError(t, err)
	require.NoError(t, tx2Nested.AfterCommit(func() error {
		events = append(events, "conn2:nested:commit")
		return nil
	}))
	require.NoError(t, tx2Nested.AfterRollBack(func() error {
		events = append(events, "conn2:nested:rollback")
		return nil
	}))

	// 1. Committing conn2's nested level stages its callback without firing until conn2 root commits.
	require.NoError(t, tx2Nested.Commit())
	assert.Equal(t, 1, tx2Root.TransactionLevel())
	assert.Empty(t, events, "nested commit must not fire AfterCommit before root commit")

	// 2. Committing conn2 root fires ONLY conn2's AfterCommit hooks (never conn1's!).
	require.NoError(t, tx2Root.Commit())
	assert.Equal(t, []string{"conn2:nested:commit", "conn2:root:commit"}, events,
		"committing conn2 must fire only conn2 AfterCommit callbacks and never cross-fire conn1 hooks")

	// 3. Rolling back conn1 nested + root fires ONLY conn1's AfterRollBack hooks (never conn2's!).
	require.NoError(t, tx1Nested.Rollback())
	assert.Equal(t, 1, tx1Root.TransactionLevel())
	assert.Equal(t, []string{"conn2:nested:commit", "conn2:root:commit", "conn1:nested:rollback"}, events)

	require.NoError(t, tx1Root.Rollback())
	assert.Equal(t, []string{
		"conn2:nested:commit",
		"conn2:root:commit",
		"conn1:nested:rollback",
		"conn1:root:rollback",
	}, events)

	// 4. Verify through the ORM handle that conn1 has 0 rows while conn2 has both committed rows,
	// and reverse the roles using Transaction(...) callbacks (conn1 commits, conn2 rolls back).
	conn1Count, err := ormInstance.Connection(conn1).Query[txUser]().Count()
	require.NoError(t, err)
	assert.Zero(t, conn1Count)

	conn2Users, err := ormInstance.Connection(conn2).Query[txUser]().OrderBy("id").Get()
	require.NoError(t, err)
	require.Len(t, conn2Users, 2)
	assert.Equal(t, []string{"DB2Root", "DB2Nested"}, []string{conn2Users[0].Name, conn2Users[1].Name})

	events = nil
	require.NoError(t, db1.Transaction(func(tx1 contractsdb.Tx) error {
		if _, err := tx1.Table("users").Insert(map[string]any{"name": "DB1Committed", "email": "db1-ok@example.com"}); err != nil {
			return err
		}
		if err := tx1.AfterCommit(func() error {
			events = append(events, "conn1:tx:commit")
			return nil
		}); err != nil {
			return err
		}
		if err := tx1.AfterRollBack(func() error {
			events = append(events, "conn1:tx:rollback")
			return nil
		}); err != nil {
			return err
		}

		// Inside conn1's succeeding transaction, conn2 runs a failing transaction.
		conn2Err := db2.Transaction(func(tx2 contractsdb.Tx) error {
			if _, err := tx2.Table("users").Insert(map[string]any{"name": "DB2RolledBack", "email": "db2-fail@example.com"}); err != nil {
				return err
			}
			if err := tx2.AfterCommit(func() error {
				events = append(events, "conn2:tx:commit")
				return nil
			}); err != nil {
				return err
			}
			if err := tx2.AfterRollBack(func() error {
				events = append(events, "conn2:tx:rollback")
				return nil
			}); err != nil {
				return err
			}
			return assert.AnError
		})
		require.ErrorIs(t, conn2Err, assert.AnError)
		assert.Equal(t, []string{"conn2:tx:rollback"}, events,
			"conn2 rollback must fire only conn2 AfterRollBack while conn1 is still pending")

		return nil
	}))

	assert.Equal(t, []string{"conn2:tx:rollback", "conn1:tx:commit"}, events)

	finalConn1Users, err := ormInstance.Connection(conn1).Query[txUser]().Get()
	require.NoError(t, err)
	require.Len(t, finalConn1Users, 1)
	assert.Equal(t, "DB1Committed", finalConn1Users[0].Name)

	finalConn2Users, err := ormInstance.Connection(conn2).Query[txUser]().OrderBy("id").Get()
	require.NoError(t, err)
	require.Len(t, finalConn2Users, 2, "conn2 failed transaction must leave only its 2 earlier committed rows")
}
