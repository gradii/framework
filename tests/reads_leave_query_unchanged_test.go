package tests

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
	"github.com/gradii/sqlserver"
)

// TestReadsMatchLaravelMutationSemantics pins 1:1 alignment with Laravel's Eloquent/Query builder
// mutation-vs-clone rules:
//   - Mutating reads (First/FirstOr/FirstOrFail/FirstOrNew, Find/FindOrFail/FindOr/FindMany, Sole,
//     Value/ValueOrFail, Paginate/SimplePaginate/CursorPaginate, Chunk/Each/Lazy) mutate the
//     receiver in place, so callers that want an unmodified base query must Clone() first.
//   - Non-mutating reads (Get, Get with columns, Pluck, Exists, Count, GetCountForPagination,
//     Cursor, ChunkById, LazyById, FirstOrCreate/UpdateOrCreate lookup, ToSql/ToRawSql) leave the
//     receiver unchanged.
//   - ForceDelete mirrors Eloquent\Builder::forceDelete (`return $this->query->delete()`): it skips
//     all scopes (SoftDeletingScope and mounted ApplyScope callbacks) and leaves the receiver
//     unmutated.
func TestReadsMatchLaravelMutationSemantics(t *testing.T) {
	queries := NewTestQueryBuilder().All("", false)
	if queries[sqlserver.Name] == nil && os.Getenv("GRADII_TEST_SQLSERVER_DSN") != "" {
		queries[sqlserver.Name] = NewTestQueryBuilder().Sqlserver("", false)
	}

	for name, fixture := range queries {
		t.Run(name, func(t *testing.T) {
			fixture.CreateTable(TestTableUsers, TestTableBooks)
			var ids []any
			for _, user := range []string{"reads_state_a", "reads_state_b", "reads_state_c"} {
				created := &User{Name: user}
				require.NoError(t, fixture.Query[User]().Create(created))
				ids = append(ids, created.ID)
			}

			var (
				names  []string
				scalar string
			)

			t.Run("mutating reads mutate receiver and Clone isolates", func(t *testing.T) {
				for _, tc := range []struct {
					name        string
					setup       func(q contractsorm.Query[User]) contractsorm.Query[User]
					run         func(q contractsorm.Query[User])
					wantMutated int // expected row count on a follow-up Get on the mutated query (-1 to skip count check)
					wantCloned  int // expected row count on the pre-read Clone
				}{
					{
						name: "First",
						run: func(q contractsorm.Query[User]) {
							_, err := q.First()
							require.NoError(t, err)
						},
						wantMutated: 1,
						wantCloned:  3,
					},
					{
						name: "FirstOr",
						run: func(q contractsorm.Query[User]) {
							_, err := q.FirstOr(func() (*User, error) { return nil, nil })
							require.NoError(t, err)
						},
						wantMutated: 1,
						wantCloned:  3,
					},
					{
						name: "FirstOrFail",
						run: func(q contractsorm.Query[User]) {
							_, err := q.FirstOrFail()
							require.NoError(t, err)
						},
						wantMutated: 1,
						wantCloned:  3,
					},
					{
						name: "FirstOrNew",
						run: func(q contractsorm.Query[User]) {
							_, err := q.FirstOrNew(map[string]any{"name": "reads_state_a"})
							require.NoError(t, err)
						},
						wantMutated: 1,
						wantCloned:  3,
					},
					{
						name: "Find",
						run: func(q contractsorm.Query[User]) {
							_, err := q.Find(ids[0])
							require.NoError(t, err)
						},
						wantMutated: 1,
						wantCloned:  3,
					},
					{
						name: "FindOrFail",
						run: func(q contractsorm.Query[User]) {
							_, err := q.FindOrFail(ids[0])
							require.NoError(t, err)
						},
						wantMutated: 1,
						wantCloned:  3,
					},
					{
						name: "FindOr",
						run: func(q contractsorm.Query[User]) {
							_, err := q.FindOr(ids[0], func() (*User, error) { return nil, nil })
							require.NoError(t, err)
						},
						wantMutated: 1,
						wantCloned:  3,
					},
					{
						name: "FindOrFailKeys",
						run: func(q contractsorm.Query[User]) {
							_, err := q.FindManyOrFail(ids[:2])
							require.NoError(t, err)
						},
						wantMutated: 2,
						wantCloned:  3,
					},
					{
						name: "FindOrKeys",
						run: func(q contractsorm.Query[User]) {
							_, err := q.FindManyOr(ids[:2], func() ([]User, error) { return nil, nil })
							require.NoError(t, err)
						},
						wantMutated: 2,
						wantCloned:  3,
					},
					{
						name: "FindMany",
						run: func(q contractsorm.Query[User]) {
							_, err := q.FindMany(ids[:2])
							require.NoError(t, err)
						},
						wantMutated: 2,
						wantCloned:  3,
					},
					{
						name:  "Sole",
						setup: func(q contractsorm.Query[User]) contractsorm.Query[User] { return q.Where("name", "reads_state_a") },
						run: func(q contractsorm.Query[User]) {
							_, err := q.Sole()
							require.NoError(t, err)
						},
						wantMutated: 1,
						wantCloned:  1,
					},
					{
						name:        "Value",
						run:         func(q contractsorm.Query[User]) { require.NoError(t, q.Value("name", &scalar)) },
						wantMutated: 1,
						wantCloned:  3,
					},
					{
						name:        "ValueOrFail",
						run:         func(q contractsorm.Query[User]) { require.NoError(t, q.ValueOrFail("name", &scalar)) },
						wantMutated: 1,
						wantCloned:  3,
					},
					{
						name: "Paginate",
						run: func(q contractsorm.Query[User]) {
							_, _, err := q.Paginate(1, 2)
							require.NoError(t, err)
						},
						wantMutated: 2,
						wantCloned:  3,
					},
					{
						name: "SimplePaginate",
						run: func(q contractsorm.Query[User]) {
							_, _, err := q.SimplePaginate(1, 2)
							require.NoError(t, err)
						},
						wantMutated: 3, // simplePaginate leaves offset 0 + limit(perPage+1) = 3
						wantCloned:  3,
					},
					{
						name:  "CursorPaginate",
						setup: func(q contractsorm.Query[User]) contractsorm.Query[User] { return q.OrderBy("id") },
						run: func(q contractsorm.Query[User]) {
							_, _, err := q.CursorPaginate(2, "")
							require.NoError(t, err)
						},
						wantMutated: 3, // cursorPaginate leaves limit(perPage+1) = 3
						wantCloned:  3,
					},
					{
						name: "Chunk",
						run: func(q contractsorm.Query[User]) {
							require.NoError(t, q.Chunk(2, func([]User, int) error { return nil }))
						},
						wantMutated: 1, // final page left offset 2, limit 2 -> 1 remaining row
						wantCloned:  3,
					},
					{
						name: "Each",
						run: func(q contractsorm.Query[User]) {
							require.NoError(t, q.Each(func(*User, int) error { return nil }))
						},
						wantMutated: 3, // enforces order by + offset 0 limit 1000
						wantCloned:  3,
					},
					{
						name: "Lazy",
						run: func(q contractsorm.Query[User]) {
							require.NoError(t, q.Lazy(func(*User, int) error { return nil }, 2))
						},
						wantMutated: 1, // final page left offset 2, limit 2 -> 1 remaining row
						wantCloned:  3,
					},
				} {
					t.Run(tc.name, func(t *testing.T) {
						query := fixture.Query[User]().Where("name", "like", "reads_state_%")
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
					run  func(q contractsorm.Query[User])
				}{
					{"Get", func(q contractsorm.Query[User]) {
						_, err := q.Get()
						require.NoError(t, err)
					}},
					{"GetColumns", func(q contractsorm.Query[User]) {
						_, err := q.Get("id", "name")
						require.NoError(t, err)
					}},
					{"Pluck", func(q contractsorm.Query[User]) { require.NoError(t, q.Pluck("name", &names)) }},
					{"Exists", func(q contractsorm.Query[User]) {
						ok, err := q.Exists()
						require.NoError(t, err)
						assert.True(t, ok)
					}},
					{"Count", func(q contractsorm.Query[User]) {
						n, err := q.Count()
						require.NoError(t, err)
						assert.Equal(t, int64(3), n)
					}},
					{"GetCountForPagination", func(q contractsorm.Query[User]) {
						n, err := q.GetCountForPagination()
						require.NoError(t, err)
						assert.Equal(t, int64(3), n)
					}},
					{"Cursor", func(q contractsorm.Query[User]) {
						for row := range q.Cursor() {
							require.NoError(t, row.Err())
						}
					}},
					{"ChunkById", func(q contractsorm.Query[User]) {
						require.NoError(t, q.ChunkById(2, func([]User, int) error { return nil }))
					}},
					{"LazyById", func(q contractsorm.Query[User]) {
						require.NoError(t, q.LazyById(2, func(*User, int) error { return nil }))
					}},
					{"FirstOrCreate", func(q contractsorm.Query[User]) {
						_, err := q.FirstOrCreate(map[string]any{"name": "reads_state_a"})
						require.NoError(t, err)
					}},
					{"UpdateOrCreate", func(q contractsorm.Query[User]) {
						_, err := q.UpdateOrCreate(map[string]any{"name": "reads_state_a"}, map[string]any{"avatar": "uoc"})
						require.NoError(t, err)
					}},
					{"ToSqlFirst", func(q contractsorm.Query[User]) { q.ToSql().First() }},
					{"ToSqlFind", func(q contractsorm.Query[User]) { q.ToSql().Find(ids[0]) }},
					{"ToRawSqlFirst", func(q contractsorm.Query[User]) { q.ToRawSql().First() }},
				} {
					t.Run(tc.name, func(t *testing.T) {
						query := fixture.Query[User]().Where("name", "like", "reads_state_%")
						before := query.ToSql().Get()

						tc.run(query)

						assert.Equal(t, before, query.ToSql().Get(), "%s must not mutate receiver", tc.name)
						after, err := query.Get()
						require.NoError(t, err)
						assert.Len(t, after, 3)
					})
				}
			})

			t.Run("ForceDelete skips all scopes and does not mutate receiver", func(t *testing.T) {
				target := &User{Name: "reads_force_delete_target", Avatar: "skip_me"}
				require.NoError(t, fixture.Query[User]().Create(target))
				_, err := fixture.Query[User]().Delete(target)
				require.NoError(t, err)

				// Mount a scope that would exclude target AND soft-delete target: ForceDelete must
				// still delete the row (matching Laravel `$this->query->delete()`) and must not set
				// withTrashed on query.
				query := fixture.Query[User]().
					ApplyScope("only_kept", func(q contractsorm.Query[User]) contractsorm.Query[User] {
						return q.Where("avatar", "kept")
					}).
					Where("id", target.ID)
				before := query.ToSql().Get()

				res, err := query.ForceDelete()
				require.NoError(t, err)
				assert.Equal(t, int64(1), res.RowsAffected)
				assert.Equal(t, before, query.ToSql().Get(), "ForceDelete must not mutate withTrashed on receiver")

				check, err := fixture.Query[User]().WithTrashed().Where("id", target.ID).Get()
				require.NoError(t, err)
				assert.Empty(t, check)
			})

			t.Run("ForceDelete keeps explicit OnlyTrashed and WhereHas while skipping mounted scopes", func(t *testing.T) {
				live := &User{Name: "reads_fd_only_trashed_live", Avatar: "skip_me"}
				trashed := &User{Name: "reads_fd_only_trashed_dead", Avatar: "skip_me"}
				require.NoError(t, fixture.Query[User]().Create(live))
				require.NoError(t, fixture.Query[User]().Create(trashed))
				_, err := fixture.Query[User]().Delete(trashed)
				require.NoError(t, err)

				onlyTrashedQuery := fixture.Query[User]().
					ApplyScope("only_kept", func(q contractsorm.Query[User]) contractsorm.Query[User] {
						return q.Where("avatar", "kept")
					}).
					OnlyTrashed().
					WhereIn("id", []any{live.ID, trashed.ID})
				beforeOnlyTrashed := onlyTrashedQuery.ToSql().Get()

				res, err := onlyTrashedQuery.ForceDelete()
				require.NoError(t, err)
				assert.Equal(t, int64(1), res.RowsAffected)
				assert.Equal(t, beforeOnlyTrashed, onlyTrashedQuery.ToSql().Get())

				remaining, err := fixture.Query[User]().WithTrashed().WhereIn("id", []any{live.ID, trashed.ID}).Get()
				require.NoError(t, err)
				require.Len(t, remaining, 1)
				assert.Equal(t, live.ID, remaining[0].ID)

				_, err = fixture.Query[User]().Where("id", live.ID).ForceDelete()
				require.NoError(t, err)

				withBook := &User{Name: "reads_fd_wherehas_match", Avatar: "skip_me"}
				withoutBook := &User{Name: "reads_fd_wherehas_other", Avatar: "skip_me"}
				require.NoError(t, fixture.Query[User]().Create(withBook))
				require.NoError(t, fixture.Query[User]().Create(withoutBook))
				require.NoError(t, fixture.Query[Book]().Create(&Book{UserID: withBook.ID, Name: "reads_fd_special_book"}))
				_, err = fixture.Query[User]().Delete(withBook)
				require.NoError(t, err)

				whereHasQuery := fixture.Query[User]().
					ApplyScope("only_kept", func(q contractsorm.Query[User]) contractsorm.Query[User] {
						return q.Where("avatar", "kept")
					}).
					WhereHasRel[Book]("Books", func(q contractsorm.Query[Book]) contractsorm.Query[Book] {
						return q.Where("name", "reads_fd_special_book")
					})
				beforeWhereHas := whereHasQuery.ToSql().Get()

				res, err = whereHasQuery.ForceDelete()
				require.NoError(t, err)
				assert.Equal(t, int64(1), res.RowsAffected)
				assert.Equal(t, beforeWhereHas, whereHasQuery.ToSql().Get())

				remaining, err = fixture.Query[User]().WithTrashed().WhereIn("id", []any{withBook.ID, withoutBook.ID}).Get()
				require.NoError(t, err)
				require.Len(t, remaining, 1)
				assert.Equal(t, withoutBook.ID, remaining[0].ID)

				_, err = fixture.Query[User]().Where("id", withoutBook.ID).ForceDelete()
				require.NoError(t, err)
			})
		})
	}
}

// TestReadsLeaveEagerLoadsInPlace pins that a read leaves the query's queued eager loads alone
// (Laravel's eagerLoadRelations never clears $this->eagerLoad), while eager loads added by a
// mounted scope live only on the applyScopes copy and never leak back onto the receiver.
func TestReadsLeaveEagerLoadsInPlace(t *testing.T) {
	queries := NewTestQueryBuilder().All("", false)
	if queries[sqlserver.Name] == nil && os.Getenv("GRADII_TEST_SQLSERVER_DSN") != "" {
		queries[sqlserver.Name] = NewTestQueryBuilder().Sqlserver("", false)
	}

	for name, fixture := range queries {
		t.Run(name, func(t *testing.T) {
			fixture.CreateTable(TestTableUsers, TestTableBooks)
			for _, user := range []string{"reads_eager_a", "reads_eager_b"} {
				created := &User{Name: user}
				require.NoError(t, fixture.Query[User]().Create(created))
				require.NoError(t, fixture.Query[Book]().Create(&Book{UserID: created.ID, Name: user + "_book"}))
			}

			query := fixture.Query[User]().Where("name", "like", "reads_eager_%").With("Books")

			first, err := query.Get()
			require.NoError(t, err)
			require.Len(t, first, 2)
			for _, user := range first {
				require.Len(t, user.Books, 1, "the first read must load Books")
			}

			second, err := query.Get()
			require.NoError(t, err)
			require.Len(t, second, 2)
			for _, user := range second {
				require.Len(t, user.Books, 1, "the second read must still load Books")
			}

			// A scope-added With("Books") runs while mounted and must not leak after RemoveScope.
			scoped := fixture.Query[User]().
				Where("name", "like", "reads_eager_%").
				ApplyScope("with_books", func(q contractsorm.Query[User]) contractsorm.Query[User] {
					return q.With("Books")
				})

			withScope, err := scoped.Get()
			require.NoError(t, err)
			require.Len(t, withScope, 2)
			for _, user := range withScope {
				require.Len(t, user.Books, 1, "the mounted scope must load Books")
			}

			scoped = scoped.RemoveScope("with_books")
			withoutScope, err := scoped.Get()
			require.NoError(t, err)
			require.Len(t, withoutScope, 2)
			for _, user := range withoutScope {
				assert.Empty(t, user.Books, "removing the scope must stop loading Books")
			}
		})
	}
}
