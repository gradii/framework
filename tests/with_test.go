package tests

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/suite"

	contractsorm "github.com/gradii/framework/contracts/database/orm"
)

// WithTestSuite covers the With / Without / WithOnly methods, which run Goravel's own eager
// loader (not GORM Preload). Each kind of relationship is exercised against every available
// driver.
type WithTestSuite struct {
	suite.Suite
	queries map[string]*TestQuery
}

func TestWithSuite(t *testing.T) {
	t.Parallel()
	suite.Run(t, &WithTestSuite{
		queries: make(map[string]*TestQuery),
	})
}

func (s *WithTestSuite) SetupSuite() {
	s.queries = NewTestQueryBuilder().All("", false)
}

func (s *WithTestSuite) SetupTest() {
	for _, query := range s.queries {
		query.CreateTable()
	}
}

func (s *WithTestSuite) sqlite() *TestQuery {
	if q, ok := s.queries["SQLite"]; ok {
		return q
	}
	s.T().Skip("requires sqlite driver")
	return nil
}

// ---------------------------------------------------------------------------
// Per-kind integration tests
// ---------------------------------------------------------------------------

func (s *WithTestSuite) TestWith_HasMany() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			alice := &User{Name: "wr_hm_alice"}
			s.Nil(query.Query[User]().Create(alice))
			s.Nil(query.Tx().HasMany[Book](alice, "Books").SaveMany([]Book{{Name: "wr_hm_a1"}, {Name: "wr_hm_a2"}}))
			bob := &User{Name: "wr_hm_bob"}
			s.Nil(query.Query[User]().Create(bob))
			s.Nil(query.Tx().HasMany[Book](bob, "Books").SaveMany([]Book{{Name: "wr_hm_b1"}}))

			users, err := query.Query[User]().Where("name", "like", "wr_hm_%").OrderBy("name").
				With("Books").Get()
			s.Nil(err)
			s.Require().Len(users, 2)
			s.Equal("wr_hm_alice", users[0].Name)
			s.Len(users[0].Books, 2)
			s.Equal("wr_hm_bob", users[1].Name)
			s.Len(users[1].Books, 1)
		})
	}
}

func (s *WithTestSuite) TestWith_HasOne() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			u := &User{Name: "wr_ho_user"}
			s.Nil(query.Query[User]().Create(u))
			s.Nil(query.Tx().HasOne[Address](u, "Address").Save(&Address{Name: "wr_ho_addr", Province: "X"}))

			loaded, err := query.Query[User]().Where("name", "wr_ho_user").
				With("Address").First()
			s.Nil(err)
			s.Require().NotNil(loaded)
			s.NotNil(loaded.Address)
			s.Equal("wr_ho_addr", loaded.Address.Name)
		})
	}
}

func (s *WithTestSuite) TestWith_BelongsTo() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			u := &User{Name: "wr_bt_user"}
			s.Nil(query.Query[User]().Create(u))
			addr := &Address{Name: "wr_bt_addr"}
			s.Nil(query.Query[Address]().Create(addr))
			s.Nil(query.Tx().BelongsTo[User](addr, "User").Associate(u))

			addrs, err := query.Query[Address]().Where("name", "wr_bt_addr").
				With("User").Get()
			s.Nil(err)
			s.Require().Len(addrs, 1)
			s.NotNil(addrs[0].User)
			s.Equal("wr_bt_user", addrs[0].User.Name)
		})
	}
}

func (s *WithTestSuite) TestWith_Many2Many() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			role := &Role{Name: "wr_m2m_role"}
			s.Nil(query.Query[Role]().Create(role))
			u := &User{Name: "wr_m2m_user"}
			s.Nil(query.Query[User]().Create(u))
			s.Nil(query.Tx().Many2Many[Role](u, "Roles").Save(role))

			loaded, err := query.Query[User]().Where("name", "wr_m2m_user").
				With("Roles").First()
			s.Nil(err)
			s.Require().NotNil(loaded)
			s.Require().Len(loaded.Roles, 1)
			s.Equal("wr_m2m_role", loaded.Roles[0].Name)
		})
	}
}

func (s *WithTestSuite) TestWith_MorphOne() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			u := &User{Name: "wr_mo_user"}
			s.Nil(query.Query[User]().Create(u))
			s.Nil(query.Tx().MorphOne[House](u, "House").Save(&House{Name: "wr_mo_house"}))

			loaded, err := query.Query[User]().Where("name", "wr_mo_user").
				With("House").First()
			s.Nil(err)
			s.Require().NotNil(loaded)
			s.NotNil(loaded.House)
			s.Equal("wr_mo_house", loaded.House.Name)
		})
	}
}

