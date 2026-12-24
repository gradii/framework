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

func setupTxModelTables(t *testing.T, query contractsorm.Query) {
	t.Helper()

	runTransactionSchema(t, query,
		`create table users (id integer primary key autoincrement, name text not null, email text not null unique)`,
		`create table posts (id integer primary key autoincrement, user_id integer not null, title text not null, content text not null, foreign key (user_id) references users(id))`,
	)
}

func cloneTxQuery(t *testing.T, query contractsorm.Query) contractsorm.Query {
	t.Helper()

	cloner, ok := query.(contractsorm.QueryWithClone)
	require.True(t, ok, "transaction query must implement QueryWithClone")

	return cloner.Clone()
}

func TestOrmTransaction_CommitPersistsModelAndRelationCreates(t *testing.T) {
	ormInstance, _ := newTransactionHarness(t)
	setupTxModelTables(t, ormInstance.Query())

	err := ormInstance.Transaction(func(tx contractsorm.Query) error {
		assert.True(t, tx.InTransaction(), "tx inside Transaction callback must report InTransaction() == true")

		alice := txUser{Name: "Alice", Email: "alice@example.com"}
		if err := cloneTxQuery(t, tx).Create(&alice); err != nil {
			return err
		}
		require.NotZero(t, alice.ID)

		firstPost := txPost{Title: "First Post", Content: "Hello World"}
		if err := cloneTxQuery(t, tx).Related(&alice, "Posts").(contractsorm.HasManyRelation).Create(&firstPost); err != nil {
			return err
		}
		require.Equal(t, alice.ID, firstPost.UserID)

		// Verify uncommitted writes are immediately visible inside tx.
		var inTxUsers []txUser
		if err := cloneTxQuery(t, tx).Model(&txUser{}).With("Posts").Get(&inTxUsers); err != nil {
			return err
		}
		require.Len(t, inTxUsers, 1)
		require.Len(t, inTxUsers[0].Posts, 1)
		assert.Equal(t, "First Post", inTxUsers[0].Posts[0].Title)

		return nil
	})
	require.NoError(t, err)

	// Verify data persisted after transaction commit.
	var users []txUser
	require.NoError(t, ormInstance.Query().Model(&txUser{}).With("Posts").Get(&users))
	require.Len(t, users, 1)
	assert.Equal(t, "Alice", users[0].Name)
	assert.Equal(t, "alice@example.com", users[0].Email)
	require.Len(t, users[0].Posts, 1)
	assert.Equal(t, "First Post", users[0].Posts[0].Title)
	assert.Equal(t, "Hello World", users[0].Posts[0].Content)
}

func TestOrmTransaction_RollbackOnErrorRevertsAllModelAndRelationWrites(t *testing.T) {
	ormInstance, _ := newTransactionHarness(t)
	setupTxModelTables(t, ormInstance.Query())

	baseline := txUser{Name: "Baseline", Email: "baseline@example.com"}
	require.NoError(t, ormInstance.Query().Create(&baseline))

	txErr := ormInstance.Transaction(func(tx contractsorm.Query) error {
		charlie := txUser{Name: "Charlie", Email: "charlie@example.com"}
		if err := cloneTxQuery(t, tx).Create(&charlie); err != nil {
			return err
		}

		post := txPost{Title: "Rolled Back Post", Content: "Should never persist"}
		if err := cloneTxQuery(t, tx).Related(&charlie, "Posts").(contractsorm.HasManyRelation).Create(&post); err != nil {
			return err
		}

		if _, err := cloneTxQuery(t, tx).Model(&txUser{}).Where("id", baseline.ID).Update("email", "mutated@example.com"); err != nil {
			return err
		}

		// Verify all mutations are visible inside tx prior to error return.
		count, err := cloneTxQuery(t, tx).Model(&txUser{}).Count()
		if err != nil {
			return err
		}
		assert.Equal(t, int64(2), count)

		return assert.AnError
	})
	require.ErrorIs(t, txErr, assert.AnError)

	// Verify Charlie, Charlie's post, and Baseline's email update were all rolled back.
	var users []txUser
	require.NoError(t, ormInstance.Query().Model(&txUser{}).OrderBy("id").Get(&users))
	require.Len(t, users, 1)
	assert.Equal(t, "Baseline", users[0].Name)
	assert.Equal(t, "baseline@example.com", users[0].Email)

	postCount, err := ormInstance.Query().Model(&txPost{}).Count()
	require.NoError(t, err)
	assert.Zero(t, postCount)
}

