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
	base := newRelationQuery(t)
	runRelationSchema(t, base,
		`create table mut_users (id integer primary key autoincrement, name text, avatar text, deleted_at datetime)`,
		`create table mut_books (id integer primary key autoincrement, user_id integer, name text)`,
	)

	var ids []any
	for _, name := range []string{"reads_state_a", "reads_state_b", "reads_state_c"} {
		created := &mutationUser{Name: name}
		require.NoError(t, cloneRelationQuery(t, base).Create(created))
		ids = append(ids, created.ID)
		require.NoError(t, cloneRelationQuery(t, base).Create(&mutationBook{UserID: created.ID, Name: name + "_book"}))
	}

	var (
		user   mutationUser
		users  []mutationUser
		names  []string
		scalar string
		total  int64
	)

	t.Run("mutating reads mutate receiver in place and Clone isolates", func(t *testing.T) {
		for _, tc := range []struct {
			name        string
			setup       func(q contractsorm.Query) contractsorm.Query
			run         func(q contractsorm.Query)
			wantMutated int
			wantCloned  int
		}{
			{
				name:        "First",
				run:         func(q contractsorm.Query) { require.NoError(t, q.First(&user)) },
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name:        "FirstOr",
				run:         func(q contractsorm.Query) { require.NoError(t, q.FirstOr(&user, func() error { return nil })) },
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name:        "FirstOrFail",
				run:         func(q contractsorm.Query) { require.NoError(t, q.FirstOrFail(&user)) },
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name: "FirstOrNew",
				run: func(q contractsorm.Query) {
					require.NoError(t, q.FirstOrNew(&user, map[string]any{"name": "reads_state_a"}))
				},
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name:        "Find",
				run:         func(q contractsorm.Query) { require.NoError(t, q.Find(&user, ids[0])) },
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name:        "FindOrFail",
				run:         func(q contractsorm.Query) { require.NoError(t, q.FindOrFail(&user, ids[0])) },
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name:        "FindOr",
				run:         func(q contractsorm.Query) { require.NoError(t, q.FindOr(&user, ids[0], func() error { return nil })) },
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name:        "FindOrFailKeys",
				run:         func(q contractsorm.Query) { require.NoError(t, q.FindOrFail(&users, ids[:2])) },
				wantMutated: 2,
				wantCloned:  3,
			},
			{
				name: "FindOrKeys",
				run: func(q contractsorm.Query) {
					require.NoError(t, q.FindOr(&users, ids[:2], func() error { return nil }))
				},
				wantMutated: 2,
				wantCloned:  3,
			},
			{
				name:        "FindMany",
				run:         func(q contractsorm.Query) { require.NoError(t, q.FindMany(&users, ids[:2])) },
				wantMutated: 2,
				wantCloned:  3,
			},
			{
				name:        "Sole",
				setup:       func(q contractsorm.Query) contractsorm.Query { return q.Where("name", "reads_state_a") },
				run:         func(q contractsorm.Query) { require.NoError(t, q.Sole(&user)) },
				wantMutated: 1,
				wantCloned:  1,
			},
			{
				name:        "Value",
				run:         func(q contractsorm.Query) { require.NoError(t, q.Value("name", &scalar)) },
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name:        "ValueOrFail",
				run:         func(q contractsorm.Query) { require.NoError(t, q.ValueOrFail("name", &scalar)) },
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name:        "Paginate",
				run:         func(q contractsorm.Query) { total = 0; require.NoError(t, q.Paginate(1, 2, &users, &total)) },
				wantMutated: 2,
				wantCloned:  3,
			},
			{
				name: "SimplePaginate",
				run: func(q contractsorm.Query) {
					_, err := q.SimplePaginate(1, 2, &users)
					require.NoError(t, err)
				},
				wantMutated: 3,
				wantCloned:  3,
			},
			{
				name:  "CursorPaginate",
				setup: func(q contractsorm.Query) contractsorm.Query { return q.OrderBy("id") },
				run: func(q contractsorm.Query) {
					_, err := q.CursorPaginate(2, "", &users)
					require.NoError(t, err)
				},
				wantMutated: 3,
				wantCloned:  3,
			},
			{
				name: "Chunk",
				run: func(q contractsorm.Query) {
					var page []mutationUser
					require.NoError(t, q.Chunk(2, &page, func(int) error { return nil }))
				},
				wantMutated: 1,
				wantCloned:  3,
			},
			{
				name: "Each",
				run: func(q contractsorm.Query) {
					var item mutationUser
					require.NoError(t, q.Each(&item, func(int) error { return nil }))
				},
				wantMutated: 3,
				wantCloned:  3,
			},
			{
				name: "Lazy",
				run: func(q contractsorm.Query) {
					var item mutationUser
					require.NoError(t, q.Lazy(&item, func(int) error { return nil }, 2))
				},
				wantMutated: 1,
				wantCloned:  3,
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				query := cloneRelationQuery(t, base).Model(&mutationUser{}).Where("name", "like", "reads_state_%")
				if tc.setup != nil {
					query = tc.setup(query)
				}
				cloned := cloneRelationQuery(t, query)
				before := query.ToSql().Get(&[]mutationUser{})

				tc.run(query)

				assert.NotEqual(t, before, query.ToSql().Get(&[]mutationUser{}), "expected %s to mutate receiver in place like Laravel", tc.name)
				assert.Equal(t, before, cloned.ToSql().Get(&[]mutationUser{}), "Clone() must stay untouched")

				var fromMutated []mutationUser
				require.NoError(t, query.Get(&fromMutated))
				assert.Len(t, fromMutated, tc.wantMutated)

				var fromClone []mutationUser
				require.NoError(t, cloned.Get(&fromClone))
				assert.Len(t, fromClone, tc.wantCloned)
			})
		}
	})

	t.Run("non-mutating reads leave receiver unchanged", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			run  func(q contractsorm.Query)
		}{
			{"Get", func(q contractsorm.Query) { require.NoError(t, q.Get(&users)) }},
			{"GetColumns", func(q contractsorm.Query) { require.NoError(t, q.Get(&users, "id", "name")) }},
			{"Pluck", func(q contractsorm.Query) { require.NoError(t, q.Pluck("name", &names)) }},
			{"Exists", func(q contractsorm.Query) {
				ok, err := q.Exists()
				require.NoError(t, err)
				assert.True(t, ok)
			}},
			{"Count", func(q contractsorm.Query) {
				count, err := q.Count()
				require.NoError(t, err)
				assert.Equal(t, int64(3), count)
			}},
			{"GetCountForPagination", func(q contractsorm.Query) {
				count, err := q.GetCountForPagination()
				require.NoError(t, err)
				assert.Equal(t, int64(3), count)
			}},
			{"Cursor", func(q contractsorm.Query) {
				for row := range q.Cursor() {
					var got mutationUser
					require.NoError(t, row.Scan(&got))
				}
			}},
			{"ChunkById", func(q contractsorm.Query) {
				var page []mutationUser
				require.NoError(t, q.ChunkById(2, &page, func(int) error { return nil }))
			}},
			{"LazyById", func(q contractsorm.Query) {
				var item mutationUser
				require.NoError(t, q.LazyById(2, &item, func(int) error { return nil }))
			}},
			{"FirstOrCreate", func(q contractsorm.Query) {
				require.NoError(t, q.FirstOrCreate(&user, map[string]any{"name": "reads_state_a"}))
			}},
			{"UpdateOrCreate", func(q contractsorm.Query) {
				require.NoError(t, q.UpdateOrCreate(&user, map[string]any{"name": "reads_state_a"}, map[string]any{"avatar": "uoc"}))
			}},
			{"ToSqlFirst", func(q contractsorm.Query) { q.ToSql().First(&mutationUser{}) }},
			{"ToSqlFind", func(q contractsorm.Query) { q.ToSql().Find(&mutationUser{}, ids[0]) }},
			{"ToRawSqlFirst", func(q contractsorm.Query) { q.ToRawSql().First(&mutationUser{}) }},
		} {
			t.Run(tc.name, func(t *testing.T) {
				query := cloneRelationQuery(t, base).Model(&mutationUser{}).Where("name", "like", "reads_state_%")
				before := query.ToSql().Get(&[]mutationUser{})

				tc.run(query)

				assert.Equal(t, before, query.ToSql().Get(&[]mutationUser{}), "%s must not mutate receiver", tc.name)
				var after []mutationUser
				require.NoError(t, query.Get(&after))
				assert.Len(t, after, 3)
			})
		}

		t.Run("CountWithAliasedSelect", func(t *testing.T) {
			query := cloneRelationQuery(t, base).Model(&mutationUser{}).
				Select("name as n").
				Where("name", "like", "reads_state_%")
			before := query.ToSql().Get(&[]mutationUser{})

			count, err := query.Count()
			require.NoError(t, err)
			assert.Equal(t, int64(3), count)
			assert.Equal(t, before, query.ToSql().Get(&[]mutationUser{}), "Count must not strip alias from receiver select")
		})
	})

	t.Run("ForceDelete skips all scopes and leaves receiver unmutated", func(t *testing.T) {
		target := &mutationUser{Name: "reads_force_delete_target", Avatar: "skip_me"}
		require.NoError(t, cloneRelationQuery(t, base).Create(target))
		_, err := cloneRelationQuery(t, base).Delete(target)
		require.NoError(t, err)

		query := cloneRelationQuery(t, base).Model(&mutationUser{}).
			ApplyScope("only_kept", func(q contractsorm.Query) contractsorm.Query {
				return q.Where("avatar", "kept")
			}).
			Where("id", target.ID)
		before := query.ToSql().Get(&[]mutationUser{})

		res, err := query.ForceDelete()
		require.NoError(t, err)
		assert.Equal(t, int64(1), res.RowsAffected)
		assert.Equal(t, before, query.ToSql().Get(&[]mutationUser{}))

		var check []mutationUser
		require.NoError(t, cloneRelationQuery(t, base).WithTrashed().Where("id", target.ID).Get(&check))
		assert.Empty(t, check)
	})

	t.Run("ForceDelete keeps explicit OnlyTrashed while skipping mounted scopes and leaving receiver unmutated", func(t *testing.T) {
		live := &mutationUser{Name: "reads_fd_only_trashed_live", Avatar: "skip_me"}
		trashed := &mutationUser{Name: "reads_fd_only_trashed_dead", Avatar: "skip_me"}
		require.NoError(t, cloneRelationQuery(t, base).Create(live))
		require.NoError(t, cloneRelationQuery(t, base).Create(trashed))
		_, err := cloneRelationQuery(t, base).Delete(trashed)
		require.NoError(t, err)

		query := cloneRelationQuery(t, base).Model(&mutationUser{}).
			ApplyScope("only_kept", func(q contractsorm.Query) contractsorm.Query {
				return q.Where("avatar", "kept")
			}).
			OnlyTrashed().
			WhereIn("id", []any{live.ID, trashed.ID})
		before := query.ToSql().Get(&[]mutationUser{})

		res, err := query.ForceDelete()
		require.NoError(t, err)
		assert.Equal(t, int64(1), res.RowsAffected)
		assert.Equal(t, before, query.ToSql().Get(&[]mutationUser{}))

		var remaining []mutationUser
		require.NoError(t, cloneRelationQuery(t, base).WithTrashed().WhereIn("id", []any{live.ID, trashed.ID}).Get(&remaining))
		require.Len(t, remaining, 1)
		assert.Equal(t, live.ID, remaining[0].ID)

		_, err = cloneRelationQuery(t, base).Where("id", live.ID).ForceDelete(&mutationUser{})
		require.NoError(t, err)
	})

	t.Run("ForceDelete keeps explicit WhereHas while skipping mounted scopes and leaving receiver unmutated", func(t *testing.T) {
		withBook := &mutationUser{Name: "reads_fd_wherehas_match", Avatar: "skip_me"}
		withoutBook := &mutationUser{Name: "reads_fd_wherehas_other", Avatar: "skip_me"}
		require.NoError(t, cloneRelationQuery(t, base).Create(withBook))
		require.NoError(t, cloneRelationQuery(t, base).Create(withoutBook))
		require.NoError(t, cloneRelationQuery(t, base).Create(&mutationBook{UserID: withBook.ID, Name: "reads_fd_special_book"}))
		_, err := cloneRelationQuery(t, base).Delete(withBook)
		require.NoError(t, err)

		query := cloneRelationQuery(t, base).Model(&mutationUser{}).
			ApplyScope("only_kept", func(q contractsorm.Query) contractsorm.Query {
				return q.Where("avatar", "kept")
			}).
			WhereHas("Books", func(q contractsorm.Query) contractsorm.Query {
				return q.Where("name", "reads_fd_special_book")
			})
		before := query.ToSql().Get(&[]mutationUser{})

		res, err := query.ForceDelete()
		require.NoError(t, err)
		assert.Equal(t, int64(1), res.RowsAffected)
		assert.Equal(t, before, query.ToSql().Get(&[]mutationUser{}))

		var remaining []mutationUser
		require.NoError(t, cloneRelationQuery(t, base).WithTrashed().WhereIn("id", []any{withBook.ID, withoutBook.ID}).Get(&remaining))
		require.Len(t, remaining, 1)
		assert.Equal(t, withoutBook.ID, remaining[0].ID)

		_, err = cloneRelationQuery(t, base).Where("id", withoutBook.ID).ForceDelete(&mutationUser{})
		require.NoError(t, err)
	})

	t.Run("scope-added eager loads do not leak onto receiver", func(t *testing.T) {
		query := cloneRelationQuery(t, base).Model(&mutationUser{}).
			Where("name", "like", "reads_state_%").
			ApplyScope("with_books", func(q contractsorm.Query) contractsorm.Query {
				return q.With("Books")
			})

		var withScope []mutationUser
		require.NoError(t, query.Get(&withScope))
		require.Len(t, withScope, 3)
		for _, u := range withScope {
			require.Len(t, u.Books, 1)
		}

		query.RemoveScope("with_books")
		var withoutScope []mutationUser
		require.NoError(t, query.Get(&withoutScope))
		require.Len(t, withoutScope, 3)
		for _, u := range withoutScope {
			assert.Empty(t, u.Books)
		}
	})
}
