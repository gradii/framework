package tests

import (
	"testing"

	"github.com/stretchr/testify/suite"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
)

// QueriesRelationshipsTestSuite covers the QueryWithRelations contract: Has, WhereHas, DoesntHave,
// WithCount, HasMorph and the through-relation variants. It runs against every available driver
// using the same harness as QueryTestSuite.
type QueriesRelationshipsTestSuite struct {
	suite.Suite
	queries map[string]*TestQuery
}

func TestQueriesRelationshipsTestSuite(t *testing.T) {
	t.Parallel()
	suite.Run(t, &QueriesRelationshipsTestSuite{
		queries: make(map[string]*TestQuery),
	})
}

func (s *QueriesRelationshipsTestSuite) SetupSuite() {
	// Run against every available driver. Tests that require docker (mysql / postgres / sqlserver)
	// will spin up containers; sqlite is in-process.
	s.queries = NewTestQueryBuilder().All("", false)
}

func (s *QueriesRelationshipsTestSuite) SetupTest() {
	for _, query := range s.queries {
		query.CreateTable()
	}
}

// rq is a tiny ergonomic wrapper that returns the (already relation-capable) Query for chaining.
// It exists so test bodies remain stable if Query stops embedding QueriesRelationships in the
// future; today it is a passthrough.
func rq[T any](q contractsorm.Query[T]) contractsorm.Query[T] { return q }