func TestOrmTransaction_SaveUpdateDeleteVisibilityCommitAndRollback(t *testing.T) {
	ormInstance, _ := newTransactionHarness(t)
	setupTxModelTables(t, ormInstance.Query())

	removable := txUser{Name: "Removable", Email: "remove@example.com"}
	require.NoError(t, ormInstance.Query().Create(&removable))

	// 1. Commit path: Save (insert + update), Update, Delete, and Related.Create.
	var savedID uint64
	require.NoError(t, ormInstance.Transaction(func(tx contractsorm.Query) error {
		u1 := txUser{Name: "User1", Email: "user1@example.com"}
		if err := cloneTxQuery(t, tx).Save(&u1); err != nil {
			return err
		}
		require.NotZero(t, u1.ID)
		savedID = u1.ID

		// Keyed Save updates the uncommitted row inside the same transaction.
		u1.Name = "User1Saved"
		if err := cloneTxQuery(t, tx).Save(&u1); err != nil {
			return err
		}

		// Query Update mutates email inside tx.
		if _, err := cloneTxQuery(t, tx).Model(&txUser{}).Where("id", u1.ID).Update("email", "updated1@example.com"); err != nil {
			return err
		}

		// Delete pre-existing row inside tx.
		if _, err := cloneTxQuery(t, tx).Delete(&removable); err != nil {
			return err
		}

		var check txUser
		if err := cloneTxQuery(t, tx).Where("id", u1.ID).First(&check); err != nil {
			return err
		}
		assert.Equal(t, "User1Saved", check.Name)
		assert.Equal(t, "updated1@example.com", check.Email)

		remaining, err := cloneTxQuery(t, tx).Model(&txUser{}).Count()
		if err != nil {
			return err
		}
		assert.Equal(t, int64(1), remaining)

		return nil
	}))

	var committed []txUser
	require.NoError(t, ormInstance.Query().Model(&txUser{}).Get(&committed))
	require.Len(t, committed, 1)
	assert.Equal(t, savedID, committed[0].ID)
	assert.Equal(t, "User1Saved", committed[0].Name)
	assert.Equal(t, "updated1@example.com", committed[0].Email)

	// 2. Rollback path: Save update, Delete, and new Create all revert on error.
	err := ormInstance.Transaction(func(tx contractsorm.Query) error {
		mutated := committed[0]
		mutated.Name = "DiscardedSave"
		if err := cloneTxQuery(t, tx).Save(&mutated); err != nil {
			return err
		}
		if _, err := cloneTxQuery(t, tx).Model(&txUser{}).Where("id", savedID).Delete(); err != nil {
			return err
		}
		count, err := cloneTxQuery(t, tx).Model(&txUser{}).Count()
		if err != nil {
			return err
		}
		assert.Zero(t, count)

		return assert.AnError
	})
	require.ErrorIs(t, err, assert.AnError)

	var afterRollback txUser
	require.NoError(t, ormInstance.Query().Where("id", savedID).First(&afterRollback))
	assert.Equal(t, "User1Saved", afterRollback.Name)
	assert.Equal(t, "updated1@example.com", afterRollback.Email)
}