func (s *WithTestSuite) TestWith_MorphMany() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			u := &User{Name: "wr_mm_user"}
			s.Nil(query.Query[User]().Create(u))
			s.Nil(query.Tx().MorphMany[Phone](u, "Phones").SaveMany([]Phone{{Name: "wr_mm_p1"}, {Name: "wr_mm_p2"}}))

			loaded, err := query.Query[User]().Where("name", "wr_mm_user").
				With("Phones").First()
			s.Nil(err)
			s.Require().NotNil(loaded)
			s.Len(loaded.Phones, 2)
		})
	}
}

func (s *WithTestSuite) TestWith_HasManyThrough() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			// User -> Books -> Authors (declared via userWithThrough.ThroughRelations()).
			u1 := &User{Name: "wr_th_u1"}
			s.Nil(query.Query[User]().Create(u1))
			b1 := &Book{Name: "wr_th_b1"}
			s.Nil(query.Tx().HasMany[Book](u1, "Books").Save(b1))
			s.Nil(query.Tx().HasOne[Author](b1, "Author").Save(&Author{Name: "wr_th_a1"}))

			u2 := &User{Name: "wr_th_u2"}
			s.Nil(query.Query[User]().Create(u2))
			b2 := &Book{Name: "wr_th_b2"}
			s.Nil(query.Tx().HasMany[Book](u2, "Books").Save(b2))
			s.Nil(query.Tx().HasOne[Author](b2, "Author").Save(&Author{Name: "wr_th_a2"}))
			b3 := &Book{Name: "wr_th_b3"}
			s.Nil(query.Tx().HasMany[Book](u2, "Books").Save(b3))
			s.Nil(query.Tx().HasOne[Author](b3, "Author").Save(&Author{Name: "wr_th_a3"}))

			// Reuse the userAuthorsThrough model (defined below) which carries the through
			// declaration but reads from the same users table.
			users, err := query.Query[userAuthorsThrough]().
				Where("name", "like", "wr_th_%").OrderBy("name").
				With("Authors").Get()
			s.Nil(err)
			s.Require().Len(users, 2)
			s.Require().Len(users[0].Authors, 1)
			s.Equal("wr_th_a1", users[0].Authors[0].Name)
			s.Len(users[1].Authors, 2)
		})
	}
}

func (s *WithTestSuite) TestWith_Nested() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			u := &User{Name: "wr_n_user"}
			s.Nil(query.Query[User]().Create(u))
			b1 := &Book{Name: "wr_n_b1"}
			s.Nil(query.Tx().HasMany[Book](u, "Books").Save(b1))
			s.Nil(query.Tx().HasOne[Author](b1, "Author").Save(&Author{Name: "wr_n_a1"}))

			loaded, err := query.Query[User]().Where("name", "wr_n_user").
				With("Books.Author").First()
			s.Nil(err)
			s.Require().NotNil(loaded)
			s.Require().Len(loaded.Books, 1)
			s.NotNil(loaded.Books[0].Author)
			s.Equal("wr_n_a1", loaded.Books[0].Author.Name)
		})
	}
}

func (s *WithTestSuite) TestWith_Callback() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			u := &User{Name: "wr_cb_user"}
			s.Nil(query.Query[User]().Create(u))
			s.Nil(query.Tx().HasMany[Book](u, "Books").SaveMany([]Book{{Name: "wr_cb_keep"}, {Name: "wr_cb_drop"}}))

			cb := func(q contractsorm.Query[Book]) contractsorm.Query[Book] {
				return q.Where("name", "wr_cb_keep")
			}
			loaded, err := query.Query[User]().Where("name", "wr_cb_user").
				WithRel[Book]("Books", cb).First()
			s.Nil(err)
			s.Require().NotNil(loaded)
			s.Require().Len(loaded.Books, 1)
			s.Equal("wr_cb_keep", loaded.Books[0].Name)
		})
	}
}

func (s *WithTestSuite) TestWith_Map() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			role := &Role{Name: "wr_map_role"}
			s.Nil(query.Query[Role]().Create(role))
			u := &User{Name: "wr_map_user"}
			s.Nil(query.Query[User]().Create(u))
			s.Nil(query.Tx().HasMany[Book](u, "Books").Save(&Book{Name: "wr_map_book"}))
			s.Nil(query.Tx().Many2Many[Role](u, "Roles").Save(role))

			loaded, err := query.Query[User]().Where("name", "wr_map_user").
				With(map[string]contractsorm.RelationCallback{
					"Books": nil,
					"Roles": nil,
				}).First()
			s.Nil(err)
			s.Require().NotNil(loaded)
			s.Len(loaded.Books, 1)
			s.Len(loaded.Roles, 1)
		})
	}
}