func (s *QueriesRelationshipsTestSuite) TestHas_Existence() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			alice := &User{Name: "rel_has_alice"}
			s.Nil(query.Query[User]().Create(alice))
			s.Nil(query.Tx().HasMany[Book](alice, "Books").SaveMany([]Book{{Name: "ab1"}, {Name: "ab2"}}))
			bob := &User{Name: "rel_has_bob"}
			s.Nil(query.Query[User]().Create(bob))
			carol := &User{Name: "rel_has_carol"}
			s.Nil(query.Query[User]().Create(carol))
			s.Nil(query.Tx().HasMany[Book](carol, "Books").Save(&Book{Name: "cb1"}))

			rq := rq(query.Query[User]())
			users, err := rq.Has("Books").
				Where("name", "like", "rel_has_%").Get()
			s.Nil(err)
			names := namesOf(users)
			s.ElementsMatch([]string{"rel_has_alice", "rel_has_carol"}, names)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestHas_CountComparison() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			alice := &User{Name: "rel_hasc_alice"}
			s.Nil(query.Query[User]().Create(alice))
			s.Nil(query.Tx().HasMany[Book](alice, "Books").SaveMany([]Book{{Name: "h1"}, {Name: "h2"}, {Name: "h3"}}))
			bob := &User{Name: "rel_hasc_bob"}
			s.Nil(query.Query[User]().Create(bob))
			s.Nil(query.Tx().HasMany[Book](bob, "Books").Save(&Book{Name: "h4"}))

			rq := rq(query.Query[User]())
			users, err := rq.Has("Books", ">=", 2).
				Where("name", "like", "rel_hasc_%").Get()
			s.Nil(err)
			s.Require().Len(users, 1)
			s.Equal("rel_hasc_alice", users[0].Name)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestDoesntHave() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			withBooks := &User{Name: "rel_dh_with"}
			s.Nil(query.Query[User]().Create(withBooks))
			s.Nil(query.Tx().HasMany[Book](withBooks, "Books").Save(&Book{Name: "dhb"}))
			without := &User{Name: "rel_dh_without"}
			s.Nil(query.Query[User]().Create(without))

			rq := rq(query.Query[User]())
			users, err := rq.DoesntHave("Books").
				Where("name", "like", "rel_dh_%").Get()
			s.Nil(err)
			s.Require().Len(users, 1)
			s.Equal("rel_dh_without", users[0].Name)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestWhereHas_Callback() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			match := &User{Name: "rel_wh_match"}
			s.Nil(query.Query[User]().Create(match))
			s.Nil(query.Tx().HasMany[Book](match, "Books").Save(&Book{Name: "wh_target"}))
			other := &User{Name: "rel_wh_other"}
			s.Nil(query.Query[User]().Create(other))
			s.Nil(query.Tx().HasMany[Book](other, "Books").Save(&Book{Name: "wh_other"}))

			rq := rq(query.Query[User]())
			cb := func(q contractsorm.Query[Book]) contractsorm.Query[Book] {
				return q.Where("name", "wh_target")
			}
			users, err := rq.WhereHasRel[Book]("Books", cb).
				Where("name", "like", "rel_wh_%").Get()
			s.Nil(err)
			s.Require().Len(users, 1)
			s.Equal("rel_wh_match", users[0].Name)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestHas_BelongsTo() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			user := &User{Name: "rel_bt_user"}
			s.Nil(query.Query[User]().Create(user))
			addr := &Address{Name: "rel_bt_address"}
			s.Nil(query.Query[Address]().Create(addr))
			s.Nil(query.Tx().BelongsTo[User](addr, "User").Associate(user))

			rq := rq(query.Query[Address]())
			addresses, err := rq.Has("User").
				Where("name", "rel_bt_address").Get()
			s.Nil(err)
			s.Len(addresses, 1)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestHas_ManyToMany() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			role := &Role{Name: "rel_mtm_role"}
			s.Nil(query.Query[Role]().Create(role))
			withRole := &User{Name: "rel_mtm_with"}
			s.Nil(query.Query[User]().Create(withRole))
			s.Nil(query.Tx().Many2Many[Role](withRole, "Roles").Save(role))
			noRole := &User{Name: "rel_mtm_no"}
			s.Nil(query.Query[User]().Create(noRole))

			rq := rq(query.Query[User]())
			users, err := rq.Has("Roles").
				Where("name", "like", "rel_mtm_%").Get()
			s.Nil(err)
			names := namesOf(users)
			s.Contains(names, "rel_mtm_with")
			s.NotContains(names, "rel_mtm_no")
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestHasMorph() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			withHouse := &User{Name: "rel_hm_with"}
			s.Nil(query.Query[User]().Create(withHouse))
			s.Nil(query.Tx().MorphOne[House](withHouse, "House").Save(&House{Name: "rel_hm_house"}))
			noHouse := &User{Name: "rel_hm_no"}
			s.Nil(query.Query[User]().Create(noHouse))

			rq := rq(query.Query[User]())
			users, err := rq.HasMorph("House", []any{&User{}}).
				Where("name", "like", "rel_hm_%").Get()
			s.Nil(err)
			s.Require().Len(users, 1)
			s.Equal("rel_hm_with", users[0].Name)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestNestedHas() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			// User -> Books -> Author. Only carol has a book with an Author.
			carol := &User{Name: "rel_nested_carol"}
			s.Nil(query.Query[User]().Create(carol))
			carolBook := &Book{Name: "carol_book"}
			s.Nil(query.Tx().HasMany[Book](carol, "Books").Save(carolBook))
			s.Nil(query.Tx().HasOne[Author](carolBook, "Author").Save(&Author{Name: "carol_author"}))

			dan := &User{Name: "rel_nested_dan"}
			s.Nil(query.Query[User]().Create(dan))
			s.Nil(query.Tx().HasMany[Book](dan, "Books").Save(&Book{Name: "dan_book"}))

			rq := rq(query.Query[User]())
			users, err := rq.Has("Books.Author").
				Where("name", "like", "rel_nested_%").Get()
			s.Nil(err)
			names := namesOf(users)
			s.Contains(names, "rel_nested_carol")
			s.NotContains(names, "rel_nested_dan")
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestOrHas() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			withBooks := &User{Name: "rel_or_has_books"}
			s.Nil(query.Query[User]().Create(withBooks))
			s.Nil(query.Tx().HasMany[Book](withBooks, "Books").Save(&Book{Name: "orb1"}))
			withRoles := &User{Name: "rel_or_has_roles"}
			s.Nil(query.Query[User]().Create(withRoles))
			s.Nil(query.Tx().Many2Many[Role](withRoles, "Roles").Save(&Role{Name: "orr1"}))
			withNeither := &User{Name: "rel_or_has_neither"}
			s.Nil(query.Query[User]().Create(withNeither))

			rq := rq(query.Query[User]())
			users, err := rq.Where("name", "like", "rel_or_has_%").
				Has("Books").OrHas("Roles").Get()
			s.Nil(err)
			names := namesOf(users)
			s.ElementsMatch([]string{"rel_or_has_books", "rel_or_has_roles"}, names)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestOrDoesntHave() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			withBooks := &User{Name: "rel_or_dh_books"}
			s.Nil(query.Query[User]().Create(withBooks))
			s.Nil(query.Tx().HasMany[Book](withBooks, "Books").Save(&Book{Name: "ordh1"}))
			withRoles := &User{Name: "rel_or_dh_roles"}
			s.Nil(query.Query[User]().Create(withRoles))
			s.Nil(query.Tx().Many2Many[Role](withRoles, "Roles").Save(&Role{Name: "ordh2"}))
			withBoth := &User{Name: "rel_or_dh_both"}
			s.Nil(query.Query[User]().Create(withBoth))
			s.Nil(query.Tx().HasMany[Book](withBoth, "Books").Save(&Book{Name: "ordh3"}))
			s.Nil(query.Tx().Many2Many[Role](withBoth, "Roles").Save(&Role{Name: "ordh4"}))

			rq := rq(query.Query[User]())
			users, err := rq.Where("name", "like", "rel_or_dh_%").
				DoesntHave("Books").OrDoesntHave("Roles").Get()
			s.Nil(err)
			names := namesOf(users)
			s.ElementsMatch([]string{"rel_or_dh_books", "rel_or_dh_roles"}, names)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestOrWhereHas() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			alice := &User{Name: "rel_or_wh_alice"}
			s.Nil(query.Query[User]().Create(alice))
			s.Nil(query.Tx().HasMany[Book](alice, "Books").Save(&Book{Name: "target_book"}))
			bob := &User{Name: "rel_or_wh_bob"}
			s.Nil(query.Query[User]().Create(bob))
			s.Nil(query.Tx().Many2Many[Role](bob, "Roles").Save(&Role{Name: "target_role"}))
			carol := &User{Name: "rel_or_wh_carol"}
			s.Nil(query.Query[User]().Create(carol))
			s.Nil(query.Tx().HasMany[Book](carol, "Books").Save(&Book{Name: "other_book"}))

			rq := rq(query.Query[User]())
			cbBook := func(q contractsorm.Query[Book]) contractsorm.Query[Book] {
				return q.Where("name", "target_book")
			}
			cbRole := func(q contractsorm.Query[Role]) contractsorm.Query[Role] {
				return q.Where("name", "target_role")
			}
			users, err := rq.Where("name", "like", "rel_or_wh_%").
				WhereHasRel[Book]("Books", cbBook).OrWhereHasRel[Role]("Roles", cbRole).Get()
			s.Nil(err)
			names := namesOf(users)
			s.ElementsMatch([]string{"rel_or_wh_alice", "rel_or_wh_bob"}, names)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestOrWhereDoesntHave() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			alice := &User{Name: "rel_or_wdh_alice"}
			s.Nil(query.Query[User]().Create(alice))
			s.Nil(query.Tx().HasMany[Book](alice, "Books").Save(&Book{Name: "target_book"}))
			bob := &User{Name: "rel_or_wdh_bob"}
			s.Nil(query.Query[User]().Create(bob))
			s.Nil(query.Tx().Many2Many[Role](bob, "Roles").Save(&Role{Name: "target_role"}))
			carol := &User{Name: "rel_or_wdh_carol"}
			s.Nil(query.Query[User]().Create(carol))
			s.Nil(query.Tx().HasMany[Book](carol, "Books").Save(&Book{Name: "other_book"}))
			s.Nil(query.Tx().Many2Many[Role](carol, "Roles").Save(&Role{Name: "other_role"}))

			rq := rq(query.Query[User]())
			cbBook := func(q contractsorm.Query[Book]) contractsorm.Query[Book] {
				return q.Where("name", "target_book")
			}
			cbRole := func(q contractsorm.Query[Role]) contractsorm.Query[Role] {
				return q.Where("name", "target_role")
			}
			users, err := rq.Where("name", "like", "rel_or_wdh_%").
				WhereDoesntHaveRel[Book]("Books", cbBook).OrWhereDoesntHaveRel[Role]("Roles", cbRole).Get()
			s.Nil(err)
			names := namesOf(users)
			s.ElementsMatch([]string{"rel_or_wdh_alice", "rel_or_wdh_bob", "rel_or_wdh_carol"}, names)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestOrHasMorph() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			withHouse := &User{Name: "rel_or_hm_house"}
			s.Nil(query.Query[User]().Create(withHouse))
			s.Nil(query.Tx().MorphOne[House](withHouse, "House").Save(&House{Name: "orhm_house"}))
			withPhone := &User{Name: "rel_or_hm_phone"}
			s.Nil(query.Query[User]().Create(withPhone))
			s.Nil(query.Tx().MorphMany[Phone](withPhone, "Phones").Save(&Phone{Name: "555-0001"}))
			withNeither := &User{Name: "rel_or_hm_neither"}
			s.Nil(query.Query[User]().Create(withNeither))

			rq := rq(query.Query[User]())
			users, err := rq.Where("name", "like", "rel_or_hm_%").
				HasMorph("House", []any{&User{}}).OrHasMorph("Phones", []any{&User{}}).Get()
			s.Nil(err)
			names := namesOf(users)
			s.ElementsMatch([]string{"rel_or_hm_house", "rel_or_hm_phone"}, names)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestOrDoesntHaveMorph() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			withHouse := &User{Name: "rel_or_dhm_house"}
			s.Nil(query.Query[User]().Create(withHouse))
			s.Nil(query.Tx().MorphOne[House](withHouse, "House").Save(&House{Name: "ordhm_house"}))
			withPhone := &User{Name: "rel_or_dhm_phone"}
			s.Nil(query.Query[User]().Create(withPhone))
			s.Nil(query.Tx().MorphMany[Phone](withPhone, "Phones").Save(&Phone{Name: "555-0002"}))
			withBoth := &User{Name: "rel_or_dhm_both"}
			s.Nil(query.Query[User]().Create(withBoth))
			s.Nil(query.Tx().MorphOne[House](withBoth, "House").Save(&House{Name: "ordhm_house2"}))
			s.Nil(query.Tx().MorphMany[Phone](withBoth, "Phones").Save(&Phone{Name: "555-0003"}))

			rq := rq(query.Query[User]())
			users, err := rq.Where("name", "like", "rel_or_dhm_%").
				DoesntHaveMorph("House", []any{&User{}}).OrDoesntHaveMorph("Phones", []any{&User{}}).Get()
			s.Nil(err)
			names := namesOf(users)
			s.ElementsMatch([]string{"rel_or_dhm_house", "rel_or_dhm_phone"}, names)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestOrWhereHasMorph() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			alice := &User{Name: "rel_or_whm_alice"}
			s.Nil(query.Query[User]().Create(alice))
			s.Nil(query.Tx().MorphOne[House](alice, "House").Save(&House{Name: "target_house"}))
			bob := &User{Name: "rel_or_whm_bob"}
			s.Nil(query.Query[User]().Create(bob))
			s.Nil(query.Tx().MorphMany[Phone](bob, "Phones").Save(&Phone{Name: "555-9999"}))
			carol := &User{Name: "rel_or_whm_carol"}
			s.Nil(query.Query[User]().Create(carol))
			s.Nil(query.Tx().MorphOne[House](carol, "House").Save(&House{Name: "other_house"}))

			rq := rq(query.Query[User]())
			cbHouse := func(q contractsorm.Query[House]) contractsorm.Query[House] {
				return q.Where("name", "target_house")
			}
			cbPhone := func(q contractsorm.Query[Phone]) contractsorm.Query[Phone] {
				return q.Where("name", "555-9999")
			}
			users, err := rq.Where("name", "like", "rel_or_whm_%").
				WhereHasMorph("House", []any{&User{}}, contractsorm.Rel[House](cbHouse)).
				OrWhereHasMorph("Phones", []any{&User{}}, contractsorm.Rel[Phone](cbPhone)).Get()
			s.Nil(err)
			names := namesOf(users)
			s.ElementsMatch([]string{"rel_or_whm_alice", "rel_or_whm_bob"}, names)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestOrWhereDoesntHaveMorph() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			alice := &User{Name: "rel_or_wdhm_alice"}
			s.Nil(query.Query[User]().Create(alice))
			s.Nil(query.Tx().MorphOne[House](alice, "House").Save(&House{Name: "target_house"}))
			bob := &User{Name: "rel_or_wdhm_bob"}
			s.Nil(query.Query[User]().Create(bob))
			s.Nil(query.Tx().MorphMany[Phone](bob, "Phones").Save(&Phone{Name: "555-8888"}))
			carol := &User{Name: "rel_or_wdhm_carol"}
			s.Nil(query.Query[User]().Create(carol))
			s.Nil(query.Tx().MorphOne[House](carol, "House").Save(&House{Name: "other_house"}))
			s.Nil(query.Tx().MorphMany[Phone](carol, "Phones").Save(&Phone{Name: "555-7777"}))

			rq := rq(query.Query[User]())
			cbHouse := func(q contractsorm.Query[House]) contractsorm.Query[House] {
				return q.Where("name", "target_house")
			}
			cbPhone := func(q contractsorm.Query[Phone]) contractsorm.Query[Phone] {
				return q.Where("name", "555-8888")
			}
			users, err := rq.Where("name", "like", "rel_or_wdhm_%").
				WhereDoesntHaveMorph("House", []any{&User{}}, contractsorm.Rel[House](cbHouse)).
				OrWhereDoesntHaveMorph("Phones", []any{&User{}}, contractsorm.Rel[Phone](cbPhone)).Get()
			s.Nil(err)
			names := namesOf(users)
			s.ElementsMatch([]string{"rel_or_wdhm_alice", "rel_or_wdhm_bob", "rel_or_wdhm_carol"}, names)
		})
	}
}

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