func TestOrmTransaction_FirstOrCreateCreateOrFirstAndUpdateOrCreate(t *testing.T) {
	ormInstance, _ := newTransactionHarness(t)
	setupTxModelTables(t, ormInstance.Query())

	// Seed one existing user so CreateOrFirst hits the unique constraint inside tx (exercising
	// withSavepointIfNeeded inside an active transaction without poisoning subsequent writes).
	existing := txUser{Name: "Existing", Email: "existing@example.com"}
	require.NoError(t, ormInstance.Query().Create(&existing))

	// 1. Commit path.
	require.NoError(t, ormInstance.Transaction(func(tx contractsorm.Query) error {
		// FirstOrCreate creates missing row, then finds the uncommitted row on second call.
		var focCreated txUser
		if err := cloneTxQuery(t, tx).FirstOrCreate(
			&focCreated,
			map[string]any{"email": "foc@example.com"},
			map[string]any{"name": "FirstCreated"},
		); err != nil {
			return err
		}
		require.NotZero(t, focCreated.ID)

		var focFound txUser
		if err := cloneTxQuery(t, tx).FirstOrCreate(
			&focFound,
			map[string]any{"email": "foc@example.com"},
			map[string]any{"name": "IgnoredName"},
		); err != nil {
			return err
		}
		assert.Equal(t, focCreated.ID, focFound.ID)
		assert.Equal(t, "FirstCreated", focFound.Name)

		// CreateOrFirst on duplicate email recovers via savepoint and reads back existing row.
		var cofExisting txUser
		if err := cloneTxQuery(t, tx).CreateOrFirst(
			&cofExisting,
			map[string]any{"email": "existing@example.com"},
			map[string]any{"name": "DuplicateAttempt"},
		); err != nil {
			return err
		}
		assert.Equal(t, existing.ID, cofExisting.ID)
		assert.Equal(t, "Existing", cofExisting.Name)

		// CreateOrFirst on fresh email inserts cleanly in the still-healthy transaction.
		var cofFresh txUser
		if err := cloneTxQuery(t, tx).CreateOrFirst(
			&cofFresh,
			map[string]any{"email": "cof@example.com"},
			map[string]any{"name": "CreatedFirst"},
		); err != nil {
			return err
		}
		require.NotZero(t, cofFresh.ID)

		// UpdateOrCreate updates the uncommitted foc@example.com row and creates uoc@example.com.
		var uocUpdated txUser
		if err := cloneTxQuery(t, tx).UpdateOrCreate(
			&uocUpdated,
			map[string]any{"email": "foc@example.com"},
			map[string]any{"name": "UpdatedViaUOC"},
		); err != nil {
			return err
		}
		assert.Equal(t, focCreated.ID, uocUpdated.ID)
		assert.Equal(t, "UpdatedViaUOC", uocUpdated.Name)

		var uocCreated txUser
		if err := cloneTxQuery(t, tx).UpdateOrCreate(
			&uocCreated,
			map[string]any{"email": "uoc@example.com"},
			map[string]any{"name": "CreatedViaUOC"},
		); err != nil {
			return err
		}
		require.NotZero(t, uocCreated.ID)

		return nil
	}))

	var persisted []txUser
	require.NoError(t, ormInstance.Query().Model(&txUser{}).OrderBy("id").Get(&persisted))
	require.Len(t, persisted, 4)
	assert.Equal(t, []string{"Existing", "UpdatedViaUOC", "CreatedFirst", "CreatedViaUOC"}, []string{
		persisted[0].Name,
		persisted[1].Name,
		persisted[2].Name,
		persisted[3].Name,
	})

	// 2. Rollback path: FirstOrCreate, CreateOrFirst, and UpdateOrCreate all revert on error.
	err := ormInstance.Transaction(func(tx contractsorm.Query) error {
		var tmp1, tmp2, tmp3 txUser
		if err := cloneTxQuery(t, tx).FirstOrCreate(&tmp1, map[string]any{"email": "rb1@example.com"}, map[string]any{"name": "RB1"}); err != nil {
			return err
		}
		if err := cloneTxQuery(t, tx).CreateOrFirst(&tmp2, map[string]any{"email": "rb2@example.com"}, map[string]any{"name": "RB2"}); err != nil {
			return err
		}
		if err := cloneTxQuery(t, tx).UpdateOrCreate(&tmp3, map[string]any{"email": "existing@example.com"}, map[string]any{"name": "MutatedExisting"}); err != nil {
			return err
		}

		return assert.AnError
	})
	require.ErrorIs(t, err, assert.AnError)

	countAfterRollback, err := ormInstance.Query().Model(&txUser{}).Count()
	require.NoError(t, err)
	assert.Equal(t, int64(4), countAfterRollback)

	var existingReloaded txUser
	require.NoError(t, ormInstance.Query().Where("id", existing.ID).First(&existingReloaded))
	assert.Equal(t, "Existing", existingReloaded.Name)
}

