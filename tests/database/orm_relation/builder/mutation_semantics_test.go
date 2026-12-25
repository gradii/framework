package builder

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	databaseorm "github.com/gradii/framework/database/orm"
)

type mutationUser struct {
	ID        uint64                `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	Name      string                `gorm:"column:name" db:"name"`
	Avatar    string                `gorm:"column:avatar" db:"avatar"`
	DeletedAt databaseorm.DeletedAt `gorm:"column:deleted_at" db:"deleted_at"`
	Books     []*mutationBook       `gorm:"-" db:"-"`
}

func (mutationUser) TableName() string { return "mut_users" }

func (mutationUser) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Books": contractsorm.HasMany{
			Related:    &mutationBook{},
			ForeignKey: "user_id",
			LocalKey:   "id",
		},
	}
}

type mutationBook struct {
	ID     uint64 `gorm:"column:id;primaryKey;autoIncrement" db:"id"`
	UserID uint64 `gorm:"column:user_id" db:"user_id"`
	Name   string `gorm:"column:name" db:"name"`
}

func (mutationBook) TableName() string { return "mut_books" }

// TestBuilderReadsMatchLaravelMutationSemantics runs the Laravel builder mutation-vs-clone matrix
// against a real sqlite database so every mutating read, non-mutating read, ForceDelete, and
// eager-load isolation invariant is verified without requiring external database containers.
func TestBuilderReadsMatchLaravelMutationSemantics(t *testing.T) {
	tx := newRelationQuery(t)
	runRelationSchema(t, tx,
		`create table mut_users (id integer primary key autoincrement, name text, avatar text, deleted_at datetime)`,
		`create table mut_books (id integer primary key autoincrement, user_id integer, name text)`,
	)

	var ids []any
	for _, name := range []string{"reads_state_a", "reads_state_b", "reads_state_c"} {
		created := &mutationUser{Name: name}
		require.NoError(t, tx.Query[mutationUser]().Create(created))
		ids = append(ids, created.ID)
		require.NoError(t, tx.Query[mutationBook]().Create(&mutationBook{UserID: created.ID, Name: name + "_book"}))
	}

	t.Run("mutating reads mutate receiver in place and Clone isolates", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			setup       func(q contractsorm.Query[mutationUser]) contractsorm.Query[mutationUser]
			run         func(q contractsorm.Query[mutationUser])
			wantMutated int
			wantCloned  int
		}{
			{
				name: "First",
				run: func(q contractsorm.Query[mutationUser]) {
					_, err := q.First()
					require.NoError(t, err)
				},
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name: "FirstOr",
				run: func(q contractsorm.Query[mutationUser]) {
					_, err := q.FirstOr(func() (*mutationUser, error) { return nil, nil })
					require.NoError(t, err)
				},
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name: "FirstOrFail",
				run: func(q contractsorm.Query[mutationUser]) {
					_, err := q.FirstOrFail()
					require.NoError(t, err)
				},
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name: "FirstOrNew",
				run: func(q contractsorm.Query[mutationUser]) {
					_, err := q.FirstOrNew(map[string]any{"name": "reads_state_a"})
					require.NoError(t, err)
				},
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name: "Find",
				run: func(q contractsorm.Query[mutationUser]) {
					_, err := q.Find(ids[0])
					require.NoError(t, err)
				},
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name: "FindOrFail",
				run: func(q contractsorm.Query[mutationUser]) {
					_, err := q.FindOrFail(ids[0])
					require.NoError(t, err)
				},
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name: "FindOr",
				run: func(q contractsorm.Query[mutationUser]) {
					_, err := q.FindOr(ids[0], func() (*mutationUser, error) { return nil, nil })
					require.NoError(t, err)
				},
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name: "FindOrFailKeys",
				run: func(q contractsorm.Query[mutationUser]) {
					_, err := q.FindManyOrFail(ids[:2])
					require.NoError(t, err)
				},
				wantMutated: 2,
				wantCloned:  3,
			},
			{
				name: "FindOrKeys",
				run: func(q contractsorm.Query[mutationUser]) {
					_, err := q.FindManyOr(ids[:2], func() ([]mutationUser, error) { return nil, nil })
					require.NoError(t, err)
				},
				wantMutated: 2,
				wantCloned:  3,
			},
			{
				name: "FindMany",
				run: func(q contractsorm.Query[mutationUser]) {
					_, err := q.FindMany(ids[:2])
					require.NoError(t, err)
				},
				wantMutated: 2,
				wantCloned:  3,
			},
			{
				name:  "Sole",
				setup: func(q contractsorm.Query[mutationUser]) contractsorm.Query[mutationUser] { return q.Where("name", "reads_state_a") },
				run: func(q contractsorm.Query[mutationUser]) {
					_, err := q.Sole()
					require.NoError(t, err)
				},
				wantMutated: 1,
				wantCloned:  1,
			},
			{
				name: "Value",
				run: func(q contractsorm.Query[mutationUser]) {
					_, _, err := q.ValueOf[string]("name")
					require.NoError(t, err)
				},
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name: "ValueOrFail",
				run: func(q contractsorm.Query[mutationUser]) {
					_, err := q.ValueOrFailOf[string]("name")
					require.NoError(t, err)
				},
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name: "Paginate",
				run: func(q contractsorm.Query[mutationUser]) {
					_, _, err := q.Paginate(1, 2)
					require.NoError(t, err)
				},
				wantMutated: 2,
				wantCloned:  3,
			},
			{
				name: "SimplePaginate",
				run: func(q contractsorm.Query[mutationUser]) {
					_, _, err := q.SimplePaginate(1, 2)
					require.NoError(t, err)
				},
				wantMutated: 3,
				wantCloned:  3,
			},
			{
				name:  "CursorPaginate",
				setup: func(q contractsorm.Query[mutationUser]) contractsorm.Query[mutationUser] { return q.OrderBy("id") },
				run: func(q contractsorm.Query[mutationUser]) {
					_, _, err := q.CursorPaginate(2, "")
					require.NoError(t, err)
				},
				wantMutated: 3,
				wantCloned:  3,
			},
			{
				name: "Chunk",
				run: func(q contractsorm.Query[mutationUser]) {
					require.NoError(t, q.Chunk(2, func([]mutationUser, int) error { return nil }))
				},
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name: "Each",
				run: func(q contractsorm.Query[mutationUser]) {
					require.NoError(t, q.Each(func(*mutationUser, int) error { return nil }))
				},
				wantMutated: 3,
				wantCloned:  3,
			},
			{
				name: "Lazy",
				run: func(q contractsorm.Query[mutationUser]) {
					require.NoError(t, q.Lazy(func(*mutationUser, int) error { return nil }, 2))
				},
				wantMutated: 1,
				wantCloned:  3,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				query := tx.Query[mutationUser]().Where("name", "like", "reads_state_%")
				if tc.setup != nil {
					query = tc.setup(query)
				}
				cloned := query.Clone()
				before := query.ToSql().Get()

				tc.run(query)

				assert.NotEqual(t, before, query.ToSql().Get(), "expected %s to mutate receiver in place like Laravel", tc.name)
				assert.Equal(t, before, cloned.ToSql().Get(), "Clone() must stay untouched")

				fromMutated, err := query.Get()
				require.NoError(t, err)
				assert.Len(t, fromMutated, tc.wantMutated)

				fromClone, err := cloned.Get()
				require.NoError(t, err)
				assert.Len(t, fromClone, tc.wantCloned)
			})
		}
	})

	t.Run("non-mutating reads leave receiver unchanged", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			run  func(q contractsorm.Query[mutationUser])
		}{
			{"Get", func(q contractsorm.Query[mutationUser]) {
				_, err := q.Get()
				require.NoError(t, err)
			}},
			{"GetColumns", func(q contractsorm.Query[mutationUser]) {
				_, err := q.Get("id", "name")
				require.NoError(t, err)
			}},
			{"Pluck", func(q contractsorm.Query[mutationUser]) {
				_, err := q.PluckValues[string]("name")
				require.NoError(t, err)
			}},
			{"Exists", func(q contractsorm.Query[mutationUser]) {
				ok, err := q.Exists()
				require.NoError(t, err)
				assert.True(t, ok)
			}},
			{"Count", func(q contractsorm.Query[mutationUser]) {
				count, err := q.Count()
				require.NoError(t, err)
				assert.Equal(t, int64(3), count)
			}},
			{"GetCountForPagination", func(q contractsorm.Query[mutationUser]) {
				count, err := q.GetCountForPagination()
				require.NoError(t, err)
				assert.Equal(t, int64(3), count)
			}},
			{"Cursor", func(q contractsorm.Query[mutationUser]) {
				for row := range q.Cursor() {
					var got mutationUser
					require.NoError(t, row.Scan(&got))
				}
			}},
			{"ChunkById", func(q contractsorm.Query[mutationUser]) {
				require.NoError(t, q.ChunkById(2, func([]mutationUser, int) error { return nil }))
			}},
			{"LazyById", func(q contractsorm.Query[mutationUser]) {
				require.NoError(t, q.LazyById(2, func(*mutationUser, int) error { return nil }))
			}},
			{"FirstOrCreate", func(q contractsorm.Query[mutationUser]) {
				_, err := q.FirstOrCreate(map[string]any{"name": "reads_state_a"})
				require.NoError(t, err)
			}},
			{"UpdateOrCreate", func(q contractsorm.Query[mutationUser]) {
				_, err := q.UpdateOrCreate(map[string]any{"name": "reads_state_a"}, map[string]any{"avatar": "uoc"})
				require.NoError(t, err)
			}},
			{"ToSqlFirst", func(q contractsorm.Query[mutationUser]) { q.ToSql().First() }},
			{"ToSqlFind", func(q contractsorm.Query[mutationUser]) { q.ToSql().Find(ids[0]) }},
			{"ToRawSqlFirst", func(q contractsorm.Query[mutationUser]) { q.ToRawSql().First() }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				query := tx.Query[mutationUser]().Where("name", "like", "reads_state_%")
				before := query.ToSql().Get()

				tc.run(query)

				assert.Equal(t, before, query.ToSql().Get(), "%s must not mutate receiver", tc.name)
				after, err := query.Get()
				require.NoError(t, err)
				assert.Len(t, after, 3)
			})
		}

		t.Run("CountWithAliasedSelect", func(t *testing.T) {
			query := tx.Query[mutationUser]().
				Select("name as n").
				Where("name", "like", "reads_state_%")
			before := query.ToSql().Get()

			count, err := query.Count()
			require.NoError(t, err)
			assert.Equal(t, int64(3), count)
			assert.Equal(t, before, query.ToSql().Get(), "Count must not strip alias from receiver select")
		})
	})

	t.Run("ForceDelete skips all scopes and leaves receiver unmutated", func(t *testing.T) {
		target := &mutationUser{Name: "reads_force_delete_target", Avatar: "skip_me"}
		require.NoError(t, tx.Query[mutationUser]().Create(target))
		_, err := tx.Query[mutationUser]().Delete(target)
		require.NoError(t, err)

		query := tx.Query[mutationUser]().
			ApplyScope("only_kept", func(q contractsorm.Query[mutationUser]) contractsorm.Query[mutationUser] {
				return q.Where("avatar", "kept")
			}).
			Where("id", target.ID)
		before := query.ToSql().Get()

		res, err := query.ForceDelete()
		require.NoError(t, err)
		assert.Equal(t, int64(1), res.RowsAffected)
		assert.Equal(t, before, query.ToSql().Get())

		check, err := tx.Query[mutationUser]().WithTrashed().Where("id", target.ID).Get()
		require.NoError(t, err)
		assert.Empty(t, check)
	})

	t.Run("ForceDelete keeps explicit OnlyTrashed while skipping mounted scopes and leaving receiver unmutated", func(t *testing.T) {
		live := &mutationUser{Name: "reads_fd_only_trashed_live", Avatar: "skip_me"}
		trashed := &mutationUser{Name: "reads_fd_only_trashed_dead", Avatar: "skip_me"}
		require.NoError(t, tx.Query[mutationUser]().Create(live))
		require.NoError(t, tx.Query[mutationUser]().Create(trashed))
		_, err := tx.Query[mutationUser]().Delete(trashed)
		require.NoError(t, err)

		query := tx.Query[mutationUser]().
			ApplyScope("only_kept", func(q contractsorm.Query[mutationUser]) contractsorm.Query[mutationUser] {
				return q.Where("avatar", "kept")
			}).
			OnlyTrashed().
			WhereIn("id", []any{live.ID, trashed.ID})
		before := query.ToSql().Get()

		res, err := query.ForceDelete()
		require.NoError(t, err)
		assert.Equal(t, int64(1), res.RowsAffected)
		assert.Equal(t, before, query.ToSql().Get())

		remaining, err := tx.Query[mutationUser]().WithTrashed().WhereIn("id", []any{live.ID, trashed.ID}).Get()
		require.NoError(t, err)
		require.Len(t, remaining, 1)
		assert.Equal(t, live.ID, remaining[0].ID)

		_, err = tx.Query[mutationUser]().Where("id", live.ID).ForceDelete()
		require.NoError(t, err)
	})

	t.Run("ForceDelete keeps explicit WhereHas while skipping mounted scopes and leaving receiver unmutated", func(t *testing.T) {
		withBook := &mutationUser{Name: "reads_fd_wherehas_match", Avatar: "skip_me"}
		withoutBook := &mutationUser{Name: "reads_fd_wherehas_other", Avatar: "skip_me"}
		require.NoError(t, tx.Query[mutationUser]().Create(withBook))
		require.NoError(t, tx.Query[mutationUser]().Create(withoutBook))
		require.NoError(t, tx.Query[mutationBook]().Create(&mutationBook{UserID: withBook.ID, Name: "reads_fd_special_book"}))
		_, err := tx.Query[mutationUser]().Delete(withBook)
		require.NoError(t, err)

		query := tx.Query[mutationUser]().
			ApplyScope("only_kept", func(q contractsorm.Query[mutationUser]) contractsorm.Query[mutationUser] {
				return q.Where("avatar", "kept")
			}).
			WhereHasRel[mutationBook]("Books", func(q contractsorm.Query[mutationBook]) contractsorm.Query[mutationBook] {
				return q.Where("name", "reads_fd_special_book")
			})
		before := query.ToSql().Get()

		res, err := query.ForceDelete()
		require.NoError(t, err)
		assert.Equal(t, int64(1), res.RowsAffected)
		assert.Equal(t, before, query.ToSql().Get())

		remaining, err := tx.Query[mutationUser]().WithTrashed().WhereIn("id", []any{withBook.ID, withoutBook.ID}).Get()
		require.NoError(t, err)
		require.Len(t, remaining, 1)
		assert.Equal(t, withoutBook.ID, remaining[0].ID)

		_, err = tx.Query[mutationUser]().Where("id", withoutBook.ID).ForceDelete()
		require.NoError(t, err)
	})

	t.Run("scope-added eager loads do not leak onto receiver", func(t *testing.T) {
		query := tx.Query[mutationUser]().
			Where("name", "like", "reads_state_%").
			ApplyScope("with_books", func(q contractsorm.Query[mutationUser]) contractsorm.Query[mutationUser] {
				return q.With("Books")
			})

		withScope, err := query.Get()
		require.NoError(t, err)
		require.Len(t, withScope, 3)
		for _, u := range withScope {
			require.Len(t, u.Books, 1)
		}

		query = query.RemoveScope("with_books")
		withoutScope, err := query.Get()
		require.NoError(t, err)
		require.Len(t, withoutScope, 3)
		for _, u := range withoutScope {
			assert.Empty(t, u.Books)
		}
	})
}