func namesOf(users []User) []string {
	out := make([]string, 0, len(users))
	for _, u := range users {
		out = append(out, u.Name)
	}
	return out
}

// ---------------------------------------------------------------------------
// HasManyThrough integration: User -> Authors through Books.
// Ported from /libs/fedaco/test/relations/database-relation-has-many-through-integration.spec.ts
// ---------------------------------------------------------------------------

// userWithThrough re-uses the users table but declares a HasManyThrough relation via the unified
// Relations() entry point.
type userWithThrough struct{}

func (userWithThrough) TableName() string { return "users" }

func (userWithThrough) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Authors": contractsorm.HasManyThrough{
			Related:        &Author{},
			Through:        &Book{},
			FirstKey:       "user_id", // FK on Book pointing at User
			SecondKey:      "book_id", // FK on Author pointing at Book
			LocalKey:       "id",
			SecondLocalKey: "id",
		},
	}
}

func (s *QueriesRelationshipsTestSuite) TestHasManyThrough_WhereHas() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			// Seed: u1 has a book with author "match"; u2 has a book without an author.
			u1 := &User{Name: "rel_th_u1"}
			s.Nil(query.Query[User]().Create(u1))
			b1 := &Book{Name: "th_book1"}
			s.Nil(query.Tx().HasMany[Book](u1, "Books").Save(b1))
			s.Nil(query.Tx().HasOne[Author](b1, "Author").Save(&Author{Name: "th_author_match"}))

			u2 := &User{Name: "rel_th_u2"}
			s.Nil(query.Query[User]().Create(u2))
			s.Nil(query.Tx().HasMany[Book](u2, "Books").Save(&Book{Name: "th_book2"}))

			rq := rq(query.Query[userWithThrough]().Model(&userWithThrough{}))
			cb := func(q contractsorm.Query[Author]) contractsorm.Query[Author] {
				return q.Where("authors.name", "th_author_match")
			}
			var users []User
			s.Nil(rq.WhereHasRel[Author]("Authors", cb).
				Where("name", "like", "rel_th_%").Scan(&users))
			s.Require().Len(users, 1)
			s.Equal("rel_th_u1", users[0].Name)
		})
	}
}