func TestOrmTransaction_PanicRollsBackAndPropagatesError(t *testing.T) {
	ormInstance, _ := newTransactionHarness(t)
	setupTxModelTables(t, ormInstance.Query())

	err := ormInstance.Transaction(func(tx contractsorm.Query) error {
		u := txUser{Name: "Panicking", Email: "panic@example.com"}
		require.NoError(t, cloneTxQuery(t, tx).Create(&u))
		p := txPost{Title: "Panic Post", Content: "Must roll back"}
		require.NoError(t, cloneTxQuery(t, tx).Related(&u, "Posts").(contractsorm.HasManyRelation).Create(&p))

		panic("simulated failure inside orm transaction")
	})
	require.Error(t, err)
	assert.Contains(t, err.Error(), "simulated failure inside orm transaction")

	userCount, err := ormInstance.Query().Model(&txUser{}).Count()
	require.NoError(t, err)
	assert.Zero(t, userCount)

	postCount, err := ormInstance.Query().Model(&txPost{}).Count()
	require.NoError(t, err)
	assert.Zero(t, postCount)
}

func TestOrmTransaction_NestedSavepointRollbackPreservesOuterModelAndRelationWrites(t *testing.T) {
	ormInstance, _ := newTransactionHarness(t)
	setupTxModelTables(t, ormInstance.Query())

	err := ormInstance.Transaction(func(tx contractsorm.Query) error {
		// 1. Outer write BEFORE nested savepoint.
		outerBefore := txUser{Name: "OuterBefore", Email: "before@example.com"}
		if err := cloneTxQuery(t, tx).Create(&outerBefore); err != nil {
			return err
		}
		outerBeforePost := txPost{Title: "OuterBeforePost", Content: "Kept"}
		if err := cloneTxQuery(t, tx).Related(&outerBefore, "Posts").(contractsorm.HasManyRelation).Create(&outerBeforePost); err != nil {
			return err
		}

		// 2. Open nested transaction (savepoint) and roll back inner model + relation writes.
		innerTx, err := tx.BeginTransaction()
		if err != nil {
			return err
		}

		innerUser := txUser{Name: "InnerRolledBack", Email: "inner@example.com"}
		if err := cloneTxQuery(t, innerTx).Create(&innerUser); err != nil {
			return err
		}
		innerPost := txPost{Title: "InnerDiscardedPost", Content: "Discarded"}
		if err := cloneTxQuery(t, innerTx).Related(&innerUser, "Posts").(contractsorm.HasManyRelation).Create(&innerPost); err != nil {
			return err
		}

		if err := innerTx.Rollback(); err != nil {
			return err
		}

		// 3. Subsequent outer write AFTER inner savepoint rollback must still succeed and commit cleanly.
		outerAfter := txUser{Name: "OuterAfter", Email: "after@example.com"}
		if err := cloneTxQuery(t, tx).Create(&outerAfter); err != nil {
			return err
		}
		outerAfterPost := txPost{Title: "OuterAfterPost", Content: "Also Kept"}
		if err := cloneTxQuery(t, tx).Related(&outerAfter, "Posts").(contractsorm.HasManyRelation).Create(&outerAfterPost); err != nil {
			return err
		}

		return nil
	})
	require.NoError(t, err, "inner savepoint rollback must not poison outer ORM transaction")

	var users []txUser
	require.NoError(t, ormInstance.Query().Model(&txUser{}).With("Posts").OrderBy("id").Get(&users))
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
	setupTxModelTables(t, ormInstance.Connection(conn1).Query())
	setupTxModelTables(t, ormInstance.Connection(conn2).Query())

	// Seed baseline row in conn1 to verify conn1 rollback restores conn1 without touching conn2.
	conn1Baseline := txUser{Name: "Conn1Baseline", Email: "c1-base@example.com"}
	require.NoError(t, ormInstance.Connection(conn1).Query().Create(&conn1Baseline))

	// Run nested/interleaved transactions across conn1 (rolls back) and conn2 (commits).
	err := ormInstance.Connection(conn1).Transaction(func(tx1 contractsorm.Query) error {
		c1Temp := txUser{Name: "Conn1Discarded", Email: "c1-temp@example.com"}
		if err := cloneTxQuery(t, tx1).Create(&c1Temp); err != nil {
			return err
		}
		c1Post := txPost{Title: "Conn1DiscardedPost", Content: "Rolled back"}
		if err := cloneTxQuery(t, tx1).Related(&c1Temp, "Posts").(contractsorm.HasManyRelation).Create(&c1Post); err != nil {
			return err
		}

		// Commit an independent ORM transaction on conn2 while conn1's transaction is open.
		if err := ormInstance.Connection(conn2).Transaction(func(tx2 contractsorm.Query) error {
			c2User := txUser{Name: "Conn2Committed", Email: "c2-ok@example.com"}
			if err := cloneTxQuery(t, tx2).Create(&c2User); err != nil {
				return err
			}
			c2Post := txPost{Title: "Conn2CommittedPost", Content: "Persisted in conn2"}
			return cloneTxQuery(t, tx2).Related(&c2User, "Posts").(contractsorm.HasManyRelation).Create(&c2Post)
		}); err != nil {
			return err
		}

		// Abort conn1 transaction.
		return assert.AnError
	})
	require.ErrorIs(t, err, assert.AnError)

	// Verify conn1 rolled back cleanly to its baseline row with 0 posts.
	var conn1Users []txUser
	require.NoError(t, ormInstance.Connection(conn1).Query().Model(&txUser{}).With("Posts").Get(&conn1Users))
	require.Len(t, conn1Users, 1)
	assert.Equal(t, "Conn1Baseline", conn1Users[0].Name)
	assert.Empty(t, conn1Users[0].Posts)

	conn1PostCount, err := ormInstance.Connection(conn1).Query().Model(&txPost{}).Count()
	require.NoError(t, err)
	assert.Zero(t, conn1PostCount)

	// Verify conn2's committed user and post remain completely intact.
	var conn2Users []txUser
	require.NoError(t, ormInstance.Connection(conn2).Query().Model(&txUser{}).With("Posts").Get(&conn2Users))
	require.Len(t, conn2Users, 1)
	assert.Equal(t, "Conn2Committed", conn2Users[0].Name)
	require.Len(t, conn2Users[0].Posts, 1)
	assert.Equal(t, "Conn2CommittedPost", conn2Users[0].Posts[0].Title)
}