func (s *WithTestSuite) TestWith_Columns() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			u := &User{Name: "wr_col_user"}
			s.Nil(query.Query[User]().Create(u))
			s.Nil(query.Tx().HasMany[Book](u, "Books").Save(&Book{Name: "wr_col_b1"}))

			loaded, err := query.Query[User]().Where("name", "wr_col_user").
				With("Books:id,user_id,name").First()
			s.Nil(err)
			s.Require().NotNil(loaded)
			s.Require().Len(loaded.Books, 1)
			s.Equal("wr_col_b1", loaded.Books[0].Name)
			// Mirrors Eloquent's createSelectWithConstraint: only the explicitly requested columns
			// (including the foreign key user_id needed for parent matching) are selected; unselected
			// columns such as CreatedAt stay at their zero value.
			s.Nil(loaded.Books[0].CreatedAt)
		})
	}
}

func (s *WithTestSuite) TestWithout() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			u := &User{Name: "wrr_user"}
			s.Nil(query.Query[User]().Create(u))
			s.Nil(query.Tx().HasMany[Book](u, "Books").Save(&Book{Name: "wrr_b"}))
			s.Nil(query.Tx().HasOne[Address](u, "Address").Save(&Address{Name: "wrr_a"}))

			loaded, err := query.Query[User]().Where("name", "wrr_user").
				With("Books", "Address").
				Without("Books").
				First()
			s.Nil(err)
			s.Require().NotNil(loaded)
			s.Len(loaded.Books, 0, "Books should not be loaded after Without")
			s.NotNil(loaded.Address)
		})
	}
}

func (s *WithTestSuite) TestWithOnly() {
	for driver, query := range s.queries {
		s.Run(driver, func() {
			u := &User{Name: "wro_user"}
			s.Nil(query.Query[User]().Create(u))
			s.Nil(query.Tx().HasMany[Book](u, "Books").Save(&Book{Name: "wro_b"}))
			s.Nil(query.Tx().HasOne[Address](u, "Address").Save(&Address{Name: "wro_a"}))

			loaded, err := query.Query[User]().Where("name", "wro_user").
				With("Books", "Address").
				WithOnly("Books").
				First()
			s.Nil(err)
			s.Require().NotNil(loaded)
			s.Len(loaded.Books, 1)
			s.Nil(loaded.Address, "Address should not be loaded after WithOnly")
		})
	}
}

// TestWith_ChunkedIN verifies that the loader splits IN clauses into batches when the
// parent count exceeds the chunk size, working around hard limits like Oracle 1000 / SQLite 999.
// We use sqlite (which has the strictest default of 999) and seed > 999 parents to confirm.
func (s *WithTestSuite) TestWith_ChunkedIN() {
	q := s.sqlite()
	if q == nil {
		return
	}
	const total = 1100 // > SQLite's default SQLITE_MAX_VARIABLE_NUMBER of 999

	for i := 0; i < total; i++ {
		u := &User{Name: fmt.Sprintf("wr_chunk_%04d", i)}
		s.Nil(q.Query[User]().Create(u))
		s.Nil(q.Tx().HasMany[Book](u, "Books").Save(&Book{Name: fmt.Sprintf("wr_chunk_b_%04d", i)}))
	}

	users, err := q.Query[User]().Where("name", "like", "wr_chunk_%").
		With("Books").Get()
	s.Nil(err)
	s.Len(users, total, "all parents should be returned")

	loaded := 0
	for _, u := range users {
		loaded += len(u.Books)
	}
	s.Equal(total, loaded, "every parent should have its book loaded across chunked IN queries")
}

// ---------------------------------------------------------------------------
// SQL-shape assertions (sqlite + ToRawSql)
// ---------------------------------------------------------------------------

func (s *WithTestSuite) TestSQL_With_HasMany_DoesNotJoinPreload() {
	q := s.sqlite()
	if q == nil {
		return
	}
	// With defers loading until after the main query runs, so the *outer* SQL must look
	// identical to a plain Get — no joins, no GORM preload markers.
	sql := q.Query[User]().With("Books").ToRawSql().Get()
	s.Equal(
		`select * from "users" where "users"."deleted_at" is null`,
		sql,
	)
}

// ---------------------------------------------------------------------------
// Test-only model: same shape as User but declares HasManyThrough Authors via Books.
// ---------------------------------------------------------------------------

type userAuthorsThrough struct {
	Model
	SoftDeletes
	Name    string
	Authors []*Author `gorm:"-"`
}

func (userAuthorsThrough) TableName() string { return "users" }

func (userAuthorsThrough) Relations() map[string]contractsorm.Relation {
	return map[string]contractsorm.Relation{
		"Authors": contractsorm.HasManyThrough{
			Related:        &Author{},
			Through:        &Book{},
			FirstKey:       "user_id",
			SecondKey:      "book_id",
			LocalKey:       "id",
			SecondLocalKey: "id",
		},
	}
}