// ---------------------------------------------------------------------------
// SQL-shape assertions ported from libs/fedaco/test/fedaco-builder-relation.spec.ts.
//
// These tests use sqlite + ToRawSql() to compile a deterministic, fully bound SQL string for
// each query, then compare it byte-for-byte. Identifier quoting (backticks) matches sqlite's
// preferred style; the `users.deleted_at is null` tail is added by Goravel's soft-delete scope.
// ---------------------------------------------------------------------------

func sqliteOnly(s *QueriesRelationshipsTestSuite) *TestQuery {
	if q, ok := s.queries[sqliteDriverName()]; ok {
		return q
	}
	s.T().Skip("requires sqlite driver")
	return nil
}

func (s *QueriesRelationshipsTestSuite) TestSQL_Has() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	sql := rq.Has("Books").ToRawSql().Get()
	s.Equal(
		"select * from \"users\" where exists (select * from \"books\" where \"users\".\"id\" = \"books\".\"user_id\") and \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_DoesntHave() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	sql := rq.DoesntHave("Books").ToRawSql().Get()
	s.Equal(
		"select * from \"users\" where not exists (select * from \"books\" where \"users\".\"id\" = \"books\".\"user_id\") and \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_HasCount() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	sql := rq.Has("Books", ">=", 3).ToRawSql().Get()
	s.Equal(
		"select * from \"users\" where (select count(*) from \"books\" where \"users\".\"id\" = \"books\".\"user_id\") >= 3 and \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_NestedHas() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	sql := rq.Has("Books.Author").ToRawSql().Get()
	s.Equal(
		"select * from \"users\" where exists (select * from \"books\" where \"users\".\"id\" = \"books\".\"user_id\" and exists (select * from \"authors\" where \"books\".\"id\" = \"authors\".\"book_id\")) and \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_WhereHasWithCallback() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	cb := func(q contractsorm.Query[Book]) contractsorm.Query[Book] {
		return q.Where("name", "wh_target")
	}
	sql := rq.WhereHasRel[Book]("Books", cb).ToRawSql().Get()
	s.Equal(
		"select * from \"users\" where exists (select * from \"books\" where \"users\".\"id\" = \"books\".\"user_id\" and \"name\" = 'wh_target') and \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_OrHas() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	sql := rq.Where("name", "x").OrHas("Books").ToRawSql().Get()
	s.Equal(
		"select * from \"users\" where (\"name\" = 'x' or exists (select * from \"books\" where \"users\".\"id\" = \"books\".\"user_id\")) and \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_OrDoesntHave() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	sql := rq.Where("name", "x").OrDoesntHave("Books").ToRawSql().Get()
	s.Equal(
		"select * from \"users\" where (\"name\" = 'x' or not exists (select * from \"books\" where \"users\".\"id\" = \"books\".\"user_id\")) and \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_OrWhereHas() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	cb := func(q contractsorm.Query[Book]) contractsorm.Query[Book] {
		return q.Where("name", "target")
	}
	sql := rq.Where("id", 1).OrWhereHasRel[Book]("Books", cb).ToRawSql().Get()
	s.Equal(
		"select * from \"users\" where (\"id\" = 1 or exists (select * from \"books\" where \"users\".\"id\" = \"books\".\"user_id\" and \"name\" = 'target')) and \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_OrWhereDoesntHave() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	cb := func(q contractsorm.Query[Book]) contractsorm.Query[Book] {
		return q.Where("name", "target")
	}
	sql := rq.Where("id", 1).OrWhereDoesntHaveRel[Book]("Books", cb).ToRawSql().Get()
	s.Equal(
		"select * from \"users\" where (\"id\" = 1 or not exists (select * from \"books\" where \"users\".\"id\" = \"books\".\"user_id\" and \"name\" = 'target')) and \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_OrHasMorph() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	sql := rq.Where("name", "x").OrHasMorph("House", []any{&User{}}).ToRawSql().Get()
	s.Equal(
		"select * from \"users\" where (\"name\" = 'x' or (exists (select * from \"houses\" where \"users\".\"id\" = \"houses\".\"houseable_id\" and \"houses\".\"houseable_type\" = 'users'))) and \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_OrDoesntHaveMorph() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	sql := rq.Where("name", "x").OrDoesntHaveMorph("House", []any{&User{}}).ToRawSql().Get()
	s.Equal(
		"select * from \"users\" where (\"name\" = 'x' or (not exists (select * from \"houses\" where \"users\".\"id\" = \"houses\".\"houseable_id\" and \"houses\".\"houseable_type\" = 'users'))) and \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_OrWhereHasMorph() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	cb := func(q contractsorm.Query[House]) contractsorm.Query[House] {
		return q.Where("name", "target")
	}
	sql := rq.Where("id", 1).OrWhereHasMorph("House", []any{&User{}}, contractsorm.Rel[House](cb)).ToRawSql().Get()
	s.Equal(
		"select * from \"users\" where (\"id\" = 1 or (exists (select * from \"houses\" where \"users\".\"id\" = \"houses\".\"houseable_id\" and \"houses\".\"houseable_type\" = 'users' and \"name\" = 'target'))) and \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_OrWhereDoesntHaveMorph() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	cb := func(q contractsorm.Query[House]) contractsorm.Query[House] {
		return q.Where("name", "target")
	}
	sql := rq.Where("id", 1).OrWhereDoesntHaveMorph("House", []any{&User{}}, contractsorm.Rel[House](cb)).ToRawSql().Get()
	s.Equal(
		"select * from \"users\" where (\"id\" = 1 or (not exists (select * from \"houses\" where \"users\".\"id\" = \"houses\".\"houseable_id\" and \"houses\".\"houseable_type\" = 'users' and \"name\" = 'target'))) and \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_WithCount() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	sql := rq.WithCount("Books").ToRawSql().Get()
	s.Equal(
		"select \"users\".*, (select count(*) from \"books\" where \"users\".\"id\" = \"books\".\"user_id\") as \"books_count\" from \"users\" where \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_WithCountAndCallback() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	cb := func(q contractsorm.Query[Book]) contractsorm.Query[Book] {
		return q.Where("name", "active")
	}
	sql := rq.WithCount(contractsorm.CountOf[Book]("Books", "", cb)).ToRawSql().Get()
	s.Equal(
		"select \"users\".*, (select count(*) from \"books\" where \"users\".\"id\" = \"books\".\"user_id\" and \"name\" = 'active') as \"books_count\" from \"users\" where \"users\".\"deleted_at\" is null",
		sql,
	)
}

func (s *QueriesRelationshipsTestSuite) TestSQL_WithCountWithAlias() {
	q := sqliteOnly(s)
	if q == nil {
		return
	}
	rq := rq(q.Query[User]().Model(&User{}))
	sql := rq.WithCount(contractsorm.RelationCount{Name: "Books", Alias: "book_total"}).ToRawSql().Get()
	s.Equal(
		"select \"users\".*, (select count(*) from \"books\" where \"users\".\"id\" = \"books\".\"user_id\") as \"book_total\" from \"users\" where \"users\".\"deleted_at\" is null",
		sql,
	)
}

func sqliteDriverName() string {
	return "SQLite"
}

// ---------------------------------------------------------------------------
// Aggregate retrieval: WithCount / WithMax / WithMin / WithSum / WithAvg / WithExists
//
// WithAggregate emits a sub-select column with a deterministic alias (see aggregateAlias in
// database/gorm/queries_relationships.go). To read the value back, declare a struct field tagged
// with that alias as its `gorm:"column:..."`. We use a DTO struct here rather than amending User,
// to keep the demonstration self-contained and avoid affecting other suites.
// ---------------------------------------------------------------------------

// userAggregates is a DTO that maps to the same `users` table but exposes the aggregate alias
// columns. It is populated via Query[User]()...Scan(&[]userAggregates{}) — User controls the FROM
// table and relation resolution; the DTO controls how rows are scanned.
type userAggregates struct {
	ID               uint     `gorm:"column:id"`
	Name             string   `gorm:"column:name"`
	BooksCount       int64    `gorm:"column:books_count"`
	BooksAuthorCount int64    `gorm:"column:books_author_count"`
	PopularBooks     int64    `gorm:"column:popular_books"`
	BooksMaxID       *int64   `gorm:"column:books_max_id"`
	BooksMinID       *int64   `gorm:"column:books_min_id"`
	BooksSumID       *int64   `gorm:"column:books_sum_id"`
	BooksAvgID       *float64 `gorm:"column:books_avg_id"`
	BooksExists      bool     `gorm:"column:books_exists"`
}

func (s *QueriesRelationshipsTestSuite) TestWithCount_Retrieve() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			// u1: 2 books, u2: 0 books, u3: 1 book with an author.
			u1 := &User{Name: "agg_count_u1"}
			s.Nil(query.Query[User]().Create(u1))
			s.Nil(query.Tx().HasMany[Book](u1, "Books").SaveMany([]Book{{Name: "ab1"}, {Name: "ab2"}}))
			u2 := &User{Name: "agg_count_u2"}
			s.Nil(query.Query[User]().Create(u2))
			u3 := &User{Name: "agg_count_u3"}
			s.Nil(query.Query[User]().Create(u3))
			b3 := &Book{Name: "ab3"}
			s.Nil(query.Tx().HasMany[Book](u3, "Books").Save(b3))
			s.Nil(query.Tx().HasOne[Author](b3, "Author").Save(&Author{Name: "Author1"}))

			var rows []userAggregates
			s.Nil(query.Query[User]().Model(&User{}).Where("name", "like", "agg_count_%").OrderBy("name").
				WithCount("Books").
				WithCount("Books.Author").
				Scan(&rows))

			s.Require().Len(rows, 3)
			s.Equal(int64(2), rows[0].BooksCount, "u1 has 2 books")
			s.Equal(int64(0), rows[1].BooksCount, "u2 has 0 books")
			s.Equal(int64(1), rows[2].BooksCount, "u3 has 1 book")
			s.Equal(int64(0), rows[0].BooksAuthorCount, "u1's books have no authors")
			s.Equal(int64(1), rows[2].BooksAuthorCount, "u3's book has an author (nested count)")
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestWithCount_CustomAliasAndCallback() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			// Three books — only two start with "pop_". Custom alias + callback narrows the count.
			u := &User{Name: "agg_alias_u"}
			s.Nil(query.Query[User]().Create(u))
			s.Nil(query.Tx().HasMany[Book](u, "Books").SaveMany([]Book{{Name: "pop_x"}, {Name: "pop_y"}, {Name: "boring"}}))

			cb := func(q contractsorm.Query[Book]) contractsorm.Query[Book] {
				return q.Where("name", "like", "pop_%")
			}
			var rows []userAggregates
			s.Nil(query.Query[User]().Model(&User{}).Where("name", "agg_alias_u").
				WithCount(contractsorm.CountOf[Book]("Books", "popular_books", cb)).
				Scan(&rows))

			s.Require().Len(rows, 1)
			s.Equal(int64(2), rows[0].PopularBooks, "callback filters to 2 books named pop_*")
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestWithMaxMinSumAvg_Retrieve() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			// Three books with consecutive auto-increment IDs (1, 2, 3) on a fresh table.
			u := &User{Name: "agg_num_u"}
			s.Nil(query.Query[User]().Create(u))
			s.Nil(query.Tx().HasMany[Book](u, "Books").SaveMany([]Book{{Name: "n1"}, {Name: "n2"}, {Name: "n3"}}))

			var rows []userAggregates
			s.Nil(query.Query[User]().Model(&User{}).Where("name", "agg_num_u").
				WithMax("Books", "id").
				WithMin("Books", "id").
				WithSum("Books", "id").
				WithAvg("Books", "id").
				Scan(&rows))

			s.Require().Len(rows, 1)
			s.NotNil(rows[0].BooksMaxID)
			s.NotNil(rows[0].BooksMinID)
			s.NotNil(rows[0].BooksSumID)
			s.NotNil(rows[0].BooksAvgID)
			minID := *rows[0].BooksMinID
			maxID := *rows[0].BooksMaxID
			s.Equal(int64(2), maxID-minID, "3 consecutive IDs => max-min = 2")
			s.Equal(minID+(minID+1)+(minID+2), *rows[0].BooksSumID)
			s.InDelta(float64(minID)+1.0, *rows[0].BooksAvgID, 0.001)
		})
	}
}

func (s *QueriesRelationshipsTestSuite) TestWithExists_Retrieve() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			withBooks := &User{Name: "agg_exist_yes"}
			s.Nil(query.Query[User]().Create(withBooks))
			s.Nil(query.Tx().HasMany[Book](withBooks, "Books").Save(&Book{Name: "ex1"}))
			withoutBooks := &User{Name: "agg_exist_no"}
			s.Nil(query.Query[User]().Create(withoutBooks))

			var rows []userAggregates
			s.Nil(query.Query[User]().Model(&User{}).Where("name", "like", "agg_exist_%").OrderBy("name").
				WithExists("Books").
				Scan(&rows))

			s.Require().Len(rows, 2)
			s.False(rows[0].BooksExists, "agg_exist_no has no books")
			s.True(rows[1].BooksExists, "agg_exist_yes has books")

			// The executed column is Laravel's `exists(select * ...) as "alias"` on every engine
			// this suite runs (withAggregate, QueriesRelationships.php:925-929; oracle
			// /tmp/r15bd/withexists.php executed it on real sqlite, MySQL 9.7 and PostgreSQL 18:
			// 1/0 integers on sqlite and MySQL, a native boolean on PostgreSQL), and a bool dest
			// reads it on all three - Laravel casts the alias to bool.
			// SQL Server (x86 runs only) keeps the CASE fold: T-SQL has no boolean scalar, so the
			// EXISTS predicate cannot stand in a select list there.
			wrap := func(identifier string) string { return `"` + identifier + `"` }
			column := func(subquery, alias string) string { return "exists(" + subquery + ") as " + alias }
			switch driver {
			case "MySQL":
				wrap = func(identifier string) string { return "`" + identifier + "`" }
			case "SQL Server":
				wrap = func(identifier string) string { return "[" + identifier + "]" }
				column = func(subquery, alias string) string {
					return "CASE WHEN EXISTS (" + subquery + ") THEN 1 ELSE 0 END AS " + alias
				}
			}
			users, books := wrap("users"), wrap("books")
			subquery := "select * from " + books + " where " + users + "." + wrap("id") + " = " + books + "." + wrap("user_id")
			s.Equal("select "+users+".*, "+column(subquery, wrap("books_exists"))+" from "+users+" where "+users+"."+wrap("deleted_at")+" is null",
				query.Query[User]().Model(&User{}).WithExists("Books").ToSql().Get())
		})
	}
}