func TestOrmTransaction_MultiConnectionDBHooksAndOrmIsolationNeverCrossFire(t *testing.T) {
	// Ports fedaco's database-transactions-manager.spec.ts multi-connection transaction level and
	// callback isolation rules onto real file-backed SQLite connections shared by DB and ORM.
	ormInstance, dbInstance, conn1, conn2 := newMultiConnectionTransactionHarness(t)
	setupTxModelTables(t, ormInstance.Connection(conn1).Query())
	setupTxModelTables(t, ormInstance.Connection(conn2).Query())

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

	// 4. Verify through the ORM facade that conn1 has 0 rows while conn2 has both committed rows,
	// and reverse the roles using Transaction(...) callbacks (conn1 commits, conn2 rolls back).
	conn1Count, err := ormInstance.Connection(conn1).Query().Model(&txUser{}).Count()
	require.NoError(t, err)
	assert.Zero(t, conn1Count)

	var conn2Users []txUser
	require.NoError(t, ormInstance.Connection(conn2).Query().Model(&txUser{}).OrderBy("id").Get(&conn2Users))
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

	var finalConn1Users []txUser
	require.NoError(t, ormInstance.Connection(conn1).Query().Model(&txUser{}).Get(&finalConn1Users))
	require.Len(t, finalConn1Users, 1)
	assert.Equal(t, "DB1Committed", finalConn1Users[0].Name)

	var finalConn2Users []txUser
	require.NoError(t, ormInstance.Connection(conn2).Query().Model(&txUser{}).OrderBy("id").Get(&finalConn2Users))
	require.Len(t, finalConn2Users, 2, "conn2 failed transaction must leave only its 2 earlier committed rows")
}
